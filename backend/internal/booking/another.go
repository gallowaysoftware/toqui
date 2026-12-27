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

// relation is what a mail's booking is to one that is booked: the surer it is
// the same, the higher.
type relation int

const (
	anotherThing relation = iota
	// otherTitle is where only titles say that they differ: that of a reminder
	// may be its subject.
	otherTitle
	unclear
	// partOf is one ride of a journey that is booked as a whole, wholeOf the
	// journey where one ride is booked.
	partOf
	wholeOf
	// otherRide goes the same way under another number.
	otherRide
	sameThingNamed
)

var rides = map[string]bool{"train": true, "bus": true, "ferry": true}

var nameKeys = map[string][]string{
	"hotel": {"hotel_name"}, "vacation_rental": {"hotel_name"}, "restaurant": {"restaurant_name"}, "cruise": {"ship_name"},
	"tour": {"tour_name", "activity_name"}, "activity": {"activity_name", "tour_name"}, "car_rental": {"pickup_location"},
}

// detail is the first of the keys that details have a text for.
func detail(details []byte, keys ...string) string {
	var d map[string]any
	_ = json.Unmarshal(details, &d)
	for _, k := range keys {
		if v, _ := d[k].(string); strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func nameOf(bookingType string, details []byte) string {
	return detail(details, nameKeys[bookingType]...)
}

// likeness is how far two names are of one thing, each mail wording it its own
// way.
type likeness int

const (
	unknownName likeness = iota
	unlike
	// partly alike have words in common, and each its own.
	partly
	alikeNames
)

// sayNothing are the words that names and titles have whatever they are of.
var sayNothing = func() map[string]bool {
	all := map[string]bool{}
	for _, w := range strings.Fields(`the a an at of in on to from for with by and your our my hotel resort restaurant accommodation
		booking reservation confirmation confirmed reserved reminder upcoming update updated change changed new cancelled canceled cancellation part notice receipt
		stay room rooms night nights table dinner lunch breakfast brunch trip travel visit tour ticket tickets e train trains bus ferry cruise car rental hire
		el la los las le les il lo de del des du di da su tu`) {
		all[w] = true
	}
	return all
}()

func compareNames(a, b string) likeness {
	words := func(s string) map[string]bool {
		all := placeWords(s)
		for w := range all {
			if sayNothing[w] {
				delete(all, w)
			}
		}
		return all
	}
	switch shared, shorter, _ := sharedWords(words(a), words(b)); {
	case shorter == 0:
		return unknownName
	case shared == shorter:
		return alikeNames
	case shared > 0:
		return partly
	}
	return unlike
}

// relationTo compares a mail with a booking of its type by what they name.
func (p ParsedBooking) relationTo(b dbgen.Booking) relation {
	if rides[p.Type] {
		return p.rideTo(b)
	}
	name, booked := nameOf(p.Type, p.Details), nameOf(b.Type, b.DetailsJson)
	title, bookedTitle := withoutMark(p.Title), withoutMark(withoutCode(b.Title, b.ConfirmationCode.String))
	switch compareNames(name, booked) {
	case alikeNames:
		return sameThingNamed
	case partly:
		return unclear
	case unlike:
		if p.Type == "car_rental" {
			return otherTitle // "LAX" is Los Angeles Airport.
		}
		return anotherThing
	}
	like := compareNames(title, bookedTitle)
	if strings.TrimSpace(title) != "" && strings.EqualFold(strings.TrimSpace(title), strings.TrimSpace(bookedTitle)) {
		like = alikeNames
	}
	if p.Type != "car_rental" && p.Type != "cruise" {
		// Those are not called by where they start.
		like = max(like, compareNames(name, bookedTitle), compareNames(title, booked))
	} else if like == unlike {
		like = unknownName
	}
	switch like {
	case alikeNames:
		return sameThingNamed
	case unlike:
		return otherTitle
	}
	return unclear
}

var rideNumber = regexp.MustCompile(`\d+`)

// rideNumbers is what a text says of each train it lists, as all the numbers in
// it: "IR 27 2465" is the train 2465 on the line IR 27.
func rideNumbers(details []byte) (all [][]string) {
	for _, one := range strings.FieldsFunc(detail(details, "train_number", "route_number"), func(r rune) bool { return strings.ContainsRune("/,;+&", r) }) {
		if n := rideNumber.FindAllString(one, -1); len(n) > 0 {
			for i := range n {
				n[i] = strings.TrimLeft(n[i], "0")
			}
			all = append(all, n)
		}
	}
	return all
}

// lists reports whether each train of one list is on the other.
func lists(all, some [][]string) bool {
	within := func(a, b []string) bool {
		return !slices.ContainsFunc(a, func(n string) bool { return !slices.Contains(b, n) })
	}
	return !slices.ContainsFunc(some, func(a []string) bool {
		return !slices.ContainsFunc(all, func(b []string) bool { return within(a, b) || within(b, a) })
	})
}

// ofOneTrain reports whether each number is a train's own, as those of three
// digits are, and not of a line that runs all day and both ways.
func ofOneTrain(numbers [][]string) bool {
	return !slices.ContainsFunc(numbers, func(n []string) bool {
		return !slices.ContainsFunc(n, func(d string) bool { return len(d) > 2 })
	})
}

// rideTo is relationTo for a train, a bus or a ferry: by its number, both its
// ends, and for one train of a journey when it goes.
func (p ParsedBooking) rideTo(b dbgen.Booking) relation {
	ends := func(details []byte, from, to string) (string, string) {
		return cmp.Or(detail(details, "departure_station", "departure_port"), from), cmp.Or(detail(details, "arrival_station", "arrival_port"), to)
	}
	from, to := ends(p.Details, p.DepartureLocation, p.ArrivalLocation)
	bookedFrom, bookedTo := ends(b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String)
	leaves, arrives := compareNames(from, bookedFrom), compareNames(to, bookedTo)
	back, on := compareNames(from, bookedTo), compareNames(to, bookedFrom)
	elsewhere := leaves == unlike || arrives == unlike
	if elsewhere && (back == alikeNames || on == alikeNames) {
		// The way back, or on from there.
		return anotherThing
	}
	numbers, booked := rideNumbers(p.Details), rideNumbers(b.DetailsJson)
	numbered := len(numbers) > 0 && len(booked) > 0
	news := p.MailKind != mailItinerary
	start, end := bookingTimestamptz(p.StartTime, p.Timezone), bookingTimestamptz(p.EndTime, cmp.Or(p.EndTimezone, p.Timezone))
	switch some, all := lists(booked, numbers), lists(numbers, booked); {
	case numbered && (some || all) && !elsewhere && leaves >= partly && arrives >= partly:
		// All of the journey, under the number of one of its trains.
		return sameThingNamed
	case numbered && some && all:
		switch {
		case !elsewhere:
			return sameThingNamed
		case start.Valid && end.Valid && b.EndTime.Valid && start.Time.Equal(b.StartTime.Time) && end.Time.Before(b.EndTime.Time):
			// A ticket may give the number of its first train alone.
			return partOf
		case ofOneTrain(numbers):
			return sameThingNamed
		case news:
			return unclear
		}
		return anotherThing
	case numbered && some:
		return partOf
	case numbered && all:
		return wholeOf
	case !elsewhere && numbered && (leaves >= partly || arrives >= partly):
		return otherRide
	case !elsewhere && numbered:
		return anotherThing
	case !elsewhere && leaves >= partly && arrives >= partly:
		return sameThingNamed
	case !elsewhere:
		return unclear
	case news && arrives >= partly && start.Valid && b.StartTime.Valid && start.Time.After(b.StartTime.Time) &&
		(!b.EndTime.Valid || start.Time.Before(b.EndTime.Time)):
		return partOf
	}
	return anotherThing
}

// about picks, of the bookings of its type that a mail may be about, the one it
// is: the surest, then the nearest in time. coded says that they have its
// confirmation code. Without one a confirmation for another day is another
// booking, unless it is the very mail that a booking has, or an older one. ok is
// false where it is none of them, or news with no date that fits several.
func (p ParsedBooking) about(bookings []dbgen.Booking, coded bool) (b dbgen.Booking, rel relation, ok bool) {
	var nearest time.Duration
	tied := false
	for _, c := range bookings {
		q := p.inHoursOf(c)
		start, timed := parseBookingTime(q.StartTime, q.Timezone)
		both := timed && c.StartTime.Valid
		apart := start.Sub(c.StartTime.Time).Abs()
		r := q.relationTo(c)
		switch {
		case r <= otherTitle && isStay(c), r == anotherThing, r == partOf, r == wholeOf:
		case both && hasTime(q.StartTime) && apart == 0:
			// Nobody is in two places at once, but two hotels may both say 15:00.
			r = sameThingNamed
		}
		if r >= unclear && p.isOf(c) {
			r = sameThingNamed
		} else if !q.fits(c, r, both, coded, len(bookings) == 1) {
			continue
		}
		switch {
		case !ok || r > rel:
			b, rel, nearest, ok, tied = c, r, apart, true, false
		case r == rel && both && b.StartTime.Valid:
			if apart < nearest {
				b, nearest = c, apart
			}
		case r == rel && !timed:
			tied = true
		}
	}
	if tied && p.MailKind != mailItinerary {
		return dbgen.Booking{}, anotherThing, false
	}
	return b, rel, ok
}

// fits reports whether a mail can be about a booking it has relation r to, by
// when both are.
func (p ParsedBooking) fits(b dbgen.Booking, r relation, dated, coded, only bool) bool {
	start, _ := parseBookingTime(p.StartTime, p.Timezone)
	sameDay := !dated || civilDate(inZone(start, b)) == civilDate(inZone(b.StartTime.Time, b))
	confirms := p.MailKind == mailItinerary
	anew := confirms && !sameDay && !p.overlaps(b) && !p.olderThan(b)
	switch r {
	case anotherThing:
		return false
	case otherTitle:
		return !confirms && sameDay && (dated || (coded && only))
	case partOf:
		return coded || !confirms
	case wholeOf:
		return sameDay && (coded || !confirms)
	case otherRide:
		return !anew && (coded || !confirms || p.olderThan(b))
	}
	if coded {
		// Two confirmations of one day for two dates are two bookings.
		issued := p.issuedAt()
		return !anew || !issued.Valid || !b.MailIssuedAt.Valid || !issued.Time.Equal(b.MailIssuedAt.Time)
	}
	return !anew
}

// isOf reports whether a booking was made or changed by this very mail.
func (p ParsedBooking) isOf(b dbgen.Booking) bool {
	return p.text != "" && slices.ContainsFunc(Mails(b.RawSource.String), func(m string) bool { return strings.TrimSpace(m) == strings.TrimSpace(p.text) })
}

// olderThan is issuedBefore, or a booking having this very mail and a later one.
func (p ParsedBooking) olderThan(b dbgen.Booking) bool {
	return p.issuedBefore(b) || (p.isOf(b) && strings.TrimSpace(Mails(b.RawSource.String)[0]) != strings.TrimSpace(p.text))
}

// overlaps reports whether a mail is of a stay, a rental or a cruise with days
// in common with one that is booked: it was made longer, shorter or moved.
func (p ParsedBooking) overlaps(b dbgen.Booking) bool {
	zone := endTimezone(&p)
	if _, ok := LoadZone(zone); !ok {
		zone = p.Timezone
	}
	start, ok1 := parseBookingTime(p.StartTime, p.Timezone)
	end, ok2 := parseBookingTime(p.EndTime, zone)
	return ok1 && ok2 && b.StartTime.Valid && b.EndTime.Valid && start.Before(b.EndTime.Time) && end.After(b.StartTime.Time)
}

// freeKey is a key for a further booking under a code. A booking keeps its own
// when mails make it another, so the one that a mail gives may be taken.
func freeKey(key string, booked []dbgen.Booking) string {
	for slices.ContainsFunc(booked, func(b dbgen.Booking) bool { return b.ApartKey == key }) {
		key += "+"
	}
	return key
}

// ofOneRide is what details say that is only of the one train they name.
var ofOneRide = []string{"seat", "car_number", "platform"}

// ofOneTime is what details repeat of when a booking is.
var ofOneTime = []string{"check_in_date", "check_out_date", "date", "start_time", "departure_time", "arrival_time", "pickup_time", "dropoff_time"}

// mergeInto is mergeOther by what the mail's booking is to the one booked. News
// of one train of a journey is not news of the journey: it changes neither when
// that is nor from where to where.
func (p ParsedBooking) mergeInto(b dbgen.Booking, rel relation, key string) flightMerge {
	starts := p.StartTime != ""
	p, b = p.onClockOf(b, rel)
	p.endZoneOf(b)
	m := mergeOther(b, p, key)
	if !starts && p.MailKind != mailCancellation {
		m.mail.IssuedAt = ""
	}
	switch {
	case rel == partOf, rel == wholeOf && p.MailKind != mailItinerary:
		m.mail = p.withoutWhatIsBooked(b).withoutWhoIsBooked(b)
		m.mail.IssuedAt = ""
		if p.MailKind == mailCancellation && !m.older {
			mark := cancelledMark
			if rel == partOf {
				mark = partCancelledMark
			}
			m.mail.Title = mark + withoutMark(b.Title)
		}
	case rel == otherRide && !m.older && p.MailKind == mailNotice:
		m.mail.Details = overlay(overlay(b.DetailsJson, nil, append(ofOneRide, ofOneTime...)...), p.Details)
	}
	return m
}
