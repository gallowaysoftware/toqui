package handlers

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// placeBeside is where a new item goes when it was sent with after or before.
type placeBeside struct {
	anchor uuid.UUID
	after  bool
}

// resolveBeside gives each item sent with after or before the day of the item
// it names, and returns the answer to give when one of them cannot be placed.
func (t *CreateItineraryTool) resolveBeside(ctx context.Context, tripID uuid.UUID, items []createItineraryItemArg) map[string]any {
	if !slices.ContainsFunc(items, func(it createItineraryItemArg) bool { return it.besideRef != "" }) {
		return nil
	}
	refused := func(why string) map[string]any {
		return map[string]any{
			"error":               "invalid_place",
			"newly_created_count": 0,
			"persisted":           false,
			"message":             "NOTHING WAS ADDED. " + why + " Do NOT tell the user you added anything.",
		}
	}
	plan, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.callerID, tripID)
	if err != nil {
		slog.Warn("create_itinerary_items: could not read the plan to place items in", "trip_id", tripID, "error", err)
		problem := planEditProblem(err, "ADDED")
		problem["newly_created_count"], problem["persisted"] = 0, false
		return problem
	}
	for i := range items {
		it := &items[i]
		if it.besideRef == "" {
			continue
		}
		anchor, refusal := besideAnchor(plan, it.besideRef, it.DayNumber, it.DayNumber >= 1)
		if refusal != "" {
			return refused(refusal)
		}
		day := planItemDay(anchor)
		if day < 1 {
			return refused("The item given as after or before has no day itself (it is unscheduled), so nothing can go next to it: send day_number instead.")
		}
		it.DayNumber = day
		it.beside = placeBeside{anchor: anchor.ID, after: it.besideAfter}
	}
	return nil
}

// moveBeside puts the created items that name a neighbour next to it, and
// returns the plan after that, nil when none does, and what the clock kept
// from going there. They are saved already: one that cannot be placed stays
// where it is.
func (t *CreateItineraryTool) moveBeside(ctx context.Context, tripID uuid.UUID, created []itineraryItemWithLocation) (plan []dbgen.ItineraryItem, note string) {
	together := make(map[placeBeside][]uuid.UUID)
	var order []placeBeside
	for _, c := range created {
		if c.beside.anchor == uuid.Nil {
			continue
		}
		if together[c.beside] == nil {
			order = append(order, c.beside)
		}
		together[c.beside] = append(together[c.beside], c.item.ID)
	}
	var kept []dbgen.ItineraryItem
	for _, where := range order {
		edit, err := t.tripSvc.MoveItineraryItemsBeside(ctx, t.callerID, tripID, together[where], where.anchor, where.after)
		if err != nil {
			slog.Warn("create_itinerary_items: could not place items next to another", "trip_id", tripID, "error", err)
			note = " Some items are saved but could not be put next to the item you named: say where plan_now shows them."
			continue
		}
		plan = edit.Plan
		kept = append(kept, edit.ByClock...)
	}
	change := "edit_itinerary_items"
	if t.tripIDProvider != nil {
		change = ""
	}
	if said := byClockNote(plan, kept, change); said != "" {
		note += " " + said
	}
	return plan, note
}
