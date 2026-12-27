package booking

import (
	"cmp"
	"encoding/json"
	"maps"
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
	// someAlike is where the names have words in common and each its own, as
	// "Trattoria Mario" and "Trattoria Sostanza" do.
	someAlike
	// unclear is where nothing can be compared.
	unclear
	// partOf is one ride of a journey that is booked as a whole, wholeOf the
	// journey where one ride is booked.
	partOf
	wholeOf
	// otherRide goes the same way under another number.
	otherRide
	sameThingNamed
	// oneOfSeveral is for news that does not say which booking it is about.
	oneOfSeveral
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
		booking reservation confirmation confirmed reserved reminder upcoming update updated change changed new cancelled canceled cancellation part notice receipt payment invoice order voucher purchase
		stay room rooms night nights table dinner lunch breakfast brunch trip travel visit tour ticket tickets e train trains bus ferry cruise car rental hire
		el la los las le les il lo de del des du di da su tu`) {
		all[w] = true
	}
	return all
}()

// ofStations are the words that stations, ports and airports have in common.
var ofStations = func() map[string]bool {
	all := map[string]bool{}
	for _, w := range strings.Fields(`station stazione estacion gare bahnhof hauptbahnhof hbf hb bf centrale central centraal port puerto terminal airport aeroporto aeropuerto aeroport flughafen international intl`) {
		all[w] = true
	}
	return all
}()

func compareNames(a, b string) likeness { return compareWords(a, b, nil) }

// compareStations is compareNames for the places that a ride or a rental starts
// and ends at.
func compareStations(a, b string) likeness { return compareWords(a, b, ofStations) }

func compareWords(a, b string, alsoNothing map[string]bool) likeness {
	words := func(s string) map[string]bool {
		all, more := placeWords(s), map[string]bool{}
		for w := range all {
			switch {
			case sayNothing[w]:
				delete(all, w)
			case alsoNothing[w]:
				delete(all, w)
				more[w] = true
			}
		}
		if len(all) == 0 {
			return more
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
	compare := compareNames
	if p.Type == "car_rental" {
		compare = compareStations
	}
	switch compare(name, booked) {
	case alikeNames:
		return sameThingNamed
	case partly:
		return someAlike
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
	return byTitle(like)
}

func byTitle(like likeness) relation {
	switch like {
	case alikeNames:
		return sameThingNamed
	case partly:
		return someAlike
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

// rideEnds are where a ride starts and ends, from and to being what is said
// beside its details.
func rideEnds(details []byte, from, to string) (string, string) {
	return cmp.Or(detail(details, "departure_station", "departure_port"), from), cmp.Or(detail(details, "arrival_station", "arrival_port"), to)
}

// rideTo is relationTo for a train, a bus or a ferry: by its number, both its
// ends, and for one train of a journey when it goes.
func (p ParsedBooking) rideTo(b dbgen.Booking) relation {
	from, to := rideEnds(p.Details, p.DepartureLocation, p.ArrivalLocation)
	bookedFrom, bookedTo := rideEnds(b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String)
	leaves, arrives := compareStations(from, bookedFrom), compareStations(to, bookedTo)
	// Two stations of one town are told apart by all of their words.
	nearer := func(a, than, to string) bool {
		n, _, _ := sharedWords(placeWords(a), placeWords(than))
		m, _, _ := sharedWords(placeWords(a), placeWords(to))
		return n > m
	}
	if (compareStations(from, bookedTo) == alikeNames && (leaves != alikeNames || nearer(from, bookedTo, bookedFrom))) ||
		(compareStations(to, bookedFrom) == alikeNames && (arrives != alikeNames || nearer(to, bookedFrom, bookedTo))) {
		// The way back, on from there, or to there.
		return anotherThing
	}
	elsewhere := leaves == unlike || arrives == unlike
	oneEnd := leaves == alikeNames || arrives == alikeNames
	numbers, booked := rideNumbers(p.Details), rideNumbers(b.DetailsJson)
	numbered := len(numbers) > 0 && len(booked) > 0
	news := p.MailKind != mailItinerary
	start, end := bookingTimestamptz(p.StartTime, p.Timezone), bookingTimestamptz(p.EndTime, cmp.Or(p.EndTimezone, p.Timezone))
	timed := start.Valid && b.StartTime.Valid
	inside := timed && end.Valid && b.EndTime.Valid && !start.Time.Before(b.StartTime.Time) && !end.Time.After(b.EndTime.Time) &&
		end.Time.Sub(start.Time) < b.EndTime.Time.Sub(b.StartTime.Time)
	switch some, all := lists(booked, numbers), lists(numbers, booked); {
	case numbered && (some || all) && !elsewhere && leaves >= partly && arrives >= partly:
		// All of the journey, under the number of one of its trains.
		return sameThingNamed
	case numbered && some && all:
		switch {
		case !elsewhere:
			return sameThingNamed
		case inside && start.Time.Equal(b.StartTime.Time):
			// A ticket may give the number of its first train alone.
			return partOf
		case ofOneTrain(numbers):
			return sameThingNamed
		case news:
			return someAlike
		}
		return anotherThing
	case numbered && some:
		return partOf
	case numbered && all:
		return wholeOf
	case numbered && !elsewhere && oneEnd:
		return otherRide
	case numbered && news && arrives == alikeNames && timed && start.Time.After(b.StartTime.Time) && (!b.EndTime.Valid || start.Time.Before(b.EndTime.Time)):
		return partOf
	case numbered:
		return anotherThing
	case elsewhere && news && inside:
		return partOf
	case elsewhere && news && oneEnd:
		// A port or a station that this mail calls something else.
		return someAlike
	case elsewhere:
		return anotherThing
	case oneEnd:
		return sameThingNamed
	case leaves == partly || arrives == partly:
		return someAlike
	}
	title, bookedTitle := withoutMark(p.Title), withoutMark(withoutCode(b.Title, b.ConfirmationCode.String))
	if strings.EqualFold(title, bookedTitle) {
		return sameThingNamed
	}
	// The way back has the same words.
	return byTitle(min(partly, compareStations(title, bookedTitle)))
}

// about picks, of the bookings of its type that a mail may be about, the one it
// is: the surest, then the nearest in time. coded says that they have its
// confirmation code. ok is false where it is none of them, or a cancellation
// that does not say which of several.
func (p ParsedBooking) about(bookings []dbgen.Booking, coded bool) (b dbgen.Booking, rel relation, ok bool) {
	var nearest time.Duration
	tied := false
	for _, c := range bookings {
		q := p.inHoursOf(c)
		start, timed := parseBookingTime(q.StartTime, q.Timezone)
		both := timed && c.StartTime.Valid
		apart := start.Sub(c.StartTime.Time).Abs()
		r := q.relationTo(c)
		// A mail about one train of a journey is in the journey's text too.
		again := r >= someAlike && p.isOf(c)
		if (again && r != partOf && r != wholeOf) || (both && q.sameByTheClock(c, r, apart, coded)) {
			r = sameThingNamed
		} else if !again && !q.fits(c, r, both, coded, len(bookings) == 1) {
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
	switch {
	case !tied || p.MailKind == mailItinerary:
		return b, rel, ok
	case p.MailKind == mailCancellation, rel < unclear:
		// Shown as one of its own, or nobody would learn of it.
		return dbgen.Booking{}, anotherThing, false
	}
	return b, oneOfSeveral, true
}

// sameByTheClock reports whether a mail is about a booking that starts in the
// same minute, whatever the two are called: nobody is in two places at once. But
// two hotels may both say 15:00, so of those the names must have something in
// common, and one of two tables may be cancelled.
func (p ParsedBooking) sameByTheClock(b dbgen.Booking, r relation, apart time.Duration, coded bool) bool {
	sameMinute := hasTime(p.StartTime) && apart == 0
	switch {
	case r == partOf, r == wholeOf:
		return false
	case isStay(b):
		first, last, ok := p.days(b)
		from, to := bookedDays(b)
		return (r >= unclear && sameMinute) || (r == someAlike && coded && ok && first == from && last == to && last != "" && !p.otherPlace(b))
	case r <= otherTitle && p.MailKind == mailCancellation && !rides[p.Type]:
		return false
	}
	return sameMinute && (coded || r != anotherThing)
}

// fits reports whether a mail can be about a booking it has relation r to, by
// when both are. A confirmation for another day is of another booking.
func (p ParsedBooking) fits(b dbgen.Booking, r relation, dated, coded, only bool) bool {
	start, _ := parseBookingTime(p.StartTime, p.Timezone)
	near := !dated || civilDate(inZone(start, b)) == civilDate(inZone(b.StartTime.Time, b)) || p.overlaps(b)
	confirms := p.MailKind == mailItinerary
	// Two confirmations of one day for two dates are two bookings.
	issued := p.issuedAt()
	oneIssueDay := issued.Valid && b.MailIssuedAt.Valid && civilDate(issued.Time.UTC()) == civilDate(b.MailIssuedAt.Time.UTC())
	switch r {
	case anotherThing:
		return false
	case otherTitle, someAlike:
		if !dated {
			return !confirms && coded
		}
		if confirms || !near || (!coded && r == otherTitle && p.MailKind == mailCancellation) {
			return false
		}
		if ofDays[p.Type] {
			return true
		}
		close := !hasTime(p.StartTime) || start.Sub(b.StartTime.Time).Abs() <= 4*time.Hour
		return close && (!rides[p.Type] || (coded && only))
	case partOf:
		return !confirms || (coded && near)
	case wholeOf:
		return near && (coded || !confirms)
	case otherRide:
		return !confirms || (coded && (near || (p.issuedBefore(b) && !oneIssueDay)))
	}
	if !confirms || near {
		return true
	}
	return coded && !oneIssueDay
}

// isOf reports whether a booking was made or changed by this very mail.
func (p ParsedBooking) isOf(b dbgen.Booking) bool {
	return p.text != "" && slices.ContainsFunc(Mails(b.RawSource.String), func(m string) bool { return strings.TrimSpace(m) == strings.TrimSpace(p.text) })
}

// olderThan is issuedBefore, or a booking having this very mail and a later one.
// Where the mail is behind several, it may be about another of them.
func (p ParsedBooking) olderThan(b dbgen.Booking) bool {
	return p.issuedBefore(b) || (p.isOf(b) && (p.behindSeveral || strings.TrimSpace(Mails(b.RawSource.String)[0]) != strings.TrimSpace(p.text)))
}

// otherPlace reports whether two names that have words in common are plainly of
// two places: "Sol 1" and "Sol 2", or each has its own address.
func (p ParsedBooking) otherPlace(b dbgen.Booking) bool {
	numbers := func(s string) map[string]bool {
		words := placeWords(s)
		maps.DeleteFunc(words, func(w string, _ bool) bool { return strings.Trim(w, "0123456789") != "" })
		return words
	}
	mine := numbers(cmp.Or(nameOf(p.Type, p.Details), p.Title))
	booked := numbers(cmp.Or(nameOf(b.Type, b.DetailsJson), withoutCode(b.Title, b.ConfirmationCode.String)))
	if len(mine) > 0 && len(booked) > 0 && !maps.Equal(mine, booked) {
		return true
	}
	return p.Address != "" && b.Address.String != "" && !samePlace(p.Address, b.Address.String)
}

// ofDays are the types that take up days, one after another.
var ofDays = map[string]bool{"hotel": true, "vacation_rental": true, "car_rental": true, "cruise": true}

// days are the first and the last date of a mail, as days where b is. The last
// is "" where the mail does not say.
func (p ParsedBooking) days(b dbgen.Booking) (first, last string, ok bool) {
	start, ok := parseBookingTime(p.StartTime, p.Timezone)
	if !ok {
		return "", "", false
	}
	zone := endTimezone(&p)
	if _, ok := LoadZone(zone); !ok {
		zone = p.Timezone
	}
	if end, ok := parseBookingTime(p.EndTime, zone); ok {
		last = inZone(end, b).Format(time.DateOnly)
	}
	return inZone(start, b).Format(time.DateOnly), last, true
}

func bookedDays(b dbgen.Booking) (first, last string) {
	if b.StartTime.Valid {
		first = inZone(b.StartTime.Time, b).Format(time.DateOnly)
	}
	if b.EndTime.Valid {
		last = inZone(b.EndTime.Time, b).Format(time.DateOnly)
	}
	return first, last
}

// overlaps reports whether a mail is of a stay, a rental or a cruise with nights
// in common with one that is booked: it was made longer, shorter or moved. One
// that starts on the day the other ends is the next.
func (p ParsedBooking) overlaps(b dbgen.Booking) bool {
	first, last, ok := p.days(b)
	from, to := bookedDays(b)
	if !ok || !ofDays[p.Type] || from == "" || to == "" || first >= to {
		return false
	}
	if last == "" {
		return first >= from
	}
	return last > from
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
