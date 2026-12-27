package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestNoticesIn(t *testing.T) {
	for text, want := range map[string]string{
		"A 3 hour tour. Free cancellation up to 24 hours before the start.": "[24 hours]",
		"Cancel at least 48h in advance; 7 days' notice for groups":         "[7 days 48 hours]",
		"Kostenlos bis 24 Stunden vor Beginn":                               "[24 hours]",
		"gratuite jusqu'à 2 jours avant l'arrivée":                          "[2 days]",
		"Cancelación gratuita hasta 72 horas antes":                         "[72 hours]",
		"fino a 3 giorni prima":                                             "[3 days]",
		"24時間前まで無料。3日前":                                                     "[3 days 24 hours]",
		"24 hours before; 24 hours prior":                                   "[24 hours]",
		"stay 3 days, breakfast before 10:00":                               "[]",
	} {
		if got := fmt.Sprint(noticesIn(text)); got != want {
			t.Errorf("noticesIn(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestDeadlineLines(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 2, 0, 0, time.UTC) // 09:02 in Tokyo
	starts := func(day, hour int) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC), Valid: true}
	}
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	tokyo := text("Asia/Tokyo")
	bookings := []dbgen.Booking{
		{Title: "Far tour", StartTime: starts(31, 0), Timezone: tokyo, RawSource: text("free until 3 days before the start")},
		{Title: "Walking tour", StartTime: starts(28, 0), Timezone: tokyo, RawSource: text("Free cancellation up to 24 hours before")},
		{Title: "Over", StartTime: starts(26, 0), Timezone: tokyo, RawSource: text("24 hours before")},
		{Title: "Far, no terms", StartTime: starts(31, 1), Timezone: tokyo},
		{Title: "No zone", StartTime: starts(28, 1)},
	}
	day := func(n int32, minute int, title string) dbgen.ItineraryItem {
		return dbgen.ItineraryItem{DayNumber: pgtype.Int4{Int32: n, Valid: true}, LocalStartTime: clock.Of(minute), Title: text(title)}
	}
	start := pgtype.Date{Time: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), Valid: true}
	got := deadlineLines(now, "Asia/Tokyo", start, bookings, []dbgen.ItineraryItem{day(4, 14*60+30, "Tea ceremony"), day(3, 8*60, "Shrine")})
	for _, want := range []string{
		"- Walking tour starts 09:00 on Monday, December 28, 2026 (Asia/Tokyo). 24 hours before was 09:00 on Sunday, December 27, 2026: PASSED 2 min ago.",
		"- Far tour starts 09:00 on Thursday, December 31, 2026 (Asia/Tokyo). 3 days before is 09:00 on Monday, December 28, 2026: STILL OPEN, 23 h 58 min left.",
		"- Tea ceremony starts 14:30 on Monday, December 28, 2026 (Asia/Tokyo). 24 hours before is 14:30 on Sunday, December 27, 2026: STILL OPEN, 5 h 28 min left. 48 hours before was",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	for _, not := range []string{"Over", "no terms", "No zone", "Shrine"} {
		if strings.Contains(got, not) {
			t.Errorf("%q is in\n%s", not, got)
		}
	}
	if got := deadlineLines(now, "Asia/Tokyo", start, nil, nil); got != "" {
		t.Errorf("with nothing ahead = %q", got)
	}
}
