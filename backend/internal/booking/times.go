package booking

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// localTimeLayouts are the offset-less ISO 8601 forms a model returns when it
// reports the zone separately, in ParsedBooking.Timezone.
var localTimeLayouts = []string{
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
}

// parseInstant reads a time with an offset, whose seconds ISO 8601 lets a model
// leave out and RFC 3339 does not.
func parseInstant(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t, err = time.Parse("2006-01-02T15:04Z07:00", s)
	}
	return t, err
}

// parseBookingTime reads s as an instant, or else as a local time in the IANA
// zone tz. A local time with no usable zone is left unparsed: guessing UTC can
// put a booking on the wrong itinerary day.
func parseBookingTime(s, tz string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := parseInstant(s); err == nil {
		return t, true
	}
	loc, ok := LoadZone(tz)
	if !ok {
		return time.Time{}, false
	}
	for _, layout := range localTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// onlyDate reports whether s is a date with no time of day.
func onlyDate(s string) bool {
	_, ok := legTime(s)
	return ok && len(strings.TrimSpace(s)) <= len(time.DateOnly)
}

// hasTime reports whether s says a time of day.
func hasTime(s string) bool {
	_, ok := legTime(s)
	return ok && !onlyDate(s)
}

// keepKnownTimes takes from a mail the start and the end that only repeat the
// date of one the booking has a time for, or midnight would take its place.
func keepKnownTimes(b dbgen.Booking, p *ParsedBooking) {
	zone := b.Timezone.String
	if _, ok := LoadZone(zone); !ok {
		zone = p.Timezone
	}
	loc, zoned := LoadZone(zone)
	repeats := func(s string, was pgtype.Timestamptz) bool {
		return zoned && was.Valid && onlyDate(s) && repeatsTime(s, was.Time.In(loc).Format("2006-01-02T15:04"))
	}
	if repeats(p.EndTime, b.EndTime) {
		p.EndTime = ""
	}
	if repeats(p.StartTime, b.StartTime) {
		p.StartTime = ""
	}
}

// dateWithoutTime puts the date of a flight whose time of day is not known in
// its legs, which can say one without the other; as its start it would be a
// flight at midnight.
func dateWithoutTime(p *ParsedBooking) {
	if p.Type != "flight" || !onlyDate(p.StartTime) {
		return
	}
	legs, listed, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	if _, dated := legTime(legs[0].DepartureTime); !dated {
		legs[0].DepartureTime, legs[0].DepartureTimezone = p.StartTime, p.Timezone
		if !listed {
			legs[0].ArrivalTime = p.EndTime
		}
		p.Details = withLegs(p.Details, legs, false)
	}
	p.StartTime = ""
}

func bookingTimestamptz(s, tz string) pgtype.Timestamptz {
	t, ok := parseBookingTime(s, tz)
	return pgtype.Timestamptz{Time: t, Valid: ok}
}

// LoadZone loads the IANA zone tz, by the rule a trip's days are counted on.
func LoadZone(tz string) (*time.Location, bool) {
	return trip.LoadZone(tz)
}

// EndsInAnotherZone reports whether bookings of this type can end in a zone
// other than the one they start in.
func EndsInAnotherZone(bookingType string) bool {
	return crossZoneTypes[bookingType]
}

// crossZoneTypes end somewhere else, so ParsedBooking.Timezone (where they
// start) says nothing about their end_time.
var crossZoneTypes = map[string]bool{
	"flight": true, "train": true, "ferry": true, "bus": true, "cruise": true, "car_rental": true,
}

// endTimezone is the zone an offset-less end_time is read in: none for
// transport that can cross zones, which keeps such an end_time unset.
func endTimezone(parsed *ParsedBooking) string {
	if crossZoneTypes[parsed.Type] {
		return ""
	}
	return parsed.Timezone
}

// timesFromLegs gives a flight whose start or end the parser left unreadable
// the departure and arrival of its first journey: the outbound, which is what
// those two fields hold. The departure is read in its leg's zone, or the
// booking's, also for a start that repeats it: the parser may give that the
// arrival's zone. With no zone it stays unset, as an unreadable start does. A
// start with no time of day gives way to a leg with one, and gives its own to a
// leg that has only its date. Legs listed out of order say nothing about which is
// first.
func timesFromLegs(p *ParsedBooking) {
	legs := flightLegs(p.Type, p.Details)
	if len(legs) == 0 || !inDepartureOrder(legs) {
		return
	}
	out := FlightJourneys(legs)[0]
	start, hasStart := parseBookingTime(p.StartTime, p.Timezone)
	zone, leg := p.Timezone, out[0].DepartureTime
	if _, ok := LoadZone(out[0].DepartureTimezone); ok {
		zone = out[0].DepartureTimezone
	}
	if loc, ok := LoadZone(zone); ok && hasStart && onlyDate(leg) && !onlyDate(p.StartTime) {
		if at := start.In(loc).Format("2006-01-02T15:04"); repeatsTime(leg, at) {
			legs[0].DepartureTime = at
			p.Details = withLegs(p.Details, legs, false)
		}
	}
	repeats := onlyDate(p.StartTime) || sameDeparture(out[0], FlightLeg{DepartureTime: p.StartTime})
	if at, ok := parseBookingTime(out[0].DepartureTime, zone); ok && (!hasStart || repeats) {
		start, hasStart = at, true
		p.StartTime, p.Timezone = out[0].DepartureTime, zone
	}
	if _, ok := parseBookingTime(p.EndTime, endTimezone(p)); ok {
		return
	}
	end, ok := JourneyArrival(out, legs)
	if hasStart {
		end, ok = flightEndWithin(start, end, ok)
	}
	if ok {
		// With its offset, since endTimezone reads a flight's end in no zone.
		p.EndTime = end.Format(time.RFC3339)
	}
}
