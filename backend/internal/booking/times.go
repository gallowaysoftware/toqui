package booking

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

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

// zoned gives a booking whose zone the parser left out, or made up, that of where
// it ends, its trip's, or else UTC: its times would not be stored, and a stay
// with no dates is on no plan. On any clock it has the hour and the date the mail
// says; that the zone is a guess is kept, for the mail that says it (onClockOf).
// The legs of a flight have zones of their own, and so may a later mail about a
// transfer.
func (p *ParsedBooking) zoned(tr dbgen.Trip) {
	_, ok := LoadZone(p.Timezone)
	_, notOffset := parseInstant(p.StartTime)
	if news := p.MailKind == mailNotice || p.MailKind == mailCancellation; news && notOffset != nil && p.Type != "flight" && !p.saysPlace() {
		// Taken from the language of the mail: a tour in Kyoto was moved to an
		// hour in London.
		if p.Type != "car_rental" || !namesPlace(detail(p.Details, "dropoff_location")) {
			p.EndTimezone = ""
		}
		_, tripOK := LoadZone(tr.Timezone.String)
		switch {
		case p.Type == "transfer" && tripOK:
			// With no zone it would have no time if it is not booked yet. If it is,
			// it is read on the booking's clock.
			p.Timezone, ok = tr.Timezone.String, true
		case ok && tripOK:
			ok = false
		case ok && p.Type != "transfer":
			p.guessed = true
		}
	}
	if ok {
		return
	}
	p.Timezone = ""
	_, readable := parseBookingTime(p.StartTime, "UTC")
	if !readable || notOffset == nil || p.Type == "flight" || p.Type == "transfer" {
		return
	}
	p.Timezone, p.guessed = trip.Clock(tr, p.EndTimezone).String(), true
}

// asBefore are words said of a place in place of its name.
var asBefore = []string{"same", "unchanged", "before", "tbd", "tba", "unverandert", "inchange", "inchangee", "mismo", "misma", "cambios", "invariato", "inalterado", "変更なし"}

// namesPlace reports whether a text is the name of a place, and not of a spot
// such as the lobby or word that it is as before.
func namesPlace(s string) bool {
	words := placeWords(s)
	return placeKind(s) == placeNamed && !slices.ContainsFunc(asBefore, func(w string) bool { return words[w] })
}

// saysPlace reports whether the mail names a place that its zone can be of, and
// not just the hotel or the restaurant: a parser gives that as the place too. Where
// a tour meets is no such place: most are a spot, in any words.
func (p ParsedBooking) saysPlace() bool {
	names := []string{p.Provider, withoutMark(p.Title)}
	if p.Type != "car_rental" { // which is named by its pickup
		names = append(names, nameOf(p.Type, p.Details))
	}
	// "Kikunoi Honten" of "Kikunoi" is the restaurant, and so is the reverse.
	ofName := func(name string) bool {
		theirs, its := placeWords(name), placeWords(p.ZonePlace)
		return len(theirs) > 0 && len(its)-len(theirs) <= 1 && allWordsIn(name, p.ZonePlace)
	}
	if namesPlace(p.ZonePlace) && !slices.ContainsFunc(names, ofName) && !slices.ContainsFunc(names[2:], func(name string) bool { return allWordsIn(p.ZonePlace, name) }) && saysWords(p.text, p.ZonePlace) {
		return true
	}
	from, to := rideEnds(p.Details, p.DepartureLocation, p.ArrivalLocation)
	places := []string{p.Address, detail(p.Details, "address")}
	switch p.Type {
	case "train", "bus", "ferry", "cruise":
		places = append(places, from, to)
	case "car_rental":
		places = append(places, detail(p.Details, "pickup_location"))
	case "transfer":
		for _, t := range p.mailedTrips() {
			places = append(places, t.PickupLocation, t.DropoffLocation)
		}
	}
	return slices.ContainsFunc(places, func(s string) bool {
		return namesPlace(s) && !slices.ContainsFunc(names, func(name string) bool { return maps.Equal(placeWords(name), placeWords(s)) })
	})
}

// saysWords reports whether text has a place as words of its own, whatever its
// accents and marks. One of three letters or fewer has to be written as it is
// given, and not in lower case: "contact us" is not in the US.
func saysWords(text, place string) bool {
	words := func(s string) string { return " " + strings.Join(strings.Fields(plainText(s)), " ") + " " }
	short := len([]rune(strings.TrimSpace(place))) <= 3
	if strings.ContainsFunc(place, unwrittenSpaces) {
		return strings.Contains(strings.ReplaceAll(words(text), " ", ""), strings.ReplaceAll(words(place), " ", ""))
	}
	if short && (place != strings.ToUpper(place) && place == strings.ToLower(place) || !regexp.MustCompile(`(?:^|[^\pL])`+regexp.QuoteMeta(strings.TrimSpace(place))+`(?:$|[^\pL])`).MatchString(text)) {
		return false
	}
	return strings.TrimSpace(place) != "" && strings.Contains(words(text), words(place))
}

// unwrittenSpaces reports whether a letter is of a script that puts no space
// between words.
func unwrittenSpaces(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Hangul)
}

const clockLayout = "2006-01-02T15:04:05"

// wallClock is a time as the clock at the place shows it, without its offset.
func wallClock(s string) string {
	if t, ok := legTime(s); ok && !onlyDate(s) {
		return t.Format(clockLayout)
	}
	return s
}

// inHoursOf is a mail to compare with a booking: where the zone of either is a
// guess, only what a clock shows can be compared.
func (p ParsedBooking) inHoursOf(b dbgen.Booking) ParsedBooking {
	if _, ok := LoadZone(b.Timezone.String); ok && (p.guessed || b.ZoneGuessed) {
		p.Timezone, p.StartTime, p.EndTime = b.Timezone.String, wallClock(p.StartTime), wallClock(p.EndTime)
	}
	return p
}

// onClockOf is a mail and the booking it is about as they are to be merged, where
// the zone of either is a guess: the guess gives way. A booking that takes the
// mail's zone keeps its hours, which the mail then has where it says no other, and
// is as one with no times of its own yet.
func (p ParsedBooking) onClockOf(b dbgen.Booking, rel relation) (ParsedBooking, dbgen.Booking) {
	loc, known := LoadZone(b.Timezone.String)
	switch {
	case !known:
		if p.guessed && b.StartTime.Valid {
			// The booking's time had an offset: that is more than the mail knows.
			p.Timezone, p.guessed = "", false
		}
		return p, b
	case p.guessed, b.ZoneGuessed && p.Timezone == "":
		p.guessed = true
		p = p.inHoursOf(b)
		p.guessed = b.ZoneGuessed
		return p, b
	case !b.ZoneGuessed, rel == partOf, rel == wholeOf && p.MailKind != mailItinerary:
		return p, b
	}
	booked := func(t pgtype.Timestamptz) string {
		if !t.Valid {
			return ""
		}
		return t.Time.In(loc).Format(clockLayout)
	}
	start, end := booked(b.StartTime), booked(b.EndTime)
	keepKnownTimes(b, &p)
	if p.olderThan(b) && start != "" {
		// The newer mail may have given the date alone.
		hour := fillsIn(p.StartTime, start)
		if (end != "" && !fillsIn(p.EndTime, end)) || (end == "" && !hour && p.StartTime != "" && wallClock(p.StartTime) != start) {
			p.EndTime = ""
		}
		if !hour {
			p.StartTime = ""
		}
	}
	p.StartTime = cmp.Or(p.StartTime, start)
	if p.EndTime == "" && hasTime(p.StartTime) {
		there := dbgen.Booking{Type: b.Type, StartTime: bookingTimestamptz(start, p.Timezone), EndTime: bookingTimestamptz(end, p.Timezone), Timezone: pgtype.Text{String: p.Timezone, Valid: true}}
		if later := endsLater(there, bookingTimestamptz(p.StartTime, p.Timezone)); later.Valid {
			p.EndTime = later.Time.Format(time.RFC3339)
		}
	}
	if p.EndTime == "" && end != "" && (!rides[b.Type] || wallClock(p.StartTime) == start) {
		if at := b.EndTime; crossZoneTypes[b.Type] && !broughtBack(b.Type, b.DetailsJson) {
			p.EndTime = at.Time.Format(time.RFC3339)
		} else if there, ok := parseBookingTime(end, p.Timezone); ok {
			p.EndTime = there.Format(time.RFC3339)
		}
	}
	if s, ok := parseBookingTime(p.StartTime, p.Timezone); ok {
		if e, err := parseInstant(p.EndTime); err == nil && e.Before(s) {
			p.EndTime = ""
		}
	}
	b.StartTime, b.EndTime, b.Timezone = pgtype.Timestamptz{}, pgtype.Timestamptz{}, pgtype.Text{}
	return p, b
}

// fillsIn reports whether a mail has the hour of a time that a booking has only
// the date of.
func fillsIn(mailed, booked string) bool {
	date, dateOnly := strings.CutSuffix(booked, "T00:00:00")
	return dateOnly && hasTime(mailed) && strings.HasPrefix(wallClock(mailed), date)
}

// keepEndZone puts the zone a booking ends in with its details, where a flight
// has it too: the date it ends on is counted there.
func (p *ParsedBooking) keepEndZone() {
	if _, ok := LoadZone(p.EndTimezone); ok && crossZoneTypes[p.Type] && p.Type != "flight" {
		zone, _ := json.Marshal(map[string]string{"arrival_timezone": p.EndTimezone})
		p.Details = overlay(p.Details, zone)
	}
}

// endZoneOf gives a mail that does not say in which zone a booking ends the one
// the booking has, and all its details if the mail has none: those it has take
// the place of the booking's.
func (p *ParsedBooking) endZoneOf(b dbgen.Booking) {
	if _, ok := LoadZone(p.EndTimezone); !ok {
		p.EndTimezone = arrivalZone(b.Type, b.DetailsJson)
		if p.EndTimezone != "" && broughtBack(p.Type, p.Details) {
			p.EndTimezone = p.Timezone
		}
	}
	if len(saidIn(p.Details)) == 0 {
		p.Details = nil
		if p.EndTimezone != "" {
			p.Details = overlay(b.DetailsJson, nil)
		}
	}
	p.keepEndZone()
}

// endsLater is when a booking ends that a mail gives another start and no end: a
// tour that is moved takes as long as before, by the clock. A stay has the end it
// had, and a train's is not known. Midnight may be a date with no time of day, and
// a start within a tour of several days is that of one of them.
func endsLater(b dbgen.Booking, start pgtype.Timestamptz) pgtype.Timestamptz {
	loc, ok := LoadZone(b.Timezone.String)
	if (b.Type != "tour" && b.Type != "activity" && b.Type != "restaurant") || !ok || !start.Valid || !b.StartTime.Valid || !b.EndTime.Valid ||
		start.Time.Equal(b.StartTime.Time) || !b.EndTime.Time.After(b.StartTime.Time) {
		return pgtype.Timestamptz{}
	}
	// As if in UTC, where no day is shorter than another.
	shown := func(t time.Time) time.Time {
		t = t.In(loc)
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	}
	from, to := shown(b.StartTime.Time), shown(b.EndTime.Time)
	midnight := func(t time.Time) bool { return t.Equal(t.Truncate(24 * time.Hour)) }
	if midnight(from) || midnight(to) || (to.Sub(from) > 24*time.Hour && start.Time.After(b.StartTime.Time) && start.Time.Before(b.EndTime.Time)) {
		return pgtype.Timestamptz{}
	}
	end := shown(start.Time).Add(to.Sub(from))
	return pgtype.Timestamptz{Time: time.Date(end.Year(), end.Month(), end.Day(), end.Hour(), end.Minute(), end.Second(), 0, loc), Valid: true}
}

// endsNoMore reports whether the end of a booking is not that of the start a mail
// gives it: a train at another time arrives at another, and nothing ends before
// it starts.
func endsNoMore(b dbgen.Booking, start, end pgtype.Timestamptz) bool {
	return b.StartTime.Valid && b.EndTime.Valid && start.Valid && !end.Valid &&
		((rides[b.Type] && !start.Time.Equal(b.StartTime.Time)) || b.EndTime.Time.Before(start.Time))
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
	there := loc
	if at, ok := LoadZone(arrivalZone(b.Type, b.DetailsJson)); ok && b.Type != "flight" {
		there = at
	}
	repeats := func(s string, was pgtype.Timestamptz, loc *time.Location) bool {
		return zoned && was.Valid && onlyDate(s) && repeatsTime(s, was.Time.In(loc).Format("2006-01-02T15:04"))
	}
	if repeats(p.EndTime, b.EndTime, there) {
		p.EndTime = ""
	}
	if repeats(p.StartTime, b.StartTime, loc) {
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

// endTimezone is the zone an offset-less end_time is read in: for transport that
// can cross zones the one the parser gives for where it ends, or none, which
// keeps such an end unset, as does one that would come before the start. A
// flight's end is its legs' to say (timesFromLegs). A car brought back to where
// it was picked up has crossed none.
func endTimezone(parsed *ParsedBooking) string {
	if !crossZoneTypes[parsed.Type] {
		return parsed.Timezone
	}
	if parsed.Type == "flight" {
		return ""
	}
	zone := parsed.EndTimezone
	if _, ok := LoadZone(zone); !ok && broughtBack(parsed.Type, parsed.Details) {
		zone = parsed.Timezone
	}
	start, ok1 := parseBookingTime(parsed.StartTime, parsed.Timezone)
	if end, ok2 := parseBookingTime(parsed.EndTime, zone); ok1 && ok2 && end.Before(start) {
		return ""
	}
	return zone
}

// broughtBack reports whether a rental ends where it starts.
func broughtBack(bookingType string, details []byte) bool {
	var car CarRentalDetails
	_ = json.Unmarshal(details, &car)
	return bookingType == "car_rental" && car.PickupLocation != "" && strings.EqualFold(strings.TrimSpace(car.PickupLocation), strings.TrimSpace(car.DropoffLocation))
}

// EndsWhereItStarts reports whether a booking that could end in another zone
// says that it does not.
func EndsWhereItStarts(b dbgen.Booking) bool {
	return broughtBack(b.Type, b.DetailsJson)
}

// EndZone is the zone a booking says it ends in.
func EndZone(b dbgen.Booking) (*time.Location, bool) {
	return LoadZone(arrivalZone(b.Type, b.DetailsJson))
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
	if len(legs) == 0 {
		if p.Type == "flight" {
			endOfNonStop(p)
		}
		return
	}
	if landOnTheRightDay(legs) {
		p.Details = withLegs(p.Details, legs, false)
	}
	if !inDepartureOrder(legs) {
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

// dropOffSeasonOffsets leaves the zone alone to say the offset of a time the
// parser wrote with the one its zone has at another time of year. The clock is
// the mail's, the offset the parser's own.
func dropOffSeasonOffsets(p *ParsedBooking) {
	p.StartTime = withoutOffSeasonOffset(p.StartTime, p.Timezone)
	end := endTimezone(p)
	if p.Type == "flight" {
		end = arrivalZone(p.Type, p.Details)
	}
	p.EndTime = withoutOffSeasonOffset(p.EndTime, end)
	legs := flightLegs(p.Type, p.Details)
	changed := false
	for i, l := range legs {
		legs[i].DepartureTime = withoutOffSeasonOffset(l.DepartureTime, l.DepartureTimezone)
		legs[i].ArrivalTime = withoutOffSeasonOffset(l.ArrivalTime, l.ArrivalTimezone)
		changed = changed || legs[i] != l
	}
	if changed {
		p.Details = withLegs(p.Details, legs, false)
	}
}

func withoutOffSeasonOffset(s, zone string) string {
	at, err := parseInstant(strings.TrimSpace(s))
	loc, ok := LoadZone(zone)
	if err != nil || !ok {
		return s
	}
	_, written := at.Zone()
	if _, then := at.In(loc).Zone(); written == then {
		return s
	}
	for _, month := range []time.Month{time.January, time.July} {
		if _, other := time.Date(at.Year(), month, 1, 12, 0, 0, 0, loc).Zone(); other == written {
			return at.Format("2006-01-02T15:04:05")
		}
	}
	return s
}

// longestLeg is more than one flight eastward over the date line takes.
const longestLeg = 28 * time.Hour

// landOnTheRightDay moves back a day the arrival of a flight eastward over the
// date line that would take longer than any does: it can land before the hour
// it left, on the same date, which the parser reads as the next.
func landOnTheRightDay(legs []FlightLeg) (moved bool) {
	for i, l := range legs {
		if at, ok := rightDay(l.DepartureTime, l.DepartureTimezone, l.ArrivalTime, l.ArrivalTimezone); ok {
			legs[i].ArrivalTime, moved = at, true
		}
	}
	return moved
}

func rightDay(departs, from, arrives, to string) (string, bool) {
	if _, err := parseInstant(arrives); err == nil || !hasTime(departs) || !hasTime(arrives) {
		return "", false
	}
	left, ok1 := parseBookingTime(departs, from)
	landed, ok2 := parseBookingTime(arrives, to)
	if took := landed.Sub(left); !ok1 || !ok2 || took <= longestLeg || took > maxFlight {
		return "", false
	}
	// A journey given as one flight can take this long too. Only over the line
	// do the clocks differ by more than half a day.
	_, ahead := left.Zone()
	_, behind := landed.Zone()
	at := landed.AddDate(0, 0, -1).Format("2006-01-02T15:04:05")
	if ahead-behind <= 12*60*60 || at >= left.Format("2006-01-02T15:04:05") {
		return "", false
	}
	return at, true
}

// endOfNonStop reads the end of a flight that lists no legs on the clock of the
// airport it lands at.
func endOfNonStop(p *ParsedBooking) {
	if _, err := parseInstant(p.EndTime); err == nil || !hasTime(p.EndTime) {
		return
	}
	zone := arrivalZone(p.Type, p.Details)
	if at, ok := rightDay(p.StartTime, p.Timezone, p.EndTime, zone); ok {
		p.EndTime = at
	}
	start, hasStart := parseBookingTime(p.StartTime, p.Timezone)
	end, hasEnd := parseBookingTime(p.EndTime, zone)
	if end, ok := flightEndWithin(start, end, hasStart && hasEnd && !onlyDate(p.StartTime)); ok {
		p.EndTime = end.Format(time.RFC3339)
	}
}

// onItsClock is a time read with an offset as the clock of zone shows it.
func onItsClock(s, zone string) string {
	at, err := parseInstant(s)
	loc, ok := LoadZone(zone)
	if err != nil || !ok {
		return s
	}
	return at.In(loc).Format("2006-01-02T15:04:05")
}

// arrivalZone is the zone a booking says it ends in; not a flight that lists its
// legs, which have their own.
func arrivalZone(bookingType string, details []byte) string {
	if !crossZoneTypes[bookingType] {
		return ""
	}
	var d struct {
		ArrivalTimezone string `json:"arrival_timezone"`
	}
	_ = json.Unmarshal(details, &d)
	return d.ArrivalTimezone
}
