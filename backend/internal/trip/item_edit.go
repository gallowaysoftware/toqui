package trip

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

var ErrCurrencyWithoutCost = errors.New("a currency needs a cost")

// ItemEdit says what is to be different about one item. A nil field stays as
// it is; an empty one is taken away.
type ItemEdit struct {
	ItemID uuid.UUID
	// A new start alone takes the end along, so that the item is as long as it
	// was; no start is no end either.
	Start, End *clock.Time
	// Title is never empty.
	Title, Description, Type, Place *string
	// AddToDescription goes on a line of its own after what is there.
	AddToDescription string
	// No cost is no currency either.
	Cost     *pgtype.Int8
	Currency *string
}

// ofBooking reports whether e changes something an item that stands for a
// booking has from it. Such an item's cost is the plan's own, and so is a
// note after what the booking says.
func (e ItemEdit) ofBooking() bool {
	return e.Start != nil || e.End != nil || e.Title != nil || e.Description != nil || e.Type != nil || e.Place != nil
}

func (e ItemEdit) times(was Times) (Times, error) {
	now := was
	if e.Start != nil {
		now.Start = *e.Start
		if now.Start.Valid() && was.Start.Valid() && was.End.Valid() {
			now.End = clock.Of(was.End.Minute() + now.Start.Minute() - was.Start.Minute())
		}
	}
	if e.End != nil {
		now.End = *e.End
	} else if !now.Start.Valid() {
		now.End = clock.Time{}
	}
	return now, now.Check()
}

func (e ItemEdit) apply(tr dbgen.Trip, row dbgen.ItineraryItem) (dbgen.ItineraryItem, error) {
	if e.Start != nil || e.End != nil {
		if e.End == nil && e.Start.Valid() {
			e.End = endOfInstants(row, *e.Start)
		}
		times, err := e.times(ItemTimes(tr, row))
		if err != nil {
			return row, err
		}
		row.LocalStartTime, row.LocalEndTime = times.Start, times.End
		row.StartTime, row.EndTime, row.Timezone = pgtype.Timestamptz{}, pgtype.Timestamptz{}, pgtype.Text{}
	}
	for _, field := range []struct {
		to   *string
		text *pgtype.Text
	}{{e.Title, &row.Title}, {e.Description, &row.Description}, {e.Type, &row.Type}, {e.Place, &row.LocationName}} {
		if field.to != nil {
			*field.text = textFromString(*field.to)
		}
	}
	// A model that sends a call again must not add the text twice.
	if was := row.Description.String; was == "" {
		row.Description = textFromString(cmp.Or(e.AddToDescription, was))
	} else if e.AddToDescription != "" && !strings.Contains("\n"+was+"\n", "\n"+e.AddToDescription+"\n") {
		row.Description = textFromString(was + "\n" + e.AddToDescription)
	}
	if e.Cost != nil {
		row.EstimatedCostCents = *e.Cost
		if !e.Cost.Valid {
			row.CostCurrency = pgtype.Text{}
		}
	}
	if e.Currency != nil {
		if !row.EstimatedCostCents.Valid {
			return row, ErrCurrencyWithoutCost
		}
		row.CostCurrency = textFromString(*e.Currency)
	}
	return row, nil
}

// endOfInstants is the end that keeps an item as long as the instants a
// deleted booking left it say, or nil: with none, or with a day or more
// between them, which a clock cannot show.
func endOfInstants(row dbgen.ItineraryItem, start clock.Time) *clock.Time {
	if row.LocalStartTime.Valid() || !row.StartTime.Valid || !row.EndTime.Valid {
		return nil
	}
	length := int(row.EndTime.Time.Sub(row.StartTime.Time).Minutes())
	if length < 1 || length >= 24*60 {
		return nil
	}
	end := clock.Of(start.Minute() + length)
	return &end
}

// ItemEditError is an edit that cannot be made, and the item it was for.
type ItemEditError struct {
	Item dbgen.ItineraryItem
	Err  error
}

func (e *ItemEditError) Error() string { return fmt.Sprintf("item %s: %v", e.Item.ID, e.Err) }
func (e *ItemEditError) Unwrap() error { return e.Err }

// EditedItem is an item an edit changed, as it is stored now and as it was.
type EditedItem struct{ Item, Was dbgen.ItineraryItem }

// EditItineraryItems changes items where they are: each keeps its id, its day
// and every field its edit does not name. One given a time goes where its
// start falls among the timed items of its day. An item that stands for a
// booking is left as it is, whole, when its edit names something it has from
// the booking, and returned in PlanEdit.Booked. An edit that cannot be made
// refuses the whole call.
func (s *Service) EditItineraryItems(ctx context.Context, userID, tripID uuid.UUID, edits []ItemEdit) (*PlanEdit, error) {
	return s.editPlan(ctx, userID, tripID, func(d *planDraft) error { return d.editItems(edits) })
}

type itemEditing struct {
	it  *draftItem
	was dbgen.ItineraryItem
}

func (e itemEditing) changed() bool {
	now := e.it.row
	return now.Title != e.was.Title || now.Description != e.was.Description || now.Type != e.was.Type ||
		now.LocationName != e.was.LocationName || now.EstimatedCostCents != e.was.EstimatedCostCents ||
		now.CostCurrency != e.was.CostCurrency || e.retimed()
}

func (e itemEditing) retimed() bool {
	now := e.it.row
	return now.LocalStartTime != e.was.LocalStartTime || now.LocalEndTime != e.was.LocalEndTime || now.StartTime.Valid != e.was.StartTime.Valid
}

func (d *planDraft) editItems(edits []ItemEdit) error {
	var retimed []*draftItem
	for _, e := range edits {
		found, err := d.find([]uuid.UUID{e.ItemID})
		if err != nil {
			return err
		}
		it := found[0]
		d.touched[it.day] = true
		if it.row.BookingID.Valid && e.ofBooking() {
			d.booked = append(d.booked, it)
			continue
		}
		editing := itemEditing{it: it, was: it.row}
		if it.row, err = e.apply(d.trip, it.row); err != nil {
			return &ItemEditError{Item: editing.was, Err: err}
		}
		d.edited = append(d.edited, editing)
		if editing.retimed() {
			retimed = append(retimed, it)
		}
	}
	d.settle(retimed, nil)
	return nil
}

func writeItemEdits(ctx context.Context, q *dbgen.Queries, tripID uuid.UUID, edited []EditedItem) error {
	for _, e := range edited {
		n, err := q.EditItineraryItem(ctx, dbgen.EditItineraryItemParams{
			ID:                 e.Item.ID,
			TripID:             tripID,
			BookingID:          e.Was.BookingID,
			Title:              e.Item.Title,
			Description:        e.Item.Description,
			Type:               e.Item.Type,
			LocationName:       e.Item.LocationName,
			EstimatedCostCents: e.Item.EstimatedCostCents,
			CostCurrency:       e.Item.CostCurrency,
			LocalStartTime:     e.Item.LocalStartTime,
			LocalEndTime:       e.Item.LocalEndTime,
			Retimed:            e.Was.StartTime.Valid && !e.Item.StartTime.Valid,
		})
		if err != nil {
			return planWriteErr("edit itinerary item", err)
		}
		if n != 1 {
			return ErrPlanChangedUnderneath
		}
	}
	return nil
}
