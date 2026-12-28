package pdftext

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
)

func document(t *testing.T, draw func(doc *fpdf.Fpdf)) []byte {
	t.Helper()
	doc := fpdf.New("P", "mm", "A4", "")
	doc.SetFont("Helvetica", "", 11)
	draw(doc)
	var out bytes.Buffer
	if err := doc.Output(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestExtract_KeepsCellsAndLinesApart(t *testing.T) {
	got, err := Extract(document(t, func(doc *fpdf.Fpdf) {
		doc.AddPage()
		doc.Cell(40, 6, "Hotel")
		doc.Cell(40, 6, "Caf\xe9 Example")
		doc.Ln(8)
		doc.Cell(40, 6, "Check-in")
		doc.Cell(20, 6, "10:05")
		doc.Cell(20, 6, "12:30")
		doc.AddPage()
		doc.Cell(40, 6, "Code")
		doc.SetFont("Helvetica", "B", 11)
		// As a bold font that is none is drawn.
		doc.Text(60, 14, "K7PL2M")
		doc.Text(60.1, 14, "K7PL2M")
	}), 1000)
	if want := "Hotel | Café Example\nCheck-in | 10:05 | 12:30\n\nCode | K7PL2M"; err != nil || got != want {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

// Letters and words are placed in many ways, by the program that wrote the file.
func TestExtract_Placement(t *testing.T) {
	for drawn, want := range map[string]string{
		`(K7) Tj (PL2M) Tj`:                    "K7PL2M",
		`[(Y)80(our)-300(ticket)] TJ`:          "Your ticket",
		`(1) Tj 6 0 Td (0:05) Tj`:              "10:05",
		`(YOW) Tj 60 0 Td (CUN) Tj`:            "YOW | CUN",
		`(YOW) Tj 0 -14 Td (CUN) Tj`:           "YOW\nCUN",
		`14 TL (YOW) Tj (CUN) ' T* (LIS) Tj`:   "YOW\nCUN\nLIS",
		`(8:20) Tj 5 Ts 26 3 Td (+1) Tj`:       "8:20 +1",
		`0 1 -1 0 300 50 Tm (Up) Tj (hill) Tj`: "Uphill",
		`(Code) Tj ET q 1 0 0 1 90 0 cm BT /F1 12 Tf 50 700 Td (K7PL2M) Tj ET Q BT`: "Code | K7PL2M",
		`(In a form) Tj ET /X Do BT`:         "In a form\nSeat 14C",
		`(Kept) Tj ET BI /W 1 ID )))) EI BT`: "Kept",
	} {
		file := file("BT /F1 12 Tf 50 700 Td " + drawn + " ET")
		if got, err := Extract(file, 1000); err != nil || got != want {
			t.Errorf("%s: got %q (%v), want %q", drawn, got, err, want)
		}
	}
}

// file is a PDF of one page with a content stream and a form X.
func file(content string) []byte {
	var out bytes.Buffer
	var at []int
	object := func(format string, args ...any) {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n"+format+"\nendobj\n", append([]any{len(at)}, args...)...)
	}
	out.WriteString("%PDF-1.4\n")
	font := "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>>>"
	form := "BT /F1 12 Tf 50 600 Td (Seat 14C) Tj ET /X Do"
	object("<</Type/Catalog/Pages 2 0 R>>")
	object("<</Type/Pages/Count 1/Kids[3 0 R]>>")
	object("<</Type/Page/Parent 2 0 R/Contents 4 0 R/Resources<<%s/XObject<</X 5 0 R>>>>>>", font)
	object("<</Length %d>>\nstream\n%s\nendstream", len(content), content)
	object("<</Subtype/Form/Length %d/Resources<<%s>>>>\nstream\n%s\nendstream", len(form), font, form)
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, o := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(at)+1, start)
	return out.Bytes()
}

func TestExtract_StopsAtTheLimit(t *testing.T) {
	got, err := Extract(document(t, func(doc *fpdf.Fpdf) {
		doc.AddPage()
		for range 100 {
			doc.Cell(40, 6, "Terms of carriage")
			doc.Ln(2)
		}
	}), 200)
	if err != nil || !strings.HasSuffix(got, cutMark) || len(got) > 200+len(cutMark) {
		t.Errorf("got %q (%v)", got, err)
	}
}

// Each of these ends the process that reads it, in a way that nothing in it
// could recover from.
func TestExtract_SurvivesHostileFiles(t *testing.T) {
	xref := func(dict string) []byte {
		var rows bytes.Buffer
		w := zlib.NewWriter(&rows)
		// Object 1 is said to be in the object stream 1.
		_, _ = w.Write([]byte{0, 0, 0, 0, 0, 255, 255, 2, 0, 0, 0, 1, 0, 0, 2, 0, 0, 0, 1, 0, 1})
		_ = w.Close()
		head := "%PDF-1.5\n"
		return fmt.Appendf(nil, "%s7 0 obj\n<</Type/XRef/W[1 4 2]/Root 1 0 R/Filter/FlateDecode/Length %d%s>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF",
			head, rows.Len(), dict, rows.String(), len(head))
	}
	for name, file := range map[string][]byte{
		"recursion without end": xref("/Size 3"),
		"a table of 144 GB":     xref("/Size 3000000000/Index[2900000000 1]"),
		"arrays in arrays":      file(strings.Repeat("[", 3_000_000)),
		"nothing":               nil,
		"no PDF":                []byte("PK\x03\x04"),
	} {
		if text, err := Extract(file, 1000); !errors.Is(err, errUnread) || text != "" {
			t.Errorf("%s: got %q, %v, want %v", name, text, err, errUnread)
		}
	}
	if _, err := Extract(make([]byte, maxFile+1), 1000); !errors.Is(err, errTooLarge) {
		t.Errorf("too large: got %v", err)
	}
}

func TestLegible(t *testing.T) {
	for text, want := range map[string]bool{
		"":                          true,
		"Réservation 予約 10:05":      true,
		"\x01\x02\x03 \x04\x05 10":  false,
		"\uFFFD\uFFFD\uFFFD\uFFFDa": false,
	} {
		if got := legible(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

func TestExtract_WaitsItsTurn(t *testing.T) {
	doc := document(t, func(doc *fpdf.Fpdf) {
		doc.AddPage()
		doc.Cell(40, 6, "Hotel")
	})
	for range cap(readers) {
		readers <- struct{}{}
	}
	defer func(was time.Duration) { waitLimit = was }(waitLimit)
	waitLimit = 10 * time.Millisecond
	if _, err := Extract(doc, 1000); !errors.Is(err, ErrBusy) {
		t.Errorf("got %v, want ErrBusy", err)
	}
	for range cap(readers) {
		<-readers
	}
	if got, err := Extract(doc, 1000); got != "Hotel" || err != nil {
		t.Errorf("got %q (%v)", got, err)
	}
}
