package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestNoticesIn(t *testing.T) {
	for text, want := range map[string]string{
		"A 3 hour tour. Free cancellation up to 24 hours before the start.": "24 hours",
		"Cancel at least 48h in advance; 7 days' notice for groups":         "48 hours, 7 days",
		"Kostenlos bis 24 Stunden vor Beginn":                               "24 hours",
		"1 Tag vor Anreise, 24 Stunden im Voraus":                           "1 day, 24 hours",
		"gratuite jusqu'à 2 jours avant l'arrivée":                          "2 days",
		"24\u00a0heures avant, 48 heures à l'avance":                        "24 hours, 48 hours",
		"Cancelación gratuita hasta 72 horas antes, 24 horas de antelación": "72 hours, 24 hours",
		"fino a 3 giorni prima, 1 ora prima, 24 ore di anticipo":            "3 days, 1 hour, 24 hours",
		"até 24 horas de antecedência":                                      "24 hours",
		"24時間前まで無料。3日前。前日まで":                                                "24 hours, 3 days, 1 day",
		"24 hrs. before; 48 hours (2 days) before; 1 week before":           "24 hours, 48 hours, 7 days",
		"24 hours before; 24 hours prior":                                   "24 hours",
		"stay 3 days, breakfast before 10:00; 2.5 hours before; 12月24日前":    "",
	} {
		var got []string
		for _, n := range noticesIn(text) {
			got = append(got, n.String())
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("noticesIn(%q) = %v, want %s", text, got, want)
		}
	}
	long := strings.Repeat("Before you come, read this. ", 9) + "Cancellation is free up to 24 hours before the start; after that the full price is due and nothing is paid back."
	if got := noticesIn(long)[0].quote; got != "read this. Before you come, read this. Cancellation is free up to 24 hours before the start; after that the full price" {
		t.Errorf("quote = %q", got)
	}
}

func TestDeadlineLines(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 2, 0, 0, time.UTC) // 09:02 in Tokyo
	starts := func(day, hour int) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC), Valid: true}
	}
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	tokyo := text("Asia/Tokyo")
	flight := dbgen.Booking{ID: uuid.New(), Type: "flight", Title: "Flight out", StartTime: starts(20, 0), Timezone: tokyo}
	bookings := []dbgen.Booking{
		{ID: uuid.New(), Title: "Far tour", StartTime: starts(31, 0), Timezone: tokyo, RawSource: text("free until 3 days before the start")},
		{ID: uuid.New(), Title: "Walking tour", StartTime: starts(28, 0), Timezone: tokyo, RawSource: text("Free cancellation up to 24 hours before")},
		{ID: uuid.New(), Title: "Over", StartTime: starts(26, 0), Timezone: tokyo, RawSource: text("24 hours before")},
		{ID: uuid.New(), Title: "Far, no terms", StartTime: starts(31, 1), Timezone: tokyo},
		{ID: uuid.New(), Title: "Guessed", StartTime: starts(28, 9), Timezone: text("UTC"), ZoneGuessed: true, RawSource: text("24 hours before")},
		{ID: uuid.New(), Title: "Inn", StartTime: starts(27, 15), Timezone: tokyo, RawSource: text("24 hours before check-in; 3 days before")},
		{ID: uuid.New(), Title: "Tonight's inn", StartTime: starts(26, 15), Timezone: tokyo, RawSource: text("24 hours before check-in")},
		flight,
	}
	day := func(n int32, minute int, title string) dbgen.ItineraryItem {
		return dbgen.ItineraryItem{DayNumber: pgtype.Int4{Int32: n, Valid: true}, LocalStartTime: clock.Of(minute), Title: text(title)}
	}
	back := dbgen.ItineraryItem{BookingID: pgtype.UUID{Bytes: flight.ID, Valid: true}, Title: text("Flight back"), StartTime: starts(27, 9), Timezone: tokyo}
	start := pgtype.Date{Time: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), Valid: true}
	got := deadlineLines(now, "Asia/Tokyo", start, bookings, []dbgen.ItineraryItem{day(4, 14*60+30, "Tea ceremony"), day(3, 8*60, "Shrine"), back})
	for _, want := range []string{
		`- Walking tour starts 09:00 on Monday, December 28, 2026 (Asia/Tokyo). Its mail: "Free cancellation up to 24 hours before": 24 hours before is 09:00 on Sunday, December 27, 2026: PASSED 2 min ago.` + "\n",
		`- Far tour starts 09:00 on Thursday, December 31, 2026 (Asia/Tokyo). Its mail: "free until 3 days before the start": 3 days before is 09:00 on Monday, December 28, 2026: STILL OPEN, 23 h 58 min left.`,
		"- Tea ceremony starts 14:30 on Monday, December 28, 2026 (Asia/Tokyo). No mail names a notice; if one of these applies: 24 hours before is 14:30 on Sunday, December 27, 2026: STILL OPEN, 5 h 28 min left. 48 hours before is",
		`- Guessed starts 09:00 on Monday, December 28, 2026 (on the clock there, in a time zone that is not known). Its mail: "24 hours before": 24 hours before is 09:00 on Sunday, December 27, 2026 on that clock.` + "\n",
		"- Inn starts Monday, December 28, 2026 (Asia/Tokyo, hour not known). ",
		"24 hours before is Sunday, December 27, 2026: that is TODAY, so it may have passed already.",
		"3 days before is Friday, December 25, 2026: PASSED 33 h 2 min ago.",
		"- Tonight's inn starts Sunday, December 27, 2026",
		"- Flight back starts 18:00 on Sunday, December 27, 2026 (Asia/Tokyo).",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	for _, not := range []string{"Over", "no terms", "Shrine", "Flight out"} {
		if strings.Contains(got, not) {
			t.Errorf("%q is in\n%s", not, got)
		}
	}
	if got := deadlineLines(now, "Asia/Tokyo", start, nil, nil); got != "" {
		t.Errorf("with nothing ahead = %q", got)
	}
}

func TestNoticesOf_TheOneForCancellingIsNotLost(t *testing.T) {
	b := dbgen.Booking{RawSource: pgtype.Text{Valid: true, String: "Reminder: be there 1 hour before, or 2 hours before, or 3 hours before. Check-in opens 24 hours before departure. Bags 30 hours before." +
		"\n\n===== Earlier mail =====\n\nFree cancellation up to 72 hours before, or 24 hours before with a fee to cancel."}}
	got := noticesOf(b)
	if len(got) != maxNotices || got[0].String() != "72 hours" || got[1].String() != "24 hours" || !strings.Contains(got[1].quote, "cancel") {
		t.Errorf("notices %+v", got)
	}
}

func TestUpcomingLine_WithNoHour(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	u := upcoming{title: "Stay", at: time.Date(2027, 3, 29, 0, 0, 0, 0, paris), dated: true, notices: []notice{{n: 24, quote: "24 hours"}, {n: 3, quote: "3 hours"}}}
	got := u.line(time.Date(2027, 3, 28, 12, 0, 0, 0, paris)) // the clocks have changed that night
	for _, want := range []string{"24 hours before is Sunday, March 28, 2027: that is TODAY", "3 hours before is Sunday, March 28, 2027 or the day after, by the hour it starts: STILL OPEN, 9 h left"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	// It may start at 09:00, and then this ran out an hour ago.
	u.notices = []notice{{n: 12, quote: "12 hours"}}
	if got := u.line(time.Date(2027, 3, 28, 22, 0, 0, 0, paris)); !strings.Contains(got, "it may have passed already") {
		t.Errorf("12 hours before, the evening before: %s", got)
	}
	if got := u.line(time.Date(2027, 3, 29, 12, 0, 0, 0, paris)); !strings.Contains(got, "PASSED") {
		t.Errorf("12 hours before, at noon: %s", got)
	}
}
