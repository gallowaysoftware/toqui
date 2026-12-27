package chat

import (
	"regexp"
	"slices"
	"strings"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

const uncheckedPhones = "Not from your bookings or a search, so check it before you call: "

var (
	digitRun = regexp.MustCompile(`(?:\+\d{1,3}[ .-]?)?(?:\(\d{1,5}\)[ .-]?)?(?:0\d{1,4}/)?\d+(?:[ .-]\d+)*`)
	// A run of digits is a phone number if it starts like one, or if the word
	// before it says so: prices and years are runs of digits too.
	startsAsPhone = regexp.MustCompile(`^(?:\+|0|\(0\d{1,4}\)|\(\d{2,3}\))`)
	saysPhone     = regexp.MustCompile(`(?i)(?:\b(?:tel|telephone|phone|call|dial|hotline|helpline|whatsapp)\b|☎|📞|電話)[^\d\n]{0,20}$`)
	dateOrHours   = regexp.MustCompile(`^(?:\d{1,2}\.\d{1,2}\.\d{2}-|(?:\d{1,2}[./-]\d{1,2}[./-]\d{4}|\d{4}[./-]\d{1,2}[./-]\d{1,2}|(?:\d{1,2}\.)?\d{1,2}-\d{1,2}\.\d{1,2}\.\d{2,4}|\d{1,2}\.\d{2}[ -]\d{1,2}\.\d{2})(?:\D|$)|(?:[01]\d|2[0-4])[0-5]\d-(?:[01]\d|2[0-4])[0-5]\d$)`)
	pricedIn      = regexp.MustCompile(`^ ?(?:yen|won|euros?|dollars|(?:JPY|KRW|CNY|TWD|HKD|SGD|THB|USD|CAD|AUD|NZD|EUR|GBP|CHF|SEK|NOK|DKK|ISK|MXN)\b|[€£$¥₩円원])`)
	digits        = regexp.MustCompile(`\d+`)
)

const (
	minPhone = 8 // digits of a number that is checked
	maxPhone = 15
	// Without the zero or the country code, the least that tells two apart.
	minSame = 7
	// With fewer, what is left without its last group is the start of a number.
	wholePhone = 10
)

// plainDigits writes the spaces, hyphens and digits of other scripts as ASCII.
func plainDigits(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\u00a0', r == '\u202f', r == '\u2009', r == '\u3000':
			return ' '
		case r >= '\u2010' && r <= '\u2015', r == '\u2212', r == '\uff0d', r == '\u30fc':
			return '-'
		case r >= '\uff10' && r <= '\uff19':
			return '0' + r - '\uff10'
		case r == '\uff0b':
			return '+'
		case r == '\uff08':
			return '('
		case r == '\uff09':
			return ')'
		}
		return r
	}, text)
}

// numbersIn is every number that groups of digits side by side can make: where
// a phone number ends and the next figure begins is not to be seen.
func numbersIn(run string) []string {
	groups := digits.FindAllString(run, -1)
	var all []string
	for i := range groups {
		number := ""
		for _, g := range groups[i:] {
			if number += g; len(number) > maxPhone+3 {
				break
			}
			if len(number) >= minSame {
				all = append(all, strings.TrimLeft(number, "0"))
			}
		}
	}
	return all
}

// readings is the number that a run is, and those it is if the last one or two
// of its groups are the next figure in the sentence.
func readings(run string, starts bool) []string {
	groups := digits.FindAllString(run, -1)
	all := []string{strings.TrimLeft(strings.Join(groups, ""), "0")}
	for n := len(groups) - 1; n > 0 && n >= len(groups)-2; n-- {
		number := strings.Join(groups[:n], "")
		// A number that starts like none is a short one, with no area code.
		if len(number) >= wholePhone || !starts && n == len(groups)-1 && len(groups[n]) < 3 && len(number) >= minPhone {
			all = append(all, strings.TrimLeft(number, "0"))
		}
	}
	return all
}

// samePhone compares numbers with or without a country code.
func samePhone(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= minSame && strings.HasSuffix(b, a)
}

// phoneNote names the phone numbers in a reply that nothing the model was given
// has: it makes them up, and they read like the ones it looked up.
func phoneNote(reply string, req *ai.ChatRequest, work []toolRun) string {
	reply = plainDigits(reply)
	var phones []string
	for _, at := range digitRun.FindAllStringIndex(reply, -1) {
		run := reply[at[0]:at[1]]
		if len(strings.Join(digits.FindAllString(run, -1), "")) >= minPhone && !dateOrHours.MatchString(run) &&
			(startsAsPhone.MatchString(run) || saysPhone.MatchString(reply[:at[0]]) && !pricedIn.MatchString(reply[at[1]:])) {
			phones = append(phones, run)
		}
	}
	if len(phones) == 0 {
		return ""
	}
	var known []string
	learn := func(text string) {
		for _, run := range digitRun.FindAllString(plainDigits(text), -1) {
			known = append(known, numbersIn(run)...)
		}
	}
	learn(req.SystemPrompt)
	for _, m := range req.Messages {
		// What it said itself in this turn or an earlier one proves nothing.
		if m.Role != "assistant" {
			learn(m.Content)
		}
		for _, block := range m.ContentBlocks {
			if block.Type != "text" {
				return "" // it may have read the number off a photo
			}
			learn(block.Text)
		}
		for _, tr := range m.ToolResults {
			learn(tr.Content)
		}
	}
	for _, run := range work {
		learn(run.result)
	}
	var unchecked []string
	for _, phone := range phones {
		if !slices.ContainsFunc(readings(phone, startsAsPhone.MatchString(phone)), func(n string) bool {
			return slices.ContainsFunc(known, func(k string) bool { return samePhone(n, k) })
		}) && !slices.Contains(unchecked, phone) {
			unchecked = append(unchecked, phone)
		}
	}
	if len(unchecked) == 0 {
		return ""
	}
	return uncheckedPhones + strings.Join(unchecked, ", ")
}
