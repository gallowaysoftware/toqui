package trip

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// SeatNewItems settles the days that items just created have joined, and
// numbers them 1..n: creation stores the position it is given, which an item
// of the day may already have. An item with a time goes where that falls among
// the day's timed items, and one without goes to the position it was stored
// with, moving what is there down. Items no longer on the trip are passed over.
func (s *Service) SeatNewItems(ctx context.Context, userID, tripID uuid.UUID, created []uuid.UUID) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error {
		d.seat(created)
		return nil
	}, created...)
}

func (d *planDraft) seat(created []uuid.UUID) {
	var timed, untimed []*draftItem
	for _, id := range created {
		it := d.byID[id]
		if it == nil || it.day < 1 {
			continue
		}
		d.take(it)
		if startClock(it.row).Valid() {
			timed = append(timed, it)
		} else {
			untimed = append(untimed, it)
		}
	}
	// The untimed last: the clock can move the others off the place they were
	// sent to, and with them whatever was placed around them.
	d.atPositions(timed)
	d.settle(timed, nil)
	d.atPositions(untimed)
	d.named = append(d.named, timed...)
	d.named = append(d.named, untimed...)
}

// atPositions puts items that are on no day's list where their stored
// positions say, those with the same one in the order given.
func (d *planDraft) atPositions(items []*draftItem) {
	slices.SortStableFunc(items, func(a, b *draftItem) int {
		return cmp.Or(cmp.Compare(a.day, b.day), cmp.Compare(position(a.row), position(b.row)))
	})
	next := make(map[int]int)
	for _, it := range items {
		held := d.days[it.day]
		at, placed := next[it.day]
		if !placed {
			// Position 0 is a booking's own item that was never placed: it
			// comes first in its day.
			for at < len(held) && held[at].row.OrderInDay.Valid && position(held[at].row) < 1 {
				at++
			}
		}
		at = min(max(at, position(it.row)-1), len(held))
		d.days[it.day] = slices.Insert(held, at, it)
		next[it.day] = at + 1
	}
}

func position(row dbgen.ItineraryItem) int {
	return int(row.OrderInDay.Int32)
}
