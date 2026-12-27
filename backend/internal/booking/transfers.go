package booking

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// TransferTrips returns the trips of a transfer that has more than one, such as
// an airport pickup and the way back, in the order they leave; nil for any
// other booking. The first is the booking's own: it leaves when that starts.
func TransferTrips(b dbgen.Booking) []TransferTrip {
	if b.Type != "transfer" {
		return nil
	}
	trips := listedTrips(b.DetailsJson)
	if len(trips) < 2 {
		return nil
	}
	trips[0].leaveAtStart(b)
	if b.EditedByPerson {
		trips[0].PickupLocation = cmp.Or(b.DepartureLocation.String, trips[0].PickupLocation)
		trips[0].DropoffLocation = cmp.Or(b.ArrivalLocation.String, trips[0].DropoffLocation)
	}
	return trips
}

func listedTrips(details []byte) []TransferTrip {
	var d struct {
		Trips []TransferTrip `json:"trips"`
	}
	_ = json.Unmarshal(details, &d)
	return d.Trips
}

// UnmarshalJSON takes what can be read, as a parser may write a flight number as
// a number.
func (t *TransferTrip) UnmarshalJSON(raw []byte) error {
	var d map[string]any
	_ = json.Unmarshal(raw, &d)
	text := func(key string) string {
		if n, ok := d[key].(float64); ok && n != 0 {
			return strconv.FormatFloat(n, 'f', -1, 64)
		}
		s, _ := d[key].(string)
		return s
	}
	*t = TransferTrip{text("pickup_location"), text("dropoff_location"), text("pickup_time"), text("flight_number"), text("driver_name")}
	return nil
}

// bookedTrips is TransferTrips with the one trip of a transfer that has no more.
func bookedTrips(b dbgen.Booking) []TransferTrip {
	if trips := TransferTrips(b); trips != nil {
		return trips
	}
	one := topTrip(b.DetailsJson, b.DepartureLocation.String, b.ArrivalLocation.String)
	one.PickupTime = pickupClock(one.PickupTime, b.Timezone.String)
	one.leaveAtStart(b)
	return []TransferTrip{one}
}

// pickupClock is a time as the clock of zone shows it. It keeps its offset in
// the hour that comes twice when the clocks go back.
func pickupClock(s, zone string) string {
	s = withoutOffSeasonOffset(s, zone)
	local := onItsClock(s, zone)
	at, err := parseInstant(s)
	if read, ok := parseBookingTime(local, zone); err == nil && ok && !read.Equal(at) {
		return at.In(read.Location()).Format(time.RFC3339)
	}
	return local
}

func topTrip(details []byte, from, to string) TransferTrip {
	var t TransferTrip
	_ = json.Unmarshal(details, &t)
	t.PickupLocation, t.DropoffLocation = cmp.Or(t.PickupLocation, from), cmp.Or(t.DropoffLocation, to)
	return t
}

func (t *TransferTrip) leaveAtStart(b dbgen.Booking) {
	if !b.StartTime.Valid {
		return
	}
	if at, ok := parseBookingTime(t.PickupTime, b.Timezone.String); ok && at.Equal(b.StartTime.Time) {
		return
	}
	loc, ok := LoadZone(b.Timezone.String)
	if !ok {
		loc = time.UTC
	}
	t.PickupTime = b.StartTime.Time.In(loc).Format(time.RFC3339)
}

// Title names a trip by where it goes, or is "" where that is not known.
func (t TransferTrip) Title() string {
	switch {
	case t.PickupLocation != "" && t.DropoffLocation != "":
		return "Transfer " + t.PickupLocation + " → " + t.DropoffLocation
	case t.PickupLocation != "":
		return "Transfer from " + t.PickupLocation
	case t.DropoffLocation != "":
		return "Transfer to " + t.DropoffLocation
	}
	return ""
}

// mailedTrips is the trips a mail about a transfer gives, at least one, each at
// its pickup on the clock of the mail's zone.
func (p ParsedBooking) mailedTrips() []TransferTrip {
	top := topTrip(p.Details, p.DepartureLocation, p.ArrivalLocation)
	if _, err := time.Parse("15:04", top.PickupTime); err == nil && onlyDate(p.StartTime) {
		top.PickupTime = strings.TrimSpace(p.StartTime) + "T" + top.PickupTime
	} else if hasTime(p.StartTime) || !hasTime(top.PickupTime) {
		top.PickupTime = cmp.Or(p.StartTime, top.PickupTime)
	}
	top.PickupTime = pickupClock(top.PickupTime, p.Timezone)
	var trips []TransferTrip
	for _, t := range listedTrips(p.Details) {
		t.PickupTime = pickupClock(t.PickupTime, p.Timezone)
		if t != (TransferTrip{}) && !slices.Contains(trips, t) {
			trips = append(trips, t)
		}
	}
	if len(trips) == 0 {
		return []TransferTrip{top}
	}
	trips, _ = inOrder(trips)
	at := tripsAbout([]TransferTrip{top}, trips)[0]
	if _, ok := top.sameRide(trips[0]); at < 0 && ok {
		at = 0 // The prompt asks for the first trip's.
	}
	if at >= 0 {
		trips[at] = top.over(trips[at], true)
	} else if hasTime(top.PickupTime) {
		trips = append([]TransferTrip{top}, trips...)
	}
	return trips
}

// setTrips writes trips, in the order they leave, in a mail's details, and the
// first as what the booking itself is: its pickup, start and places.
func (p *ParsedBooking) setTrips(trips []TransferTrip) {
	first := trips[0]
	d := map[string]any{}
	_ = json.Unmarshal(p.Details, &d)
	if d == nil {
		d = map[string]any{}
	}
	for key, v := range map[string]string{
		"pickup_location": first.PickupLocation, "dropoff_location": first.DropoffLocation, "pickup_time": first.PickupTime,
		"flight_number": first.FlightNumber, "driver_name": first.DriverName,
	} {
		d[key] = v
	}
	delete(d, "trips")
	p.StartTime = first.PickupTime
	if len(trips) > 1 {
		d["trips"] = trips
		p.DepartureLocation, p.ArrivalLocation = first.PickupLocation, first.DropoffLocation
		if !hasTime(p.StartTime) {
			p.StartTime = "" // The trips have the date.
		}
		// The end a parser gives may be the way back's.
		end, _ := legTime(onItsClock(p.EndTime, p.Timezone))
		if next, ok := legTime(trips[1].PickupTime); !ok || !end.Before(next) {
			p.EndTime = ""
		}
	}
	// A parser fills in 0 for a number the text does not give.
	maps.DeleteFunc(d, func(_ string, v any) bool { return v == nil || v == "" || v == 0.0 })
	if details, err := json.Marshal(d); err == nil {
		p.Details = details
	}
}

// inOrder sorts trips by when they leave, those with no date last. became is
// where each has gone.
func inOrder(trips []TransferTrip) (sorted []TransferTrip, became []int) {
	order := make([]int, len(trips))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		a, ok1 := legTime(trips[i].PickupTime)
		b, ok2 := legTime(trips[j].PickupTime)
		if !ok1 || !ok2 {
			return cmp.Compare(btoi(!ok1), btoi(!ok2))
		}
		return a.Compare(b)
	})
	became = make([]int, len(trips))
	for to, from := range order {
		sorted = append(sorted, trips[from])
		became[from] = to
	}
	return sorted, became
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// mergeTransfer goes on from mergeOther with a mail about a transfer: each trip
// of the mail changes the booked one it is the same ride as, and every other,
// booked or mailed, is kept: a trip too many is a nuisance, one too few a missed
// ride. An older mail changes none and only fills in what the booking has nothing
// of, and a cancellation also adds none.
func (m flightMerge) mergeTransfer(b dbgen.Booking, p ParsedBooking) flightMerge {
	booked, mailed := bookedTrips(b), p.mailedTrips()
	about := tripsAbout(mailed, booked)
	cancels := p.MailKind == mailCancellation
	fills := m.older || cancels
	trips := slices.Clone(booked)
	matched, timed, adds, ends := map[int]bool{}, true, false, -1
	for i, t := range mailed {
		at := about[i]
		switch {
		case at >= 0:
			timed = timed && hasTime(t.PickupTime)
			adds = adds || otherPlace(t.PickupLocation, booked[at].PickupLocation) || otherPlace(t.DropoffLocation, booked[at].DropoffLocation)
			trips[at] = t.over(booked[at], fills)
			matched[at] = true
		case !cancels && (t.isRide(at == aboutNone) || len(mailed) > len(booked)):
			at, adds = len(trips), true
			trips = append(trips, t)
		}
		if i == 0 {
			ends = at
		}
	}
	m.all = len(matched) == len(booked)
	if !m.all {
		// What the mail is called and costs is one trip's.
		if !cancels || mailed[0] != (TransferTrip{}) {
			m.mail.Title = ""
		}
		if b.PriceCents.Valid {
			m.mail.PriceCents, m.mail.Currency = 0, ""
		}
	}
	// The parser guesses a zone for a notice that names no town.
	guessed := p.MailKind == mailNotice && (!adds || !p.saysPlace())
	if _, ok := LoadZone(b.Timezone.String); ok && (fills || !m.all || !timed || guessed || m.mail.Timezone == "") {
		m.mail.Timezone = b.Timezone.String
	}
	for i := range trips {
		trips[i].PickupTime = pickupClock(trips[i].PickupTime, m.mail.Timezone)
	}
	trips, became := inOrder(trips)
	known, said := b.DetailsJson, []byte(m.mail.Details)
	if fills {
		known, said = said, known
	}
	m.mail.Details = overlay(known, said)
	if ends < 0 || became[ends] != 0 {
		m.mail.EndTime = ""
	}
	if start := bookingTimestamptz(trips[0].PickupTime, m.mail.Timezone); m.mail.EndTime == "" && b.EndTime.Valid && start.Time.Equal(b.StartTime.Time) {
		m.mail.EndTime = b.EndTime.Time.Format(time.RFC3339)
	}
	m.mail.setTrips(trips)
	if b.DepartureLocation.String+m.mail.DepartureLocation != "" {
		m.mail.DepartureLocation = trips[0].PickupLocation
	}
	if b.ArrivalLocation.String+m.mail.ArrivalLocation != "" {
		m.mail.ArrivalLocation = trips[0].DropoffLocation
	}
	m.became, m.newTimes = became[:len(booked)], true
	return m
}

// isRide reports whether a trip that is not booked says enough to be one: a time
// of day, or a place or a flight with a date. unlike is set for one that is no
// booked ride, for which a place is enough.
func (t TransferTrip) isRide(unlike bool) bool {
	_, dated := legTime(t.PickupTime)
	placed := placeKind(t.PickupLocation) >= placeAirport || placeKind(t.DropoffLocation) >= placeAirport
	return hasTime(t.PickupTime) || (placed && (dated || unlike)) || (dated && t.FlightNumber != "")
}

// over is a booked trip with what a mail says of it, or with fills only what
// the booking has nothing of. Another date takes the time along, which was that
// of the old day.
func (t TransferTrip) over(booked TransferTrip, fills bool) TransferTrip {
	// less is set for a text that says no more than what is booked.
	put := func(at *string, said string, less bool) {
		if said != "" && (*at == "" || (!fills && !less)) {
			*at = said
		}
	}
	put(&booked.PickupLocation, t.PickupLocation, placeKind(t.PickupLocation) == placeVague || allWordsIn(t.PickupLocation, booked.PickupLocation))
	put(&booked.DropoffLocation, t.DropoffLocation, placeKind(t.DropoffLocation) == placeVague || allWordsIn(t.DropoffLocation, booked.DropoffLocation))
	put(&booked.FlightNumber, t.FlightNumber, false)
	put(&booked.DriverName, t.DriverName, false)
	if onlyDate(booked.PickupTime) && hasTime(t.PickupTime) && repeatsTime(booked.PickupTime, t.PickupTime) {
		booked.PickupTime = ""
	}
	put(&booked.PickupTime, t.PickupTime, onlyDate(t.PickupTime) && repeatsTime(t.PickupTime, booked.PickupTime))
	return booked
}

// A trip of a mail that is about no booked one, and one that is as likely about
// one as about another.
const (
	aboutNone   = -1
	aboutUnsure = -2
)

// tripsAbout says which booked trip each trip of a mail is the same ride as, no
// two the same one.
func tripsAbout(mailed, booked []TransferTrip) []int {
	type pair struct {
		mailed, booked int
		fit            tripFit
	}
	var pairs []pair
	about := make([]int, len(mailed))
	for i, t := range mailed {
		about[i] = aboutNone
		for j, was := range booked {
			if fit, ok := t.sameRide(was); ok {
				pairs = append(pairs, pair{i, j, fit})
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return a.fit.compare(b.fit) })
	for len(pairs) > 0 {
		best := pairs[0]
		if !slices.ContainsFunc(pairs[1:], func(p pair) bool { return p.mailed == best.mailed && p.fit == best.fit }) {
			about[best.mailed] = best.booked
		} else {
			about[best.mailed] = aboutUnsure
		}
		pairs = slices.DeleteFunc(pairs, func(p pair) bool {
			return p.mailed == best.mailed || (about[best.mailed] >= 0 && p.booked == best.booked)
		})
	}
	return about
}

// tripFit is how well a trip of a mail fits a booked one.
type tripFit struct {
	// differs is set if one place or the flight is another.
	differs, sameDate bool
	// same is how many of its places and flight are the booked one's, and one
	// more if all of it is.
	same  int
	apart time.Duration
}

func (f tripFit) compare(other tripFit) int {
	return cmp.Or(btoi(f.differs)-btoi(other.differs), btoi(other.sameDate)-btoi(f.sameDate), other.same-f.same, cmp.Compare(f.apart, other.apart))
}

// sameRide reports whether a trip of a mail is a booked one, perhaps changed:
// it has its flight, or goes the same way and has its pickup or drop-off. Where
// the other end is another place, only an airport is enough, or the same minute:
// from one hotel a van goes to many places. One that has no place to compare is
// the same in the same minute or, if the flight is no other, on the same date or
// where one is not known.
func (t TransferTrip) sameRide(was TransferTrip) (tripFit, bool) {
	at, dated := legTime(t.PickupTime)
	wasAt, wasDated := legTime(was.PickupTime)
	f := tripFit{apart: math.MaxInt64}
	if dated && wasDated {
		f.sameDate, f.apart = civilDate(at) == civilDate(wasAt), at.Sub(wasAt).Abs()
	}
	if t.goesBack(was) {
		return f, false
	}
	sameFlight := sameNumber(FlightLeg{FlightNumber: t.FlightNumber}, FlightLeg{FlightNumber: was.FlightNumber})
	sameMinute := f.apart == 0 && hasTime(t.PickupTime) && hasTime(was.PickupTime)
	otherFlight := t.FlightNumber != "" && was.FlightNumber != "" && !sameFlight
	shared, others, byAirport := 0, 0, false
	for _, end := range [][2]string{{t.PickupLocation, was.PickupLocation}, {t.DropoffLocation, was.DropoffLocation}} {
		kind := min(placeKind(end[0]), placeKind(end[1]))
		switch {
		case kind < placeAirport:
		case sameEnd(end[0], end[1]):
			shared++
			byAirport = byAirport || placeWords(end[0])["airport"]
		default:
			others++
		}
	}
	f.same, f.differs = shared+btoi(sameFlight)+btoi(t == was), others > 0 || otherFlight
	switch {
	case sameFlight:
		return f, true
	case others > 0:
		return f, shared > 0 && (byAirport || sameMinute)
	case shared > 0:
		return f, true
	}
	return f, sameMinute || (!otherFlight && (f.sameDate || !dated || !wasDated))
}

func (t TransferTrip) goesBack(was TransferTrip) bool {
	back := alike(t.PickupLocation, was.DropoffLocation) + alike(t.DropoffLocation, was.PickupLocation)
	return back > t.ahead(was) && (samePlace(t.PickupLocation, was.DropoffLocation) || samePlace(t.DropoffLocation, was.PickupLocation))
}

func (t TransferTrip) ahead(was TransferTrip) float64 {
	return alike(t.PickupLocation, was.PickupLocation) + alike(t.DropoffLocation, was.DropoffLocation)
}

// samePlace reports whether two texts are likely one place, written with more
// or less of its address: "Hacienda Tres Ceibas" and "Hacienda Tres Ceibas lobby".
func samePlace(a, b string) bool {
	shared, shorter, _ := sharedWords(placeWords(a), placeWords(b))
	return 2*shared > shorter
}

// alike is how much of the longer of two texts the other has, 0 to 1.
func alike(a, b string) float64 {
	shared, _, longer := sharedWords(placeWords(a), placeWords(b))
	return float64(shared) / float64(max(longer, 1))
}

func sharedWords(x, y map[string]bool) (shared, shorter, longer int) {
	for w := range x {
		shared += btoi(y[w])
	}
	return shared, min(len(x), len(y)), max(len(x), len(y))
}

// What a text says of a place: nothing a booking does not, a spot that any place
// can have, an airport, or a name.
const (
	placeVague = iota
	placeSpot
	placeAirport
	placeNamed
)

var placeWordKinds = map[string]int{
	"hotel": placeVague, "resort": placeVague, "accommodation": placeVague, "lobby": placeVague, "reception": placeVague,
	"the": placeVague, "your": placeVague, "at": placeVague, "of": placeVague, "in": placeVague,
	"recepcion": placeVague, "el": placeVague, "la": placeVague, "del": placeVague, "de": placeVague, "su": placeVague, "tu": placeVague,
	"main": placeSpot, "front": placeSpot, "gate": placeSpot, "entrance": placeSpot, "exit": placeSpot, "door": placeSpot, "desk": placeSpot, "arrivals": placeSpot, "departures": placeSpot,
	"airport": placeAirport,
}

// placeKind is the most that a word of a text says, vague for no text.
func placeKind(place string) int {
	kind := placeVague
	for w := range placeWords(place) {
		k, ok := placeWordKinds[w]
		if !ok {
			return placeNamed
		}
		kind = max(kind, k)
	}
	return kind
}

// sameEnd is samePlace for where a ride begins or ends, and stricter: two hotels
// do not share "hotel", and an airport's hotel is not the airport.
func sameEnd(a, b string) bool {
	x, y := placeWords(a), placeWords(b)
	if x["airport"] && y["airport"] && x["hotel"] != y["hotel"] {
		return false
	}
	isVague := func(w string, _ bool) bool { k, ok := placeWordKinds[w]; return ok && k == placeVague }
	maps.DeleteFunc(x, isVague)
	maps.DeleteFunc(y, isVague)
	shared, shorter, _ := sharedWords(x, y)
	return 2*shared > shorter
}

// otherPlace reports whether a mail names a place that is not the booked one.
func otherPlace(mailed, booked string) bool {
	return placeKind(mailed) == placeNamed && !samePlace(mailed, booked)
}

func allWordsIn(a, b string) bool {
	in := placeWords(b)
	for w := range placeWords(a) {
		if !in[w] {
			return false
		}
	}
	return true
}

// placeWords splits a text into its words, ignoring case and accents.
func placeWords(s string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.Fields(plainText(s)) {
		if w == "aeropuerto" {
			w = "airport"
		}
		words[w] = true
	}
	return words
}

// plainText is a text in lower case, without accents and with a space for each
// mark.
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case unicode.IsLetter(r), unicode.IsDigit(r):
			return unicode.ToLower(r)
		}
		return ' '
	}, norm.NFD.String(s))
}

// aWeek is how far apart two mails with no code in common may be about one
// booking, as in FindBookingFuzzy.
const aWeek = 7 * 24 * time.Hour

// closestTransfer is the booked transfer with the trip nearest in time to one
// of a mail's that is about it, or false if none is within a week.
func closestTransfer(p *ParsedBooking, bookings []dbgen.Booking) (closest dbgen.Booking, found bool) {
	mailed, nearest := p.mailedTrips(), aWeek+1
	for _, b := range bookings {
		if b.Type != "transfer" || !sameBrand(p, b) {
			continue
		}
		booked := bookedTrips(b)
		for i, at := range tripsAbout(mailed, booked) {
			if at < 0 {
				continue
			}
			// With no code, another place or flight on another day is another ride.
			if fit, _ := mailed[i].sameRide(booked[at]); fit.apart < nearest && (fit.sameDate || !fit.differs) {
				closest, nearest, found = b, fit.apart, true
			}
		}
	}
	return closest, found
}
