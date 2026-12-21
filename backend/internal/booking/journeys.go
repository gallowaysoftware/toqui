package booking

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// journeyGap is the longest wait between legs that still counts as a
// connection.
const journeyGap = 24 * time.Hour

// FlightJourneys splits a booking's legs wherever more than journeyGap passes
// between one leg landing and the next taking off, so a round trip or an
// open-jaw booking yields its outbound and its return. The gap is measured
// only from a known arrival, on the wall clock of the airport both times
// belong to. Legs out of departure order are never split: the model may
// list them any way, and a wrong split misplaces a flight.
func FlightJourneys(legs []FlightLeg) [][]FlightLeg {
	if len(legs) == 0 {
		return nil
	}
	if !inDepartureOrder(legs) {
		return [][]FlightLeg{legs}
	}
	journeys := [][]FlightLeg{{legs[0]}}
	for i := 1; i < len(legs); i++ {
		landed, ok1 := legTime(legs[i-1].ArrivalTime)
		departs, ok2 := legTime(legs[i].DepartureTime)
		if ok1 && ok2 && departs.Sub(landed) > journeyGap {
			journeys = append(journeys, nil)
		}
		journeys[len(journeys)-1] = append(journeys[len(journeys)-1], legs[i])
	}
	return journeys
}

// inDepartureOrder reports whether no leg departs before the one listed
// ahead of it landed. Arrival and next departure are read on the same
// airport's clock, so a date-line crossing does not upset this; only when
// the arrival is unknown are two departures compared, across zones.
func inDepartureOrder(legs []FlightLeg) bool {
	for i := 1; i < len(legs); i++ {
		departs, ok := legTime(legs[i].DepartureTime)
		if !ok {
			continue
		}
		prev, ok := legTime(legs[i-1].ArrivalTime)
		if !ok {
			prev, ok = legTime(legs[i-1].DepartureTime)
		}
		if ok && departs.Before(prev) {
			return false
		}
	}
	return true
}

// IsRoundTrip reports whether a flight booking's legs split into more than
// one journey and end where they began.
func IsRoundTrip(b dbgen.Booking) bool {
	later := LaterJourneys(b)
	if len(later) == 0 {
		return false
	}
	legs := FlightLegs(b)
	home := strings.ToUpper(strings.TrimSpace(legs[0].DepartureAirport))
	last := later[len(later)-1]
	end := strings.ToUpper(strings.TrimSpace(last[len(last)-1].ArrivalAirport))
	return home != "" && home == end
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
// objects), which would fail a decode of the whole FlightDetails.
func FlightLegs(b dbgen.Booking) []FlightLeg {
	if b.Type != "flight" || len(b.DetailsJson) == 0 {
		return nil
	}
	var d struct {
		Legs []FlightLeg `json:"legs"`
	}
	if err := json.Unmarshal(b.DetailsJson, &d); err != nil {
		return nil
	}
	return d.Legs
}

// JourneyTitle names a journey by its end airports and flight numbers, e.g.
// "Flight CUN → YYG (AC 1373, AC 632)".
func JourneyTitle(j []FlightLeg) string {
	numbers := make([]string, 0, len(j))
	for _, l := range j {
		if l.FlightNumber != "" {
			numbers = append(numbers, l.FlightNumber)
		}
	}
	title := "Flight " + j[0].DepartureAirport + " → " + j[len(j)-1].ArrivalAirport
	if len(numbers) > 0 {
		title += " (" + strings.Join(numbers, ", ") + ")"
	}
	return title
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
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC), true
	}
	for _, layout := range localTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
