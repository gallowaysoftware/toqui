package email

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/mail"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/gallowaysoftware/toqui/backend/internal/pdftext"
)

// content is what one part of a mail has to read.
type content struct {
	text     string
	html     bool     // text was HTML
	attached []string // the text of files and mails attached to it
}

// said is a content with its words, which take a while to find.
type said struct {
	content
	words, facts map[string]bool
}

func saying(parts []content) []said {
	all := make([]said, len(parts))
	for i, p := range parts {
		words := wordsOf(p.text)
		all[i] = said{p, words, factsIn(words)}
	}
	return all
}

func (c content) all() string {
	return strings.Join(append([]string{c.text}, c.attached...), "\n\n")
}

// mimeReader reads the parts of one mail.
type mimeReader struct {
	pdfs   map[string]bool // those read, which some mails attach to two parts
	events map[string]bool // what its calendar files say
	parts  int             // read so far
	busy   bool            // a PDF was left unread as others were being read
}

type header interface{ Get(key string) string }

// boundary finds one that should have been in quotes and was not.
var boundary = regexp.MustCompile(`(?i)boundary="?([^";\s]+)`)

func (r *mimeReader) read(h header, body io.Reader, depth int) content {
	r.parts++
	if r.parts > maxParts || depth > maxDepth {
		slog.Warn("email: more parts than are read", "part", r.parts, "depth", depth)
		return content{}
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil && kind == "" {
		kind = "text/plain"
	}
	if m := boundary.FindStringSubmatch(h.Get("Content-Type")); err != nil && m != nil {
		params = map[string]string{"boundary": m[1]}
	}
	_, disposition, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := decodeHeader(disposition["filename"])
	if name == "" {
		name = decodeHeader(params["name"])
	}
	encoding := h.Get("Content-Transfer-Encoding")
	ext := strings.ToLower(path.Ext(name))

	switch {
	case strings.HasPrefix(kind, "multipart/"):
		return r.multipart(kind, body, params["boundary"], depth)
	case kind == "application/pdf", kind == "application/x-pdf", ext == ".pdf":
		return r.pdf(name, body, encoding)
	case kind == "message/rfc822", kind == "message/global", ext == ".eml":
		return r.mail(body, encoding, depth)
	case kind == "text/calendar", kind == "application/ics", ext == ".ics":
		b, _ := io.ReadAll(io.LimitReader(body, maxPartBytes))
		if said := events(toUTF8(undoEncoding(string(b), encoding), params["charset"])); said != "" {
			r.events[said] = true
		}
		return content{}
	case kind == "text/plain", kind == "text/html", kind == "application/octet-stream" && (ext == ".html" || ext == ".htm"),
		strings.HasPrefix(kind, "text/") && depth == 0:
		b, _ := io.ReadAll(io.LimitReader(body, maxPartBytes))
		c := content{text: printable(toUTF8(undoEncoding(string(b), encoding), params["charset"])), html: kind != "text/plain"}
		if kind == "text/html" || ext == ".html" || ext == ".htm" {
			c.text = stripHTML(c.text)
		}
		return c
	}
	r.parts--
	return content{}
}

func (r *mimeReader) multipart(kind string, body io.Reader, between string, depth int) content {
	if between == "" {
		return content{}
	}
	var parts []content
	var attached []string
	for mr := multipart.NewReader(body, between); r.parts <= maxParts; {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		c := r.read(part.Header, part, depth+1)
		attached = append(attached, c.attached...)
		if strings.TrimSpace(c.text) != "" {
			parts = append(parts, c)
		}
	}
	var c content
	if kind == "multipart/alternative" {
		c = oneOf(saying(parts))
	} else {
		c = together(saying(parts))
	}
	c.attached = attached
	return c
}

// oneOf picks from the versions a mail gives of the same text. That is the
// plain one, unless it has less than half of the dates, times, codes and
// prices of the HTML one, as "View this mail in your browser" has.
func oneOf(versions []said) content {
	var plain, rich said
	for _, v := range versions {
		switch {
		case v.html:
			rich = v
		case plain.text == "":
			plain = v
		}
	}
	if plain.text == "" || rich.text != "" && 2*len(plain.facts) < len(rich.facts) {
		return rich.content
	}
	return plain.content
}

// together joins parts that follow one another, such as what the traveler wrote
// over a mail and that mail. Some senders put a plain and an HTML version of one
// text there too, which would read as two bookings.
func together(parts []said) content {
	var c content
	var texts []string
	for i, p := range parts {
		again := false
		for j, o := range parts {
			again = again || i != j && !p.html && o.html && p.again(o)
		}
		if !again {
			texts = append(texts, p.text)
			c.html = c.html || p.html
		}
	}
	c.text = strings.Join(texts, "\n\n")
	return c
}

// pdf reads an attached PDF. Tickets and vouchers often stand only there.
func (r *mimeReader) pdf(name string, body io.Reader, encoding string) content {
	b, _ := io.ReadAll(body)
	data := undoEncoding(string(b), encoding)
	if r.pdfs[data] || r.busy {
		return content{}
	}
	if len(r.pdfs) == maxPDFs {
		slog.Warn("email: more PDFs attached than are read", "read", maxPDFs)
		return content{}
	}
	r.pdfs[data] = true
	text, err := pdftext.Extract([]byte(data), maxPDFText)
	r.busy = r.busy || errors.Is(err, pdftext.ErrBusy)
	if err != nil {
		slog.Warn("email: an attached PDF could not be read", "bytes", len(data), "error", err)
	}
	if strings.TrimSpace(text) == "" {
		return content{}
	}
	return content{attached: []string{"Attached: " + name + "\n" + text}}
}

// mail reads a mail attached to another. Its header is that of the mail itself,
// so its Date is when the booking was mailed.
func (r *mimeReader) mail(body io.Reader, encoding string, depth int) content {
	if strings.EqualFold(strings.TrimSpace(encoding), "base64") || strings.EqualFold(strings.TrimSpace(encoding), "quoted-printable") {
		b, _ := io.ReadAll(body)
		body = strings.NewReader(undoEncoding(string(b), encoding))
	}
	msg, err := mail.ReadMessage(body)
	if err != nil {
		return content{}
	}
	var sb strings.Builder
	sb.WriteString("---------- Forwarded message ---------")
	for _, key := range []string{"From", "Date", "Subject"} {
		if value := decodeHeader(msg.Header.Get(key)); value != "" {
			sb.WriteString("\n" + key + ": " + value)
		}
	}
	c := r.read(msg.Header, msg.Body, depth+1)
	return content{attached: append([]string{sb.String() + "\n\n" + c.text}, c.attached...)}
}

var address = regexp.MustCompile(`(?:https?://|www\.)\S+`)

func wordsOf(text string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.Fields(address.ReplaceAllString(text, " ")) {
		if w = strings.TrimFunc(strings.ToLower(w), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }); w != "" {
			words[w] = true
		}
	}
	return words
}

// facts are the words with a digit in them: dates, times, codes and prices.
func facts(text string) map[string]bool { return factsIn(wordsOf(text)) }

func factsIn(words map[string]bool) map[string]bool {
	facts := map[string]bool{}
	for w := range words {
		if strings.ContainsFunc(w, unicode.IsDigit) {
			facts[w] = true
		}
	}
	return facts
}

func allIn(words, other map[string]bool) bool {
	for w := range words {
		if !other[w] {
			return false
		}
	}
	return true
}

// again reports whether a text is another one again. A few words that are in the
// other as well may still be a note about it.
func (s said) again(other said) bool {
	missing := 0
	for w := range s.words {
		if !other.words[w] {
			missing++
		}
		if missing*10 > len(s.words) {
			return false
		}
	}
	return len(s.words) >= 12 && allIn(s.facts, other.facts)
}
