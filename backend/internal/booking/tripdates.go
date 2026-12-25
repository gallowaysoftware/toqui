package booking

import (
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// TripDates returns the first and the last calendar date the bookings cover,
// each read where it happens: never in UTC or the server's zone, which can
// put an evening departure on the next day. ok is false when no booking has
// a date.
func TripDates(tr dbgen.Trip, bookings []dbgen.Booking) (first, last time.Time, ok bool) {
	for _, b := range bookings {
		for _, t := range localTimes(tr, b) {
			y, m, d := t.Date()
			date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
			if !ok || date.Before(first) {
				first = date
			}
			if !ok || date.After(last) {
				last = date
			}
			ok = true
		}
	}
	return first, last, ok
}

// followedDates returns the dates a trip takes from bookings: the span of
// those with a start date no more than two years after today, anything
// later being a year read wrong. It reads nothing else of today and nothing
// of the dates the trip has, so the same bookings give the same dates in
// whatever order they came, before the trip or during it or after.
func followedDates(tr dbgen.Trip, bookings []dbgen.Booking, today time.Time) (first, last time.Time, ok bool) {
	y, m, d := today.UTC().Date()
	horizon := time.Date(y+2, m, d, 0, 0, 0, 0, time.UTC)
	for _, b := range bookings {
		from, to, dated := TripDates(tr, []dbgen.Booking{b})
		if !dated || !startDate(tr, b).Valid || from.After(horizon) {
			continue
		}
		if !ok || from.Before(first) {
			first = from
		}
		if !ok || to.After(last) {
			last = to
		}
		ok = true
	}
	return first, last, ok
}

// localTimes returns the times a booking is known to cover, each on its own
// wall clock. A flight's legs are read as printed on the ticket, which is how
// a return counts, and stand for the whole booking: its one zone is where it
// starts, and it can land on another date there. Anything else is its start
// and end on trip.Clock, so a booking with no zone is read in the trip's, or
// UTC.
func localTimes(tr dbgen.Trip, b dbgen.Booking) []time.Time {
	var out []time.Time
	for _, l := range FlightLegs(b) {
		for _, s := range []string{l.DepartureTime, l.ArrivalTime} {
			if t, ok := legTime(s); ok {
				out = append(out, t)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, t := range TransferTrips(b) {
		if at, ok := legTime(t.PickupTime); ok {
			out = append(out, at)
		}
	}
	loc := trip.Clock(tr, b.Timezone.String)
	if b.StartTime.Valid {
		out = append(out, b.StartTime.Time.In(loc))
	}
	// An end before the start is left from before a mail changed the start.
	if b.EndTime.Valid && (!b.StartTime.Valid || !b.EndTime.Time.Before(b.StartTime.Time)) {
		// The date on the ticket, which where the flight left can be the next.
		if zone, ok := LoadZone(arrivalZone(b.Type, b.DetailsJson)); ok {
			loc = zone
		}
		out = append(out, b.EndTime.Time.In(loc))
	}
	return out
}
