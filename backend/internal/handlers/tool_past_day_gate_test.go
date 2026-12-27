package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestHoldPastDays(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, args string
		held       bool
	}{
		{"a day that is over", `{"from_day":4,"to_day":1,"existing":"keep"}`, true},
		{"a day written as text", `{"from_day":4,"to_day":"2","existing":"keep"}`, true},
		{"today", `{"from_day":4,"to_day":3,"existing":"keep"}`, false},
		{"a day ahead", `{"from_day":2,"to_day":7,"existing":"swap"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &fakePlan{items: kyoto()}
			move := holdPastDays([]tools.Tool{NewMoveItineraryTool(plan, uuid.New(), uuid.New())}, start, 3)[0]
			_, raw := runPlanTool(t, move, tc.args)
			if held := strings.Contains(raw, "day_is_over"); held != tc.held || (len(plan.calls) == 0) != tc.held {
				t.Fatalf("held = %v with %d changes, want %v: %s", held, len(plan.calls), tc.held, raw)
			}
			if tc.held && (!strings.Contains(raw, "is over") || !strings.Contains(raw, "Dec 27")) {
				t.Errorf("the result does not say which day is over and which is today: %s", raw)
			}
		})
	}
}

func TestPastDay_OfNewItems(t *testing.T) {
	for args, want := range map[string]struct {
		day    int
		others bool
	}{
		`{"items":[{"title":"Ramen","day_number":3},{"title":"Tea","day_number":1}]}`: {1, true},
		`{"items":[{"title":"Tea","day_number":1}]}`:                                  {1, false},
		`{"items":[{"title":"Ramen","day_number":3}]}`:                                {0, true},
		`{"items":[{"title":"Ramen"}]}`:                                               {},
		`{"items":"Ramen"}`:                                                           {},
	} {
		days, others := pastDays([]byte(args), 3)
		if len(days) == 0 {
			days = []int{0}
		}
		if days[0] != want.day || others != want.others {
			t.Errorf("pastDays(%s) = %d, %v, want %v", args, days, others, want)
		}
	}
}

func TestClockLine(t *testing.T) {
	now := time.Date(2026, 12, 26, 23, 10, 0, 0, time.UTC)
	if got := clockLine(now, "Asia/Tokyo", "Asia/Tokyo"); !strings.HasPrefix(got, "It is now 08:10 on Sunday, December 27, 2026 where the traveler is (Asia/Tokyo). What") {
		t.Errorf("clockLine = %q", got)
	}
	if got := clockLine(now, "America/Halifax", "Asia/Tokyo"); !strings.HasPrefix(got, "It is now 19:10 on Saturday, December 26, 2026 where the traveler is (America/Halifax). On the trip (Asia/Tokyo) it is 08:10 on Sunday, December 27, 2026. What") {
		t.Errorf("clockLine from home = %q", got)
	}
	if got := clockLine(now, "", "Asia/Tokyo"); !strings.HasPrefix(got, "It is now 08:10 on Sunday, December 27, 2026 on the trip (Asia/Tokyo).") {
		t.Errorf("clockLine without a device zone = %q", got)
	}
	if got := clockLine(now, "Mars/Olympus", ""); got != "" {
		t.Errorf("clockLine with no zone = %q, want nothing", got)
	}
}

func TestDayUnderWay(t *testing.T) {
	date := func(s string) *time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	now := time.Date(2026, 12, 26, 23, 10, 0, 0, time.UTC)
	for _, tc := range []struct {
		zone, start, end string
		want             int
	}{
		{"Asia/Tokyo", "2026-12-25", "2026-12-31", 3},
		{"America/Halifax", "2026-12-25", "2026-12-31", 2},
		{"Asia/Tokyo", "2026-12-28", "2026-12-31", 0},
		{"Asia/Tokyo", "2026-12-20", "2026-12-26", 0},
		{"", "2026-12-25", "2026-12-31", 0},
	} {
		if got := dayUnderWay(now, tc.zone, "", date(tc.start), date(tc.end)); got != tc.want {
			t.Errorf("dayUnderWay(%q, %s to %s) = %d, want %d", tc.zone, tc.start, tc.end, got, tc.want)
		}
	}
}

func TestHeldDays_OnlyTheSameCallGoesThrough(t *testing.T) {
	held := &heldDays{calls: map[string]int{}}
	for i, tc := range []struct {
		tool      string
		day, call int
		want      bool
	}{
		{"move", 1, 0, true},
		{"move", 1, 0, true}, // sent together with the first
		{"move", 2, 1, true}, // the next day tried
		{"create", 1, 1, true},
		{"move", 1, 1, false},
		{"move", 2, 2, false},
	} {
		if got := held.holds(tc.tool, []int{tc.day}, tc.call); got != tc.want {
			t.Errorf("%d: %s to Day %d in call %d held = %v", i, tc.tool, tc.day, tc.call, got)
		}
	}
}

func TestDayUnderWay_IsNotOverWhileItGoesOnSomewhere(t *testing.T) {
	now := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	start, end := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		device, trip string
		want         int
	}{
		{"Europe/London", "Asia/Tokyo", 5}, // a London day of a trip with a Tokyo hotel
		{"Asia/Tokyo", "Europe/London", 5},
		{"Asia/Tokyo", "", 6},
		{"", "Asia/Tokyo", 6},
		{"", "", 0},
	} {
		if got := dayUnderWay(now, tc.device, tc.trip, &start, &end); got != tc.want {
			t.Errorf("dayUnderWay(%q, %q) = %d, want %d", tc.device, tc.trip, got, tc.want)
		}
	}
}

func TestZoneOfTrip(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	booked := func(kind, zone string, from, to int) dbgen.Booking {
		at := func(h int) pgtype.Timestamptz {
			return pgtype.Timestamptz{Time: now.Add(time.Duration(h) * time.Hour), Valid: true}
		}
		return dbgen.Booking{Type: kind, Timezone: pgtype.Text{String: zone, Valid: true}, StartTime: at(from), EndTime: at(to)}
	}
	tokyo := booked("hotel", "Asia/Tokyo", -48, 24)
	for _, tc := range []struct {
		name, own string
		bookings  []dbgen.Booking
		want      string
	}{
		{"its own", "Europe/Paris", []dbgen.Booking{tokyo}, "Europe/Paris"},
		{"the hotel stayed in, not the next", "", []dbgen.Booking{booked("hotel", "Europe/London", 5, 48), tokyo}, "Asia/Tokyo"},
		{"nothing near", "", []dbgen.Booking{booked("hotel", "Europe/London", -200, -120)}, ""},
		{"a flight from home", "", []dbgen.Booking{booked("flight", "America/Halifax", -1, 6)}, ""},
	} {
		if got := zoneOfTrip(now, tc.own, tc.bookings); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
