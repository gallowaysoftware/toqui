package booking

import (
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// matchItems says which of the items linked to b stands for which part of
// it, at most one each way. Where every item says its part, that is the
// answer. Items from before parts were kept say none, and where there is one
// all of them are matched afresh, by what is surest first: a journey's route
// in the item's title, the same start, the part it has, a title no later
// journey is ever given, the same date, and then, if one item and one of the
// had parts the booking stood for are left, each other. unsure is whether an
// item with no part is left that may stand for one not matched.
func matchItems(tr dbgen.Trip, b dbgen.Booking, parts []planItem, linked []dbgen.ItineraryItem, had int) (matched map[int]uuid.UUID, unsure bool) {
	matched = map[int]uuid.UUID{}
	left := map[int]dbgen.ItineraryItem{}
	numbered := true
	for i, item := range linked {
		left[i] = item
		numbered = numbered && item.BookingPart.Valid
	}
	hasPart := func(item dbgen.ItineraryItem, part int) bool {
		return item.BookingPart.Valid && int(item.BookingPart.Int16) == part
	}
	// pair matches each item and part that fit each other and nothing else left.
	pair := func(limit int, fits func(item dbgen.ItineraryItem, part int) bool) {
		partOf, itemOf := map[int][]int{}, map[int][]int{}
		for i, item := range left {
			for part := range min(limit, len(parts)) {
				if _, taken := matched[part]; !taken && fits(item, part) {
					partOf[i] = append(partOf[i], part)
					itemOf[part] = append(itemOf[part], i)
				}
			}
		}
		for i, ps := range partOf {
			if len(ps) == 1 && len(itemOf[ps[0]]) == 1 {
				matched[ps[0]] = left[i].ID
				delete(left, i)
			}
		}
	}
	if numbered {
		pair(len(parts), hasPart)
		return matched, false
	}

	journeys := FlightJourneys(FlightLegs(b))
	leavesElsewhere := func(item dbgen.ItineraryItem, part int) bool {
		from, _, ok := titledRoute(item.Title.String)
		return ok && part < len(journeys) && otherAirport(from, journeys[part][0].DepartureAirport)
	}
	// A title has an airport with its code or, as they are made now, without.
	named := func(as, airport string) bool {
		return sameAirport(as, airport) || sameAirport(as, withoutAirportCodes(airport))
	}
	pair(len(parts), func(item dbgen.ItineraryItem, part int) bool {
		from, to, ok := titledRoute(item.Title.String)
		if !ok || part >= len(journeys) || !named(from, journeys[part][0].DepartureAirport) {
			return false
		}
		lands := journeys[part][len(journeys[part])-1].ArrivalAirport
		return named(to, lands) || named(withoutNumbers(to), lands)
	})
	pair(len(parts), func(item dbgen.ItineraryItem, part int) bool {
		return item.StartTime.Valid && parts[part].start.Valid && item.StartTime.Time.Equal(parts[part].start.Time)
	})
	pair(len(parts), hasPart)
	pair(1, func(item dbgen.ItineraryItem, _ int) bool {
		_, _, ok := titledRoute(item.Title.String)
		return !ok
	})
	pair(len(parts), func(item dbgen.ItineraryItem, part int) bool {
		if !item.StartTime.Valid || !parts[part].date.Valid || leavesElsewhere(item, part) {
			return false
		}
		zone := item.Timezone.String
		if _, ok := LoadZone(zone); !ok {
			zone = b.Timezone.String
		}
		return civilDate(item.StartTime.Time.In(trip.Clock(tr, zone))) == parts[part].date
	})
	if had == 0 {
		had = len(parts)
	}
	if len(left) == 1 {
		pair(had, func(item dbgen.ItineraryItem, part int) bool { return !leavesElsewhere(item, part) })
	}

	for _, item := range left {
		for part := range parts {
			if _, taken := matched[part]; !taken && !item.BookingPart.Valid && !leavesElsewhere(item, part) {
				unsure = true
			}
		}
	}
	return matched, unsure
}

var (
	airportCode   = regexp.MustCompile(`^[A-Z]{3}$`)
	flightNumbers = regexp.MustCompile(`\s*\([^()]*\)$`)
)

// otherAirport reports whether a and b are certainly two airports: by code,
// since one airport goes by many names.
func otherAirport(a, b string) bool {
	a, b = airportKey(a), airportKey(b)
	return a != b && airportCode.MatchString(a) && airportCode.MatchString(b)
}

// titledRoute reads the airports back from a title JourneyTitle made. to may
// have the flight numbers after it, or a code of its own in brackets.
func titledRoute(title string) (from, to string, ok bool) {
	route, ok := strings.CutPrefix(withoutMark(title), "Flight ")
	if !ok {
		return "", "", false
	}
	from, to, ok = strings.Cut(route, " → ")
	return from, to, ok && from != "" && to != ""
}

func withoutNumbers(to string) string {
	return flightNumbers.ReplaceAllString(to, "")
}
