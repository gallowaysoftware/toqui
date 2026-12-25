package trip

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

var (
	ErrEndWithoutStart = errors.New("an end time needs a start time")
	ErrEndIsStart      = errors.New("the end time is the same as the start time")
)

// Times is when an item is, as a clock reads at the place. An end before the
// start is past midnight.
type Times struct{ Start, End clock.Time }

func (t Times) PastMidnight() bool {
	return t.Start.Valid() && t.End.Valid() && t.End.Minute() < t.Start.Minute()
}

// Check refuses the two pairs that say nothing: an end with no start, and an
// end equal to it, which is no length or a whole day.
func (t Times) Check() error {
	switch {
	case t.End.Valid() && !t.Start.Valid():
		return ErrEndWithoutStart
	case t.End.Valid() && t.End == t.Start:
		return ErrEndIsStart
	}
	return nil
}

// ItemTimes is when an item is on the clock of its place: the times a planned
// item was given, or the start of a booked one read in its own zone, else the
// trip's. A booked item whose zone is not known has none, and none has an end
// here, since transport can end in another zone.
func ItemTimes(tr dbgen.Trip, it dbgen.ItineraryItem) Times {
	if it.LocalStartTime.Valid() {
		return Times{Start: it.LocalStartTime, End: it.LocalEndTime}
	}
	if !it.StartTime.Valid {
		return Times{}
	}
	for _, zone := range []string{it.Timezone.String, tr.Timezone.String} {
		if loc, ok := LoadZone(zone); ok {
			return Times{Start: clock.On(it.StartTime.Time.In(loc))}
		}
	}
	return Times{}
}

// startClock is the clock time a day is ordered by, for every item the app
// takes to have a time: a planned item's own, or an instant in its own zone. The
// app reads an instant with no zone on the viewer's clock, which is not known
// here; UTC stands in.
func startClock(it dbgen.ItineraryItem) clock.Time {
	if it.LocalStartTime.Valid() || !it.StartTime.Valid {
		return it.LocalStartTime
	}
	loc, ok := LoadZone(it.Timezone.String)
	if !ok {
		loc = time.UTC
	}
	return clock.On(it.StartTime.Time.In(loc))
}

// compareStarts orders two items that have a start: by the instant where both
// have one, since they can be on clocks of different places, else by the
// clock.
func compareStarts(a, b dbgen.ItineraryItem) int {
	if !a.LocalStartTime.Valid() && !b.LocalStartTime.Valid() {
		return cmp.Compare(a.StartTime.Time.Unix(), b.StartTime.Time.Unix())
	}
	return cmp.Compare(startClock(a).Minute(), startClock(b).Minute())
}

// InClockOrder is a day's items, given as they are stored, with the timed ones
// in the order of the clock among the places they hold: the order the app
// shows a day in (inOrder in lib/tripDays.ts). testdata/day_order.json holds
// the two to the same answers. A planned item goes after a booked one at the
// same time; two of a kind keep the order they are given in.
func InClockOrder(day []dbgen.ItineraryItem) []dbgen.ItineraryItem {
	var ordered, planned []dbgen.ItineraryItem
	for _, it := range day {
		switch {
		case it.LocalStartTime.Valid():
			planned = append(planned, it)
		case it.StartTime.Valid:
			ordered = append(ordered, it)
		}
	}
	slices.SortStableFunc(ordered, compareStarts)
	for _, it := range planned {
		at := slices.IndexFunc(ordered, func(other dbgen.ItineraryItem) bool { return compareStarts(other, it) > 0 })
		if at < 0 {
			at = len(ordered)
		}
		ordered = slices.Insert(ordered, at, it)
	}
	out := slices.Clone(day)
	for i, it := range out {
		if startClock(it).Valid() {
			out[i], ordered = ordered[0], ordered[1:]
		}
	}
	return out
}

// PlaceByClock settles items just created: those with a time go where it falls
// among the timed items of their day, and each day they joined is stored in the
// order the app shows.
func (s *Service) PlaceByClock(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		items, err := d.find(itemIDs)
		if err != nil {
			return err
		}
		for _, it := range items {
			d.touched[it.day] = true
		}
		d.settle(items, nil)
		return nil
	}, itemIDs...)
}

// settle moves each of items that has a time and is where the app would not
// show it. Nothing else changes places. The item goes to the nearest place
// between the timed items the app would show it between; but one that was on
// this day already goes back beside what it was after, since a move the clock
// does not allow should not change what is around it. moving are the items of
// that move; nil means the items have no such place.
func (d *planDraft) settle(items, moving []*draftItem) {
	var order []*draftItem
	// An item still to be settled is no guide to where another goes.
	waiting := make(map[*draftItem]bool)
	for _, it := range items {
		if it.day >= 1 && startClock(it.row).Valid() {
			order = append(order, it)
			waiting[it] = true
		}
	}
	slices.SortStableFunc(order, func(a, b *draftItem) int { return compareStarts(a.row, b.row) })
	for _, it := range order {
		delete(waiting, it)
		to := slices.Index(d.days[it.day], it)
		d.take(it)
		others := d.days[it.day]
		first, last := clockRoom(others, it, to, waiting)
		if to < first || to > last {
			if moving != nil && it.day == it.wasDay {
				to = formerPlace(it, others, moving, to)
				first, last = clockRoom(others, it, to, waiting)
			}
			to = max(first, min(to, last))
		}
		d.days[it.day] = slices.Insert(others, to, it)
	}
}

// clockRoom is the first and last index in others at which it stands between
// the timed items the app would show it between if it were stored at index at.
func clockRoom(others []*draftItem, it *draftItem, at int, waiting map[*draftItem]bool) (first, last int) {
	index := make(map[uuid.UUID]int)
	var timed []dbgen.ItineraryItem
	for i := 0; i <= len(others); i++ {
		if i == at {
			timed = append(timed, it.row)
		}
		if i < len(others) && !waiting[others[i]] && startClock(others[i].row).Valid() {
			index[others[i].row.ID] = i
			timed = append(timed, others[i].row)
		}
	}
	shown := InClockOrder(timed)
	place := slices.IndexFunc(shown, func(row dbgen.ItineraryItem) bool { return row.ID == it.row.ID })
	first, last = 0, len(others)
	if place > 0 {
		first = index[shown[place-1].ID] + 1
	}
	if place+1 < len(shown) {
		last = index[shown[place+1].ID]
	}
	return first, last
}

// formerPlace is the index in others that puts it back after the item it was
// after, or before the one it was before, looking past those that are moving;
// otherwise when there is neither.
func formerPlace(it *draftItem, others, moving []*draftItem, otherwise int) int {
	place, found := otherwise, false
	for i, other := range others {
		if other.wasDay != it.wasDay || slices.Contains(moving, other) {
			continue
		}
		if other.wasIndex < it.wasIndex {
			place, found = i+1, true
		} else if !found {
			return i
		}
	}
	return place
}
