package handlers

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
)

// recordingSender stands in for the connect stream. Like the real one it is
// not safe for two sends at once, and it says so if it is given two.
type recordingSender struct {
	start time.Time
	// takes is how long one send blocks, as on a client that reads slowly.
	takes time.Duration

	inFlight   atomic.Int32
	overlapped atomic.Bool

	mu         sync.Mutex
	heartbeats []time.Duration
	events     []time.Duration
}

func newRecordingSender(takes time.Duration) *recordingSender {
	return &recordingSender{start: time.Now(), takes: takes}
}

func (r *recordingSender) Send(msg *toquiv1.SendMessageResponse) error {
	if r.inFlight.Add(1) > 1 {
		r.overlapped.Store(true)
	}
	defer r.inFlight.Add(-1)
	began := time.Since(r.start)
	time.Sleep(r.takes)

	r.mu.Lock()
	defer r.mu.Unlock()
	if msg.GetHeartbeat() != nil {
		r.heartbeats = append(r.heartbeats, began)
	} else {
		r.events = append(r.events, began)
	}
	return nil
}

func (r *recordingSender) wantHeartbeatsAt(t *testing.T, want ...time.Duration) {
	t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.heartbeats, want) {
		t.Errorf("heartbeats sent at %v, want %v", r.heartbeats, want)
	}
	if r.overlapped.Load() {
		t.Error("two sends were on the stream at once")
	}
}

func textEvent() *toquiv1.SendMessageResponse {
	return &toquiv1.SendMessageResponse{
		Event: &toquiv1.SendMessageResponse_TextDelta{TextDelta: &toquiv1.TextDelta{Text: "word"}},
	}
}

func TestHeartbeat_SentEachTimeTheStreamHasCarriedNothingForTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := newRecordingSender(0)
		stream := startHeartbeat(out, chatHeartbeatInterval)
		defer stream.Stop()

		time.Sleep(chatHeartbeatInterval - time.Millisecond)
		out.wantHeartbeatsAt(t)

		time.Sleep(50 * time.Second)
		out.wantHeartbeatsAt(t, 15*time.Second, 30*time.Second, 45*time.Second, 60*time.Second)
	})
}

func TestHeartbeat_AnythingElseSentPutsItOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := newRecordingSender(0)
		stream := startHeartbeat(out, chatHeartbeatInterval)
		defer stream.Stop()

		for range 6 {
			time.Sleep(10 * time.Second)
			if err := stream.Send(textEvent()); err != nil {
				t.Fatal(err)
			}
		}
		out.wantHeartbeatsAt(t)

		time.Sleep(20 * time.Second)
		out.wantHeartbeatsAt(t, 75*time.Second)
	})
}

// A client that reads slowly can hold a send for longer than the interval.
func TestHeartbeat_WaitsForASendInProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := newRecordingSender(20 * time.Second)
		stream := startHeartbeat(out, chatHeartbeatInterval)

		if err := stream.Send(textEvent()); err != nil {
			t.Fatal(err)
		}
		out.wantHeartbeatsAt(t)

		// The heartbeat due at 35s is itself in progress until 55s; a send
		// begun meanwhile has to wait for it.
		time.Sleep(20 * time.Second)
		if err := stream.Send(textEvent()); err != nil {
			t.Fatal(err)
		}
		stream.Stop()

		out.wantHeartbeatsAt(t, 35*time.Second)
		if want := []time.Duration{0, 55 * time.Second}; !slices.Equal(out.events, want) {
			t.Errorf("events sent at %v, want %v", out.events, want)
		}
	})
}

func TestHeartbeat_StopsWithTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := newRecordingSender(5 * time.Second)
		stream := startHeartbeat(out, chatHeartbeatInterval)

		// Stop is called while the heartbeat due at 15s is still being sent.
		time.Sleep(16 * time.Second)
		stream.Stop()

		if out.inFlight.Load() != 0 {
			t.Error("Stop returned while a heartbeat was still being sent")
		}
		time.Sleep(5 * time.Minute)
		out.wantHeartbeatsAt(t, 15*time.Second)
	})
}

// With events at 10s and no others, a heartbeat is due at 25s: an interval
// after the last thing sent, not after the last time the timer was looked at.
func TestHeartbeat_IsDueOneIntervalAfterTheLastSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := newRecordingSender(0)
		stream := startHeartbeat(out, chatHeartbeatInterval)
		defer stream.Stop()

		time.Sleep(10 * time.Second)
		if err := stream.Send(textEvent()); err != nil {
			t.Fatal(err)
		}

		time.Sleep(31 * time.Second)
		out.wantHeartbeatsAt(t, 25*time.Second, 40*time.Second)
	})
}

type slowBudget struct{ takes time.Duration }

func (b slowBudget) Check(context.Context) error {
	time.Sleep(b.takes)
	return errors.New("over budget")
}

// The handler itself, on the real interval: heartbeats from before the turn
// begins (here it never does: the budget check is slow, then refuses), and
// none once the handler has returned.
func TestChatHandler_SendMessageHeartbeatsUntilItReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := chat.NewService(nil, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
		svc.SetBudgetChecker(slowBudget{takes: 40 * time.Second})
		h := &ChatHandler{chatSvc: svc}
		out := newRecordingSender(0)
		ctx := auth.ContextWithUserID(t.Context(), uuid.New())

		err := h.sendMessage(ctx, connect.NewRequest(&toquiv1.SendMessageRequest{
			Content: "What is near me?",
			Mode:    toquiv1.ChatMode_CHAT_MODE_COMPANION,
		}), out)

		if connect.CodeOf(err) != connect.CodeResourceExhausted {
			t.Fatalf("sendMessage = %v, want the budget refusal", err)
		}
		time.Sleep(time.Minute)
		out.wantHeartbeatsAt(t, 15*time.Second, 30*time.Second)
	})
}
