package booking

import (
	"regexp"
	"slices"
	"strings"
)

var (
	bracketedCode = regexp.MustCompile(`\(([A-Z]{3})\)`)
	codeThenName  = regexp.MustCompile(`^([A-Z]{3})\s+[-–—]\s+\S`)
	afterName     = regexp.MustCompile(`(\S)\s*\([A-Z]{3}\)`)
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

// clearerAirport is how a booked airport is written after a mail that is not
// certain to mean another: as it is booked, unless only the mail has its code
// or the booked text is not all that the mail says.
func clearerAirport(mailed, booked string) string {
	hasCode := func(airport string) bool { return airportCode.MatchString(airportKey(airport)) }
	switch {
	case otherAirport(mailed, booked):
		return mailed
	case hasCode(booked), !hasCode(mailed) && strings.Contains(strings.ToUpper(booked), strings.ToUpper(strings.TrimSpace(mailed))):
		return booked
	}
	return mailed
}

// withoutAirportCodes is a text with no code in brackets after a name:
// "Ottawa" for "Ottawa (YOW)".
func withoutAirportCodes(text string) string {
	return afterName.ReplaceAllString(text, "$1")
}

// withKnownCodes gives an airport that legs name by its city alone the text of
// said that has its code, unless the city has two airports there.
func withKnownCodes(legs []FlightLeg, said ...string) []FlightLeg {
	coded := func(airport string) string {
		found := airport
		for _, s := range said {
			if city := withoutAirportCodes(s); city == s || !strings.EqualFold(strings.TrimSpace(city), strings.TrimSpace(airport)) {
				continue
			}
			if otherAirport(found, s) {
				return airport
			}
			found = s
		}
		return found
	}
	out := slices.Clone(legs)
	for i := range out {
		out[i].DepartureAirport, out[i].ArrivalAirport = coded(out[i].DepartureAirport), coded(out[i].ArrivalAirport)
	}
	return out
}

func airportsOf(legs []FlightLeg, more ...string) []string {
	for _, l := range legs {
		more = append(more, l.DepartureAirport, l.ArrivalAirport)
	}
	return more
}
