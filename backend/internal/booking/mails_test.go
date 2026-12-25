package booking

import (
	"slices"
	"strings"
	"testing"
)

func TestWithMail(t *testing.T) {
	long := func(c string) string { return strings.Repeat(c, 20000) }
	for _, tc := range []struct {
		name, had, mail string
		older           bool
		want            []string
	}{
		{"the first", "", "confirmation", false, []string{"confirmation"}},
		{"a later one", "confirmation", "seats", false, []string{"seats", "confirmation"}},
		{"an older one", "change" + mailMark + "seats", "confirmation", true, []string{"change", "seats", "confirmation"}},
		{"one it has, sent again", "seats" + mailMark + "confirmation", "confirmation\n", false, []string{"seats", "confirmation"}},
		{"too long together", long("b") + mailMark + long("a"), long("c"), false, []string{long("c"), long("a")}},
		{"both too long", long("a") + long("a"), long("b"), false, []string{long("b"), strings.Repeat("a", 30000-len(mailMark))}},
	} {
		if got := Mails(withMail(tc.had, tc.mail, tc.older)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %d mails, want %d", tc.name, len(got), len(tc.want))
		}
	}
}
