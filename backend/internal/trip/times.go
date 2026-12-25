package trip

import (
	"cmp"
	"context"
	"errors"
	"slices"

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

// InClockOrder is a day's items, given as they are stored, with the timed ones
// in the order of the clock among the places they hold: the order the app
// shows a day in (inOrder in lib/tripDays.ts). Items with instants go by
// those, since two can be on clocks of different places.
func InClockOrder(day []dbgen.ItineraryItem) []dbgen.ItineraryItem {
	start := func(it dbgen.ItineraryItem) clock.Time { return ItemTimes(dbgen.Trip{}, it).Start }
	var ordered, planned []dbgen.ItineraryItem
	for _, it := range day {
		switch {
		case it.LocalStartTime.Valid():
			planned = append(planned, it)
		case start(it).Valid():
			ordered = append(ordered, it)
		}
	}
	slices.SortStableFunc(ordered, func(a, b dbgen.ItineraryItem) int {
		return a.StartTime.Time.Compare(b.StartTime.Time)
	})
	for _, it := range planned {
		at := slices.IndexFunc(ordered, func(other dbgen.ItineraryItem) bool {
			return start(other).Minute() > start(it).Minute()
		})
		if at < 0 {
			at = len(ordered)
		}
		ordered = slices.Insert(ordered, at, it)
	}
	out := slices.Clone(day)
	for i, it := range out {
		if start(it).Valid() {
			out[i], ordered = ordered[0], ordered[1:]
		}
	}
	return out
}

// PlaceByClock puts each of the items that has a time where it falls among
// the timed items of its day.
func (s *Service) PlaceByClock(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		items, err := d.find(itemIDs)
		if err != nil {
			return err
		}
		d.byClock(items)
		return nil
	})
}

// byClock moves each of items that has a time to the nearest place in its day
// that is after every timed item that starts before it and before every one
// that starts after. Nothing else changes places, and an item already in such
// a place stays. Where the day's own timed items are out of order, it goes
// after the last that starts before it.
func (d *planDraft) byClock(items []*draftItem) {
	start := func(it *draftItem) clock.Time { return ItemTimes(d.trip, it.row).Start }
	var order []*draftItem
	// An item still to be placed is no guide to where another goes.
	waiting := make(map[*draftItem]bool)
	for _, it := range items {
		if it.day >= 1 && start(it).Valid() {
			order = append(order, it)
			waiting[it] = true
		}
	}
	slices.SortStableFunc(order, func(a, b *draftItem) int {
		return cmp.Compare(start(a).Minute(), start(b).Minute())
	})
	for _, it := range order {
		delete(waiting, it)
		at := slices.Index(d.days[it.day], it)
		d.take(it)
		others := d.days[it.day]
		first, last := 0, len(others)
		for i, other := range others {
			switch theirs := start(other); {
			case !theirs.Valid() || waiting[other]:
			case theirs.Minute() < start(it).Minute():
				first = i + 1
			case theirs.Minute() > start(it).Minute():
				last = min(last, i)
			}
		}
		d.days[it.day] = slices.Insert(others, max(first, min(at, last)), it)
	}
}

// arrived is the planned items among moving that came from another day.
func arrived(moving []*draftItem) []*draftItem {
	var from []*draftItem
	for _, it := range moving {
		if it.day != it.wasDay && !it.row.BookingID.Valid {
			from = append(from, it)
		}
	}
	return from
}
