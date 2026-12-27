package chat

import (
	"regexp"
	"strings"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

const uncheckedPhones = "Not from your bookings or a search, so check it before you call: "

var (
	digitRun = regexp.MustCompile(`\+?\(?\d[\d ()./–‑\-]{5,}\d`)
	// A run of digits is a phone number if it starts like one, or if what is
	// before it says so: prices, years and opening hours are runs of digits too.
	startsAsPhone = regexp.MustCompile(`^(?:\+|\(?0)`)
	saysPhone     = regexp.MustCompile(`(?i)(?:tel|phone|call|dial|hotline|helpline|whatsapp|☎|📞|電話)[^\d\n]{0,25}$`)
	dateOrHours   = regexp.MustCompile(`^(?:\d{1,2}[./-]\d{1,2}[./-]\d{2,4}|\d{4}[./-]\d{1,2}[./-]\d{1,2}|\d{1,2}\.\d{2} ?[–‑-] ?\d{1,2}\.\d{2})(?:\D|$)`)
	// A search repeats what it was asked for, which the model may have made up.
	searchedFor = regexp.MustCompile(`"query":\s*"(?:\\.|[^"\\])*"`)
	notDigit    = regexp.MustCompile(`\D`)
)

func digitsOf(s string) string { return notDigit.ReplaceAllString(s, "") }

func phonesIn(text string) []string {
	var phones []string
	for _, at := range digitRun.FindAllStringIndex(text, -1) {
		run := strings.TrimRight(text[at[0]:at[1]], " ")
		if n := len(digitsOf(run)); n < 8 || n > 15 || dateOrHours.MatchString(run) {
			continue
		}
		if startsAsPhone.MatchString(run) || saysPhone.MatchString(text[:at[0]]) {
			phones = append(phones, run)
		}
	}
	return phones
}

// phoneNote names the phone numbers in a reply that nothing the model was given
// has: it makes them up, and they read like the ones it looked up.
func phoneNote(reply string, req *ai.ChatRequest, work []toolRun) string {
	phones := phonesIn(reply)
	if len(phones) == 0 {
		return ""
	}
	var known strings.Builder
	learn := func(text string) {
		for _, run := range digitRun.FindAllString(text, -1) {
			known.WriteString(digitsOf(run) + " ")
		}
	}
	learn(req.SystemPrompt)
	for _, m := range req.Messages {
		// What it said itself in this turn or an earlier one proves nothing.
		if m.Role != "assistant" {
			learn(m.Content)
		}
		for _, tr := range m.ToolResults {
			learn(searchedFor.ReplaceAllString(tr.Content, ""))
		}
	}
	for _, run := range work {
		learn(searchedFor.ReplaceAllString(run.result, ""))
	}
	var unchecked []string
	seen := map[string]bool{}
	for _, phone := range phones {
		// The same number is written with its country code or without.
		tail := digitsOf(phone)
		tail = tail[len(tail)-8:]
		if !seen[tail] && !strings.Contains(known.String(), tail) {
			unchecked = append(unchecked, phone)
		}
		seen[tail] = true
	}
	if len(unchecked) == 0 {
		return ""
	}
	return uncheckedPhones + strings.Join(unchecked, ", ")
}
