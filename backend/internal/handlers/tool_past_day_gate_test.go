package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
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
		if day, others := pastDay([]byte(args), 3); day != want.day || others != want.others {
			t.Errorf("pastDay(%s) = %d, %v, want %v", args, day, others, want)
		}
	}
}

func TestClockLine(t *testing.T) {
	now := time.Date(2026, 12, 26, 23, 10, 0, 0, time.UTC)
	if got := clockLine(now, "Asia/Tokyo", "Asia/Tokyo"); !strings.HasPrefix(got, "It is now 08:10 on Sunday, December 27, 2026 where the traveler is (Asia/Tokyo). What") {
		t.Errorf("clockLine = %q", got)
	}
	if got := clockLine(now, "America/Halifax", "Asia/Tokyo"); !strings.HasPrefix(got, "It is now 19:10 on Saturday, December 26, 2026 where the traveler is (America/Halifax). On the trip (Asia/Tokyo) it is 08:10 on Sunday, December 27, 2026: ") {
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
		if got := held.holds(tc.tool, tc.day, tc.call); got != tc.want {
			t.Errorf("%d: %s to Day %d in call %d held = %v", i, tc.tool, tc.day, tc.call, got)
		}
	}
}
