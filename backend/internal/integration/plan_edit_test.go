//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// planEnv is an accessEnv whose trip holds the plan a layout describes, as in
// "1: Hike Lunch | 2: Museum". Titles are single words and unique unless a
// test stores a second item under one itself.
type planEnv struct {
	*accessEnv
	items map[string]dbgen.ItineraryItem
}

// newPlanEnv makes a trip of days days from 2027-10-16, or one with no dates
// when days is 0.
func newPlanEnv(t *testing.T, days int, layout string) *planEnv {
	t.Helper()
	e := &planEnv{accessEnv: newAccessEnv(t), items: make(map[string]dbgen.ItineraryItem)}
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `DELETE FROM itinerary_items WHERE trip_id = $1`, e.trip.ID); err != nil {
		t.Fatalf("empty the plan: %v", err)
	}
	if days > 0 {
		start := time.Date(2027, 10, 16, 0, 0, 0, 0, time.UTC)
		if _, err := e.pool.Exec(ctx, `UPDATE trips SET start_date = $2, end_date = $3 WHERE id = $1`,
			e.trip.ID, start, start.AddDate(0, 0, days-1)); err != nil {
			t.Fatalf("date the trip: %v", err)
		}
	}
	e.add(e.trip.ID, layout)
	return e
}

func (e *planEnv) add(tripID uuid.UUID, layout string) {
	e.t.Helper()
	for _, part := range strings.Split(layout, "|") {
		dayText, names, _ := strings.Cut(strings.TrimSpace(part), ":")
		var day int
		if _, err := fmt.Sscan(dayText, &day); err != nil {
			e.t.Fatalf("layout %q: %v", layout, err)
		}
		for i, name := range strings.Fields(names) {
			item, err := e.tripSvc.CreateItineraryItem(context.Background(), tripID, day, i+1, "activity", name, "")
			if err != nil {
				e.t.Fatalf("create %s: %v", name, err)
			}
			e.items[name] = item
		}
	}
}

func (e *planEnv) id(name string) uuid.UUID {
	e.t.Helper()
	item, ok := e.items[name]
	if !ok {
		e.t.Fatalf("no item %q in the plan", name)
	}
	return item.ID
}

func (e *planEnv) ref(name string) string {
	return e.id(name).String()[:8]
}

// bookItem ties an item to a booking, as a confirmed reservation is.
func (e *planEnv) bookItem(name string) {
	e.t.Helper()
	b := e.book(e.owner.ID, "BK"+name)
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET booking_id = $2 WHERE id = $1`, e.id(name), b.ID); err != nil {
		e.t.Fatalf("book %s: %v", name, err)
	}
}

// stored reads the trip's plan from the database in the layout notation. An
// item whose stored position is not its place in the day is written with it,
// as in "Lunch@1", so a day left with a gap or a tie does not read as tidy.
func (e *planEnv) stored() string {
	e.t.Helper()
	return e.storedOn(e.trip.ID)
}

func (e *planEnv) storedOn(tripID uuid.UUID) string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT COALESCE(day_number, 0), COALESCE(order_in_day, 0), title FROM itinerary_items
		 WHERE trip_id = $1 ORDER BY 1, 2, created_at, id`, tripID)
	if err != nil {
		e.t.Fatalf("read the plan: %v", err)
	}
	defer rows.Close()
	var parts []string
	current, place := -1, 0
	for rows.Next() {
		var day, pos int
		var title string
		if err := rows.Scan(&day, &pos, &title); err != nil {
			e.t.Fatalf("scan: %v", err)
		}
		if day != current {
			parts = append(parts, fmt.Sprintf("%d:", day))
			current, place = day, 0
		}
		place++
		if pos != place {
			title = fmt.Sprintf("%s@%d", title, pos)
		}
		parts[len(parts)-1] += " " + title
	}
	if err := rows.Err(); err != nil {
		e.t.Fatalf("read the plan: %v", err)
	}
	return strings.Join(parts, " | ")
}

func (e *planEnv) wantStored(what, want string) {
	e.t.Helper()
	if got := e.stored(); got != want {
		e.t.Errorf("%s: the stored plan is %q, want %q", what, got, want)
	}
}

// onWrite has Postgres run body in place of the named write to one item, for
// as long as the test lasts. "RETURN NULL;" skips the row, which is what a
// plan edit's write finds when another writer has taken the row away.
func (e *planEnv) onWrite(op string, itemID uuid.UUID, body string) {
	e.t.Helper()
	e.trigger("TRIGGER", "BEFORE", "", op, itemID, body)
}

// onCommit runs body when a transaction that made the named write commits.
func (e *planEnv) onCommit(op string, itemID uuid.UUID, body string) {
	e.t.Helper()
	e.trigger("CONSTRAINT TRIGGER", "AFTER", "DEFERRABLE INITIALLY DEFERRED", op, itemID, body)
}

func (e *planEnv) trigger(kind, when, timing, op string, itemID uuid.UUID, body string) {
	e.t.Helper()
	ctx := context.Background()
	name := "plan_edit_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	for _, ddl := range []string{
		fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN %s END $$`, name, body),
		fmt.Sprintf(`CREATE %s %s %s %s ON itinerary_items %s FOR EACH ROW WHEN (OLD.id = '%s') EXECUTE FUNCTION %s()`, kind, name, when, op, timing, itemID, name),
	} {
		if _, err := e.pool.Exec(ctx, ddl); err != nil {
			e.t.Fatalf("install a trigger: %v", err)
		}
	}
	e.t.Cleanup(func() {
		for _, ddl := range []string{`DROP TRIGGER IF EXISTS ` + name + ` ON itinerary_items`, `DROP FUNCTION IF EXISTS ` + name + `()`} {
			if _, err := e.pool.Exec(ctx, ddl); err != nil {
				e.t.Errorf("remove a trigger: %v", err)
			}
		}
	})
}

// hookedProvider runs before once, ahead of the model's first step: after
// the turn's tools are built and before any of them runs.
type hookedProvider struct {
	*recordingAIProvider
	before func()
	once   sync.Once
}

func (p *hookedProvider) ChatStream(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	p.once.Do(p.before)
	return p.recordingAIProvider.ChatStream(ctx, req)
}

func TestPlanEdit_AMoveShiftsTheDayItJoinsAndClosesTheDayItLeaves(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch Onsen | 2: Museum Dinner")
	ctx := context.Background()

	edit, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Lunch")}, 2, 1, trip.DisplacedStay)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	e.wantStored("a move to the top of another day", "1: Hike Onsen | 2: Lunch Museum Dinner")
	if len(edit.Moved) != 1 || edit.Moved[0].FromDay != 1 || edit.Moved[0].Item.DayNumber.Int32 != 2 || edit.Moved[0].Item.OrderInDay.Int32 != 1 {
		t.Errorf("moved = %+v, want Lunch from day 1 to day 2 at position 1", edit.Moved)
	}

	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Dinner"), e.id("Lunch")}, 1, 0, trip.DisplacedStay); err != nil {
		t.Fatalf("move two: %v", err)
	}
	e.wantStored("two items sent with no position", "1: Hike Onsen Dinner Lunch | 2: Museum")

	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Lunch")}, 1, 2, trip.DisplacedStay); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	e.wantStored("a move within a day", "1: Hike Lunch Onsen Dinner | 2: Museum")

	edit, err = e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Dinner")}, 1, 0, trip.DisplacedStay)
	if err != nil {
		t.Fatalf("move to where it is: %v", err)
	}
	if len(edit.Moved) != 0 || len(edit.Unchanged) != 1 || edit.Unchanged[0].ID != e.id("Dinner") {
		t.Errorf("an item sent to where it is: moved = %+v, unchanged = %+v, want it unchanged", edit.Moved, edit.Unchanged)
	}
	e.wantStored("a move to where it is", "1: Hike Lunch Onsen Dinner | 2: Museum")
}

func TestPlanEdit_ADayThatHadTiedPositionsIsLeftInOrder(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike | 2: Museum Dinner Bar")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE itinerary_items SET order_in_day = 1 WHERE trip_id = $1`, e.trip.ID); err != nil {
		t.Fatalf("tie the positions: %v", err)
	}

	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike")}, 2, 0, trip.DisplacedStay); err != nil {
		t.Fatalf("move: %v", err)
	}
	stored := e.stored()
	if strings.Contains(stored, "@") || !strings.HasSuffix(stored, " Hike") || !strings.HasPrefix(stored, "2: ") {
		t.Errorf("the stored plan is %q, want day 2 numbered 1 to 4 with Hike last", stored)
	}
}

func TestPlanEdit_ADatedTripHasALastDayAndAnUndatedOneDoesNot(t *testing.T) {
	ctx := context.Background()
	dated := newPlanEnv(t, 3, "1: Hike Lunch | 3: Museum")

	for _, day := range []int{4, 99, -1} {
		_, err := dated.tripSvc.MoveItineraryItems(ctx, dated.owner.ID, dated.trip.ID, []uuid.UUID{dated.id("Hike")}, day, 0, trip.DisplacedStay)
		var outside *trip.DayOutOfRangeError
		if !errors.As(err, &outside) || outside.Day != day || outside.LastDay != 3 {
			t.Errorf("a move to day %d of a 3-day trip: err = %v, want day %d outside days 1 to 3", day, err, day)
		}
	}
	if _, err := dated.tripSvc.MoveItineraryDays(ctx, dated.owner.ID, dated.trip.ID, 1, 4, 1, trip.DisplacedStay, trip.JourneysBetween{}); err == nil {
		t.Error("a day moved past the trip's end was accepted")
	}
	if _, err := dated.tripSvc.MoveItineraryDays(ctx, dated.owner.ID, dated.trip.ID, 1, 3, 2, trip.DisplacedStay, trip.JourneysBetween{}); err == nil {
		t.Error("a run of days that ends past the trip's end was accepted")
	}
	dated.wantStored("refused moves", "1: Hike Lunch | 3: Museum")

	if _, err := dated.tripSvc.MoveItineraryItems(ctx, dated.owner.ID, dated.trip.ID, []uuid.UUID{dated.id("Hike")}, 3, 0, trip.DisplacedStay); err != nil {
		t.Errorf("a move to the trip's last day: %v", err)
	}
	dated.wantStored("a move to the last day", "1: Lunch | 3: Museum Hike")

	undated := newPlanEnv(t, 0, "1: Hike Lunch")
	if _, err := undated.tripSvc.MoveItineraryItems(ctx, undated.owner.ID, undated.trip.ID, []uuid.UUID{undated.id("Hike")}, 99, 0, trip.DisplacedStay); err != nil {
		t.Errorf("day 99 of a trip with no dates: %v", err)
	}
	undated.wantStored("a far day of an undated trip", "1: Lunch | 99: Hike")
}

func TestPlanEdit_OnlyTheOwnerAndEditorsChangeThePlan(t *testing.T) {
	const plan = "1: Hike Lunch | 2: Museum"
	e := newPlanEnv(t, 0, plan)
	ctx := context.Background()

	changes := map[string]func(userID uuid.UUID) error{
		"move items": func(userID uuid.UUID) error {
			_, err := e.tripSvc.MoveItineraryItems(ctx, userID, e.trip.ID, []uuid.UUID{e.id("Hike")}, 2, 0, trip.DisplacedStay)
			return err
		},
		"move one item": func(userID uuid.UUID) error {
			_, err := e.tripSvc.MoveItineraryItem(ctx, userID, e.trip.ID, e.id("Hike"), 2, 1)
			return err
		},
		"move days": func(userID uuid.UUID) error {
			_, err := e.tripSvc.MoveItineraryDays(ctx, userID, e.trip.ID, 1, 2, 1, trip.DisplacedSwap, trip.JourneysBetween{})
			return err
		},
		"remove items": func(userID uuid.UUID) error {
			_, err := e.tripSvc.RemoveItineraryItems(ctx, userID, e.trip.ID, []uuid.UUID{e.id("Hike")}, nil, nil)
			return err
		},
		"edit an item": func(userID uuid.UUID) error {
			start := clock.Of(15 * 60)
			_, err := e.tripSvc.EditItineraryItems(ctx, userID, e.trip.ID, []trip.ItemEdit{{ItemID: e.id("Hike"), Start: &start}})
			return err
		},
		"clear a day": func(userID uuid.UUID) error {
			_, err := e.tripSvc.RemoveItineraryItems(ctx, userID, e.trip.ID, nil, []int{1}, nil)
			return err
		},
	}
	// AcceptInvite is what sets a collaborator's user id, so the row of an
	// invitee who never accepted names nobody. This one does: it is the row
	// only the accepted_at check keeps out.
	pending := e.person("pending")
	if _, err := e.pool.Exec(ctx, `INSERT INTO trip_collaborators (trip_id, user_id, email, role, invited_by) VALUES ($1, $2, $3, 'editor', $4)`,
		e.trip.ID, pending.ID, pending.Email, e.owner.ID); err != nil {
		t.Fatalf("invite the pending editor: %v", err)
	}
	for who, user := range map[string]dbgen.User{
		"a viewer": e.viewer, "an invitee who never accepted": e.invited, "a stranger": e.stranger,
		"an editor whose invitation is not accepted": pending,
	} {
		for what, change := range changes {
			if err := change(user.ID); !errors.Is(err, trip.ErrNotOwnerOrEditor) {
				t.Errorf("%s by %s: err = %v, want ErrNotOwnerOrEditor", what, who, err)
			}
		}
	}
	e.wantStored("after refused changes", plan)

	if err := changes["move days"](e.editor.ID); err != nil {
		t.Errorf("move days by an editor: %v", err)
	}
	e.wantStored("an editor's swap", "1: Museum | 2: Hike Lunch")
	if err := changes["remove items"](e.owner.ID); err != nil {
		t.Errorf("remove by the owner: %v", err)
	}
	e.wantStored("the owner's removal", "1: Museum | 2: Lunch")
	if err := changes["clear a day"](e.editor.ID); err != nil {
		t.Errorf("clear a day by an editor: %v", err)
	}
	e.wantStored("an editor's clearing of day 1", "2: Lunch")

	e.remove(e.editor)
	if err := changes["clear a day"](e.editor.ID); !errors.Is(err, trip.ErrNotOwnerOrEditor) {
		t.Errorf("clear a day by a removed editor: err = %v, want ErrNotOwnerOrEditor", err)
	}
	e.wantStored("a removed editor's change", "2: Lunch")
}

func TestPlanEdit_AnItemOfAnotherTripIsNotFoundAndStaysPut(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch")
	ctx := context.Background()
	other, err := e.tripSvc.Create(ctx, e.stranger.ID, "Naples", "", nil, nil)
	if err != nil {
		t.Fatalf("create the other trip: %v", err)
	}
	e.add(other.ID, "1: Pizza Espresso")

	if _, err := e.tripSvc.RemoveItineraryItems(ctx, e.editor.ID, e.trip.ID, []uuid.UUID{e.id("Hike"), e.id("Pizza")}, nil, nil); !errors.Is(err, trip.ErrItineraryItemNotFound) {
		t.Errorf("an editor's removal naming another trip's item: err = %v, want ErrItineraryItemNotFound", err)
	}
	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike"), e.id("Pizza")}, 2, 0, trip.DisplacedStay); !errors.Is(err, trip.ErrItineraryItemNotFound) {
		t.Errorf("a move naming another trip's item: err = %v, want ErrItineraryItemNotFound", err)
	}
	if _, err := e.tripSvc.MoveItineraryItem(ctx, e.owner.ID, e.trip.ID, e.id("Pizza"), 2, 1); !errors.Is(err, trip.ErrItineraryItemNotFound) {
		t.Errorf("a single move of another trip's item: err = %v, want ErrItineraryItemNotFound", err)
	}
	if _, err := e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Pizza")}, nil, nil); !errors.Is(err, trip.ErrItineraryItemNotFound) {
		t.Errorf("a removal of another trip's item: err = %v, want ErrItineraryItemNotFound", err)
	}
	if _, err := e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{uuid.New()}, []int{1}, nil); !errors.Is(err, trip.ErrItineraryItemNotFound) {
		t.Errorf("a removal naming an unknown item: err = %v, want ErrItineraryItemNotFound", err)
	}
	e.wantStored("this trip", "1: Hike Lunch")
	if got := e.storedOn(other.ID); got != "1: Pizza Espresso" {
		t.Errorf("the other trip's plan is %q, want it untouched", got)
	}
}

// The service only ever hands the two statements ids it read from the trip it
// locked. This holds them to that trip without it.
func TestPlanEdit_TheWriteStatementsReachOnlyTheTripTheyAreGiven(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch")
	ctx := context.Background()
	other, err := e.tripSvc.Create(ctx, e.stranger.ID, "Naples", "", nil, nil)
	if err != nil {
		t.Fatalf("create the other trip: %v", err)
	}
	e.add(other.ID, "1: Pizza Espresso")

	n, err := e.queries.PlaceItineraryItems(ctx, dbgen.PlaceItineraryItemsParams{
		TripID: e.trip.ID, Ids: []uuid.UUID{e.id("Pizza")}, DayNumbers: []int32{3}, Orders: []int32{1},
	})
	if err != nil || n != 0 {
		t.Errorf("placing another trip's item: %d rows, err %v, want 0 and none", n, err)
	}
	n, err = e.queries.RemoveItineraryItems(ctx, dbgen.RemoveItineraryItemsParams{TripID: e.trip.ID, Ids: []uuid.UUID{e.id("Espresso")}})
	if err != nil || n != 0 {
		t.Errorf("removing another trip's item: %d rows, err %v, want 0 and none", n, err)
	}
	if got := e.storedOn(other.ID); got != "1: Pizza Espresso" {
		t.Errorf("the other trip's plan is %q, want it untouched", got)
	}
}

func TestPlanEdit_WholeDayChangesLeaveBookedItemsAndNamingOneDoesNot(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Flight Lunch | 2: Museum")
	ctx := context.Background()
	e.bookItem("Flight")

	edit, err := e.tripSvc.MoveItineraryDays(ctx, e.owner.ID, e.trip.ID, 1, 2, 1, trip.DisplacedStay, trip.JourneysBetween{})
	if err != nil {
		t.Fatalf("move day 1: %v", err)
	}
	e.wantStored("day 1 moved", "1: Flight | 2: Museum Hike Lunch")
	if len(edit.Booked) != 1 || edit.Booked[0].ID != e.id("Flight") {
		t.Errorf("booked = %+v, want the flight reported as left in place", edit.Booked)
	}

	var empty *trip.NothingToMoveError
	if _, err := e.tripSvc.MoveItineraryDays(ctx, e.owner.ID, e.trip.ID, 1, 2, 1, trip.DisplacedSwap, trip.JourneysBetween{}); !errors.As(err, &empty) {
		t.Fatalf("a swap from a day that holds only a booking: err = %v, want a NothingToMoveError", err)
	}
	if _, err := e.tripSvc.MoveItineraryDays(ctx, e.owner.ID, e.trip.ID, 1, 2, 1, trip.DisplacedRemove, trip.JourneysBetween{}); !errors.As(err, &empty) {
		t.Fatalf("a removal by a day that holds only a booking: err = %v, want a NothingToMoveError", err)
	}
	e.wantStored("after the refused swap and removal", "1: Flight | 2: Museum Hike Lunch")
	if _, err := e.tripSvc.MoveItineraryDays(ctx, e.owner.ID, e.trip.ID, 2, 1, 1, trip.DisplacedSwap, trip.JourneysBetween{}); err != nil {
		t.Fatalf("swap days 2 and 1: %v", err)
	}
	e.wantStored("days swapped", "1: Flight Museum Hike Lunch")

	edit, err = e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, nil, []int{1}, nil)
	if err != nil {
		t.Fatalf("clear day 1: %v", err)
	}
	e.wantStored("day 1 cleared", "1: Flight")
	if len(edit.Removed) != 3 || len(edit.Booked) != 1 || edit.Booked[0].ID != e.id("Flight") {
		t.Errorf("removed %d and left %d, want 3 removed and the flight left", len(edit.Removed), len(edit.Booked))
	}

	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Flight")}, 3, 0, trip.DisplacedStay); err != nil {
		t.Fatalf("move the flight by id: %v", err)
	}
	e.wantStored("the flight moved by id", "3: Flight")

	edit, err = e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Flight")}, nil, nil)
	if err != nil {
		t.Fatalf("remove the flight by id: %v", err)
	}
	if len(edit.Removed) != 1 || len(edit.Booked) != 0 {
		t.Errorf("removed %d and left %d, want the flight removed", len(edit.Removed), len(edit.Booked))
	}
	e.wantStored("the flight removed by id", "")
	if n := e.count(`SELECT count(*) FROM bookings WHERE trip_id = $1`, e.trip.ID); n != 1 {
		t.Errorf("the trip has %d bookings after its item was removed, want the 1 it had", n)
	}
}

func TestPlanEdit_SwappingTheTwoHalvesOfATrip(t *testing.T) {
	e := newPlanEnv(t, 8, "1: A1 A2 A3 | 2: B1 B2 | 3: C1 | 4: D1 D2 | 5: E1 E2 | 6: F1 | 7: G1 G2 G3 | 8: H1")
	edit, err := e.tripSvc.MoveItineraryDays(context.Background(), e.editor.ID, e.trip.ID, 1, 5, 4, trip.DisplacedSwap, trip.JourneysBetween{})
	if err != nil {
		t.Fatalf("swap: %v", err)
	}
	e.wantStored("days 1-4 swapped with 5-8", "1: E1 E2 | 2: F1 | 3: G1 G2 G3 | 4: H1 | 5: A1 A2 A3 | 6: B1 B2 | 7: C1 | 8: D1 D2")
	if len(edit.Moved) != 15 || len(edit.Plan) != 15 {
		t.Errorf("moved %d of %d items, want all 15", len(edit.Moved), len(edit.Plan))
	}
	if n := e.count(`SELECT count(*) FROM itinerary_items WHERE trip_id = $1`, e.trip.ID); n != 15 {
		t.Errorf("the plan has %d items after a swap, want the 15 it had", n)
	}
}

func TestPlanEdit_AMoveThatRemovesWhatWasThereDeletesOnlyThat(t *testing.T) {
	e := newPlanEnv(t, 8, "5: Inari | 6: Hike Lunch | 7: Villa Dinner Shop | 8: Market")
	ctx := context.Background()
	e.bookItem("Dinner")

	edit, err := e.tripSvc.MoveItineraryDays(ctx, e.editor.ID, e.trip.ID, 6, 7, 1, trip.DisplacedRemove, trip.JourneysBetween{})
	if err != nil {
		t.Fatalf("move day 6 onto day 7: %v", err)
	}
	e.wantStored("a day moved onto another, replacing it", "5: Inari | 7: Dinner Hike Lunch | 8: Market")
	if len(edit.Removed) != 2 || len(edit.Moved) != 2 || len(edit.Booked) != 1 || edit.Booked[0].ID != e.id("Dinner") {
		t.Errorf("removed %d, moved %d, left %d, want 2, 2 and the booked dinner", len(edit.Removed), len(edit.Moved), len(edit.Booked))
	}

	edit, err = e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike")}, 8, 0, trip.DisplacedRemove)
	if err != nil {
		t.Fatalf("move the hike onto day 8: %v", err)
	}
	e.wantStored("an item moved onto a day, replacing it", "5: Inari | 7: Dinner Lunch | 8: Hike")
	if len(edit.Removed) != 1 || edit.Removed[0].ID != e.id("Market") {
		t.Errorf("removed = %+v, want the market alone", edit.Removed)
	}

	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Lunch")}, 9, 0, trip.DisplacedRemove); err == nil {
		t.Error("a move past the trip's end was accepted")
	}
	if _, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Lunch")}, 8, 0, trip.DisplacedSwap); !errors.Is(err, trip.ErrSwapNeedsDays) {
		t.Errorf("a swap of a named item: err = %v, want ErrSwapNeedsDays", err)
	}
	if _, err := e.tripSvc.MoveItineraryDays(ctx, e.viewer.ID, e.trip.ID, 7, 8, 1, trip.DisplacedRemove, trip.JourneysBetween{}); !errors.Is(err, trip.ErrNotOwnerOrEditor) {
		t.Errorf("a viewer's replacing move: err = %v, want ErrNotOwnerOrEditor", err)
	}
	e.wantStored("after the refused moves", "5: Inari | 7: Dinner Lunch | 8: Hike")
}

func TestPlanEdit_ClearingADayKeepsTheItemsItIsToldToSpare(t *testing.T) {
	e := newPlanEnv(t, 0, "7: Villa Hike Shop")
	edit, err := e.tripSvc.RemoveItineraryItems(context.Background(), e.owner.ID, e.trip.ID, nil, []int{7}, []uuid.UUID{e.id("Hike")})
	if err != nil {
		t.Fatalf("clear day 7: %v", err)
	}
	e.wantStored("day 7 cleared around the hike", "7: Hike")
	if len(edit.Kept) != 1 || edit.Kept[0].ID != e.id("Hike") || len(edit.Removed) != 2 {
		t.Errorf("kept = %+v, removed %d, want the hike kept and 2 removed", edit.Kept, len(edit.Removed))
	}
}

func (e *planEnv) reorderRPC(userID uuid.UUID, tripID, itemID uuid.UUID, day, pos int32) (*toquiv1.ItineraryItem, error) {
	h := handlers.NewTripHandler(e.tripSvc, nil, nil, e.queries)
	resp, err := h.ReorderItineraryItem(auth.ContextWithUserID(context.Background(), userID), connect.NewRequest(&toquiv1.ReorderItineraryItemRequest{
		TripId: tripID.String(), ItemId: itemID.String(), TargetDay: day, TargetPosition: pos,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.Item, nil
}

func TestReorderItineraryItemRPC_ShiftsSiblingsAndChecksTheDay(t *testing.T) {
	e := newPlanEnv(t, 3, "1: Hike Lunch Onsen | 2: Museum Dinner")

	item, err := e.reorderRPC(e.editor.ID, e.trip.ID, e.id("Onsen"), 2, 2)
	if err != nil {
		t.Fatalf("reorder: %v", err)
	}
	if item.Id != e.id("Onsen").String() || item.OrderInDay != 2 {
		t.Errorf("the RPC answered %+v, want the onsen at position 2", item)
	}
	e.wantStored("a move into the middle of a day", "1: Hike Lunch | 2: Museum Onsen Dinner")

	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Dinner"), 1, 0); err != nil {
		t.Fatalf("reorder with no position: %v", err)
	}
	e.wantStored("a move with no position goes first", "1: Dinner Hike Lunch | 2: Museum Onsen")

	item, err = e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Lunch"), 1, 99)
	if err != nil || item.OrderInDay != 3 {
		t.Errorf("a position past the end: item = %+v, err = %v, want the last position, 3", item, err)
	}

	_, err = e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Hike"), 4, 1)
	msg := wantDenied(t, "a day after the trip ends", err, connect.CodeInvalidArgument)
	if !strings.Contains(msg, "target_day") || !strings.Contains(msg, "days 1 to 3") {
		t.Errorf("a day after the trip ends answered %q, want the valid range", msg)
	}

	_, err = e.reorderRPC(e.owner.ID, e.trip.ID, uuid.New(), 2, 1)
	msg = wantDenied(t, "an unknown item", err, connect.CodeNotFound)
	if strings.Contains(msg, "no rows") || !strings.Contains(msg, "itinerary item not found") {
		t.Errorf("an unknown item answered %q", msg)
	}

	other, err := e.tripSvc.Create(context.Background(), e.owner.ID, "Naples", "", nil, nil)
	if err != nil {
		t.Fatalf("create the other trip: %v", err)
	}
	e.add(other.ID, "1: Pizza")
	_, err = e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Pizza"), 2, 1)
	wantDenied(t, "an item of the owner's other trip", err, connect.CodeNotFound)
	if got := e.storedOn(other.ID); got != "1: Pizza" {
		t.Errorf("the other trip's plan is %q, want it untouched", got)
	}

	_, err = e.reorderRPC(e.viewer.ID, e.trip.ID, e.id("Hike"), 2, 1)
	wantDenied(t, "a viewer", err, connect.CodePermissionDenied)

	e.wantStored("after the refused calls", "1: Dinner Hike Lunch | 2: Museum Onsen")
}

// Items with no day are stored with no day number or with 0, at whatever
// position they were given. Sending one item there, or taking one away,
// writes no other row of theirs.
func TestReorderItineraryItemRPC_LeavesTheOtherUnscheduledItemsAsTheyAre(t *testing.T) {
	e := newPlanEnv(t, 3, "0: Souvenirs Laundry Postcards | 1: Hike Lunch")
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE itinerary_items SET day_number = NULL, order_in_day = 7 WHERE id = $1`, e.id("Souvenirs")); err != nil {
		t.Fatalf("unset a day: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE itinerary_items SET day_number = 0, order_in_day = 7 WHERE id = $1`, e.id("Laundry")); err != nil {
		t.Fatalf("set a position: %v", err)
	}
	others := func(what string) {
		t.Helper()
		var noDay bool
		var souvenirs, laundry int
		if err := e.pool.QueryRow(ctx, `SELECT day_number IS NULL, order_in_day FROM itinerary_items WHERE id = $1`, e.id("Souvenirs")).Scan(&noDay, &souvenirs); err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := e.pool.QueryRow(ctx, `SELECT order_in_day FROM itinerary_items WHERE id = $1 AND day_number = 0`, e.id("Laundry")).Scan(&laundry); err != nil {
			t.Fatalf("read: %v", err)
		}
		if !noDay || souvenirs != 7 || laundry != 7 {
			t.Errorf("%s: the other unscheduled items were rewritten: no day %v, positions %d and %d, want true, 7 and 7", what, noDay, souvenirs, laundry)
		}
	}

	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Hike"), 0, 1); err != nil {
		t.Fatalf("unschedule: %v", err)
	}
	others("after an item is unscheduled")
	if day := e.dayOf(e.id("Hike")); day != 0 {
		t.Errorf("the hike is on day %d, want it unscheduled", day)
	}
	if got := e.storedOnDay(1); got != "Lunch" {
		t.Errorf("day 1 is %q, want the lunch alone at position 1", got)
	}

	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Postcards"), 1, 1); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	others("after an unscheduled item is given a day")
	if got := e.storedOnDay(1); got != "Postcards Lunch" {
		t.Errorf("day 1 is %q, want Postcards Lunch", got)
	}

	if _, err := e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike")}, nil, nil); err != nil {
		t.Fatalf("remove: %v", err)
	}
	others("after an unscheduled item is removed")
}

// storedOnDay is one day's titles in stored order, with a position that is
// not the item's place in the day written after it.
func (e *planEnv) storedOnDay(day int) string {
	e.t.Helper()
	for _, part := range strings.Split(e.stored(), " | ") {
		if rest, ok := strings.CutPrefix(part, fmt.Sprintf("%d: ", day)); ok {
			return rest
		}
	}
	return ""
}

func TestReorderItineraryItemRPC_AWriteThatLostARowAnswersAborted(t *testing.T) {
	e := newPlanEnv(t, 3, "1: Hike Lunch | 2: Museum")
	e.onWrite("UPDATE", e.id("Lunch"), "RETURN NULL;")

	_, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Hike"), 2, 1)

	wantDenied(t, "a move whose write missed a row", err, connect.CodeAborted)
	e.wantStored("after the aborted move", "1: Hike Lunch | 2: Museum")
}

// Two edits to one trip each read a day, work out its new order and write it.
// Interleaved, they leave ties and gaps, or wait on each other's rows until
// Postgres ends one. The lock on the trip's row makes them take turns.
func TestPlanEdit_EditsToOneTripTakeTurns(t *testing.T) {
	e := newPlanEnv(t, 0, "1: A B C D | 2: E F G H | 3: I J K L | 4: M N O P")
	names := strings.Fields("A B C D E F G H I J K L M N O P")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := make(map[string]int)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewSource(int64(g)))
			for range 40 {
				var err error
				switch r.Intn(3) {
				case 0:
					_, err = e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id(names[r.Intn(16)]), e.id(names[r.Intn(16)])}, 1+r.Intn(5), r.Intn(4), trip.DisplacedStay)
				case 1:
					_, err = e.tripSvc.MoveItineraryDays(ctx, e.editor.ID, e.trip.ID, 1+r.Intn(5), 1+r.Intn(5), 1+r.Intn(2), trip.Displaced(r.Intn(2)), trip.JourneysBetween{Said: true})
				case 2:
					_, err = e.tripSvc.MoveItineraryItem(ctx, e.owner.ID, e.trip.ID, e.id(names[r.Intn(16)]), 1+r.Intn(5), r.Intn(4))
				}
				var empty *trip.NothingToMoveError
				if err != nil && !errors.As(err, &empty) {
					mu.Lock()
					failures[err.Error()]++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	if len(failures) != 0 {
		t.Errorf("edits that took turns would all have gone through: %v", failures)
	}
	stored := e.stored()
	if strings.Contains(stored, "@") {
		t.Errorf("a day was left with a gap or a tie: %s", stored)
	}
	if n := e.count(`SELECT count(*) FROM itinerary_items WHERE trip_id = $1`, e.trip.ID); n != 16 {
		t.Errorf("%d items stored, want the 16 there were", n)
	}
}

// A removal from the trip holds the lock a plan edit waits for, so an edit
// that was already asked for is refused once the removal is through.
func TestPlanEdit_AnEditorRemovedWhileItWaitsChangesNothing(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike | 2: Lunch")
	whileHeld(t, &TestEnv{Pool: e.pool}, e.trip.ID, `WITH held AS (SELECT id FROM trips WHERE id = $1 FOR NO KEY UPDATE)
		DELETE FROM trip_collaborators c USING held WHERE c.trip_id = held.id`, func() error {
		_, err := e.tripSvc.MoveItineraryItem(context.Background(), e.editor.ID, e.trip.ID, e.id("Hike"), 2, 1)
		if !errors.Is(err, trip.ErrNotOwnerOrEditor) {
			return fmt.Errorf("a removed editor's move: %w, want ErrNotOwnerOrEditor", err)
		}
		return nil
	}, func() {})
	e.wantStored("after the removal", "1: Hike | 2: Lunch")
}

// The chat's plan edits and what a booking does to its trip work on the same
// rows under the same lock: each finds the other's days and positions, and
// leaves every day numbered 1..n.
func TestPlanEdit_OnATripThatFollowsItsBookings(t *testing.T) {
	e := newPlanEnv(t, 0, "3: Hike Lunch | 4: Museum")
	env := &TestEnv{Pool: e.pool}
	// Unscheduled items are no sequence, and a planned one's 0 is only its place.
	e.add(e.trip.ID, "0: Idea | 9: Late Early")
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET order_in_day = CASE title WHEN 'Idea' THEN 7 WHEN 'Late' THEN 0 ELSE 1 END,
		start_time = CASE title WHEN 'Late' THEN '2027-03-21T20:00:00Z'::timestamptz WHEN 'Early' THEN '2027-03-21T10:00:00Z' END
		WHERE trip_id = $1 AND title IN ('Idea', 'Late', 'Early')`, e.trip.ID); err != nil {
		t.Fatalf("place items: %v", err)
	}
	book := func(parsedJSON string) {
		t.Helper()
		pasteBooking(t, env, e.owner.ID, e.trip.ID, parsedJSON)
	}
	activity := func(title, start string) string {
		return fmt.Sprintf(`{"type":"activity","confirmation_code":%q,"provider":"Marina","title":%q,"start_time":%q,"timezone":"America/Cancun"}`,
			"C-"+title, title, start)
	}
	cruise := activity("Cruise", "2027-03-15T22:00:00")

	book(stay("RS", "Resort", "2027-03-13", "2027-03-21"))
	book(cruise)
	wantTripDates(t, env, e.trip.ID, "2027-03-13", "2027-03-21")
	e.wantStored("two bookings on an undated plan", "0: Idea@7 | 1: Resort | 3: Cruise Hike Lunch | 4: Museum | 9: Late Early")

	items, err := e.tripSvc.GetItinerary(context.Background(), e.trip.ID)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	for _, it := range items {
		e.items[it.Title.String] = it
	}
	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_hike", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":4,"position":1}`, e.ref("Hike"))),
		planToolTurn("call_cruise", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":2}`, e.ref("Cruise"))),
		textTurn("The cruise is booked for day 3."),
	}}, e.owner.ID, planning, "Move the hike to day 4 and the cruise to day 2.")
	e.wantStored("what is booked stays at first", "0: Idea@7 | 1: Resort | 3: Cruise Lunch | 4: Hike Museum | 9: Late Early")
	if got := e.planResult("call_hike").PlanNow; len(got) != 2 || got[1].Day != 4 || !strings.Contains(got[1].Date, "Mar 16 2027") || len(got[1].Items) != 2 {
		t.Errorf("plan_now = %+v, want days 3 and 4 as stored, day 4 on Mar 16", got)
	}
	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_cruise_1", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":2}`, e.ref("Cruise"))),
		planToolTurn("call_cruise_2", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":2}`, e.ref("Cruise"))),
		textTurn("Moved."),
	}}, e.owner.ID, planning, "Move the cruise to day 2, I have changed the booking.")
	moved := "0: Idea@7 | 1: Resort | 2: Cruise | 3: Lunch | 4: Hike Museum | 9: Late Early"
	e.wantStored("the chat's moves", moved)

	book(cruise)
	e.wantStored("the cruise sent again, unchanged", moved)

	book(activity("Show", "2027-03-16T20:00:00"))
	book(activity("Market", "2027-03-16T09:00:00"))
	book(activity("Gala", "2027-03-16T22:30:00"))
	e.wantStored("three bookings onto a planned day, in no order", "0: Idea@7 | 1: Resort | 2: Cruise | 3: Lunch | 4: Market Show Gala Hike Museum | 9: Late Early")

	moveBooked := func(title string, day, pos int) {
		t.Helper()
		var id uuid.UUID
		if err := e.pool.QueryRow(context.Background(), `SELECT id FROM itinerary_items WHERE trip_id = $1 AND title = $2`, e.trip.ID, title).Scan(&id); err != nil {
			t.Fatalf("find %s: %v", title, err)
		}
		if _, err := e.tripSvc.MoveItineraryItems(context.Background(), e.owner.ID, e.trip.ID, []uuid.UUID{id}, day, pos, trip.DisplacedStay); err != nil {
			t.Fatalf("move %s: %v", title, err)
		}
	}
	// Not before the market, which opens earlier.
	moveBooked("Show", 4, 1)
	moveBooked("Gala", 4, 5)
	// As an item from before the two columns were.
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET booking_part = NULL, booking_date = NULL WHERE trip_id = $1 AND title = 'Gala'`, e.trip.ID); err != nil {
		t.Fatalf("forget the gala's part: %v", err)
	}

	// The start moves two days earlier and the plan's numbers with it, so a
	// day that keeps its date keeps its order. The cruise goes back to its own.
	book(stay("MO", "Motel", "2027-03-11", "2027-03-13"))
	wantTripDates(t, env, e.trip.ID, "2027-03-11", "2027-03-21")
	e.wantStored("a booking before the trip", "0: Idea@7 | 1: Motel | 3: Resort | 5: Cruise Lunch | 6: Market Show Hike Museum Gala | 11: Late Early")

	// Moved by a person the plan keeps its numbers, and bookings join other days.
	start := time.Date(2027, 3, 12, 0, 0, 0, 0, time.UTC)
	if _, err := e.tripSvc.Update(context.Background(), e.owner.ID, e.trip.ID, "", "", "", &start, nil, nil, "", "", "", ""); err != nil {
		t.Fatalf("move the start: %v", err)
	}
	e.wantStored("a start moved by hand", "0: Idea@7 | 1: Motel | 2: Resort | 4: Cruise | 5: Market Show Gala Lunch | 6: Hike Museum | 11: Late Early")

	book(activity("Show", "2027-03-15T09:00:00"))
	e.wantStored("a corrected date", "0: Idea@7 | 1: Motel | 2: Resort | 4: Show Cruise | 5: Market Gala Lunch | 6: Hike Museum | 11: Late Early")
	moveBooked("Market", 6, 3)
	book(activity("Market", "2027-03-17T09:00:00"))
	e.wantStored("a date corrected to the day the item was moved to", "0: Idea@7 | 1: Motel | 2: Resort | 4: Show Cruise | 5: Gala Lunch | 6: Hike Museum Market | 11: Late Early")
}

// Position 0 is where a booked item is made, and where many still are. A mail
// about one booking must not take the others for new.
func TestPlanEdit_ABookingWriteLeavesTheOtherItemsAsTheyAreShown(t *testing.T) {
	e := newPlanEnv(t, 0, "4: E C Tour D B | 8: Boat Pass")
	env := &TestEnv{Pool: e.pool}
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, e.trip.ID); err != nil {
			t.Fatal(err)
		}
	}
	book := func(title, start string) {
		t.Helper()
		pasteBooking(t, env, e.owner.ID, e.trip.ID, fmt.Sprintf(`{"type":"activity","confirmation_code":%q,"provider":"Marina","title":%q,"start_time":%q,"timezone":"America/Cancun"}`, "C-"+title, title, start))
	}
	book("Cruise", "2027-03-13T10:00:00")
	for _, name := range []string{"Tour", "Boat", "Pass"} {
		e.bookItem(name)
	}
	// Without a time those bookings say nothing of the trip's dates.
	exec(`UPDATE bookings SET start_time = NULL WHERE trip_id = $1 AND confirmation_code LIKE 'BK%'`)
	exec(`UPDATE itinerary_items SET order_in_day = CASE title WHEN 'B' THEN 4 WHEN 'E' THEN NULL WHEN 'Boat' THEN 1 ELSE 0 END,
		local_start_time = CASE title WHEN 'D' THEN '14:00'::time WHEN 'B' THEN '15:00'::time END,
		start_time = CASE title WHEN 'Boat' THEN '2027-03-20T15:00:00Z'::timestamptz END WHERE trip_id = $1 AND day_number > 1`)
	day := func(number int32) (shown string, stored []pgtype.Int4) {
		t.Helper()
		items, err := e.tripSvc.GetItinerary(ctx, e.trip.ID)
		if err != nil {
			t.Fatal(err)
		}
		items = slices.DeleteFunc(items, func(it dbgen.ItineraryItem) bool { return it.DayNumber.Int32 != number })
		var names []string
		for _, it := range trip.InClockOrder(items) {
			names = append(names, it.Title.String)
			stored = append(stored, it.OrderInDay)
		}
		return strings.Join(names, " "), stored
	}
	want := func(what string, number int32, order string) {
		t.Helper()
		if got, _ := day(number); got != order {
			t.Errorf("%s: day %d is shown as %q, want %q", what, number, got, order)
		}
	}
	shown, stored := day(4)

	book("Cruise", "2027-03-13T10:00:00")
	if got, now := day(4); got != shown || !slices.Equal(now, stored) {
		t.Errorf("a mail that changes no item: %q at %v, was %q at %v", got, now, shown, stored)
	}
	book("Show", "2027-03-14T20:00:00")
	want("a booking on another day", 4, shown)

	// The plan's numbers move with the start, and the show joins day 5.
	exec(`UPDATE itinerary_items SET booking_date = '2027-03-16' WHERE trip_id = $1 AND title = 'Show'`)
	book("Cruise", "2027-03-12T10:00:00")
	withShow := strings.Replace(shown, "B", "B Show", 1)
	want("a start moved by a booking", 5, withShow)
	want("a start moved by a booking", 9, "Pass Boat")

	// The plan keeps its numbers, and what is booked keeps its date.
	start := time.Date(2027, 3, 11, 0, 0, 0, 0, time.UTC)
	if _, err := e.tripSvc.Update(ctx, e.owner.ID, e.trip.ID, "", "", "", &start, nil, nil, "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	rest := strings.Join(slices.DeleteFunc(strings.Fields(shown), func(name string) bool { return name == "Tour" }), " ")
	want("a start moved by hand", 5, rest)
	want("a start moved by hand", 10, "Pass Boat")

	book("Dive", "2027-03-15T14:30:00")
	want("a booking on that day", 5, strings.Replace(rest, "D", "D Dive", 1))
	book("Dive", "2027-03-15T13:00:00")
	want("that booking at another time", 5, strings.Replace(rest, "D", "Dive D", 1))
	deleteBooking(t, env, e.owner.ID, bookingID(t, env, e.trip.ID, "C-Dive"))
	want("that booking deleted", 5, rest)
	if _, left := day(5); slices.ContainsFunc(left, func(at pgtype.Int4) bool { return at.Int32 > int32(len(left)) }) {
		t.Errorf("that booking deleted: day 5 is stored at %v, want 1 to %d", left, len(left))
	}
}

// A write that reaches fewer rows than the change worked out means the plan
// is not the one that was read. Nothing of the change is kept: not the rows
// already removed, not the rows already renumbered.
func TestPlanEdit_AWriteThatMissesARowUndoesTheWholeChange(t *testing.T) {
	const plan = "6: Hike Lunch | 7: Villa Shop"
	ctx := context.Background()
	for name, tc := range map[string]struct {
		op, item string
		change   func(e *planEnv) error
	}{
		"a removal that misses a row": {"DELETE", "Villa", func(e *planEnv) error {
			_, err := e.tripSvc.RemoveItineraryItems(ctx, e.owner.ID, e.trip.ID, nil, []int{7}, nil)
			return err
		}},
		"a move that removed rows and then misses one": {"UPDATE", "Lunch", func(e *planEnv) error {
			_, err := e.tripSvc.MoveItineraryDays(ctx, e.owner.ID, e.trip.ID, 6, 7, 1, trip.DisplacedRemove, trip.JourneysBetween{})
			return err
		}},
		"a reorder that misses a row": {"UPDATE", "Hike", func(e *planEnv) error {
			_, err := e.tripSvc.MoveItineraryItems(ctx, e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Lunch"), e.id("Hike")}, 6, 1, trip.DisplacedStay)
			return err
		}},
	} {
		e := newPlanEnv(t, 8, plan)
		e.onWrite(tc.op, e.id(tc.item), "RETURN NULL;")
		if err := tc.change(e); !errors.Is(err, trip.ErrPlanChangedUnderneath) {
			t.Errorf("%s: err = %v, want ErrPlanChangedUnderneath", name, err)
		}
		e.wantStored(name, plan)
	}
}

// Postgres ends a deadlock at any statement of the transaction, the commit
// included, and the caller is told to ask again whichever it was.
func TestPlanEdit_ADeadlockAtAnyWriteIsThePlanChangedUnderneath(t *testing.T) {
	const plan = "6: Hike Lunch | 7: Villa Shop"
	const deadlock = "RAISE EXCEPTION 'deadlock detected' USING ERRCODE = '40P01';"
	for name, install := range map[string]func(e *planEnv){
		"the removal": func(e *planEnv) { e.onWrite("DELETE", e.id("Villa"), deadlock) },
		"the move":    func(e *planEnv) { e.onWrite("UPDATE", e.id("Hike"), deadlock) },
		"the commit":  func(e *planEnv) { e.onCommit("UPDATE", e.id("Hike"), deadlock) },
	} {
		e := newPlanEnv(t, 8, plan)
		install(e)
		_, err := e.tripSvc.MoveItineraryDays(context.Background(), e.owner.ID, e.trip.ID, 6, 7, 1, trip.DisplacedRemove, trip.JourneysBetween{})
		if !errors.Is(err, trip.ErrPlanChangedUnderneath) {
			t.Errorf("%s: err = %v, want ErrPlanChangedUnderneath", name, err)
		}
		e.wantStored(name, plan)
	}
}

// What a change reports is read from the database after its write, so it is
// the plan as stored even where the stored row is not the row that was sent.
func TestPlanEdit_ReportsThePlanAsItIsStoredAfterTheWrite(t *testing.T) {
	e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa")
	e.onWrite("UPDATE", e.id("Hike"), "NEW.title := 'Hike, as stored'; RETURN NEW;")

	edit, err := e.tripSvc.MoveItineraryItems(context.Background(), e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike")}, 7, 1, trip.DisplacedStay)
	if err != nil {
		t.Fatalf("move: %v", err)
	}

	var plan []string
	for _, it := range edit.Plan {
		plan = append(plan, fmt.Sprintf("%d.%d %s", it.DayNumber.Int32, it.OrderInDay.Int32, it.Title.String))
	}
	if got, want := strings.Join(plan, " | "), "6.1 Lunch | 7.1 Hike, as stored | 7.2 Villa"; got != want {
		t.Errorf("the plan reported is %q, want %q", got, want)
	}
	if len(edit.Moved) != 1 || edit.Moved[0].Item.Title.String != "Hike, as stored" || edit.Moved[0].FromDay != 6 {
		t.Errorf("moved = %+v, want the hike as stored, from day 6", edit.Moved)
	}
}

func TestPlanEdit_NamedItemsMoveToADayFromOneUp(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch")
	for _, day := range []int{0, -1} {
		_, err := e.tripSvc.MoveItineraryItems(context.Background(), e.owner.ID, e.trip.ID, []uuid.UUID{e.id("Hike")}, day, 0, trip.DisplacedStay)
		var outside *trip.DayOutOfRangeError
		if !errors.As(err, &outside) || outside.Day != day {
			t.Errorf("day %d: err = %v, want a DayOutOfRangeError", day, err)
		}
	}
	e.wantStored("after the refused moves", "1: Hike Lunch")
}

func planToolTurn(id, name, args string) []ai.Event {
	return []ai.Event{
		{Type: ai.EventToolCall, Tool: &ai.ToolCall{ID: id, Name: name, Arguments: args}},
		{Type: ai.EventDone, StopReason: "tool_use"},
	}
}

type storedPlanDay struct {
	Day         int      `json:"day"`
	Unscheduled bool     `json:"unscheduled"`
	Date        string   `json:"date"`
	Items       []string `json:"items"`
}

type storedPlanResult struct {
	Error        string              `json:"error"`
	Message      string              `json:"message"`
	MovedCount   int                 `json:"moved_count"`
	RemovedCount int                 `json:"removed_count"`
	Created      int                 `json:"newly_created_count"`
	Moved        []map[string]any    `json:"moved"`
	Removed      []map[string]string `json:"removed"`
	LeftInPlace  []map[string]any    `json:"left_in_place"`
	Items        []map[string]any    `json:"items"`
	Outside      []string            `json:"outside_trip_items"`
	NotFound     []string            `json:"not_found"`
	PlanNow      []storedPlanDay     `json:"plan_now"`
	raw          string
}

// planResult is what a tool call answered, as the session stored it for the
// model's next step.
func (e *planEnv) planResult(callID string) storedPlanResult {
	e.t.Helper()
	var column string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT tool_results::text FROM chat_messages WHERE tool_results::text LIKE '%' || $1 || '%'`, callID).Scan(&column); err != nil {
		e.t.Fatalf("load the result of %s: %v", callID, err)
	}
	var results []chatstore.StoredToolResult
	if err := json.Unmarshal([]byte(column), &results); err != nil {
		e.t.Fatalf("decode tool results: %v", err)
	}
	for _, r := range results {
		if r.ToolCallID != callID {
			continue
		}
		out := storedPlanResult{raw: r.Content}
		if err := json.Unmarshal([]byte(r.Content), &out); err != nil {
			e.t.Fatalf("decode the result of %s: %v: %s", callID, err, r.Content)
		}
		return out
	}
	e.t.Fatalf("no result for %s in %s", callID, column)
	return storedPlanResult{}
}

func (e *planEnv) say(provider ai.Provider, userID uuid.UUID, mode toquiv1.ChatMode, content string) string {
	e.t.Helper()
	reply, err := e.send(e.chatClient(provider), userID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: content, Mode: mode})
	if err != nil {
		e.t.Fatalf("send: %v", err)
	}
	return reply
}

const planning = toquiv1.ChatMode_CHAT_MODE_PLANNING

// The X-02 turn: "delete everything on the last day". The old tool matched
// titles anywhere on the trip, so the onsen on day 2 went with day 3's.
func TestChat_ClearingADayLeavesTheSameTitleOnAnotherDay(t *testing.T) {
	e := newPlanEnv(t, 3, "1: Hike | 2: Onsen Lunch | 3: Market Garden")
	twin, err := e.tripSvc.CreateItineraryItem(context.Background(), e.trip.ID, 3, 3, "activity", "Onsen", "")
	if err != nil {
		t.Fatalf("create the second onsen: %v", err)
	}
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_clear", "delete_itinerary_items", `{"days":[3]}`),
		textTurn("Day 3 is clear."),
	}}

	e.say(provider, e.editor.ID, planning, "Delete everything on the last day.")

	e.wantStored("day 3 cleared", "1: Hike | 2: Onsen Lunch")
	got := e.planResult("call_clear")
	if got.RemovedCount != 3 || len(got.Removed) != 3 {
		t.Fatalf("the result is %s, want three items removed", got.raw)
	}
	want := map[string]string{"ref": twin.ID.String()[:8], "title": "Onsen", "day": "Day 3"}
	if fmt.Sprint(got.Removed[2]) != fmt.Sprint(want) {
		t.Errorf("removed[2] = %v, want %v", got.Removed[2], want)
	}
	if len(got.PlanNow) != 1 || got.PlanNow[0].Day != 3 || got.PlanNow[0].Date != "Mon Oct 18 2027" || len(got.PlanNow[0].Items) != 0 {
		t.Errorf("plan_now = %+v, want day 3, Mon Oct 18 2027, empty", got.PlanNow)
	}
	if !strings.Contains(got.Message, `replaces what the "Existing itinerary" list in your instructions shows`) {
		t.Errorf("the result does not say plan_now replaces the listing: %s", got.Message)
	}
}

func TestChat_DeletingByRefTakesOneOfTwoItemsWithTheSameTitle(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Onsen Lunch")
	twin, err := e.tripSvc.CreateItineraryItem(context.Background(), e.trip.ID, 2, 1, "activity", "Onsen", "")
	if err != nil {
		t.Fatalf("create the second onsen: %v", err)
	}
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_cut", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Onsen"))),
		planToolTurn("call_title", "delete_itinerary_items", `{"items":["Onsen"]}`),
		textTurn("Day 1 is down to two things."),
	}}

	e.say(provider, e.owner.ID, planning, "Cut the onsen from day 1.")

	e.wantStored("one onsen cut", "1: Hike Lunch | 2: Onsen")
	got := e.planResult("call_cut")
	if got.RemovedCount != 1 || got.Removed[0]["ref"] != e.ref("Onsen") || got.Removed[0]["day"] != "Day 1" {
		t.Errorf("the result is %s, want the day 1 onsen removed", got.raw)
	}
	wantNow := []string{"[" + e.ref("Hike") + "] Hike", "[" + e.ref("Lunch") + "] Lunch"}
	if len(got.PlanNow) != 1 || fmt.Sprint(got.PlanNow[0].Items) != fmt.Sprint(wantNow) {
		t.Errorf("plan_now = %+v, want day 1 as %v", got.PlanNow, wantNow)
	}

	byTitle := e.planResult("call_title")
	if byTitle.Error != "no_such_item" || !strings.Contains(byTitle.Message, "NOTHING WAS REMOVED") {
		t.Errorf("a title sent as a ref answered %s, want it refused", byTitle.raw)
	}
	wantWhole := "[" + twin.ID.String()[:8] + "] Onsen"
	if len(byTitle.PlanNow) != 2 || len(byTitle.PlanNow[1].Items) != 1 || byTitle.PlanNow[1].Items[0] != wantWhole {
		t.Errorf("a refused delete's plan_now = %+v, want the whole plan with refs to choose from", byTitle.PlanNow)
	}
}

func TestChat_SwappingDaysMovesEveryItemInOneCall(t *testing.T) {
	e := newPlanEnv(t, 4, "1: Shibuya Ramen | 2: Asakusa | 3: Kinkaku Tea | 4: Fushimi")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_flip", "move_itinerary_items", `{"from_day":1,"to_day":3,"day_count":2,"existing":"swap"}`),
		planToolTurn("call_past", "move_itinerary_items", `{"from_day":1,"to_day":4,"day_count":2}`),
		textTurn("Kyoto is first now."),
	}}

	e.say(provider, e.editor.ID, planning, "Actually Kyoto first, then Tokyo. Flip it.")

	e.wantStored("the halves flipped", "1: Kinkaku Tea | 2: Fushimi | 3: Shibuya Ramen | 4: Asakusa")
	got := e.planResult("call_flip")
	if got.MovedCount != 6 || len(got.Moved) != 6 {
		t.Fatalf("the result is %s, want six items moved", got.raw)
	}
	first := got.Moved[0]
	if first["ref"] != e.ref("Shibuya") || first["from"] != "Day 1" || first["to"] != "Day 3" || first["position"] != float64(1) {
		t.Errorf("moved[0] = %v, want Shibuya from Day 1 to Day 3 at position 1", first)
	}
	if len(got.PlanNow) != 4 || fmt.Sprint(got.PlanNow[0].Items) != fmt.Sprint([]string{"[" + e.ref("Kinkaku") + "] Kinkaku", "[" + e.ref("Tea") + "] Tea"}) {
		t.Errorf("plan_now = %+v, want all four days with Kinkaku and Tea on day 1", got.PlanNow)
	}

	past := e.planResult("call_past")
	if past.Error != "day_outside_trip" || !strings.Contains(past.Message, "NOTHING WAS MOVED") || !strings.Contains(past.Message, "days 1 to 4") {
		t.Errorf("a run moved past the trip's end answered %s", past.raw)
	}
}

func TestChat_AnItemForADayAfterTheTripEndsIsNotCreated(t *testing.T) {
	e := newPlanEnv(t, 3, "3: Market")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_late", "create_itinerary_items", `{"items":[{"day_number":4,"type":"activity","title":"Airport"}]}`),
		planToolTurn("call_mixed", "create_itinerary_items", `{"items":[{"day_number":3,"type":"activity","title":"Pack"},{"day_number":9,"type":"activity","title":"Souvenirs"}]}`),
		textTurn("Packing is on day 3."),
	}}

	e.say(provider, e.editor.ID, planning, "Put pack, souvenirs, airport on the last day.")

	e.wantStored("after the creates", "3: Market Pack")
	late := e.planResult("call_late")
	if late.Error != "day_outside_trip" || late.Created != 0 || !strings.Contains(late.Message, "NOTHING WAS ADDED") || !strings.Contains(late.Message, "days 1 to 3") {
		t.Errorf("an item for day 4 of a 3-day trip answered %s", late.raw)
	}
	if len(late.Outside) != 1 || !strings.Contains(late.Outside[0], "Airport") || !strings.Contains(late.Outside[0], "Day 4") {
		t.Errorf("outside_trip_items = %v, want the airport named with the day it was sent for", late.Outside)
	}

	mixed := e.planResult("call_mixed")
	if mixed.Created != 1 || len(mixed.Outside) != 1 || !strings.Contains(mixed.Outside[0], "Souvenirs") || !strings.Contains(mixed.Message, "NOT ADDED") {
		t.Errorf("a call with one item inside the trip and one outside answered %s", mixed.raw)
	}
	var packID string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM itinerary_items WHERE trip_id = $1 AND title = 'Pack'`, e.trip.ID).Scan(&packID); err != nil {
		t.Fatalf("load the created item: %v", err)
	}
	if len(mixed.Items) != 1 || mixed.Items[0]["ref"] != packID[:8] {
		t.Errorf("items = %v, want the created item with its ref %s", mixed.Items, packID[:8])
	}
	wantNow := []string{"[" + e.ref("Market") + "] Market", "[" + packID[:8] + "] Pack"}
	if len(mixed.PlanNow) != 1 || mixed.PlanNow[0].Day != 3 || fmt.Sprint(mixed.PlanNow[0].Items) != fmt.Sprint(wantNow) {
		t.Errorf("plan_now = %+v, want day 3 as %v: what was there and what was added", mixed.PlanNow, wantNow)
	}
}

// X-02: "move the hike to the second last day and drop whatever was there", sent as
// a move of its day: that is held, and the hike then goes alone.
func TestChat_MovingOneItemByItsDayIsHeld(t *testing.T) {
	e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa Shop | 8: Market")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_day", "move_itinerary_items", `{"from_day":6,"to_day":7,"existing":"remove"}`),
		planToolTurn("call_item", "move_itinerary_items", `{"items":["`+e.ref("Hike")+`"],"to_day":7,"existing":"remove"}`),
		textTurn("The hike is on day 7 and what was there is gone."),
	}}

	e.say(provider, e.editor.ID, planning, "Move the hike to the second last day and drop whatever was there.")

	if held := e.planResult("call_day"); !strings.Contains(held.raw, "one_item_was_named") {
		t.Errorf("the move of the day was not held: %s", held.raw)
	}
	e.wantStored("the hike alone replaced day 7", "6: Lunch | 7: Hike | 8: Market")
}

func TestChat_MovingADayOntoAnotherAndDroppingWhatWasThere(t *testing.T) {
	e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa Shop | 8: Market")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_move", "move_itinerary_items", `{"from_day":6,"to_day":7,"existing":"remove"}`),
		textTurn("The hike is on day 7 and what was there is gone."),
	}}

	e.say(provider, e.editor.ID, planning, "Move everything on the day of the hike to the second last day and drop whatever was there.")

	e.wantStored("the hike day replaced day 7", "7: Hike Lunch | 8: Market")
	got := e.planResult("call_move")
	if got.MovedCount != 2 || got.RemovedCount != 2 || len(got.Removed) != 2 || got.Removed[0]["ref"] != e.ref("Villa") || got.Removed[0]["day"] != "Day 7" {
		t.Errorf("the result is %s, want two moved and the two day 7 held removed by name", got.raw)
	}
	wantNow := []string{"[" + e.ref("Hike") + "] Hike", "[" + e.ref("Lunch") + "] Lunch"}
	if len(got.PlanNow) != 2 || len(got.PlanNow[0].Items) != 0 || fmt.Sprint(got.PlanNow[1].Items) != fmt.Sprint(wantNow) {
		t.Errorf("plan_now = %+v, want day 6 empty and day 7 as %v", got.PlanNow, wantNow)
	}
}

// The same request made as a move and then a clear: the clear leaves what the
// turn has just put on the day. A clear in a later turn does not.
func TestChat_ClearingADayAfterMovingOntoItKeepsWhatWasMoved(t *testing.T) {
	e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa Shop")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_move", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":7}`, e.ref("Hike"))),
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"day_number":7,"type":"meal","title":"Picnic"}]}`),
		planToolTurn("call_clear", "delete_itinerary_items", `{"days":[7]}`),
		textTurn("Day 7 is the hike and a picnic."),
		planToolTurn("call_clear_again", "delete_itinerary_items", `{"days":[7]}`),
		textTurn("Day 7 is empty."),
	}}
	client := e.chatClient(provider)

	if _, err := e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: "Move the hike to day 7 with a picnic and drop what was there.", Mode: planning}); err != nil {
		t.Fatalf("send: %v", err)
	}

	e.wantStored("the clear after the move", "6: Lunch | 7: Hike Picnic")
	got := e.planResult("call_clear")
	if got.RemovedCount != 2 || len(got.LeftInPlace) != 2 || got.LeftInPlace[0]["ref"] != e.ref("Hike") || got.LeftInPlace[0]["put_there_this_turn"] != true {
		t.Errorf("the result is %s, want Villa and Shop removed and the hike and picnic left as put there this turn", got.raw)
	}
	if !strings.Contains(got.Message, "2 items stayed") || !strings.Contains(got.Message, "earlier in this same turn") {
		t.Errorf("the result does not say why two items stayed: %s", got.Message)
	}

	var sessionID string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM chat_sessions WHERE user_id = $1`, e.owner.ID.String()).Scan(&sessionID); err != nil {
		t.Fatalf("load session: %v", err)
	}
	if _, err := e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), SessionId: sessionID, Content: "Clear day 7 after all.", Mode: planning}); err != nil {
		t.Fatalf("send again: %v", err)
	}
	e.wantStored("a clear in the next turn", "6: Lunch")
}

// A reply after a move or a delete describes the plan as changed. The loop
// took that for an itinerary described and never saved, and asked the model
// to call create_itinerary_items: with copies of the items it had just moved.
func TestChat_AfterAMoveOrADeleteTheModelIsNotAskedToCreateWhatItDescribed(t *testing.T) {
	for name, tc := range map[string]struct{ call, args, said, stored string }{
		"a move":   {"move_itinerary_items", `{"from_day":6,"to_day":7,"existing":"keep"}`, "Done! I've updated your itinerary: the hike and lunch are on Day 7 now, after the villa.", "7: Villa Hike Lunch"},
		"a delete": {"delete_itinerary_items", `{"days":[7]}`, "Done. Your itinerary now has a free Day 7; I've removed the villa.", "6: Hike Lunch"},
	} {
		e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa")
		provider := &recordingAIProvider{turns: [][]ai.Event{
			planToolTurn("call_change", tc.call, tc.args),
			textTurn(tc.said),
			// Asked for after a request that names "my itinerary for", which on
			// its own has the loop ask for a create.
			planToolTurn("call_copy", "create_itinerary_items", `{"items":[{"day_number":6,"type":"activity","title":"Hike"},{"day_number":7,"type":"activity","title":"Picnic"}]}`),
			textTurn("All set."),
		}}

		reply := e.say(provider, e.owner.ID, planning, "In my itinerary for October, sort out days 6 and 7.")

		if provider.calls() != 2 {
			t.Errorf("%s: the model was called %d times, want 2: the change and the reply", name, provider.calls())
		}
		if reply != tc.said {
			t.Errorf("%s: the reply is %q, want the model's own account", name, reply)
		}
		e.wantStored(name, tc.stored)
	}
}

// "Delete everything on day 7 and just put packing", when the model clears the
// day and only says that it added the rest.
func TestChat_AfterADeleteItemsClaimedAndNeverSavedAreAskedFor(t *testing.T) {
	e := newPlanEnv(t, 8, "7: Villa Shop")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_clear", "delete_itinerary_items", `{"days":[7]}`),
		textTurn("Done! I've added these to your itinerary for Day 7: packing."),
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"day_number":7,"type":"activity","title":"Packing"}]}`),
		textTurn("Day 7 is packing now."),
	}}

	reply := e.say(provider, e.owner.ID, planning, "Delete everything on day 7 and just put packing.")

	e.wantStored("the day cleared and the new item", "7: Packing")
	if !strings.HasSuffix(reply, "Day 7 is packing now.") || provider.calls() != 4 {
		t.Errorf("the reply streamed is %q after %d calls, want it to end with the one that followed the create", reply, provider.calls())
	}
}

// Two items run together in one string. Acting on the first would delete the
// second, which the call named to be put on that very day.
func TestChat_TwoItemsInOneStringChangeNothing(t *testing.T) {
	const plan = "6: Hike Lunch | 7: Villa Shop"
	for _, items := range []string{`"[HIKE], [VILLA]"`, `"HIKE VILLA"`, `"HIKE\nVILLA"`, `["[HIKE] Hike, [VILLA] Villa"]`,
		`"[HIKE], [VILL7]"`, `"[HIKE], [VILL7g]"`, `"[HIKE] Hike, Villa"`, `"HIKE andVILLA"`} {
		for call, args := range map[string]string{
			"move_itinerary_items":   `{"items":` + items + `,"to_day":7,"existing":"remove"}`,
			"delete_itinerary_items": `{"items":` + items + `}`,
		} {
			e := newPlanEnv(t, 8, plan)
			args = strings.NewReplacer("HIKE", e.ref("Hike"), "VILLA", e.ref("Villa"), "VILL7", e.ref("Villa")[:7]).Replace(args)
			e.say(&recordingAIProvider{turns: [][]ai.Event{planToolTurn("call_two", call, args), textTurn("Which ones?")}}, e.owner.ID, planning, "Change the plan.")

			if got := e.planResult("call_two"); got.Error != "no_such_item" || !strings.Contains(got.Message, "holds more than a ref") {
				t.Errorf("%s %s: result = %s, want it refused as more than a ref", call, args, got.raw)
			}
			e.wantStored(call+" "+args, plan)
		}
	}
}

// A trip made shorter keeps the items of the days it lost, and the listing
// goes on showing them.
func TestChat_ADayPastTheEndOfAShortenedTripCanBeEmptied(t *testing.T) {
	for args, want := range map[string]struct{ call, stored, code string }{
		`{"from_day":8,"to_day":7,"existing":"keep"}`: {"move_itinerary_items", "6: Hike | 7: Villa Market", ""},
		`{"days":[8]}`:                                {"delete_itinerary_items", "6: Hike | 7: Villa", ""},
		`{"days":[6,8]}`:                              {"delete_itinerary_items", "7: Villa", ""},
		`{"from_day":7,"to_day":8}`:                   {"move_itinerary_items", "6: Hike | 7: Villa | 8: Market", "day_outside_trip"},
		`{"from_day":8,"to_day":7,"existing":"swap"}`: {"move_itinerary_items", "6: Hike | 7: Villa | 8: Market", "day_outside_trip"},
		`{"days":[8,9]}`:                              {"delete_itinerary_items", "6: Hike | 7: Villa | 8: Market", "day_outside_trip"},
	} {
		e := newPlanEnv(t, 8, "6: Hike | 7: Villa | 8: Market")
		if _, err := e.pool.Exec(context.Background(), `UPDATE trips SET end_date = end_date - 1 WHERE id = $1`, e.trip.ID); err != nil {
			t.Fatalf("shorten the trip: %v", err)
		}
		e.say(&recordingAIProvider{turns: [][]ai.Event{planToolTurn("call_past", want.call, args), textTurn("Done.")}}, e.owner.ID, planning, "We leave a day early.")

		if got := e.planResult("call_past"); got.Error != want.code {
			t.Errorf("%s: result = %s, want error %q", args, got.raw, want.code)
		}
		e.wantStored(args, want.stored)
	}
}

// "Move the hike and put a shorter walk there instead", and a hike moved,
// dropped and asked for again: what a turn moved does not stand in the way of
// what it adds.
func TestChat_AfterAMoveTheDayItLeftTakesNewItems(t *testing.T) {
	e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_move", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":7}`, e.ref("Hike"))),
		planToolTurn("call_walk", "create_itinerary_items", `{"items":[{"day_number":6,"type":"activity","title":"Waterfall"}]}`),
		planToolTurn("call_drop", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Hike"))),
		planToolTurn("call_again", "create_itinerary_items", `{"items":[{"day_number":6,"type":"activity","title":"Hike"}]}`),
		textTurn("Day 6 has a shorter walk and the hike again."),
	}}

	e.say(provider, e.owner.ID, planning, "Rework day 6.")

	e.wantStored("a move, an addition, a removal and the same title again", "6: Lunch Waterfall Hike | 7: Villa")
	for _, call := range []string{"call_walk", "call_again"} {
		if got := e.planResult(call); got.Created != 1 || got.Error != "" {
			t.Errorf("%s: result = %s, want one item added", call, got.raw)
		}
	}
}

// A turn cut short after the tools ran ends with the loop's own account of
// them, which it reads from what the tools answered.
func TestChat_AReplyCutShortSaysWhatTheMoveAndTheDeleteDid(t *testing.T) {
	e := newPlanEnv(t, 8, "5: Temple | 6: Hike Lunch | 7: Villa Shop")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_clear", "delete_itinerary_items", `{"days":[7]}`),
		planToolTurn("call_move", "move_itinerary_items", `{"from_day":6,"to_day":5,"existing":"remove"}`),
		planToolTurn("call_none", "move_itinerary_items", `{"from_day":9,"to_day":5}`),
		{{Type: ai.EventError, Error: errors.New("upstream closed")}},
	}}

	reply, err := e.send(e.chatClient(provider), e.owner.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: "Clear day 7 and move day 6 onto day 5, dropping what is there.", Mode: planning})
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	e.wantStored("the two changes", "5: Hike Lunch")
	want := "- Removing plan items: 2 removed\n- Moving plan items: 2 moved, 1 removed, in 2 calls (1 failed)\n"
	if !strings.Contains(reply, want) {
		t.Errorf("the reply is %q, want it to hold %q", reply, want)
	}
	if strings.Contains(reply, "itinerary_items") || strings.Contains(reply, "itinerary items") {
		t.Errorf("the reply names a tool: %q", reply)
	}
}

// The tools are built when the turn starts, for someone who could edit then.
func TestChat_SomeoneTakenOffTheTripMidTurnIsShownNoneOfThePlan(t *testing.T) {
	for who, lose := range map[string]func(e *planEnv){
		"an editor removed mid-turn": func(e *planEnv) { e.remove(e.editor) },
		"an editor made a viewer mid-turn": func(e *planEnv) {
			if _, err := e.pool.Exec(context.Background(), `UPDATE trip_collaborators SET role = 'viewer' WHERE trip_id = $1 AND user_id = $2`, e.trip.ID, e.editor.ID); err != nil {
				e.t.Fatalf("demote: %v", err)
			}
		},
	} {
		for call, args := range map[string]string{
			"move_itinerary_items":   `{"items":["deadbeef"],"to_day":7}`,
			"delete_itinerary_items": `{"items":["deadbeef"]}`,
		} {
			e := newPlanEnv(t, 8, "6: Hike Lunch | 7: Villa")
			provider := &hookedProvider{
				recordingAIProvider: &recordingAIProvider{turns: [][]ai.Event{planToolTurn("call_late", call, args), textTurn("You can no longer edit this trip.")}},
				before:              func() { lose(e) },
			}
			if _, err := e.send(e.chatClient(provider), e.editor.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: "Move the hike.", Mode: planning}); err != nil {
				t.Fatalf("%s, %s: send: %v", who, call, err)
			}

			got := e.planResult("call_late")
			if got.Error != "forbidden" || len(got.PlanNow) != 0 {
				t.Errorf("%s, %s: result = %s, want forbidden and no plan", who, call, got.raw)
			}
			for _, title := range []string{"Hike", "Lunch", "Villa"} {
				if strings.Contains(got.raw, title) {
					t.Errorf("%s, %s: the result names %q: %s", who, call, title, got.raw)
				}
			}
			e.wantStored(who+", "+call, "6: Hike Lunch | 7: Villa")
		}
	}
}

// What the traveler asked to be moved is not there, so the call would only
// delete: a move from a day the trip does not have, or from an empty one.
func TestChat_AMoveWithNothingBehindItRemovesNothing(t *testing.T) {
	const plan = "6: Hike Lunch | 7: Villa Shop"
	for name, tc := range map[string]struct{ call, args, code, says string }{
		"a removal from a day past the end":        {"move_itinerary_items", `{"from_day":9,"to_day":7,"existing":"remove"}`, "day_outside_trip", "Day 9 is outside the trip, which has days 1 to 8"},
		"a move from a day past the end":           {"move_itinerary_items", `{"from_day":9,"to_day":7}`, "day_outside_trip", "Day 9 is outside the trip, which has days 1 to 8"},
		"a swap from a day past the end":           {"move_itinerary_items", `{"from_day":9,"to_day":7,"existing":"swap"}`, "day_outside_trip", "Day 9 is outside the trip, which has days 1 to 8"},
		"a removal from an empty day":              {"move_itinerary_items", `{"from_day":5,"to_day":7,"existing":"remove"}`, "nothing_on_from_day", "There is nothing on Day 5 to move, so nothing was changed"},
		"a swap from an empty day":                 {"move_itinerary_items", `{"from_day":5,"to_day":7,"existing":"swap"}`, "nothing_on_from_day", "call again with from_day 7 and to_day 5"},
		"a move to day 0":                          {"move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":0}`, "REF"), "day_outside_trip", "Day 0 is outside the trip, which has days 1 to 8"},
		"a whole day moved to day -1":              {"move_itinerary_items", `{"from_day":6,"to_day":-1}`, "day_outside_trip", "Day -1 is outside the trip, which has days 1 to 8"},
		"clearing a day past the end":              {"delete_itinerary_items", `{"days":[99]}`, "day_outside_trip", "Day 99 is outside the trip, which has days 1 to 8"},
		"clearing a real day and one past the end": {"delete_itinerary_items", `{"days":[7,99]}`, "day_outside_trip", "NOTHING WAS REMOVED. Day 99 is outside the trip"},
	} {
		e := newPlanEnv(t, 8, plan)
		args := strings.ReplaceAll(tc.args, "REF", e.ref("Hike"))
		e.say(&recordingAIProvider{turns: [][]ai.Event{planToolTurn("call_empty", tc.call, args), textTurn("Nothing changed.")}}, e.owner.ID, planning, "Change my plan.")

		got := e.planResult("call_empty")
		if got.Error != tc.code || !strings.Contains(got.Message, tc.says) || !strings.Contains(got.Message, "NOTHING WAS") {
			t.Errorf("%s: result = %s, want %s saying %q", name, got.raw, tc.code, tc.says)
		}
		if len(got.Removed)+len(got.Moved) != 0 {
			t.Errorf("%s: a refused call reports a change: %s", name, got.raw)
		}
		e.wantStored(name, plan)
	}
}

func TestChat_RemovingAnItemWithNoDayShowsWhatIsLeftWithNoDay(t *testing.T) {
	e := newPlanEnv(t, 8, "0: Souvenirs Laundry | 6: Hike")
	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_drop", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Souvenirs"))),
		textTurn("Souvenirs is off the list."),
	}}, e.owner.ID, planning, "Drop the souvenirs.")

	got := e.planResult("call_drop")
	if len(got.PlanNow) != 1 || !got.PlanNow[0].Unscheduled || len(got.PlanNow[0].Items) != 1 || !strings.HasSuffix(got.PlanNow[0].Items[0], "] Laundry") {
		t.Errorf("result = %s, want plan_now to show what is left unscheduled", got.raw)
	}
	e.wantStored("after the removal", "0: Laundry@2 | 6: Hike")
}

// X-02's trip had no start date, so no last day: its day-less item went to a
// new Day 8 because the delete before it had left the last day occupied.
func TestChat_AnItemWithNoDayLandsOnTheDayJustCleared(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike | 2: Onsen Lunch | 3: Market Garden")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_clear", "delete_itinerary_items", `{"days":[3]}`),
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"type":"activity","title":"Airport"}]}`),
		textTurn("Day 3 is just the airport now."),
	}}

	e.say(provider, e.owner.ID, planning, "Delete everything on the last day and just put the airport.")

	e.wantStored("the last day replaced", "1: Hike | 2: Onsen Lunch | 3: Airport")
}

// What the model is shown is read from the database on every turn, so an edit
// made outside the chat reaches a session already under way.
func TestChat_EachTurnListsThePlanAsItIsStoredThen(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch | 2: Museum")
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 1 is a hike, then lunch."), textTurn("Day 1 is lunch, then the museum.")}}
	client := e.chatClient(provider)
	hike, lunch, museum := "["+e.ref("Hike")+"] Hike", "["+e.ref("Lunch")+"] Lunch", "["+e.ref("Museum")+"] Museum"

	if _, err := e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: "What is on day 1?", Mode: planning}); err != nil {
		t.Fatalf("send: %v", err)
	}
	var sessionID string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM chat_sessions WHERE user_id = $1`, e.owner.ID.String()).Scan(&sessionID); err != nil {
		t.Fatalf("load session: %v", err)
	}

	turnTwo := provider.calls()

	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Hike"), 3, 1); err != nil {
		t.Fatalf("move the hike outside the chat: %v", err)
	}
	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Museum"), 1, 2); err != nil {
		t.Fatalf("move the museum outside the chat: %v", err)
	}

	if _, err := e.send(client, e.owner.ID, &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), SessionId: sessionID, Content: "And now?", Mode: planning}); err != nil {
		t.Fatalf("send again: %v", err)
	}
	if provider.calls() <= turnTwo {
		t.Fatal("the model was not called for the second message")
	}

	before, after := provider.prompts[0], provider.prompts[turnTwo]
	const current = "This is the plan as it is stored right now. It overrides anything said about the plan earlier in this conversation"
	if want := "  Day 1:\n    1. " + hike + "\n    2. " + lunch + "\n  Day 2:\n    1. " + museum + "\n"; !strings.Contains(before, want) {
		t.Errorf("the first turn's prompt lacks the plan as it was:\n%s", want)
	}
	if want := "  Day 1:\n    1. " + lunch + "\n    2. " + museum + "\n  Day 2: nothing planned\n  Day 3:\n    1. " + hike + "\n"; !strings.Contains(after, want) {
		t.Errorf("the second turn's prompt lacks the plan as edited outside the chat:\n%s", want)
	}
	for i, prompt := range []string{before, after} {
		if !strings.Contains(prompt, current) {
			t.Errorf("turn %d: the prompt does not say its listing is current", i+1)
		}
	}
}

func TestChat_AViewersPromptListsThePlanWithoutRefs(t *testing.T) {
	e := newPlanEnv(t, 0, "1: Hike Lunch")
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 1 is a hike, then lunch.")}}

	e.say(provider, e.viewer.ID, planning, "What is on day 1?")

	prompt := provider.prompts[0]
	if !strings.Contains(prompt, "  Day 1:\n    1. Hike\n    2. Lunch\n") {
		t.Error("the viewer's prompt lacks the plan")
	}
	for _, mustNot := range []string{e.ref("Hike"), e.ref("Lunch"), "plan_now", "move_itinerary_items"} {
		if strings.Contains(prompt, mustNot) {
			t.Errorf("the viewer's prompt carries %q", mustNot)
		}
	}
}
