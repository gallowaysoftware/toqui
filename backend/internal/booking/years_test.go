package booking

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

var (
	parseDay = time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	mexico   = dbgen.Trip{
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 20, 0, 0, 0, 0, time.UTC), Valid: true},
		EndDate:   pgtype.Date{Time: time.Date(2027, 3, 28, 0, 0, 0, 0, time.UTC), Valid: true},
	}
)

func TestDateContext(t *testing.T) {
	if got, want := dateContext(parseDay, dbgen.Trip{}, false), "Today's date: 2026-12-21."; got != want {
		t.Errorf("no trip: %q, want %q", got, want)
	}
	want := "Today's date: 2026-12-21. The trip runs from 2027-03-20 to 2027-03-28."
	if got := dateContext(parseDay, mexico, true); got != want {
		t.Errorf("with trip: %q, want %q", got, want)
	}
}

func TestCorrectLastYear(t *testing.T) {
	cases := []struct {
		name, start, end, tz string
		wantStart, wantEnd   string
	}{
		{"last year's date inside the trip a year on", "2026-03-23T07:50:00", "2026-03-23T10:05:00", "America/Mexico_City",
			"2027-03-23T07:50:00", "2027-03-23T10:05:00"},
		{"date only", "2026-03-20", "", "America/Mexico_City", "2027-03-20", ""},
		{"rfc3339", "2026-03-28T12:00:00-05:00", "", "", "2027-03-28T12:00:00-05:00", ""},
		{"already right", "2027-03-23T07:50:00", "", "America/Mexico_City", "2027-03-23T07:50:00", ""},
		{"past and a year on is still outside the trip", "2026-06-01T09:00:00", "", "America/Mexico_City", "2026-06-01T09:00:00", ""},
		{"unparseable", "March 23", "", "America/Mexico_City", "March 23", ""},
		{"end already in the right year", "2026-03-23T15:00:00", "2027-03-26T12:00:00", "America/Mexico_City",
			"2027-03-23T15:00:00", "2027-03-26T12:00:00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &ParsedBooking{StartTime: c.start, EndTime: c.end, Timezone: c.tz}
			correctLastYear(p, parseDay, mexico)
			if p.StartTime != c.wantStart || p.EndTime != c.wantEnd {
				t.Errorf("got (%q, %q), want (%q, %q)", p.StartTime, p.EndTime, c.wantStart, c.wantEnd)
			}
		})
	}
}

// The legs are what dates a flight on its trip, so they move with its start.
func TestCorrectLastYear_MovesTheLegsToo(t *testing.T) {
	p := &ParsedBooking{
		Type: "flight", StartTime: "2026-03-20T07:50:00", Timezone: "America/Mexico_City",
		Details: json.RawMessage(`{"passengers":[{"name":"A","seats":["12C"]}],"legs":[
			{"flight_number":"AM 532","departure_airport":"MEX","arrival_airport":"CUN","departure_time":"2026-03-20T07:50:00","arrival_time":"2026-03-20T10:05:00","departure_timezone":"America/Mexico_City","seat":"12C"},
			{"flight_number":"AM 533","departure_airport":"CUN","arrival_airport":"MEX","departure_time":"2027-03-28T18:00:00-05:00","arrival_time":"March 28","departure_timezone":"America/Cancun"}]}`),
	}
	correctLastYear(p, parseDay, mexico)

	var got struct {
		Passengers []map[string]any
		Legs       []map[string]string
	}
	if err := json.Unmarshal(p.Details, &got); err != nil {
		t.Fatalf("details no longer decode: %v", err)
	}
	if len(got.Passengers) != 1 || len(got.Legs) != 2 {
		t.Fatalf("details lost something: %s", p.Details)
	}
	for i, want := range []map[string]string{
		{"departure_time": "2027-03-20T07:50:00", "arrival_time": "2027-03-20T10:05:00", "seat": "12C", "departure_timezone": "America/Mexico_City"},
		// Already in the right year, and a time that cannot be read.
		{"departure_time": "2027-03-28T18:00:00-05:00", "arrival_time": "March 28"},
	} {
		for key, value := range want {
			if got.Legs[i][key] != value {
				t.Errorf("leg %d %s = %q, want %q", i, key, got.Legs[i][key], value)
			}
		}
	}
	b := dbgen.Booking{Type: "flight", DetailsJson: p.Details}
	if first, last, ok := TripDates(mexico, []dbgen.Booking{b}); !ok || !first.Equal(mexico.StartDate.Time) || !last.Equal(mexico.EndDate.Time) {
		t.Errorf("the corrected flight covers %v to %v, want the trip's own dates", first, last)
	}

	// A leg still to come is in the right year, however it sits beside the start.
	ahead := json.RawMessage(`{"legs":[{"departure_time":"2027-03-18T07:50:00"}]}`)
	p = &ParsedBooking{Type: "flight", StartTime: "2026-03-20T07:50:00", Timezone: "America/Mexico_City", Details: ahead}
	correctLastYear(p, parseDay, mexico)
	if p.StartTime != "2027-03-20T07:50:00" || string(p.Details) != string(ahead) {
		t.Errorf("start %s, details %s: want the start moved and the leg left", p.StartTime, p.Details)
	}

	// On a trip under way a leg can be past and in the right year: it is
	// not before the start it belongs to.
	underWay := &ParsedBooking{Type: "flight", StartTime: "2026-03-23T07:50:00", Timezone: "America/Mexico_City",
		Details: json.RawMessage(`{"legs":[{"departure_time":"2026-03-23T07:50:00"},{"departure_time":"2027-03-24T10:00:00"}]}`)}
	correctLastYear(underWay, time.Date(2027, 3, 25, 12, 0, 0, 0, time.UTC), mexico)
	if want := `{"legs":[{"departure_time":"2027-03-23T07:50:00"},{"departure_time":"2027-03-24T10:00:00"}]}`; string(underWay.Details) != want {
		t.Errorf("details = %s, want %s", underWay.Details, want)
	}

	// Legs either side of today were still both read into the same wrong year.
	nextWinter := dbgen.Trip{
		StartDate: pgtype.Date{Time: time.Date(2027, 12, 18, 0, 0, 0, 0, time.UTC), Valid: true},
		EndDate:   pgtype.Date{Time: time.Date(2027, 12, 28, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	p = &ParsedBooking{Type: "flight", StartTime: "2026-12-18T09:00:00", Timezone: "America/Toronto",
		Details: json.RawMessage(`{"legs":[{"departure_time":"2026-12-18T09:00:00"},{"departure_time":"2026-12-28T15:00:00"}]}`)}
	correctLastYear(p, parseDay, nextWinter)
	if want := `{"legs":[{"departure_time":"2027-12-18T09:00:00"},{"departure_time":"2027-12-28T15:00:00"}]}`; string(p.Details) != want {
		t.Errorf("details = %s, want %s", p.Details, want)
	}

	// A start the parser got right, over legs it did not.
	p = &ParsedBooking{Type: "flight", StartTime: "2027-03-20T07:50:00", Timezone: "America/Mexico_City",
		Details: json.RawMessage(`{"legs":[{"departure_time":"2026-03-20T07:50:00"},{"departure_time":"2026-03-28T18:00:00"}]}`)}
	correctLastYear(p, parseDay, mexico)
	if want := `{"legs":[{"departure_time":"2027-03-20T07:50:00"},{"departure_time":"2027-03-28T18:00:00"}]}`; string(p.Details) != want {
		t.Errorf("details = %s, want %s", p.Details, want)
	}

	untouched := json.RawMessage(`{"legs":[{"departure_time":"2027-03-20T07:50:00"}]}`)
	p = &ParsedBooking{Type: "flight", StartTime: "2027-03-20T07:50:00", Timezone: "America/Mexico_City", Details: untouched}
	correctLastYear(p, parseDay, mexico)
	if string(p.Details) != string(untouched) {
		t.Errorf("a booking in the right year had its details rewritten: %s", p.Details)
	}
	hotel := json.RawMessage(`{"legs":[{"departure_time":"2026-03-20T07:50:00"}]}`)
	p = &ParsedBooking{Type: "hotel", StartTime: "2026-03-20T15:00:00", Timezone: "America/Mexico_City", Details: hotel}
	correctLastYear(p, parseDay, mexico)
	if string(p.Details) != string(hotel) {
		t.Errorf("details of a booking that is not a flight were rewritten: %s", p.Details)
	}
}

// Half a year is the line: no ticket runs that long, and a leg nearer its
// flight's start than that is in the year it says.
func TestLegsNextYear_OnlyLegsHalfAYearBeforeTheStart(t *testing.T) {
	start := time.Date(2027, 3, 20, 13, 50, 0, 0, time.UTC)
	for leg, want := range map[string]string{
		"2026-09-20T13:49:59Z": "2027-09-20T13:49:59Z",
		"2026-09-20T13:50:00Z": "2026-09-20T13:50:00Z",
		"2026-10-20T13:50:00Z": "2026-10-20T13:50:00Z",
		"2027-03-19T13:50:00Z": "2027-03-19T13:50:00Z",
	} {
		got := legsNextYear("flight", json.RawMessage(`{"legs":[{"departure_time":"`+leg+`"}]}`), start)
		if want := `{"legs":[{"departure_time":"` + want + `"}]}`; string(got) != want {
			t.Errorf("a leg at %s: details = %s, want %s", leg, got, want)
		}
	}
}

func TestCorrectLastYear_LeavesAlone(t *testing.T) {
	sabbatical := dbgen.Trip{
		StartDate: pgtype.Date{Time: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Valid: true},
		EndDate:   pgtype.Date{Time: time.Date(2027, 8, 1, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	p := &ParsedBooking{StartTime: "2026-07-15T09:00:00", Timezone: "Europe/Lisbon"}
	correctLastYear(p, parseDay, sabbatical)
	if p.StartTime != "2026-07-15T09:00:00" {
		t.Errorf("trip of a year or more: moved to %s", p.StartTime)
	}

	leap := dbgen.Trip{
		StartDate: pgtype.Date{Time: time.Date(2025, 2, 25, 0, 0, 0, 0, time.UTC), Valid: true},
		EndDate:   pgtype.Date{Time: time.Date(2025, 3, 5, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	p = &ParsedBooking{StartTime: "2024-02-29", Timezone: "UTC"}
	correctLastYear(p, time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC), leap)
	if p.StartTime != "2024-02-29" {
		t.Errorf("Feb 29: rewritten to unparseable %s", p.StartTime)
	}
}

func TestIngest_DateContextAndYearCorrection(t *testing.T) {
	tripID := uuid.New()
	// Paris is on summer time on the 28th of March in 2027, and was not in 2026.
	const lastYear = `{"type": "flight", "confirmation_code": "AM1", "provider": "Aeromexico", "details": {"flight_number": "AM 1", "arrival_timezone": "Europe/Paris"},
		"start_time": "2026-03-28T07:50:00", "end_time": "2026-03-28T23:30:00", "timezone": "America/Mexico_City"}`
	var prompt string
	p := &stubAIProvider{tb: t, chatStream: func(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
		prompt = req.Messages[0].Content
		return streamingResponse(lastYear)(ctx, req)
	}}
	q := &stubQueries{tb: t,
		// The ingesting user is an editor, not the owner.
		getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
			trip := mexico
			trip.ID, trip.UserID = arg.ID, uuid.New()
			return trip, nil
		},
		findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
			return dbgen.Booking{}, pgx.ErrNoRows
		},
		createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
			wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-28T13:50:00Z")
			wantUTC(t, "EndTime", arg.EndTime.Time, arg.EndTime.Valid, "2027-03-28T21:30:00Z")
			return dbgen.Booking{ID: uuid.New(), Type: "flight"}, nil
		},
	}
	svc := newTestService(q, p)
	svc.now = func() time.Time { return parseDay }
	if _, err := svc.IngestEmail(context.Background(), uuid.New(), tripID.String(), "", "Flight AM 532, 23 Mar"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(prompt, "Today's date: 2026-12-21. The trip runs from 2027-03-20 to 2027-03-28.\n\n") {
		t.Errorf("prompt does not open with the date context: %.120q", prompt)
	}
	if !strings.HasSuffix(prompt, "Flight AM 532, 23 Mar") {
		t.Errorf("prompt lost the booking text: %.120q", prompt)
	}
}

// Dates a trip has only half of, or none of, are no frame to read a booking
// in: the parser is not told of them and no year that the mail prints is moved,
// the years of a flight's legs included.
func TestIngest_NoDateContextWithoutBothDates(t *testing.T) {
	const lastYear = `{"type": "flight", "confirmation_code": "AM1", "provider": "Aeromexico",
		"start_time": "2026-03-23T07:50:00", "timezone": "America/Mexico_City",
		"details": {"legs": [{"departure_time": "2025-03-23T07:50:00"}]}}`
	startOnly, endOnly := mexico, mexico
	startOnly.EndDate, endOnly.StartDate = pgtype.Date{}, pgtype.Date{}
	for name, tr := range map[string]dbgen.Trip{"no dates": {}, "only a start date": startOnly, "only an end date": endOnly} {
		var prompt string
		p := &stubAIProvider{tb: t, chatStream: func(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
			prompt = req.Messages[0].Content
			return streamingResponse(lastYear)(ctx, req)
		}}
		q := &stubQueries{tb: t,
			getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
				tr.ID = arg.ID
				return tr, nil
			},
			findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
				return dbgen.Booking{}, pgx.ErrNoRows
			},
			findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
				return dbgen.Booking{}, pgx.ErrNoRows
			},
			createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
				wantUTC(t, name+": StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2026-03-23T13:50:00Z")
				if !strings.Contains(string(arg.DetailsJson), "2025-03-23T07:50:00") {
					t.Errorf("%s: legs stored as %s, want the year they came with", name, arg.DetailsJson)
				}
				return dbgen.Booking{ID: uuid.New(), Type: "flight"}, nil
			},
		}
		svc := newTestService(q, p)
		svc.now = func() time.Time { return parseDay }
		if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "Flight AM 532, 23 Mar 2026"); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(prompt, "Today's date: 2026-12-21.\n\n") {
			t.Errorf("%s: prompt opens %.80q, want today's date and no trip dates", name, prompt)
		}
	}
}

// On a trip with no dates a mail that prints no year is about what comes after
// it was sent.
func TestIngest_YearOnATripWithNoDates(t *testing.T) {
	voucher := func(year, issued string) string {
		return strings.NewReplacer("YYYY", year, "ISSUED", issued).Replace(`{"type": "transfer", "confirmation_code": "RS-1", "issued_at": "ISSUED",
			"start_time": "YYYY-03-13T12:40:00", "timezone": "America/Cancun", "details": {"pickup_location": "Cancun Airport", "dropoff_location": "Hotel Sol", "pickup_time": "YYYY-03-13T12:40:00",
			"trips": [{"pickup_location": "Cancun Airport", "dropoff_location": "Hotel Sol", "pickup_time": "YYYY-03-13T12:40:00"}, {"pickup_location": "Hotel Sol", "dropoff_location": "Cancun Airport", "pickup_time": "YYYY-03-21T10:15:00"}]}}`)
	}
	flight := `{"type": "flight", "confirmation_code": "AM1", "start_time": "2026-03-13T06:10:00", "end_time": "2026-03-21T19:00:00", "timezone": "America/Toronto",
		"details": {"legs": [{"flight_number": "AC1", "departure_airport": "YOW", "arrival_airport": "CUN", "departure_time": "2026-03-13T06:10:00", "arrival_time": "2026-03-13T11:00:00"}, {"flight_number": "AC2", "departure_airport": "CUN", "arrival_airport": "YOW", "departure_time": "2026-03-21T13:00:00", "arrival_time": "2026-03-21T19:00:00"}]}}`
	hotel := func(start, end string) string {
		return `{"type": "hotel", "confirmation_code": "H1", "start_time": "` + start + `", "end_time": "` + end + `", "timezone": "America/Cancun"}`
	}
	for _, tc := range []struct {
		name, text, answer string
		start, details     string
	}{
		{"a transfer with no start of its own", "Arrival: 13/03, departure: 21/03", `{"type": "transfer", "confirmation_code": "RS-1", "timezone": "America/Cancun", "details": {"trips": [{"pickup_location": "Cancun Airport", "dropoff_location": "Hotel Sol", "pickup_time": "2026-03-13T12:40:00"}, {"pickup_location": "Hotel Sol", "dropoff_location": "Cancun Airport", "pickup_time": "2026-03-21T10:15:00"}]}}`, "2027-03-13T17:40:00Z", "2027-03-21T10:15:00"},
		{"a clock time that looks like the year", "Check-in 13 March at 12:26", hotel("2026-03-13T12:26:00", "2026-03-15T11:00:00"), "2027-03-13T17:26:00Z", ""},
		{"a quoted mail in French", "> Le mar. 1 déc. 2026 à 15:00, Hotel <a@b.c> a écrit :\nArrivée 13/03", hotel("2026-03-13T15:00:00", "2026-03-15T11:00:00"), "2027-03-13T20:00:00Z", ""},
		{"sent on a Spanish Enviado line", "Enviado: martes, 1 de diciembre de 2026 15:00\nLlegada 13/03", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-03-13T15:00:00", "timezone": "America/Cancun"}`, "2027-03-13T20:00:00Z", ""},
		{"sent on a Fecha line with a two-digit day", "Fecha: 01/12/2026\nLlegada 13/03", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-03-13T15:00:00", "timezone": "America/Cancun"}`, "2027-03-13T20:00:00Z", ""},
		{"70 days before its mail", "Check-in 22 Sep", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-09-22T15:00:00", "timezone": "America/Cancun"}`, "2027-09-22T20:00:00Z", ""},
		{"seven months ago", "Check-in 20 May", hotel("2026-05-20T15:00:00", "2026-05-22T11:00:00"), "2027-05-20T20:00:00Z", ""},
		{"both trips of a transfer", "Arrival: 13/03 landing 12:40. Departure: 21/03 pickup 10:15", voucher("2026", ""), "2027-03-13T17:40:00Z", "2027-03-21T10:15:00"},
		{"every leg of a flight", "Fri 13 Mar 06:10 YOW, Sat 21 Mar 13:00 CUN", flight, "2027-03-13T11:10:00Z", "2027-03-21T13:00:00"},
		{"a stay over New Year", "Check-in 30 Dec, check-out 3 Jan", hotel("2025-12-30T15:00:00", "2026-01-03T11:00:00"), "2026-12-30T20:00:00Z", ""},
		{"the year is only that of the Date line", "Date: Tue, Dec 1, 2026 at 3:00 PM\nSubject: Voucher\n\nArrival: 13/03", voucher("2026", "2026-12-01"), "2027-03-13T17:40:00Z", "2027-03-21"},
		{"the year is only that of a quoted mail", "On Tue, Dec 1, 2026 at 3:00 PM Shuttle <a@b.c> wrote:\n> Arrival: 13/03", voucher("2026", ""), "2027-03-13T17:40:00Z", "2027-03-21"},

		{"the year is printed", "Arrival: 13 March 2026", voucher("2026", ""), "2026-03-13T17:40:00Z", "2026-03-21"},
		{"50 days before its mail", "Check-in 12 Oct", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-10-12T15:00:00", "timezone": "America/Cancun"}`, "2026-10-12T20:00:00Z", ""},
		{"a receipt with the day in its Date line", "Receipt H1\nDate: 13/03/2026\nTotal 900", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"such a receipt, forwarded", "Date: Tue, Dec 1, 2026 at 3:04 PM\nSubject: Receipt\n\nDate: 13/03/2026\nTotal 900", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-03-13T15:00:00", "timezone": "America/Cancun"}`, "2026-03-13T20:00:00Z", ""},
		{"the year is printed with the end only", "30 Dec - 3 Jan 2026", hotel("2025-12-30T15:00:00", "2026-01-03T11:00:00"), "2025-12-30T20:00:00Z", ""},
		{"the date is printed as 130326", "HTL 130326 H1", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"the date is printed as 031326", "HTL 031326 H1", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"the date is printed as 260313", "HTL 260313 H1", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"the date is printed as 03132026", "HTL 03132026 H1", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"the date is printed as 13032026", "HTL 13032026 H1", hotel("2026-03-13T15:00:00", ""), "2026-03-13T20:00:00Z", ""},
		{"the year is printed in two digits", "Arrival: 13/03/26", voucher("2026", ""), "2026-03-13T17:40:00Z", "2026-03-21"},
		{"an old mail about what came after it", "Date: Mon, Feb 2, 2026\n\nArrival: 13/03", voucher("2026", "2026-02-02"), "2026-03-13T17:40:00Z", "2026-03-21"},
		{"a mail sent four months after, about next year", "Date: Tue, Dec 1, 2026\n\nCheck-in 1 Aug, check-out 5 Aug", `{"type": "hotel", "confirmation_code": "H1", "issued_at": "2026-12-01", "start_time": "2026-08-01T15:00:00", "end_time": "2026-08-05T11:00:00", "timezone": "America/Cancun"}`, "2027-08-01T20:00:00Z", ""},
		{"a stay four months ago, in a mail that does not say when it was sent", "Check-in 1 Aug, check-out 5 Aug", hotel("2026-08-01T15:00:00", "2026-08-05T11:00:00"), "2026-08-01T20:00:00Z", ""},
		{"a receipt for last month", "Thanks for staying, 20 Nov to 22 Nov", hotel("2026-11-20T15:00:00", "2026-11-22T11:00:00"), "2026-11-20T20:00:00Z", ""},
		{"still to come", "Arrival: 13/03", voucher("2027", ""), "2027-03-13T17:40:00Z", "2027-03-21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stored dbgen.CreateBookingForOwnerOrEditorParams
			q := &stubQueries{tb: t,
				getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
					return dbgen.Trip{ID: arg.ID}, nil
				},
				findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
					return dbgen.Booking{}, pgx.ErrNoRows
				},
				findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
					return dbgen.Booking{}, pgx.ErrNoRows
				},
				createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
					stored = arg
					return dbgen.Booking{ID: uuid.New(), Type: arg.Type}, nil
				},
			}
			svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(tc.answer)})
			svc.now = func() time.Time { return parseDay }
			if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", tc.text); err != nil {
				t.Fatal(err)
			}
			wantUTC(t, "StartTime", stored.StartTime.Time, stored.StartTime.Valid, tc.start)
			if stored.EndTime.Valid && stored.EndTime.Time.Before(stored.StartTime.Time) {
				t.Errorf("ends %v, before it starts", stored.EndTime.Time)
			}
			if !strings.Contains(string(stored.DetailsJson), tc.details) {
				t.Errorf("details %s, want %s in them", stored.DetailsJson, tc.details)
			}
		})
	}
}

// A trip with one of its dates is no frame, a booking on no trip has none, and
// dates that came from bookings leave room for the next.
func TestIngest_YearWithOneDateOrNoTrip(t *testing.T) {
	day := func(y int, m time.Month, d int) pgtype.Date {
		return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	const answer = `{"type": "hotel", "confirmation_code": "H1", "issued_at": "ISSUED", "start_time": "2026-03-13T15:00:00", "timezone": "America/Cancun"}`
	for name, tc := range map[string]struct {
		trip         *dbgen.Trip
		tripID       string
		text, issued string
		want         string
	}{
		"only a start date":                         {&dbgen.Trip{StartDate: mexico.StartDate}, uuid.NewString(), "Check-in 13 March", "", "2026-03-13T20:00:00Z"},
		"only an end date":                          {&dbgen.Trip{EndDate: mexico.EndDate}, uuid.NewString(), "Check-in 13 March", "", "2026-03-13T20:00:00Z"},
		"no trip":                                   {nil, "", "Check-in 13 March", "", "2027-03-13T20:00:00Z"},
		"dates from the way out alone":              {&dbgen.Trip{StartDate: day(2027, 3, 5), EndDate: day(2027, 3, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "", "2027-03-13T20:00:00Z"},
		"dates from the way back alone":             {&dbgen.Trip{StartDate: day(2027, 3, 21), EndDate: day(2027, 3, 21), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "", "2027-03-13T20:00:00Z"},
		"dates from bookings, the year printed":     {&dbgen.Trip{StartDate: day(2027, 3, 5), EndDate: day(2027, 3, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March 2026", "", "2026-03-13T20:00:00Z"},
		"dates from bookings, an old mail":          {&dbgen.Trip{StartDate: day(2027, 3, 5), EndDate: day(2027, 3, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "2026-02-02", "2026-03-13T20:00:00Z"},
		"dates from bookings, a mail of this month": {&dbgen.Trip{StartDate: day(2027, 3, 5), EndDate: day(2027, 3, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "2026-12-01", "2027-03-13T20:00:00Z"},
		"the same dates, set by hand":               {&dbgen.Trip{StartDate: day(2027, 3, 5), EndDate: day(2027, 3, 5)}, uuid.NewString(), "Check-in 13 March", "", "2026-03-13T20:00:00Z"},
		"dates from bookings of that year":          {&dbgen.Trip{StartDate: day(2026, 3, 5), EndDate: day(2026, 3, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "", "2026-03-13T20:00:00Z"},
		"dates from bookings half a year on":        {&dbgen.Trip{StartDate: day(2027, 9, 5), EndDate: day(2027, 9, 5), DatesFromBookings: true}, uuid.NewString(), "Check-in 13 March", "", "2026-03-13T20:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			var stored pgtype.Timestamptz
			q := &stubQueries{tb: t,
				getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
					tr := *tc.trip
					tr.ID = arg.ID
					return tr, nil
				},
				findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
					return dbgen.Booking{}, pgx.ErrNoRows
				},
				findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
					return dbgen.Booking{}, pgx.ErrNoRows
				},
				createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
					stored = arg.StartTime
					return dbgen.Booking{ID: uuid.New(), Type: arg.Type}, nil
				},
			}
			svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(strings.ReplaceAll(answer, "ISSUED", tc.issued))})
			svc.now = func() time.Time { return parseDay }
			if _, err := svc.IngestEmail(context.Background(), uuid.New(), tc.tripID, "", tc.text); err != nil {
				t.Fatal(err)
			}
			wantUTC(t, "StartTime", stored.Time, stored.Valid, tc.want)
		})
	}
}

// The year moves on a transfer's own time and on its list alike, so the two
// still match and no trip is made of the difference.
func TestIngest_ATransferMovedAYearGainsNoTrip(t *testing.T) {
	for answer, want := range map[string]int{
		`{"type": "transfer", "confirmation_code": "RS-1", "start_time": "2026-03-21T11:00:00", "timezone": "America/Cancun", "details": {"pickup_location": "Hotel lobby", "pickup_time": "2026-03-21T11:00:00",
			"trips": [{"pickup_location": "Hotel lobby", "pickup_time": "2026-03-21T11:00:00"}]}}`: 0,
		`{"type": "transfer", "confirmation_code": "RS-1", "start_time": "2026-03-13T12:40:00", "timezone": "America/Cancun", "details": {
			"trips": [{"pickup_location": "Cancun Airport", "dropoff_location": "Hotel Sol", "pickup_time": "2026-03-13T12:40:00"}, {"pickup_location": "Hotel Sol", "dropoff_location": "Cancun Airport", "pickup_time": "2026-03-21T10:15:00"}]}}`: 2,
	} {
		for name, tr := range map[string]dbgen.Trip{"no dates": {}, "dates": mexico} {
			t.Run(name, func(t *testing.T) {
				var stored dbgen.CreateBookingForOwnerOrEditorParams
				q := &stubQueries{tb: t,
					getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
						tr.ID = arg.ID
						return tr, nil
					},
					findBookingByConfirmationCodeFn: func(context.Context, dbgen.FindBookingByConfirmationCodeParams) (dbgen.Booking, error) {
						return dbgen.Booking{}, pgx.ErrNoRows
					},
					findBookingFuzzyFn: func(context.Context, dbgen.FindBookingFuzzyParams) (dbgen.Booking, error) {
						return dbgen.Booking{}, pgx.ErrNoRows
					},
					createBookingForOwnerOrEditorFn: func(_ context.Context, arg dbgen.CreateBookingForOwnerOrEditorParams) (dbgen.Booking, error) {
						stored = arg
						return dbgen.Booking{ID: uuid.New(), Type: arg.Type}, nil
					},
				}
				svc := newTestService(q, &stubAIProvider{tb: t, chatStream: streamingResponse(answer)})
				svc.now = func() time.Time { return parseDay }
				if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.NewString(), "", "Arrival: 13/03, departure: 21/03"); err != nil {
					t.Fatal(err)
				}
				var d struct {
					Trips []TransferTrip `json:"trips"`
				}
				if err := json.Unmarshal(stored.DetailsJson, &d); err != nil {
					t.Fatal(err)
				}
				if len(d.Trips) != want || strings.Contains(string(stored.DetailsJson), "2026-") {
					t.Errorf("stored %s, want %d trips listed, all in 2027", stored.DetailsJson, want)
				}
			})
		}
	}
}

func TestNextYear(t *testing.T) {
	for in, want := range map[string]string{
		"2026-03-23":                "2027-03-23",
		"2026-03-23T07:50:00-06:00": "2027-03-23T07:50:00-06:00",
		"":                          "",
		"23 Mar":                    "23 Mar",
		"abcd-03-23":                "abcd-03-23",
	} {
		if got := nextYear(in); got != want {
			t.Errorf("nextYear(%q) = %q, want %q", in, got, want)
		}
	}
}
