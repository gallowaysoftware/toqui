package trip

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// plan builds a draft from a layout like "1: A B C | 2: D". A name ending in
// * is an item that belongs to a booking. Stored positions are 1..n.
type planFixture struct {
	t     *testing.T
	draft *planDraft
	ids   map[string]uuid.UUID
}

func planOf(t *testing.T, lastDay int, layout string) *planFixture {
	t.Helper()
	f := &planFixture{t: t, ids: make(map[string]uuid.UUID)}
	var rows []dbgen.ItineraryItem
	for _, part := range strings.Split(layout, "|") {
		day, names, _ := strings.Cut(strings.TrimSpace(part), ":")
		var dayNumber int
		if _, err := fmt.Sscan(day, &dayNumber); err != nil {
			t.Fatalf("layout %q: %v", layout, err)
		}
		for i, name := range strings.Fields(names) {
			row := dbgen.ItineraryItem{
				ID:         uuid.New(),
				DayNumber:  pgtype.Int4{Int32: int32(dayNumber), Valid: true},
				OrderInDay: pgtype.Int4{Int32: int32(i + 1), Valid: true},
			}
			if title, booked := strings.CutSuffix(name, "*"); booked {
				name = title
				row.BookingID = pgtype.UUID{Bytes: uuid.New(), Valid: true}
			}
			row.Title = pgtype.Text{String: name, Valid: true}
			f.ids[name] = row.ID
			rows = append(rows, row)
		}
	}
	f.draft = newPlanDraft(rows, lastDay)
	return f
}

func (f *planFixture) id(names ...string) []uuid.UUID {
	f.t.Helper()
	ids := make([]uuid.UUID, len(names))
	for i, name := range names {
		id, ok := f.ids[name]
		if !ok {
			f.t.Fatalf("no item %q in the fixture", name)
		}
		ids[i] = id
	}
	return ids
}

// layout writes a plan back in the fixture's notation, with each item's
// stored position checked against its place in the day.
func layout(t *testing.T, plan []dbgen.ItineraryItem) string {
	t.Helper()
	var days []int
	byDay := make(map[int][]string)
	for _, it := range plan {
		day := int(it.DayNumber.Int32)
		if !slices.Contains(days, day) {
			days = append(days, day)
		}
		byDay[day] = append(byDay[day], it.Title.String)
		if !it.OrderInDay.Valid || int(it.OrderInDay.Int32) != len(byDay[day]) {
			t.Errorf("%s is stored at position %d of day %d, want %d", it.Title.String, it.OrderInDay.Int32, day, len(byDay[day]))
		}
	}
	parts := make([]string, len(days))
	for i, day := range days {
		parts[i] = fmt.Sprintf("%d: %s", day, strings.Join(byDay[day], " "))
	}
	return strings.Join(parts, " | ")
}

// finished is finish with the plan the draft works out to, which editPlan
// reads from the database.
func finished(d *planDraft) (*PlanEdit, []dbgen.ItineraryItem) {
	edit, placed := d.finish()
	edit.Plan = d.plan()
	return edit, placed
}

func titles(items []dbgen.ItineraryItem) string {
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Title.String
	}
	return strings.Join(names, " ")
}

func movedTitles(moved []MovedItem) string {
	names := make([]string, len(moved))
	for i, m := range moved {
		names[i] = fmt.Sprintf("%s:%d>%d", m.Item.Title.String, m.FromDay, m.Item.DayNumber.Int32)
	}
	return strings.Join(names, " ")
}

func TestPlace_AppendsInTheOrderGivenAndRenumbersBothDays(t *testing.T) {
	f := planOf(t, 0, "1: A B C | 2: D E")
	if err := f.draft.place(f.id("C", "A"), 2, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, placed := finished(f.draft)

	if got, want := layout(t, edit.Plan), "1: B | 2: D E C A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "C:1>2 A:1>2"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
	if got, want := titles(placed), "B C A"; !sameSet(got, want) {
		t.Errorf("rows written = %q, want %q: the sibling left behind is renumbered, the ones not moved past are not", got, want)
	}
	if !slices.Equal(edit.Days, []int{1, 2}) {
		t.Errorf("days touched = %v, want [1 2]", edit.Days)
	}
}

func sameSet(got, want string) bool {
	a, b := strings.Fields(got), strings.Fields(want)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestPlace_AtAPositionShiftsTheRestDown(t *testing.T) {
	for _, tc := range []struct {
		name     string
		pos      int
		wantDay2 string
	}{
		{"first", 1, "2: A D E F"},
		{"in the middle", 2, "2: D A E F"},
		{"last", 4, "2: D E F A"},
		{"past the end is the end", 99, "2: D E F A"},
		{"no position is the end", 0, "2: D E F A"},
	} {
		f := planOf(t, 0, "1: A B | 2: D E F")
		if err := f.draft.place(f.id("A"), 2, tc.pos, DisplacedStay); err != nil {
			t.Fatalf("%s: place: %v", tc.name, err)
		}
		edit, _ := finished(f.draft)
		if got, want := layout(t, edit.Plan), "1: B | "+tc.wantDay2; got != want {
			t.Errorf("%s: plan = %q, want %q", tc.name, got, want)
		}
	}
}

func TestPlace_SeveralItemsAtAPositionKeepTheirOrder(t *testing.T) {
	f := planOf(t, 0, "1: A B C | 2: D E")
	if err := f.draft.place(f.id("C", "A"), 2, 2, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: B | 2: D C A E"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestPlace_WithinADayReorders(t *testing.T) {
	f := planOf(t, 0, "1: A B C")
	if err := f.draft.place(f.id("C", "B", "A"), 1, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: C B A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "C:1>1 A:1>1"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
	if got, want := titles(edit.Unchanged), "B"; got != want {
		t.Errorf("unchanged = %q, want %q: B is second before and after", got, want)
	}
}

func TestPlace_AnItemAlreadyThereIsUnchangedAndNotWritten(t *testing.T) {
	for _, pos := range []int{0, 3, 99} {
		f := planOf(t, 0, "1: A B C")
		if err := f.draft.place(f.id("C"), 1, pos, DisplacedStay); err != nil {
			t.Fatalf("place: %v", err)
		}
		edit, placed := finished(f.draft)
		if len(edit.Moved) != 0 || titles(edit.Unchanged) != "C" {
			t.Errorf("position %d: moved = %q, unchanged = %q, want C unchanged", pos, movedTitles(edit.Moved), titles(edit.Unchanged))
		}
		if len(placed) != 0 {
			t.Errorf("position %d: wrote %q, want nothing", pos, titles(placed))
		}
	}
}

func TestPlace_ADayThatWasNotInOrderIsPutInOrder(t *testing.T) {
	f := planOf(t, 0, "1: A | 2: D E F")
	for _, it := range f.draft.days[2] {
		it.row.OrderInDay = pgtype.Int4{Int32: 1, Valid: true}
	}
	if err := f.draft.place(f.id("A"), 2, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, placed := finished(f.draft)
	if got, want := layout(t, edit.Plan), "2: D E F A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(placed), "E F A"; !sameSet(got, want) {
		t.Errorf("rows written = %q, want %q", got, want)
	}
}

func TestPlace_RefusesADayTheTripDoesNotHave(t *testing.T) {
	f := planOf(t, 7, "1: A B")
	for _, day := range []int{8, 99, -1} {
		err := f.draft.place(f.id("A"), day, 0, DisplacedStay)
		var outside *DayOutOfRangeError
		if !errors.As(err, &outside) || outside.Day != day || outside.LastDay != 7 {
			t.Fatalf("day %d: err = %v, want a DayOutOfRangeError for day %d of 7", day, err, day)
		}
	}
	if err := f.draft.place(f.id("A"), 7, 0, DisplacedStay); err != nil {
		t.Errorf("the trip's last day was refused: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: B | 7: A"; got != want {
		t.Errorf("plan = %q, want %q: a refused move changes nothing", got, want)
	}
}

func TestPlace_ATripWithNoKnownLengthHasNoLastDay(t *testing.T) {
	f := planOf(t, 0, "1: A")
	if err := f.draft.place(f.id("A"), 99, 0, DisplacedStay); err != nil {
		t.Errorf("day 99 of a trip with no end date: %v", err)
	}
	if err := f.draft.place(f.id("A"), -1, 0, DisplacedStay); err == nil {
		t.Error("day -1 was accepted")
	}
}

func TestPlace_AnUnknownItemChangesNothing(t *testing.T) {
	f := planOf(t, 0, "1: A B | 2: C")
	stranger := uuid.New()
	err := f.draft.place([]uuid.UUID{f.ids["A"], stranger}, 2, 0, DisplacedStay)
	if !errors.Is(err, ErrItineraryItemNotFound) || !strings.Contains(err.Error(), stranger.String()) {
		t.Fatalf("err = %v, want ErrItineraryItemNotFound naming %s", err, stranger)
	}
	edit, placed := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: A B | 2: C"; got != want || len(placed) != 0 {
		t.Errorf("plan = %q with %d rows written, want %q untouched", got, len(placed), want)
	}
}

func TestPlace_AnItemNamedTwiceMovesOnce(t *testing.T) {
	f := planOf(t, 0, "1: A B | 2: C")
	if err := f.draft.place(f.id("A", "A"), 2, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: B | 2: C A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestPlace_FromTheUnscheduledLeavesTheRestOfThemAlone(t *testing.T) {
	f := planOf(t, 0, "0: U V | 1: A")
	if err := f.draft.place(f.id("U"), 1, 1, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, placed := finished(f.draft)
	if got, want := titles(placed), "U A"; !sameSet(got, want) {
		t.Errorf("rows written = %q, want %q", got, want)
	}
	if !slices.Equal(edit.Days, []int{0, 1}) {
		t.Errorf("days touched = %v, want [0 1]", edit.Days)
	}
	if got, want := movedTitles(edit.Moved), "U:0>1"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

// The unscheduled are stored with no day or with day 0, at whatever position
// they were given. They are not a sequence, so an arrival is the only row
// among them that is written.
func TestPlace_ToTheUnscheduledWritesOnlyTheItemPlaced(t *testing.T) {
	noDay, dayZero, a, b := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rows := []dbgen.ItineraryItem{
		{ID: noDay, OrderInDay: pgtype.Int4{Int32: 7, Valid: true}},
		{ID: dayZero, DayNumber: pgtype.Int4{Int32: 0, Valid: true}, OrderInDay: pgtype.Int4{Int32: 7, Valid: true}},
		{ID: a, DayNumber: pgtype.Int4{Int32: 1, Valid: true}, OrderInDay: pgtype.Int4{Int32: 1, Valid: true}},
		{ID: b, DayNumber: pgtype.Int4{Int32: 1, Valid: true}, OrderInDay: pgtype.Int4{Int32: 2, Valid: true}},
	}
	for _, pos := range []int{1, 2, 0} {
		d := newPlanDraft(rows, 0)
		if err := d.place([]uuid.UUID{a}, 0, pos, DisplacedStay); err != nil {
			t.Fatalf("place at %d: %v", pos, err)
		}
		edit, placed := finished(d)
		written := make(map[uuid.UUID]dbgen.ItineraryItem)
		for _, row := range placed {
			written[row.ID] = row
		}
		if _, ok := written[noDay]; ok {
			t.Errorf("position %d: the item with no day was written", pos)
		}
		if _, ok := written[dayZero]; ok {
			t.Errorf("position %d: the item on day 0 was written", pos)
		}
		if row, ok := written[a]; !ok || !row.DayNumber.Valid || row.DayNumber.Int32 != 0 {
			t.Errorf("position %d: the placed item was written as %+v, want it on day 0", pos, row.DayNumber)
		}
		if row := written[b]; row.OrderInDay.Int32 != 1 {
			t.Errorf("position %d: the item left on day 1 is at %d, want 1", pos, row.OrderInDay.Int32)
		}
		if len(placed) != 2 {
			t.Errorf("position %d: %d rows written, want 2", pos, len(placed))
		}
		if !slices.Equal(edit.Days, []int{0, 1}) {
			t.Errorf("position %d: days touched = %v, want [0 1]", pos, edit.Days)
		}
	}
}

func TestPlace_AnUnscheduledItemSentToTheUnscheduledWhereItIsWritesNothing(t *testing.T) {
	u, v := uuid.New(), uuid.New()
	d := newPlanDraft([]dbgen.ItineraryItem{{ID: u}, {ID: v}}, 0)
	if err := d.place([]uuid.UUID{u}, 0, 1, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, placed := finished(d)
	if len(placed) != 0 || len(edit.Unchanged) != 1 || len(edit.Moved) != 0 {
		t.Errorf("%d rows written, %d unchanged, %d moved, want 0, 1 and 0", len(placed), len(edit.Unchanged), len(edit.Moved))
	}
}

func TestRemove_AnUnscheduledItemTouchesTheUnscheduledAndWritesNoOtherRow(t *testing.T) {
	f := planOf(t, 0, "0: U V W | 1: A")
	if err := f.draft.remove(f.id("V"), nil, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, placed := finished(f.draft)
	if len(placed) != 0 || titles(edit.Removed) != "V" || !slices.Equal(edit.Days, []int{0}) {
		t.Errorf("%d rows written, removed %q, days %v, want 0, V and [0]", len(placed), titles(edit.Removed), edit.Days)
	}
}

func TestMoveDays_OneDayOntoAnotherGoesAfterWhatIsThere(t *testing.T) {
	f := planOf(t, 0, "2: A B | 5: C D")
	if err := f.draft.moveDays(2, 5, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "5: C D A B"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "A:2>5 B:2>5"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
	if !slices.Equal(edit.Days, []int{2, 5}) {
		t.Errorf("days touched = %v, want [2 5]: the emptied day is one of them", edit.Days)
	}
}

func TestMoveDays_ARunOfDaysKeepsItsShape(t *testing.T) {
	f := planOf(t, 0, "1: A B | 2: C | 3: D | 6: X")
	if err := f.draft.moveDays(1, 5, 3, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "5: A B | 6: X C | 7: D"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestMoveDays_SwapTradesTheTwoRuns(t *testing.T) {
	f := planOf(t, 8, "1: A B | 2: C | 4: D | 5: E | 6: F G | 8: H")
	if err := f.draft.moveDays(1, 5, 4, DisplacedSwap, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: E | 2: F G | 4: H | 5: A B | 6: C | 8: D"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if len(edit.Moved) != 8 {
		t.Errorf("moved %d items, want all 8", len(edit.Moved))
	}
}

func TestMoveDays_WithoutSwapTheDestinationKeepsWhatItHad(t *testing.T) {
	f := planOf(t, 0, "1: A | 5: E")
	if err := f.draft.moveDays(1, 5, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "5: E A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestMoveDays_NotToldWhatBecomesOfTheDestinationItAsks(t *testing.T) {
	for _, tc := range []struct {
		name, plan      string
		from, to, count int
		items           int // held at the destination; 0 when it moves
		want            string
	}{
		{"onto days with items", "1: A B | 3: C | 5: D", 5, 1, 3, 3, "1: A B | 3: C | 5: D"},
		{"onto empty days", "1: A | 5: D", 1, 6, 1, 0, "5: D | 6: A"},
		{"onto a booked item", "1: A | 5: Hotel*", 1, 5, 1, 0, "5: Hotel A"},
		{"onto a booked item and another", "1: A | 5: Hotel* D", 1, 5, 1, 1, "1: A | 5: Hotel D"},
		{"onto days that move on themselves", "3: A | 4: B", 3, 4, 2, 0, "4: A | 5: B"},
		{"onto itself and a day behind it", "3: A | 4: B | 5: C", 3, 4, 2, 1, "3: A | 4: B | 5: C"},
		{"from an empty day", "5: D", 1, 5, 1, 0, "5: D"},
	} {
		f := planOf(t, 0, tc.plan)
		err := f.draft.moveDays(tc.from, tc.to, tc.count, DisplacedAsk, JourneysBetween{})
		var held *DaysHeldError
		if errors.As(err, &held) != (tc.items > 0) || (err != nil && held == nil) {
			t.Errorf("%s: err = %v", tc.name, err)
			continue
		}
		if held != nil && (held.Day != tc.to || held.Count != tc.count || held.Items != tc.items || held.Journeys != nil) {
			t.Errorf("%s: held = %+v, want %d items", tc.name, *held, tc.items)
		}
		edit, _ := finished(f.draft)
		if got := layout(t, edit.Plan); got != tc.want {
			t.Errorf("%s: plan = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMoveDays_BookedItemsStayAndAreReported(t *testing.T) {
	f := planOf(t, 0, "1: A Flight* B | 5: Hotel* E")
	if err := f.draft.moveDays(1, 5, 1, DisplacedSwap, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: Flight E | 5: Hotel A B"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(edit.Booked), "Flight Hotel"; got != want {
		t.Errorf("booked = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "A:1>5 B:1>5 E:5>1"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

func TestMoveDays_ShiftingARunOntoItselfMovesEachDayOnce(t *testing.T) {
	f := planOf(t, 0, "3: A | 4: B | 5: C")
	if err := f.draft.moveDays(3, 4, 3, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "4: A | 5: B | 6: C"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestMoveDays_RefusesWhatItCannotDo(t *testing.T) {
	for _, tc := range []struct {
		name            string
		from, to, count int
		how             Displaced
		outsideDay      int
	}{
		{name: "destination past the end", from: 1, to: 8, count: 1, outsideDay: 8},
		{name: "run runs past the end", from: 1, to: 6, count: 3, outsideDay: 8},
		{name: "swap whose source runs past the end", from: 6, to: 1, count: 3, how: DisplacedSwap, outsideDay: 8},
		{name: "removal at a destination past the end", from: 1, to: 8, count: 1, how: DisplacedRemove, outsideDay: 8},
		{name: "no source day", from: 0, to: 2, count: 1, outsideDay: 0},
		{name: "no destination day", from: 2, to: 0, count: 1, outsideDay: 0},
		{name: "source past the end", from: 9, to: 3, count: 1, outsideDay: 9},
		{name: "source past the end, removing what is there", from: 9, to: 3, count: 1, how: DisplacedRemove, outsideDay: 9},
		{name: "source past the end, swapping", from: 9, to: 3, count: 1, how: DisplacedSwap, outsideDay: 9},
		{name: "source so far past the end that its run overflows", from: math.MaxInt, to: 1, count: 2, outsideDay: math.MaxInt},
		{name: "source run past the end", from: 6, to: 1, count: 3, outsideDay: 8},
		{name: "source run past the end, removing what is there", from: 6, to: 1, count: 3, how: DisplacedRemove, outsideDay: 8},
	} {
		f := planOf(t, 7, "1: A | 2: B | 3: C | 6: D")
		err := f.draft.moveDays(tc.from, tc.to, tc.count, tc.how, JourneysBetween{})
		var outside *DayOutOfRangeError
		if !errors.As(err, &outside) || outside.Day != tc.outsideDay || outside.LastDay != 7 {
			t.Errorf("%s: err = %v, want day %d outside a trip of 7", tc.name, err, tc.outsideDay)
		}
		edit, placed := finished(f.draft)
		if got, want := layout(t, edit.Plan), "1: A | 2: B | 3: C | 6: D"; got != want || len(placed) != 0 {
			t.Errorf("%s: plan = %q, want it untouched", tc.name, got)
		}
	}
}

// A trip cut from 8 days to 7 keeps what was on day 8. That day can still be
// emptied into the trip, and nothing can be put on it.
func TestMoveDays_ADayPastTheEndThatHoldsItemsCanBeMovedFrom(t *testing.T) {
	const plan = "5: E | 6: F | 7: G H | 8: I J*"
	for _, tc := range []struct {
		name            string
		from, to, count int
		how             Displaced
		want            string
		outsideDay      int
	}{
		{name: "onto the last day", from: 8, to: 7, count: 1, want: "5: E | 6: F | 7: G H I | 8: J"},
		{name: "in place of the last day", from: 8, to: 7, count: 1, how: DisplacedRemove, want: "5: E | 6: F | 7: I | 8: J"},
		{name: "a run that ends past the end", from: 7, to: 2, count: 2, want: "2: G H | 3: I | 5: E | 6: F | 8: J"},
		{name: "a swap with an empty day", from: 8, to: 4, count: 1, how: DisplacedSwap, want: "4: I | 5: E | 6: F | 7: G H | 8: J"},
		{name: "a swap that would send items back past the end", from: 8, to: 7, count: 1, how: DisplacedSwap, outsideDay: 8},
		{name: "a swap of runs that overlap past the end", from: 7, to: 6, count: 2, how: DisplacedSwap, outsideDay: 8},
		{name: "a run with an empty day past the end", from: 8, to: 1, count: 2, outsideDay: 9},
		{name: "onto itself from inside", from: 7, to: 8, count: 1, outsideDay: 8},
	} {
		f := planOf(t, 7, plan)
		err := f.draft.moveDays(tc.from, tc.to, tc.count, tc.how, JourneysBetween{})
		edit, placed := finished(f.draft)
		if tc.outsideDay == 0 {
			if got := layout(t, edit.Plan); err != nil || got != tc.want {
				t.Errorf("%s: plan = %q, err = %v, want %q", tc.name, got, err, tc.want)
			}
			continue
		}
		var outside *DayOutOfRangeError
		if !errors.As(err, &outside) || outside.Day != tc.outsideDay || outside.LastDay != 7 {
			t.Fatalf("%s: err = %v, want day %d outside a trip of 7", tc.name, err, tc.outsideDay)
		}
		if want := tc.how == DisplacedSwap; outside.SentBack != want {
			t.Errorf("%s: SentBack = %v, want %v", tc.name, outside.SentBack, want)
		}
		if layout(t, edit.Plan) != plan[:len(plan)-1] || len(placed) != 0 {
			t.Errorf("%s: plan = %q, want it untouched", tc.name, layout(t, edit.Plan))
		}
	}
}

// The booked item stays, so that day 8 is where the swap would send it back to
// is no reason to refuse the swap.
func TestMoveDays_ABookedItemThatASwapWouldSendPastTheEndDoesNotStopIt(t *testing.T) {
	f := planOf(t, 7, "6: F* | 7: G H | 8: I")
	if err := f.draft.moveDays(7, 6, 2, DisplacedSwap, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got := layout(t, edit.Plan); got != "6: F G H | 7: I" || titles(edit.Booked) != "F" {
		t.Errorf("plan = %q, booked = %q, want the run moved and the booked F left", got, titles(edit.Booked))
	}
}

func TestRemove_ADayPastTheEndThatHoldsItemsIsCleared(t *testing.T) {
	f := planOf(t, 7, "6: F | 7: G | 8: I J*")
	if err := f.draft.remove(nil, []int{6, 8}, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if got := layout(t, edit.Plan); got != "7: G | 8: J" || titles(edit.Booked) != "J" {
		t.Errorf("plan = %q, booked = %q, want days 6 and 8 cleared but for the booked J", got, titles(edit.Booked))
	}
}

// "Kyoto first, then Tokyo" on a trip whose halves are not the same length:
// the later part moves to the front and the earlier part closes up behind it.
func TestMoveDays_SwapOfRunsThatOverlapMovesTheRunAndClosesUpBehindIt(t *testing.T) {
	for _, tc := range []struct {
		name            string
		from, to, count int
		want            string
	}{
		{"a later run to the front", 4, 1, 5, "1: D | 2: E E2 | 3: F | 4: G | 5: H | 6: A A2 | 7: B | 8: C"},
		{"a later run to the front, the last day left alone", 4, 1, 4, "1: D | 2: E E2 | 3: F | 4: G | 5: A A2 | 6: B | 7: C | 8: H"},
		{"an earlier run to the back", 1, 4, 5, "1: F | 2: G | 3: H | 4: A A2 | 5: B | 6: C | 7: D | 8: E E2"},
		{"one day later, past its neighbour", 2, 3, 2, "1: A A2 | 2: D | 3: B | 4: C | 5: E E2 | 6: F | 7: G | 8: H"},
	} {
		f := planOf(t, 8, "1: A A2 | 2: B | 3: C | 4: D | 5: E E2 | 6: F | 7: G | 8: H")
		if err := f.draft.moveDays(tc.from, tc.to, tc.count, DisplacedSwap, JourneysBetween{}); err != nil {
			t.Fatalf("%s: moveDays: %v", tc.name, err)
		}
		edit, _ := finished(f.draft)
		if got := layout(t, edit.Plan); got != tc.want {
			t.Errorf("%s: plan = %q, want %q", tc.name, got, tc.want)
		}
		if len(edit.Plan) != 10 || len(edit.Removed) != 0 {
			t.Errorf("%s: %d items left and %d removed, want all 10 kept", tc.name, len(edit.Plan), len(edit.Removed))
		}
	}
}

func TestSwappedDays(t *testing.T) {
	for _, tc := range []struct {
		from, to, count    int
		first, last, shift int
	}{
		{1, 5, 4, 5, 8, -4},
		{5, 1, 4, 1, 4, 4},
		{2, 7, 1, 7, 7, -5},
		{4, 1, 5, 1, 3, 5},
		{4, 1, 4, 1, 3, 4},
		{1, 4, 5, 6, 8, -5},
		{2, 3, 2, 4, 4, -2},
	} {
		first, last, shift := SwappedDays(tc.from, tc.to, tc.count)
		if first != tc.first || last != tc.last || shift != tc.shift {
			t.Errorf("SwappedDays(%d, %d, %d) = days %d-%d by %+d, want days %d-%d by %+d",
				tc.from, tc.to, tc.count, first, last, shift, tc.first, tc.last, tc.shift)
		}
	}
}

func TestMoveDays_ADayPastWhatTheColumnHoldsIsRefused(t *testing.T) {
	f := planOf(t, 0, "1: A | 2: B")
	var outside *DayOutOfRangeError
	if err := f.draft.moveDays(1, 1<<31, 1, DisplacedStay, JourneysBetween{}); !errors.As(err, &outside) {
		t.Errorf("a move to day 2^31: err = %v, want a DayOutOfRangeError", err)
	}
	if err := f.draft.moveDays(1, 1<<31-1, 2, DisplacedStay, JourneysBetween{}); !errors.As(err, &outside) {
		t.Errorf("a run whose second day lands on day 2^31: err = %v, want a DayOutOfRangeError", err)
	}
	if err := f.draft.place(f.id("A"), 1<<31, 0, DisplacedStay); !errors.As(err, &outside) {
		t.Errorf("an item sent to day 2^31: err = %v, want a DayOutOfRangeError", err)
	}
	if err := f.draft.moveDays(1, 1<<31-1, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Errorf("the last day the column holds: %v", err)
	}
}

func TestMoveDays_AdjacentRunsSwap(t *testing.T) {
	f := planOf(t, 4, "1: A | 2: B | 3: C | 4: D")
	if err := f.draft.moveDays(1, 3, 2, DisplacedSwap, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: C | 2: D | 3: A | 4: B"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestMoveDays_ToTheSameDayChangesNothing(t *testing.T) {
	f := planOf(t, 0, "1: Flight* A B")
	if err := f.draft.moveDays(1, 1, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, placed := finished(f.draft)
	if len(placed) != 0 || len(edit.Moved) != 0 || layout(t, edit.Plan) != "1: Flight A B" {
		t.Errorf("plan = %q, %d rows written, want nothing changed", layout(t, edit.Plan), len(placed))
	}
	if got := titles(edit.Unchanged); got != "A B" || titles(edit.Booked) != "Flight" {
		t.Errorf("unchanged = %q, booked = %q, want each item accounted for: A B, and Flight", got, titles(edit.Booked))
	}

	for _, how := range []Displaced{DisplacedSwap, DisplacedRemove} {
		f := planOf(t, 0, "1: Flight* A B")
		if err := f.draft.moveDays(1, 1, 1, how, JourneysBetween{}); err != nil {
			t.Fatalf("moveDays %v: %v", how, err)
		}
		edit, placed := finished(f.draft)
		if len(placed) != 0 || len(edit.Removed) != 0 || layout(t, edit.Plan) != "1: Flight A B" {
			t.Errorf("%v: plan = %q, %d written, %d removed, want nothing changed", how, layout(t, edit.Plan), len(placed), len(edit.Removed))
		}
	}
}

func TestMoveDays_ACountBelowOneIsOneDay(t *testing.T) {
	for _, count := range []int{0, -5} {
		f := planOf(t, 8, "2: A B | 3: C | 5: D")
		if err := f.draft.moveDays(2, 5, count, DisplacedStay, JourneysBetween{}); err != nil {
			t.Fatalf("count %d: %v", count, err)
		}
		edit, _ := finished(f.draft)
		if got, want := layout(t, edit.Plan), "3: C | 5: D A B"; got != want {
			t.Errorf("count %d: plan = %q, want %q", count, got, want)
		}
	}
}

func TestMoveDays_AHugeCountIsOnlyTheDaysThatExist(t *testing.T) {
	f := planOf(t, 0, "1: A | 2: B")
	done := make(chan error, 1)
	go func() { done <- f.draft.moveDays(1, 10, 1<<40, DisplacedStay, JourneysBetween{}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("moveDays: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("moveDays walked every day of the count")
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "10: A | 11: B"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}

func TestMoveDays_RemoveDeletesWhatTheDestinationHeldAndNothingElse(t *testing.T) {
	f := planOf(t, 0, "5: X | 6: Hike Lunch | 7: Villa Dinner* Shop | 8: Y")
	if err := f.draft.moveDays(6, 7, 1, DisplacedRemove, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "5: X | 7: Dinner Hike Lunch | 8: Y"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(edit.Removed), "Villa Shop"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "Hike:6>7 Lunch:6>7"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
	if got, want := titles(edit.Booked), "Dinner"; got != want {
		t.Errorf("booked = %q, want %q: a booked item is not removed to make way", got, want)
	}
}

func TestMoveDays_RemoveSparesWhatIsItselfMovingOn(t *testing.T) {
	f := planOf(t, 0, "3: A | 4: B | 5: C")
	if err := f.draft.moveDays(3, 4, 2, DisplacedRemove, JourneysBetween{}); err != nil {
		t.Fatalf("moveDays: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "4: A | 5: B"; got != want {
		t.Errorf("plan = %q, want %q: B is part of the run, so it moves on rather than being removed", got, want)
	}
	if got, want := titles(edit.Removed), "C"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
}

// Carried out, either would only empty the destination: the traveler asked
// for something to be moved there.
func TestMoveDays_RemoveOrSwapWithNothingToMoveIsRefusedWhole(t *testing.T) {
	const plan = "3: Dinner* | 7: Villa Shop"
	for _, tc := range []struct {
		name   string
		from   int
		how    Displaced
		booked string
	}{
		{"remove from an empty day", 5, DisplacedRemove, ""},
		{"swap with an empty day", 5, DisplacedSwap, ""},
		{"remove from a day that holds only a booking", 3, DisplacedRemove, "Dinner"},
		{"swap with a day that holds only a booking", 3, DisplacedSwap, "Dinner"},
	} {
		f := planOf(t, 8, plan)
		err := f.draft.moveDays(tc.from, 7, 1, tc.how, JourneysBetween{})
		var empty *NothingToMoveError
		if !errors.As(err, &empty) || empty.FromDay != tc.from || empty.Count != 1 {
			t.Fatalf("%s: err = %v, want a NothingToMoveError for day %d", tc.name, err, tc.from)
		}
		if titles(empty.Booked) != tc.booked || len(empty.Plan) != 3 {
			t.Errorf("%s: booked = %q and %d items on the plan, want %q and all 3", tc.name, titles(empty.Booked), len(empty.Plan), tc.booked)
		}
		edit, placed := finished(f.draft)
		if got := layout(t, edit.Plan); got != "3: Dinner | 7: Villa Shop" || len(placed) != 0 || len(edit.Removed) != 0 {
			t.Errorf("%s: plan = %q with %d removed, want it untouched", tc.name, got, len(edit.Removed))
		}
	}

	f := planOf(t, 8, plan)
	if err := f.draft.moveDays(5, 7, 1, DisplacedStay, JourneysBetween{}); err != nil {
		t.Errorf("an empty day moved onto another: err = %v, want none: nothing is lost by it", err)
	}
}

func TestMoveDays_StayAndSwapRemoveNothing(t *testing.T) {
	for _, how := range []Displaced{DisplacedStay, DisplacedSwap} {
		f := planOf(t, 0, "6: Hike | 7: Villa Shop")
		if err := f.draft.moveDays(6, 7, 1, how, JourneysBetween{}); err != nil {
			t.Fatalf("moveDays: %v", err)
		}
		edit, _ := finished(f.draft)
		if len(edit.Removed) != 0 || len(edit.Plan) != 3 {
			t.Errorf("mode %d removed %q and left %d items, want nothing removed", how, titles(edit.Removed), len(edit.Plan))
		}
	}
}

func TestPlace_RemoveDeletesWhatTheDayHeldBesidesTheItemsPlaced(t *testing.T) {
	f := planOf(t, 0, "6: Hike Lunch | 7: Villa Dinner* Shop")
	if err := f.draft.place(f.id("Hike"), 7, 0, DisplacedRemove); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "6: Lunch | 7: Dinner Hike"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(edit.Removed), "Villa Shop"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
	if got, want := titles(edit.Booked), "Dinner"; got != want {
		t.Errorf("booked = %q, want %q", got, want)
	}
	if got, want := movedTitles(edit.Moved), "Hike:6>7"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

func TestPlace_RemoveOnTheItemsOwnDayKeepsOnlyThem(t *testing.T) {
	f := planOf(t, 0, "3: A B C")
	if err := f.draft.place(f.id("C", "A"), 3, 0, DisplacedRemove); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "3: C A"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(edit.Removed), "B"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
}

func TestPlace_NamedItemsCannotBeSwapped(t *testing.T) {
	f := planOf(t, 0, "1: A | 2: B")
	if err := f.draft.place(f.id("A"), 2, 0, DisplacedSwap); !errors.Is(err, ErrSwapNeedsDays) {
		t.Fatalf("err = %v, want ErrSwapNeedsDays", err)
	}
	edit, placed := finished(f.draft)
	if layout(t, edit.Plan) != "1: A | 2: B" || len(placed) != 0 {
		t.Errorf("plan = %q, want it untouched", layout(t, edit.Plan))
	}
}

func TestRemove_ADayKeepsTheItemsItIsToldToSpare(t *testing.T) {
	f := planOf(t, 0, "7: Villa Hike Shop Dinner*")
	if err := f.draft.remove(nil, []int{7}, f.id("Hike")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "7: Hike Dinner"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if titles(edit.Kept) != "Hike" || titles(edit.Booked) != "Dinner" || titles(edit.Removed) != "Villa Shop" {
		t.Errorf("kept = %q, booked = %q, removed = %q, want Hike, Dinner, and Villa Shop", titles(edit.Kept), titles(edit.Booked), titles(edit.Removed))
	}
}

func TestRemove_ASparedItemGoesWhenItIsNamed(t *testing.T) {
	f := planOf(t, 0, "7: Villa Hike")
	if err := f.draft.remove(f.id("Hike"), []int{7}, f.id("Hike")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if len(edit.Plan) != 0 || len(edit.Kept) != 0 || !sameSet(titles(edit.Removed), "Villa Hike") {
		t.Errorf("plan = %q, kept = %q, removed = %q, want the day empty", layout(t, edit.Plan), titles(edit.Kept), titles(edit.Removed))
	}
}

func TestRemove_AnItemToSpareOnADayNotClearedIsNotReported(t *testing.T) {
	f := planOf(t, 0, "6: Hike | 7: Villa")
	if err := f.draft.remove(nil, []int{7}, f.id("Hike")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if len(edit.Kept) != 0 || layout(t, edit.Plan) != "6: Hike" {
		t.Errorf("kept = %q, plan = %q", titles(edit.Kept), layout(t, edit.Plan))
	}
}

func TestRemove_ByIDTakesExactlyThoseAndClosesTheGap(t *testing.T) {
	f := planOf(t, 0, "1: A B C | 2: B2")
	f.draft.byID[f.ids["B2"]].row.Title.String = "B"
	if err := f.draft.remove(f.id("B"), nil, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, placed := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: A C | 2: B"; got != want {
		t.Errorf("plan = %q, want %q: the item with the same title on day 2 stays", got, want)
	}
	if len(edit.Removed) != 1 || edit.Removed[0].ID != f.ids["B"] || edit.Removed[0].DayNumber.Int32 != 1 {
		t.Errorf("removed = %+v, want the day 1 item alone, reported on day 1", edit.Removed)
	}
	if got, want := titles(placed), "C"; got != want {
		t.Errorf("rows written = %q, want %q", got, want)
	}
}

func TestRemove_ADayGoesExceptWhatIsBooked(t *testing.T) {
	f := planOf(t, 0, "6: X | 7: A Dinner* B | 8: Y")
	if err := f.draft.remove(nil, []int{7}, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "6: X | 7: Dinner | 8: Y"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
	if got, want := titles(edit.Removed), "A B"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
	if got, want := titles(edit.Booked), "Dinner"; got != want {
		t.Errorf("booked = %q, want %q", got, want)
	}
}

func TestRemove_ABookedItemGoesWhenItIsNamed(t *testing.T) {
	f := planOf(t, 0, "7: A Dinner* B")
	if err := f.draft.remove(f.id("Dinner"), []int{7}, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if len(edit.Plan) != 0 || len(edit.Booked) != 0 || !sameSet(titles(edit.Removed), "A Dinner B") {
		t.Errorf("plan = %q, removed = %q, booked = %q, want the whole day gone and nothing reported as left", layout(t, edit.Plan), titles(edit.Removed), titles(edit.Booked))
	}
	if len(edit.Removed) != 3 {
		t.Errorf("removed %d rows, want 3: the named item is not counted twice", len(edit.Removed))
	}
}

func TestRemove_ADayNamedTwiceIsClearedOnce(t *testing.T) {
	f := planOf(t, 0, "7: A Dinner* B")
	if err := f.draft.remove(nil, []int{7, 7}, f.id("B")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if got := titles(edit.Removed) + "|" + titles(edit.Booked) + "|" + titles(edit.Kept); got != "A|Dinner|B" {
		t.Errorf("removed|booked|kept = %q, want each item once: A|Dinner|B", got)
	}
}

func TestRemove_ADayTheTripDoesNotHaveRefusesTheWholeCall(t *testing.T) {
	f := planOf(t, 8, "1: A B | 7: C")
	var outside *DayOutOfRangeError
	if err := f.draft.remove(f.id("A"), []int{7, 99}, nil); !errors.As(err, &outside) || outside.Day != 99 || outside.LastDay != 8 {
		t.Errorf("err = %v, want day 99 outside a trip of 8", err)
	}
	edit, placed := finished(f.draft)
	if layout(t, edit.Plan) != "1: A B | 7: C" || len(edit.Removed) != 0 || len(placed) != 0 {
		t.Errorf("plan = %q, removed = %d, want nothing changed", layout(t, edit.Plan), len(edit.Removed))
	}

	undated := planOf(t, 0, "1: A")
	if err := undated.draft.remove(nil, []int{99}, nil); err != nil {
		t.Errorf("day 99 of a trip with no dates: err = %v, want none", err)
	}
}

func TestRemove_AnEmptyDayIsStillReportedAsTouched(t *testing.T) {
	f := planOf(t, 0, "1: A")
	if err := f.draft.remove(nil, []int{4, 4}, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	edit, _ := finished(f.draft)
	if !slices.Equal(edit.Days, []int{4}) || len(edit.Removed) != 0 {
		t.Errorf("days = %v, removed = %d, want [4] and none", edit.Days, len(edit.Removed))
	}
}

func TestRemove_RefusesWithNothingChanged(t *testing.T) {
	f := planOf(t, 0, "1: A B")
	if err := f.draft.remove([]uuid.UUID{f.ids["A"], uuid.New()}, nil, nil); !errors.Is(err, ErrItineraryItemNotFound) {
		t.Errorf("unknown id: err = %v, want ErrItineraryItemNotFound", err)
	}
	var outside *DayOutOfRangeError
	if err := f.draft.remove(f.id("A"), []int{0}, nil); !errors.As(err, &outside) {
		t.Errorf("day 0: err = %v, want a DayOutOfRangeError", err)
	}
	edit, placed := finished(f.draft)
	if layout(t, edit.Plan) != "1: A B" || len(edit.Removed) != 0 || len(placed) != 0 {
		t.Errorf("plan = %q, removed = %d, want nothing changed", layout(t, edit.Plan), len(edit.Removed))
	}
}

func TestNewPlanDraft_ItemsWithNoDayAreTheUnscheduled(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	d := newPlanDraft([]dbgen.ItineraryItem{
		{ID: a, DayNumber: pgtype.Int4{Int32: 0, Valid: true}},
		{ID: b},
	}, 0)
	if len(d.days[0]) != 2 {
		t.Fatalf("unscheduled = %d items, want both", len(d.days[0]))
	}
	if err := d.place([]uuid.UUID{b}, 3, 0, DisplacedStay); err != nil {
		t.Fatalf("place: %v", err)
	}
	edit, placed := finished(d)
	if len(placed) != 1 || placed[0].ID != b || placed[0].DayNumber.Int32 != 3 || placed[0].OrderInDay.Int32 != 1 {
		t.Errorf("rows written = %+v, want the moved item on day 3 at position 1", placed)
	}
	if len(edit.Moved) != 1 || edit.Moved[0].FromDay != 0 {
		t.Errorf("moved = %+v, want it reported as coming from the unscheduled", edit.Moved)
	}
}

func TestLastDay(t *testing.T) {
	date := func(s string) pgtype.Date {
		if s == "" {
			return pgtype.Date{}
		}
		d, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return pgtype.Date{Time: d, Valid: true}
	}
	for _, tc := range []struct {
		start, end string
		want       int
	}{
		{"2027-10-16", "2027-10-23", 8},
		{"2027-10-16", "2027-10-16", 1},
		{"2027-03-10", "2027-03-16", 7},
		{"2027-10-16", "", 0},
		{"", "2027-10-23", 0},
		{"", "", 0},
		{"2027-10-16", "2027-10-15", 0},
	} {
		if got := LastDay(dbgen.Trip{StartDate: date(tc.start), EndDate: date(tc.end)}); got != tc.want {
			t.Errorf("LastDay(%q to %q) = %d, want %d", tc.start, tc.end, got, tc.want)
		}
	}
}

func TestDayOutOfRangeError_StatesTheRange(t *testing.T) {
	if got := (&DayOutOfRangeError{Day: 99, LastDay: 7}).Error(); !strings.Contains(got, "99") || !strings.Contains(got, "1 to 7") {
		t.Errorf("message = %q, want the day and the range 1 to 7", got)
	}
	if got := (&DayOutOfRangeError{Day: -1}).Error(); strings.Contains(got, "1 to 0") {
		t.Errorf("message = %q: a trip with no known length has no range to state", got)
	}
}

// Postgres ends a deadlock by failing one of the transactions in it. For the
// caller that is the plan having changed underneath: nothing was written and
// the change can be made again.
func TestPlanWriteErr_ATransactionPostgresEndedIsThePlanChangedUnderneath(t *testing.T) {
	for code, want := range map[string]bool{"40P01": true, "40001": true, "23505": false, "57014": false} {
		err := planWriteErr("place itinerary items", fmt.Errorf("exec: %w", &pgconn.PgError{Code: code, Message: "deadlock detected"}))
		if got := errors.Is(err, ErrPlanChangedUnderneath); got != want {
			t.Errorf("SQLSTATE %s: plan changed underneath = %v, want %v (%v)", code, got, want, err)
		}
	}
	plain := errors.New("connection reset")
	if err := planWriteErr("commit tx", plain); errors.Is(err, ErrPlanChangedUnderneath) || !errors.Is(err, plain) || !strings.HasPrefix(err.Error(), "commit tx: ") {
		t.Errorf("another failure came back as %v", err)
	}
}
