package trip

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

var ErrItineraryItemNotFound = errors.New("itinerary item not found")

// ErrAnchorMoves and ErrAnchorHasNoDay are the items nothing can be put beside:
// one that is itself moving, and an unscheduled one.
var (
	ErrAnchorMoves    = errors.New("an item cannot be put beside itself")
	ErrAnchorHasNoDay = errors.New("the item to put it beside has no day")
)

// ErrSwapNeedsDays is returned for a swap asked of named items: only whole
// days have somewhere for the displaced items to go back to.
var ErrSwapNeedsDays = errors.New("only whole days can be swapped")

// ErrPlanChangedUnderneath is returned, with nothing written, when another
// writer changed the trip's items between this change's read and its write,
// or Postgres chose this transaction to end a deadlock with one.
var ErrPlanChangedUnderneath = errors.New("the plan changed while it was being edited")

// NothingToMoveError is returned for a move of whole days that was to swap
// with or replace what the destination holds, when the days it was to move
// hold nothing that can be moved: carried out, it would only empty the
// destination. Booked are the items those days do hold, which a whole-day
// move leaves, and Plan is every item of the trip.
type NothingToMoveError struct {
	FromDay, Count int
	Booked, Plan   []dbgen.ItineraryItem
}

func (e *NothingToMoveError) Error() string {
	return fmt.Sprintf("nothing to move on the %d days from day %d", e.Count, e.FromDay)
}

// DaysHeldError is returned for a DisplacedAsk move of whole days onto count
// days from Day that hold Items items it would neither move nor leave alone
// because they are booked. Journeys is what a swap would ask as well.
type DaysHeldError struct {
	FromDay, Day, Count, Items int
	Journeys                   *JourneyNeededError
}

func (e *DaysHeldError) Error() string {
	return fmt.Sprintf("the %d days from day %d hold %d items", e.Count, e.Day, e.Items)
}

// DayOutOfRangeError is a day the trip does not have. LastDay is the trip's
// final day, or 0 when the trip has no known length and the day is simply
// not a day number. SentBack is set when it is where a swap would have put
// what the destination holds: the day the swap takes from, on a trip that was
// shortened after the day was planned.
type DayOutOfRangeError struct {
	Day, LastDay int
	SentBack     bool
}

func (e *DayOutOfRangeError) Error() string {
	if e.LastDay == 0 {
		return fmt.Sprintf("day %d is not a day of a trip", e.Day)
	}
	return fmt.Sprintf("day %d is outside the trip, which has days 1 to %d", e.Day, e.LastDay)
}

// LastDay is the number of a trip's final day, or 0 when its length is not
// known: no start, no end, or an end before the start.
func LastDay(t dbgen.Trip) int {
	if !t.StartDate.Valid || !t.EndDate.Valid || t.EndDate.Time.Before(t.StartDate.Time) {
		return 0
	}
	// Not Sub: a time.Duration overflows past about 292 years.
	return int((t.EndDate.Time.Unix()-t.StartDate.Time.Unix())/86400) + 1
}

// PlanEdit is what one change did to a trip's plan. The rows of items the trip
// still has were read back after the write, in the transaction that made it.
type PlanEdit struct {
	// Trip is the trip as it was when the change was made.
	Trip dbgen.Trip
	// Moved and Unchanged are the items the change named, in the order it
	// named them: those now somewhere else, each as it is stored now with the
	// day it left, and those already where they were sent.
	Moved     []MovedItem
	Unchanged []dbgen.ItineraryItem
	// Edited are the items an edit changed, in the order named. One that
	// already was as the edit would have it is in Unchanged.
	Edited []EditedItem
	// Removed are the items deleted, as they were before the change.
	Removed []dbgen.ItineraryItem
	// Booked are the items a whole-day change, or an edit of what a booking
	// says, left as they are because they belong to one.
	Booked []dbgen.ItineraryItem
	// Kept are the items a whole-day removal left in place because the
	// caller asked for them to be spared.
	Kept []dbgen.ItineraryItem
	// ByClock are the items with a time that are where their time puts them
	// and not where the change asked.
	ByClock []dbgen.ItineraryItem
	// Between are the journeys a swap kept where its two runs of days meet
	// (linksAt). Each is in Moved or Unchanged as well.
	Between []dbgen.ItineraryItem
	// LinkDay is set when nobody said that the one in Between belongs there: the
	// day it would have gone to with the rest of its own.
	LinkDay int
	// TripEnds are the journeys that opened or closed the plan and that a swap
	// carried off with their days. Each is in Moved as well.
	TripEnds []TripEndJourney
	// Days are the days whose items the change touched, ascending. 0 is the
	// unscheduled.
	Days []int
	// Plan is every item the trip has now, by day and position.
	Plan []dbgen.ItineraryItem
}

type TripEndJourney struct {
	Item dbgen.ItineraryItem
	// Closed is false for one that opened the plan.
	Closed bool
}

type MovedItem struct {
	Item    dbgen.ItineraryItem
	FromDay int
}

// MoveItineraryItems puts the named items on targetDay, which is 1 or more,
// in the order given: from targetPos when it is 1 or more, otherwise after
// what the day holds; a position past the end is the end. An item with a time
// goes no further than the clock lets it (settle). With DisplacedRemove, what
// the day held besides them is deleted, except items that belong to a booking,
// which are returned in PlanEdit.Booked. Every day it touches is renumbered 1..n. Only items of
// tripID are moved; the caller must be the trip's owner or an accepted editor.
func (s *Service) MoveItineraryItems(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, targetDay, targetPos int, displaced Displaced) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		if targetDay < 1 {
			return &DayOutOfRangeError{Day: targetDay, LastDay: d.lastDay}
		}
		return d.place(itemIDs, targetDay, targetPos, displaced)
	})
}

// MoveItineraryItemsBeside puts the named items directly after or before
// anchor, on its day, in the order given. The other items keep their order. An
// item with a time goes no further than the clock lets it (settle).
func (s *Service) MoveItineraryItemsBeside(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, anchor uuid.UUID, after bool) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		return d.placeBeside(itemIDs, anchor, after)
	})
}

// MoveItineraryItem is the single move the ReorderItineraryItem RPC makes: a
// position below 1 means first, as that RPC documents, and day 0 is the
// unscheduled, whose other items it leaves as they are.
func (s *Service) MoveItineraryItem(ctx context.Context, userID, tripID, itemID uuid.UUID, targetDay, targetPos int) (*dbgen.ItineraryItem, error) {
	edit, err := s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		return d.place([]uuid.UUID{itemID}, targetDay, max(targetPos, 1), DisplacedStay)
	})
	if err != nil {
		return nil, err
	}
	for i := range edit.Plan {
		if edit.Plan[i].ID == itemID {
			return &edit.Plan[i], nil
		}
	}
	return nil, ErrItineraryItemNotFound
}

// Displaced is what a move does with the items its destination already
// holds: they stay and what arrives goes after them, they swap back to the
// days the run left (see SwappedDays; only a move of whole days can), or they
// are deleted. DisplacedAsk, for whole days too, is a caller that did not say.
type Displaced int

const (
	DisplacedStay Displaced = iota
	DisplacedSwap
	DisplacedRemove
	DisplacedAsk
)

// MoveItineraryDays moves what is on count days starting at fromDay to the
// days starting at toDay, and does with what those days already hold what
// displaced says. What stays there comes first, save that a planned item with
// a time goes where it falls (settle). Items that belong to a booking are
// neither moved nor removed, and are returned in PlanEdit.Booked. On a dated
// trip nothing is put on a day past the last one, by a swap's way back either;
// a day past it can be moved from while it holds something. A swap or a
// removal with nothing to move is refused with a NothingToMoveError, and with
// DisplacedAsk a move onto unbooked items with a DaysHeldError. between is
// the answer to a JourneyNeededError, which a swap is refused with when it is
// not clear which journey goes between its two runs; otherwise it is ignored.
func (s *Service) MoveItineraryDays(ctx context.Context, userID, tripID uuid.UUID, fromDay, toDay, count int, displaced Displaced, between JourneysBetween) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		return d.moveDays(fromDay, toDay, count, displaced, between)
	})
}

// RemoveItineraryItems deletes the named items and everything on days, except
// items that belong to a booking, returned in PlanEdit.Booked, and the items
// in keep, returned in PlanEdit.Kept. Either kind goes only when it is named.
// A day outside the trip that holds nothing refuses the whole call.
func (s *Service) RemoveItineraryItems(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, days []int, keep []uuid.UUID) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		return d.remove(itemIDs, days, keep)
	})
}

// editPlan makes one change to a trip's plan. created are items saved since the
// plan was last put in order.
func (s *Service) editPlan(ctx context.Context, userID, tripID uuid.UUID, change func(*planDraft) error, created ...uuid.UUID) (*PlanEdit, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := s.queries.WithTx(tx)

	t, err := qtx.LockTrip(ctx, tripID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotOwnerOrEditor
	}
	if err != nil {
		return nil, fmt.Errorf("lock trip: %w", err)
	}
	// Under the lock, which a removal from the trip holds too: someone taken
	// off it while this waited is refused.
	if t.UserID != userID {
		editor, err := qtx.IsAcceptedCollaboratorWithRole(ctx, dbgen.IsAcceptedCollaboratorWithRoleParams{
			TripID: tripID,
			UserID: pgtype.UUID{Bytes: userID, Valid: true},
			Role:   "editor",
		})
		if err != nil {
			return nil, fmt.Errorf("check edit access: %w", err)
		}
		if !editor {
			return nil, ErrNotOwnerOrEditor
		}
	}
	items, err := qtx.ListItineraryItemsByTrip(ctx, tripID)
	if err != nil {
		return nil, fmt.Errorf("list itinerary: %w", err)
	}

	draft := newPlanDraft(items, LastDay(t), created...)
	draft.trip = t
	if err := change(draft); err != nil {
		return nil, err
	}
	edit, placed := draft.finish()
	edit.Trip = t

	if len(edit.Removed) > 0 {
		ids := make([]uuid.UUID, len(edit.Removed))
		for i, it := range edit.Removed {
			ids[i] = it.ID
		}
		n, err := qtx.RemoveItineraryItems(ctx, dbgen.RemoveItineraryItemsParams{TripID: tripID, Ids: ids})
		if err != nil {
			return nil, planWriteErr("remove itinerary items", err)
		}
		if n != int64(len(ids)) {
			return nil, ErrPlanChangedUnderneath
		}
	}
	if len(placed) > 0 {
		params := dbgen.PlaceItineraryItemsParams{TripID: tripID}
		for _, it := range placed {
			params.Ids = append(params.Ids, it.ID)
			params.DayNumbers = append(params.DayNumbers, it.DayNumber.Int32)
			params.Orders = append(params.Orders, it.OrderInDay.Int32)
		}
		n, err := qtx.PlaceItineraryItems(ctx, params)
		if err != nil {
			return nil, planWriteErr("place itinerary items", err)
		}
		if n != int64(len(placed)) {
			return nil, ErrPlanChangedUnderneath
		}
	}
	if err := writeItemEdits(ctx, qtx, tripID, edit.Edited); err != nil {
		return nil, err
	}
	stored, err := qtx.ListItineraryItemsByTrip(ctx, tripID)
	if err != nil {
		return nil, fmt.Errorf("read the plan back: %w", err)
	}
	edit.readBack(stored)
	if err := tx.Commit(ctx); err != nil {
		return nil, planWriteErr("commit tx", err)
	}
	return edit, nil
}

// planWriteErr turns Postgres ending a deadlock or a serialization failure at
// this transaction's expense into ErrPlanChangedUnderneath: the writers that
// do not take the trip lock (UpdateItinerary) can deadlock with one that does.
func planWriteErr(what string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001") {
		return fmt.Errorf("%w: %s", ErrPlanChangedUnderneath, pgErr.Code)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (e *PlanEdit) readBack(stored []dbgen.ItineraryItem) {
	byID := make(map[uuid.UUID]dbgen.ItineraryItem, len(stored))
	for _, row := range stored {
		byID[row.ID] = row
	}
	now := func(rows []dbgen.ItineraryItem) {
		for i := range rows {
			if row, ok := byID[rows[i].ID]; ok {
				rows[i] = row
			}
		}
	}
	for i := range e.Moved {
		if row, ok := byID[e.Moved[i].Item.ID]; ok {
			e.Moved[i].Item = row
		}
	}
	for i := range e.Edited {
		if row, ok := byID[e.Edited[i].Item.ID]; ok {
			e.Edited[i].Item = row
		}
	}
	for i := range e.TripEnds {
		if row, ok := byID[e.TripEnds[i].Item.ID]; ok {
			e.TripEnds[i].Item = row
		}
	}
	now(e.Unchanged)
	now(e.Between)
	now(e.Booked)
	now(e.Kept)
	now(e.ByClock)
	e.Plan = stored
}

// planDraft is a trip's plan held in memory while a change is worked out, so
// that the change is one read and one write.
type planDraft struct {
	trip    dbgen.Trip
	lastDay int
	// days holds each day's items in order. Day 0 is the unscheduled: items
	// stored with no day or with day 0.
	days    map[int][]*draftItem
	byID    map[uuid.UUID]*draftItem
	touched map[int]bool
	named   []*draftItem
	booked  []*draftItem
	kept    []*draftItem
	clocked []*draftItem
	edited  []itemEditing
	between []*keptJourney
	linkDay int
	opened  []*draftItem
	closed  []*draftItem
}

type draftItem struct {
	row              dbgen.ItineraryItem
	day              int
	wasDay, wasIndex int
	removed          bool
}

// newPlanDraft holds each day in the order the app shows it, which is the order
// positions are given in. created items keep the place they were stored at: one
// that has yet to go where its time falls would push the others about.
func newPlanDraft(items []dbgen.ItineraryItem, lastDay int, created ...uuid.UUID) *planDraft {
	d := &planDraft{
		lastDay: lastDay,
		days:    make(map[int][]*draftItem),
		byID:    make(map[uuid.UUID]*draftItem, len(items)),
		touched: make(map[int]bool),
	}
	for _, row := range items {
		day := 0
		if row.DayNumber.Valid {
			day = int(row.DayNumber.Int32)
		}
		it := &draftItem{row: row, day: day, wasDay: day}
		d.days[day] = append(d.days[day], it)
		d.byID[row.ID] = it
	}
	for day, held := range d.days {
		if day >= 1 {
			d.inOrder(held, created)
		}
		for i, it := range held {
			it.wasIndex = i
		}
	}
	return d
}

// inOrder puts a day's items in the order the app shows them (InClockOrder),
// but for those in except, which stay at their index.
func (d *planDraft) inOrder(held []*draftItem, except []uuid.UUID) {
	var at []int
	var rows []dbgen.ItineraryItem
	for i, it := range held {
		if !slices.Contains(except, it.row.ID) {
			at = append(at, i)
			rows = append(rows, it.row)
		}
	}
	for i, row := range InClockOrder(rows) {
		held[at[i]] = d.byID[row.ID]
	}
}

func (d *planDraft) checkDay(day int) error {
	if day < 0 || day > math.MaxInt32 || (d.lastDay > 0 && day > d.lastDay) {
		return &DayOutOfRangeError{Day: day, LastDay: d.lastDay}
	}
	return nil
}

// A trip with no known length has no day a run could run past.
func (d *planDraft) checkRun(first, count int) error {
	if err := d.checkDay(first); err != nil {
		return err
	}
	if last := first + count - 1; d.lastDay > 0 && last > d.lastDay {
		return &DayOutOfRangeError{Day: last, LastDay: d.lastDay}
	}
	return nil
}

// checkSource is checkRun for days a change takes from. Shortening a trip
// leaves the items of the days it lost where they are, so a day past the last
// one is refused only when it holds nothing.
func (d *planDraft) checkSource(first, count int) error {
	if first < 1 || first > math.MaxInt32 {
		return &DayOutOfRangeError{Day: first, LastDay: d.lastDay}
	}
	if d.lastDay == 0 {
		return nil
	}
	for day := max(first, d.lastDay+1); day <= first+count-1; day++ {
		if len(d.days[day]) == 0 {
			return &DayOutOfRangeError{Day: day, LastDay: d.lastDay}
		}
	}
	return nil
}

func (d *planDraft) find(ids []uuid.UUID) ([]*draftItem, error) {
	found := make([]*draftItem, 0, len(ids))
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		it := d.byID[id]
		if it == nil {
			return nil, fmt.Errorf("%w: %s", ErrItineraryItemNotFound, id)
		}
		if !seen[id] {
			seen[id] = true
			found = append(found, it)
		}
	}
	return found, nil
}

func (d *planDraft) take(it *draftItem) {
	d.days[it.day] = slices.DeleteFunc(d.days[it.day], func(o *draftItem) bool { return o == it })
	d.touched[it.day] = true
}

func (d *planDraft) place(ids []uuid.UUID, day, pos int, displaced Displaced) error {
	if displaced == DisplacedSwap {
		return ErrSwapNeedsDays
	}
	if err := d.checkDay(day); err != nil {
		return err
	}
	moving, err := d.find(ids)
	if err != nil {
		return err
	}
	for _, it := range moving {
		d.take(it)
		it.day = day
	}
	if displaced == DisplacedRemove {
		var going []*draftItem
		for _, it := range d.days[day] {
			if it.row.BookingID.Valid {
				d.booked = append(d.booked, it)
				continue
			}
			going = append(going, it)
		}
		for _, it := range going {
			d.take(it)
			it.removed = true
		}
		d.named = append(d.named, going...)
	}
	at := len(d.days[day])
	if pos >= 1 && pos-1 < at {
		at = pos - 1
	}
	d.land(moving, day, at, pos >= 1)
	return nil
}

func (d *planDraft) placeBeside(ids []uuid.UUID, anchorID uuid.UUID, after bool) error {
	moving, err := d.find(ids)
	if err != nil {
		return err
	}
	found, err := d.find([]uuid.UUID{anchorID})
	if err != nil {
		return err
	}
	anchor := found[0]
	switch {
	case slices.Contains(moving, anchor):
		return ErrAnchorMoves
	case anchor.day < 1:
		return ErrAnchorHasNoDay
	}
	if err := d.checkDay(anchor.day); err != nil {
		return err
	}
	for _, it := range moving {
		d.take(it)
		it.day = anchor.day
	}
	at := slices.Index(d.days[anchor.day], anchor)
	if after {
		at++
	}
	d.land(moving, anchor.day, at, true)
	return nil
}

// land puts items taken out of the plan at index at of day, their own timed
// ones in the order of the clock, as far as the clock lets them. asked is false
// when nobody said where in the day.
func (d *planDraft) land(moving []*draftItem, day, at int, asked bool) {
	arriving := slices.Clone(moving)
	if day >= 1 {
		d.inOrder(arriving, nil)
	}
	d.days[day] = slices.Insert(d.days[day], at, arriving...)
	d.touched[day] = true
	d.named = append(d.named, moving...)
	if day < 1 {
		return
	}
	d.settle(moving, moving)
	before := 0
	for _, it := range d.days[day] {
		switch {
		case !slices.Contains(moving, it):
			before++
		case before != at && (asked || it.wasDay == day):
			d.clocked = append(d.clocked, it)
		}
	}
}

// SwappedDays says which destination days a swap sends back, and how far: the
// days first..last move by shift. Two runs that share no day trade places.
// Two that overlap cannot, so the run moves and the days it jumps over close
// up behind it in the days it left: a swap of Days 4-7 with Days 1-4 puts
// 4-7 on 1-4 and 1-3 on 5-7.
func SwappedDays(from, to, count int) (first, last, shift int) {
	switch {
	case to+count <= from || from+count <= to:
		return to, to + count - 1, from - to
	case to < from:
		return to, from - 1, count
	default:
		return from + count, to + count - 1, -count
	}
}

func (d *planDraft) moveDays(from, to, count int, displaced Displaced, between JourneysBetween) error {
	// A count is whatever the caller sent; the cap keeps the sums below in range.
	count = min(max(count, 1), math.MaxInt32)
	if to < 1 {
		return &DayOutOfRangeError{Day: to, LastDay: d.lastDay}
	}
	if err := d.checkRun(to, count); err != nil {
		return err
	}
	if err := d.checkSource(from, count); err != nil {
		return err
	}

	type departure struct {
		it *draftItem
		to int
	}
	var leaving []departure
	moving := make(map[*draftItem]bool)
	// Over the days that hold something, not over the run's length.
	collect := func(first, last, shift int) error {
		for _, day := range d.dayNumbers() {
			if day < first || day > last {
				continue
			}
			for _, it := range d.days[day] {
				if it.row.BookingID.Valid {
					d.booked = append(d.booked, it)
					continue
				}
				if d.checkDay(day+shift) != nil {
					return &DayOutOfRangeError{Day: day + shift, LastDay: d.lastDay, SentBack: shift != to-from}
				}
				leaving = append(leaving, departure{it, day + shift})
				moving[it] = true
			}
		}
		return nil
	}
	if err := collect(from, from+count-1, to-from); err != nil {
		return err
	}
	if displaced == DisplacedAsk && len(leaving) > 0 {
		held := 0
		for day, items := range d.days {
			for _, it := range items {
				if day >= to && day <= to+count-1 && !moving[it] && !it.row.BookingID.Valid {
					held++
				}
			}
		}
		if held > 0 {
			problem := &DaysHeldError{FromDay: from, Day: to, Count: count, Items: held}
			_, _, _, err := d.linksAt(from, to, count, between)
			errors.As(err, &problem.Journeys)
			return problem
		}
	}
	if (displaced == DisplacedSwap || displaced == DisplacedRemove) && len(leaving) == 0 {
		return &NothingToMoveError{FromDay: from, Count: count, Booked: draftRows(d.booked), Plan: d.plan()}
	}
	if displaced == DisplacedSwap {
		if err := collect(SwappedDays(from, to, count)); err != nil {
			return err
		}
	}
	var going []*draftItem
	if displaced == DisplacedRemove {
		for _, day := range d.dayNumbers() {
			if day < to || day > to+count-1 {
				continue
			}
			for _, it := range d.days[day] {
				switch {
				// On a day of the run that is also a destination: it moves on.
				case moving[it]:
				case it.row.BookingID.Valid:
					d.booked = append(d.booked, it)
				default:
					going = append(going, it)
				}
			}
		}
	}
	for _, it := range going {
		d.take(it)
		it.removed = true
	}
	d.named = append(d.named, going...)
	guessed := false
	if displaced == DisplacedSwap {
		closing, opening, alone, err := d.linksAt(from, to, count, between)
		if err != nil {
			return err
		}
		guessed = alone
		d.between = d.keepBetween(from, to, count, closing, opening)
		d.opened, d.closed = d.journeysAtTripEnds(func(it *draftItem) bool {
			return moving[it] && !slices.ContainsFunc(d.between, func(k *keptJourney) bool { return k.it == it })
		})
	}
	var landed []*draftItem
	for _, l := range leaving {
		if i := slices.IndexFunc(d.between, func(k *keptJourney) bool { return k.it == l.it }); i >= 0 {
			if guessed {
				d.linkDay = l.to
			}
			l.to = d.between[i].day
		}
		d.take(l.it)
		l.it.day = l.to
		d.days[l.to] = append(d.days[l.to], l.it)
		d.touched[l.to] = true
		landed = append(landed, l.it)
	}
	d.named = append(d.named, landed...)
	var keeping []*draftItem
	for _, k := range d.between {
		d.take(k.it)
		keeping = append(keeping, k.it)
	}
	// The rest first: a journey with a time goes among them by the clock, and
	// they do not move for it.
	d.settle(slices.DeleteFunc(landed, func(it *draftItem) bool { return slices.Contains(keeping, it) }), nil)
	for i, k := range d.between {
		held := d.days[k.day]
		at := len(held)
		if !k.last {
			at = 0
			for booked := k.ahead; booked > 0 && at < len(held); at++ {
				if held[at].row.BookingID.Valid {
					booked--
				}
			}
			if i > 0 && !d.between[i-1].last {
				at = max(at, 1+slices.Index(held, d.between[i-1].it))
			}
		}
		d.days[k.day] = slices.Insert(held, at, k.it)
	}
	d.settle(keeping, nil)
	return nil
}

func (d *planDraft) remove(ids []uuid.UUID, days []int, keep []uuid.UUID) error {
	going, err := d.find(ids)
	if err != nil {
		return err
	}
	spared := make(map[uuid.UUID]bool, len(keep))
	for _, id := range keep {
		spared[id] = true
	}
	named := make(map[*draftItem]bool, len(going))
	for _, it := range going {
		named[it] = true
	}
	cleared := make(map[int]bool, len(days))
	for _, day := range days {
		if err := d.checkSource(day, 1); err != nil {
			return err
		}
		if cleared[day] {
			continue
		}
		cleared[day] = true
		d.touched[day] = true
		for _, it := range d.days[day] {
			switch {
			case named[it]:
			case it.row.BookingID.Valid:
				d.booked = append(d.booked, it)
			case spared[it.row.ID]:
				d.kept = append(d.kept, it)
			default:
				going = append(going, it)
			}
		}
	}
	for _, it := range going {
		d.take(it)
		it.removed = true
	}
	d.named = append(d.named, going...)
	return nil
}

// finish puts every touched day in the order the app shows, so that what reads
// the stored order agrees with it, renumbers it 1..n and returns what the
// change did, with the rows that have to be written to make it so. The
// unscheduled are not a sequence: of those only an item the change itself put there is
// written, and the rest keep the day (none, or 0) and position they had.
// PlanEdit.Plan is left for readBack.
func (d *planDraft) finish() (edit *PlanEdit, placed []dbgen.ItineraryItem) {
	edit = &PlanEdit{}
	named := make(map[*draftItem]bool, len(d.named))
	for _, it := range d.named {
		named[it] = true
	}
	for day := range d.touched {
		edit.Days = append(edit.Days, day)
		if day >= 1 {
			d.inOrder(d.days[day], nil)
		}
		for i, it := range d.days[day] {
			if day == 0 && (!named[it] || (it.wasDay == 0 && i == it.wasIndex)) {
				continue
			}
			was := it.row
			it.row.DayNumber = pgtype.Int4{Int32: int32(day), Valid: true}
			it.row.OrderInDay = pgtype.Int4{Int32: int32(i + 1), Valid: true}
			if was.DayNumber != it.row.DayNumber || was.OrderInDay != it.row.OrderInDay {
				placed = append(placed, it.row)
			}
		}
	}
	slices.Sort(edit.Days)

	for _, it := range d.named {
		switch {
		case it.removed:
			edit.Removed = append(edit.Removed, it.row)
		case it.day == it.wasDay && slices.Index(d.days[it.day], it) == it.wasIndex:
			edit.Unchanged = append(edit.Unchanged, it.row)
		default:
			edit.Moved = append(edit.Moved, MovedItem{Item: it.row, FromDay: it.wasDay})
		}
	}
	for _, e := range d.edited {
		if e.changed() {
			edit.Edited = append(edit.Edited, EditedItem{Item: e.it.row, Was: e.was})
		} else {
			edit.Unchanged = append(edit.Unchanged, e.it.row)
		}
	}
	edit.LinkDay = d.linkDay
	for _, k := range d.between {
		edit.Between = append(edit.Between, k.it.row)
	}
	for _, it := range d.opened {
		edit.TripEnds = append(edit.TripEnds, TripEndJourney{Item: it.row})
	}
	for _, it := range d.closed {
		edit.TripEnds = append(edit.TripEnds, TripEndJourney{Item: it.row, Closed: true})
	}
	edit.Booked = draftRows(d.booked)
	edit.Kept = draftRows(d.kept)
	edit.ByClock = draftRows(d.clocked)
	return edit, placed
}

func (d *planDraft) plan() []dbgen.ItineraryItem {
	var plan []dbgen.ItineraryItem
	for _, day := range d.dayNumbers() {
		plan = append(plan, draftRows(d.days[day])...)
	}
	return plan
}

func draftRows(items []*draftItem) []dbgen.ItineraryItem {
	var rows []dbgen.ItineraryItem
	for _, it := range items {
		rows = append(rows, it.row)
	}
	return rows
}

func (d *planDraft) dayNumbers() []int {
	days := make([]int, 0, len(d.days))
	for day := range d.days {
		days = append(days, day)
	}
	slices.Sort(days)
	return days
}
