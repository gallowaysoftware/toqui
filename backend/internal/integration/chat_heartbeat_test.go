//go:build integration

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/gen/toqui/v1/toquiv1connect"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// quietThenReply is a model that sends nothing for a while and then answers,
// as one writing a long tool call does.
type quietThenReply struct {
	quiet time.Duration
	reply string
}

func (p quietThenReply) Name() string { return "quiet" }

func (p quietThenReply) ChatStream(ctx context.Context, _ *ai.ChatRequest) (<-chan ai.Event, error) {
	ch := make(chan ai.Event, 2)
	go func() {
		defer close(ch)
		select {
		case <-time.After(p.quiet):
		case <-ctx.Done():
			return
		}
		ch <- ai.Event{Type: ai.EventTextDelta, Text: p.reply}
		ch <- ai.Event{Type: ai.EventDone, StopReason: "end_turn"}
	}()
	return ch, nil
}

// TestChatStream_CarriesHeartbeatsWhileTheModelIsQuiet drives the real handler
// over HTTP: while the model sends nothing the client still receives
// heartbeats, and the reply arrives after them.
func TestChatStream_CarriesHeartbeatsWhileTheModelIsQuiet(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_heartbeat", Valid: true},
		Email:    "g_heartbeat@example.com",
		Name:     pgtype.Text{String: "Planner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}

	const interval = 50 * time.Millisecond
	provider := quietThenReply{quiet: 10 * interval, reply: "Lisbon is ready."}
	svc := chat.NewService(provider, chatstore.New(env.Pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
	chatHandler := handlers.NewChatHandler(svc, tripSvc, nil, nil, nil, env.Pool).WithHeartbeatInterval(interval)
	_, rpcs := toquiv1connect.NewChatServiceHandler(chatHandler)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rpcs.ServeHTTP(w, r.WithContext(auth.ContextWithUserID(r.Context(), user.ID)))
	}))
	defer srv.Close()

	stream, err := toquiv1connect.NewChatServiceClient(srv.Client(), srv.URL).SendMessage(ctx, connect.NewRequest(&toquiv1.SendMessageRequest{
		TripId:  tr.ID.String(),
		Content: "What is the plan?",
		Mode:    toquiv1.ChatMode_CHAT_MODE_COMPANION,
	}))
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	defer stream.Close()

	var heartbeatsBeforeReply int
	var reply string
	for stream.Receive() {
		switch event := stream.Msg().Event.(type) {
		case *toquiv1.SendMessageResponse_Heartbeat:
			if reply == "" {
				heartbeatsBeforeReply++
			}
		case *toquiv1.SendMessageResponse_MessageComplete:
			reply = event.MessageComplete.FullContent
		case *toquiv1.SendMessageResponse_Error:
			t.Fatalf("stream error: %s", event.Error.Message)
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream: %v", err)
	}

	if reply != provider.reply {
		t.Errorf("reply = %q, want %q", reply, provider.reply)
	}
	// Ten intervals of silence; scheduling can cost a few.
	if heartbeatsBeforeReply < 5 {
		t.Errorf("got %d heartbeats while the model was quiet for ten intervals, want at least 5", heartbeatsBeforeReply)
	}
}
