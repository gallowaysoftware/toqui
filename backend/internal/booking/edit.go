package booking

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// Why a person's edit is refused.
var (
	ErrTimesNotEditable = errors.New("the times of this booking are those of its flights, trips or stays")
	ErrUnreadableTime   = errors.New("a time must be YYYY-MM-DDTHH:MM or YYYY-MM-DD")
	ErrEndsBeforeStart  = errors.New("a booking cannot end before it starts")
)

const minuteLayout = "2006-01-02T15:04"

// Edit is what a person changed of a booking. LocalStart and LocalEnd are read
// on the clock of the place the booking starts and ends at.
type Edit struct {
	dbgen.UpdateBookingParams
	LocalStart, LocalEnd string
}

// TimesEditable reports whether a booking has one start and one end, which are
// not those of its flights, trips or stays.
func TimesEditable(b dbgen.Booking) bool {
	var d struct {
		Properties []json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(b.DetailsJson, &d)
	return b.Type != "flight" && TransferTrips(b) == nil && len(d.Properties) < 2
}

// LocalTimes is when a booking starts and ends as a clock there shows it, the
// date alone where midnight stands for no time of day; empty where the clock is
// not known, as of a train's arrival whose zone nothing says. A flight with legs ends where its first journey does.
func LocalTimes(b dbgen.Booking) (start, end string) {
	at, zone := bookingStart(b)
	loc, ok := LoadZone(zone)
	if at.Valid && ok {
		start = onClock(at.Time, loc)
	}
	if legs := FlightLegs(b); len(legs) > 0 && inDepartureOrder(legs) {
		out := FlightJourneys(legs)[0]
		if leaves, ok := legTime(out[0].DepartureTime); ok && start == "" {
			start = minuteOrDate(out[0].DepartureTime, leaves)
		}
		if lands, ok := legTime(out[len(out)-1].ArrivalTime); ok {
			end = minuteOrDate(out[len(out)-1].ArrivalTime, lands)
		}
		return start, end
	}
	if there, known := EndZone(b); known {
		loc, ok = there, true
	} else if EndsInAnotherZone(b.Type) && !EndsWhereItStarts(b) {
		ok = false
	}
	if b.EndTime.Valid && ok {
		end = onClock(b.EndTime.Time, loc)
	}
	return start, end
}

func onClock(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	if y, m, d := t.Date(); t.Equal(dayStart(y, m, d, loc)) {
		return t.Format(time.DateOnly)
	}
	return t.Format(minuteLayout)
}

// dayStart is midnight, or the first there is of a day whose clocks skip it.
func dayStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if t.Day() != d {
		return t.Add(time.Hour)
	}
	return t
}

func minuteOrDate(s string, t time.Time) string {
	if onlyDate(s) {
		return t.Format(time.DateOnly)
	}
	return t.Format(minuteLayout)
}

// of completes an edit of b on the trip tr: its times as instants, what its
// details say of the fields it changes, and what later mails are to leave alone.
func (e *Edit) of(tr dbgen.Trip, b dbgen.Booking) error {
	if title, ok := e.Title.(string); ok && len(cancelledFlights(b)) > 0 {
		// The caller read the title with the mark on it.
		e.Title = withoutMark(title)
	}
	if err := e.times(tr, b); err != nil {
		return err
	}

	says := func(v any, now string) bool { s, _ := v.(string); return s != "" && s != now }
	empties := func(field string) bool { return slices.Contains(e.Cleared, field) }
	address := cmp.Or(b.Address.String, detail(b.DetailsJson, "address"))
	e.Closes = e.Closes || says(e.Type, b.Type) || says(e.Timezone, b.Timezone.String) ||
		says(e.DepartureLocation, b.DepartureLocation.String) || says(e.ArrivalLocation, b.ArrivalLocation.String) ||
		(e.StartTime.Valid && !e.StartTime.Time.Equal(b.StartTime.Time)) ||
		(e.EndTime.Valid && !e.EndTime.Time.Equal(b.EndTime.Time)) || (empties("end_time") && b.EndTime.Valid)

	e.Edited = []string{}
	for _, f := range []struct {
		name    string
		changed bool
	}{
		{"title", says(e.Title, b.Title)},
		{"provider", says(e.Provider, b.Provider.String)},
		{"confirmation_code", says(e.ConfirmationCode, b.ConfirmationCode.String) || (empties("confirmation_code") && b.ConfirmationCode.String != "")},
		{"address", says(e.Address, address) || (empties("address") && address != "")},
		{"num_guests", e.NumGuests.Valid && e.NumGuests != b.NumGuests},
		{"price", (e.PriceCents.Valid && e.PriceCents != b.PriceCents) || says(e.Currency, b.Currency.String) || (empties("price") && b.PriceCents.Valid)},
	} {
		if f.changed {
			e.Edited = append(e.Edited, f.name)
		}
	}
	e.details(b)
	return nil
}

// times reads the edit's local times, unless they are those the booking has.
func (e *Edit) times(tr dbgen.Trip, b dbgen.Booking) error {
	start, end := LocalTimes(b)
	if e.LocalStart == start {
		e.LocalStart = ""
	}
	if e.LocalEnd == end {
		e.LocalEnd = ""
	}
	if slices.Contains(e.Cleared, "end_time") {
		if e.LocalEnd = ""; !TimesEditable(b) {
			return ErrTimesNotEditable
		}
		end = ""
	}
	if e.LocalStart == "" && e.LocalEnd == "" {
		return nil
	}
	if !TimesEditable(b) {
		return ErrTimesNotEditable
	}
	zone, _ := e.Timezone.(string)
	loc, known := LoadZone(cmp.Or(zone, b.Timezone.String))
	if !known {
		loc = trip.Clock(tr, "")
		e.Timezone = loc.String()
	}
	there := loc
	if at, ok := EndZone(b); ok {
		there = at
	}
	read := func(s string, loc *time.Location) (pgtype.Timestamptz, error) {
		if t, err := time.ParseInLocation(minuteLayout, s, loc); err == nil {
			return pgtype.Timestamptz{Time: t, Valid: true}, nil
		}
		if t, err := time.Parse(time.DateOnly, s); err == nil {
			return pgtype.Timestamptz{Time: dayStart(t.Year(), t.Month(), t.Day(), loc), Valid: true}, nil
		}
		return pgtype.Timestamptz{}, ErrUnreadableTime
	}
	from, to := b.StartTime, b.EndTime
	var err error
	if e.LocalStart != "" {
		if from, err = read(e.LocalStart, loc); err != nil {
			return err
		}
		e.StartTime, start = from, e.LocalStart
	}
	if e.LocalEnd != "" {
		if to, err = read(e.LocalEnd, there); err != nil {
			return err
		}
		e.EndTime, end = to, e.LocalEnd
	}
	if end == "" && to.Valid && to.Time.Before(from.Time) {
		// An end on no known clock, which the person is not shown.
		e.Cleared = append(e.Cleared, "end_time")
	}
	// With the date alone it may end at any time of that day.
	if start != "" && end != "" && to.Time.Before(from.Time) && (!onlyDate(end) || end < start[:len(time.DateOnly)]) {
		return ErrEndsBeforeStart
	}
	return nil
}

// The fields of a booking's details that repeat its start or its end: as a
// date, a time of day, or both.
var (
	startsInDetails = map[string]string{"check_in_date": time.DateOnly, "date": time.DateOnly, "check_in_time": "15:04", "start_time": "15:04", "pickup_time": minuteLayout, "departure_time": minuteLayout}
	endsInDetails   = map[string]string{"check_out_date": time.DateOnly, "check_out_time": "15:04", "end_time": "15:04", "dropoff_time": minuteLayout, "arrival_time": minuteLayout}
)

// details brings what the booking's details repeat of the edited fields into
// line with them. None is added but the zone of an end that had none: a person
// writes it as the clock there reads, which nothing says is another than the
// start's.
func (e *Edit) details(b dbgen.Booking) {
	d := map[string]any{}
	_ = json.Unmarshal(b.DetailsJson, &d)
	if d == nil {
		d = map[string]any{}
	}
	changed := false
	if _, known := EndZone(b); e.LocalEnd != "" && !known && EndsInAnotherZone(b.Type) && !EndsWhereItStarts(b) {
		zone, _ := e.Timezone.(string)
		d["arrival_timezone"], changed = cmp.Or(zone, b.Timezone.String), true
	}
	set := func(key string, value string) {
		if _, has := d[key]; !has {
			return
		}
		changed = true
		if value == "" {
			delete(d, key)
			return
		}
		d[key] = value
	}
	retime := func(keys map[string]string, local string) {
		at, _ := legTime(local)
		for key, layout := range keys {
			switch {
			case local == "", layout == "15:04" && onlyDate(local):
				set(key, "")
			case layout == minuteLayout:
				set(key, local)
			default:
				set(key, at.Format(layout))
			}
		}
	}
	if e.LocalStart != "" {
		retime(startsInDetails, e.LocalStart)
	}
	if e.LocalEnd != "" || slices.Contains(e.Cleared, "end_time") {
		retime(endsInDetails, e.LocalEnd)
	}
	if e.lengthens(b) {
		set("duration", "")
	}
	if slices.Contains(e.Edited, "address") {
		set("address", "")
	}
	if slices.Contains(e.Edited, "price") {
		set("price", "")
	}
	if out, err := json.Marshal(d); err == nil && changed {
		e.DetailsJson = out
	}
}

// lengthens reports whether a booking lasts another time than it did, or one
// nobody has said.
func (e *Edit) lengthens(b dbgen.Booking) bool {
	from, to := b.StartTime, b.EndTime
	if e.StartTime.Valid {
		from = e.StartTime
	}
	if e.EndTime.Valid {
		to = e.EndTime
	}
	if slices.Contains(e.Cleared, "end_time") {
		to = pgtype.Timestamptz{}
	}
	return b.EndTime.Valid != to.Valid || (to.Valid && to.Time.Sub(from.Time) != b.EndTime.Time.Sub(b.StartTime.Time))
}

// itemDescription is what the plan items made for a booking say of it.
func itemDescription(b dbgen.Booking) pgtype.Text {
	s := "Booking"
	if b.Provider.String != "" {
		s += ": " + b.Provider.String
	}
	if b.ConfirmationCode.String != "" {
		s += fmt.Sprintf(" (confirmation: %s)", b.ConfirmationCode.String)
	}
	if s == "Booking" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}
