package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// MoveItineraryTool moves items of the chat's own trip to a day: the ones
// named by ref, or everything on a run of days, so that a rearranged week is
// one call and never a plan deleted and typed out again. Its moves are
// trip.Service's, the ones the ReorderItineraryItem RPC makes, so it lets
// through whoever the RPC does.
type MoveItineraryTool struct {
	tripSvc planEditor
	tripID  uuid.UUID
	userID  uuid.UUID
	turn    *planTurn
}

type moveItineraryArgs struct {
	Items    []string
	FromDay  int
	DayCount int
	ToDay    int
	Position int
	Existing string
	// Beside is the ref of the item to go next to, and After which side.
	Beside string
	After  bool
	// JourneyBetween is refs, or the one entry "none".
	JourneyBetween []string
	// hasToDay and hasFromDay tell an argument that was sent as 0 from one
	// that was left out.
	hasToDay, hasFromDay bool
}

func readMoveArgs(args json.RawMessage) (moveItineraryArgs, error) {
	var params moveItineraryArgs
	fields, err := readPlanArgs(args)
	if err != nil {
		return params, err
	}
	_, params.hasToDay = fields["to_day"]
	_, params.hasFromDay = fields["from_day"]
	if params.Items, err = refListArg("items", fields["items"]); err != nil {
		return params, err
	}
	for name, into := range map[string]*int{
		"from_day": &params.FromDay, "day_count": &params.DayCount, "to_day": &params.ToDay, "position": &params.Position,
	} {
		if *into, err = wholeArg(name, fields[name]); err != nil {
			return params, err
		}
	}
	if params.Existing, err = textArg("existing", fields["existing"]); err != nil {
		return params, err
	}
	if params.JourneyBetween, err = refListArg("journey_between", fields["journey_between"]); err != nil {
		return params, err
	}
	if params.Beside, params.After, err = besideArgs("", fields["after"], fields["before"]); err != nil {
		return params, err
	}
	if params.Beside != "" && params.Position != 0 {
		return params, &argProblem{"position cannot be given with after or before: leave position out"}
	}
	return params, nil
}

var displacedByName = map[string]trip.Displaced{
	"":       trip.DisplacedStay,
	"keep":   trip.DisplacedStay,
	"swap":   trip.DisplacedSwap,
	"remove": trip.DisplacedRemove,
}

func NewMoveItineraryTool(tripSvc planEditor, tripID, userID uuid.UUID) *MoveItineraryTool {
	return &MoveItineraryTool{tripSvc: tripSvc, tripID: tripID, userID: userID}
}

func (t *MoveItineraryTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "move_itinerary_items",
		Description: "Move items of the current trip's plan to another day, swap days, or put a day's items in a new order. What moves is either items, the refs of single items (the codes in square brackets in front of them in the itinerary), or from_day, everything on that day (with day_count, a run of consecutive days: from_day 1, to_day 5, day_count 4 is Days 1-4 onto Days 5-8). When the traveler names one thing (\"move the hike\"), move that item by its ref and leave the rest of its day where it is; from_day is for when they mean the whole day. It lands on to_day in order, after what that day already holds. When the traveler says next to what (\"put the market after the tea ceremony\", \"the walk should come before dinner\"), make ONE call with the items that move and after or before, the ref of the item they named: they go directly next to it, on its day, and everything else keeps its order. An item with a time keeps it and stays in the order of the clock among that day's timed items. To change anything but the day and the order use edit_itinerary_items. existing is what happens to what to_day already holds, and is needed with from_day when the days moved onto hold anything. \"keep\", the default for items: it stays and the day then holds both, which is what \"move day 2 to day 5\" means; a day can hold any number of items, so never swap or remove just to make room. \"swap\": the traveler asked to swap, flip or trade days (\"swap day 2 and day 7\", \"Kyoto first, then Tokyo\"); ONE call with from_day swaps both ways, so never make a second call for the way back, and when the two parts are not the same length give the part that should come first: from_day 4, to_day 1, day_count 5 puts Days 4-8 on Days 1-5 and Days 1-3 after them. \"remove\": the traveler asked to drop or replace what was there (\"move the hike to day 7 and drop whatever was there\"); it is deleted. To reorder a day, send all of its items in the new order with to_day set to that day. A whole-day move leaves booked items where they are. Never delete and re-create an item to move it.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"items": {
					"type": "array",
					"description": "Refs of the items to move, in the order they should appear, e.g. [\"3a20af00\", \"88c9dee7\"]. Titles are not accepted. Leave it out when moving whole days with from_day.",
					"items": {"type": "string"}
				},
				"from_day": {
					"type": "integer",
					"description": "Move everything on this day, instead of naming items."
				},
				"day_count": {
					"type": "integer",
					"description": "With from_day: how many consecutive days to move. Leave it out for one day."
				},
				"to_day": {
					"type": "integer",
					"description": "Day number to move to (1 is the first day of the trip). Required unless after or before is given, which mean that item's day. With day_count, the day the first day of the run moves to."
				},
				"after": {
					"type": "string",
					"description": "With items: the ref of the item on the plan they go directly after. For \"put X after Y\", items is X and after is Y."
				},
				"before": {
					"type": "string",
					"description": "With items: the ref of the item on the plan they go directly before. For \"X before Y\", items is X and before is Y. Give one of after, before and position at most."
				},
				"position": {
					"type": "integer",
					"description": "With items: where on to_day the first of them goes, 1 being first (\"first thing on day 3\"). For next to another item use after or before. Leave it out to put them after what the day already holds, or by their times if they have them. Items that have a time are always shown in the order of the clock, whatever position they are given."
				},
				"existing": {
					"type": "string",
					"enum": ["keep", "swap", "remove"],
					"description": "What happens to the items to_day already holds. Always give it with from_day when the days moved onto hold anything: without it nothing is moved. keep (the default for items): they stay, and the day holds both. swap: only when the traveler's own words ask to swap, flip or trade days; they move to from_day in this same call, and nothing is removed. remove: only when the traveler's own words ask to drop, clear or replace what is there; they are deleted."
				},
				"journey_between": {
					"type": "array",
					"description": "Send it only when an answer of this tool asked for it, the way that answer says.",
					"items": {"type": "string"}
				}
			}
		}`),
	}
}

func (t *MoveItineraryTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	params, err := readMoveArgs(args)
	if err != nil {
		return moveRefused("invalid_arguments", argsProblem(err)+".")
	}
	displaced, known := displacedByName[strings.ToLower(strings.TrimSpace(params.Existing))]
	switch {
	case params.Beside != "" && len(params.Items) == 0:
		return moveRefused("no_items_specified", "after and before place single items: give items, the refs of the ones to move.")
	case params.Beside != "" && displaced != trip.DisplacedStay:
		return moveRefused("invalid_existing", `after and before put items next to one that stays, so existing can only be "keep" with them.`)
	case !params.hasToDay && params.Beside == "":
		return moveRefused("missing_to_day", "to_day is required: the day number to move to, where 1 is the first day of the trip. To put items next to another one, give after or before instead.")
	case !known:
		return moveRefused("invalid_existing", `existing must be "keep", "swap" or "remove".`)
	}
	if len(params.Items) == 0 {
		return t.moveDays(ctx, params, displaced)
	}
	return t.moveItems(ctx, params, displaced)
}

func moveRefused(code, why string) (json.RawMessage, error) {
	return planResultJSON(map[string]any{
		"error":       code,
		"moved_count": 0,
		"message":     "NOTHING WAS MOVED. " + why,
	})
}

// offTheirBookedDay are the items that a call takes from the day they are booked
// for: asked to "move the train to Sunday" the model did, and the plan had a train
// on a day it is not booked for.
func (t *MoveItineraryTool) offTheirBookedDay(ctx context.Context, items []dbgen.ItineraryItem, ids []uuid.UUID, params moveItineraryArgs) (off []dbgen.ItineraryItem) {
	to := params.ToDay
	if params.Beside != "" {
		anchor, refusal := besideAnchor(items, params.Beside, params.ToDay, params.hasToDay)
		if refusal != "" {
			return nil
		}
		to = planItemDay(anchor)
	}
	for _, it := range items {
		if it.BookingID.Valid && it.BookingDate.Valid && slices.Contains(ids, it.ID) && planItemDay(it) != to {
			off = append(off, it)
		}
	}
	if len(off) == 0 {
		return nil
	}
	tr, err := t.tripSvc.GetByIDOrCollaborator(ctx, t.userID, t.tripID)
	if err != nil || !tr.StartDate.Valid {
		return nil
	}
	return slices.DeleteFunc(off, func(it dbgen.ItineraryItem) bool {
		return tripDays(&tr.StartDate.Time, &it.BookingDate.Time) != planItemDay(it)
	})
}

func (t *MoveItineraryTool) moveItems(ctx context.Context, params moveItineraryArgs, displaced trip.Displaced) (json.RawMessage, error) {
	if displaced == trip.DisplacedSwap {
		return moveRefused("swap_needs_from_day", `existing "swap" trades whole days: give from_day in place of items, or move the items with existing "keep".`)
	}
	items, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.userID, t.tripID)
	if err != nil {
		slog.Warn("move_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "MOVED"))
	}
	ids, problems := resolvePlanRefs(items, params.Items)
	if len(ids) == 0 {
		return planResultJSON(map[string]any{
			"error":       "no_such_item",
			"moved_count": 0,
			"plan_now":    planAsItIs(ctx, t.tripSvc, t.userID, t.tripID, items),
			"message":     "NOTHING WAS MOVED. " + strings.Join(problems, ". ") + ". " + planNowWhole,
		})
	}
	// With a ref that names nothing the call is not what the model meant, and
	// what it would delete is not either.
	if len(problems) > 0 && displaced == trip.DisplacedRemove {
		return planResultJSON(map[string]any{
			"error":       "no_such_item",
			"moved_count": 0,
			"plan_now":    planAsItIs(ctx, t.tripSvc, t.userID, t.tripID, items),
			"message":     "NOTHING WAS MOVED OR REMOVED. " + strings.Join(problems, ". ") + ". " + planNowWhole,
		})
	}

	if off := t.offTheirBookedDay(ctx, items, ids, params); t.turn.holdsBooked(off, chat.ModelCall(ctx)) {
		slog.Info("plan change held", "booked", len(off), "tool", "move_itinerary_items")
		var titles []string
		for _, it := range off {
			titles = append(titles, fmt.Sprintf("%q", sanitizeForPrompt(it.Title.String, planTitleLen)))
		}
		rest := ""
		if len(off) < len(ids) {
			rest = " Make the call again now for the other items alone."
		}
		return planResultJSON(map[string]any{
			"status":      chat.HeldBookedStatus,
			"moved_count": 0,
			"message": "NOTHING WAS MOVED: booked for the day it is on: " + strings.Join(titles, ", ") + ". Moving it here does not change the booking: the plan would show it on a day it is not." + chat.ForThisTurn +
				"tell the traveler that this has to be changed with whoever it is booked with, and that the plan follows once they forward the new confirmation or edit the booking." + rest + " Only if they say that the booking itself is changed already, make the same call again now.",
		})
	}

	var edit *trip.PlanEdit
	if params.Beside != "" {
		anchor, refusal := besideAnchor(items, params.Beside, params.ToDay, params.hasToDay)
		if refusal != "" {
			return planResultJSON(map[string]any{
				"error":       "invalid_place",
				"moved_count": 0,
				"plan_now":    planAsItIs(ctx, t.tripSvc, t.userID, t.tripID, items),
				"message":     "NOTHING WAS MOVED. " + refusal + " " + planNowWhole,
			})
		}
		params.ToDay = planItemDay(anchor)
		edit, err = t.tripSvc.MoveItineraryItemsBeside(ctx, t.userID, t.tripID, ids, anchor.ID, params.After)
	} else {
		edit, err = t.tripSvc.MoveItineraryItems(ctx, t.userID, t.tripID, ids, params.ToDay, params.Position, displaced)
	}
	if err != nil {
		slog.Warn("move_itinerary_items: move failed", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "MOVED"))
	}
	t.turn.moved(edit.Moved)

	result := planEditResult(edit, len(problems) > 0)
	result["moved_count"] = len(edit.Moved)

	var message []string
	if len(edit.Moved) == 0 {
		message = append(message, "NOTHING WAS MOVED.")
	} else {
		message = append(message, fmt.Sprintf("Moved %s to Day %d; moved lists each one.", plural(len(edit.Moved), "item", "items"), params.ToDay))
	}
	if len(edit.Unchanged) > 0 {
		message = append(message, fmt.Sprintf("%s already there and did not move (unchanged).", plural(len(edit.Unchanged), "item was", "items were")))
	}
	if note := byClockNote(edit.Plan, edit.ByClock, "edit_itinerary_items"); note != "" {
		message = append(message, note)
	}
	message = append(message, displacedNote(result, edit, displaced, fmt.Sprintf("Day %d", params.ToDay))...)
	if len(problems) > 0 {
		result["not_found"] = problems
		message = append(message, "NOT DONE: "+strings.Join(problems, ". ")+".")
	}
	if params.hasFromDay {
		message = append(message, "from_day was ignored because items were given: only the items named were moved.")
	}
	message = append(message, planNowNote(len(problems) > 0))
	result["message"] = strings.Join(message, " ")
	return planResultJSON(result)
}

// besideAnchor finds the item to go next to, or says why there is none to use.
// A day sent with it that is not its day is refused: one of the two is wrong.
func besideAnchor(items []dbgen.ItineraryItem, ref string, day int, hasDay bool) (anchor dbgen.ItineraryItem, refusal string) {
	ids, problems := resolvePlanRefs(items, []string{ref})
	if len(ids) != 1 {
		return anchor, "The item to go after or before was not found: " + strings.Join(problems, ". ") + "."
	}
	anchor = items[slices.IndexFunc(items, func(it dbgen.ItineraryItem) bool { return it.ID == ids[0] })]
	if on := planItemDay(anchor); hasDay && on >= 1 && day != on {
		return anchor, fmt.Sprintf("%q, the item to go after or before, is on Day %d, not Day %d: leave the day out to go next to it, or leave it out to go to Day %d.", planTitle(anchor), on, day, day)
	}
	return anchor, ""
}

var (
	aWholeDay = regexp.MustCompile(`\b(?:everything|(?:whole|entire) day|all of|and the rest)\b` +
		`|\b(?:move|shift|push|bring|put|swap|switch|flip|trade|exchange) (?:all )?day \d+(?: (?:to|onto|and|with|for)\b|[.,!?]|$)|\bday \d+ (?:and|with|for) (?:day )?\d+(?: (?:should|to|so)\b|[.,!?]|$)`)
	// itsDay is what follows the title in "move the hike day", and not in "the hike, day 5".
	itsDay = regexp.MustCompile(`^day(?:$|[^\pL\pN ]| \D)`)
	// notAllOfIt is in "move the hike, everything else stays", where the day must not go.
	notAllOfIt = regexp.MustCompile(`\b(?:but|except|else|apart|leave|leaving|keep|keeping|stays?)\b`)
	aRide      = regexp.MustCompile(`\b(?:flight|train|ferry|bus)\b`)
)

// isNamedIn reports whether a message, as normalizeTitle leaves it, has the title
// of an item, or calls a booked ride by its kind.
func isNamedIn(said string, it dbgen.ItineraryItem) bool {
	title := normalizeTitle(it.Title.String)
	if len(title) >= 4 {
		for _, m := range regexp.MustCompile(`(?:^|[^\pL\pN])`+regexp.QuoteMeta(title)+`(?:$|[^\pL\pN])`).FindAllStringIndex(said, -1) {
			if !itsDay.MatchString(said[m[1]:]) {
				return true
			}
		}
	}
	ride := aRide.FindString(title)
	return it.BookingID.Valid && ride != "" && slices.Contains(aRide.FindAllString(said, -1), ride)
}

// heldForTheItemNamed holds, once a turn, the move of a day where the message names
// something on it and the day has more: asked to swap two items the model swapped
// their days, and asked to move a booked train it moved what else was on that day.
func (t *MoveItineraryTool) heldForTheItemNamed(ctx context.Context, params moveItineraryArgs, displaced trip.Displaced) (json.RawMessage, error) {
	if t.turn == nil {
		return nil, nil
	}
	said := normalizeTitle(t.turn.said)
	if aWholeDay.MatchString(said) && !notAllOfIt.MatchString(said) {
		return nil, nil
	}
	items, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.userID, t.tripID)
	if err != nil {
		slog.Warn("move_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "MOVED"))
	}
	refs := planRefs(items)
	var calls []string
	more := false
	for _, way := range [][2]int{{params.FromDay, params.ToDay}, {params.ToDay, params.FromDay}} {
		if way[0] != params.FromDay && displaced != trip.DisplacedSwap {
			continue
		}
		var named, titles []string
		for _, it := range items {
			switch {
			case planItemDay(it) != way[0]:
			case isNamedIn(said, it):
				named, titles = append(named, fmt.Sprintf("%q", refs[it.ID])), append(titles, fmt.Sprintf("%q", planTitle(it)))
			case !it.BookingID.Valid:
				more = true
			}
		}
		if len(named) > 0 {
			calls = append(calls, fmt.Sprintf("items [%s] and to_day %d for %s", strings.Join(named, ", "), way[1], strings.Join(titles, ", ")))
		}
	}
	if len(calls) == 0 || !more || !t.turn.holdsDay(chat.ModelCall(ctx)) {
		return nil, nil
	}
	also := ""
	switch {
	case displaced == trip.DisplacedSwap && len(calls) == 1:
		also = " If something is to come back in its place, move that with a call of its own."
	case displaced == trip.DisplacedRemove:
		also = ` Send existing "remove" with it, if what is there now is to go.`
	}
	slog.Info("plan change held", "whole_day", params.FromDay, "tool", "move_itinerary_items")
	return planResultJSON(map[string]any{
		"status":      chat.HeldWholeDayStatus,
		"moved_count": 0,
		"message": "NOTHING WAS MOVED: the traveler named single items, and this call moves what else is planned on that day." + chat.ForThisTurn +
			"if they mean only what they named, move that alone, leaving from_day out: call now with " + strings.Join(calls, ", and once more with ") +
			". Add the refs of anything else they named, and leave out what is to stay." + also + " If they mean the whole day, make the same call again now.",
	})
}

func (t *MoveItineraryTool) moveDays(ctx context.Context, params moveItineraryArgs, displaced trip.Displaced) (json.RawMessage, error) {
	count := min(max(params.DayCount, 1), math.MaxInt32)
	switch {
	case !params.hasFromDay:
		return moveRefused("nothing_to_move", "Give items (the refs of the items to move) or from_day (to move everything on a day). Titles are not accepted.")
	case params.FromDay == params.ToDay:
		return moveRefused("same_day", "from_day and to_day are the same day.")
	}

	if count == 1 {
		if result, err := t.heldForTheItemNamed(ctx, params, displaced); result != nil || err != nil {
			return result, err
		}
	}
	if strings.TrimSpace(params.Existing) == "" {
		displaced = trip.DisplacedAsk
	}
	between, err := t.journeysNamed(ctx, params.JourneyBetween, displaced)
	if err != nil {
		slog.Warn("move_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "MOVED"))
	}
	from, to := daySpan(params.FromDay, params.FromDay+count-1), daySpan(params.ToDay, params.ToDay+count-1)
	edit, err := t.tripSvc.MoveItineraryDays(ctx, t.userID, t.tripID, params.FromDay, params.ToDay, count, displaced, between)
	if err != nil {
		slog.Warn("move_itinerary_items: day move failed", "error", err, "trip_id", t.tripID)
		problem := planEditProblem(err, "MOVED")
		var empty *trip.NothingToMoveError
		if errors.As(err, &empty) && displaced == trip.DisplacedSwap {
			again := fmt.Sprintf("from_day %d and to_day %d", params.ToDay, params.FromDay)
			if count > 1 {
				again = fmt.Sprintf("from_day %d, to_day %d and day_count %d", params.ToDay, params.FromDay, count)
			}
			problem["message"] = fmt.Sprintf("%s If the traveler wants %s moved to %s, call again with %s.", problem["message"], to, from, again)
		}
		return planResultJSON(problem)
	}
	t.turn.moved(edit.Moved)

	result := planEditResult(edit, false)
	result["moved_count"] = len(edit.Moved)

	var message []string
	switch {
	case len(edit.Moved) == 0:
		message = append(message, fmt.Sprintf("NOTHING WAS MOVED: there was nothing to move on %s.", from))
	case displaced == trip.DisplacedSwap && cameBack(edit.Moved, params.FromDay, count):
		first, last, shift := trip.SwappedDays(params.FromDay, params.ToDay, count)
		message = append(message, fmt.Sprintf("Moved %s: %s went to %s and %s went to %s, and nothing was removed; moved lists each one.",
			plural(len(edit.Moved), "item", "items"), from, to, daySpan(first, last), daySpan(first+shift, last+shift)))
	case displaced == trip.DisplacedSwap:
		message = append(message, fmt.Sprintf("Moved %s from %s to %s; %s held nothing to move back, and nothing was removed; moved lists each one.",
			plural(len(edit.Moved), "item", "items"), from, to, to))
	default:
		message = append(message, fmt.Sprintf("Moved %s from %s to %s; moved lists each one.", plural(len(edit.Moved), "item", "items"), from, to))
	}
	if displaced == trip.DisplacedSwap {
		message = slices.Concat(keptBetween(edit), message, tripEndNotes(edit), otherJourneys(edit, trip.DaysMeet(params.FromDay, params.ToDay, count)))
	}
	message = append(message, displacedNote(result, edit, displaced, to)...)
	message = append(message, planNowTouched)
	result["message"] = strings.Join(message, " ")
	return planResultJSON(result)
}

// journeysNamed reads journey_between. A ref that names nothing is passed on as
// one that no item has: only the days themselves tell whether it matters.
func (t *MoveItineraryTool) journeysNamed(ctx context.Context, refs []string, displaced trip.Displaced) (trip.JourneysBetween, error) {
	refs = slices.DeleteFunc(slices.Clone(refs), func(ref string) bool { return strings.TrimSpace(ref) == "" })
	if len(refs) == 0 || (displaced != trip.DisplacedSwap && displaced != trip.DisplacedAsk) {
		return trip.JourneysBetween{}, nil
	}
	if !slices.ContainsFunc(refs, func(ref string) bool { return !strings.EqualFold(strings.Trim(ref, " []"), "none") }) {
		return trip.JourneysBetween{Said: true}, nil
	}
	items, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.userID, t.tripID)
	if err != nil {
		return trip.JourneysBetween{}, err
	}
	ids, problems := resolvePlanRefs(items, refs)
	if len(problems) > 0 {
		ids = append(ids, uuid.Nil)
	}
	return trip.JourneysBetween{Said: true, IDs: ids}, nil
}

// keptBetween is what a swap did with the journeys between its two parts, for
// the head of the result.
func keptBetween(edit *trip.PlanEdit) []string {
	refs := planRefs(edit.Plan)
	var days []int
	byDay := make(map[int][]dbgen.ItineraryItem)
	for _, k := range edit.Between {
		day := planItemDay(k)
		if len(byDay[day]) == 0 {
			days = append(days, day)
		}
		byDay[day] = append(byDay[day], k)
	}
	var notes []string
	for _, day := range days {
		kept := byDay[day]
		names := make([]string, len(kept))
		for i, k := range kept {
			names[i] = fmt.Sprintf("[%s] %q", refs[k.ID], planTitle(k))
		}
		text := "%s is now on %s, which is its right place: that is where the traveler goes from the first part of the trip to the second. Do not move it, delete it or add another. It now runs the other way%s, so make its title, place and description say that, with one edit_itinerary_items call on that ref."
		if len(kept) > 1 {
			text = "%s are now on %s, which is their right place: that is where the traveler goes from the first part of the trip to the second. Do not move them, delete them or add others. They now run the other way%s, so make their titles, places and descriptions say that, with one edit_itinerary_items call on those refs."
		}
		notes = append(notes, fmt.Sprintf(text, strings.Join(names, " and "), planDayName(day), fromTo(edit)))
	}
	if edit.LinkDay > 0 {
		notes = append(notes, fmt.Sprintf("(Not so for a ride inside one city, such as a metro or a taxi, or one into or out of the trip, such as an airport train: that belongs with the rest of its day, on %s, so move it there and leave its words as they are.)", planDayName(edit.LinkDay)))
	}
	return notes
}

// fromTo names the last thing planned in what is now the first part of the
// trip and the first in the second, by which the model can tell the two places.
// Booked items stayed on their old days, so what stands next to the journey
// need not be in either.
func fromTo(edit *trip.PlanEdit) string {
	left := make(map[uuid.UUID]int, len(edit.Moved))
	for _, m := range edit.Moved {
		if !trip.IsJourney(m.Item) {
			left[m.Item.ID] = m.FromDay
		}
	}
	var from, to string
	for _, it := range edit.Plan {
		was, moved := left[it.ID]
		switch {
		case !moved:
		case planItemDay(it) < was:
			from = planTitle(it)
		case to == "":
			to = planTitle(it)
		}
	}
	if from == "" || to == "" {
		return ""
	}
	return fmt.Sprintf(", from where %q is to where %q is", from, to)
}

// tripEndNotes are the journeys into and out of the trip that a swap carried
// off. They are not turned round: the flight in still lands where it lands.
func tripEndNotes(edit *trip.PlanEdit) []string {
	refs := planRefs(edit.Plan)
	var notes []string
	for _, j := range edit.TripEnds {
		what, does := "opened the trip", "arrives in the country or the first city"
		if j.Closed {
			what, does = "closed the trip", "leaves the country or the last city"
		}
		notes = append(notes, fmt.Sprintf("[%s] %q, which %s, is now on %s. If it %s, do not turn it round: check with the traveler whether it changes.", refs[j.Item.ID], planTitle(j.Item), what, planDayName(planItemDay(j.Item)), does))
	}
	return notes
}

func otherJourneys(edit *trip.PlanEdit, daysMeet bool) []string {
	refs := planRefs(edit.Plan)
	named := make(map[uuid.UUID]bool)
	for _, k := range edit.Between {
		named[k.ID] = true
	}
	for _, j := range edit.TripEnds {
		named[j.Item.ID] = true
	}
	var notes, carried []string
	for _, m := range edit.Moved {
		if trip.IsJourney(m.Item) && !named[m.Item.ID] {
			carried = append(carried, fmt.Sprintf("%s, now on %s", planItemLabel(m.Item, refs[m.Item.ID]), planDayName(planItemDay(m.Item))))
		}
	}
	if len(carried) > 0 {
		notes = append(notes, "Journeys that moved with their days: "+strings.Join(carried, "; ")+".")
	}
	if !daysMeet && len(carried)+len(edit.TripEnds) > 0 {
		notes = append(notes, "The days swapped are not next to each other, so no journey was kept between them.")
	}
	return notes
}

// cameBack reports whether a swap moved anything the other way: an item that
// was not on the run of days the call named.
func cameBack(moved []trip.MovedItem, fromDay, count int) bool {
	return slices.ContainsFunc(moved, func(m trip.MovedItem) bool {
		return m.FromDay < fromDay || m.FromDay > fromDay+count-1
	})
}

func displacedNote(result map[string]any, edit *trip.PlanEdit, displaced trip.Displaced, to string) []string {
	var notes []string
	if displaced == trip.DisplacedRemove {
		result["removed_count"] = len(edit.Removed)
		if len(edit.Removed) == 0 {
			notes = append(notes, fmt.Sprintf("NOTHING WAS REMOVED: %s held nothing else that could be.", to))
		} else {
			notes = append(notes, fmt.Sprintf("Removed %s that %s held; removed lists each one.", plural(len(edit.Removed), "item", "items"), to))
		}
	}
	if len(edit.Booked) > 0 {
		notes = append(notes, fmt.Sprintf("%s stayed (left_in_place). %s", plural(len(edit.Booked), "booked item", "booked items"), bookedStay))
	}
	return notes
}

func daySpan(first, last int) string {
	if first == last {
		return fmt.Sprintf("Day %d", first)
	}
	return fmt.Sprintf("Days %d-%d", first, last)
}
