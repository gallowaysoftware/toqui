package booking

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// journeyGap is the longest wait between legs that still counts as a
// connection.
const journeyGap = 24 * time.Hour

// departureGap is the longest from one departure to the next that a flight
// and a connection can take, for legs whose arrival is not known: no flight
// is a day long.
const departureGap = 24*time.Hour + journeyGap

// FlightJourneys splits a booking's legs wherever more than journeyGap passes
// between one leg landing and the next taking off, so a round trip or an
// open-jaw booking yields its outbound and its return. The gap is measured
// from the arrival, on the wall clock of the airport both times belong to; an
// arrival that is not known splits only departures more than departureGap
// apart. Of a leg with a date and no time of day only the least gap is known,
// and that is what counts. Legs out of departure order are never split: the
// model may list them any way, and a wrong split misplaces a flight.
func FlightJourneys(legs []FlightLeg) [][]FlightLeg {
	if len(legs) == 0 {
		return nil
	}
	if !inDepartureOrder(legs) {
		return [][]FlightLeg{legs}
	}
	journeys := [][]FlightLeg{{legs[0]}}
	for i := 1; i < len(legs); i++ {
		landed, gap := legs[i-1].ArrivalTime, journeyGap
		if _, ok := legTime(landed); !ok {
			landed, gap = legs[i-1].DepartureTime, departureGap
		}
		if wait, ok := leastWait(landed, legs[i].DepartureTime); ok && wait > gap {
			journeys = append(journeys, nil)
		}
		journeys[len(journeys)-1] = append(journeys[len(journeys)-1], legs[i])
	}
	return journeys
}

// leastWait is the time from one leg time to another, both on one clock; the
// least it can be, where either is a date alone.
func leastWait(from, to string) (time.Duration, bool) {
	a, ok1 := legTime(from)
	b, ok2 := legTime(to)
	if !ok1 || !ok2 {
		return 0, false
	}
	if (onlyDate(from) || onlyDate(to)) && civilDate(a) == civilDate(b) {
		return 0, true
	}
	if onlyDate(from) {
		a = a.Add(24*time.Hour - time.Minute)
	}
	return b.Sub(a), true
}

// inDepartureOrder reports whether no leg departs before the one listed
// ahead of it landed. Arrival and next departure are read on the same
// airport's clock, so a date-line crossing does not upset this; only when
// the arrival is unknown are two departures compared, across zones.
func inDepartureOrder(legs []FlightLeg) bool {
	for i := 1; i < len(legs); i++ {
		prev := legs[i-1].ArrivalTime
		if _, ok := legTime(prev); !ok {
			prev = legs[i-1].DepartureTime
		}
		if wait, ok := leastWait(prev, legs[i].DepartureTime); ok && wait < 0 {
			return false
		}
	}
	return true
}

// IsRoundTrip reports whether a flight booking's legs end where they began.
// It does not ask for the split into journeys, which needs arrival times the
// parser may leave out.
func IsRoundTrip(b dbgen.Booking) bool {
	legs := FlightLegs(b)
	if len(legs) < 2 {
		return false
	}
	return sameAirport(legs[0].DepartureAirport, legs[len(legs)-1].ArrivalAirport)
}

// LaterJourneys returns every journey of a flight booking after the first:
// the legs its own start time and itinerary day do not cover.
func LaterJourneys(b dbgen.Booking) [][]FlightLeg {
	journeys := FlightJourneys(FlightLegs(b))
	if len(journeys) < 2 {
		return nil
	}
	return journeys[1:]
}

// FlightLegs returns a flight booking's segments. It decodes only the legs:
// the model varies the shape of other fields (passengers as names or as
// objects), which would fail a decode of the whole FlightDetails. A sole
// flight with no time of its own leaves when the booking starts, once that is
// known: the traveler can set the one and not the other.
func FlightLegs(b dbgen.Booking) []FlightLeg {
	legs := flightLegs(b.Type, b.DetailsJson)
	if len(legs) == 1 && b.StartTime.Valid && !hasTime(legs[0].DepartureTime) {
		if loc, ok := LoadZone(cmp.Or(legs[0].DepartureTimezone, b.Timezone.String)); ok {
			legs[0].DepartureTime = b.StartTime.Time.In(loc).Format("2006-01-02T15:04:05")
		}
	}
	return legs
}

func flightLegs(bookingType string, details []byte) []FlightLeg {
	if bookingType != "flight" || len(details) == 0 {
		return nil
	}
	var d struct {
		Legs []FlightLeg `json:"legs"`
	}
	if err := json.Unmarshal(details, &d); err != nil {
		return nil
	}
	return d.Legs
}

// JourneyTitle names a journey by its end airports, by their city alone where
// that is given beside the code, and flight numbers, e.g. "Flight CUN → YYG
// (AC 1373, AC 632)".
func JourneyTitle(j []FlightLeg) string {
	return routeTitle(j[0].DepartureAirport, j[len(j)-1].ArrivalAirport, j)
}

// IsJourneyTitle reports whether JourneyTitle gave a journey its title, now or
// when it still left the codes in, and whether or not it is cancelled.
func IsJourneyTitle(title string, j []FlightLeg) bool {
	return withoutAirportCodes(withoutMark(title)) == JourneyTitle(j)
}

func routeTitle(from, to string, legs []FlightLeg) string {
	numbers := make([]string, 0, len(legs))
	for _, l := range legs {
		if l.FlightNumber != "" {
			numbers = append(numbers, l.FlightNumber)
		}
	}
	title := "Flight " + withoutAirportCodes(from) + " → " + withoutAirportCodes(to)
	if len(numbers) > 0 {
		title += " (" + strings.Join(numbers, ", ") + ")"
	}
	return title
}

// flightTitle names a booking after its flights: "Flight YOW → CUN and back
// (AC 1, AC 2)", with every stop where it comes back through a third place, or
// after its first journey where it does not end where it began. It is "" for a
// flight with neither both airports nor a number.
func flightTitle(legs []FlightLeg) string {
	loops := func(legs []FlightLeg) bool {
		return len(legs) > 1 && sameAirport(legs[0].DepartureAirport, legs[len(legs)-1].ArrivalAirport)
	}
	if !loops(legs) {
		legs = FlightJourneys(legs)[0]
	}
	journeys := FlightJourneys(legs)
	if loops(journeys[0]) {
		// Nothing says where the way back begins.
		journeys = journeys[:0]
		for i := range legs {
			journeys = append(journeys, legs[i:i+1])
		}
	}
	from, to := journeys[0][0].DepartureAirport, journeys[0][len(journeys[0])-1].ArrivalAirport
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
		if n := strings.TrimSpace(legs[0].FlightNumber); n != "" {
			return "Flight " + n
		}
		return ""
	}
	stops := []string{from}
	for _, j := range journeys {
		for _, stop := range []string{j[0].DepartureAirport, j[len(j)-1].ArrivalAirport} {
			if strings.TrimSpace(stop) != "" && !sameAirport(stop, stops[len(stops)-1]) {
				stops = append(stops, stop)
			}
		}
	}
	third := func(stop string) bool { return !sameAirport(stop, from) && !sameAirport(stop, to) }
	if slices.ContainsFunc(stops, third) {
		to = strings.Join(stops[1:], " → ")
	} else if loops(legs) {
		to += " and back"
	}
	return routeTitle(from, to, legs)
}

// JourneyDeparture returns when a journey's first leg departs: the instant,
// when the time of day and the airport's zone are known, and the local wall
// time, whose date is the day printed on the ticket.
func JourneyDeparture(j []FlightLeg) (instant time.Time, hasInstant bool, local time.Time, hasLocal bool) {
	first := j[0]
	local, hasLocal = legTime(first.DepartureTime)
	if !hasLocal || len(strings.TrimSpace(first.DepartureTime)) <= len("2006-01-02") {
		return time.Time{}, false, local, hasLocal
	}
	instant, hasInstant = parseBookingTime(first.DepartureTime, first.DepartureTimezone)
	if hasInstant {
		if loc, ok := LoadZone(first.DepartureTimezone); ok {
			local = instant.In(loc)
		}
	}
	return instant, hasInstant, local, hasLocal
}

// LegClock renders a leg time as the wall clock printed on the ticket,
// dropping any offset the parser attached: "Tue Mar 23 07:50", or the date
// alone when the leg has no time of day. It returns "" for an unreadable time.
func LegClock(s string) string {
	t, ok := legTime(s)
	if !ok {
		return ""
	}
	if len(strings.TrimSpace(s)) <= len("2006-01-02") {
		return t.Format("Mon Jan 2")
	}
	return t.Format("Mon Jan 2 15:04")
}

// legTime reads a leg time as its wall clock, ignoring any offset.
func legTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := parseInstant(s); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC), true
	}
	for _, layout := range localTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
