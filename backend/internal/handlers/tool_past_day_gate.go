package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
)

// pastDayGate holds the first call of a turn that puts something on a day of
// the trip that is over. "Move it to Friday" on the Sunday after the trip's
// only Friday went to that Friday, and was reported as done.
type pastDayGate struct {
	inner tools.Tool
	held  *heldDays
	start time.Time
	today int
}

// heldDays is shared by the gates of one turn: the calls that were held, by tool
// and days, each with the model call it came in.
type heldDays struct {
	mu    sync.Mutex
	calls map[string]int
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

// holdPastDays puts the gate in front of the tools that put items on a day.
func holdPastDays(planTools []tools.Tool, start time.Time, today int) []tools.Tool {
	held := &heldDays{calls: map[string]int{}}
	out := slices.Clone(planTools)
	for i, tool := range out {
		switch tool.Definition().Name {
		case "create_itinerary_items", "move_itinerary_items":
			out[i] = &pastDayGate{inner: tool, held: held, start: start, today: today}
		}
	}
	return out
}

func (g *pastDayGate) Definition() ai.ToolDefinition { return g.inner.Definition() }

func (g *pastDayGate) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	days, others := pastDays(args, g.today)
	if len(days) == 0 || !g.held.holds(g.inner.Definition().Name, days, chat.ModelCall(ctx)) {
		return g.inner.Execute(ctx, args)
	}
	day := days[0]
	slog.Info("plan change held", "day_is_over", day, "tool", g.inner.Definition().Name)
	status, next := chat.HeldDayStatus, "if the traveler named a weekday or date that has passed, tell them so and ask which day they mean; do not pick another day for them. Only if they are plainly noting down what they have already done, make the same call again now and it will be done."
	if others {
		status = chat.HeldSomeDaysStatus
		next = "if the traveler is noting down what they have already done, make the same call again now and it will be done. Otherwise make it again now with only the items for today and the days ahead, and tell them what you left out because its day is over."
	}
	return planResultJSON(map[string]any{
		"status": status,
		"message": fmt.Sprintf("NOTHING WAS CHANGED: Day %d, %s, is over (%s). Today is Day %d, %s.%s%s",
			day, tripDayLabel(g.start, day), daysAgo(g.today-day), g.today, tripDayLabel(g.start, g.today), chat.ForThisTurn, next),
	})
}

func daysAgo(n int) string {
	if n == 1 {
		return "yesterday"
	}
	return fmt.Sprintf("%d days ago", n)
}

// pastDays are the days before today that a call puts something on, in order,
// and whether it puts something on another day as well.
func pastDays(args json.RawMessage, today int) (past []int, others bool) {
	var call struct {
		ToDay json.RawMessage `json:"to_day"`
		Items []json.RawMessage
	}
	if json.Unmarshal(args, &call) != nil {
		return nil, false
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
			others = true
		default:
			past = append(past, day)
		}
	}
	slices.Sort(past)
	return slices.Compact(past), others
}
