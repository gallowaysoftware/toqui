package booking

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// firstFlightOnly are the details of a flight that are only its first leg's.
var firstFlightOnly = []string{"seat", "cabin_class", "departure_terminal", "arrival_terminal"}

// maxDaysApart stands for a distance in days that is not known.
const maxDaysApart = math.MaxInt32

// flightMerge is a mail about a flight made ready to be merged into one that
// is booked: its journeys take the place of those they are about, and every
// other journey stays.
type flightMerge struct {
	mail ParsedBooking
	// became is, for each journey the booking had, which one it is now.
	became []int
	// replaced is set for another itinerary altogether, fills for the first to
	// name the flight of a booking, and newTimes where the first journey leaves
	// at another time than it did, and for a transfer.
	replaced, fills, newTimes bool
	// older is set for a mail issued before the latest one the booking was
	// taken from, which adds what that has nothing of, and superseded for an
	// older itinerary altogether, which adds nothing.
	older, superseded bool
	// apart is how many days the mail's journeys leave from those they are
	// about, repeats whether it has their flights on their dates, same whether
	// it has no others, and all whether it has every journey that is booked.
	apart              int
	repeats, same, all bool
	// key is the booking's apart_key should the mail give it its code.
	key string
}

// closeTo orders the bookings a mail may be about, the likelier first: one it
// is the same as, one it repeats and adds to, then the nearest in date.
func (m flightMerge) closeTo(other flightMerge) int {
	rank := func(m flightMerge) int {
		switch {
		case m.same:
			return 0
		case m.repeats:
			return 1
		case m.fills:
			return 3
		}
		return 2
	}
	return cmp.Or(rank(m)-rank(other), m.apart-other.apart)
}

// mergeFlight decides what a mail does to a flight already booked. ok is
// false when it cannot tell: the booking is then left as it is, and the mail
// is a booking of its own for the traveler to compare. sameCode says that
// both have one confirmation code, without which another itinerary is another
// booking.
//
// A journey of the mail is one that is booked when it has its flight numbers
// or its end airports (journeyFor). Whatever is decided, legs stay in
// departure order and a journey that is still booked stays a journey of its
// own, or its plan item would go. A date with no time of day never moves a
// flight whose date is known: as often it is the day of a receipt.
func mergeFlight(existing dbgen.Booking, p ParsedBooking, sameCode bool) (flightMerge, bool) {
	if p.MailKind != mailItinerary {
		p.keepProvider(existing)
	}
	if !bookingNamesFlight(existing) {
		m := flightMerge{mail: p.asBooked(), became: []int{0}, fills: true, newTimes: true, apart: maxDaysApart}
		m.mail.Details = overlay(existing.DetailsJson, m.mail.Details, "legs")
		if p.MailKind != mailItinerary {
			m.mail.Details = withAirline(m.mail.Details, existing.DetailsJson)
		}
		return m, true
	}
	older := p.issuedBefore(existing)
	start, hasStart := parseBookingTime(p.StartTime, p.Timezone)
	booked, bookedListed, bookedOK := bookedLegs(existing, start.Location())
	mailed, mailListed, mailOK := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	mailed = withKnownCodes(mailed, airportsOf(booked, existing.DepartureLocation.String, existing.ArrivalLocation.String)...)
	// lent is set where all a list says of when is the mail's start.
	lent := false
	if !mailListed {
		mailed[0].DepartureTime, mailed[0].DepartureTimezone, mailed[0].ArrivalTime = p.StartTime, p.Timezone, onItsClock(p.EndTime, mailed[0].ArrivalTimezone)
	} else if _, dated := legTime(mailed[0].DepartureTime); !dated {
		if lent = lendStart(mailed, p.StartTime, cmp.Or(mailed[0].DepartureTimezone, p.Timezone)); !lent && p.StartTime != "" {
			// Nothing says whose it is.
			p.StartTime, p.EndTime, p.Timezone = "", "", ""
		}
	}
	if !bookedOK || !mailOK || !inDepartureOrder(booked) || !inDepartureOrder(mailed) {
		sameStart := hasStart && existing.StartTime.Valid && start.Equal(existing.StartTime.Time)
		if onlyDate(p.StartTime) {
			// A date the booking lacks takes legs to say.
			if _, dated := legTime(booked[0].DepartureTime); !dated || !sameNumber(mailed[0], booked[0]) {
				return flightMerge{}, false
			}
			sameStart, p.StartTime, p.EndTime, p.Timezone = true, "", "", ""
		}
		return mergeUnreadable(existing, p, booked, mailed, bookedOK, sameStart)
	}

	was, now := FlightJourneys(booked), FlightJourneys(mailed)
	if sameFlights(booked, mailed) {
		// One of the two may lack the times that split it.
		now = splitAs(mailed, was)
	}
	m := flightMerge{mail: p, repeats: true, same: true, all: true, older: older}
	// Without the code, a notice may as well be about a flight nobody has booked
	// here, unless it names the one that no longer goes.
	ours := p.ConfirmationCode != "" && p.ConfirmationCode == existing.ConfirmationCode.String
	swaps := func(booked FlightLeg) bool {
		return p.MailKind == mailNotice && (ours || slices.ContainsFunc(p.CancelledFlights, func(n string) bool { return sameNumber(FlightLeg{FlightNumber: n}, booked) }))
	}
	spots, ok := journeysFor(splitAs(withKnownCodes(booked, airportsOf(mailed, p.DepartureLocation, p.ArrivalLocation)...), was), now, swaps)
	if !ok {
		switch {
		case !sameCode || !otherItinerary(booked, mailed):
			return flightMerge{}, false
		case older:
			m.superseded = true
			return m, len(now) <= len(was)
		case len(now) < len(was) || !hasTime(mailed[0].DepartureTime):
			return flightMerge{}, false
		}
		return replaceFlight(m, mailed)
	}

	type journey struct {
		legs          []FlightLeg
		was, fromMail int
		changed       bool
	}
	// moves reports whether a mail says when a flight with another number leaves,
	// without which it is as likely about the one that this replaced.
	moves := func(legs, part []FlightLeg) bool {
		if len(legs) != len(part) {
			return hasTime(legs[0].DepartureTime) || runIn(legs, part) >= 0
		}
		for k, l := range legs {
			if flightNumber(l) != "" && flightNumber(part[k]) != "" && !sameNumber(l, part[k]) && !hasTime(l.DepartureTime) {
				return false
			}
		}
		return true
	}
	ownCode := sameCode || (p.ConfirmationCode != "" && p.ConfirmationCode == existing.ConfirmationCode.String)
	// changes is set where the mail is news of a flight, and not a word on what
	// is booked already.
	changes := false
	journeys := make([]journey, 0, len(was)+len(now))
	for i, legs := range was {
		journeys = append(journeys, journey{legs, i, -1, false})
	}
	for i, legs := range now {
		s := spots[i]
		if s.journey < 0 {
			journeys = append(journeys, journey{legs, -1, i, true})
			m.same, changes = false, true
			continue
		}
		old := was[s.journey]
		part := old[s.from:s.to]
		m.all = m.all && s.whole
		days := daysApart(legs[0], part[0])
		sum := s.whole && len(old) > 1 && len(legs) == 1 && sumsUp(legs[0], old)
		if !sum && !moves(legs, part) {
			if !ownCode {
				return flightMerge{}, false
			}
			m.apart, m.repeats, m.same = min(m.apart+days, maxDaysApart), false, false
			continue
		}
		if otherDate(legs[0].DepartureTime, part[0].DepartureTime) && (sum || len(legs) == len(part)) {
			if !ownCode || (!older && !sum && !sameFlights(legs, part)) {
				return flightMerge{}, false
			}
			if i == 0 {
				m.mail.StartTime, m.mail.EndTime, m.mail.Timezone = "", "", ""
			}
		}
		if sum || len(legs) == len(part) {
			legs = slices.Clone(legs)
			for k := range legs {
				legs[k] = dropOtherDate(legs[k], part[k])
				if p.MailKind != mailItinerary && sameCarrier(legs[k], part[k]) {
					legs[k].Airline = cmp.Or(part[k].Airline, legs[k].Airline)
				}
			}
		}
		_, booked := legTime(old[0].DepartureTime)
		_, dated := legTime(legs[0].DepartureTime)
		at := -1
		if s.whole {
			at = runIn(legs, old)
		}
		switch {
		case older && len(legs) == len(part) && sameFlights(legs, part):
			legs = fillBlanks(part, legs)
		case older && at >= 0:
			legs = slices.Concat(legs[:at], fillBlanks(old, legs[at:at+len(old)]), legs[at+len(old):])
		case older:
			legs = part
		case sum:
			// It names no flight of its own, so the times of its connection
			// are known only if it leaves when they do.
			if dated && !sameDeparture(legs[0], old[0]) && (!onlyDate(legs[0].DepartureTime) || days != 0) {
				return flightMerge{}, false
			}
			legs = old
		case len(legs) == len(part):
			legs = fillLegs(legs, part)
		case at >= 0:
			legs = slices.Concat(legs[:at], fillLegs(legs[at:at+len(old)], old), legs[at+len(old):])
		case booked && (!dated || otherDate(legs[0].DepartureTime, old[0].DepartureTime)):
			return flightMerge{}, false
		}
		if days == maxDaysApart {
			days = daysApart(legs[0], part[0])
		}
		changes = changes || !sameFlights(legs, part) || !slices.EqualFunc(legs, part, sameTimes)
		m.apart = min(m.apart+days, maxDaysApart)
		m.repeats = m.repeats && days == 0 && sameFlights(legs, part)
		m.same = m.same && m.repeats
		legs = slices.Concat(old[:s.from], legs, old[s.to:])
		journeys[s.journey] = journey{legs, s.journey, -1, true}
		if s.from == 0 {
			journeys[s.journey].fromMail = i
		}
	}
	m.all = m.all && !slices.ContainsFunc(journeys, func(j journey) bool { return j.was >= 0 && j.fromMail < 0 })
	slices.SortStableFunc(journeys, func(a, b journey) int {
		return compareDepartures(a.legs[0], b.legs[0])
	})
	var legs []FlightLeg
	starts := make([]int, len(journeys))
	for i, j := range journeys {
		starts[i] = len(legs)
		legs = append(legs, j.legs...)
	}
	if !inDepartureOrder(legs) {
		return flightMerge{}, false
	}
	partAt := map[int]int{}
	at := 0
	for part, j := range FlightJourneys(legs) {
		partAt[at] = part
		at += len(j)
	}
	m.became = make([]int, len(was))
	for i, j := range journeys {
		part, own := partAt[starts[i]]
		if !own {
			return flightMerge{}, false
		}
		if j.was >= 0 {
			m.became[j.was] = part
		}
	}

	own := journeys[0]
	m.newTimes = own.legs[0].DepartureTime != was[0][0].DepartureTime && !sameDeparture(own.legs[0], was[0][0])
	switch {
	case older && own.was == 0 && own.fromMail == 0 && sameFlights(now[0], was[0]):
		m.mail = m.mail.withoutWhatIsBooked(existing)
	case own.fromMail == 0 && (own.was < 0 || !older):
		if own.was == 0 {
			if !spots[0].whole {
				// It lands where its connection leaves from.
				m.mail.ArrivalLocation, m.mail.EndTime = "", ""
			}
			first, last := was[0][0], was[0][len(was[0])-1]
			if !otherAirport(own.legs[0].DepartureAirport, first.DepartureAirport) {
				m.mail.DepartureLocation = clearerAirport(m.mail.DepartureLocation, existing.DepartureLocation.String)
			}
			if !otherAirport(own.legs[len(own.legs)-1].ArrivalAirport, last.ArrivalAirport) {
				m.mail.ArrivalLocation = clearerAirport(m.mail.ArrivalLocation, existing.ArrivalLocation.String)
			}
		}
		if own.was == 0 && sameFlights(own.legs, was[0]) {
			m.mail.Details = overlay(existing.DetailsJson, p.Details)
		} else {
			m.mail.Details = overlay(existing.DetailsJson, p.Details, firstFlightOnly...)
		}
	case own.was == 0:
		// What the booking says of itself is its first journey's.
		m.mail.StartTime, m.mail.EndTime, m.mail.Timezone = "", "", ""
		m.mail.Address, m.mail.DepartureLocation, m.mail.ArrivalLocation = "", "", ""
		m.mail.Details = existing.DetailsJson
	default:
		m.mail.Address = ""
		m.mail.StartTime, m.mail.EndTime, m.mail.Timezone = own.legs[0].DepartureTime, "", own.legs[0].DepartureTimezone
		m.mail.DepartureLocation, m.mail.ArrivalLocation = own.legs[0].DepartureAirport, own.legs[len(own.legs)-1].ArrivalAirport
		m.mail.Details = overlay(existing.DetailsJson, nil, firstFlightOnly...)
	}
	m.mail.Title = flightTitle(legs)
	if !m.all {
		// The price of a part, or of the change, is not the booking's.
		m.mail.PriceCents, m.mail.Currency = 0, ""
	}
	if older {
		m.mail = m.mail.withoutWhoIsBooked(existing)
	}
	if !changes {
		// A change issued before it and not yet seen is still news.
		m.mail.IssuedAt = ""
	}
	if onlyDate(m.mail.StartTime) {
		m.mail.StartTime = ""
		if !m.newTimes {
			m.mail.Timezone = ""
		}
	}
	if !bookedListed && !mailListed && len(legs) == 1 && !onlyDate(legs[0].DepartureTime) {
		m.mail.Details = withFlight(m.mail.Details, legs[0])
		endOfNonStop(&m.mail)
		return m, true
	}
	m.mail.Details = withLegs(m.mail.Details, legs, own.changed)
	if !own.changed {
		return m, true
	}
	if onlyDate(legs[0].DepartureTime) {
		return m, true
	}
	timesFromLegs(&m.mail)
	if _, ok := parseBookingTime(m.mail.StartTime, m.mail.Timezone); !ok && m.newTimes && existing.StartTime.Valid {
		// Its first flight leaves at a time that cannot be stored.
		return flightMerge{}, false
	}
	return m, true
}

// fillsOnly finds, of the flights booked under a mail's code, the one that it
// adds to without changing it or being a flight beside it. For a cancellation
// that is any, and best one whose number it gives. For a mail with neither a time
// of day nor a booked number it is a dated one, which likely replaced its flight.
func (p ParsedBooking) fillsOnly(coded []dbgen.Booking) (about dbgen.Booking, ok bool) {
	mailed, _, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	mailed[0].DepartureTime = cmp.Or(mailed[0].DepartureTime, p.StartTime)
	cancels := p.MailKind == mailCancellation
	if !cancels && slices.ContainsFunc(mailed, func(l FlightLeg) bool { return hasTime(l.DepartureTime) }) {
		return about, false
	}
	for _, b := range coded {
		if !bookingNamesFlight(b) {
			continue
		}
		booked, _, _ := bookedLegs(b, time.UTC)
		numbered := slices.ContainsFunc(mailed, func(l FlightLeg) bool {
			return slices.ContainsFunc(booked, func(was FlightLeg) bool { return sameNumber(l, was) })
		})
		if numbered {
			return b, cancels
		}
		if cancels || onBooked(withKnownCodes(mailed, airportsOf(booked, b.DepartureLocation.String, b.ArrivalLocation.String)...), booked) {
			about, ok = b, true
		}
	}
	return about, ok
}

// onBooked reports whether no journey of a mail is dated and on a route that is
// not booked: that is one more flight, if with no time. booked must be dated.
func onBooked(mailed, booked []FlightLeg) bool {
	if _, dated := legTime(booked[0].DepartureTime); !dated {
		return false
	}
	return !slices.ContainsFunc(FlightJourneys(mailed), func(j []FlightLeg) bool {
		from, to := j[0].DepartureAirport, j[len(j)-1].ArrivalAirport
		_, dated := legTime(j[0].DepartureTime)
		return dated && from != "" && to != "" && !slices.ContainsFunc(FlightJourneys(booked), func(was []FlightLeg) bool {
			return slices.ContainsFunc(was, func(l FlightLeg) bool { return sameAirport(from, l.DepartureAirport) }) &&
				slices.ContainsFunc(was, func(l FlightLeg) bool { return sameAirport(to, l.ArrivalAirport) })
		})
	})
}

// mergeUnreadable is mergeFlight where the legs of either side cannot be read
// or put in order. A mail that repeats the booking's start or its first
// flight is about it, and keeps the legs the booking has unless it lists more
// than the one flight. With legs that can be read the number is not enough:
// they would not have the mail's date.
func mergeUnreadable(existing dbgen.Booking, p ParsedBooking, booked, mailed []FlightLeg, bookedOK, sameStart bool) (flightMerge, bool) {
	if !sameStart && (bookedOK || !sameNumber(mailed[0], booked[0])) {
		return flightMerge{}, false
	}
	m := flightMerge{mail: p, repeats: true, same: true, all: true, older: p.issuedBefore(existing)}
	if m.older {
		m.mail = p.withoutWhatIsBooked(existing).withoutWhoIsBooked(existing)
	}
	m.mail.Title = ""
	if len(booked) == 1 {
		m.mail.Title = flightTitle([]FlightLeg{fillLeg(booked[0], mailed[0])})
	}
	was, now := len(FlightJourneys(booked)), len(FlightJourneys(mailed))
	if m.older || len(mailed) < 2 || now < was || !inDepartureOrder(mailed) {
		m.mail.Details, now = nil, was
	} else {
		if sameNumber(mailed[0], booked[0]) {
			mailed[0] = fillLeg(mailed[0], booked[0])
		}
		m.mail.Details = withLegs(p.Details, mailed, false)
		m.mail.Title = flightTitle(mailed)
		if p.MailKind != mailItinerary {
			m.mail.Details = withAirline(m.mail.Details, existing.DetailsJson)
		}
	}
	for i := range min(was, now) {
		m.became = append(m.became, i)
	}
	return m, true
}

// replaceFlight takes the mail whole.
func replaceFlight(m flightMerge, legs []FlightLeg) (flightMerge, bool) {
	m.replaced, m.newTimes, m.repeats, m.same = true, true, false, false
	out := FlightJourneys(legs)[0]
	if m.mail.DepartureLocation == "" {
		m.mail.DepartureLocation = out[0].DepartureAirport
	}
	if m.mail.ArrivalLocation == "" {
		m.mail.ArrivalLocation = out[len(out)-1].ArrivalAirport
	}
	m.mail.Title = flightTitle(legs)
	// For a mail that lists none too, or the booking would keep those it had.
	m.mail.Details = withLegs(m.mail.Details, legs, false)
	timesFromLegs(&m.mail)
	_, ok := parseBookingTime(m.mail.StartTime, m.mail.Timezone)
	return m, ok
}

// spot is where in a booking a journey of a mail belongs: legs from up to to
// of one of its journeys, whole if that is all of it; journey -1 for a
// journey the booking does not have.
type spot struct {
	journey, from, to int
	whole             bool
}

// journeysFor finds the spot of each journey of a mail. ok is false when one
// has none, unless the mail has every journey that is booked and so is the
// itinerary whole, with more to it. swaps is journeyFor's.
func journeysFor(was, now [][]FlightLeg, swaps func(FlightLeg) bool) (spots []spot, ok bool) {
	whole := func(j int) spot { return spot{j, 0, len(was[j]), true} }
	if len(was) == len(now) {
		for i := range now {
			if journeyFit(now[i], was[i]) == 0 || runIn(was[i], now[i]) >= 0 {
				break
			}
			spots = append(spots, whole(i))
		}
		if len(spots) == len(now) {
			return spots, true
		}
	}

	spots = make([]spot, len(now))
	claims := map[int][]int{}
	for i, legs := range now {
		s, found := journeyFor(was, legs, swaps)
		if !found {
			s = spot{journey: -1}
		} else {
			claims[s.journey] = append(claims[s.journey], i)
		}
		spots[i] = s
	}
	more := false
	for j, by := range claims {
		at, sure := nearest(by, func(i int) int { return daysApart(now[i][0], was[j][spots[i].from]) })
		if !sure {
			return nil, false
		}
		for _, i := range by {
			if i != at {
				spots[i] = spot{journey: -1}
			}
		}
	}
	for _, s := range spots {
		more = more || s.journey < 0
	}
	return spots, !more || len(claims) == len(was)
}

// runIn finds the flights of a journey, by their numbers and on their date if
// that is known, among those of a longer one; -1 if they are not there.
func runIn(legs, journey []FlightLeg) int {
	for at := 0; len(legs) > len(journey) && at+len(journey) <= len(legs); at++ {
		_, dated := legTime(journey[0].DepartureTime)
		if run := legs[at : at+len(journey)]; allNumbered(journey) && allNumbered(run) && sameFlights(run, journey) && (!dated || daysApart(run[0], journey[0]) == 0) {
			return at
		}
	}
	return -1
}

// journeyFor finds the spot of one journey: legs that repeat it, number and
// date if it has one, or that it repeats and adds to, then the journey that
// fits it best, the nearest in date of several, and then the one flight that
// its time alone picks out or, if swaps says it can, whose place in a connection
// it takes.
func journeyFor(was [][]FlightLeg, legs []FlightLeg, swaps func(FlightLeg) bool) (spot, bool) {
	var runs []spot
	_, dated := legTime(legs[0].DepartureTime)
	for j, old := range was {
		for from := 0; from+len(legs) <= len(old); from++ {
			run := old[from : from+len(legs)]
			if sameFlights(run, legs) && allNumbered(legs) && (!dated || daysApart(run[0], legs[0]) == 0) {
				runs = append(runs, spot{j, from, from + len(legs), len(legs) == len(old)})
			}
		}
		if runIn(legs, old) >= 0 {
			runs = append(runs, spot{j, 0, len(old), true})
		}
	}
	if len(runs) == 1 {
		return runs[0], true
	}

	best := 0
	var fits []spot
	for j, old := range was {
		fit := journeyFit(legs, old)
		if fit == 0 || fit < best {
			continue
		}
		if fit > best {
			best, fits = fit, nil
		}
		fits = append(fits, spot{j, 0, len(old), true})
	}
	if len(fits) == 0 && len(legs) == 1 {
		for j, old := range was {
			for from := range old {
				if picksOut(legs[0], old[from]) || (swaps(old[from]) && takesPlaceOf(legs[0], old[from])) {
					fits = append(fits, spot{j, from, from + 1, len(old) == 1})
				}
			}
		}
	}
	return nearest(fits, func(s spot) int { return daysApart(was[s.journey][s.from], legs[0]) })
}

// journeyFit says how surely two journeys are one: 2 for the same flight
// numbers between the same airports, 1 for either, 0 for neither.
func journeyFit(a, b []FlightLeg) int {
	fit := 0
	if len(a) == len(b) && allNumbered(a) && slices.EqualFunc(a, b, sameNumber) {
		fit++
	}
	if sameAirport(a[0].DepartureAirport, b[0].DepartureAirport) && sameAirport(a[len(a)-1].ArrivalAirport, b[len(b)-1].ArrivalAirport) {
		fit++
	}
	return fit
}

// picksOut reports whether a flight whose airports say nothing certain is
// the booked one by its departure, to the minute if both say it. Two that have
// numbers were compared by them before (journeyFor).
func picksOut(leg, booked FlightLeg) bool {
	if otherAirport(leg.DepartureAirport, booked.DepartureAirport) || otherAirport(leg.ArrivalAirport, booked.ArrivalAirport) {
		return false
	}
	if flightNumber(leg) != "" && flightNumber(booked) != "" {
		return false
	}
	return sameDeparture(leg, booked) || (daysApart(leg, booked) == 0 && (onlyDate(leg.DepartureTime) || onlyDate(booked.DepartureTime)))
}

// takesPlaceOf reports whether a flight goes where a booked one does, on its date.
func takesPlaceOf(leg, booked FlightLeg) bool {
	return hasTime(leg.DepartureTime) && daysApart(leg, booked) == 0 &&
		sameAirport(leg.DepartureAirport, booked.DepartureAirport) && sameAirport(leg.ArrivalAirport, booked.ArrivalAirport)
}

// nearest returns the one of all that is fewest days away; none if two are.
func nearest[T any](all []T, days func(T) int) (at T, ok bool) {
	best := maxDaysApart
	for i, t := range all {
		d := days(t)
		switch {
		case i == 0 || d < best:
			at, best, ok = t, d, true
		case d == best:
			ok = false
		}
	}
	return at, ok
}

// otherItinerary reports whether two flights certainly have no airport in
// common, which takes a code for every one.
func otherItinerary(a, b []FlightLeg) bool {
	for _, x := range a {
		for _, y := range b {
			for _, from := range []string{x.DepartureAirport, x.ArrivalAirport} {
				if !otherAirport(from, y.DepartureAirport) || !otherAirport(from, y.ArrivalAirport) {
					return false
				}
			}
		}
	}
	return true
}

// sumsUp reports whether leg may be a connection given as one flight: by the
// number of its first, or none.
func sumsUp(leg FlightLeg, connection []FlightLeg) bool {
	return flightNumber(leg) == "" || sameNumber(leg, connection[0])
}

// sameFlights reports whether two lists are of the same flights, on whatever
// dates: by number and by airports, where both say them.
func sameFlights(a, b []FlightLeg) bool {
	return slices.EqualFunc(a, b, func(x, y FlightLeg) bool {
		if otherAirport(x.DepartureAirport, y.DepartureAirport) || otherAirport(x.ArrivalAirport, y.ArrivalAirport) {
			return false
		}
		if flightNumber(x) != "" && flightNumber(y) != "" {
			return sameNumber(x, y)
		}
		return sameAirport(x.DepartureAirport, y.DepartureAirport) && sameAirport(x.ArrivalAirport, y.ArrivalAirport)
	})
}

func allNumbered(legs []FlightLeg) bool {
	return !slices.ContainsFunc(legs, func(l FlightLeg) bool { return flightNumber(l) == "" })
}

func flightNumber(l FlightLeg) string {
	return strings.ToUpper(strings.Join(strings.Fields(l.FlightNumber), ""))
}

var (
	airlineNumber = regexp.MustCompile(`^([A-Z]{2,3}|[A-Z][0-9]|[0-9][A-Z])0*([1-9][0-9]{0,3}[A-Z]?)$`)
	plainNumber   = regexp.MustCompile(`^0*([1-9][0-9]{0,3}[A-Z]?)$`)
)

// sameNumber reports whether two flights have one number, "1234" being the
// number of "AC1234" too: a parser gives the airline apart from it as often.
func sameNumber(a, b FlightLeg) bool {
	n, m := flightNumber(a), flightNumber(b)
	if n == "" || m == "" || n == m {
		return n != "" && n == m
	}
	_, n1 := splitNumber(n)
	_, n2 := splitNumber(m)
	return n1 == n2 && n1 != "" && sameCarrier(a, b)
}

// sameCarrier reports whether nothing in the numbers of two flights says that
// they are of two airlines.
func sameCarrier(a, b FlightLeg) bool {
	a1, _ := splitNumber(flightNumber(a))
	a2, _ := splitNumber(flightNumber(b))
	return a1 == a2 || a1 == "" || a2 == ""
}

func splitNumber(n string) (airline, number string) {
	if at := airlineNumber.FindStringSubmatch(n); at != nil {
		return at[1], at[2]
	}
	if at := plainNumber.FindStringSubmatch(n); at != nil {
		return "", at[1]
	}
	return n, ""
}

// compareDepartures orders two flights, by date alone where one has no more;
// 0 where nothing says which is first.
func compareDepartures(a, b FlightLeg) int {
	at, ok1 := legTime(a.DepartureTime)
	bt, ok2 := legTime(b.DepartureTime)
	switch {
	case !ok1 || !ok2:
		return 0
	case onlyDate(a.DepartureTime) || onlyDate(b.DepartureTime):
		return civilDate(at).Time.Compare(civilDate(bt).Time)
	}
	return at.Compare(bt)
}

// namesFlight reports whether anything a mail or a booking says of a flight
// tells which flight it is: its number, both its ends, or one of them and the
// time it leaves. A receipt, a fee or a cancellation may say nothing but the
// code, and "Your trip to Cancun begins on 13 March" little more. A start alone
// is not enough, as such a mail's is as often the day it was bought.
func namesFlight(details []byte, from, to string, hasStart bool) bool {
	legs, _, readable := flightAsLegs(details, from, to)
	return !readable || slices.ContainsFunc(legs, func(l FlightLeg) bool {
		return l.names() || hasTime(l.DepartureTime) || (hasStart && strings.TrimSpace(l.DepartureAirport+l.ArrivalAirport) != "")
	})
}

// names reports whether a leg has its number or both its airports.
func (l FlightLeg) names() bool {
	return strings.TrimSpace(l.FlightNumber) != "" || (strings.TrimSpace(l.DepartureAirport) != "" && strings.TrimSpace(l.ArrivalAirport) != "")
}

// dropEmptyLegs takes from a flight's details the legs that have no number,
// airport or time: a receipt's may say nothing but the cabin.
func dropEmptyLegs(details json.RawMessage) json.RawMessage {
	var d map[string]json.RawMessage
	var legs []json.RawMessage
	if json.Unmarshal(details, &d) != nil || json.Unmarshal(d["legs"], &legs) != nil {
		return details
	}
	kept := slices.DeleteFunc(slices.Clone(legs), func(raw json.RawMessage) bool {
		var l FlightLeg
		return json.Unmarshal(raw, &l) == nil && strings.TrimSpace(l.FlightNumber+l.DepartureAirport+l.ArrivalAirport+l.DepartureTime+l.ArrivalTime) == ""
	})
	switch len(kept) {
	case len(legs):
		return details
	case 0:
		delete(d, "legs")
	default:
		d["legs"], _ = json.Marshal(kept)
	}
	out, err := json.Marshal(d)
	if err != nil {
		return details
	}
	return out
}

func bookingNamesFlight(b dbgen.Booking) bool {
	return namesFlight(b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String, b.StartTime.Valid)
}

func (p ParsedBooking) numbersFlight() bool {
	legs, _, _ := flightAsLegs(p.Details, "", "")
	return slices.ContainsFunc(legs, func(l FlightLeg) bool { return flightNumber(l) != "" })
}

func (p ParsedBooking) namesFlight() bool {
	return namesFlight(p.Details, p.DepartureLocation, p.ArrivalLocation, hasTime(p.StartTime))
}

// sameDeparture reports whether two flights leave at one minute of one day.
func sameDeparture(a, b FlightLeg) bool {
	at, ok1 := legTime(a.DepartureTime)
	bt, ok2 := legTime(b.DepartureTime)
	return ok1 && ok2 && at.Equal(bt)
}

// sameTimes reports whether two flights leave and arrive at the same times, or
// neither says one.
func sameTimes(a, b FlightLeg) bool {
	arrival := func(l FlightLeg) FlightLeg { return FlightLeg{DepartureTime: l.ArrivalTime} }
	return (a.DepartureTime == b.DepartureTime || sameDeparture(a, b)) && (a.ArrivalTime == b.ArrivalTime || sameDeparture(arrival(a), arrival(b)))
}

func daysApart(a, b FlightLeg) int {
	at, ok1 := legTime(a.DepartureTime)
	bt, ok2 := legTime(b.DepartureTime)
	if !ok1 || !ok2 {
		return maxDaysApart
	}
	days := int(civilDate(at).Time.Sub(civilDate(bt).Time) / (24 * time.Hour))
	return max(days, -days)
}

// splitAs cuts legs into journeys of the lengths those of like have.
func splitAs(legs []FlightLeg, like [][]FlightLeg) [][]FlightLeg {
	var out [][]FlightLeg
	for _, j := range like {
		out, legs = append(out, legs[:len(j)]), legs[len(j):]
	}
	return out
}

// lendStart gives the first of the flights a list has the start of the mail or
// the booking it is in, which is when the first leaves, unless another of the
// list may leave no later.
func lendStart(legs []FlightLeg, at, zone string) bool {
	first := legs[0]
	first.DepartureTime, first.DepartureTimezone = at, zone
	if _, ok := legTime(at); !ok || slices.ContainsFunc(legs[1:], func(l FlightLeg) bool {
		_, dated := legTime(l.DepartureTime)
		return dated && compareDepartures(first, l) >= 0
	}) {
		return false
	}
	legs[0] = first
	return true
}

// bookedLegs is flightAsLegs for a booking, whose start is when a first flight
// with no time of its own leaves: on the clock of its zone, or of loc.
func bookedLegs(b dbgen.Booking, loc *time.Location) (legs []FlightLeg, listed, ok bool) {
	legs, listed, ok = flightAsLegs(b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String)
	if !b.StartTime.Valid || (listed && hasTime(legs[0].DepartureTime)) {
		return legs, listed, ok
	}
	zone := cmp.Or(legs[0].DepartureTimezone, b.Timezone.String)
	if own, zoned := LoadZone(zone); zoned {
		loc = own
	} else {
		zone = legs[0].DepartureTimezone
	}
	lendStart(legs, b.StartTime.Time.In(loc).Format("2006-01-02T15:04:05"), zone)
	return legs, listed, ok
}

// flightAsLegs returns the legs a flight's details list, in departure order
// where their times give one, or the one leg of a flight that lists none,
// which is how the parser gives a non-stop. A sole leg is the flight the
// details are of, unless they name another. ok is false for a list that cannot
// be read.
func flightAsLegs(details []byte, from, to string) (legs []FlightLeg, listed, ok bool) {
	var leg FlightLeg
	// The details of a flight name its number and airports as a leg does.
	_ = json.Unmarshal(details, &leg)
	leg.DepartureAirport, leg.ArrivalAirport = cmp.Or(leg.DepartureAirport, from), cmp.Or(leg.ArrivalAirport, to)
	if legs = flightLegs("flight", details); len(legs) > 0 {
		if sole := &legs[0]; len(legs) == 1 && (flightNumber(*sole) == "" || sameNumber(*sole, leg)) && !otherAirport(sole.DepartureAirport, leg.DepartureAirport) && !otherAirport(sole.ArrivalAirport, leg.ArrivalAirport) {
			sole.FlightNumber = cmp.Or(sole.FlightNumber, leg.FlightNumber)
			sole.DepartureAirport, sole.ArrivalAirport = cmp.Or(sole.DepartureAirport, leg.DepartureAirport), cmp.Or(sole.ArrivalAirport, leg.ArrivalAirport)
		}
		if !inDepartureOrder(legs) {
			sorted := slices.Clone(legs)
			slices.SortStableFunc(sorted, compareDepartures)
			legs = sorted
		}
		if sameNumber(legs[0], leg) {
			legs[0].Airline = cmp.Or(legs[0].Airline, leg.Airline)
		}
		return legs, true, true
	}
	leg.DepartureTime, leg.ArrivalTime = "", ""
	var list struct {
		Legs any `json:"legs"`
	}
	_ = json.Unmarshal(details, &list)
	empty, isList := list.Legs.([]any)
	return []FlightLeg{leg}, false, list.Legs == nil || (isList && len(empty) == 0)
}

// fillLegs gives each leg what it leaves out and the one it replaces says: a
// time of day too, where it has only the date of it. An arrival goes with its
// departure, and the rest with the flight number.
func fillLegs(legs, was []FlightLeg) []FlightLeg {
	out := slices.Clone(legs)
	for i := range out {
		out[i] = fillLeg(out[i], was[i])
	}
	return out
}

func fillLeg(leg, was FlightLeg) FlightLeg {
	keep := func(s *string, was string) {
		if strings.TrimSpace(*s) == "" {
			*s = was
		}
	}
	if repeatsTime(leg.DepartureTime, was.DepartureTime) {
		leg.DepartureTime, leg.DepartureTimezone = was.DepartureTime, was.DepartureTimezone
	}
	if (leg.DepartureTime == was.DepartureTime || sameDeparture(leg, was)) && repeatsTime(leg.ArrivalTime, was.ArrivalTime) {
		leg.ArrivalTime = was.ArrivalTime
	}
	leg.DepartureAirport = clearerAirport(leg.DepartureAirport, was.DepartureAirport)
	leg.ArrivalAirport = clearerAirport(leg.ArrivalAirport, was.ArrivalAirport)
	if !otherAirport(leg.DepartureAirport, was.DepartureAirport) {
		keep(&leg.DepartureTimezone, was.DepartureTimezone)
	}
	if !otherAirport(leg.ArrivalAirport, was.ArrivalAirport) {
		keep(&leg.ArrivalTimezone, was.ArrivalTimezone)
	}
	if flightNumber(leg) == "" || sameNumber(leg, was) {
		if len(flightNumber(leg)) <= len(flightNumber(was)) {
			// Its title says it, and is not to change with the spelling.
			leg.FlightNumber = was.FlightNumber
		}
		keep(&leg.Airline, was.Airline)
		keep(&leg.Cabin, was.Cabin)
	}
	return leg
}

// fillBlanks gives flights as booked what they have nothing of and an older
// mail says, and changes no name they go by.
func fillBlanks(booked, older []FlightLeg) []FlightLeg {
	out := fillLegs(booked, older)
	for i, b := range booked {
		out[i].FlightNumber = cmp.Or(b.FlightNumber, out[i].FlightNumber)
		out[i].DepartureAirport = cmp.Or(b.DepartureAirport, out[i].DepartureAirport)
		out[i].ArrivalAirport = cmp.Or(b.ArrivalAirport, out[i].ArrivalAirport)
	}
	return out
}

// otherDate reports whether a mail's time is a date with no time of day, and
// not that of the booked one.
func otherDate(mailed, booked string) bool {
	_, known := legTime(booked)
	return known && onlyDate(mailed) && !repeatsTime(mailed, booked)
}

func dropOtherDate(leg, was FlightLeg) FlightLeg {
	if otherDate(leg.DepartureTime, was.DepartureTime) {
		leg.DepartureTime, leg.ArrivalTime = "", ""
	}
	if (repeatsTime(leg.DepartureTime, was.DepartureTime) || sameDeparture(leg, was)) && otherDate(leg.ArrivalTime, was.ArrivalTime) {
		leg.ArrivalTime = ""
	}
	return leg
}

// repeatsTime reports whether a mail's time says nothing that the booked one
// does not: it cannot be read, or is the date of it and no time of day.
func repeatsTime(mailed, booked string) bool {
	at, ok1 := legTime(mailed)
	was, ok2 := legTime(booked)
	return !ok1 || (ok2 && onlyDate(mailed) && civilDate(at) == civilDate(was))
}

// overlay is the details of a booking, but for those named in without, with
// what a mail's say put over them.
func overlay(details, mail []byte, without ...string) json.RawMessage {
	d, over := map[string]any{}, map[string]any{}
	_ = json.Unmarshal(details, &d)
	_ = json.Unmarshal(mail, &over)
	if d == nil {
		d = map[string]any{}
	}
	for _, k := range without {
		delete(d, k)
	}
	for k, v := range over {
		if v != nil && v != "" {
			d[k] = v
		}
	}
	out, err := json.Marshal(d)
	if err != nil {
		return details
	}
	return out
}

// withLegs puts legs in a flight's details; with first, also what the details
// say of the first of them.
func withLegs(details []byte, legs []FlightLeg, first bool) json.RawMessage {
	d := map[string]any{}
	_ = json.Unmarshal(details, &d)
	if d == nil {
		d = map[string]any{}
	}
	d["legs"] = legs
	if first && len(legs) > 0 {
		d["flight_number"], d["airline"] = legs[0].FlightNumber, legs[0].Airline
		d["departure_airport"], d["arrival_airport"] = legs[0].DepartureAirport, legs[0].ArrivalAirport
	}
	out, err := json.Marshal(d)
	if err != nil {
		return details
	}
	return out
}

// withFlight is the details of a flight that lists no legs, with its number,
// airline, airports and arrival zone as leg has them.
func withFlight(details []byte, leg FlightLeg) json.RawMessage {
	names, err := json.Marshal(FlightLeg{FlightNumber: leg.FlightNumber, Airline: leg.Airline, DepartureAirport: leg.DepartureAirport, ArrivalAirport: leg.ArrivalAirport, ArrivalTimezone: leg.ArrivalTimezone})
	if err != nil {
		return details
	}
	return overlay(details, names, "arrival_timezone")
}

// withAirline is the details of a mail with the airline booked says, if any.
func withAirline(details, booked []byte) json.RawMessage {
	var was FlightLeg
	_ = json.Unmarshal(booked, &was)
	airline, err := json.Marshal(FlightLeg{Airline: was.Airline})
	if err != nil {
		return details
	}
	return overlay(details, airline)
}

// firstKey is the apart_key of a type's first booking under a code that a
// booking of another type has. It is one for whatever mail makes it, so that of
// two at once only one does and the other finds it, and sorts before every
// apartKey.
func firstKey(bookingType string) string { return "-" + bookingType }

// apartKey names what a mail is about, a flight by its flights and anything
// else by its name and place, so that one kept apart from the booking that has
// its confirmation code is not kept twice.
func apartKey(p ParsedBooking) string {
	h := sha256.New()
	write := func(parts ...string) { h.Write([]byte(strings.Join(parts, "\x1f") + "\x1e")) }
	write(p.Type, p.StartTime)
	if p.Type != "flight" || !p.namesFlight() {
		write(strings.ToUpper(strings.TrimSpace(p.Title)), p.Address, p.DepartureLocation, p.ArrivalLocation)
		return hex.EncodeToString(h.Sum(nil))
	}
	legs, _, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	for _, l := range legs {
		write(flightNumber(l), airportKey(l.DepartureAirport), airportKey(l.ArrivalAirport), l.DepartureTime)
	}
	return hex.EncodeToString(h.Sum(nil))
}
