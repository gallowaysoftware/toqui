// Package pdftext gives the text of a PDF.
//
// The library that reads the file is no match for a hostile one: it can recurse
// until the stack is gone or allocate what the file says it needs, and neither
// can be recovered from. So it runs in a process of its own, this same program
// started again, which gets nothing but the file and is killed when its time is
// up.
package pdftext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// maxFile is as large a PDF as is read.
	maxFile = 10 << 20

	maxPages  = 20
	timeLimit = 10 * time.Second
	maxCPU    = 30 // seconds, of all its threads
	maxMemory = 512 << 20
	maxStack  = 64 << 20

	childEnv = "TOQUI_PDFTEXT_CHILD"
)

// ErrBusy is of a PDF that was not looked at and may be read later.
var ErrBusy = errors.New("too many PDFs are being read")

var (
	errTooLarge  = errors.New("the PDF is too large")
	errUnread    = errors.New("the PDF could not be read")
	errIllegible = errors.New("the PDF does not say which letters its text is made of")
)

// readers holds a place for each PDF being read, so that not many take
// maxMemory at once.
var readers = make(chan struct{}, 2)

// waitLimit is how long a PDF waits for such a place.
var waitLimit = 20 * time.Second

// Extract gives the text of a PDF in the order it is drawn: a line for each line,
// and " | " where a wide space is left in one. A text cut off at limit bytes says
// so. The errors say nothing of what the file holds.
func Extract(data []byte, limit int) (string, error) {
	if len(data) > maxFile {
		return "", errTooLarge
	}
	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find this program: %w", err)
	}
	select {
	case readers <- struct{}{}:
		defer func() { <-readers }()
	case <-time.After(waitLimit):
		return "", ErrBusy
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, self)
	// Nothing of this process's environment, which has its secrets.
	cmd.Env = []string{childEnv + "=" + strconv.Itoa(limit)}
	cmd.Stdin = bytes.NewReader(data)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		var ended *exec.ExitError
		if errors.As(err, &ended) || ctx.Err() != nil {
			return "", errUnread
		}
		return "", fmt.Errorf("start the PDF reader: %w", err)
	}
	text := strings.TrimSpace(strings.ToValidUTF8(out.String(), ""))
	if !legible(text) {
		return "", errIllegible
	}
	return text, nil
}

// The child is told apart here and not in main, so that a test binary that reads
// a PDF does not start its tests again.
func init() {
	limit, err := strconv.Atoi(os.Getenv(childEnv))
	if err != nil {
		return
	}
	out := os.Stdout
	// The library prints what it stumbles over.
	os.Stdout = nil
	debug.SetMaxStack(maxStack)
	limitSelf()
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	text, err := read(data, limit)
	if err != nil && text == "" {
		os.Exit(1)
	}
	if _, err := out.WriteString(text); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// legible is false of the numbers of glyphs that come of a font with no table of
// the letters they stand for.
func legible(text string) bool {
	bad, all := 0, 0
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		all++
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			bad++
		}
	}
	return bad*5 <= all
}
