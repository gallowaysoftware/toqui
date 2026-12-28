package email

import (
	"encoding/base64"
	"io"
	"maps"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/htmlindex"
)

// ParsedEmail is the useful content extracted from a raw RFC 822 message
// (or, when the input has no headers, a bare body). FromAddress is the
// lowercased, angle-bracket-stripped sender address — the key the poller
// uses to look up which Toqui user forwarded the booking.
type ParsedEmail struct {
	FromAddress string
	Subject     string
	Body        string // plain text: the message, then what is attached to it
	Busy        bool   // a PDF was not read, and may be if the mail is parsed again
}

// Text is what a booking is read from: the body, under the subject if it does
// not have that already, as a code or "Cancelled" may stand only there.
func (p ParsedEmail) Text() string {
	subject := forwardMark.ReplaceAllString(p.Subject, "")
	flat := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	if subject == "" || strings.Contains(flat(p.Body), flat(subject)) {
		return p.Body
	}
	return "Subject: " + subject + "\n\n" + p.Body
}

// forwardMark is what mail programs put before the subject of a reply or a
// forward, in the languages they are most often used in.
var forwardMark = regexp.MustCompile(`(?i)^(?:(?:fwd?|re|tr|wg|aw|rv|i|r|enc|vs|vb|sv|pd|odp|ynt|ilt|fs|转发|轉寄|転送|回复|回覆)\s*[:：]\s*)+`)

const (
	// maxBodyBytes caps the extracted body to keep a malicious or runaway
	// message from ballooning the AI parse request.
	maxBodyBytes = 200_000

	// maxPartBytes is as much of one text part as is read. Booking mails run to
	// some 300 KB of HTML.
	maxPartBytes = 2 << 20

	// maxDepth is how far in a part is read. A hand-crafted message can nest
	// thousands of multiparts, or of mails attached to mails. Real mail is 1–2
	// levels, and as many more for each mail attached to it.
	maxDepth = 12

	// maxParts is how many parts of a mail are read, those within others counted
	// too, but not pictures and the like. Each is compared with the ones beside it.
	maxParts = 100

	// maxPDFs is how many attached PDFs are read, and maxPDFText how much of
	// each: beside a ticket there may be pages of terms.
	maxPDFs    = 8
	maxPDFText = 15_000
)

// Parse extracts the sender, subject, and a plain-text body from a raw
// email. It is deliberately lenient: input that doesn't parse as a
// structured message (no headers) is treated as a bare plain-text body so
// pasted booking text still works. It never returns an error — the worst
// case is an empty body, which the caller treats as "nothing to ingest".
func Parse(raw string) ParsedEmail {
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		// Not a structured email — treat the whole thing as the body.
		return ParsedEmail{Body: tidy(raw)}
	}
	r := &mimeReader{pdfs: map[string]bool{}, events: map[string]bool{}}
	c := r.read(msg.Header, msg.Body, 0)
	if attached := len(strings.Join(c.attached, "")); attached > 0 {
		c.text = cut(c.text, max(maxBodyBytes/2, maxBodyBytes*4/5-attached))
	}
	body := cut(c.all(), maxBodyBytes*9/10)
	if !namesHour(body) {
		// Its times are often in UTC, and beside those of the mail would be
		// taken for a change or for another booking.
		for _, said := range slices.Sorted(maps.Keys(r.events)) {
			body += "\n\nCalendar entry:\n" + said
		}
	}
	return ParsedEmail{
		FromAddress: parseFromAddress(msg.Header.Get("From")),
		Subject:     decodeHeader(msg.Header.Get("Subject")),
		Body:        tidy(body),
		Busy:        r.busy,
	}
}

// SenderOf is the FromAddress Parse gives, without reading the body: anyone can
// send a mail, and only that of a known sender is worth opening its files for.
func SenderOf(raw string) string {
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	return parseFromAddress(msg.Header.Get("From"))
}

func decodeHeader(value string) string {
	dec := mime.WordDecoder{CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
		enc, err := htmlindex.Get(charset)
		if err != nil {
			return nil, err
		}
		return enc.NewDecoder().Reader(input), nil
	}}
	decoded, err := dec.DecodeHeader(value)
	if err != nil {
		decoded = value
	}
	return strings.Join(strings.Fields(printable(decoded)), " ")
}

// parseFromAddress pulls the bare address out of a From header value
// ("Delta <no-reply@delta.com>" → "no-reply@delta.com"), lowercased.
func parseFromAddress(header string) string {
	if header == "" {
		return ""
	}
	if addr, err := mail.ParseAddress(header); err == nil {
		return strings.ToLower(strings.TrimSpace(addr.Address))
	}
	// Fall back to the last <...> group, then the raw value.
	if i := strings.LastIndex(header, "<"); i >= 0 {
		if j := strings.Index(header[i:], ">"); j > 0 {
			return strings.ToLower(strings.TrimSpace(header[i+1 : i+j]))
		}
	}
	return strings.ToLower(strings.TrimSpace(header))
}

// undoEncoding undoes a Content-Transfer-Encoding.
func undoEncoding(raw, encoding string) string {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		if decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(raw))); err == nil {
			return string(decoded)
		}
	case "base64":
		return undoBase64(raw)
	}
	return raw
}

// undoBase64 decodes what there is: a part may be cut short, or have a line
// under it that a mail server added.
func undoBase64(raw string) string {
	clean := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(raw)
	if i := strings.IndexFunc(clean, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '+' && r != '/'
	}); i >= 0 {
		clean = clean[:i]
	}
	if len(clean)%4 == 1 {
		clean = clean[:len(clean)-1]
	}
	decoded, err := base64.RawStdEncoding.DecodeString(clean)
	if err != nil {
		return raw
	}
	return string(decoded)
}

// toUTF8 converts s from the named charset to UTF-8, so that non-UTF-8
// confirmations (latin-1, windows-1252, shift_jis, gb2312, …) don't reach the
// DB as invalid bytes. printable scrubs anything still invalid.
func toUTF8(s, name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "utf-8" || name == "utf8" {
		return s
	}
	enc, err := htmlindex.Get(name)
	if err != nil || name == "us-ascii" || name == "ascii" {
		if utf8.ValidString(s) {
			return s
		}
		// By what the HTML itself says, or else as windows-1252.
		enc, _, _ = charset.DetermineEncoding([]byte(s), "")
	}
	decoded, err := enc.NewDecoder().String(s)
	if err != nil {
		return s
	}
	return decoded
}

var blankLineRun = regexp.MustCompile(`\n[ \t]*\n([ \t]*\n)+`)

// collapseBlankLines trims trailing whitespace per line and squeezes runs
// of blank lines to a single blank line — HTML stripping leaves a lot of
// empty lines that waste AI tokens.
func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t\r")
	}
	joined := strings.Join(lines, "\n")
	joined = blankLineRun.ReplaceAllString(joined, "\n\n")
	return strings.TrimSpace(joined)
}

// tidy makes the text of a mail what is kept of it.
func tidy(s string) string {
	return cut(collapseBlankLines(printable(s)), maxBodyBytes)
}

func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}

// printable makes any space a plain one and leaves out what cannot be seen:
// the padding of a preheader, marks within a code, and NUL, which Postgres
// refuses, as it does invalid UTF-8.
func printable(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n", "\v", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n").
		Replace(strings.ToValidUTF8(s, "\uFFFD"))
	var before rune
	return strings.Map(func(r rune) rune {
		last := before
		before = r
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.Is(unicode.Zs, r):
			return ' '
		case r == '\u200c' || r == '\u200d':
			// Part of the spelling in Persian or Hindi, and of an emoji.
			if last < utf8.RuneSelf || unicode.IsSpace(last) {
				return -1
			}
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r), r == '\u034f':
			return -1
		}
		return r
	}, s)
}
