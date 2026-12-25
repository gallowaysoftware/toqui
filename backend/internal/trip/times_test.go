package trip

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func at(t *testing.T, text string) clock.Time {
	t.Helper()
	if text == "" {
		return clock.Time{}
	}
	c, ok := clock.Parse(text)
	if !ok {
		t.Fatalf("bad time %q", text)
	}
	return c
}

// timed gives items of the fixture local times.
func (f *planFixture) timed(times map[string]string) *planFixture {
	f.t.Helper()
	for name, text := range times {
		f.draft.byID[f.id(name)[0]].row.LocalStartTime = at(f.t, text)
	}
	return f
}

func (f *planFixture) set(pairs ...string) []ItemEdit {
	f.t.Helper()
	var changes []ItemEdit
	for i := 0; i < len(pairs); i += 2 {
		start := at(f.t, pairs[i+1])
		changes = append(changes, ItemEdit{ItemID: f.id(pairs[i])[0], Start: &start})
	}
	return changes
}

func TestEditItems_PutsAnItemWhereItsTimeFallsAndLeavesTheRest(t *testing.T) {
	for _, tc := range []struct {
		name, layout string
		have         map[string]string
		set          []string
		want         string
	}{
		{"nothing else is timed: it stays", "1: Walk Tea Shop", nil, []string{"Tea", "15:00"}, "1: Walk Tea Shop"},
		{"already between its neighbours", "1: A X Tea Y B", map[string]string{"A": "09:00", "B": "19:00"}, []string{"Tea", "15:00"}, "1: A X Tea Y B"},
		{"too early in the day: right after the last that starts before it", "1: Tea Walk Lunch Shop Dinner", map[string]string{"Lunch": "12:00", "Dinner": "19:00"}, []string{"Tea", "15:00"}, "1: Walk Lunch Tea Shop Dinner"},
		{"too late in the day: right before the first that starts after it", "1: Lunch Shop Dinner Walk Tea", map[string]string{"Lunch": "12:00", "Dinner": "19:00"}, []string{"Tea", "15:00"}, "1: Lunch Shop Tea Dinner Walk"},
		{"same time as another: it stays on its side", "1: Tea Talk", map[string]string{"Talk": "15:00"}, []string{"Tea", "15:00"}, "1: Tea Talk"},
		{"several at once, named in any order", "1: A B C", nil, []string{"A", "18:00", "B", "09:00", "C", "12:00"}, "1: B C A"},
		{"a time taken away moves nothing", "1: Dinner Tea", map[string]string{"Dinner": "19:00", "Tea": "20:00"}, []string{"Tea", ""}, "1: Dinner Tea"},
		{"unscheduled items are in no day to be ordered in", "0: A B", nil, []string{"A", "18:00", "B", "09:00"}, "0: A B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := planOf(t, 0, tc.layout).timed(tc.have)
			if err := f.draft.editItems(f.set(tc.set...)); err != nil {
				t.Fatalf("editItems: %v", err)
			}
			edit, _ := finished(f.draft)
			if got := layout(t, edit.Plan); got != tc.want {
				t.Errorf("plan = %q, want %q", got, tc.want)
			}
			if len(edit.Edited) != len(tc.set)/2 || len(edit.Moved) != 0 {
				t.Errorf("retimed %d, moved %d, want the items set and none reported moved", len(edit.Edited), len(edit.Moved))
			}
		})
	}
}

func TestEditItems_ABookedItemIsLeftAndGuidesTheOthers(t *testing.T) {
	f := planOf(t, 0, "1: Tea Dinner*")
	dinner := f.draft.byID[f.id("Dinner")[0]]
	dinner.row.StartTime = pgtype.Timestamptz{Time: time.Date(2027, 10, 18, 5, 0, 0, 0, time.UTC), Valid: true}
	dinner.row.Timezone = pgtype.Text{String: "Asia/Tokyo", Valid: true}

	if err := f.draft.editItems(f.set("Dinner", "20:00", "Tea", "15:00")); err != nil {
		t.Fatalf("editItems: %v", err)
	}
	edit, _ := finished(f.draft)
	if len(edit.Booked) != 1 || edit.Booked[0].LocalStartTime.Valid() || len(edit.Edited) != 1 {
		t.Errorf("booked = %+v, retimed = %d, want the dinner left and the tea set", edit.Booked, len(edit.Edited))
	}
	// 05:00 UTC is 14:00 in Tokyo.
	if got := layout(t, edit.Plan); got != "1: Dinner Tea" {
		t.Errorf("plan = %q, want the 15:00 tea after the 14:00 booking", got)
	}
}

func TestItemEditTimes_SetsMovesAndClears(t *testing.T) {
	for _, tc := range []struct {
		name, hadStart, hadEnd string
		start, end             string // "-" leaves it out, "" clears
		wantStart, wantEnd     string
		err                    error
	}{
		{"a first start", "", "", "15:00", "-", "15:00", "", nil},
		{"a new start takes the end along", "15:00", "16:30", "17:00", "-", "17:00", "18:30", nil},
		{"past midnight if it has to", "22:00", "23:30", "23:00", "-", "23:00", "00:30", nil},
		{"both", "15:00", "16:30", "17:00", "17:45", "17:00", "17:45", nil},
		{"the end alone", "15:00", "", "-", "01:00", "15:00", "01:00", nil},
		{"the end taken away", "15:00", "16:30", "-", "", "15:00", "", nil},
		{"the start taken away takes the end", "15:00", "16:30", "", "-", "", "", nil},
		{"an end with no start", "", "", "-", "16:00", "", "", ErrEndWithoutStart},
		{"an end that is the start", "15:00", "", "-", "15:00", "", "", ErrEndIsStart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var change ItemEdit
			if tc.start != "-" {
				c := at(t, tc.start)
				change.Start = &c
			}
			if tc.end != "-" {
				c := at(t, tc.end)
				change.End = &c
			}
			got, err := change.times(Times{Start: at(t, tc.hadStart), End: at(t, tc.hadEnd)})
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if err == nil && (got.Start.String() != tc.wantStart || got.End.String() != tc.wantEnd) {
				t.Errorf("got %s to %s, want %s to %s", got.Start, got.End, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestEditItems_ARefusedChangeNamesItsItem(t *testing.T) {
	f := planOf(t, 0, "1: Tea Dinner")
	end := at(t, "16:00")
	err := f.draft.editItems([]ItemEdit{{ItemID: f.id("Dinner")[0], End: &end}})
	var unfit *ItemEditError
	if !errors.As(err, &unfit) || unfit.Item.Title.String != "Dinner" || !errors.Is(err, ErrEndWithoutStart) {
		t.Errorf("err = %v, want an ItemEditError for Dinner", err)
	}
	if err := f.draft.editItems([]ItemEdit{{ItemID: uuid.New(), End: &end}}); !errors.Is(err, ErrItineraryItemNotFound) {
		t.Errorf("an unknown item: err = %v", err)
	}
}

func TestMove_ATimedItemLandsByItsClockWhateverPositionIsGiven(t *testing.T) {
	times := map[string]string{"Tea": "15:00", "Lunch": "12:00", "Dinner": "19:00", "Bar": "22:00"}
	f := planOf(t, 0, "1: Tea Walk | 2: Lunch Shop Dinner Bar").timed(times)
	if err := f.draft.place(f.id("Tea", "Walk"), 2, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got := layout(t, edit.Plan); got != "2: Lunch Shop Tea Dinner Bar Walk" {
		t.Errorf("no position: plan = %q", got)
	}

	f = planOf(t, 0, "1: Tea | 2: Lunch Dinner").timed(map[string]string{"Tea": "15:00", "Lunch": "12:00", "Dinner": "19:00"})
	if err := f.draft.place(f.id("Tea"), 2, 1, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ = finished(f.draft)
	if got := layout(t, edit.Plan); got != "2: Lunch Tea Dinner" || len(edit.ByClock) != 1 {
		t.Errorf("position 1: plan = %q, by the clock %q, want the tea after lunch and that said", got, titles(edit.ByClock))
	}

	f = planOf(t, 0, "1: Tea Walk | 2: Lunch Shop Dinner Bar").timed(times)
	if err := f.draft.moveDays(1, 2, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ = finished(f.draft)
	if got := layout(t, edit.Plan); got != "2: Lunch Shop Tea Dinner Bar Walk" {
		t.Errorf("a whole day: plan = %q", got)
	}
}

func TestPlace_SaysWhenTheClockKeptAnItemFromTheEndOfItsDay(t *testing.T) {
	times := map[string]string{"Tea": "15:00", "Dinner": "19:00", "Lunch": "12:00"}
	for _, tc := range []struct{ name, move, want, byClock string }{
		{"asked to the end of the day it is on", "Tea", "1: Tea Dinner | 2: Lunch", "Tea"},
		{"nobody asked where in a day it joins", "Lunch", "1: Lunch Tea Dinner", ""},
	} {
		f := planOf(t, 0, "1: Tea Dinner | 2: Lunch").timed(times).reread()
		if err := f.draft.place(f.id(tc.move), 1, 0, DisplacedStay); err != nil {
			t.Fatal(err)
		}
		edit, _ := finished(f.draft)
		if got := layout(t, edit.Plan); got != tc.want || titles(edit.ByClock) != tc.byClock {
			t.Errorf("%s: plan = %q, by the clock %q, want %q and %q", tc.name, got, titles(edit.ByClock), tc.want, tc.byClock)
		}
	}
}

func TestItemTimes_ReadsAnInstantOnlyInAKnownZone(t *testing.T) {
	noon := pgtype.Timestamptz{Time: time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC), Valid: true}
	zone := func(name string) pgtype.Text { return pgtype.Text{String: name, Valid: name != ""} }
	for _, tc := range []struct{ item, trip, want string }{
		{"Asia/Tokyo", "Europe/Lisbon", "21:00"},
		{"", "America/Mexico_City", "06:00"},
		{"", "", ""},
	} {
		got := ItemTimes(dbgen.Trip{Timezone: zone(tc.trip)}, dbgen.ItineraryItem{StartTime: noon, Timezone: zone(tc.item)})
		if got.Start.String() != tc.want || got.End.Valid() {
			t.Errorf("item zone %q, trip zone %q: %s, want %q and no end", tc.item, tc.trip, got.Start, tc.want)
		}
	}
}

func TestEditItems_ChangesOnlyWhatIsNamed(t *testing.T) {
	text := func(s string) *string { return &s }
	yen := func(n int64) *pgtype.Int8 { return &pgtype.Int8{Int64: n, Valid: true} }
	was := dbgen.ItineraryItem{
		Title: *pgText("Tea ceremony at 3pm"), Description: *pgText("Bring socks"), Type: *pgText("activity"), LocationName: *pgText("Kyoto"),
		EstimatedCostCents: *yen(500000), CostCurrency: *pgText("JPY"),
		StartTime: pgtype.Timestamptz{Time: time.Date(2027, 10, 18, 6, 0, 0, 0, time.UTC), Valid: true}, Timezone: *pgText("Asia/Tokyo"),
	}
	for name, tc := range map[string]struct {
		edit ItemEdit
		want func(*dbgen.ItineraryItem)
	}{
		"title":                       {ItemEdit{Title: text("Tea")}, func(it *dbgen.ItineraryItem) { it.Title = *pgText("Tea") }},
		"description replaced":        {ItemEdit{Description: text("Bring cash")}, func(it *dbgen.ItineraryItem) { it.Description = *pgText("Bring cash") }},
		"description taken away":      {ItemEdit{Description: text("")}, func(it *dbgen.ItineraryItem) { it.Description = pgtype.Text{} }},
		"description added to":        {ItemEdit{AddToDescription: "Bring cash"}, func(it *dbgen.ItineraryItem) { it.Description = *pgText("Bring socks\nBring cash") }},
		"place":                       {ItemEdit{Place: text("Camellia, Kyoto")}, func(it *dbgen.ItineraryItem) { it.LocationName = *pgText("Camellia, Kyoto") }},
		"type":                        {ItemEdit{Type: text("meal")}, func(it *dbgen.ItineraryItem) { it.Type = *pgText("meal") }},
		"cost keeps the currency":     {ItemEdit{Cost: yen(300000)}, func(it *dbgen.ItineraryItem) { it.EstimatedCostCents = *yen(300000) }},
		"no cost is no currency":      {ItemEdit{Cost: &pgtype.Int8{}}, func(it *dbgen.ItineraryItem) { it.EstimatedCostCents, it.CostCurrency = pgtype.Int8{}, pgtype.Text{} }},
		"a time replaces the instant": {ItemEdit{Start: &clock.Time{}}, func(it *dbgen.ItineraryItem) { it.StartTime, it.Timezone = pgtype.Timestamptz{}, pgtype.Text{} }},
	} {
		want := was
		tc.want(&want)
		got, err := tc.edit.apply(dbgen.Trip{}, was)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, err %v, want %+v", name, got, err, want)
		}
	}
	if _, err := (ItemEdit{Currency: text("USD")}).apply(dbgen.Trip{}, dbgen.ItineraryItem{}); !errors.Is(err, ErrCurrencyWithoutCost) {
		t.Errorf("a currency for no cost: err = %v", err)
	}
}

func TestEditItems_OfABookedItemOnlyWhatThePlanAdded(t *testing.T) {
	text := "Dinner"
	cost := pgtype.Int8{Int64: 900, Valid: true}
	for name, tc := range map[string]struct {
		edit   ItemEdit
		booked bool
	}{
		"title":                {ItemEdit{Title: &text}, true},
		"description":          {ItemEdit{Description: &text}, true},
		"place":                {ItemEdit{Place: &text}, true},
		"type":                 {ItemEdit{Type: &text}, true},
		"cost with a title":    {ItemEdit{Title: &text, Cost: &cost}, true},
		"cost":                 {ItemEdit{Cost: &cost}, false},
		"a note after its own": {ItemEdit{AddToDescription: "Ask for the garden"}, false},
	} {
		f := planOf(t, 0, "1: Kaiseki*")
		before := f.draft.byID[f.id("Kaiseki")[0]].row
		tc.edit.ItemID = f.id("Kaiseki")[0]
		if err := f.draft.editItems([]ItemEdit{tc.edit}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		edit, _ := finished(f.draft)
		if (len(edit.Booked) == 1) != tc.booked || (len(edit.Edited) == 1) == tc.booked {
			t.Errorf("%s: booked = %d, edited = %d", name, len(edit.Booked), len(edit.Edited))
		}
		if tc.booked && edit.Booked[0].EstimatedCostCents != before.EstimatedCostCents {
			t.Errorf("%s: a refused edit was made in part", name)
		}
	}
}

func TestEditItems_ANoteIsSkippedOnlyWhenItIsThereAsALine(t *testing.T) {
	for _, tc := range []struct{ was, note, want string }{
		{"Do not bring cash", "bring cash", "Do not bring cash\nbring cash"},
		{"Bring socks\nBring cash", "Bring cash", "Bring socks\nBring cash"},
		{"Bring cash\nBring socks", "Bring cash", "Bring cash\nBring socks"},
		{"", "Bring cash", "Bring cash"},
	} {
		got, err := ItemEdit{AddToDescription: tc.note}.apply(dbgen.Trip{}, dbgen.ItineraryItem{Description: pgtype.Text{String: tc.was, Valid: tc.was != ""}})
		if err != nil || got.Description.String != tc.want {
			t.Errorf("%q and %q gave %q, err %v, want %q", tc.was, tc.note, got.Description.String, err, tc.want)
		}
	}
}

func TestEditItems_AnItemADeletedBookingLeftKeepsItsLength(t *testing.T) {
	from := time.Date(2027, 10, 18, 6, 0, 0, 0, time.UTC)
	start := at(t, "23:00")
	for name, tc := range map[string]struct {
		length time.Duration
		zone   string
		want   string
	}{
		"in its zone":         {90 * time.Minute, "Asia/Tokyo", "00:30"},
		"in no known zone":    {90 * time.Minute, "", "00:30"},
		"longer than a clock": {30 * time.Hour, "Asia/Tokyo", ""},
	} {
		row := dbgen.ItineraryItem{
			StartTime: pgtype.Timestamptz{Time: from, Valid: true}, EndTime: pgtype.Timestamptz{Time: from.Add(tc.length), Valid: true},
			Timezone: pgtype.Text{String: tc.zone, Valid: tc.zone != ""},
		}
		got, err := ItemEdit{Start: &start}.apply(dbgen.Trip{}, row)
		if err != nil || got.LocalStartTime != start || got.LocalEndTime != at(t, tc.want) || got.EndTime.Valid {
			t.Errorf("%s: %s to %s, err %v, want an end of %q", name, got.LocalStartTime, got.LocalEndTime, err, tc.want)
		}
	}
}

func TestPlaceBeside(t *testing.T) {
	const day = "1: Coffee Market Tea Walk Dinner"
	times := map[string]string{"Coffee": "09:30", "Tea": "15:00", "Dinner": "19:00"}
	for _, tc := range []struct {
		name, layout string
		have         map[string]string
		move         []string
		anchor       string
		after        bool
		want         string
		byClock      string
	}{
		{"the market after the tea", day, times, []string{"Market"}, "Tea", true, "1: Coffee Tea Market Walk Dinner", ""},
		{"the walk before the tea", day, times, []string{"Walk"}, "Tea", false, "1: Coffee Market Walk Tea Dinner", ""},
		{"already there", day, times, []string{"Walk"}, "Tea", true, day, ""},
		{"two, in the order given", day, times, []string{"Walk", "Market"}, "Dinner", true, "1: Coffee Tea Dinner Walk Market", ""},
		{"a timed item next to an untimed one", day, times, []string{"Tea"}, "Market", false, "1: Coffee Tea Market Walk Dinner", ""},
		{"a timed item against the clock stays, and so do its neighbours", day, times, []string{"Tea"}, "Dinner", true, day, "Tea"},
		{"what goes with it still moves", day, times, []string{"Tea", "Market"}, "Dinner", true, "1: Coffee Tea Walk Dinner Market", "Tea"},
		{"a group named out of the clock's order", "1: Lunch Walk Tea Shop Dinner", map[string]string{"Lunch": "12:00", "Tea": "15:00", "Dinner": "19:00"}, []string{"Dinner", "Tea"}, "Lunch", true, "1: Lunch Tea Dinner Walk Shop", ""},
		{"a group of which one cannot go there", "1: Lunch Tea Shop Dinner", map[string]string{"Lunch": "12:00", "Tea": "15:00", "Dinner": "19:00"}, []string{"Dinner", "Shop"}, "Lunch", true, "1: Lunch Shop Tea Dinner", "Dinner"},
		{"from another day", "1: Hike | 2: Lunch Dinner", nil, []string{"Hike"}, "Dinner", false, "2: Lunch Hike Dinner", ""},
		{"from another day, against the clock", "1: Tea | 2: Lunch Walk Dinner Bar", map[string]string{"Tea": "15:00", "Lunch": "12:00", "Dinner": "19:00"}, []string{"Tea"}, "Bar", true, "2: Lunch Walk Tea Dinner Bar", "Tea"},
		{"a day stored out of order, as the app shows it", "1: Coffee Dinner Market Tea Walk", times, []string{"Market"}, "Tea", true, "1: Coffee Tea Market Dinner Walk", ""},
		{"onto a booked item", "1: A B | 2: Show*", nil, []string{"B"}, "Show", false, "1: A | 2: B Show", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := planOf(t, 0, tc.layout).timed(tc.have).reread()
			if err := f.draft.placeBeside(f.id(tc.move...), f.id(tc.anchor)[0], tc.after); err != nil {
				t.Fatalf("placeBeside: %v", err)
			}
			edit, _ := finished(f.draft)
			if got := layout(t, edit.Plan); got != tc.want || titles(edit.ByClock) != tc.byClock {
				t.Errorf("plan = %q, by the clock %q, want %q and %q", got, titles(edit.ByClock), tc.want, tc.byClock)
			}
		})
	}

	f := planOf(t, 1, "0: Idea | 1: Tea | 2: Late")
	for _, tc := range []struct {
		move, anchor string
		err          error
	}{{"Tea", "Tea", ErrAnchorMoves}, {"Tea", "Idea", ErrAnchorHasNoDay}} {
		if err := f.draft.placeBeside(f.id(tc.move), f.id(tc.anchor)[0], true); !errors.Is(err, tc.err) {
			t.Errorf("%s beside %s: err = %v, want %v", tc.move, tc.anchor, err, tc.err)
		}
	}
	if err := f.draft.placeBeside(f.id("Tea"), uuid.New(), true); !errors.Is(err, ErrItineraryItemNotFound) {
		t.Errorf("beside an unknown item: err = %v", err)
	}
	var outside *DayOutOfRangeError
	if err := f.draft.placeBeside(f.id("Tea"), f.id("Late")[0], true); !errors.As(err, &outside) {
		t.Errorf("beside an item past the end of the trip: err = %v", err)
	}
}

// Whatever is moved wherever, the day is stored as the app shows it, and what
// was not moved keeps its order.
func TestPlace_AnyMoveLeavesTheAppsOrderAndTheRestInTheirs(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	names := strings.Fields("A B C D E F G")
	for range 3000 {
		f := planOf(t, 0, "1: A B C D E | 2: F G")
		times := make(map[string]string)
		for _, name := range names {
			if rnd.IntN(2) == 0 {
				times[name] = fmt.Sprintf("%02d:00", 8+rnd.IntN(5))
			}
		}
		f.timed(times)
		for _, name := range names {
			if times[name] == "" && rnd.IntN(3) == 0 {
				hour := 8 + rnd.IntN(5)
				times[name] = fmt.Sprintf("booked %02d:00", hour)
				row := &f.draft.byID[f.id(name)[0]].row
				row.Timezone = *pgText([]string{"UTC", ""}[rnd.IntN(2)])
				row.StartTime = pgtype.Timestamptz{Time: time.Date(2027, 10, 18, hour, 0, 0, 0, time.UTC), Valid: true}
			}
		}
		f.reread()
		inOrder := func() string { return titles(draftRows(f.draft.days[1])) + " | " + titles(draftRows(f.draft.days[2])) }
		start := inOrder()
		moving := make([]string, 1+rnd.IntN(3))
		for i, at := range rnd.Perm(len(names))[:len(moving)] {
			moving[i] = names[at]
		}
		rest := func(plan string) string {
			var kept []string
			for _, word := range strings.Fields(plan) {
				if !slices.Contains(moving, word) {
					kept = append(kept, word)
				}
			}
			return strings.Join(kept, " ")
		}
		pos := rnd.IntN(6)
		if err := f.draft.place(f.id(moving...), 1, pos, DisplacedStay); err != nil {
			t.Fatal(err)
		}
		finished(f.draft)
		got := inOrder()
		for _, day := range f.draft.dayNumbers() {
			held := draftRows(f.draft.days[day])
			if a, b := titles(held), titles(InClockOrder(held)); a != b {
				t.Fatalf("%q, %v to position %d with times %v: stored %q, the app shows %q", start, moving, pos, times, a, b)
			}
		}
		if rest(start) != rest(got) {
			t.Fatalf("%q, %v to position %d with times %v gave %q: the rest changed places", start, moving, pos, times, got)
		}
	}
}

// The second flight leaves later, though at an earlier hour of its clock, so no
// place is right for a lunch between those hours: it goes where the app has it.
func TestPlace_AmongFlightsOnTwoClocksTheDayIsStoredAsTheAppShowsIt(t *testing.T) {
	f := planOf(t, 0, "1: Out* Walk Onward* | 2: Lunch").timed(map[string]string{"Lunch": "12:00"})
	for name, at := range map[string]struct {
		zone string
		hour int
	}{"Out": {"Asia/Tokyo", 5}, "Onward": {"America/New_York", 14}} {
		row := &f.draft.byID[f.id(name)[0]].row
		row.Timezone = *pgText(at.zone)
		row.StartTime = pgtype.Timestamptz{Time: time.Date(2027, 10, 18, at.hour, 0, 0, 0, time.UTC), Valid: true}
	}
	if err := f.draft.place(f.id("Lunch"), 1, 0, DisplacedStay); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		finished(f.draft)
		held := draftRows(f.draft.days[1])
		if got, want := titles(held), titles(InClockOrder(held)); got != want {
			t.Errorf("%s: stored %q, the app shows %q", when, got, want)
		}
	}
	check("lunch among the flights")
	// With the first flight gone the app has the second before the lunch.
	if err := f.reread().draft.remove(f.id("Out"), nil, nil); err != nil {
		t.Fatal(err)
	}
	check("the first flight removed")
}

func TestPlaceNewItems_ANewTimedItemPushesNothingAbout(t *testing.T) {
	f := planOf(t, 0, "1: Coffee Market Tea Breakfast").timed(map[string]string{"Coffee": "09:30", "Tea": "15:00", "Breakfast": "08:00"})
	created := f.draft.byID[f.id("Breakfast")[0]]
	d := newPlanDraft(f.draft.plan(), 0, created.row.ID)
	items, err := d.find([]uuid.UUID{created.row.ID})
	if err != nil {
		t.Fatal(err)
	}
	d.settle(items, nil)
	edit, _ := finished(d)
	if got := layout(t, edit.Plan); got != "1: Breakfast Coffee Market Tea" {
		t.Errorf("plan = %q", got)
	}
}

// reread makes the draft again from its items, as one read from the database.
func (f *planFixture) reread() *planFixture {
	f.draft = newPlanDraft(f.draft.plan(), f.draft.lastDay)
	return f
}

// lib/__tests__/tripDays.test.ts reads the same file.
func TestInClockOrder(t *testing.T) {
	raw, err := os.ReadFile("testdata/day_order.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string
		Items []struct {
			Title, Local, Zone string
			Start              *time.Time
		}
		Shown []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		var day []dbgen.ItineraryItem
		for _, it := range tc.Items {
			row := dbgen.ItineraryItem{Title: *pgText(it.Title), Timezone: *pgText(it.Zone), LocalStartTime: at(t, it.Local)}
			if it.Start != nil {
				row.StartTime = pgtype.Timestamptz{Time: *it.Start, Valid: true}
			}
			day = append(day, row)
		}
		if got, want := titles(InClockOrder(day)), strings.Join(tc.Shown, " "); got != want {
			t.Errorf("%s: order = %q, want %q", tc.Name, got, want)
		}
	}
}

func pgText(s string) *pgtype.Text { return &pgtype.Text{String: s, Valid: true} }
