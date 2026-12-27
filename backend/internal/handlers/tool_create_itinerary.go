package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/places"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// itineraryItemWithLocation pairs a created DB item with an optional location
// name that will be resolved to coordinates in the background.
type itineraryItemWithLocation struct {
	item         dbgen.ItineraryItem
	locationName string
	dayChosen    bool
	beside       placeBeside
}

// maxDaylessRun is the longest run of items with no day that the tool will
// put on one day. A longer one reads as a multi-day plan, which it cannot
// lay out.
const maxDaylessRun = 8

// CreateItineraryTool is a chat tool that lets the AI add structured itinerary items
// to the current trip. It's injected into planning mode chat so the AI can say
// "Let me add that to your itinerary" and actually create the items.
//
// In selection mode the tool is instantiated with a deferred trip-ID provider
// that resolves to the trip created earlier in the same turn (#181). When
// neither tripID nor a provider yields a UUID, Execute returns an error so
// the AI can recover gracefully.
//
// callerID is the authenticated user whose authz is re-checked on every
// INSERT via the SQL-gated CreateItineraryItemForOwnerOrEditor query
// (#353). This closes a TOCTOU window: chat sessions last tens of
// seconds to minutes, and a collaborator revoked mid-stream would
// otherwise still land inserts past the handler pre-check. It also
// hardens the selection-mode req.Msg.TripId fallback — if a caller
// lies about a trip_id they don't own/edit, the gated insert misses
// and the tool returns a clean "forbidden" error rather than silently
// writing to someone else's trip.
type CreateItineraryTool struct {
	tripSvc        *trip.Service
	tripID         uuid.UUID
	tripIDProvider func() (uuid.UUID, bool)
	callerID       uuid.UUID // authz subject for per-insert SQL gate (#353)
	onCreated      func(items []dbgen.ItineraryItem)
	locator        *places.Locator
	// savedThisTurn holds the items this tool has saved. The tool lives for
	// one chat turn; a pointer, so the With… copies share it.
	savedThisTurn *[]dbgen.ItineraryItem
}

type createItineraryArgs struct {
	Items []createItineraryItemArg `json:"items"`
}

type createItineraryItemArg struct {
	DayNumber          int    `json:"day_number"`
	OrderInDay         int    `json:"order_in_day"`
	Type               string `json:"type"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	LocationName       string `json:"location_name"`
	EstimatedCostCents *int64 `json:"estimated_cost_cents,omitempty"`
	CostCurrency       string `json:"cost_currency,omitempty"`

	times       trip.Times
	dayChosen   bool
	besideRef   string
	besideAfter bool
	beside      placeBeside
}

// A day, a position and a time are read the way the other plan tools read them.
func (a *createItineraryItemArg) UnmarshalJSON(raw []byte) error {
	type plain createItineraryItemArg
	lenient := struct {
		*plain
		DayNumber  json.RawMessage `json:"day_number"`
		OrderInDay json.RawMessage `json:"order_in_day"`
		StartTime  json.RawMessage `json:"start_time"`
		EndTime    json.RawMessage `json:"end_time"`
		After      json.RawMessage `json:"after"`
		Before     json.RawMessage `json:"before"`
	}{plain: (*plain)(a)}
	if err := json.Unmarshal(raw, &lenient); err != nil {
		return err
	}
	var err error
	if a.DayNumber, err = wholeArg("day_number", nullAsAbsent(lenient.DayNumber)); err != nil {
		return err
	}
	if a.OrderInDay, err = wholeArg("order_in_day", nullAsAbsent(lenient.OrderInDay)); err != nil {
		return err
	}
	of := fmt.Sprintf(" of %q", sanitizeForPrompt(a.Title, planTitleLen))
	for _, field := range []struct{ name, text string }{
		{"title", a.Title}, {"description", a.Description}, {"location_name", a.LocationName}, {"type", a.Type}, {"cost_currency", a.CostCurrency},
	} {
		if err := storable(field.name+of, field.text); err != nil {
			return err
		}
	}
	if err := notTooLong("location_name"+of, a.LocationName, maxPlaceLen); err != nil {
		return err
	}
	if a.besideRef, a.besideAfter, err = besideArgs(of, lenient.After, lenient.Before); err != nil {
		return err
	}
	if a.times.Start, _, err = clockArg("start_time", of, lenient.StartTime); err != nil {
		return err
	}
	if a.times.End, _, err = clockArg("end_time", of, lenient.EndTime); err != nil {
		return err
	}
	if err := a.times.Check(); err != nil {
		return &argProblem{fmt.Sprintf("the times%s do not work: %s; leave end_time out when it is not known", of, err)}
	}
	return nil
}

// NewCreateItineraryTool constructs the chat tool. callerID MUST be the
// authenticated user ID from the request context — it's the authz
// subject for the SQL-gated INSERT and cannot be spoofed by AI tool
// args or untrusted request fields (#353).
func NewCreateItineraryTool(tripSvc *trip.Service, tripID, callerID uuid.UUID, onCreated func(items []dbgen.ItineraryItem)) *CreateItineraryTool {
	return &CreateItineraryTool{tripSvc: tripSvc, tripID: tripID, callerID: callerID, onCreated: onCreated, savedThisTurn: new([]dbgen.ItineraryItem)}
}

// WithDeferredTripID returns a copy of the tool that resolves the target trip
// ID lazily at execution time via the provided function. Used in selection
// mode where the trip is created earlier in the same turn by create_trip and
// the resulting UUID isn't known when the tool is constructed (#181).
func (t *CreateItineraryTool) WithDeferredTripID(provider func() (uuid.UUID, bool)) *CreateItineraryTool {
	cp := *t
	cp.tripIDProvider = provider
	return &cp
}

// WithLocator returns a copy of the tool that hands each created item's
// location_name to the locator, which keeps it and finds its position.
func (t *CreateItineraryTool) WithLocator(locator *places.Locator) *CreateItineraryTool {
	cp := *t
	cp.locator = locator
	return &cp
}

func (t *CreateItineraryTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "create_itinerary_items",
		Description: "Add structured itinerary items to the current trip. Call this when you have specific activities, meals, or experiences to suggest. You can add multiple items at once across multiple days. Group items by neighborhood to minimize transit. Use order_in_day to reflect the natural flow of a day (morning sightseeing, lunch, afternoon activities, dinner, evening). Each item's description should include: estimated duration, a practical tip, and transit notes to the next stop when locations are far apart.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"items": {
					"type": "array",
					"description": "List of itinerary items to add. Order items logically within each day: morning first, evening last. Group nearby locations together.",
					"items": {
						"type": "object",
						"properties": {
							"day_number": {
								"type": "integer",
								"description": "Day number: 1 is the first day of the trip. Required on every item."
							},
							"order_in_day": {
								"type": "integer",
								"description": "Order within the day (1-indexed). Use this to sequence items chronologically: 1 for first morning activity, 2 for mid-morning, etc."
							},
							"after": {
								"type": "string",
								"description": "Ref of an item already on the plan that this one goes directly after ('add a coffee after the museum'). Its day_number is then that item's day, and order_in_day does not matter. Leave it out when the user named no such item."
							},
							"before": {
								"type": "string",
								"description": "Ref of an item already on the plan that this one goes directly before ('add a walk before dinner'), in the same way. Not together with after."
							},
							"start_time": {
								"type": "string",
								"description": "Clock time it starts, as a clock at the place shows it, 24-hour HH:MM, e.g. '15:00' for 3pm. Pass it when the traveler gave a time ('tea ceremony at 3pm') or the item really has a fixed one (a reservation, a show, a departure), as well as or instead of writing it in the title. Leave it out for everything else: do NOT make up a time to lay out the day, order_in_day does that. After midnight is the next day: 1am after Saturday night has Sunday's day_number."
							},
							"end_time": {
								"type": "string",
								"description": "Clock time it ends, 24-hour HH:MM, only with start_time and only when it is known. Earlier than start_time means past midnight."
							},
							"type": {
								"type": "string",
								"enum": ["activity", "meal", "transport", "accommodation", "sightseeing", "shopping", "nightlife"],
								"description": "Type of itinerary item"
							},
							"title": {
								"type": "string",
								"description": "Short title, e.g. 'Visit Fushimi Inari Shrine' or 'Lunch at Nishiki Market'"
							},
							"description": {
								"type": "string",
								"description": "Include: (1) estimated duration (e.g., 'Allow 2-3 hours'), (2) a practical tip (e.g., 'Go early to avoid crowds', 'Book 2 weeks ahead'), (3) transit note to next stop if far (e.g., 'A walk to the next stop' or 'Take metro Line 2'). Example: 'Allow 2-3 hours. The shrine is stunning at sunrise with fewer crowds. Take a taxi to the Gion district afterward.'"
							},
							"location_name": {
								"type": "string",
								"description": "Specific, geocodable place name including city/region, e.g. 'Fushimi Inari Shrine, Kyoto, Japan' or 'Eiffel Tower, Paris, France'. Be precise enough to place on a map."
							},
							"estimated_cost_cents": {
								"type": "integer",
								"description": "Estimated cost in cents (e.g. 2500 = $25.00). Only set when the user has a trip budget or asks about costs."
							},
							"cost_currency": {
								"type": "string",
								"description": "ISO 4217 currency code for the cost (e.g. 'USD', 'EUR'). Use the trip's budget currency when available."
							}
						},
						"required": ["day_number", "title", "type"]
					}
				}
			},
			"required": ["items"]
		}`),
	}
}

func (t *CreateItineraryTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var params createItineraryArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return planResultJSON(map[string]any{
			"error":               "invalid_arguments",
			"newly_created_count": 0,
			"persisted":           false,
			"message":             "NOTHING WAS ADDED. " + argsProblem(err) + ". Do NOT tell the user you added anything.",
		})
	}

	if len(params.Items) == 0 {
		return nil, fmt.Errorf("at least one item is required")
	}

	// Resolve target trip: prefer the static tripID; fall back to the deferred
	// provider used by selection mode (#181). When neither is set, surface a
	// clear error so the AI can recover instead of getting an unknown-tool
	// confusion that triggers retry loops.
	tripID := t.tripID
	if tripID == uuid.Nil && t.tripIDProvider != nil {
		if id, ok := t.tripIDProvider(); ok {
			tripID = id
		}
	}
	if tripID == uuid.Nil {
		return json.Marshal(map[string]any{
			"error":   "no_trip_selected",
			"message": "Cannot add itinerary items: no trip is currently selected. Create a trip first using create_trip, then call this tool again.",
		})
	}

	if refusal := t.resolveBeside(ctx, tripID, params.Items); refusal != nil {
		return planResultJSON(refusal)
	}

	// Models drop day_number despite the schema requiring it, and no prompt
	// wording stops them. An item saved without a day lands in "Unscheduled"
	// and defeats the per-day duplicate check, and a rejection costs a full
	// regeneration, so a day's worth of items is given a day below. Only a
	// run too long for one day is sent back.
	dayless := countMissingDay(params.Items)
	if longestDaylessRun(params.Items) > maxDaylessRun {
		return json.Marshal(map[string]any{
			"error":               "missing_day_number",
			"newly_created_count": 0,
			"persisted":           false,
			"message":             fmt.Sprintf("NOTHING WAS ADDED. %d of the items have no day_number of 1 or more. Every item needs day_number (1 = the first day of the trip) and should have order_in_day. Call this tool again with ALL the items, each with its day_number. If the user named no day, choose the day that fits best. Do NOT tell the user you added anything.", dayless),
		})
	}

	// Load existing items for deduplication through the authz-gated
	// helper so the dedup peek never leaks another user's itinerary
	// metadata back to the AI (and from there into the response). Dedup
	// is an optimisation, not a correctness feature — on any error
	// (authz denied, transient DB) we fall through with existing=nil;
	// the subsequent SQL-gated INSERT still blocks unauthorised writes.
	existing, err := t.tripSvc.GetItineraryForOwnerOrEditor(ctx, t.callerID, tripID)
	if err != nil {
		if errors.Is(err, trip.ErrNotOwnerOrEditor) {
			slog.Info("dedup peek skipped: caller is not owner/editor", "trip_id", tripID, "caller_id", t.callerID)
		} else {
			slog.Warn("failed to load existing itinerary for dedup, proceeding without dedup", "trip_id", tripID, "error", err)
		}
		existing = nil
	}

	// Zero for a trip with no known length, and for one that cannot be read:
	// the day check is then left to nothing, as the insert's own gate still
	// refuses a trip the caller cannot edit.
	lastDay := 0
	var start pgtype.Date
	tr, trErr := t.tripSvc.GetByIDOrCollaborator(ctx, t.callerID, tripID)
	if trErr == nil {
		lastDay, start = trip.LastDay(*tr), tr.StartDate
	}

	if dayless > 0 {
		assignMissingDays(params.Items, existing, t.savedOn(tripID), func() int {
			if trErr != nil {
				return openDay(existing, 0)
			}
			return defaultDayFor(*tr, existing, time.Now())
		})
	}

	fillMissingOrder(params.Items, existing)

	var created []itineraryItemWithLocation
	var failed, outside, timesNotSet []string
	var skipped int
	chosenAdded, chosenPresent := make(map[int]bool), make(map[int]bool)
	chosenSkipped := 0
	for _, item := range params.Items {
		if item.Title == "" {
			continue
		}
		if lastDay > 0 && item.DayNumber > lastDay {
			outside = append(outside, fmt.Sprintf("%s (sent for Day %d)", item.Title, item.DayNumber))
			continue
		}
		if there := duplicateOf(existing, item.DayNumber, item.Type, item.Title); there != nil {
			if item.times.Start.Valid() && item.times != planItemTimes(*there) {
				timesNotSet = append(timesNotSet, fmt.Sprintf("%s for %s", timesText(item.times), planItemLabel(*there, planRefs(existing)[there.ID])))
			}
			// Do NOT log item title — it's travel content (e.g. "Visit
			// Yad Vashem"). CLAUDE.md bans that from logs.
			// See toqui-backend#369 P1 #11.
			slog.Info("skipped duplicate itinerary item", "trip_id", tripID, "day", item.DayNumber)
			skipped++
			if item.dayChosen {
				chosenPresent[item.DayNumber] = true
				chosenSkipped++
			}
			continue
		}
		dbItem, err := t.tripSvc.CreateItineraryItemForOwnerOrEditor(ctx, t.callerID, tripID, item.DayNumber, item.OrderInDay, item.Type, item.Title, item.Description, item.EstimatedCostCents, item.CostCurrency, item.times)
		if err != nil {
			// Authz gate missed — caller lost edit rights since the
			// handler pre-check (revocation mid-stream, or a spoofed
			// trip_id in selection mode). Short-circuit the whole
			// tool call so the AI reports the denial cleanly instead
			// of pretending every item was a shape bug. No further
			// inserts in this batch can succeed either, so bailing
			// out early also avoids dozens of identical DB queries.
			if errors.Is(err, trip.ErrNotOwnerOrEditor) {
				slog.Warn("create_itinerary_items authz denied",
					"trip_id", tripID,
					"caller_id", t.callerID,
					"pending_items", len(params.Items)-len(created)-skipped,
				)
				return json.Marshal(map[string]any{
					"error":   "forbidden",
					"message": "You don't have edit access to this trip anymore. Tell the user their access was revoked or they need to select a trip they own. Do NOT retry.",
				})
			}
			// Do NOT include item title in the log.
			slog.Error("create itinerary item", "trip_id", tripID, "day", item.DayNumber, "error", err)
			failed = append(failed, item.Title)
			continue
		}
		created = append(created, itineraryItemWithLocation{item: dbItem, locationName: item.LocationName, dayChosen: item.dayChosen, beside: item.beside})
		if item.dayChosen {
			chosenAdded[item.DayNumber] = true
		}
		if t.savedThisTurn != nil {
			*t.savedThisTurn = append(*t.savedThisTurn, dbItem)
		}
	}

	if len(created) == 0 {
		// Differentiate the failure modes so the AI can recover instead of
		// blindly retrying with the same payload (#183, Run 4 R-20).
		//
		// For the all-duplicates case we specifically return a SUCCESS-shaped
		// response (no "error" key) because the AI interprets any JSON with
		// an "error" field as a failure and retries — which produced the
		// Run 4 retry-loop regression. Telling the AI "these items are
		// already present" is a success outcome, not an error.
		//
		// Field-naming matters for the narration bug (#190 LB-3, run22
		// N-01): the AI previously saw `created_count: 0` + a polite
		// message and still wrote "I've added it to your itinerary" in the
		// user-facing reply. The new shape spells out BOTH counts with
		// names the model can't misread — `newly_created_count` and
		// `already_present_count` — and the status + message are worded
		// to disallow any "added" narration.
		switch {
		case len(outside) > 0 && len(failed) == 0:
			return planResultJSON(map[string]any{
				"error":               "day_outside_trip",
				"newly_created_count": 0,
				"persisted":           false,
				"outside_trip_items":  outside,
				"message":             fmt.Sprintf("NOTHING WAS ADDED. %s. Call this tool again with those items on a day in that range, or tell the traveler the trip has no such day. Do NOT tell the user you added anything.", outsideTrip(len(outside), lastDay)),
			})
		case skipped > 0 && len(failed) == 0:
			where := "on the specified days"
			switch {
			case chosenSkipped == skipped:
				where = "on " + describeDays(chosenPresent)
			case chosenSkipped > 0:
				where += ", those sent with no day_number on " + describeDays(chosenPresent)
			}
			result := map[string]any{
				"status":                "nothing_added_already_present",
				"newly_created_count":   0,
				"already_present_count": skipped,
				"persisted":             false,
				"message":               fmt.Sprintf("NOTHING WAS ADDED. All %d requested items are ALREADY in the user's itinerary %s. Do NOT tell the user you added, created, scheduled, or saved anything. Instead, tell them the items are already on their plan. Do NOT call this tool again with the same items.", skipped, where) + t.changeNote() + t.timesNote(timesNotSet),
			}
			if len(timesNotSet) > 0 {
				result["times_not_set"] = timesNotSet
			}
			return planResultJSON(result)
		case len(failed) > 0:
			return json.Marshal(map[string]any{
				"error":               "all_failed",
				"newly_created_count": 0,
				"persisted":           false,
				"message":             "Every item failed to persist. NOTHING WAS ADDED. Check that day_number is a positive integer and that title is non-empty, then call the tool again with corrected items. Do NOT tell the user you added anything.",
				"failed_items":        failed,
			})
		default:
			return json.Marshal(map[string]any{
				"error":               "no_valid_items",
				"newly_created_count": 0,
				"persisted":           false,
				"message":             "No valid items were provided. NOTHING WAS ADDED. Each item needs a non-empty title and a positive day_number. Retry with at least one item. Do NOT tell the user you added anything.",
			})
		}
	}

	// Read back, not put together from what was sent: the model is told what
	// the days hold now, which includes what was there before.
	planNow, placeNote, planErr := t.placeAndRead(ctx, tripID, created)

	dbItems := make([]dbgen.ItineraryItem, len(created))
	placeNames := make(map[uuid.UUID]string, len(created))
	for i, c := range created {
		dbItems[i] = c.item
		if name := strings.TrimSpace(c.locationName); name != "" {
			placeNames[c.item.ID] = name
		}
	}

	if t.onCreated != nil {
		t.onCreated(dbItems)
	}

	// The items are saved; a client that hangs up now must not lose their places.
	t.locator.NameItems(context.WithoutCancel(ctx), tripID, placeNames)

	if planErr != nil {
		slog.Warn("create_itinerary_items: could not read the plan back", "trip_id", tripID, "error", planErr)
		planNow = dbItems
	}
	refs := planRefs(planNow)

	summary := make([]map[string]any, len(created))
	chosenCreated := 0
	for i, c := range created {
		entry := map[string]any{
			"ref":   refs[c.item.ID],
			"title": planTitle(c.item),
		}
		if c.item.DayNumber.Valid {
			entry["day_number"] = c.item.DayNumber.Int32
		}
		if c.item.Type.Valid {
			entry["type"] = c.item.Type.String
		}
		if c.item.LocalStartTime.Valid() {
			entry["start_time"] = c.item.LocalStartTime.String()
		}
		if c.item.LocalEndTime.Valid() {
			entry["end_time"] = c.item.LocalEndTime.String()
		}
		if c.dayChosen {
			entry["day_chosen_by_tool"] = true
			chosenCreated++
		}
		summary[i] = entry
	}

	msg := fmt.Sprintf("Successfully added %d items to the itinerary.", len(created))
	if skipped > 0 || len(failed) > 0 {
		parts := []string{fmt.Sprintf("Added %d items to the itinerary.", len(created))}
		if skipped > 0 {
			parts = append(parts, fmt.Sprintf("Skipped %d duplicate(s) already in the itinerary.", skipped))
		}
		if len(failed) > 0 {
			parts = append(parts, fmt.Sprintf("%d items failed: %s.", len(failed), strings.Join(failed, ", ")))
		}
		msg = strings.Join(parts, " ")
	}

	// `newly_created_count` is the authoritative "did we actually persist
	// anything?" counter for the AI. Naming it the same across the
	// success and already-present paths lets the AI key off a single
	// field when narrating. Keep `created_count` as an alias for
	// backward-compat with any older prompt snippets / telemetry until
	// all call sites migrate.
	result := map[string]any{
		"newly_created_count": len(created),
		"created_count":       len(created), // legacy alias — remove once prompts migrate
		"persisted":           true,
		"items":               summary,
		"message":             msg,
	}
	if skipped > 0 {
		result["already_present_count"] = skipped
		result["skipped_duplicates"] = skipped // legacy alias
	}
	if len(failed) > 0 {
		result["failed_count"] = len(failed)
		result["failed_items"] = failed
	}
	if chosenCreated > 0 {
		result["day_chosen_by_tool_count"] = chosenCreated
		msg += fmt.Sprintf(" %d of the added items came with no day_number, so the tool put them on %s. That day is the tool's choice, not the user's. If the user named a day, or the item belongs beside something on another day, move it there now by its ref. Otherwise tell the user that no day was given and which day the tool chose, and ask whether it suits them.", chosenCreated, describeDays(chosenAdded))
	}
	if len(outside) > 0 {
		result["outside_trip_count"] = len(outside)
		result["outside_trip_items"] = outside
		msg += fmt.Sprintf(" NOT ADDED: %s. Add those on a day in that range, or tell the traveler the trip has no such day.", outsideTrip(len(outside), lastDay))
	}
	if len(timesNotSet) > 0 {
		result["times_not_set"] = timesNotSet
		msg += t.timesNote(timesNotSet)
	}
	msg += placeNote
	if planErr == nil {
		var days []int
		for _, c := range created {
			if day := planItemDay(c.item); !slices.Contains(days, day) {
				days = append(days, day)
			}
		}
		slices.Sort(days)
		result["plan_now"] = planDaysNow(planNow, start, days)
		msg += " " + planNowTouched
	}
	result["message"] = msg
	return planResultJSON(result)
}

// changeNote is empty in selection mode, where the model has no tool to change
// an item with.
func (t *CreateItineraryTool) changeNote() string {
	if t.tripIDProvider != nil {
		return ""
	}
	return " If one of them was meant to be different from the item that is there, change that item with edit_itinerary_items, by its ref."
}

// timesNote says what became of the times sent for items that were already on
// the plan. In selection mode the model is not given the tool that sets them.
func (t *CreateItineraryTool) timesNote(notSet []string) string {
	if len(notSet) == 0 {
		return ""
	}
	note := fmt.Sprintf(" The times sent for items already there were NOT saved: %s. Do NOT tell the user those times are on the plan", strings.Join(notSet, "; "))
	if t.tripIDProvider != nil {
		return note + "."
	}
	return note + " unless you save them with edit_itinerary_items, which takes the ref; it refuses a booked item's times."
}

// placeAndRead settles the created items in their days: those with a time where
// it falls, and those sent with after or before next to the item they name. It
// refreshes them in created and returns the plan and what to say of the places.
// The items are saved already: failing to settle them leaves them where they
// were sent.
func (t *CreateItineraryTool) placeAndRead(ctx context.Context, tripID uuid.UUID, created []itineraryItemWithLocation) (plan []dbgen.ItineraryItem, note string, err error) {
	ids := make([]uuid.UUID, len(created))
	for i, c := range created {
		ids[i] = c.item.ID
	}
	edit, err := t.tripSvc.SeatNewItems(ctx, t.callerID, tripID, ids)
	if err != nil {
		slog.Warn("create_itinerary_items: could not settle the new items", "trip_id", tripID, "error", err)
	} else {
		plan = edit.Plan
	}
	beside, note := t.moveBeside(ctx, tripID, created)
	if beside != nil {
		plan = beside
	}
	if plan == nil {
		plan, err = t.tripSvc.GetItinerary(ctx, tripID)
		return plan, note, err
	}
	for i := range created {
		for _, stored := range plan {
			if stored.ID == created[i].item.ID {
				created[i].item = stored
			}
		}
	}
	return plan, note, nil
}

func outsideTrip(n, lastDay int) string {
	return fmt.Sprintf("%s for a day after the trip ends: the trip has days 1 to %d", plural(n, "item was sent", "items were sent"), lastDay)
}

func (t *CreateItineraryTool) savedOn(tripID uuid.UUID) []dbgen.ItineraryItem {
	if t.savedThisTurn == nil {
		return nil
	}
	var saved []dbgen.ItineraryItem
	for _, it := range *t.savedThisTurn {
		if it.TripID == tripID {
			saved = append(saved, it)
		}
	}
	return saved
}

// defaultDayFor returns today's day of a dated trip that is under way, read
// on the trip's own clock and held within the trip. Otherwise the first day
// with nothing planned, or, on a dated trip with none, the emptiest.
func defaultDayFor(tr dbgen.Trip, existing []dbgen.ItineraryItem, now time.Time) int {
	last := trip.LastDay(tr)
	if tr.StartDate.Valid && strings.EqualFold(tr.Status, "active") {
		loc := time.UTC
		if l, ok := booking.LoadZone(tr.Timezone.String); ok {
			loc = l
		}
		today := int(trip.DayNumber(tr, now.In(loc)))
		if last > 0 && today > last {
			today = last
		}
		return today
	}
	return openDay(existing, last)
}

// openDay returns the first day with nothing planned. last is the trip's
// final day, or 0 when unknown; when every day up to it is taken, the one
// with the least planned wins.
func openDay(existing []dbgen.ItineraryItem, last int) int {
	planned := make(map[int]int)
	for _, e := range existing {
		if e.DayNumber.Valid {
			planned[int(e.DayNumber.Int32)]++
		}
	}
	// Terminates without a last day: only len(existing) days can be taken.
	for day := 1; last == 0 || day <= last; day++ {
		if planned[day] == 0 {
			return day
		}
	}
	emptiest := 1
	for day := 2; day <= last; day++ {
		if planned[day] < planned[emptiest] {
			emptiest = day
		}
	}
	return emptiest
}

func describeDays(days map[int]bool) string {
	sorted := make([]int, 0, len(days))
	for d := range days {
		sorted = append(sorted, d)
	}
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, d := range sorted {
		parts[i] = fmt.Sprintf("Day %d", d)
	}
	return strings.Join(parts, ", ")
}

func countMissingDay(items []createItineraryItemArg) int {
	n := 0
	for _, item := range items {
		if item.Title != "" && item.DayNumber < 1 {
			n++
		}
	}
	return n
}

// longestDaylessRun is the most items with no day that assignMissingDays
// would put on one day beside a single dated item, or on the default day.
func longestDaylessRun(items []createItineraryItemArg) int {
	longest, run, dated := 0, 0, false
	for _, item := range items {
		switch {
		case item.Title == "":
		case item.DayNumber < 1:
			run++
			longest = max(longest, run)
		case !dated:
			// The items ahead of the first dated one share its day with
			// those after it.
			dated = true
		default:
			run = 0
		}
	}
	return longest
}

// assignMissingDays gives every titled item without a day_number a day and
// marks it. Beside items that have one, it takes the day of the dated item
// before it, or of the first dated item for those ahead of it. When no item
// has a day they all go on one: the day an earlier call left them on, if
// this call repeats it, so the duplicate check catches the repeat;
// otherwise fallback's.
func assignMissingDays(items []createItineraryItemArg, existing, savedThisTurn []dbgen.ItineraryItem, fallback func() int) {
	day := 0
	for _, it := range items {
		if it.Title != "" && it.DayNumber >= 1 {
			day = it.DayNumber
			break
		}
	}
	if day == 0 {
		day = repeatedDay(items, existing, savedThisTurn)
	}
	if day == 0 {
		day = fallback()
	}
	for i := range items {
		switch {
		case items[i].Title == "":
		case items[i].DayNumber < 1:
			items[i].DayNumber = day
			items[i].dayChosen = true
		default:
			day = items[i].DayNumber
		}
	}
}

// repeatedDay returns the earliest day that already holds every titled
// item, by the duplicate check's own matching, or 0. One title matching
// says too little to go by the whole itinerary, where a second "Dinner"
// asked for on another turn would be swallowed, so a call with a single
// title is a repeat only of what the tool saved earlier this turn.
func repeatedDay(items []createItineraryItemArg, existing, savedThisTurn []dbgen.ItineraryItem) int {
	titles := make(map[string]bool)
	for _, it := range items {
		if it.Title != "" {
			titles[normalizeTitle(it.Title)] = true
		}
	}
	held := existing
	if len(titles) < 2 {
		held = savedThisTurn
	}
	days := make(map[int]bool)
	for _, e := range held {
		if e.DayNumber.Valid && e.DayNumber.Int32 >= 1 {
			days[int(e.DayNumber.Int32)] = true
		}
	}
	best := 0
	for day := range days {
		if best != 0 && day > best {
			continue
		}
		all := true
		for _, it := range items {
			if it.Title != "" && !isDuplicateItem(held, day, it.Type, it.Title) {
				all = false
				break
			}
		}
		if all {
			best = day
		}
	}
	return best
}

// fillMissingOrder gives items without order_in_day the next position in
// their day, after what the day already holds and after any item listed
// before them.
func fillMissingOrder(items []createItineraryItemArg, existing []dbgen.ItineraryItem) {
	last := make(map[int]int)
	for _, e := range existing {
		if e.DayNumber.Valid && e.OrderInDay.Valid && int(e.OrderInDay.Int32) > last[int(e.DayNumber.Int32)] {
			last[int(e.DayNumber.Int32)] = int(e.OrderInDay.Int32)
		}
	}
	for i := range items {
		if items[i].Title == "" {
			continue
		}
		day := items[i].DayNumber
		if items[i].OrderInDay < 1 {
			items[i].OrderInDay = last[day] + 1
		}
		if items[i].OrderInDay > last[day] {
			last[day] = items[i].OrderInDay
		}
	}
}

// normalizeTitle lowercases and collapses whitespace for fuzzy comparison.
func normalizeTitle(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// dedupOverlapThreshold is the fraction of significant words that must
// overlap between two titles on the same day for the new item to be
// treated as a duplicate. Raised from 0.6 → 0.7 to reduce false
// positives like "Visit Wat Saket" vs "Visit Wat Arun" (both share
// "visit" and "temple"-style words, ≥60% overlap, but refer to
// different places). 70% still catches the containment cases #322 /
// Run 16 originally fixed: "Day Trip: Montserrat" is a substring of
// "Day Trip to Montserrat Monastery" and trips the containment
// short-circuit before overlap even matters. See #190 LB-3.
const dedupOverlapThreshold = 0.7

func isDuplicateItem(existing []dbgen.ItineraryItem, dayNumber int, itemType, title string) bool {
	return duplicateOf(existing, dayNumber, itemType, title) != nil
}

// duplicateOf returns the existing item on the given day whose title is
// similar enough to a new item's to make that a duplicate, or nil.
// Uses containment + word overlap. The threshold is deliberately high
// (see dedupOverlapThreshold) because a false-positive here is much
// worse than a false-negative: a false-positive returns
// `nothing_added_already_present` when the user DID want a new item,
// which was the #190 LB-3 narration bug.
func duplicateOf(existing []dbgen.ItineraryItem, dayNumber int, itemType, title string) *dbgen.ItineraryItem {
	norm := normalizeTitle(title)
	if norm == "" {
		return nil
	}
	newWords := significantWords(norm)
	for i, e := range existing {
		if !e.DayNumber.Valid || int(e.DayNumber.Int32) != dayNumber {
			continue
		}
		if !e.Title.Valid {
			continue
		}
		existNorm := normalizeTitle(e.Title.String)
		if existNorm == norm {
			return &existing[i]
		}
		if apart(itemType, norm, e.Type.String, existNorm) {
			continue
		}
		if strings.Contains(existNorm, norm) || strings.Contains(norm, existNorm) {
			return &existing[i]
		}
		// Word overlap on significant words.
		existWords := significantWords(existNorm)
		if wordOverlapRatio(newWords, existWords) >= dedupOverlapThreshold ||
			wordOverlapRatio(existWords, newWords) >= dedupOverlapThreshold {
			return &existing[i]
		}
	}
	return nil
}

// apart tells dinner at a hotel, or the ride there, from the stay, and
// breakfast from dinner at one place: they share its name and little else.
func apart(typeA, a, typeB, b string) bool {
	x, y := planKind(typeA, a), planKind(typeB, b)
	if x != "" && y != "" && x != y {
		return true
	}
	x, y = mealIn(a), mealIn(b)
	return x != "" && y != "" && x != y
}

func planKind(itemType, title string) string {
	switch strings.ToLower(itemType) {
	case "accommodation", "hotel", "vacation_rental":
		return "stay"
	case "meal", "restaurant", "nightlife":
		return "meal"
	case "transport", "transfer":
		if strings.Contains(title, "check in") || strings.Contains(title, "check-in") || strings.Contains(title, "check out") || strings.Contains(title, "check-out") ||
			strings.Contains(title, "cruise") && mealIn(title) != "" {
			return ""
		}
		return "ride"
	}
	if mealIn(title) != "" {
		return "meal"
	}
	return ""
}

func mealIn(title string) string {
	meal := ""
	for _, w := range strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if slices.Contains([]string{"breakfast", "brunch", "lunch", "dinner"}, w) {
			if meal != "" && meal != w {
				return ""
			}
			meal = w
		}
	}
	return meal
}

// significantWords returns the set of words longer than 3 chars (skips
// articles, prepositions, conjunctions that don't carry meaning).
func significantWords(s string) map[string]bool {
	words := make(map[string]bool)
	for _, w := range strings.Fields(s) {
		if len(w) > 3 {
			words[w] = true
		}
	}
	return words
}

// wordOverlapRatio returns the fraction of words in `a` that also appear in `b`.
func wordOverlapRatio(a, b map[string]bool) float64 {
	if len(a) == 0 {
		return 0
	}
	overlap := 0
	for w := range a {
		if b[w] {
			overlap++
		}
	}
	return float64(overlap) / float64(len(a))
}
