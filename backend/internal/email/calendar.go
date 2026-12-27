package email

import (
	"regexp"
	"strings"
	"time"
)

var (
	folded  = regexp.MustCompile(`\r?\n[ \t]`)
	escaped = strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\\`, `\`)
	hour    = regexp.MustCompile(`(?i)\d\s?[:.h]\s?[0-5]\d\b|\d\s?[ap]\.?m\b`)
	sent    = regexp.MustCompile(`(?im)^[>*\s]*(?:date|sent|datum|gesendet|envoyé|fecha|enviado|data|inviato|verzonden|日期|日時|送信日時)\s*:.*$`)
)

// namesHour reports whether a mail says what time anything is, but for when it
// was sent.
func namesHour(text string) bool {
	return hour.MatchString(sent.ReplaceAllString(text, ""))
}

// events gives what the events of a calendar file say, or "" if it has none.
func events(ics string) string {
	var sb strings.Builder
	inside := 0
	for line := range strings.Lines(folded.ReplaceAllString(ics, "")) {
		head, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		name, _, _ := strings.Cut(strings.ToUpper(head), ";")
		switch {
		case name == "BEGIN" && (inside > 0 || strings.EqualFold(value, "VEVENT")):
			inside++
		case name == "END" && inside > 0:
			inside--
		case inside != 1:
			// An alarm within an event, or what is outside of any.
		case name == "SUMMARY", name == "LOCATION", name == "DESCRIPTION":
			sb.WriteString("\n" + escaped.Replace(value))
		case name == "DTSTART":
			if at := eventTime(value); at != "" {
				sb.WriteString("\nStarts: " + at)
			}
		case name == "DTEND" && strings.Contains(value, "T") && !strings.HasSuffix(value, "Z"):
			// The end of whole days is the day after, or not, as the sender
			// understood it.
			sb.WriteString("\nEnds: " + eventTime(value))
		}
	}
	return strings.TrimSpace(sb.String())
}

// eventTime gives a time as it is on the clock there. One in UTC is not, and the
// parser takes it for that however it is written, so of such a one there is only
// the date, where it is the same from Vancouver to Tokyo.
func eventTime(value string) string {
	if at, err := time.Parse("20060102T150405Z", value); err == nil {
		if at.Hour() < 8 || at.Hour() >= 15 {
			return ""
		}
		return at.Format(time.DateOnly)
	}
	if at, err := time.Parse("20060102T150405", value); err == nil {
		return at.Format("2006-01-02 15:04")
	}
	if at, err := time.Parse("20060102", value); err == nil {
		return at.Format(time.DateOnly)
	}
	return ""
}
