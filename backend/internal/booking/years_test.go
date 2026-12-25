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
// in: the parser is not told of them and no year is moved to fit them, the
// years of a flight's legs included.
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
		if _, err := svc.IngestEmail(context.Background(), uuid.New(), uuid.New().String(), "", "Flight AM 532, 23 Mar"); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(prompt, "Today's date: 2026-12-21.\n\n") {
			t.Errorf("%s: prompt opens %.80q, want today's date and no trip dates", name, prompt)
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
