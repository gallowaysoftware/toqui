package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

// DeleteItineraryTool removes items from the chat's own trip: the ones named
// by ref, and everything on the days named. It never matches by title: a
// title names every item that shares it, on every day.
type DeleteItineraryTool struct {
	tripSvc planEditor
	tripID  uuid.UUID
	userID  uuid.UUID
	turn    *planTurn
}

type deleteItineraryArgs struct {
	Items []string
	Days  []int
}

func readDeleteArgs(args json.RawMessage) (deleteItineraryArgs, error) {
	var params deleteItineraryArgs
	fields, err := readPlanArgs(args)
	if err != nil {
		return params, err
	}
	if params.Items, err = refListArg("items", fields["items"]); err != nil {
		return params, err
	}
	params.Days, err = wholeListArg("days", fields["days"])
	return params, err
}

func NewDeleteItineraryTool(tripSvc planEditor, tripID, userID uuid.UUID) *DeleteItineraryTool {
	return &DeleteItineraryTool{tripSvc: tripSvc, tripID: tripID, userID: userID}
}

func (t *DeleteItineraryTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "delete_itinerary_items",
		Description: "Remove items from the current trip's plan. Name each item by its ref, the code in square brackets in front of it in the itinerary (a ref removes exactly that one item), or give days to clear whole days in one call. Clearing a day removes everything on it except booked items, which stay unless you name them by ref. To replace what is on a day, clear the day first and add the new items afterwards. Never use this to move or change an item: moving is move_itinerary_items, changing is edit_itinerary_items.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"items": {
					"type": "array",
					"description": "Refs of the items to remove, e.g. [\"3a20af00\", \"88c9dee7\"]. Titles are not accepted.",
					"items": {"type": "string"}
				},
				"days": {
					"type": "array",
					"description": "Day numbers to clear, e.g. [7] removes everything on Day 7.",
					"items": {"type": "integer"}
				}
			}
		}`),
	}
}

func (t *DeleteItineraryTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	params, err := readDeleteArgs(args)
	if err != nil {
		return planResultJSON(map[string]any{
			"error":         "invalid_arguments",
			"removed_count": 0,
			"message":       "NOTHING WAS REMOVED. " + argsProblem(err) + ".",
		})
	}

	items, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.userID, t.tripID)
	if err != nil {
		slog.Warn("delete_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "REMOVED"))
	}
	ids, problems := resolvePlanRefs(items, params.Items)

	if len(ids) == 0 && len(params.Days) == 0 {
		code, message := "no_items_specified", "NOTHING WAS REMOVED. Give items (the refs of the items to remove) or days (the day numbers to clear). Titles are not accepted."
		if len(problems) > 0 {
			code, message = "no_such_item", "NOTHING WAS REMOVED. "+strings.Join(problems, ". ")+"."
		}
		return planResultJSON(map[string]any{
			"error":         code,
			"removed_count": 0,
			"plan_now":      planAsItIs(ctx, t.tripSvc, t.userID, t.tripID, items),
			"message":       message + " " + planNowWhole,
		})
	}

	edit, err := t.tripSvc.RemoveItineraryItems(ctx, t.userID, t.tripID, ids, params.Days, t.turn.placedSoFar())
	if err != nil {
		slog.Warn("delete_itinerary_items: remove failed", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "REMOVED"))
	}
	slog.Info("itinerary items deleted via chat", "count", len(edit.Removed), "trip_id", t.tripID)

	result := planEditResult(edit, len(problems) > 0)
	result["removed_count"] = len(edit.Removed)

	var message []string
	if len(edit.Removed) == 0 {
		message = append(message, "NOTHING WAS REMOVED: there was nothing to remove there.")
	} else {
		message = append(message, fmt.Sprintf("Removed %s; removed lists each one. If the traveler did not ask for one of them to go, say in your reply that it is gone.", plural(len(edit.Removed), "item", "items")))
	}
	if len(edit.Booked) > 0 {
		message = append(message, fmt.Sprintf("%s stayed (left_in_place). %s", plural(len(edit.Booked), "booked item", "booked items"), bookedStay))
	}
	if len(edit.Kept) > 0 {
		message = append(message, fmt.Sprintf("%s stayed (left_in_place). %s", plural(len(edit.Kept), "item", "items"), placedStay))
	}
	if len(problems) > 0 {
		result["not_found"] = problems
		message = append(message, "NOT DONE: "+strings.Join(problems, ". ")+".")
	}
	message = append(message, planNowNote(len(problems) > 0))
	result["message"] = strings.Join(message, " ")
	return planResultJSON(result)
}
