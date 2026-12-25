package booking

import (
	"slices"
	"strings"
)

// mailMark stands between the mails kept in a booking's raw_source: the last
// one taken first, one issued before those taken last.
const mailMark = "\n\n===== Earlier mail =====\n\n"

// maxRawSource is as much text as one pasted mail may have.
const maxRawSource = 50000

// Mails gives the texts a booking was read from, in the order they are kept.
func Mails(rawSource string) []string {
	if strings.TrimSpace(rawSource) == "" {
		return nil
	}
	return strings.Split(rawSource, mailMark)
}

// withMail adds a mail to a booking's raw_source. One it already has stays
// where it is. Where they are too long together, those between the first
// and the last go, and then the end of the last: that one is most often the
// confirmation, with what no later mail says again.
func withMail(rawSource, mail string, older bool) string {
	had := Mails(rawSource)
	for _, m := range had {
		if strings.TrimSpace(m) == strings.TrimSpace(mail) {
			return rawSource
		}
	}
	at := 0
	if older {
		at = len(had)
	}
	mails := slices.Insert(had, at, mail)
	joined := strings.Join(mails, mailMark)
	for len([]rune(joined)) > maxRawSource && len(mails) > 2 {
		mails = append(mails[:len(mails)-2], mails[len(mails)-1])
		joined = strings.Join(mails, mailMark)
	}
	if all := []rune(joined); len(all) > maxRawSource {
		return string(all[:maxRawSource])
	}
	return joined
}
