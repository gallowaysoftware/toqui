package booking

import (
	"context"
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
	const lastYear = `{"type": "flight", "confirmation_code": "AM1", "provider": "Aeromexico",
		"start_time": "2026-03-23T07:50:00", "timezone": "America/Mexico_City"}`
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
			wantUTC(t, "StartTime", arg.StartTime.Time, arg.StartTime.Valid, "2027-03-23T13:50:00Z")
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
