package booking

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// relation is what a mail's booking is to one that is booked, as far as what
// they name says: the surer it is the same, the higher.
type relation int

const (
	anotherThing relation = iota
	unclear
	// partOf is one ride of a journey that is booked as a whole, or the other
	// way round.
	partOf
	// otherRide goes the same way under another number.
	otherRide
	sameThingNamed
)

// named is what a booking of a type is of: a name, or for a ride its numbers
// and ends.
type named struct {
	name     string
	numbers  []string
	from, to string
}

var rides = map[string]bool{"train": true, "bus": true, "ferry": true}

var nameKeys = map[string][]string{
	"hotel": {"hotel_name"}, "vacation_rental": {"hotel_name"}, "restaurant": {"restaurant_name"}, "cruise": {"ship_name"},
	"tour": {"tour_name", "activity_name"}, "activity": {"activity_name", "tour_name"}, "car_rental": {"pickup_location"},
}

var rideNumber = regexp.MustCompile(`\d+`)

func namedIn(bookingType string, details json.RawMessage, from, to string) named {
	var d map[string]any
	_ = json.Unmarshal(details, &d)
	first := func(keys ...string) string {
		for _, k := range keys {
			if v, _ := d[k].(string); strings.TrimSpace(v) != "" {
				return v
			}
		}
		return ""
	}
	if rides[bookingType] {
		return named{
			// "IR 27 2465" is the 2465 on the line IR 27.
			numbers: lastNumbers(first("train_number", "route_number")),
			from:    cmp.Or(first("departure_station", "departure_port"), from),
			to:      cmp.Or(first("arrival_station", "arrival_port"), to),
		}
	}
	return named{name: first(nameKeys[bookingType]...)}
}

// lastNumbers is the number of each train that a list of them names.
func lastNumbers(s string) (numbers []string) {
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("/,;+&", r) }) {
		if all := rideNumber.FindAllString(part, -1); len(all) > 0 {
			numbers = append(numbers, strings.TrimLeft(all[len(all)-1], "0"))
		}
	}
	return numbers
}

// namesAlike reports whether two names are of one thing, each mail wording it its
// own way: all the words of one are in the other. known is false where one of
// them says nothing.
func namesAlike(a, b string) (same, known bool) {
	shared, shorter, _ := sharedWords(placeWords(a), placeWords(b))
	return shared == shorter && shorter > 0, shorter > 0
}

// relationTo compares what a mail names with a booking of its type, whatever
// their times.
func (p ParsedBooking) relationTo(b dbgen.Booking) relation {
	x := namedIn(p.Type, p.Details, p.DepartureLocation, p.ArrivalLocation)
	y := namedIn(b.Type, b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String)
	if !rides[p.Type] {
		same, known := namesAlike(x.name, y.name)
		switch {
		case known && !same:
			return anotherThing
		case same || (p.Title != "" && sameName(p, b)):
			return sameThingNamed
		}
		return unclear
	}
	numbered := len(x.numbers) > 0 && len(y.numbers) > 0
	shared := slices.ContainsFunc(x.numbers, func(n string) bool { return slices.Contains(y.numbers, n) })
	from, fromKnown := namesAlike(x.from, y.from)
	to, toKnown := namesAlike(x.to, y.to)
	switch {
	case (fromKnown && !from) || (toKnown && !to):
		// A ticket may not number each train, so with one end shared a notice
		// under another number is still likely of a train of the journey.
		if shared || ((from || to) && (!numbered || p.MailKind != mailItinerary)) {
			return partOf
		}
		return anotherThing
	case shared:
		return sameThingNamed
	case numbered && (from || to):
		return otherRide
	case numbered:
		return anotherThing
	case from && to:
		return sameThingNamed
	}
	return unclear
}

// about picks, of the bookings of its type that a mail may be about, the one it
// is: the surest, then the nearest in time. coded says that they have its
// confirmation code, without which a confirmation for another day is another
// booking, as is anything that only may be the same. ok is false where it is
// none of them.
func (p ParsedBooking) about(bookings []dbgen.Booking, coded bool) (b dbgen.Booking, rel relation, ok bool) {
	var nearest time.Duration
	for _, c := range bookings {
		p := p
		if _, ok := LoadZone(c.Timezone.String); ok && (p.guessed || c.ZoneGuessed) {
			// Of two times one of which is in a guessed zone the hours compare.
			p.Timezone, p.StartTime, p.EndTime = c.Timezone.String, wallClock(p.StartTime), wallClock(p.EndTime)
		}
		start, timed := parseBookingTime(p.StartTime, p.Timezone)
		apart := start.Sub(c.StartTime.Time).Abs()
		r, both := p.relationTo(c), timed && c.StartTime.Valid
		if both && hasTime(p.StartTime) && start.Equal(c.StartTime.Time) && (r != anotherThing || !isStay(c)) {
			// Nobody is in two places at once, but two hotels may both say 15:00.
			r = sameThingNamed
		}
		sameDay := !both || civilDate(inZone(start, c)) == civilDate(inZone(c.StartTime.Time, c))
		confirms := p.MailKind == mailItinerary && !sameDay && !p.overlaps(c)
		switch {
		case r == anotherThing,
			r == partOf && ((!sameDay && !during(c, start)) || (!coded && p.MailKind == mailItinerary)),
			r == otherRide && p.MailKind == mailItinerary && (!sameDay || !coded),
			r == unclear && !coded && confirms,
			r == sameThingNamed && !coded && confirms:
			continue
		}
		if !ok || r > rel || (r == rel && both && b.StartTime.Valid && apart < nearest) {
			b, rel, nearest, ok = c, r, apart, true
		}
	}
	return b, rel, ok
}

// wallClock is a time as the clock at the place shows it, without its offset.
func wallClock(s string) string {
	if t, ok := legTime(s); ok && !onlyDate(s) {
		return t.Format("2006-01-02T15:04:05")
	}
	return s
}

// during reports whether a time is within that of a journey booked.
func during(b dbgen.Booking, at time.Time) bool {
	return b.StartTime.Valid && b.EndTime.Valid && !at.Before(b.StartTime.Time) && at.Before(b.EndTime.Time)
}

// overlaps reports whether a mail is of a stay, a rental or a cruise with days
// in common with one that is booked: it was made longer, shorter or moved.
func (p ParsedBooking) overlaps(b dbgen.Booking) bool {
	start, ok1 := parseBookingTime(p.StartTime, p.Timezone)
	end, ok2 := parseBookingTime(p.EndTime, endTimezone(&p))
	return ok1 && ok2 && b.StartTime.Valid && b.EndTime.Valid && start.Before(b.EndTime.Time) && end.After(b.StartTime.Time)
}
