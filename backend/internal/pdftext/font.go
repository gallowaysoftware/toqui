package pdftext

import (
	"cmp"
	"strings"

	"github.com/ledongthuc/pdf"
)

// font is a font of the file, read once: the library reads the file again each
// time it is asked for a width.
type font struct {
	enc    pdf.TextEncoding
	widths map[int]float64
	usual  float64 // of what has no width of its own, if known
	times  bool
	wide   bool // two bytes to a letter
}

func newFont(v pdf.Value) *font {
	f := &font{enc: pdf.Font{V: v}.Encoder(), widths: map[int]float64{}}
	name := v.Key("BaseFont").Name()
	f.times = strings.Contains(name, "Times")
	if strings.Contains(name, "Courier") {
		f.usual = 600
	}
	if v.Key("Subtype").Name() != "Type0" {
		first := int(v.Key("FirstChar").Int64())
		widths := v.Key("Widths")
		for i := range widths.Len() {
			f.widths[first+i] = widths.Index(i).Float64()
		}
		return f
	}
	f.wide = true
	its := v.Key("DescendantFonts").Index(0)
	f.usual = 1000
	if dw := its.Key("DW"); !dw.IsNull() {
		f.usual = dw.Float64()
	}
	// Either "c [w1 w2 ...]" or "first last w", in any order.
	w := its.Key("W")
	for i := 0; i+1 < w.Len(); {
		first := int(w.Index(i).Int64())
		if list := w.Index(i + 1); list.Kind() == pdf.Array {
			for j := range list.Len() {
				f.widths[first+j] = list.Index(j).Float64()
			}
			i += 2
			continue
		}
		for c := first; c <= min(int(w.Index(i+1).Int64()), 0xFFFF); c++ {
			f.widths[c] = w.Index(i + 2).Float64()
		}
		i += 3
	}
	return f
}

func (f *font) count(raw string) int {
	if f.wide {
		return len(raw) / 2
	}
	return len(raw)
}

func (f *font) width(raw string) float64 {
	total := 0.0
	for i := range f.count(raw) {
		c := 0
		if f.wide {
			c = int(raw[2*i])<<8 | int(raw[2*i+1])
		} else {
			c = int(raw[i])
		}
		if w, ok := f.widths[c]; ok {
			total += w
		} else {
			total += cmp.Or(f.usual, f.guessedWidth(c))
		}
	}
	return total
}

// guessedWidth is about that of a letter in Helvetica or Times. The fonts every
// reader has, these among them, are often used without giving their widths.
func (f *font) guessedWidth(c int) float64 {
	width := 550.0
	switch {
	case c < 0x80 && strings.ContainsRune(" !'()*,-./:;I[]`fijlrt|", rune(c)):
		width = 290
	case c == 'm', c == 'w', c == 'M', c == 'W', c == '@', c == '%':
		width = 850
	case c >= 'A' && c <= 'Z':
		width = 680
	}
	if f.times {
		width *= 0.88
	}
	return width
}
