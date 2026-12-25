package trip

import (
	"errors"
	"reflect"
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

func TestMove_ATimedItemLandsByItsClockUnlessAPositionIsGiven(t *testing.T) {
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
	if got := layout(t, edit.Plan); got != "2: Tea Lunch Dinner" {
		t.Errorf("position 1: plan = %q, want the position obeyed", got)
	}

	f = planOf(t, 0, "1: Tea Walk | 2: Lunch Shop Dinner Bar").timed(times)
	if err := f.draft.moveDays(1, 2, 1, DisplacedStay); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ = finished(f.draft)
	if got := layout(t, edit.Plan); got != "2: Lunch Shop Tea Dinner Bar Walk" {
		t.Errorf("a whole day: plan = %q", got)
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

func TestInClockOrder(t *testing.T) {
	item := func(title, start string) dbgen.ItineraryItem {
		return dbgen.ItineraryItem{Title: *pgText(title), LocalStartTime: at(t, start)}
	}
	flight := func(title, zone string, hour int) dbgen.ItineraryItem {
		return dbgen.ItineraryItem{Title: *pgText(title), Timezone: *pgText(zone), StartTime: pgtype.Timestamptz{Time: time.Date(2027, 10, 18, hour, 0, 0, 0, time.UTC), Valid: true}}
	}
	// The second flight leaves later, though at an earlier hour of its clock.
	day := []dbgen.ItineraryItem{item("Dinner", "19:00"), item("Walk", ""), flight("Onward", "America/New_York", 14), flight("Out", "Asia/Tokyo", 5), item("Lunch", "12:00")}
	var got []string
	for _, it := range InClockOrder(day) {
		got = append(got, it.Title.String)
	}
	if want := []string{"Lunch", "Walk", "Out", "Onward", "Dinner"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func pgText(s string) *pgtype.Text { return &pgtype.Text{String: s, Valid: true} }
