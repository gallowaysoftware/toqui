package pdftext

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ledongthuc/pdf"
)

// maxFormDepth bounds forms drawn within forms, which may go in a circle.
const maxFormDepth = 5

// read gives the text of a PDF up to where it cannot be read any further.
func read(data []byte, limit int) (text string, err error) {
	out := &page{limit: limit}
	defer func() {
		text = out.sb.String()
		switch r := recover(); {
		case r == nil:
		case errors.Is(asError(r), errFull):
			text += cutMark
		default:
			err = asError(r)
		}
	}()
	if i := bytes.LastIndex(data, []byte("%%EOF")); i >= 0 {
		// The library wants it at the very end.
		data = data[:i+len("%%EOF")]
	}
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	for n := 1; n <= min(r.NumPage(), maxPages); n++ {
		out.page(r.Page(n))
	}
	return "", nil
}

func asError(r any) error {
	if err, ok := r.(error); ok {
		return err
	}
	return fmt.Errorf("%v", r)
}

const cutMark = "\n[... the rest of the PDF is left out ...]"

var errFull = errors.New("enough text")

// matrix is the a, b, c, d, e and f of a PDF's coordinate change.
type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) times(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

type state struct {
	page               matrix
	font               *font
	size, chars, words float64
	stretch, lead      float64
}

// page writes out what is drawn, with the space that is left between.
type page struct {
	sb    strings.Builder
	limit int
	last  drawn
	begun bool
	// from is where the line, or its last column, begins.
	from float64
}

// drawn is a text on the page: where it begins and ends on its line, where that
// line is, and the size of the letters.
type drawn struct {
	text                     string
	begin, end, across, size float64
}

func (p *page) page(pg pdf.Page) {
	defer func() {
		// A page that breaks off keeps what came before, and the next is read.
		if r := recover(); r != nil && errors.Is(asError(r), errFull) {
			panic(r)
		}
	}()
	p.begun = false
	if p.sb.Len() > 0 {
		p.write("\n\n")
	}
	if pg.V.IsNull() || pg.V.Key("Contents").IsNull() {
		return
	}
	p.draw(pg.V.Key("Contents"), pg.Resources(), identity, 0)
}

func (p *page) write(s string) {
	if p.sb.Len()+len(s) > p.limit {
		p.sb.WriteString(s[:p.limit-p.sb.Len()])
		panic(errFull)
	}
	p.sb.WriteString(s)
}

func (p *page) draw(stream, resources pdf.Value, at matrix, depth int) {
	s := state{page: at, stretch: 1}
	var saved []state
	text, line := identity, identity
	fonts := map[string]*font{}

	next := func(x, y float64) {
		line = matrix{1, 0, 0, 1, x, y}.times(line)
		text = line
	}
	show := func(raw string) {
		if s.font == nil {
			return
		}
		width := s.font.width(raw)/1000*s.size + float64(s.font.count(raw))*s.chars + float64(strings.Count(raw, " "))*s.words
		width *= s.stretch
		p.show(s.font.enc.Decode(raw), text.times(s.page), s.size, width)
		text = matrix{1, 0, 0, 1, width, 0}.times(text)
	}

	pdf.Interpret(stream, func(stk *pdf.Stack, op string) {
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		num := func(i int) float64 {
			if i < len(args) {
				return args[i].Float64()
			}
			return 0
		}
		numbers := func() matrix { return matrix{num(0), num(1), num(2), num(3), num(4), num(5)} }
		switch op {
		case "q":
			saved = append(saved, s)
		case "Q":
			if len(saved) > 0 {
				s, saved = saved[len(saved)-1], saved[:len(saved)-1]
			}
		case "cm":
			s.page = numbers().times(s.page)
		case "BT":
			text, line = identity, identity
		case "Tf":
			if len(args) < 2 {
				return
			}
			name := args[0].Name()
			if fonts[name] == nil {
				fonts[name] = newFont(resources.Key("Font").Key(name))
			}
			s.font, s.size = fonts[name], num(1)
		case "Tc":
			s.chars = num(0)
		case "Tw":
			s.words = num(0)
		case "Tz":
			s.stretch = num(0) / 100
		case "TL":
			s.lead = num(0)
		case "Td":
			next(num(0), num(1))
		case "TD":
			s.lead = -num(1)
			next(num(0), num(1))
		case "Tm":
			line = numbers()
			text = line
		case "T*":
			next(0, -s.lead)
		case "Tj", "'", "\"":
			if op != "Tj" {
				next(0, -s.lead)
			}
			if op == "\"" {
				s.words, s.chars = num(0), num(1)
			}
			if len(args) > 0 {
				show(args[len(args)-1].RawString())
			}
		case "TJ":
			if len(args) == 0 {
				return
			}
			for i := range args[0].Len() {
				v := args[0].Index(i)
				if v.Kind() == pdf.String {
					show(v.RawString())
				} else {
					text = matrix{1, 0, 0, 1, -v.Float64() / 1000 * s.size * s.stretch, 0}.times(text)
				}
			}
		case "Do":
			if len(args) == 0 || depth == maxFormDepth {
				return
			}
			form := resources.Key("XObject").Key(args[0].Name())
			if form.Key("Subtype").Name() != "Form" {
				return
			}
			its := form.Key("Resources")
			if its.IsNull() {
				its = resources
			}
			place := identity
			if m := form.Key("Matrix"); m.Len() == len(place) {
				for i := range place {
					place[i] = m.Index(i).Float64()
				}
			}
			p.draw(form, its, place.times(s.page), depth+1)
		}
	})
}

// show writes a text after the one before it: close by, a word further, in
// another column, or on another line. Letters may each be placed by themselves.
func (p *page) show(s string, at matrix, size, width float64) {
	if s == "" {
		return
	}
	scale := math.Hypot(at[0], at[1])
	if scale == 0 {
		return
	}
	// The line runs in whatever direction the text does.
	dx, dy := at[0]/scale, at[1]/scale
	begin := at[4]*dx + at[5]*dy
	now := drawn{text: s, begin: begin, end: begin + width*scale, across: at[5]*dx - at[4]*dy, size: math.Abs(size) * math.Hypot(at[2], at[3])}

	em, gap := max(now.size, p.last.size), now.begin-p.last.end
	sameLine := p.begun && math.Abs(now.across-p.last.across) <= em*0.6
	switch {
	case !p.begun:
		p.from = now.begin
	case sameLine && s == p.last.text && math.Abs(now.begin-p.last.begin) < em*0.1:
		// Drawn twice to look bold.
		return
	case !sameLine || now.begin < p.from-em:
		p.write("\n")
		p.from = now.begin
	case gap > em*1.2:
		p.write(" | ")
		p.from = now.begin
	case gap > em*0.15:
		p.write(" ")
	}
	// One that begins before the last ended is of a font that gives no widths.
	p.write(s)
	p.last, p.begun = now, true
}
