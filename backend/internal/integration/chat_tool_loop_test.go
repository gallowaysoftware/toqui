//go:build integration

package integration

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// scriptedAIProvider plays one canned turn per ChatStream call and repeats
// the last one if the loop asks for more than the script holds.
type scriptedAIProvider struct {
	mu    sync.Mutex
	turns [][]ai.Event
	calls int
}

func (p *scriptedAIProvider) ChatStream(_ context.Context, _ *ai.ChatRequest) (<-chan ai.Event, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	turn := p.turns[min(p.calls, len(p.turns)-1)]
	p.calls++
	ch := make(chan ai.Event, len(turn))
	for _, e := range turn {
		ch <- e
	}
	close(ch)
	return ch, nil
}

func (p *scriptedAIProvider) Name() string { return "scripted" }

func toolTurn(id, args string) []ai.Event {
	return []ai.Event{
		{Type: ai.EventToolCall, Tool: &ai.ToolCall{ID: id, Name: "create_itinerary_items", Arguments: args}},
		{Type: ai.EventDone, StopReason: "tool_use"},
	}
}

// TestChatToolLoop_SavesItineraryOnce replays what GLM did on a self-hosted
// instance: a create_itinerary_items call with no day_number, then a
// closing "I've added…" reply. The first call must save nothing, the
// corrected call must save each item once on its day, and the closing
// reply must end the turn instead of being taken for a faked tool call.
func TestChatToolLoop_SavesItineraryOnce(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_tool_loop", Valid: true},
		Email:    "planner@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}

	const reply = "I've added 2 items to your Day 1 itinerary."
	provider := &scriptedAIProvider{turns: [][]ai.Event{
		toolTurn("call_1", `{"items":[{"title":"Ride Tram 28","type":"activity"},{"title":"Lunch in Alfama","type":"meal"}]}`),
		toolTurn("call_2", `{"items":[{"day_number":1,"title":"Ride Tram 28","type":"activity"},{"day_number":1,"title":"Lunch in Alfama","type":"meal"}]}`),
		{{Type: ai.EventTextDelta, Text: reply}, {Type: ai.EventDone, StopReason: "end_turn"}},
	}}
	svc := chat.NewService(provider, chatstore.New(env.Pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))

	events, _, err := svc.SendMessage(ctx, chat.SendMessageParams{
		UserID:     user.ID,
		TripID:     tr.ID.String(),
		Content:    "Build my day 1 itinerary",
		Mode:       "planning",
		ExtraTools: []tools.Tool{handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil)},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	var streamed strings.Builder
	for e := range events {
		switch e.Type {
		case "error":
			t.Fatalf("stream error: %s", e.Error)
		case "text_delta":
			streamed.WriteString(e.Text)
		}
	}

	if first := toolResultOf(t, env, "call_1"); !strings.Contains(first, "missing_day_number") {
		t.Errorf("first call's result = %s, want the missing_day_number rejection", first)
	}
	if provider.calls != len(provider.turns) {
		t.Errorf("model was called %d times, want %d: the closing reply was re-prompted", provider.calls, len(provider.turns))
	}
	if streamed.String() != reply {
		t.Errorf("streamed reply = %q, want %q", streamed.String(), reply)
	}

	items, err := queries.ListItineraryItemsByTrip(ctx, tr.ID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("saved %d items, want 2", len(items))
	}
	for i, it := range items {
		if !it.DayNumber.Valid || it.DayNumber.Int32 != 1 {
			t.Errorf("item %d: day %v, want 1", i, it.DayNumber)
		}
		if !it.OrderInDay.Valid || int(it.OrderInDay.Int32) != i+1 {
			t.Errorf("item %d: order %v, want %d", i, it.OrderInDay, i+1)
		}
	}
}

// TestChatToolLoop_RejectedCallStillGuarded: a call that saved nothing must
// not switch the fabrication guard off, or the reply claiming success ends
// the turn with an empty itinerary.
func TestChatToolLoop_RejectedCallStillGuarded(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_tool_loop_rejected", Valid: true},
		Email:    "planner2@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}

	provider := &scriptedAIProvider{turns: [][]ai.Event{
		toolTurn("call_1", `{"items":[{"title":"Ride Tram 28","type":"activity"}]}`),
		{{Type: ai.EventTextDelta, Text: "I've added Tram 28 to your itinerary."}, {Type: ai.EventDone, StopReason: "end_turn"}},
		toolTurn("call_2", `{"items":[{"day_number":1,"title":"Ride Tram 28","type":"activity"}]}`),
		{{Type: ai.EventTextDelta, Text: "Tram 28 is on day 1."}, {Type: ai.EventDone, StopReason: "end_turn"}},
	}}
	svc := chat.NewService(provider, chatstore.New(env.Pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))

	events, _, err := svc.SendMessage(ctx, chat.SendMessageParams{
		UserID:     user.ID,
		TripID:     tr.ID.String(),
		Content:    "Build my day 1 itinerary",
		Mode:       "planning",
		ExtraTools: []tools.Tool{handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil)},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	for e := range events {
		if e.Type == "error" {
			t.Fatalf("stream error: %s", e.Error)
		}
	}

	if provider.calls != len(provider.turns) {
		t.Errorf("model was called %d times, want %d", provider.calls, len(provider.turns))
	}
	items, err := queries.ListItineraryItemsByTrip(ctx, tr.ID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	if len(items) != 1 || items[0].DayNumber.Int32 != 1 {
		t.Fatalf("saved %d items, want the one re-prompted item on day 1", len(items))
	}
}

func toolResultOf(t *testing.T, env *TestEnv, callID string) string {
	t.Helper()
	var results string
	err := env.Pool.QueryRow(context.Background(),
		`SELECT tool_results::text FROM chat_messages WHERE tool_results::text LIKE '%' || $1 || '%'`, callID).Scan(&results)
	if err != nil {
		t.Fatalf("load tool result for %s: %v", callID, err)
	}
	return results
}
