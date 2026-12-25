package booking

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

func at(t *testing.T, rfc3339 string) pgtype.Timestamptz {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		t.Fatal(err)
	}
	return pgtype.Timestamptz{Time: ts, Valid: true}
}

func zone(tz string) pgtype.Text {
	return pgtype.Text{String: tz, Valid: tz != ""}
}

func flightOf(t *testing.T, legs []FlightLeg) dbgen.Booking {
	t.Helper()
	details, err := json.Marshal(FlightDetails{Legs: legs})
	if err != nil {
		t.Fatal(err)
	}
	return dbgen.Booking{ID: uuid.New(), Type: "flight", DetailsJson: details}
}

// Ottawa to Cancun and back eight days later, each way through Toronto.
var cancunLegs = []FlightLeg{
	{FlightNumber: "MA 451", DepartureAirport: "Ottawa (YOW)", ArrivalAirport: "Toronto (YYZ)", DepartureTime: "2027-03-13T06:10:00", ArrivalTime: "2027-03-13T07:15:00", DepartureTimezone: "America/Toronto"},
	{FlightNumber: "MA 1812", DepartureAirport: "Toronto (YYZ)", ArrivalAirport: "Cancun (CUN)", DepartureTime: "2027-03-13T09:05:00", ArrivalTime: "2027-03-13T12:40:00", DepartureTimezone: "America/Toronto"},
	{FlightNumber: "MA 1813", DepartureAirport: "Cancun (CUN)", ArrivalAirport: "Toronto (YYZ)", DepartureTime: "2027-03-21T13:55:00", ArrivalTime: "2027-03-21T19:20:00", DepartureTimezone: "America/Cancun"},
	{FlightNumber: "MA 468", DepartureAirport: "Toronto (YYZ)", ArrivalAirport: "Ottawa (YOW)", DepartureTime: "2027-03-21T21:10:00", ArrivalTime: "2027-03-21T22:14:00", DepartureTimezone: "America/Toronto"},
}

func TestTripDates(t *testing.T) {
	hotel := dbgen.Booking{
		Type:      "hotel",
		StartTime: at(t, "2027-03-13T20:00:00Z"),
		EndTime:   at(t, "2027-03-21T16:00:00Z"),
		Timezone:  zone("America/Cancun"),
	}
	roundTrip := flightOf(t, cancunLegs)
	roundTrip.StartTime = at(t, "2027-03-13T11:10:00Z")
	roundTrip.Timezone = zone("America/Toronto")

	// 22:00 on the 13th in Cancun is already the 14th in UTC.
	lateDeparture := dbgen.Booking{
		Type:      "flight",
		StartTime: at(t, "2027-03-14T03:00:00Z"),
		EndTime:   at(t, "2027-03-14T04:30:00Z"),
		Timezone:  zone("America/Cancun"),
	}

	// Lands the morning it left, across the date line: 06:00 on the 28th in
	// Vancouver is midnight on the 29th in Sydney, the booking's zone.
	homeFromSydney := flightOf(t, []FlightLeg{
		{DepartureAirport: "SYD", ArrivalAirport: "YVR", DepartureTime: "2027-03-28T11:00:00", ArrivalTime: "2027-03-28T06:00:00", DepartureTimezone: "Australia/Sydney"},
	})
	homeFromSydney.StartTime = at(t, "2027-03-28T00:00:00Z")
	homeFromSydney.EndTime = at(t, "2027-03-28T13:00:00Z")
	homeFromSydney.Timezone = zone("Australia/Sydney")

	nonStopFromSydney := homeFromSydney
	nonStopFromSydney.DetailsJson = json.RawMessage(`{"arrival_timezone":"America/Vancouver"}`)

	noZone := dbgen.Booking{Type: "activity", StartTime: at(t, "2027-03-16T02:00:00Z")}

	// 08:00 on the 20th in Auckland, stored from a time that carried its
	// offset but no zone: the 19th in UTC.
	offsetOnly := flightOf(t, []FlightLeg{
		{DepartureAirport: "AKL", ArrivalAirport: "SYD", DepartureTime: "2027-03-20T08:00:00+13:00", ArrivalTime: "2027-03-20T09:40:00+11:00"},
	})
	offsetOnly.StartTime = at(t, "2027-03-19T19:00:00Z")

	cases := []struct {
		name        string
		trip        dbgen.Trip
		bookings    []dbgen.Booking
		first, last string
	}{
		{"hotel across the whole trip", dbgen.Trip{}, []dbgen.Booking{hotel}, "2027-03-13", "2027-03-21"},
		{"round trip counts its return", dbgen.Trip{}, []dbgen.Booking{roundTrip}, "2027-03-13", "2027-03-21"},
		{"legs with no zone still carry their ticket dates", dbgen.Trip{}, []dbgen.Booking{flightOf(t, openJaw)}, "2027-03-20", "2027-03-29"},
		{"evening departure stays on its local date", dbgen.Trip{}, []dbgen.Booking{lateDeparture}, "2027-03-13", "2027-03-13"},
		{"one-way flight with only a start", dbgen.Trip{}, []dbgen.Booking{{Type: "flight", StartTime: lateDeparture.StartTime, Timezone: lateDeparture.Timezone}}, "2027-03-13", "2027-03-13"},
		{"a flight's legs say when it lands, not its departure zone", dbgen.Trip{}, []dbgen.Booking{homeFromSydney}, "2027-03-28", "2027-03-28"},
		{"nor does the zone a non-stop leaves from", dbgen.Trip{}, []dbgen.Booking{nonStopFromSydney}, "2027-03-28", "2027-03-28"},
		{"earliest start and latest end across bookings", dbgen.Trip{}, []dbgen.Booking{lateDeparture, hotel, {Type: "transfer"}}, "2027-03-13", "2027-03-21"},
		{"a flight's legs outrank a start with no zone to read it in", dbgen.Trip{}, []dbgen.Booking{offsetOnly}, "2027-03-20", "2027-03-20"},
		{"no zone reads in the trip's", dbgen.Trip{Timezone: zone("America/Cancun")}, []dbgen.Booking{noZone}, "2027-03-15", "2027-03-15"},
		{"no zone anywhere reads in UTC", dbgen.Trip{}, []dbgen.Booking{noZone}, "2027-03-16", "2027-03-16"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first, last, ok := TripDates(c.trip, c.bookings)
			if !ok {
				t.Fatal("no dates")
			}
			if got := first.Format(time.DateOnly); got != c.first {
				t.Errorf("first = %s, want %s", got, c.first)
			}
			if got := last.Format(time.DateOnly); got != c.last {
				t.Errorf("last = %s, want %s", got, c.last)
			}
		})
	}

	for name, bookings := range map[string][]dbgen.Booking{
		"no bookings":            nil,
		"booking with no time":   {{Type: "transfer", Timezone: zone("America/Cancun")}},
		"flight with empty legs": {flightOf(t, []FlightLeg{{FlightNumber: "MA 451"}})},
	} {
		if _, _, ok := TripDates(dbgen.Trip{}, bookings); ok {
			t.Errorf("%s: got dates, want none", name)
		}
	}
}

// ingestInto runs one import of parsedJSON into tr on 23 Dec 2026, after
// which the trip's bookings are the given ones, and returns the dates the
// trip was given.
func ingestInto(t *testing.T, tr dbgen.Trip, parsedJSON string, bookings []dbgen.Booking) [][2]string {
	t.Helper()
	return ingestSeeing(t, tr, tr, parsedJSON, bookings)
}

// ingestSeeing is ingestInto where the trip read before the parse is not
// the row found under the lock afterwards.
func ingestSeeing(t *testing.T, read, tr dbgen.Trip, parsedJSON string, bookings []dbgen.Booking) [][2]string {
	t.Helper()
	q := &stubQueries{tb: t,
		getTripByIDOrCollaboratorFn: func(context.Context, dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
			return read, nil
		},
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			return dbgen.Booking{ID: uuid.New(), Type: "hotel", TripID: arg.TripID}, nil
		},
	}
	svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(parsedJSON)})
	trips := &stubTrips{tr: tr}
	for _, b := range bookings {
		trips.bookings = append(trips.bookings, dbgen.ListBookingTimesOfTripRow{
			Type: b.Type, StartTime: b.StartTime, EndTime: b.EndTime, Timezone: b.Timezone, DetailsJson: b.DetailsJson,
		})
	}
	svc.trips = trips
	svc.now = func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }
	if _, err := svc.IngestText(context.Background(), uuid.New(), tr.ID.String(), "", "raw"); err != nil {
		t.Fatal(err)
	}
	return trips.calls
}

func TestIngest_DatesATripFromItsBookings(t *testing.T) {
	hotel := dbgen.Booking{
		Type:      "hotel",
		StartTime: at(t, "2027-03-14T20:00:00Z"),
		EndTime:   at(t, "2027-03-20T16:00:00Z"),
		Timezone:  zone("America/Cancun"),
	}
	march := func(day int) pgtype.Date {
		return pgtype.Date{Time: time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	const parsed = `{"type": "hotel", "confirmation_code": "HTC-1"}`

	got := ingestInto(t, dbgen.Trip{ID: uuid.New()}, parsed, []dbgen.Booking{hotel})
	if len(got) != 1 || got[0] != [2]string{"2027-03-14", "2027-03-20"} {
		t.Errorf("undated trip was given %v, want 2027-03-14 to 2027-03-20", got)
	}

	following := dbgen.Trip{ID: uuid.New(), StartDate: march(14), EndDate: march(20), DatesFromBookings: true}
	got = ingestInto(t, following, parsed, []dbgen.Booking{hotel, flightOf(t, cancunLegs)})
	if len(got) != 1 || got[0] != [2]string{"2027-03-13", "2027-03-21"} {
		t.Errorf("trip dated by its hotel was given %v once its flights came, want 2027-03-13 to 2027-03-21", got)
	}

	if got := ingestInto(t, dbgen.Trip{ID: uuid.New()}, parsed, []dbgen.Booking{{Type: "transfer"}}); len(got) != 0 {
		t.Errorf("bookings with no dates gave the trip %v", got)
	}

	lastYear := dbgen.Booking{
		Type:      "hotel",
		StartTime: at(t, "2026-03-13T20:00:00Z"),
		EndTime:   at(t, "2026-03-21T16:00:00Z"),
		Timezone:  zone("America/Cancun"),
	}
	got = ingestInto(t, dbgen.Trip{ID: uuid.New()}, parsed, []dbgen.Booking{lastYear})
	if len(got) != 1 || got[0] != [2]string{"2026-03-13", "2026-03-21"} {
		t.Errorf("a stay already over gave the trip %v, want its dates: past or to come is all one", got)
	}
}

func TestFollowedDates(t *testing.T) {
	today := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	date := func(s string) pgtype.Date {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return pgtype.Date{Time: d, Valid: true}
	}
	stay := func(from, to string) dbgen.Booking {
		return dbgen.Booking{Type: "hotel", StartTime: at(t, from+"T20:00:00Z"), EndTime: at(t, to+"T16:00:00Z"), Timezone: zone("America/Cancun")}
	}
	for _, tc := range []struct {
		name     string
		bookings []dbgen.Booking
		want     [2]string
	}{
		{
			name:     "bookings to come",
			bookings: []dbgen.Booking{stay("2027-03-14", "2027-03-20"), flightOf(t, cancunLegs)},
			want:     [2]string{"2027-03-13", "2027-03-21"},
		},
		{
			name:     "a stay already over",
			bookings: []dbgen.Booking{stay("2026-03-13", "2026-03-21")},
			want:     [2]string{"2026-03-13", "2026-03-21"},
		},
		{
			name:     "a trip under way: the outbound behind it and the return ahead",
			bookings: []dbgen.Booking{stay("2026-12-18", "2026-12-18"), stay("2026-12-28", "2026-12-28")},
			want:     [2]string{"2026-12-18", "2026-12-28"},
		},
		{
			name:     "a booking read a year early widens the span, for the 60-day rule to refuse",
			bookings: []dbgen.Booking{stay("2026-03-25", "2026-03-25"), stay("2027-03-14", "2027-03-20")},
			want:     [2]string{"2026-03-25", "2027-03-20"},
		},
		{
			name:     "two years out to the day",
			bookings: []dbgen.Booking{stay("2028-12-23", "2028-12-27")},
			want:     [2]string{"2028-12-23", "2028-12-27"},
		},
		{
			name:     "a day past two years out is a year read wrong",
			bookings: []dbgen.Booking{stay("2028-12-24", "2028-12-27")},
		},
		{
			name:     "which leaves the bookings beside it to date the trip",
			bookings: []dbgen.Booking{stay("2027-03-14", "2027-03-20"), stay("9999-06-10", "9999-06-12")},
			want:     [2]string{"2027-03-14", "2027-03-20"},
		},
		{
			name:     "a booking that says when it ends and not when it starts",
			bookings: []dbgen.Booking{{Type: "hotel", EndTime: at(t, "2027-03-20T16:00:00Z"), Timezone: zone("America/Cancun")}},
		},
		{
			name:     "no bookings",
			bookings: nil,
		},
	} {
		trips := map[string]dbgen.Trip{
			"no dates":             {},
			"dates long behind it": {StartDate: date("2026-01-05"), EndDate: date("2026-01-09"), DatesFromBookings: true},
			"dates far ahead":      {StartDate: date("2028-06-01"), EndDate: date("2028-06-09"), DatesFromBookings: true},
		}
		if tc.want[0] != "" {
			trips["these dates already"] = dbgen.Trip{StartDate: date(tc.want[0]), EndDate: date(tc.want[1]), DatesFromBookings: true}
		}
		for name, tr := range trips {
			first, last, ok := followedDates(tr, tc.bookings, today)
			var got [2]string
			if ok {
				got = [2]string{first.Format(time.DateOnly), last.Format(time.DateOnly)}
			}
			if got != tc.want {
				t.Errorf("%s, on a trip with %s: dates = %v, want %v", tc.name, name, got, tc.want)
			}
		}
	}

	// The horizon is two years from the UTC date, whatever the server's zone.
	ahead := today.In(time.FixedZone("UTC+14", 14*60*60))
	if _, _, ok := followedDates(dbgen.Trip{}, []dbgen.Booking{stay("2028-12-24", "2028-12-27")}, ahead); ok {
		t.Error("a server ahead of UTC counted a booking a day past two years out")
	}
	behind := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC).In(time.FixedZone("UTC-10", -10*60*60))
	if _, _, ok := followedDates(dbgen.Trip{}, []dbgen.Booking{stay("2028-12-23", "2028-12-27")}, behind); !ok {
		t.Error("a server behind UTC left out a booking two years out to the day")
	}
}

// The trip an import read before its parse may have changed since: the dates
// are worked out from the row as it is under the lock.
func TestIngest_FollowsTheTripAsItIsUnderTheLock(t *testing.T) {
	read := dbgen.Trip{ID: uuid.New(), Status: "planning"}
	locked := read
	locked.Timezone = zone("America/Cancun")

	// 03:00 UTC on the 18th is still the 17th in Cancun.
	noZone := dbgen.Booking{Type: "hotel", StartTime: at(t, "2027-03-18T03:00:00Z"), EndTime: at(t, "2027-03-20T02:00:00Z")}
	got := ingestSeeing(t, read, locked, `{"type": "hotel", "confirmation_code": "HTC-1"}`, []dbgen.Booking{noZone})
	if len(got) != 1 || got[0] != [2]string{"2027-03-17", "2027-03-19"} {
		t.Errorf("trip was given %v, want 2027-03-17 to 2027-03-19", got)
	}
}

// Bookings arrive in whatever order the confirmations are found: after each
// arrival the trip covers what it has, and the last leaves the same dates
// and the same day for every booking.
func TestFollowedDates_AnyOrderOfArrival(t *testing.T) {
	today := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	bookings := map[string]dbgen.Booking{
		"flights": flightOf(t, cancunLegs),
		"hotel": {
			Type:      "hotel",
			StartTime: at(t, "2027-03-14T20:00:00Z"),
			EndTime:   at(t, "2027-03-20T16:00:00Z"),
			Timezone:  zone("America/Cancun"),
		},
		// 22:00 on the 15th in Cancun is already the 16th in UTC.
		"cruise": {Type: "activity", StartTime: at(t, "2027-03-16T03:00:00Z"), Timezone: zone("America/Cancun")},
	}
	wantDay := map[string]int32{"hotel": 2, "cruise": 3}
	for _, order := range [][]string{
		{"hotel", "flights", "cruise"},
		{"cruise", "flights", "hotel"},
		{"flights", "cruise", "hotel"},
	} {
		tr := dbgen.Trip{ID: uuid.New()}
		var arrived []dbgen.Booking
		for _, name := range order {
			arrived = append(arrived, bookings[name])
			first, last, ok := followedDates(tr, arrived, today)
			if !ok {
				t.Fatalf("%v: no dates after %s", order, name)
			}
			tr.StartDate = pgtype.Date{Time: first, Valid: true}
			tr.EndDate = pgtype.Date{Time: last, Valid: true}
			tr.DatesFromBookings = true
		}
		if got := [2]string{tr.StartDate.Time.Format(time.DateOnly), tr.EndDate.Time.Format(time.DateOnly)}; got != [2]string{"2027-03-13", "2027-03-21"} {
			t.Errorf("%v: trip runs %v, want 2027-03-13 to 2027-03-21", order, got)
		}
		for name, want := range wantDay {
			if got := trip.DayNumber(tr, planItems(tr, bookings[name])[0].date.Time); got != want {
				t.Errorf("%v: %s on day %d, want %d", order, name, got, want)
			}
		}
	}
}
