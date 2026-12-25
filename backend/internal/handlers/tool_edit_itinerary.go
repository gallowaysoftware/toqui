package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/places"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

const (
	bookedEdits = `The times, title, description, type and place of a booked item come from its booking, so they cannot be changed here. Tell the traveler that; if the booking itself has changed, they can paste the new confirmation on the trip's Bookings screen. Only its cost and add_to_description can be changed, in a call that sends nothing else for it.`

	// itinerary_items.title is a VARCHAR(512).
	maxTitleLen       = 512
	maxPlaceLen       = 512
	maxDescriptionLen = 5000
	// maxWasLen cuts a replaced text in the result, which is the last place
	// it can be read.
	maxWasLen = 1000
)

var (
	itemTypes  = []string{"activity", "meal", "transport", "accommodation", "sightseeing", "shopping", "nightlife"}
	editFields = []string{"ref", "start_time", "end_time", "title", "description", "add_to_description", "location_name", "type", "estimated_cost_cents", "cost_currency"}
)

// EditItineraryTool changes items named by ref where they are. Without it a
// model changes an item by deleting it and creating another, and loses it when
// the second half goes wrong.
type EditItineraryTool struct {
	tripSvc planEditor
	tripID  uuid.UUID
	userID  uuid.UUID
	locator *places.Locator
}

type itemEditArg struct {
	ref  string
	edit trip.ItemEdit
}

func readEditArgs(args json.RawMessage) ([]itemEditArg, error) {
	fields, err := readPlanArgs(args)
	if err != nil {
		return nil, err
	}
	raw := fields["items"]
	if len(raw) == 0 {
		if len(fields["ref"]) == 0 {
			return nil, nil
		}
		raw = args
	}
	var out []itemEditArg
	for _, one := range listArg(raw) {
		arg, err := readItemEdit(one)
		if err != nil {
			return nil, err
		}
		out = append(out, arg)
	}
	return out, nil
}

func readItemEdit(raw json.RawMessage) (itemEditArg, error) {
	const example = `{"ref": "3a20af00", "start_time": "15:00"}`
	var arg itemEditArg
	entry, err := readPlanArgs(raw)
	if err != nil {
		return arg, &argProblem{`items has to be a list of objects, such as [` + example + `]`}
	}
	refs, err := refListArg("ref", entry["ref"])
	if err != nil || len(refs) != 1 {
		return arg, &argProblem{`every entry of items needs one ref, such as ` + example}
	}
	arg.ref = refs[0]
	of := fmt.Sprintf(" of %q", sanitizeForPrompt(arg.ref, planTitleLen))
	for _, name := range slices.Sorted(maps.Keys(entry)) {
		if !slices.Contains(editFields, name) {
			return arg, &argProblem{fmt.Sprintf("%s%s cannot be changed here (an item's day and position are changed with move_itinerary_items)", sanitizeForPrompt(name, 40), of)}
		}
	}

	e := &arg.edit
	start, given, err := clockArg("start_time", of, entry["start_time"])
	if err != nil {
		return arg, err
	}
	if given {
		e.Start = &start
	}
	end, given, err := clockArg("end_time", of, entry["end_time"])
	if err != nil {
		return arg, err
	}
	if given {
		e.End = &end
	}
	for _, field := range []struct {
		name   string
		into   **string
		clears bool
		limit  int
	}{
		{"title", &e.Title, false, maxTitleLen},
		{"description", &e.Description, true, maxDescriptionLen},
		{"location_name", &e.Place, true, maxPlaceLen},
		{"type", &e.Type, false, maxTitleLen},
		{"cost_currency", &e.Currency, false, maxTitleLen},
	} {
		text, err := textArg(field.name+of, entry[field.name])
		if err != nil {
			return arg, err
		}
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		if field.clears && strings.EqualFold(text, "none") {
			text = ""
		}
		if err := notTooLong(field.name+of, text, field.limit); err != nil {
			return arg, err
		}
		*field.into = &text
	}
	if e.AddToDescription, err = textArg("add_to_description"+of, entry["add_to_description"]); err != nil {
		return arg, err
	}
	e.AddToDescription = strings.TrimSpace(e.AddToDescription)
	if err := notTooLong("add_to_description"+of, e.AddToDescription, maxDescriptionLen); err != nil {
		return arg, err
	}
	if e.Cost, err = costArg(of, entry["estimated_cost_cents"]); err != nil {
		return arg, err
	}

	switch {
	case e.Title != nil && strings.EqualFold(*e.Title, "none"):
		return arg, &argProblem{fmt.Sprintf("title%s cannot be taken away: an item always has one, so send the new title or leave it out", of)}
	case e.Type != nil && !slices.Contains(itemTypes, strings.ToLower(*e.Type)):
		return arg, &argProblem{fmt.Sprintf("type%s has to be one of %s", of, strings.Join(itemTypes, ", "))}
	case e.Currency != nil && !isCurrencyCode(*e.Currency):
		return arg, &argProblem{fmt.Sprintf("cost_currency%s has to be a three-letter code, such as JPY", of)}
	case e.Description != nil && e.AddToDescription != "":
		return arg, &argProblem{fmt.Sprintf("description%s replaces the whole text and add_to_description adds to it: send one of them", of)}
	case arg.edit == (trip.ItemEdit{}):
		return arg, &argProblem{fmt.Sprintf(`the entry%s says nothing to change: give at least one field besides ref, or start_time "none" to take its time away`, of)}
	}
	if e.Type != nil {
		*e.Type = strings.ToLower(*e.Type)
	}
	if e.Currency != nil {
		*e.Currency = strings.ToUpper(*e.Currency)
	}
	return arg, nil
}

func isCurrencyCode(text string) bool {
	return len(text) == 3 && strings.Trim(strings.ToUpper(text), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

func costArg(of string, raw json.RawMessage) (*pgtype.Int8, error) {
	var text string
	if len(raw) == 0 {
		return nil, nil
	}
	if json.Unmarshal(raw, &text) == nil {
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "":
			return nil, nil
		case "none":
			return &pgtype.Int8{}, nil
		}
	}
	cents, ok := wholeNumber(raw)
	if !ok || cents < 0 {
		return nil, &argProblem{"estimated_cost_cents" + of + ` has to be a whole number of cents, such as 2500, or "none"`}
	}
	return &pgtype.Int8{Int64: int64(cents), Valid: true}, nil
}

func NewEditItineraryTool(tripSvc planEditor, tripID, userID uuid.UUID) *EditItineraryTool {
	return &EditItineraryTool{tripSvc: tripSvc, tripID: tripID, userID: userID}
}

// WithLocator returns a copy of the tool that has the map position of an item
// whose place changed looked up again.
func (t *EditItineraryTool) WithLocator(locator *places.Locator) *EditItineraryTool {
	cp := *t
	cp.locator = locator
	return &cp
}

func (t *EditItineraryTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "edit_itinerary_items",
		Description: "Change items already on the current trip's plan, in place: time of day, title, description, place, type or cost (\"make the tea ceremony 4pm\", \"we don't have a time for the museum any more\", \"which coffee place? put it on the plan\", \"rename the hike\"). This is the ONLY way to change an item: never delete it and create another. Name each item by its ref, the code in square brackets in front of it in the itinerary, and send only the fields that change; everything else about the item stays, its day included. When the title or description says something the change makes untrue, such as \"at 3pm\" in the title of an item that moves to 4pm, send that field corrected too. To change the day use move_itinerary_items, which keeps the time. An item marked (booked) has its times, title, description, type and place from its booking, and those are refused.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"items": {
					"type": "array",
					"description": "One entry per item, e.g. [{\"ref\": \"3a20af00\", \"start_time\": \"16:00\", \"title\": \"Tea ceremony\"}].",
					"items": {
						"type": "object",
						"properties": {
							"ref": {
								"type": "string",
								"description": "Ref of the item. Titles are not accepted."
							},
							"start_time": {
								"type": "string",
								"description": "When it starts, as a clock at the place shows it, 24-hour HH:MM, e.g. \"15:00\" for 3pm. Only a time the traveler gave or that is really fixed; never make one up. The item goes where the time falls among its day's timed items. \"none\" takes the item's time away. Leave it out to change the end alone."
							},
							"end_time": {
								"type": "string",
								"description": "When it ends, 24-hour HH:MM, only if that is known; earlier than the start means past midnight. \"none\" takes the end away. Left out while start_time changes, an end the item already has moves along with the start."
							},
							"title": {
								"type": "string",
								"description": "The new title."
							},
							"description": {
								"type": "string",
								"description": "The new description. It REPLACES all of the old one, which the itinerary above does not show you: to add something, use add_to_description. \"none\" takes the description away."
							},
							"add_to_description": {
								"type": "string",
								"description": "Text to add after the description the item has."
							},
							"location_name": {
								"type": "string",
								"description": "Where it is now: a specific, geocodable place name with its city or region, e.g. \"Inoda Coffee Honten, Kyoto, Japan\". The map follows it. When the traveler asks for a named place, put the name in the title or description too. \"none\" takes the place away."
							},
							"type": {
								"type": "string",
								"enum": ["activity", "meal", "transport", "accommodation", "sightseeing", "shopping", "nightlife"],
								"description": "Type of itinerary item"
							},
							"estimated_cost_cents": {
								"type": "integer",
								"description": "Estimated cost in cents (e.g. 2500 = $25.00). The string \"none\" takes the cost away."
							},
							"cost_currency": {
								"type": "string",
								"description": "ISO 4217 currency code of the cost (e.g. 'USD', 'EUR'). Left out, the currency the item has stays."
							}
						},
						"required": ["ref"]
					}
				}
			},
			"required": ["items"]
		}`),
	}
}

func editRefused(code, why string) (json.RawMessage, error) {
	return planResultJSON(map[string]any{
		"error":         code,
		"changed_count": 0,
		"message":       "NOTHING WAS CHANGED. " + why,
	})
}

func (t *EditItineraryTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	entries, err := readEditArgs(args)
	if err != nil {
		return editRefused("invalid_arguments", argsProblem(err)+".")
	}
	if len(entries) == 0 {
		return editRefused("no_items_specified", "Give items: one entry per item, with its ref and the fields to change.")
	}

	items, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.userID, t.tripID)
	if err != nil {
		slog.Warn("edit_itinerary_items: failed to load itinerary", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "CHANGED"))
	}
	var edits []trip.ItemEdit
	var problems []string
	named := make(map[uuid.UUID]bool)
	for _, entry := range entries {
		ids, unresolved := resolvePlanRefs(items, []string{entry.ref})
		problems = append(problems, unresolved...)
		for _, id := range ids {
			if named[id] {
				return editRefused("invalid_arguments", fmt.Sprintf("The item %q is in items twice: send one entry for it.", sanitizeForPrompt(entry.ref, planTitleLen)))
			}
			named[id] = true
			entry.edit.ItemID = id
			edits = append(edits, entry.edit)
		}
	}
	if len(edits) == 0 {
		return planResultJSON(map[string]any{
			"error":         "no_such_item",
			"changed_count": 0,
			"plan_now":      planAsItIs(ctx, t.tripSvc, t.userID, t.tripID, items),
			"message":       "NOTHING WAS CHANGED. " + strings.Join(problems, ". ") + ". " + planNowWhole,
		})
	}

	edit, err := t.tripSvc.EditItineraryItems(ctx, t.userID, t.tripID, edits)
	if err != nil {
		slog.Warn("edit_itinerary_items: change failed", "error", err, "trip_id", t.tripID)
		return planResultJSON(planEditProblem(err, "CHANGED"))
	}
	for _, e := range edit.Edited {
		if e.Item.LocationName != e.Was.LocationName {
			t.locator.LocateTrip(t.tripID)
			break
		}
	}

	result := planEditResult(edit, len(problems) > 0)
	result["changed_count"] = len(edit.Edited)

	var message []string
	if len(edit.Edited) == 0 {
		message = append(message, "NOTHING WAS CHANGED.")
	} else {
		message = append(message, fmt.Sprintf("Changed %s in place; changed lists what is different about each one, and nothing else about it is.", plural(len(edit.Edited), "item", "items")))
	}
	if len(edit.Unchanged) > 0 {
		message = append(message, fmt.Sprintf("%s already so (unchanged).", plural(len(edit.Unchanged), "item was", "items were")))
	}
	if len(edit.Booked) > 0 {
		if len(edit.Edited) == 0 && len(edit.Unchanged) == 0 {
			result["error"] = "booked_items"
		}
		message = append(message, fmt.Sprintf("NOT CHANGED: %s (left_in_place). %s", plural(len(edit.Booked), "booked item", "booked items"), bookedEdits))
	}
	if len(problems) > 0 {
		result["not_found"] = problems
		message = append(message, "NOT DONE: "+strings.Join(problems, ". ")+".")
	}
	message = append(message, planNowNote(len(problems) > 0))
	result["message"] = strings.Join(message, " ")
	return planResultJSON(result)
}

// itemChanges says what an edit made different, field by field. Text added to
// a description is shown alone: what a booking put before it holds the
// confirmation code.
func itemChanges(e trip.EditedItem) map[string]map[string]string {
	changes := make(map[string]map[string]string)
	say := func(field, was, now string) {
		if was == now {
			return
		}
		shown := func(text string) string {
			if text == "" {
				return "none"
			}
			return sanitizeForPrompt(text, maxWasLen)
		}
		changes[field] = map[string]string{"from": shown(was), "to": shown(now)}
	}
	cost := func(it dbgen.ItineraryItem) string {
		if !it.EstimatedCostCents.Valid {
			return ""
		}
		return strings.TrimSpace(fmt.Sprintf("%.2f %s", float64(it.EstimatedCostCents.Int64)/100, it.CostCurrency.String))
	}
	was := timesText(planItemTimes(e.Was))
	if was == "" && e.Was.StartTime.Valid {
		was = "a time in no known zone"
	}
	say("time", was, timesText(planItemTimes(e.Item)))
	if e.Was.EndTime.Valid && !e.Item.EndTime.Valid && !e.Item.LocalEndTime.Valid() {
		changes["end_time"] = map[string]string{"from": "the end a deleted booking left", "to": "none"}
	}
	say("title", e.Was.Title.String, e.Item.Title.String)
	if added, ok := strings.CutPrefix(e.Item.Description.String, e.Was.Description.String+"\n"); ok && e.Was.Description.String != "" {
		changes["description"] = map[string]string{"added": sanitizeForPrompt(added, maxWasLen)}
	} else {
		say("description", e.Was.Description.String, e.Item.Description.String)
	}
	say("place", e.Was.LocationName.String, e.Item.LocationName.String)
	say("type", e.Was.Type.String, e.Item.Type.String)
	say("cost", cost(e.Was), cost(e.Item))
	return changes
}
