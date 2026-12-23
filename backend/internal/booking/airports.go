package booking

import (
	"regexp"
	"strings"
)

var (
	bracketedCode = regexp.MustCompile(`\(([A-Z]{3})\)`)
	codeThenName  = regexp.MustCompile(`^([A-Z]{3})\s+[-–—]\s+\S`)
	nameThenCode  = regexp.MustCompile(`\S\s+[-–—]\s+([A-Z]{3})$`)
)

// sameAirport reports whether a and b name one airport: by the code a text
// sets apart, else by the whole text, ignoring case. Two blanks do not.
func sameAirport(a, b string) bool {
	a, b = airportKey(a), airportKey(b)
	return a != "" && a == b
}

// airportKey trusts three capitals as a code only as the one code in brackets
// ("Ottawa (YOW)") or set off by a dash ("YOW - Ottawa"); a bare code is its
// own whole text. A lone word of three capitals is as often a country or an
// airline ("Toronto, CAN", "KLM Amsterdam"), and reading it as a code makes
// one airport of two.
func airportKey(airport string) string {
	airport = strings.TrimSpace(airport)
	if m := bracketedCode.FindAllStringSubmatch(airport, -1); len(m) == 1 {
		return m[0][1]
	}
	first, last := codeThenName.FindStringSubmatch(airport), nameThenCode.FindStringSubmatch(airport)
	switch {
	case first != nil && last == nil:
		return first[1]
	case last != nil && first == nil:
		return last[1]
	}
	return strings.ToUpper(airport)
}
