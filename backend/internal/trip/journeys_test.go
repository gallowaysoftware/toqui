package trip

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// journeyPlan is planOf with the items whose names begin with J as journeys.
func journeyPlan(t *testing.T, plan string, times map[string]string) *planFixture {
	t.Helper()
	f := planOf(t, 8, plan)
	for name, id := range f.ids {
		if strings.HasPrefix(name, "J") {
			f.draft.byID[id].row.Type = pgtype.Text{String: "transport", Valid: true}
		}
	}
	return f.timed(times)
}

func (f *planFixture) between(names string) JourneysBetween {
	if names == "none" {
		return JourneysBetween{Said: true}
	}
	return JourneysBetween{Said: true, IDs: f.id(strings.Fields(names)...)}
}

// swapped carries out a swap and stores it, so that f can be swapped again.
func (f *planFixture) swapped(from, to, count int, between JourneysBetween) (*PlanEdit, error) {
	if err := f.draft.moveDays(from, to, count, DisplacedSwap, between); err != nil {
		return nil, err
	}
	edit, _ := finished(f.draft)
	f.draft = newPlanDraft(edit.Plan, 8)
	return edit, nil
}

// The way back is the swap with from and to exchanged, told the same if it asks.
func TestSwap_TheJourneyBetweenTheTwoParts(t *testing.T) {
	for _, tc := range []struct {
		name, plan      string
		from, to, count int
		keep            string // the answer, "" when it asks nothing
		times           map[string]string
		want, between   string // between is title:day
		ends            string
		back            string // the answer on the way back
	}{
		{"first of the later part", "1: A | 4: B | 5: J C | 8: D", 5, 1, 4, "", nil, "1: C | 4: D | 5: J A | 8: B", "J:5", "", ""},
		{"the same, called the other way", "1: A | 4: B | 5: J C | 8: D", 1, 5, 4, "", nil, "1: C | 4: D | 5: J A | 8: B", "J:5", "", ""},
		{"last of the earlier part", "1: A | 4: B J | 5: C | 8: D", 5, 1, 4, "", nil, "1: C | 4: D J | 5: A | 8: B", "J:4", "", ""},
		{"parts of different lengths", "1: A | 3: B | 4: J C | 8: D", 4, 1, 5, "", nil, "1: C | 5: D | 6: J A | 8: B", "J:6", "", ""},
		{"behind a booked hotel", "3: B | 5: H* J C", 5, 3, 2, "", nil, "3: C | 5: H J B", "J:5", "", ""},
		{"by the clock", "1: E A | 5: J C", 5, 1, 4, "", map[string]string{"J": "10:00", "A": "12:00"}, "1: C | 5: J E A", "J:5", "", ""},
		{"with other journeys elsewhere", "1: A | 5: J C | 6: J2 D", 5, 1, 4, "", nil, "1: C | 2: J2 D | 5: J A", "J:5", "", ""},
		{"a full flip", "1: J-arrival A | 4: B | 5: J C | 8: D J-home", 5, 1, 4, "", nil, "1: C | 4: D J-home | 5: J J-arrival A | 8: B", "J:5", "J-arrival:5 J-home:4 closed", "J"},
		{"a day trip that closes the first part", "1: A | 2: J1 N J2 | 3: C | 4: D", 3, 1, 2, "none", nil, "1: C | 2: D | 3: A | 4: J1 N J2", "", "", ""},
		{"a day trip that opens the second", "1: A | 2: B | 3: J1 N J2 | 4: D", 3, 1, 2, "none", nil, "1: J1 N J2 | 2: D | 3: A | 4: B", "", "", ""},
		{"a day trip that comes to where they meet", "1: J1 N J2 | 2: B | 3: C | 4: D", 1, 3, 2, "", nil, "1: C | 2: D | 3: J1 N J2 | 4: B", "", "J1:3", "none"},
		{"a train and the way back from a day trip", "1: A | 2: J1 N J2 | 3: J C | 4: D", 3, 1, 2, "J", nil, "1: C | 2: D | 3: J A | 4: J1 N J2", "J:3", "", ""},
		{"an arrival", "1: A | 3: J-arrival C", 3, 1, 2, "none", nil, "1: J-arrival C | 3: A", "", "", ""},
		{"a train and a metro that evening", "1: A | 4: B | 5: J C J2 | 8: D", 5, 1, 4, "J", nil, "1: C J2 | 4: D | 5: J A | 8: B", "J:5", "", ""},
		{"a train that comes to a day with a metro", "1: A J2 | 4: B | 5: J C | 8: D", 5, 1, 4, "", nil, "1: C | 4: D | 5: J A J2 | 8: B", "J:5", "", "J"},
		{"one leg at each side", "1: A | 4: B J1 | 5: J2 C | 8: D", 5, 1, 4, "J1 J2", nil, "1: C | 4: D J2 | 5: J1 A | 8: B", "J2:4 J1:5", "", "J1 J2"},
		{"two legs that open a day", "1: A | 5: J1 J2 C | 8: D", 5, 1, 4, "J2 J1", nil, "1: C | 4: D | 5: J2 J1 A", "J2:5 J1:5", "", "J1 J2"},
		{"two legs that close a day", "1: A | 4: B J1 J2 | 8: D", 5, 1, 4, "J1 J2", nil, "4: D J2 J1 | 5: A | 8: B", "J2:4 J1:4", "", "J1 J2"},
		{"single days, a day trip", "2: J1 N J2 | 3: C D", 3, 2, 1, "", nil, "2: C D | 3: J1 N J2", "", "J1:3", ""},
		{"single days, a ride", "2: A | 3: J C", 3, 2, 1, "", nil, "2: J C | 3: A", "", "", ""},
		{"single days, an arrival", "1: J-arrival A | 2: C D", 1, 2, 1, "", nil, "1: C D | 2: J-arrival A", "", "J-arrival:2", ""},
	} {
		f := journeyPlan(t, tc.plan, tc.times)
		answered := func(from, to int, keep string) (*PlanEdit, bool, error) {
			edit, err := f.swapped(from, to, tc.count, JourneysBetween{})
			var needed *JourneyNeededError
			if !errors.As(err, &needed) {
				return edit, false, err
			}
			edit, err = f.swapped(from, to, tc.count, f.between(keep))
			return edit, true, err
		}
		edit, asked, err := answered(tc.from, tc.to, tc.keep)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if want := tc.keep != ""; asked != want {
			t.Errorf("%s: asked = %v, want %v", tc.name, asked, want)
		}
		if got := layout(t, edit.Plan); got != tc.want {
			t.Errorf("%s: the plan is %q, want %q", tc.name, got, tc.want)
		}
		var between, ends []string
		for _, k := range edit.Between {
			between = append(between, fmt.Sprintf("%s:%d", k.Title.String, k.DayNumber.Int32))
		}
		for _, j := range edit.TripEnds {
			end := fmt.Sprintf("%s:%d", j.Item.Title.String, j.Item.DayNumber.Int32)
			if j.Closed {
				end += " closed"
			}
			ends = append(ends, end)
		}
		if got := strings.Join(between, " "); got != tc.between {
			t.Errorf("%s: kept between = %q, want %q", tc.name, got, tc.between)
		}
		if got := strings.Join(ends, " "); got != tc.ends {
			t.Errorf("%s: trip ends = %q, want %q", tc.name, got, tc.ends)
		}
		if (edit.LinkDay > 0) != (len(between) > 0 && !asked) {
			t.Errorf("%s: LinkDay = %d", tc.name, edit.LinkDay)
		}

		back, asked, err := answered(tc.to, tc.from, tc.back)
		if err != nil {
			t.Errorf("%s, back: %v", tc.name, err)
			continue
		}
		if want := tc.back != ""; asked != want {
			t.Errorf("%s: the way back asked = %v, want %v", tc.name, asked, want)
		}
		if got := layout(t, back.Plan); got != strings.ReplaceAll(tc.plan, "*", "") {
			t.Errorf("%s: swapped back the plan is %q, want %q", tc.name, got, tc.plan)
		}
	}
}

// Days of sights and day trips, with or without a train between the two parts
// and an evening ride, an arrival and a way home.
func TestSwap_ThereAndBackIsThePlanAsItWas(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	asked := 0
	for range 4000 {
		days := make([][]string, 6)
		for i := range days {
			days[i] = []string{fmt.Sprintf("A%d", i), fmt.Sprintf("B%d", i)}
			if r.Intn(4) == 0 {
				days[i] = []string{fmt.Sprintf("Jout%d", i), fmt.Sprintf("N%d", i), fmt.Sprintf("Jback%d", i)}
			}
		}
		first := 2 + r.Intn(3) // days in the first part
		train := r.Intn(2) == 0
		if train {
			days[first] = append([]string{"Jtrain"}, days[first]...)
			// Without a train, a ride alone where the parts meet is taken for one.
			if i := r.Intn(2 * len(days)); i < len(days) {
				days[i] = append(days[i], "Jmetro")
			}
		}
		if r.Intn(2) == 0 {
			days[0] = append([]string{"J-arrival"}, days[0]...)
		}
		if r.Intn(2) == 0 {
			days[5] = append(days[5], "J-home")
		}
		parts := make([]string, len(days))
		for i, names := range days {
			parts[i] = fmt.Sprintf("%d: %s", i+1, strings.Join(names, " "))
		}
		plan := strings.Join(parts, " | ")
		f := journeyPlan(t, plan, nil)
		answer := JourneysBetween{Said: true}
		if train {
			answer.IDs = f.id("Jtrain")
		}
		from, to, count := first+1, 1, 6-first
		if count < first {
			from, to, count = 1, 6-first+1, first
		}
		for _, way := range [][2]int{{from, to}, {to, from}} {
			_, err := f.swapped(way[0], way[1], count, JourneysBetween{})
			var needed *JourneyNeededError
			if errors.As(err, &needed) {
				asked++
				_, err = f.swapped(way[0], way[1], count, answer)
			}
			if err != nil {
				t.Fatalf("%q: %v", plan, err)
			}
		}
		if got := layout(t, f.draft.plan()); got != plan {
			t.Fatalf("%q there and back is %q", plan, got)
		}
	}
	if asked == 0 {
		t.Error("nothing was asked")
	}
}

func TestSwap_AsksOnlyWhenItCannotTell(t *testing.T) {
	for _, tc := range []struct {
		name, plan      string
		from, to, count int
		asks            string
	}{
		{"one alone", "3: B | 5: J C", 5, 3, 2, ""},
		{"one at each side", "4: B J1 | 5: J2 C", 5, 3, 2, "J1 J2"},
		{"several that open", "3: B | 5: J2 J3 C", 5, 3, 2, "J2 J3"},
		{"the flipped plan", "3: B | 4: C J-home | 5: J J-arrival A", 5, 3, 2, "J-home J J-arrival"},
		{"an airport", "3: B | 5: J-airport C", 5, 3, 2, "J-airport"},
		{"a flight", "4: B J-Flight | 5: C", 5, 3, 2, "J-Flight"},
		{"half a word", "3: B | 5: J-homestead C", 5, 3, 2, ""},
		{"the other half", "3: B | 5: J-highland C", 5, 3, 2, ""},
		{"a local ride later that day", "3: B | 5: J C J2", 5, 3, 2, "J"},
		{"a day trip", "3: B | 4: J1 N J2 | 5: C", 5, 3, 2, "J2"},
		{"a booked ride later that day", "3: B | 5: J C J2*", 5, 3, 2, ""},
		{"single days", "4: B J1 | 5: J2 C", 5, 4, 1, ""},
		{"booked", "3: B | 5: J-flight* C", 5, 3, 2, ""},
		{"days between", "2: A | 6: J1 J2 C", 6, 2, 2, ""},
		{"nothing else on its side", "4: B | 5: J1 J2", 5, 3, 2, ""},
		{"nothing else on the other", "4: J1 J2 | 5: B", 5, 3, 2, ""},
	} {
		f := journeyPlan(t, tc.plan, nil)
		err := f.draft.moveDays(tc.from, tc.to, tc.count, DisplacedAsk, JourneysBetween{})
		var held *DaysHeldError
		if !errors.As(err, &held) {
			t.Errorf("%s: without existing: %v", tc.name, err)
			continue
		}
		var both string
		if held.Journeys != nil {
			both = titles(held.Journeys.Journeys)
		}
		if both != tc.asks {
			t.Errorf("%s: without existing it asks about %q as well, want %q", tc.name, both, tc.asks)
		}
		// An answer nobody asked for is no reason to refuse, and a wrong one
		// none to go on.
		for _, between := range []JourneysBetween{{}, {Said: true, IDs: []uuid.UUID{uuid.Nil}}} {
			f := journeyPlan(t, tc.plan, nil)
			_, err := f.swapped(tc.from, tc.to, tc.count, between)
			var needed *JourneyNeededError
			var asked string
			if errors.As(err, &needed) {
				asked = titles(needed.Journeys)
				if needed.FromDay != tc.from || needed.ToDay != tc.to || needed.Count != tc.count {
					t.Errorf("%s: asked with %+v", tc.name, needed)
				}
				if got := layout(t, f.draft.plan()); got != strings.ReplaceAll(tc.plan, "*", "") {
					t.Errorf("%s: asking left %q", tc.name, got)
				}
			} else if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			if asked != tc.asks {
				t.Errorf("%s: with %v asked about %q, want %q", tc.name, between, asked, tc.asks)
			}
		}
	}
}

func TestSwap_AJourneyWithATimeGoesAmongTheRestByTheClock(t *testing.T) {
	for _, tc := range []struct {
		plan  string
		times map[string]string
		want  string
	}{
		{"3: E A | 5: J C", map[string]string{"E": "08:00", "J": "10:00"}, "3: C | 5: E J A"},
		{"3: A | 4: B J | 5: C D", map[string]string{"C": "09:00", "J": "07:00"}, "3: C D | 4: J | 5: A | 6: B"},
		{"3: A | 4: B J | 6: C D", map[string]string{"C": "09:00", "J": "07:00"}, "4: J C D | 5: A | 6: B"},
	} {
		edit, err := journeyPlan(t, tc.plan, tc.times).swapped(5, 3, 2, JourneysBetween{})
		if err != nil {
			t.Fatal(err)
		}
		if got := layout(t, edit.Plan); got != tc.want {
			t.Errorf("%q becomes %q, want %q", tc.plan, got, tc.want)
		}
	}
}

func TestSwap_AsksAgainWhenALegIsLeftOut(t *testing.T) {
	for plan, blocker := range map[string]string{
		"3: B | 5: J1 J2 C": "J1",
		"4: B J2 J1 | 5: C": "J1",
	} {
		f := journeyPlan(t, plan, nil)
		_, err := f.swapped(5, 3, 2, f.between("J2"))
		var needed *JourneyNeededError
		if !errors.As(err, &needed) || needed.Blocker == nil || needed.Blocker.Title.String != blocker {
			t.Errorf("%q: err = %+v, want it to name %s", plan, err, blocker)
		}
	}
}

func TestMoveDays_WithoutASwapCarriesEveryJourney(t *testing.T) {
	f := journeyPlan(t, "4: B | 5: J C", nil)
	if err := f.draft.moveDays(5, 4, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatal(err)
	}
	edit, _ := finished(f.draft)
	if got := layout(t, edit.Plan); got != "4: B J C" || len(edit.Between) != 0 {
		t.Errorf("the plan is %q with %d kept", got, len(edit.Between))
	}
}
