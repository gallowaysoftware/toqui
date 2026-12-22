//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestChatToolLoop_SavesItineraryOnce replays what GLM does on a self-hosted
// instance: a create_itinerary_items call with no day_number, the same call
// again, then a closing "I've added…" reply. The tool must put the items on
// a day itself, the repeat must find them there, and the closing reply must
// end the turn instead of being taken for a faked tool call.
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
		toolTurn("call_2", `{"items":[{"title":"Ride Tram 28","type":"activity"},{"title":"Lunch in Alfama","type":"meal"}]}`),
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

	first := toolResultOf(t, env, "call_1")
	for _, want := range []string{"day_chosen_by_tool_count", "put them on Day 1"} {
		if !strings.Contains(first, want) {
			t.Errorf("first call's result = %s, want it to contain %q", first, want)
		}
	}
	if second := toolResultOf(t, env, "call_2"); !strings.Contains(second, "nothing_added_already_present") {
		t.Errorf("repeated call's result = %s, want nothing_added_already_present", second)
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
		toolTurn("call_1", `{"items":[{"day_number":1,"title":"","type":"activity"}]}`),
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

// TestCreateItineraryTool_DaylessItemsStayInsideTheTrip: on a dated trip
// with every day planned, items sent without a day go on the emptiest day,
// never on one past the trip's end.
func TestCreateItineraryTool_DaylessItemsStayInsideTheTrip(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_dayless", Valid: true},
		Email:    "planner3@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	start := time.Date(2027, 7, 2, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	tool := handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil)
	if _, err := tool.Execute(ctx, []byte(`{"items":[
		{"day_number":1,"title":"Ride Tram 28","type":"activity"},
		{"day_number":1,"title":"Lunch in Alfama","type":"meal"},
		{"day_number":2,"title":"Day trip to Sintra","type":"sightseeing"}]}`)); err != nil {
		t.Fatalf("seed itinerary: %v", err)
	}

	out, err := tool.Execute(ctx, []byte(`{"items":[{"title":"Fado in Bairro Alto","type":"nightlife"}]}`))
	if err != nil {
		t.Fatalf("dayless call: %v", err)
	}
	if !strings.Contains(string(out), "put them on Day 2") {
		t.Errorf("result = %s, want the item reported on Day 2", out)
	}

	items, err := queries.ListItineraryItemsByTrip(ctx, tr.ID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("saved %d items, want 4", len(items))
	}
	fado := itemTitled(t, items, "Fado in Bairro Alto")
	if fado.DayNumber.Int32 != 2 || fado.OrderInDay.Int32 != 2 {
		t.Errorf("dayless item on day %d at position %d, want day 2, position 2", fado.DayNumber.Int32, fado.OrderInDay.Int32)
	}

	// Eight items with no day are still one day's worth.
	var stops []string
	for i := 1; i <= 8; i++ {
		stops = append(stops, fmt.Sprintf(`{"title":"Miradouro %d","type":"sightseeing"}`, i))
	}
	out, err = tool.Execute(ctx, []byte(`{"items":[`+strings.Join(stops, ",")+`]}`))
	if err != nil {
		t.Fatalf("eight dayless items: %v", err)
	}
	if !strings.Contains(string(out), `"day_chosen_by_tool_count":8`) {
		t.Errorf("result = %s, want all eight saved on a day the tool chose", out)
	}
}

// TestCreateItineraryTool_DaylessRepeatsAndLookalikes: an item that shares
// a title with a planned one is a new item on an open day, a later turn's
// reworded repeat of a whole call saves nothing, and the result counts only
// what was added.
func TestCreateItineraryTool_DaylessRepeatsAndLookalikes(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_dayless_repeat", Valid: true},
		Email:    "planner4@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	execute := func(args string) string {
		t.Helper()
		// A tool lives for one chat turn; a new one each time is a new turn.
		out, err := handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil).Execute(ctx, []byte(args))
		if err != nil {
			t.Fatalf("execute %s: %v", args, err)
		}
		return string(out)
	}
	execute(`{"items":[{"day_number":1,"title":"Dinner","type":"meal"}]}`)

	if out := execute(`{"items":[{"title":"Dinner","type":"meal"}]}`); !strings.Contains(out, "put them on Day 2") {
		t.Errorf("result = %s, want a second dinner saved on Day 2", out)
	}
	if out := execute(`{"items":[{"title":"Ride Tram 28","type":"activity"},{"title":"Lunch in Alfama","type":"meal"}]}`); !strings.Contains(out, "put them on Day 3") {
		t.Errorf("result = %s, want the pair saved on Day 3", out)
	}

	out := execute(`{"items":[{"title":"Ride the Tram 28 through Alfama","type":"activity"},{"title":"Lunch in Alfama","type":"meal"}]}`)
	if !strings.Contains(out, "nothing_added_already_present") || !strings.Contains(out, "ALREADY in the user's itinerary on Day 3") {
		t.Errorf("repeat result = %s, want everything reported present on Day 3", out)
	}

	out = execute(`{"items":[{"day_number":3,"title":"Lunch in Alfama","type":"meal"},{"title":"Fado in Bairro Alto","type":"nightlife"}]}`)
	var got struct {
		NewlyCreated int    `json:"newly_created_count"`
		Chosen       int    `json:"day_chosen_by_tool_count"`
		Message      string `json:"message"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.NewlyCreated != 1 || got.Chosen != 1 || !strings.Contains(got.Message, "1 of the added items came with no day_number, so the tool put them on Day 3.") {
		t.Errorf("mixed result = %s, want one item added and reported on Day 3", out)
	}

	items, err := queries.ListItineraryItemsByTrip(ctx, tr.ID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("saved %d items, want 5", len(items))
	}
	if fado := itemTitled(t, items, "Fado in Bairro Alto"); fado.DayNumber.Int32 != 3 {
		t.Errorf("fado on day %d, want 3", fado.DayNumber.Int32)
	}

	// Within one turn, a lone item sent twice is saved once.
	turn := handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil)
	const lone = `{"items":[{"title":"Pastel de nata in Belem","type":"meal"}]}`
	if out, err := turn.Execute(ctx, []byte(lone)); err != nil || !strings.Contains(string(out), "put them on Day 4") {
		t.Fatalf("lone item: err %v, result %s, want it saved on Day 4", err, out)
	}
	if out, err := turn.Execute(ctx, []byte(lone)); err != nil || !strings.Contains(string(out), "ALREADY in the user's itinerary on Day 4") {
		t.Errorf("lone item again: err %v, result %s, want it reported present on Day 4", err, out)
	}

	// So is one the model gave a day the first time and not the second.
	if out, err := turn.Execute(ctx, []byte(`{"items":[{"day_number":6,"title":"Belem Tower","type":"sightseeing"}]}`)); err != nil || !strings.Contains(string(out), `"persisted":true`) {
		t.Fatalf("dated item: err %v, result %s, want it saved", err, out)
	}
	if out, err := turn.Execute(ctx, []byte(`{"items":[{"title":"Belem Tower","type":"sightseeing"}]}`)); err != nil || !strings.Contains(string(out), "ALREADY in the user's itinerary on Day 6") {
		t.Errorf("dated item again with no day: err %v, result %s, want it reported present on Day 6", err, out)
	}

	out = execute(`{"items":[{"day_number":1,"title":"Dinner","type":"meal"},{"title":"Dinner","type":"meal"}]}`)
	if !strings.Contains(out, "on the specified days, those sent with no day_number on Day 1") {
		t.Errorf("mixed all-present result = %s, want both groups of days named", out)
	}
}

// TestCreateItineraryTool_DaylessItemGoesOnTodayOfAnActiveTrip: on a trip
// under way, "add that" means today, whatever today already holds.
func TestCreateItineraryTool_DaylessItemGoesOnTodayOfAnActiveTrip(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_dayless_active", Valid: true},
		Email:    "planner5@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	start, end := today.AddDate(0, 0, -2), today.AddDate(0, 0, 5)
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `UPDATE trips SET status = 'active' WHERE id = $1`, tr.ID); err != nil {
		t.Fatalf("activate trip: %v", err)
	}
	tool := handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil)
	if _, err := tool.Execute(ctx, []byte(`{"items":[{"day_number":3,"title":"Ride Tram 28","type":"activity"}]}`)); err != nil {
		t.Fatalf("seed itinerary: %v", err)
	}

	out, err := tool.Execute(ctx, []byte(`{"items":[{"title":"Lunch in Alfama","type":"meal"}]}`))
	if err != nil {
		t.Fatalf("dayless call: %v", err)
	}
	if !strings.Contains(string(out), "put them on Day 3") {
		t.Errorf("result = %s, want the item on today, Day 3", out)
	}
}

func itemTitled(t *testing.T, items []dbgen.ItineraryItem, title string) dbgen.ItineraryItem {
	t.Helper()
	for _, it := range items {
		if it.Title.String == title {
			return it
		}
	}
	t.Fatalf("no saved item titled %q", title)
	return dbgen.ItineraryItem{}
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
