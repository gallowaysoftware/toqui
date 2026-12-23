package booking

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// maxFlight is the longest one journey is believed to last, first departure
// to last arrival. The longest itineraries sold, three long-haul legs and
// their connections, fit under two days; an end further out is a return that
// FlightJourneys could not split off, or a wrong year.
const maxFlight = 48 * time.Hour

// FlightEnd returns when the flight that starts at departs ends, if that is
// known. own is the end time stored with the flight's itinerary item or
// booking; b is its booking, whose legs give an arrival when own does not.
//
// An end is believed only within maxFlight after departs. Legs listed out of
// order say nothing, and neither does a journey that lands back where it
// began: a return within journeyGap of landing reads as a connection. own is
// not this flight's end if another journey of the booking has left by then
// (a round trip's own end is its last arrival home).
func FlightEnd(b dbgen.Booking, departs time.Time, own pgtype.Timestamptz) (time.Time, bool) {
	legs := FlightLegs(b)
	if !inDepartureOrder(legs) {
		return time.Time{}, false
	}
	journeys := FlightJourneys(legs)
	i := journeyDepartingAt(b, journeys, departs)
	if i >= 0 && sameAirport(journeys[i][0].DepartureAirport, journeys[i][len(journeys[i])-1].ArrivalAirport) {
		return time.Time{}, false
	}
	ownIsThisFlights := own.Valid && !anotherJourneyLeaves(journeys, i, departs, own.Time)
	if end, ok := flightEndWithin(departs, own.Time, ownIsThisFlights); ok || i < 0 {
		return end, ok
	}
	arrives, ok := JourneyArrival(journeys[i], legs)
	return flightEndWithin(departs, arrives, ok)
}

// anotherJourneyLeaves reports whether a journey other than journeys[own]
// departs after from and no later than by; own is -1 when the flight is none
// of them. A journey after own with no departure instant counts as leaving:
// it cannot be shown not to.
func anotherJourneyLeaves(journeys [][]FlightLeg, own int, from, by time.Time) bool {
	for i, j := range journeys {
		if i == own {
			continue
		}
		leaves, ok, _, _ := JourneyDeparture(j)
		if !ok && i > own {
			return true
		}
		if ok && leaves.After(from) && !leaves.After(by) {
			return true
		}
	}
	return false
}

func flightEndWithin(departs, ends time.Time, known bool) (time.Time, bool) {
	if !known || !ends.After(departs) || ends.Sub(departs) > maxFlight {
		return time.Time{}, false
	}
	return ends, true
}

// journeyDepartingAt returns the index of the journey that departs at
// departs, or -1. The first journey also answers to the booking's own start
// time, which is what its itinerary item carries.
func journeyDepartingAt(b dbgen.Booking, journeys [][]FlightLeg, departs time.Time) int {
	if len(journeys) > 0 && b.StartTime.Valid && b.StartTime.Time.Equal(departs) {
		return 0
	}
	for i, j := range journeys {
		if instant, ok, _, _ := JourneyDeparture(j); ok && instant.Equal(departs) {
			return i
		}
	}
	return -1
}

// JourneyArrival returns the instant a journey's last leg lands. The arrival
// is a wall clock at the arrival airport, read the way a departure is: an
// offset on the time, or else the leg's own zone. Failing both it is read in
// the zone another leg of the booking departs the same airport in (a return
// lands where the outbound took off), unless those legs disagree. With no
// zone, or with only a date, there is no instant.
//
// FlightJourneys splits only days apart at a leg whose arrival it cannot read,
// so a journey with such a leg before its last may be two journeys, and its last
// arrival is not reported.
func JourneyArrival(j, all []FlightLeg) (time.Time, bool) {
	for i := 1; i < len(j); i++ {
		_, landed := legTime(j[i-1].ArrivalTime)
		_, departs := legTime(j[i].DepartureTime)
		if !landed || !departs {
			return time.Time{}, false
		}
	}
	last := j[len(j)-1]
	if len(strings.TrimSpace(last.ArrivalTime)) <= len("2006-01-02") {
		return time.Time{}, false
	}
	if arrives, ok := parseBookingTime(last.ArrivalTime, last.ArrivalTimezone); ok {
		return arrives, true
	}

	var arrives time.Time
	found := false
	for _, l := range all {
		if !sameAirport(l.DepartureAirport, last.ArrivalAirport) {
			continue
		}
		t, ok := parseBookingTime(last.ArrivalTime, l.DepartureTimezone)
		if !ok {
			continue
		}
		if found && !t.Equal(arrives) {
			return time.Time{}, false
		}
		arrives, found = t, true
	}
	return arrives, found
}
