package email

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// stripHTML gives the text of an HTML mail about as it is laid out: a line for
// each block or table row, " | " between the cells of a row.
func stripHTML(input string) string {
	doc, err := html.Parse(strings.NewReader(input))
	if err != nil {
		return input
	}
	shown := htmlText{}.text(doc)
	// A preheader, or the same details again for another screen, unless it has
	// a date or a code that stands nowhere else.
	if all := (htmlText{hidden: true}).text(doc); !allIn(facts(all), facts(shown)) {
		return all
	}
	return shown
}

// htmlText writes HTML out as text, with what is not shown if hidden is set.
type htmlText struct{ hidden bool }

func (h htmlText) text(n *html.Node) string {
	var w lines
	h.children(&w, n, false)
	return strings.TrimSpace(w.sb.String())
}

func (h htmlText) children(w *lines, n *html.Node, pre bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		h.write(w, c, pre)
	}
}

func (h htmlText) write(w *lines, n *html.Node, pre bool) {
	switch n.Type {
	case html.TextNode:
		// Some senders escape twice.
		s := printable(html.UnescapeString(n.Data))
		if pre {
			w.asIs(s)
		} else {
			w.words(s)
		}
		return
	case html.ElementNode:
	default:
		h.children(w, n, pre)
		return
	}

	style := styleOf(n)
	if !h.hidden && notShown(n, style) {
		return
	}
	pre = pre || n.Data == "pre" || strings.Contains(style, "white-space:pre")
	switch n.Data {
	case "script", "style", "head", "title", "noscript", "template", "iframe", "svg", "object":
	case "br":
		if w.fresh {
			w.gap()
		}
		w.end()
	case "hr":
		w.gap()
	case "img":
		// An airline's name may stand only on its logo.
		if alt := attr(n, "alt"); strings.ContainsFunc(alt, unicode.IsLetter) {
			w.space = true
			w.words(alt)
			w.space = true
		}
	case "sup":
		// "8:20<sup>+1</sup>", "€45<sup>50</sup>".
		w.space = true
		h.children(w, n, pre)
	case "table":
		w.gap()
		h.table(w, n)
		w.gap()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		w.gap()
		h.children(w, n, pre)
		w.end()
	default:
		switch {
		case isBlockElement(n.Data) || strings.Contains(style, "display:block"):
			w.end()
			h.children(w, n, pre)
			w.end()
		case strings.Contains(style, "display:inline-block"):
			w.space = true
			h.children(w, n, pre)
			w.space = true
		default:
			h.children(w, n, pre)
		}
	}
}

var noHeight = regexp.MustCompile(`max-height:0(?:[^.\d]|$)`)

// notShown reports whether an element is hidden by its own style. A font-size
// of 0 does not say so: it is put on the cells around a layout's columns.
func notShown(n *html.Node, style string) bool {
	return strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") ||
		noHeight.MatchString(style) && strings.Contains(style, "overflow:hidden") ||
		slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "hidden" })
}

func styleOf(n *html.Node) string {
	return strings.ToLower(strings.Join(strings.Fields(attr(n, "style")), ""))
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// table writes a row of short cells as one line. Where a cell has several lines
// the table is there for the layout, and its cells follow one another.
func (h htmlText) table(w *lines, table *html.Node) {
	var rows [][]string
	used := map[int]bool{}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type != html.ElementNode, !h.hidden && notShown(c, styleOf(c)):
			case c.Data == "tr":
				row := h.row(c)
				for i, cell := range row {
					used[i] = used[i] || cell != ""
				}
				rows = append(rows, row)
			case c.Data == "thead", c.Data == "tbody", c.Data == "tfoot":
				walk(c)
			default:
				rows = append(rows, []string{h.text(c)})
				used[0] = true
			}
		}
	}
	walk(table)

	for _, row := range rows {
		var cells []string
		filled, layout := 0, false
		for i, cell := range row {
			if used[i] {
				cells = append(cells, cell)
			}
			if cell != "" {
				filled++
			}
			layout = layout || strings.Contains(cell, "\n")
		}
		w.end()
		if layout || filled < 2 {
			cells = slices.DeleteFunc(cells, func(c string) bool { return c == "" })
			w.block(strings.Join(cells, "\n"))
			continue
		}
		// An empty cell between others keeps its place under its heading.
		line := strings.Join(strings.Fields(strings.Join(cells, " | ")), " ")
		w.block(strings.TrimRight(line, " |"))
	}
}

// maxColumns is more than any mail's table has.
const maxColumns = 40

func (h htmlText) row(tr *html.Node) []string {
	var cells []string
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data != "td" && c.Data != "th" {
			continue
		}
		if !h.hidden && notShown(c, styleOf(c)) {
			continue
		}
		cells = append(cells, h.text(c))
		if span, err := strconv.Atoi(attr(c, "colspan")); err == nil {
			for range min(span, maxColumns-len(cells)+1) - 1 {
				cells = append(cells, "")
			}
		}
	}
	return cells
}

func isBlockElement(tag string) bool {
	switch tag {
	case "p", "div", "li", "ul", "ol", "dl", "dt", "dd", "section", "article", "header", "footer", "main", "nav", "aside",
		"blockquote", "pre", "address", "center", "form", "fieldset", "option", "figure", "figcaption", "caption":
		return true
	}
	return false
}

// lines is text written word by word, with the white space of HTML.
type lines struct {
	sb    strings.Builder
	space bool // before the next word
	fresh bool // since the last line ended
	begun bool
}

func (w *lines) words(s string) {
	if s == "" {
		return
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	w.space = w.space || unicode.IsSpace(first)
	for i, word := range strings.Fields(s) {
		w.space = w.space || i > 0
		w.word(word)
	}
	w.space = w.space || unicode.IsSpace(last)
}

func (w *lines) word(s string) {
	if w.space && w.begun && !w.fresh {
		w.sb.WriteByte(' ')
	}
	w.sb.WriteString(s)
	w.space, w.fresh, w.begun = false, false, true
}

// end ends the line, if there is one.
func (w *lines) end() {
	if w.begun && !w.fresh {
		w.sb.WriteByte('\n')
	}
	w.space, w.fresh = false, true
}

// gap leaves a line empty. Several in a row are made one by collapseBlankLines.
func (w *lines) gap() {
	w.end()
	if w.begun {
		w.sb.WriteByte('\n')
	}
}

func (w *lines) block(s string) {
	if s != "" {
		w.word(s)
		w.end()
	}
}

func (w *lines) asIs(s string) {
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			w.end()
		}
		if strings.TrimSpace(line) != "" {
			w.word(line)
		}
	}
}
