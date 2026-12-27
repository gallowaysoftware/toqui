package handlers

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// planRefLen is how many hex digits of an item's id the model is shown, and
// the fewest it may send back. Eight is the id's first group: short enough to
// copy, and two items of one trip share it in about one trip of 60 items in
// two million.
const planRefLen = 8

const planNowTouched = `plan_now in this result is how the days this call touched are stored now: for the rest of this turn it replaces what the "Existing itinerary" list in your instructions shows for those days, which is the plan as it was before. Tell the traveler only what plan_now shows.`

const planNowWhole = `plan_now in this result is the whole plan as it is stored now: for the rest of this turn it replaces the "Existing itinerary" list in your instructions. Take refs from plan_now.`

const bookedStay = `A whole-day change does not take an item that belongs to a booking; to move or remove one, name it by its ref.`

const placedStay = `Clearing a day does not take what was put on it earlier in this same turn; to remove one of those as well, name it by its ref.`

// planTurn is what the plan tools of one chat turn have put on a day so far:
// the items created, and the items moved from another day. A day cleared
// later in the turn keeps them, because "put X on day 7 and drop what was
// there" reaches the tools in either order.
type planTurn struct {
	said   string // the traveler's message
	mu     sync.Mutex
	placed []uuid.UUID
	booked map[uuid.UUID]int // the booked items a move was held for, with the model call
	day    *int              // the model call a move of a whole day was held in
}

// holdsDay reports whether a move of a whole day is held: those of one model call are.
func (p *planTurn) holdsDay(modelCall int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.day == nil {
		p.day = &modelCall
	}
	return *p.day == modelCall
}

// holdsBooked reports whether a move of booked items is held: that of each is,
// once a turn.
func (p *planTurn) holdsBooked(items []dbgen.ItineraryItem, modelCall int) (held bool) {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.booked == nil {
		p.booked = map[uuid.UUID]int{}
	}
	for _, it := range items {
		in, seen := p.booked[it.ID]
		if !seen {
			p.booked[it.ID] = modelCall
		}
		held = held || !seen || in == modelCall
	}
	return held
}

func (p *planTurn) created(items []dbgen.ItineraryItem) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, it := range items {
		p.placed = append(p.placed, it.ID)
	}
}

func (p *planTurn) moved(moved []trip.MovedItem) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range moved {
		if m.FromDay != planItemDay(m.Item) {
			p.placed = append(p.placed, m.Item.ID)
		}
	}
}

func (p *planTurn) placedSoFar() []uuid.UUID {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.placed)
}

// Every method answers trip.ErrNotOwnerOrEditor to a caller who is not the
// trip's owner or an accepted editor at the moment of the call: the tools are
// built when a turn starts, and access can end before they run.
type planEditor interface {
	GetItineraryForOwnerOrEditor(ctx context.Context, callerID, tripID uuid.UUID) ([]dbgen.ItineraryItem, error)
	GetByIDOrCollaborator(ctx context.Context, userID, tripID uuid.UUID) (*dbgen.Trip, error)
	MoveItineraryItems(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, targetDay, targetPos int, displaced trip.Displaced) (*trip.PlanEdit, error)
	MoveItineraryItemsBeside(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, anchor uuid.UUID, after bool) (*trip.PlanEdit, error)
	MoveItineraryDays(ctx context.Context, userID, tripID uuid.UUID, fromDay, toDay, count int, displaced trip.Displaced, between trip.JourneysBetween) (*trip.PlanEdit, error)
	RemoveItineraryItems(ctx context.Context, userID, tripID uuid.UUID, itemIDs []uuid.UUID, days []int, keep []uuid.UUID) (*trip.PlanEdit, error)
	EditItineraryItems(ctx context.Context, userID, tripID uuid.UUID, edits []trip.ItemEdit) (*trip.PlanEdit, error)
}

func planItemHex(id uuid.UUID) string {
	return hex.EncodeToString(id[:])
}

// planRefs gives each item its ref: the first planRefLen hex digits of its
// id, or as many more as tell it from every other item given.
func planRefs(items []dbgen.ItineraryItem) map[uuid.UUID]string {
	refs := make(map[uuid.UUID]string, len(items))
	for n := planRefLen; n <= 2*len(uuid.UUID{}) && len(refs) < len(items); n++ {
		shared := make(map[string]int)
		for _, it := range items {
			if _, done := refs[it.ID]; !done {
				shared[planItemHex(it.ID)[:n]]++
			}
		}
		for _, it := range items {
			if _, done := refs[it.ID]; done {
				continue
			}
			if prefix := planItemHex(it.ID)[:n]; shared[prefix] == 1 {
				refs[it.ID] = prefix
			}
		}
	}
	return refs
}

// refDigits is token as the hex digits an id is matched by, or "" when it
// cannot be a ref. Fewer than planRefLen digits name nothing, so that a word
// that happens to be hex ("cafe") is never an item.
func refDigits(token string) string {
	digits := strings.ToLower(strings.ReplaceAll(token, "-", ""))
	if len(digits) < planRefLen {
		return ""
	}
	if _, err := hex.DecodeString(digits + strings.Repeat("0", len(digits)%2)); err != nil {
		return ""
	}
	return digits
}

func itemsWithRef(items []dbgen.ItineraryItem, digits string) []dbgen.ItineraryItem {
	if digits == "" {
		return nil
	}
	var matched []dbgen.ItineraryItem
	for _, it := range items {
		if strings.HasPrefix(planItemHex(it.ID), digits) {
			matched = append(matched, it)
		}
	}
	return matched
}

var refToken = regexp.MustCompile(`[0-9A-Za-z]+`)

// holdsRef reports whether any word of text is the ref of an item. A dash
// ends a word: two refs can be joined by one.
func holdsRef(items []dbgen.ItineraryItem, text string) bool {
	return slices.ContainsFunc(refToken.FindAllString(text, -1), func(token string) bool {
		return len(itemsWithRef(items, refDigits(token))) > 0
	})
}

var refEntry = regexp.MustCompile(`(?s)^(?:\[\s*([0-9A-Za-z-]+)\s*\]|([0-9A-Za-z-]+))(.*)$`)

// resolvePlanRef returns the items whose id starts with the ref in entry. An
// entry is the ref, with or without its brackets, and after it nothing or the
// item's own title. Whatever else follows may name another item, and acting
// on the first alone could delete that one, in a move that removes what a day
// holds; so the entry resolves to nothing, and crowded reports that it did
// hold a ref.
func resolvePlanRef(items []dbgen.ItineraryItem, entry string) (matched []dbgen.ItineraryItem, crowded bool) {
	entry = strings.TrimSpace(entry)
	if parts := refEntry.FindStringSubmatch(entry); parts != nil {
		rest := sanitizeForPrompt(parts[3], 0)
		for _, it := range itemsWithRef(items, refDigits(parts[1]+parts[2])) {
			if rest == "" || rest == strings.TrimSpace(planTitle(it)) || rest == sanitizeForPrompt(it.Title.String, 0) {
				matched = append(matched, it)
			}
		}
	}
	return matched, len(matched) == 0 && holdsRef(items, entry)
}

// A ref that names no item, or more than one, is left out and explained in
// problems.
func resolvePlanRefs(items []dbgen.ItineraryItem, refs []string) (ids []uuid.UUID, problems []string) {
	shown := planRefs(items)
	for _, ref := range refs {
		matched, crowded := resolvePlanRef(items, ref)
		switch {
		case crowded:
			problems = append(problems, fmt.Sprintf("%q holds more than a ref, so nothing was done with it: send the refs alone in items, as a list with one ref in each entry", sanitizeForPrompt(ref, 80)))
		case len(matched) == 0:
			problems = append(problems, fmt.Sprintf("no such item: nothing on this trip has the ref %q", sanitizeForPrompt(ref, 80)))
		case len(matched) == 1:
			ids = append(ids, matched[0].ID)
		default:
			candidates := make([]string, len(matched))
			for i, it := range matched {
				candidates[i] = fmt.Sprintf("%s on %s", planItemLabel(it, shown[it.ID]), planDayName(planItemDay(it)))
			}
			problems = append(problems, fmt.Sprintf("the ref %q matches %d items, so nothing was done with it: %s. Send the full ref of the one you mean", sanitizeForPrompt(ref, 80), len(matched), strings.Join(candidates, "; ")))
		}
	}
	return ids, problems
}

func planItemDay(it dbgen.ItineraryItem) int {
	if !it.DayNumber.Valid {
		return 0
	}
	return int(it.DayNumber.Int32)
}

func planDayName(day int) string {
	if day < 1 {
		return "Unscheduled"
	}
	return fmt.Sprintf("Day %d", day)
}

// planTitleLen caps a stored title shown to the model: it is the traveler's
// text, up to 512 characters with line breaks.
const planTitleLen = 80

func planTitle(it dbgen.ItineraryItem) string {
	if title := sanitizeForPrompt(it.Title.String, planTitleLen); title != "" {
		return title
	}
	return "(untitled)"
}

// planItemLabel is an item as the model is shown it, in its instructions and
// in tool results alike. An empty ref leaves the ref out, for a viewer.
func planItemLabel(it dbgen.ItineraryItem, ref string) string {
	label := planTitle(it)
	if ref != "" {
		label = "[" + ref + "] " + label
	}
	when := timesText(planItemTimes(it))
	switch {
	case it.BookingID.Valid && when != "":
		label += " (booked, " + when + ")"
	case it.BookingID.Valid:
		label += " (booked)"
	case when != "":
		label += " (" + when + ")"
	}
	return label
}

// planItemTimes is an item's times as the model is shown them. Only the
// item's own zone is used: a booked time read in another one may be wrong,
// and the bookings in the prompt have it.
func planItemTimes(it dbgen.ItineraryItem) trip.Times {
	return trip.ItemTimes(dbgen.Trip{}, it)
}

func timesText(t trip.Times) string {
	switch {
	case !t.Start.Valid():
		return ""
	case !t.End.Valid():
		return t.Start.String()
	case t.PastMidnight():
		return fmt.Sprintf("%s to %s the next day", t.Start, t.End)
	}
	return fmt.Sprintf("%s to %s", t.Start, t.End)
}

// planDay is one day of the plan as a tool result shows it. An item's
// position in the day is its place in Items. Day 0 holds the items with no
// day.
type planDay struct {
	Day int `json:"day"`
	// ThroughDay ends a run of days with nothing on them.
	ThroughDay  int      `json:"through_day,omitempty"`
	Unscheduled bool     `json:"unscheduled,omitempty"`
	Date        string   `json:"date,omitempty"`
	Items       []string `json:"items"`
}

// planDayItems is what a day holds in the order the app shows it. Items with
// no day have no order of the clock.
func planDayItems(plan []dbgen.ItineraryItem, day int) []dbgen.ItineraryItem {
	var items []dbgen.ItineraryItem
	for _, it := range plan {
		if planItemDay(it) == day {
			items = append(items, it)
		}
	}
	if day < 1 {
		return items
	}
	return trip.InClockOrder(items)
}

// planPosition is an item's place in its day as the app shows it, from 1.
func planPosition(plan []dbgen.ItineraryItem, item dbgen.ItineraryItem) int {
	day := planItemDay(item)
	if day < 1 {
		return int(item.OrderInDay.Int32)
	}
	return 1 + slices.IndexFunc(planDayItems(plan, day), func(it dbgen.ItineraryItem) bool { return it.ID == item.ID })
}

// planDaysNow lists the given days. One with nothing on it is listed empty.
func planDaysNow(plan []dbgen.ItineraryItem, start pgtype.Date, days []int) []planDay {
	refs := planRefs(plan)
	out := make([]planDay, 0, len(days))
	for _, day := range days {
		d := planDay{Day: day, Unscheduled: day < 1, Items: []string{}}
		if start.Valid && day >= 1 {
			d.Date = tripDayLabel(start.Time, day)
		}
		for _, it := range planDayItems(plan, day) {
			d.Items = append(d.Items, planItemLabel(it, refs[it.ID]))
		}
		out = append(out, d)
	}
	return out
}

// planWholeNow is every day of the plan up to lastDay, or up to the last one
// planned when lastDay is 0. Days with nothing on them are given as runs,
// except those in also, which a change just touched.
func planWholeNow(plan []dbgen.ItineraryItem, start pgtype.Date, lastDay int, also ...int) []planDay {
	days := slices.Clone(also)
	for _, it := range plan {
		if day := planItemDay(it); !slices.Contains(days, day) {
			days = append(days, day)
		}
	}
	slices.Sort(days)
	var out []planDay
	reached := 0
	emptyUpTo := func(day int) {
		if day <= reached {
			return
		}
		run := planDaysNow(nil, start, []int{reached + 1})[0]
		if day > run.Day {
			run.ThroughDay = day
			if start.Valid {
				run.Date += " to " + tripDayLabel(start.Time, day)
			}
		}
		out = append(out, run)
	}
	for _, d := range planDaysNow(plan, start, days) {
		if d.Day > 0 {
			emptyUpTo(d.Day - 1)
			reached = d.Day
		}
		out = append(out, d)
	}
	emptyUpTo(lastDay)
	return out
}

// planAsItIs is planWholeNow for an answer to a call that changed nothing. A
// trip that cannot be read leaves out its dates and the empty days at its end.
func planAsItIs(ctx context.Context, tripSvc planEditor, userID, tripID uuid.UUID, items []dbgen.ItineraryItem) []planDay {
	t, err := tripSvc.GetByIDOrCollaborator(ctx, userID, tripID)
	if err != nil {
		slog.Warn("could not read the trip for its dates", "trip_id", tripID, "error", err)
		return planWholeNow(items, pgtype.Date{}, 0)
	}
	return planWholeNow(items, t.StartDate, trip.LastDay(*t))
}

func planItemEntry(it dbgen.ItineraryItem, ref string) map[string]any {
	entry := map[string]any{"ref": ref, "title": planTitle(it)}
	if it.BookingID.Valid {
		entry["booked"] = true
	}
	when := planItemTimes(it)
	if when.Start.Valid() {
		entry["start_time"] = when.Start.String()
	}
	if when.End.Valid() {
		entry["end_time"] = when.End.String()
	}
	return entry
}

func planNowNote(whole bool) string {
	if whole {
		return planNowWhole
	}
	return planNowTouched
}

// plan_now is the days the change touched or, with whole, every day.
func planEditResult(edit *trip.PlanEdit, whole bool) map[string]any {
	refs := planRefs(edit.Plan)
	// A removed item is named by the ref it had while it was on the plan.
	refsBefore := planRefs(append(slices.Clone(edit.Plan), edit.Removed...))
	result := map[string]any{"plan_now": planDaysNow(edit.Plan, edit.Trip.StartDate, edit.Days)}
	if whole {
		result["plan_now"] = planWholeNow(edit.Plan, edit.Trip.StartDate, trip.LastDay(edit.Trip), edit.Days...)
	}
	if len(edit.Moved) > 0 {
		moved := make([]map[string]any, len(edit.Moved))
		for i, m := range edit.Moved {
			moved[i] = planItemEntry(m.Item, refs[m.Item.ID])
			moved[i]["from"] = planDayName(m.FromDay)
			moved[i]["to"] = planDayName(planItemDay(m.Item))
			moved[i]["position"] = planPosition(edit.Plan, m.Item)
		}
		result["moved"] = moved
	}
	if len(edit.Edited) > 0 {
		changed := make([]map[string]any, len(edit.Edited))
		for i, e := range edit.Edited {
			changed[i] = planItemEntry(e.Item, refs[e.Item.ID])
			changed[i]["day"] = planDayName(planItemDay(e.Item))
			changed[i]["changes"] = itemChanges(e)
		}
		result["changed"] = changed
	}
	if len(edit.Unchanged) > 0 {
		unchanged := make([]map[string]any, len(edit.Unchanged))
		for i, it := range edit.Unchanged {
			unchanged[i] = planItemEntry(it, refs[it.ID])
			unchanged[i]["day"] = planDayName(planItemDay(it))
		}
		result["unchanged"] = unchanged
	}
	if len(edit.Removed) > 0 {
		removed := make([]map[string]any, len(edit.Removed))
		for i, it := range edit.Removed {
			removed[i] = planItemEntry(it, refsBefore[it.ID])
			removed[i]["day"] = planDayName(planItemDay(it))
		}
		result["removed"] = removed
	}
	var stayed []map[string]any
	for _, it := range edit.Booked {
		entry := planItemEntry(it, refs[it.ID])
		entry["day"] = planDayName(planItemDay(it))
		stayed = append(stayed, entry)
	}
	for _, it := range edit.Kept {
		entry := planItemEntry(it, refs[it.ID])
		entry["day"] = planDayName(planItemDay(it))
		entry["put_there_this_turn"] = true
		stayed = append(stayed, entry)
	}
	if len(stayed) > 0 {
		result["left_in_place"] = stayed
	}
	return result
}

// byClockNote says where the clock put the items that did not go where they
// were asked to. change names the tool that changes a time, if the model has it.
func byClockNote(plan, kept []dbgen.ItineraryItem, change string) string {
	if len(kept) == 0 {
		return ""
	}
	if change != "" {
		change = " (" + change + ")"
	}
	refs := planRefs(plan)
	where := make([]string, len(kept))
	for i, it := range kept {
		where[i] = fmt.Sprintf("%s is at position %d of %s", planItemLabel(it, refs[it.ID]), planPosition(plan, it), planDayName(planItemDay(it)))
	}
	return "NOT WHERE THIS CALL ASKED: items with a time stay in the order of the clock, so " + strings.Join(where, "; ") +
		". To have one elsewhere in the day its time has to change" + change + ", which is for the traveler to say: tell them, and do not send this again."
}

func planEditProblem(err error, verb string) map[string]any {
	var outside *trip.DayOutOfRangeError
	var empty *trip.NothingToMoveError
	var unfit *trip.ItemEditError
	var held *trip.DaysHeldError
	var needed *trip.JourneyNeededError
	switch {
	case errors.As(err, &held):
		message := fmt.Sprintf("NOTHING WAS %s. There is already something on %s (%s), and the call did not say what happens to it. Make the same call again (from_day %d, day_count %d, to_day %d) with existing: \"swap\" to exchange the days, which is what flipping or swapping two parts of the trip means; \"keep\" to have both on those days; \"remove\" to delete what is there, only if the traveler asked for that.",
			verb, daySpan(held.Day, held.Day+held.Count-1), plural(held.Items, "item", "items"), held.FromDay, held.Count, held.Day)
		if held.Journeys != nil {
			message += " For \"swap\": " + askWhichJourney(held.Journeys)
		}
		return map[string]any{"error": "existing_needed", "message": message}
	case errors.As(err, &needed):
		return map[string]any{
			"error":   "journey_needed",
			"message": fmt.Sprintf("NOTHING WAS %s. %s", verb, askWhichJourney(needed)),
		}
	case errors.As(err, &unfit):
		return map[string]any{
			"error":   "invalid_edit",
			"message": fmt.Sprintf("NOTHING WAS %s. What was sent for %q does not work: %s.", verb, planTitle(unfit.Item), unfit.Err),
		}
	case errors.As(err, &empty):
		from := daySpan(empty.FromDay, empty.FromDay+empty.Count-1)
		why := fmt.Sprintf("There is nothing on %s to move, so nothing was changed; what to_day holds is still there.", from)
		if len(empty.Booked) > 0 {
			refs := planRefs(empty.Plan)
			held := make([]string, len(empty.Booked))
			for i, it := range empty.Booked {
				held[i] = planItemLabel(it, refs[it.ID])
			}
			why = fmt.Sprintf("All that %s holds is booked: %s. %s Nothing was changed; what to_day holds is still there.", from, strings.Join(held, "; "), bookedStay)
		}
		return map[string]any{
			"error":   "nothing_on_from_day",
			"message": "NOTHING WAS MOVED OR REMOVED. " + why,
		}
	case errors.As(err, &outside) && outside.SentBack && outside.LastDay > 0:
		return map[string]any{
			"error":   "day_outside_trip",
			"message": fmt.Sprintf("NOTHING WAS %s. A swap would put what to_day holds on Day %d, which is outside the trip: it has days 1 to %d. To bring what from_day holds into the trip and leave the rest where it is, call again with existing \"keep\".", verb, outside.Day, outside.LastDay),
		}
	case errors.As(err, &outside) && outside.LastDay > 0:
		return map[string]any{
			"error":   "day_outside_trip",
			"message": fmt.Sprintf("NOTHING WAS %s. Day %d is outside the trip, which has days 1 to %d. Use a day in that range, or tell the traveler the trip has no such day.", verb, outside.Day, outside.LastDay),
		}
	case errors.As(err, &outside):
		return map[string]any{
			"error":   "invalid_day",
			"message": fmt.Sprintf("NOTHING WAS %s. %d is not a day number: days are numbered from 1.", verb, outside.Day),
		}
	case errors.Is(err, trip.ErrNotOwnerOrEditor):
		return map[string]any{
			"error":   "forbidden",
			"message": fmt.Sprintf("NOTHING WAS %s. The person you are talking to can no longer edit this trip. Tell them so. Do NOT retry.", verb),
		}
	case errors.Is(err, trip.ErrAnchorMoves):
		return map[string]any{
			"error":   "beside_itself",
			"message": fmt.Sprintf("NOTHING WAS %s. The item given as after or before is one of the items being moved. Name the item they should stand next to, which stays where it is.", verb),
		}
	case errors.Is(err, trip.ErrAnchorHasNoDay):
		return map[string]any{
			"error":   "no_day",
			"message": fmt.Sprintf("NOTHING WAS %s. The item given as after or before has no day itself (it is unscheduled), so nothing can go next to it. Give to_day, or give that item a day first.", verb),
		}
	case errors.Is(err, trip.ErrItineraryItemNotFound):
		return map[string]any{
			"error":   "no_such_item",
			"message": fmt.Sprintf("NOTHING WAS %s. One of the items is no longer on the trip. Do NOT tell the traveler anything changed.", verb),
		}
	default:
		return map[string]any{
			"error":   "temporary_problem",
			"message": fmt.Sprintf("NOTHING WAS %s because of a temporary problem. Tell the traveler it did not go through and they can ask again.", verb),
		}
	}
}

// askWhichJourney gives the call to make in full: asked for the one argument,
// the model sent it and left out day_count.
func askWhichJourney(needed *trip.JourneyNeededError) string {
	refs := planRefs(needed.Plan)
	names := make([]string, len(needed.Journeys))
	for i, it := range needed.Journeys {
		names[i] = fmt.Sprintf("[%s] %q on %s", refs[it.ID], planTitle(it), planDayName(planItemDay(it)))
	}
	call := fmt.Sprintf(`{"from_day":%d,"day_count":%d,"to_day":%d,"existing":"swap","journey_between":`, needed.FromDay, needed.Count, needed.ToDay)
	example := "REF"
	if len(needed.Journeys) == 1 {
		example = refs[needed.Journeys[0].ID]
	}
	ask := fmt.Sprintf(`Where the two parts meet there is %s. What takes the traveler from the one part of the trip to the other, such as the train between two cities, stays there; an arrival, a flight home, a day trip or a local ride moves with its day. If one of these stays, call again with %s[%q]}, with the refs of those that stay in journey_between. If none does, call again with %s["none"]}.`,
		strings.Join(names, " and "), call, example, call)
	if needed.Blocker != nil {
		ask += fmt.Sprintf(" %q stands between the one you named and the other part: name both or neither.", planTitle(*needed.Blocker))
	}
	return ask
}

// planResultJSON writes a tool result with &, < and > as they are. The
// default encoding turns them into \u0026 and the like, and a title has to
// reach the model the way the traveler wrote it.
func planResultJSON(result map[string]any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(result); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
