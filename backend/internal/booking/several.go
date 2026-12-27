package booking

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// furtherBookings are the bookings of a list that can be read: one that cannot
// does not keep the others from being imported.
type furtherBookings []ParsedBooking

func (f *furtherBookings) UnmarshalJSON(raw []byte) error {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		list = []json.RawMessage{raw}
	}
	for _, one := range list {
		var b ParsedBooking
		if err := json.Unmarshal(one, &b); err != nil {
			slog.Warn("one of several bookings of a mail cannot be read", "error", err)
			continue
		}
		*f = append(*f, b)
	}
	return nil
}

// parsedMail reads the parser's answer. Of a list, which it was not asked for,
// the rest is booked beside the first.
func parsedMail(raw []byte) (parsed ParsedBooking, err error) {
	if !bytes.HasPrefix(raw, []byte("[")) {
		err = json.Unmarshal(raw, &parsed)
		return parsed, err
	}
	var list furtherBookings
	if err := json.Unmarshal(raw, &list); err != nil {
		return parsed, err
	}
	if len(list) == 0 {
		if string(bytes.Join(bytes.Fields(raw), nil)) != "[]" {
			return parsed, errors.New("a list with no booking that can be read")
		}
		return ParsedBooking{Type: "none"}, nil
	}
	parsed = list[0]
	parsed.AlsoBooked = append(parsed.AlsoBooked, list[1:]...)
	return parsed, nil
}

// further lists the bookings a mail has beside its main one.
func (p ParsedBooking) further() (all []ParsedBooking) {
	for _, b := range p.AlsoBooked {
		kind := strings.ToLower(strings.TrimSpace(b.Type))
		named := strings.TrimSpace(b.Title) != "" && b.StartTime+b.ConfirmationCode != ""
		if b.booksNothing() || (!validBookingTypes[kind] && !named) || (kind == "flight" && !b.saysFlight()) {
			slog.Info("a further booking of a mail is left out, as nothing says what it is")
			continue
		}
		b.MailKind, b.IssuedAt = cmp.Or(b.MailKind, p.MailKind), cmp.Or(b.IssuedAt, p.IssuedAt)
		b.tidy()
		all = append(all, b)
	}
	return all
}

// saysFlight reports whether a flight has a code, a number or an airport, by which
// it can be told from another of its mail.
func (p ParsedBooking) saysFlight() bool {
	if p.ConfirmationCode != "" {
		return true
	}
	legs, _ := p.mailedLegs()
	return slices.ContainsFunc(legs, func(l FlightLeg) bool {
		return strings.TrimSpace(l.FlightNumber+l.DepartureAirport+l.ArrivalAirport) != ""
	})
}

// each lists the bookings of a mail, the main one first. One that nothing tells
// from an earlier one is left out. Trains of one mail share its code.
func (p ParsedBooking) each() []ParsedBooking {
	p.AlsoBooked = p.further()
	p.pricedAsIn(p.text)
	p = p.firstOfSummary()
	all := []ParsedBooking{p}
	for _, b := range p.AlsoBooked {
		i := slices.IndexFunc(all, func(o ParsedBooking) bool { return b.beside(o) != anotherThing })
		if i < 0 {
			if first := slices.IndexFunc(all, func(o ParsedBooking) bool { return o.Type == b.Type }); first >= 0 && rides[b.Type] {
				b.ConfirmationCode = cmp.Or(b.ConfirmationCode, all[first].ConfirmationCode)
			}
			all = append(all, b)
			continue
		}
		switch {
		case b.beside(all[i]) == wholeOf:
			b.ConfirmationCode = cmp.Or(b.ConfirmationCode, all[i].ConfirmationCode)
			if b.PriceCents <= 0 {
				b.PriceCents, b.Currency, b.PriceIs = all[i].PriceCents, all[i].Currency, all[i].PriceIs
			}
			all[i] = b
			trains := slices.DeleteFunc(slices.Clone(all[i+1:]), func(o ParsedBooking) bool { return o.beside(b) == partOf })
			all = append(all[:i+1], trains...)
		case b.Type == "transfer" && all[i].alsoRides(b), b.Type == "flight" && all[i].alsoFlies(b):
			all[i].addPrice(b)
		}
	}
	return all
}

// beside is what p is to another booking of its mail: anotherThing unless
// nothing tells them apart, or they are to be one booking as two flights or
// transfers under one code are.
func (p ParsedBooking) beside(o ParsedBooking) relation {
	if likeType(o.Type) != likeType(p.Type) ||
		(o.ConfirmationCode != "" && p.ConfirmationCode != "" && !strings.EqualFold(o.ConfirmationCode, p.ConfirmationCode)) {
		return anotherThing
	}
	if p.Type == "flight" || p.Type == "transfer" {
		return sameThingNamed
	}
	r := p.relationTo(dbgen.Booking{
		Type: o.Type, Title: o.Title, DetailsJson: o.Details, ConfirmationCode: pgtype.Text{String: o.ConfirmationCode, Valid: true},
		DepartureLocation: pgtype.Text{String: o.DepartureLocation, Valid: true}, ArrivalLocation: pgtype.Text{String: o.ArrivalLocation, Valid: true},
	})
	at, dated := parseBookingTime(p.StartTime, "UTC")
	other, otherDated := parseBookingTime(o.StartTime, "UTC")
	otherDay := dated && otherDated && civilDate(at) != civilDate(other)
	switch {
	case r == partOf && (!otherDay || o.lasts(at)), r == wholeOf && (!otherDay || p.lasts(other)):
		return r
	case r == partOf, r == wholeOf, otherDay, r < unclear:
		return anotherThing
	case dated && otherDated && hasTime(p.StartTime) && hasTime(o.StartTime) && !at.Equal(other) && !ofDays[p.Type]:
		return anotherThing
	}
	return sameThingNamed
}

// lasts reports whether a journey is still on its way at t, on some day after
// the one it starts on.
func (p ParsedBooking) lasts(t time.Time) bool {
	start, ok := parseBookingTime(p.StartTime, "UTC")
	end, ends := parseBookingTime(p.EndTime, "UTC")
	return ok && ends && start.Before(t) && !civilDate(end).Time.Before(civilDate(t).Time)
}

// meets reports whether a ride and a booked one have a day in common, as a train
// and its journey do, or one of them does not say when it is.
func (p ParsedBooking) meets(b dbgen.Booking) bool {
	first, last, ok := p.days(b)
	from, to := bookedDays(b)
	return !ok || from == "" || (first <= max(from, to) && from <= max(first, last))
}

// firstOfSummary is the main booking of a mail as the first of its trains, where
// the parser gave the order as a whole and then every train of it: the two leave
// in the same minute, or the whole goes from the first one's start to the last
// one's end.
func (p ParsedBooking) firstOfSummary() ParsedBooking {
	var trains []int
	for i, b := range p.AlsoBooked {
		if b.Type == p.Type {
			trains = append(trains, i)
		}
	}
	if !rides[p.Type] || len(trains) < 2 {
		return p
	}
	first, last := p.AlsoBooked[trains[0]], p.AlsoBooked[trains[len(trains)-1]]
	from, to := rideEnds(p.Details, p.DepartureLocation, p.ArrivalLocation)
	firstFrom, firstTo := rideEnds(first.Details, first.DepartureLocation, first.ArrivalLocation)
	_, lastTo := rideEnds(last.Details, last.DepartureLocation, last.ArrivalLocation)
	leaves := compareStations(from, firstFrom)
	sameMinute := hasTime(p.StartTime) && p.StartTime == first.StartTime && leaves != unlike
	overAll := p.StartTime == first.StartTime && leaves == alikeNames && compareStations(to, lastTo) == alikeNames && compareStations(to, firstTo) == unlike
	if !sameMinute && !overAll {
		return p
	}
	priced := !slices.ContainsFunc(trains, func(i int) bool { return p.AlsoBooked[i].PriceCents <= 0 })
	rest := slices.Clone(p.AlsoBooked)
	for _, i := range trains {
		rest[i].ConfirmationCode = cmp.Or(rest[i].ConfirmationCode, p.ConfirmationCode)
		if !priced && p.PriceCents > 0 {
			rest[i].PriceCents, rest[i].Currency = 0, ""
		}
	}
	first = rest[trains[0]]
	if !priced && p.PriceCents > 0 {
		first.PriceCents, first.Currency, first.PriceIs = p.PriceCents, p.Currency, p.PriceIs
	}
	first.Title, first.Provider, first.Timezone = cmp.Or(first.Title, p.Title), cmp.Or(first.Provider, p.Provider), cmp.Or(first.Timezone, p.Timezone)
	first.NumGuests = cmp.Or(first.NumGuests, p.NumGuests)
	first.AlsoBooked = slices.Delete(rest, trains[0], trains[0]+1)
	return first
}

// addPrice adds the price of a booking that p now stands for too.
func (p *ParsedBooking) addPrice(b ParsedBooking) {
	switch {
	case b.PriceCents <= 0:
	case p.PriceCents <= 0:
		p.PriceCents, p.Currency, p.PriceIs = b.PriceCents, b.Currency, b.PriceIs
	case strings.EqualFold(p.Currency, b.Currency):
		p.PriceCents += b.PriceCents
	}
}

// alsoRides adds the trips of a transfer that a parser gave apart, where it is
// told to list them, and reports whether there were any.
func (p *ParsedBooking) alsoRides(b ParsedBooking) bool {
	trips := p.mailedTrips()
	had := len(trips)
	for i, about := range tripsAbout(b.mailedTrips(), trips) {
		if about == aboutNone {
			trips = append(trips, b.mailedTrips()[i])
		}
	}
	if len(trips) == had {
		return false
	}
	trips, _ = inOrder(trips)
	p.setTrips(trips)
	return true
}

// alsoFlies is alsoRides for the flights of a booking.
func (p *ParsedBooking) alsoFlies(b ParsedBooking) bool {
	legs, ok := p.mailedLegs()
	more, alsoOK := b.mailedLegs()
	if !ok || !alsoOK {
		return false
	}
	had, first := len(legs), legs[0]
	for _, l := range more {
		if !slices.ContainsFunc(legs, func(o FlightLeg) bool { return oneFlight(o, l) }) {
			legs = append(legs, l)
		}
	}
	if len(legs) == had {
		return false
	}
	slices.SortStableFunc(legs, compareDepartures)
	p.Details = withLegs(p.Details, legs, true)
	if legs[0] != first {
		p.StartTime, p.Timezone, p.EndTime = legs[0].DepartureTime, legs[0].DepartureTimezone, ""
		p.DepartureLocation, p.ArrivalLocation = legs[0].DepartureAirport, legs[0].ArrivalAirport
	}
	p.ConfirmationCode = cmp.Or(p.ConfirmationCode, b.ConfirmationCode)
	return true
}

// mailedLegs are the flights a mail gives, with the times of one it does not list.
func (p ParsedBooking) mailedLegs() ([]FlightLeg, bool) {
	legs, listed, ok := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	if !listed {
		legs[0].DepartureTime, legs[0].DepartureTimezone, legs[0].ArrivalTime = p.StartTime, p.Timezone, onItsClock(p.EndTime, legs[0].ArrivalTimezone)
	}
	return legs, ok
}

// oneFlight reports whether two legs of one mail are one flight.
func oneFlight(a, b FlightLeg) bool {
	_, dated := legTime(a.DepartureTime)
	_, otherDated := legTime(b.DepartureTime)
	if dated && otherDated && daysApart(a, b) != 0 {
		return false
	}
	if flightNumber(a) != "" && flightNumber(b) != "" {
		return sameNumber(a, b)
	}
	return sameDeparture(a, b) || (!otherAirport(a.DepartureAirport, b.DepartureAirport) && !otherAirport(a.ArrivalAirport, b.ArrivalAirport))
}

// shareOut tells the bookings of a mail apart where the very mail is behind some
// that are booked: each goes with the one it is most like, then with the nearest
// in time, and keeps off those of the others. One of them may have been moved, and
// its neighbour be nearer to where the mail has it.
func shareOut(mails []ParsedBooking, booked []dbgen.Booking) {
	type pair struct {
		mail   int
		booked uuid.UUID
		rel    relation
		apart  time.Duration
	}
	var pairs []pair
	for i := range mails {
		p := &mails[i]
		if p.Type == "flight" {
			continue
		}
		behind := 0
		for _, b := range booked {
			if likeType(b.Type) != likeType(p.Type) || !p.isOf(b) {
				continue
			}
			behind++
			q := p.inHoursOf(b)
			r, apart := q.relationTo(b), time.Duration(math.MaxInt64)
			if start, ok := parseBookingTime(q.StartTime, q.Timezone); ok && b.StartTime.Valid {
				apart = start.Sub(b.StartTime.Time).Abs()
			}
			if r >= someAlike {
				pairs = append(pairs, pair{i, b.ID, r, apart})
			}
		}
		p.behindSeveral = behind > 1
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return cmp.Or(cmp.Compare(b.rel, a.rel), cmp.Compare(a.apart, b.apart)) })
	for len(pairs) > 0 {
		best := pairs[0]
		for i := range mails {
			if i != best.mail {
				mails[i].besides = append(mails[i].besides, best.booked)
			}
		}
		pairs = slices.DeleteFunc(pairs, func(p pair) bool { return p.mail == best.mail || p.booked == best.booked })
	}
}
