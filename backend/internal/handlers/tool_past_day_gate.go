package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
)

// pastDayGate holds the first call of a turn that puts something on a day of the
// trip that is over, or on another weekday than the message says. "Move it to
// Friday" on the Sunday after the trip's only Friday went to that Friday, and was
// reported as done.
type pastDayGate struct {
	inner tools.Tool
	held  *heldDays
	said  string // the traveler's message
	start time.Time
	today int
	days  int // of the trip
	moves bool
}

// heldDays is shared by the gates of one turn: the calls that were held, by tool
// and days, each with the model call it came in.
type heldDays struct {
	mu    sync.Mutex
	calls map[string]int
	// otherWeekdays is set once the model has made a call held for its weekday
	// again: a plan saved day by day would be held on each of them.
	otherWeekdays bool
	redated       bool // the dates of the trip were changed in this turn
	// once is the model call that was held for each of the reasons that count once
	// a turn: a plan is saved day by day, and would be held on each of them.
	once map[string]int
}

func (h *heldDays) holdsOnce(why string, modelCall int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.once == nil {
		h.once = map[string]int{}
	}
	if _, seen := h.once[why]; !seen {
		h.once[why] = modelCall
	}
	return h.once[why] == modelCall
}

// holds reports whether a call is to be held. Only the same tool for the same
// days goes through later in the turn: a model that was refused one day is not
// to try the next.
func (h *heldDays) holds(tool string, days []int, modelCall int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := fmt.Sprint(tool, days)
	in, seen := h.calls[key]
	if !seen {
		h.calls[key] = modelCall
	}
	return !seen || in == modelCall
}

func (h *heldDays) holdsWeekday(tool string, days []int, modelCall int) bool {
	h.mu.Lock()
	meant := h.otherWeekdays
	h.mu.Unlock()
	if meant || h.holds(tool, days, modelCall) {
		return !meant
	}
	h.mu.Lock()
	h.otherWeekdays = true
	h.mu.Unlock()
	return false
}

// tellsOf reports whether a message is about what was done on days that are over:
// it is noted there. Asked to make the call again, the model at times said that
// it had, or noted it on today.
func tellsOf(said string, days []int, today int) bool {
	return whatWasDone.MatchString(said) || ((saysYesterday(said) || lastNight.MatchString(said)) && slices.Equal(days, []int{today - 1}))
}

var lastNight = regexp.MustCompile(`(?i)\blast night\b`)

var whatWasDone = regexp.MustCompile(`(?i)\b(?:(?:we|i)(?: just| already| also)? (?:had|ate|went|visited|tried|walked)|(?:we|i)['’]ve(?: just| already| also)? (?:had|eaten|been|visited|tried))\b`)

// holdWrongDays puts the gate in front of the tools that put items on a day. said
// is the traveler's message, and today is 1 unless the trip is under way.
func holdWrongDays(planTools []tools.Tool, said string, start time.Time, today, days int) []tools.Tool {
	held := &heldDays{calls: map[string]int{}}
	out := slices.Clone(planTools)
	for i, tool := range out {
		switch name := tool.Definition().Name; name {
		case "create_itinerary_items", "move_itinerary_items":
			out[i] = &pastDayGate{inner: tool, held: held, said: said, start: start, today: today, days: days, moves: name == "move_itinerary_items"}
		case "update_trip":
			out[i] = &tripChange{Tool: tool, held: held}
		}
	}
	return out
}

// tripChange ends the gate's work for the turn once the dates of the trip are
// changed: the gate knows those it had before.
type tripChange struct {
	tools.Tool
	held *heldDays
}

func (t *tripChange) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	result, err := t.Tool.Execute(ctx, args)
	var call struct {
		Start string `json:"start_date"`
		End   string `json:"end_date"`
	}
	var done struct {
		Error string `json:"error"`
	}
	_, _ = json.Unmarshal(args, &call), json.Unmarshal(result, &done)
	if err == nil && done.Error == "" && call.Start+call.End != "" {
		t.held.mu.Lock()
		t.held.redated = true
		t.held.mu.Unlock()
	}
	return result, err
}

// offered reports whether a call was held for a reason: what that told the model
// to do is not held in its turn.
func (h *heldDays) offered(why string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, held := h.once[why]
	return held
}

func (h *heldDays) isRedated() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.redated
}

func (g *pastDayGate) Definition() ai.ToolDefinition { return g.inner.Definition() }

func (g *pastDayGate) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if g.held.isRedated() {
		return g.inner.Execute(ctx, args)
	}
	name := g.inner.Definition().Name
	named, outside := g.daysNamed()
	if len(named) == 1 && named[0] >= g.today && name == "create_itinerary_items" {
		args = onDay(args, named[0])
	}
	days, ahead := daysOf(args, g.today)
	if outside != "" && g.held.holdsOnce("date_outside_trip", chat.ModelCall(ctx)) {
		slog.Info("plan change held", "date_outside_trip", true, "tool", name)
		return planResultJSON(map[string]any{
			"status": chat.HeldNoSuchDayStatus,
			"message": fmt.Sprintf("NOTHING WAS CHANGED: the traveler named %s, and the trip runs from %s to %s.%sif that is the day they want this on, tell them that it is not in the trip and ask what they want: another day, or other dates for the trip. Do not pick a day for them. If the date is about something else, make the same call again now.",
				outside, tripDayLabel(g.start, 1), tripDayLabel(g.start, g.days), chat.ForThisTurn),
		})
	}
	was := 0 // the day that is over which the message is about
	if speaksOfYesterday(g.said) {
		was = g.today - 1
	} else if len(named) == 1 && named[0] < g.today && len(ahead) == 0 {
		was = named[0]
	}
	if name == "create_itinerary_items" && was > 0 && len(days) == 0 && !slices.ContainsFunc(newItems(args), newItem.isBeside) && g.held.holdsOnce("day_before", chat.ModelCall(ctx)) {
		slog.Info("plan change held", "about_day", was, "tool", name)
		return planResultJSON(map[string]any{
			"status": chat.HeldOtherDayStatus,
			"message": fmt.Sprintf("NOTHING WAS CHANGED: the traveler speaks of Day %d, %s, which was %s, and this call is not for that day.%sif they are telling you what they did then, make the call again now with day_number %d. If not, make the same call again now, with the day it is for. Nothing is saved until you do.",
				was, tripDayLabel(g.start, was), daysAgo(g.today-was), chat.ForThisTurn, was),
		})
	}
	if items := newItems(args); name == "create_itinerary_items" && len(items) == 1 && len(nullAsAbsent(items[0].Start)) == 0 {
		if at := timeNamed(g.said); at != "" && g.held.holdsOnce("time", chat.ModelCall(ctx)) {
			slog.Info("plan change held", "without_its_time", true, "tool", name)
			return planResultJSON(map[string]any{
				"status": chat.HeldTimeStatus,
				"message": fmt.Sprintf("NOTHING WAS CHANGED: the traveler said %s, and this call has no start_time.%smake the call again now, with start_time %q if that is when it starts. If it is not, make the same call again now. Nothing is saved until you do.",
					at, chat.ForThisTurn, at),
			})
		}
	}
	if meant := g.namedInstead(ahead); meant > 0 && len(days) == 0 && g.held.holdsWeekday(name, ahead, chat.ModelCall(ctx)) {
		slog.Info("plan change held", "named_day", meant, "instead_on", ahead[0], "tool", name)
		if meant < g.today {
			return g.isOver(meant, chat.HeldDayStatus, "the traveler named that day, and not the one you chose. Tell them that it has passed and ask which day they mean. Only if they did ask for the day you chose, make the same call again now: nothing is saved until you do.")
		}
		return planResultJSON(map[string]any{
			"status": chat.HeldOtherDayStatus,
			"message": fmt.Sprintf("NOTHING WAS CHANGED: the traveler named the weekday or date of Day %d, %s, and this call is for Day %d, %s.%sif they mean Day %d, make the call again now for that day. If they did ask for Day %d, make the same call again now. Nothing is saved until you do.",
				meant, tripDayLabel(g.start, meant), ahead[0], tripDayLabel(g.start, ahead[0]), chat.ForThisTurn, meant, ahead[0]),
		})
	}
	if len(days) == 0 || (name == "create_itinerary_items" && (tellsOf(g.said, days, g.today) || g.held.offered("day_before") && slices.Equal(days, []int{was}))) || !g.held.holds(name, days, chat.ModelCall(ctx)) {
		return g.inner.Execute(ctx, args)
	}
	day := days[0]
	slog.Info("plan change held", "day_is_over", day, "tool", name)
	status, next := chat.HeldDayStatus, "if the traveler named a weekday or date that has passed, tell them so and ask which day they mean; do not pick another day for them. Only if they are plainly telling you what they have already done, make the same call again now: it is not saved until you do."
	if len(ahead) > 0 {
		status = chat.HeldSomeDaysStatus
		next = "if the traveler is noting down what they have already done, make the same call again now: nothing is saved until you do. Otherwise make it again now with only the items for today and the days ahead, and tell them what you left out because its day is over."
	}
	return g.isOver(day, status, next)
}

func (g *pastDayGate) isOver(day int, status, next string) (json.RawMessage, error) {
	return planResultJSON(map[string]any{
		"status": status,
		"message": fmt.Sprintf("NOTHING WAS CHANGED: Day %d, %s, is over (%s). Today is Day %d, %s.%s%s",
			day, tripDayLabel(g.start, day), daysAgo(g.today-day), g.today, tripDayLabel(g.start, g.today), chat.ForThisTurn, next),
	})
}

// namedInstead is the day of the trip that the traveler named by its weekday
// where the call is for days of other weekdays: the next such day, else the one
// that is over; or 0. Asked to move something to a Friday that was over the
// model chose a Monday, and called a Monday "Thursday".
func (g *pastDayGate) namedInstead(ahead []int) int {
	weekdays, dates, numbered := weekdaysNamed(g.said), datesNamed(g.said, g.moves), daysByNumber(g.said)
	isNamed := func(day int) bool {
		at := g.start.AddDate(0, 0, day-1)
		return weekdays[at.Weekday()] || slices.ContainsFunc(dates, func(d namedDate) bool { return d.is(at) })
	}
	if len(weekdays)+len(dates) == 0 || len(ahead) == 0 || slices.ContainsFunc(ahead, func(day int) bool { return isNamed(day) || slices.Contains(numbered, day) }) {
		return 0
	}
	for day := g.today; day <= g.days; day++ {
		if isNamed(day) {
			return day
		}
	}
	for day := g.today - 1; day > 0; day-- {
		if isNamed(day) {
			return day
		}
	}
	return 0
}

// daysNamed are the days of the trip a message means by a date or a weekday, a
// weekday being the next one; and the date it names if that is none of them and it
// names no other day.
func (g *pastDayGate) daysNamed() (days []int, outside string) {
	if g.days <= 0 {
		return nil, ""
	}
	dates, weekdays := datesNamed(g.said, g.moves), weekdaysNamed(g.said)
	own := map[time.Weekday]bool{} // those the dates fall on
	for _, d := range dates {
		found := false
		for day := 1; day <= g.days; day++ {
			if at := g.start.AddDate(0, 0, day-1); d.is(at) {
				days, found = append(days, day), true
				own[at.Weekday()] = true
				break
			}
		}
		if !found {
			for year := g.start.Year() - 1; year <= g.start.Year()+1; year++ {
				own[time.Date(year, d.month, d.day, 0, 0, 0, 0, time.UTC).Weekday()] = true
			}
			outside = fmt.Sprintf("%s %d", d.month, d.day)
			if d.year != 0 {
				outside += fmt.Sprintf(", %d", d.year)
			}
		}
	}
	for weekday := range weekdays {
		if own[weekday] {
			continue
		}
		from := g.today
		if strings.Contains(strings.ToLower(g.said), "next "+strings.ToLower(weekday.String())) {
			if from == 1 {
				continue // the trip may not have begun: this one, or the one after
			}
			from++
		}
		for day := from; day <= g.days; day++ {
			if g.start.AddDate(0, 0, day-1).Weekday() == weekday {
				days = append(days, day)
				break
			}
		}
	}
	if len(dates) != 1 || len(days) > 0 || namesToday(g.said) || len(daysByNumber(g.said)) > 0 {
		outside = ""
	}
	return days, outside
}

func weekdaysNamed(said string) map[time.Weekday]bool {
	named := map[time.Weekday]bool{}
	for _, m := range weekdayName.FindAllStringSubmatch(strings.ToLower(said), -1) {
		for day := time.Sunday; day <= time.Saturday; day++ {
			if strings.EqualFold(day.String(), m[1]) {
				named[day] = true
			}
		}
	}
	return named
}

var weekdayName = regexp.MustCompile(`\b(?:to|on|for|this|next|our|my|no,?) ((?:mon|tues|wednes|thurs|fri|satur|sun)day)\b(?:$|[^'’])`)

func daysAgo(n int) string {
	if n == 1 {
		return "yesterday"
	}
	return fmt.Sprintf("%d days ago", n)
}

// daysOf are the days that a call puts something on, in order: those before
// today, and the others.
func daysOf(args json.RawMessage, today int) (past, ahead []int) {
	var call struct {
		ToDay json.RawMessage `json:"to_day"`
		Items []json.RawMessage
	}
	if json.Unmarshal(args, &call) != nil {
		return nil, nil
	}
	days := []json.RawMessage{call.ToDay}
	for _, raw := range call.Items {
		var item struct {
			Day json.RawMessage `json:"day_number"`
		}
		if json.Unmarshal(raw, &item) == nil {
			days = append(days, item.Day)
		}
	}
	for _, raw := range days {
		day, err := wholeArg("day", nullAsAbsent(raw))
		switch {
		case err != nil || day <= 0:
		case day >= today:
			ahead = append(ahead, day)
		default:
			past = append(past, day)
		}
	}
	slices.Sort(past)
	slices.Sort(ahead)
	return slices.Compact(past), slices.Compact(ahead)
}
