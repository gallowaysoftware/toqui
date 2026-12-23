package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type fakeMover struct {
	items   []dbgen.ItineraryItem
	loadErr error
	moveErr error
	moves   []fakeMove
}

type fakeMove struct {
	userID, tripID, itemID uuid.UUID
	day, pos               int
}

func (f *fakeMover) GetItinerary(context.Context, uuid.UUID) ([]dbgen.ItineraryItem, error) {
	return f.items, f.loadErr
}

func (f *fakeMover) MoveItineraryItem(_ context.Context, userID, tripID, itemID uuid.UUID, day, pos int) (*dbgen.ItineraryItem, error) {
	f.moves = append(f.moves, fakeMove{userID, tripID, itemID, day, pos})
	if f.moveErr != nil {
		return nil, f.moveErr
	}
	for _, it := range f.items {
		if it.ID == itemID {
			return &it, nil
		}
	}
	return nil, fmt.Errorf("move itinerary item: %w", pgx.ErrNoRows)
}

type reorderResult struct {
	Error      string `json:"error"`
	MovedCount int    `json:"moved_count"`
	Results    []struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"results"`
}

func runReorder(t *testing.T, tool *ReorderItineraryTool, args string) (reorderResult, string) {
	t.Helper()
	raw, err := tool.Execute(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var out reorderResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out, string(raw)
}

func colosseum() dbgen.ItineraryItem {
	return dbgen.ItineraryItem{ID: uuid.New(), Title: pgtype.Text{String: "Colosseum (3pm entry)", Valid: true}}
}

// The tool hands the caller's own id to the service's move, the one that lets
// an editor through; it does not decide access itself.
func TestReorderItineraryTool_MovesAsTheCaller(t *testing.T) {
	item := colosseum()
	mover := &fakeMover{items: []dbgen.ItineraryItem{item}}
	tripID, editor := uuid.New(), uuid.New()

	out, raw := runReorder(t, NewReorderItineraryTool(mover, tripID, editor),
		fmt.Sprintf(`{"moves":[{"item_id":%q,"target_day":2,"target_position":2}]}`, item.ID))

	if out.MovedCount != 1 {
		t.Fatalf("moved_count = %d, want 1: %s", out.MovedCount, raw)
	}
	want := fakeMove{userID: editor, tripID: tripID, itemID: item.ID, day: 2, pos: 2}
	if len(mover.moves) != 1 || mover.moves[0] != want {
		t.Errorf("moves = %+v, want %+v", mover.moves, want)
	}
}

func TestReorderItineraryTool_UnknownItemIsNamedNotMoved(t *testing.T) {
	mover := &fakeMover{items: []dbgen.ItineraryItem{colosseum()}}
	tool := NewReorderItineraryTool(mover, uuid.New(), uuid.New())
	elsewhere := uuid.New()

	for name, tc := range map[string]struct{ args, names string }{
		"by id":    {fmt.Sprintf(`{"moves":[{"item_id":%q,"target_day":2}]}`, elsewhere), elsewhere.String()},
		"by title": {`{"moves":[{"item_title":"Pantheon","target_day":2}]}`, "Pantheon"},
	} {
		out, raw := runReorder(t, tool, tc.args)
		if out.MovedCount != 0 || len(out.Results) != 1 || out.Results[0].Status != "error" {
			t.Fatalf("%s: result = %s, want one error", name, raw)
		}
		msg := out.Results[0].Message
		if !strings.HasPrefix(msg, "item not found") || !strings.Contains(msg, tc.names) {
			t.Errorf("%s: message = %q, want \"item not found\" naming %q", name, msg, tc.names)
		}
	}
	if len(mover.moves) != 0 {
		t.Errorf("an item that is not on the trip reached the move: %+v", mover.moves)
	}
}

func TestReorderItineraryTool_NeverShowsTheModelDatabaseText(t *testing.T) {
	item := colosseum()
	args := fmt.Sprintf(`{"moves":[{"item_id":%q,"target_day":2}]}`, item.ID)

	for name, tc := range map[string]struct {
		mover *fakeMover
		want  string
	}{
		"item deleted since the itinerary was read": {
			&fakeMover{items: []dbgen.ItineraryItem{item}, moveErr: fmt.Errorf("move itinerary item: %w", pgx.ErrNoRows)},
			"item not found",
		},
		"database failure on the move": {
			&fakeMover{items: []dbgen.ItineraryItem{item}, moveErr: errors.New(`pq: relation "itinerary_items" is locked`)},
			"could not be moved",
		},
		"database failure reading the itinerary": {
			&fakeMover{loadErr: errors.New("pq: connection reset by peer")},
			"Could not load",
		},
	} {
		_, raw := runReorder(t, NewReorderItineraryTool(tc.mover, uuid.New(), uuid.New()), args)
		if !strings.Contains(raw, tc.want) {
			t.Errorf("%s: result = %s, want it to say %q", name, raw, tc.want)
		}
		for _, leak := range []string{"no rows", "pq:", "result set", "relation"} {
			if strings.Contains(raw, leak) {
				t.Errorf("%s: result carries database text %q: %s", name, leak, raw)
			}
		}
	}
}
