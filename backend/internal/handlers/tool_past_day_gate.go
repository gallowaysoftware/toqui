package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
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
	hold  *questionHold
	start time.Time
	today int
}

// holdPastDays puts the gate in front of the tools that put items on a day.
func holdPastDays(planTools []tools.Tool, start time.Time, today int) []tools.Tool {
	hold := &questionHold{}
	out := slices.Clone(planTools)
	for i, tool := range out {
		switch tool.Definition().Name {
		case "create_itinerary_items", "move_itinerary_items":
			out[i] = &pastDayGate{inner: tool, hold: hold, start: start, today: today}
		}
	}
	return out
}

func (g *pastDayGate) Definition() ai.ToolDefinition { return g.inner.Definition() }

func (g *pastDayGate) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	day := pastDay(args, g.today)
	if day == 0 || !g.hold.holds(chat.ModelCall(ctx)) {
		return g.inner.Execute(ctx, args)
	}
	slog.Info("plan change held", "day_is_over", day, "tool", g.inner.Definition().Name)
	return planResultJSON(map[string]any{
		"status": chat.HeldDayStatus,
		"message": fmt.Sprintf("NOTHING WAS CHANGED: Day %d, %s, is over (%s). Today is Day %d, %s. If the traveler named a weekday or date that has passed, tell them so and ask which day they mean; do not pick another day for them.%s make the same call again now and it will be done.",
			day, tripDayLabel(g.start, day), daysAgo(g.today-day), g.today, tripDayLabel(g.start, g.today), chat.HeldDayAgain),
	})
}

func daysAgo(n int) string {
	if n == 1 {
		return "yesterday"
	}
	return fmt.Sprintf("%d days ago", n)
}

// pastDay is the first day before today that a call puts something on, or 0.
func pastDay(args json.RawMessage, today int) int {
	var call struct {
		ToDay json.RawMessage `json:"to_day"`
		Items []json.RawMessage
	}
	if json.Unmarshal(args, &call) != nil {
		return 0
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
		if day, err := wholeArg("day", nullAsAbsent(raw)); err == nil && day > 0 && day < today {
			return day
		}
	}
	return 0
}
