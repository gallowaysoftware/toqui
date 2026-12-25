package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
)

// Every test here runs in a synctest bubble: the limits are the real ones and
// the minutes pass on a fake clock. A bubble also fails the test if a stream's
// goroutine is still alive at the end, which is how the tests see that an
// abandoned stream was cancelled.

// step is one provider event, sent after waiting.
type step struct {
	after time.Duration
	event ai.Event
}

type scriptedStream struct {
	// onRequest runs when the request for this stream arrives.
	onRequest func()
	// answersAfter is how long the provider takes to answer the request at
	// all; unanswered never does.
	answersAfter time.Duration
	unanswered   bool
	startErr     error
	steps        []step
	// hang keeps the stream open and silent after its steps, until cancelled.
	hang bool
}

// scriptedProvider plays one stream per ChatStream call, in order.
type scriptedProvider struct {
	mu        sync.Mutex
	streams   []scriptedStream
	requests  []ai.ChatRequest
	cancelled int
}

func (p *scriptedProvider) Name() string { return "scripted" }

func (p *scriptedProvider) ChatStream(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	p.mu.Lock()
	if len(p.requests) >= len(p.streams) {
		p.mu.Unlock()
		return nil, errors.New("script has no more streams")
	}
	stream := p.streams[len(p.requests)]
	p.requests = append(p.requests, *req)
	p.mu.Unlock()

	if stream.onRequest != nil {
		stream.onRequest()
	}
	if stream.unanswered || stream.answersAfter > 0 {
		var answered <-chan time.Time
		if !stream.unanswered {
			answered = time.After(stream.answersAfter)
		}
		select {
		case <-answered:
		case <-ctx.Done():
			// As an HTTP client reports it: without the cause.
			return nil, ctx.Err()
		}
	}
	if stream.startErr != nil {
		return nil, stream.startErr
	}
	ch := make(chan ai.Event, 64)
	go func() {
		defer close(ch)
		for _, st := range stream.steps {
			select {
			case <-time.After(st.after):
			case <-ctx.Done():
				p.noteCancelled()
				return
			}
			ch <- st.event
		}
		if stream.hang {
			<-ctx.Done()
			p.noteCancelled()
		}
	}()
	return ch, nil
}

func (p *scriptedProvider) noteCancelled() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancelled++
}

func (p *scriptedProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func text(s string) step { return step{event: ai.Event{Type: ai.EventTextDelta, Text: s}} }

func toolCall(name string) step {
	return step{event: ai.Event{Type: ai.EventToolCall, Tool: &ai.ToolCall{ID: "call_" + name, Name: name, Arguments: "{}"}}}
}

func done(stopReason string) step {
	return step{event: ai.Event{Type: ai.EventDone, StopReason: stopReason}}
}

func (s step) delayed(d time.Duration) step {
	s.after = d
	return s
}

func stream(steps ...step) scriptedStream { return scriptedStream{steps: steps} }

// toolStream is a stream that says nothing and calls one tool.
func toolStream(name string) scriptedStream {
	return stream(toolCall(name), done("tool_use"))
}

type fakeTool struct {
	name   string
	result string
	calls  int
}

func (f *fakeTool) Definition() ai.ToolDefinition { return ai.ToolDefinition{Name: f.name} }

func (f *fakeTool) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	f.calls++
	return json.RawMessage(f.result), nil
}

// memStore keeps what the loop stores. Only AddMessages is implemented: the
// loop calls nothing else.
type memStore struct {
	messageStore
	messages []*chatstore.ChatMessage
	// writes is how many messages each AddMessages call was given.
	writes []int
	// onAdd runs after each message is stored.
	onAdd func(*chatstore.ChatMessage)
	// stuckOn names a method that never answers: it returns when its context ends.
	stuckOn string
}

func (m *memStore) stuck(ctx context.Context, method string) error {
	if m.stuckOn == method {
		<-ctx.Done()
	}
	return ctx.Err()
}

// AddMessages is a transaction, as the real store's is: a write whose context
// ends part way leaves none of its messages behind.
func (m *memStore) AddMessages(ctx context.Context, _, _, _ string, msgs ...*chatstore.ChatMessage) error {
	if err := m.stuck(ctx, "AddMessages"); err != nil {
		return err
	}
	m.writes = append(m.writes, len(msgs))
	before := len(m.messages)
	for _, msg := range msgs {
		if err := ctx.Err(); err != nil {
			m.messages = m.messages[:before]
			return err
		}
		msg.ID = fmt.Sprintf("msg-%d", len(m.messages)+1)
		m.messages = append(m.messages, msg)
		if m.onAdd != nil {
			m.onAdd(msg)
		}
	}
	return nil
}

// loopRun is one turn of the tool loop and everything it produced.
type loopRun struct {
	t        *testing.T
	provider *scriptedProvider
	store    *memStore
	events   []StreamEvent
	returned string
	whole    bool
	took     time.Duration
	// abandoned is how many provider streams the loop itself had cancelled
	// by the time it returned, before the turn's context was ended.
	abandoned int
}

func runLoop(t *testing.T, ctx context.Context, mode string, streams []scriptedStream, extra ...tools.Tool) loopRun {
	t.Helper()
	return runLoopWithRegistry(t, ctx, mode, streams, tools.NewRegistry(), extra...)
}

// runLoopWithRegistry also takes the tools every request has, as distinct
// from the per-request ones in extra.
func runLoopWithRegistry(t *testing.T, ctx context.Context, mode string, streams []scriptedStream, registry *tools.Registry, extra ...tools.Tool) loopRun {
	t.Helper()
	return runLoopLate(t, ctx, mode, 0, streams, registry, extra...)
}

// runLoopLate starts the loop with spent of the turn's time already gone, as
// when the model calls made before the reply were slow.
func runLoopLate(t *testing.T, ctx context.Context, mode string, spent time.Duration, streams []scriptedStream, registry *tools.Registry, extra ...tools.Tool) loopRun {
	t.Helper()
	return runLoopInto(t, ctx, mode, spent, streams, registry, &memStore{}, extra...)
}

func runLoopInto(t *testing.T, ctx context.Context, mode string, spent time.Duration, streams []scriptedStream, registry *tools.Registry, store *memStore, extra ...tools.Tool) loopRun {
	t.Helper()
	provider := &scriptedProvider{streams: streams}
	svc := &Service{
		provider:  provider,
		chatStore: store,
		limits:    timeLimits{quiet: streamQuietLimit, ceiling: streamCeiling, turn: TurnCeiling},
		tools:     registry,
	}
	extraTools := make(map[string]tools.Tool, len(extra))
	for _, tool := range extra {
		extraTools[tool.Definition().Name] = tool
	}
	req := &ai.ChatRequest{
		Mode:     mode,
		Messages: []ai.Message{{Role: "user", Content: "Rework the plan for me."}},
		Tools:    []ai.ToolDefinition{{Name: "some_tool"}},
	}

	outCh := make(chan StreamEvent, 1024)
	start := time.Now()
	turnCtx, endTurn := turnContext(ctx, start.Add(svc.limits.turn-spent))
	returned, whole := svc.processEventsWithToolLoop(ctx, turnCtx, req, outCh, extraTools, uuid.New(), "trip", "session", nil, nil, nil)
	took := time.Since(start)
	synctest.Wait()
	abandoned := provider.cancelled
	endTurn()
	close(outCh)
	synctest.Wait()

	run := loopRun{t: t, provider: provider, store: store, returned: returned, whole: whole, took: took, abandoned: abandoned}
	for e := range outCh {
		run.events = append(run.events, e)
	}
	return run
}

func (r loopRun) streamed() string {
	var b strings.Builder
	for _, e := range r.events {
		if e.Type == "text_delta" {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func (r loopRun) errorEvents() []string {
	var errs []string
	for _, e := range r.events {
		if e.Type == "error" {
			errs = append(errs, e.Error)
		}
	}
	return errs
}

// stored returns the assistant messages a traveler sees in history: the ones
// with text. The tool-call records in between have none.
func (r loopRun) stored() []*chatstore.ChatMessage {
	var visible []*chatstore.ChatMessage
	for _, m := range r.store.messages {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			visible = append(visible, m)
		}
	}
	return visible
}

// wantReply checks the one rule every finished turn obeys: the reply returned
// in message_complete is the turn's single stored assistant message and the
// loop's return value, and there is no error beside it.
func (r loopRun) wantReply(want string) {
	r.t.Helper()
	if errs := r.errorEvents(); len(errs) != 0 {
		r.t.Errorf("error events = %q, want none", errs)
	}
	var complete []StreamEvent
	for _, e := range r.events {
		if e.Type == "message_complete" {
			complete = append(complete, e)
		}
	}
	if len(complete) != 1 {
		r.t.Fatalf("got %d message_complete events, want 1", len(complete))
	}
	if complete[0].Text != want {
		r.t.Errorf("message_complete text =\n%q\nwant\n%q", complete[0].Text, want)
	}
	stored := r.stored()
	if len(stored) != 1 {
		r.t.Fatalf("history holds %d assistant messages with text, want 1", len(stored))
	}
	if stored[0].Content != complete[0].Text {
		r.t.Errorf("stored text =\n%q\nmessage_complete text =\n%q\nwant them equal", stored[0].Content, complete[0].Text)
	}
	if stored[0].ID != complete[0].MessageID {
		r.t.Errorf("message_complete names message %q, stored reply is %q", complete[0].MessageID, stored[0].ID)
	}
	if r.returned != complete[0].Text {
		r.t.Errorf("returned text = %q, want the message_complete text", r.returned)
	}
}

func (r loopRun) wantStreamed(want string) {
	r.t.Helper()
	if got := r.streamed(); got != want {
		r.t.Errorf("streamed text =\n%q\nwant\n%q", got, want)
	}
}

// wantOnlyError checks a turn that failed with nothing to show for it.
func (r loopRun) wantOnlyError(fragment string) {
	r.t.Helper()
	errs := r.errorEvents()
	if len(errs) != 1 || !strings.Contains(errs[0], fragment) {
		r.t.Errorf("error events = %q, want one containing %q", errs, fragment)
	}
	if len(r.stored()) != 0 || r.returned != "" {
		r.t.Errorf("stored %d replies and returned %q, want nothing", len(r.stored()), r.returned)
	}
}

func TestStream_KeepsGoingWhileTheModelKeepsSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steps []step
		var want strings.Builder
		for i := range 12 {
			word := fmt.Sprintf(" word%d", i)
			steps = append(steps, text(word).delayed(20*time.Second))
			want.WriteString(word)
		}
		steps = append(steps, done("end_turn"))

		run := runLoop(t, t.Context(), "companion", []scriptedStream{stream(steps...)})

		if run.took <= streamQuietLimit {
			t.Fatalf("stream took %s, want it to outlast the quiet limit", run.took)
		}
		run.wantReply(want.String())
		run.wantStreamed(want.String())
		if !run.whole {
			t.Error("a reply the model finished was reported as cut short")
		}
	})
}

func TestStream_SilentStreamIsAbandonedAtTheQuietLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoop(t, t.Context(), "companion", []scriptedStream{{hang: true}})

		if run.took != streamQuietLimit {
			t.Errorf("gave up after %s, want %s", run.took, streamQuietLimit)
		}
		run.wantOnlyError("no response from AI for 3 minutes")
		if run.abandoned != 1 {
			t.Errorf("the loop cancelled %d provider streams, want the one it gave up on", run.abandoned)
		}
	})
}

// What the production server presents: some text, then nothing at all while
// the model writes a long tool call, then the whole call in one event.
func TestStream_SilentToolCallGenerationSurvives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":22,"persisted":true}`}
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			stream(text("I'll draft the full week."), toolCall(tool.name).delayed(150*time.Second), done("tool_use")),
			stream(text("The week is on your plan."), done("end_turn")),
		}, tool)

		if tool.calls != 1 {
			t.Errorf("tool ran %d times, want 1", tool.calls)
		}
		run.wantReply("I'll draft the full week.\n\nThe week is on your plan.")
	})
}

// What an adapter presents when the server streams a tool call's arguments in
// fragments: activity, and no other event, for longer than the quiet limit.
func TestStream_ActivityCountsAsNotQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":40,"persisted":true}`}
		var steps []step
		for range 8 {
			steps = append(steps, step{after: 30 * time.Second, event: ai.Event{Type: ai.EventActivity}})
		}
		steps = append(steps, toolCall(tool.name), done("tool_use"))

		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			stream(steps...),
			stream(text("Forty items saved."), done("end_turn")),
		}, tool)

		if run.took <= streamQuietLimit {
			t.Fatalf("stream took %s, want it to outlast the quiet limit", run.took)
		}
		run.wantReply("Forty items saved.")
		var kinds []string
		for _, e := range run.events {
			kinds = append(kinds, e.Type)
		}
		if got, want := strings.Join(kinds, " "), "tool_call tool_result text_delta message_complete"; got != want {
			t.Errorf("client received %q, want %q: activity is not for the client", got, want)
		}
	})
}

func TestStream_CeilingStopsAStreamThatNeverFinishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steps []step
		for range 20 {
			steps = append(steps, text(".").delayed(45*time.Second))
		}

		run := runLoop(t, t.Context(), "companion", []scriptedStream{stream(steps...)})

		if run.took != streamCeiling {
			t.Errorf("gave up after %s, want %s", run.took, streamCeiling)
		}
		want := "......\n\nThis reply ran out of time before I could finish. Nothing was changed, so please ask again."
		run.wantReply(want)
		run.wantStreamed(want)
		if run.abandoned != 1 {
			t.Errorf("the loop cancelled %d provider streams, want the one it gave up on", run.abandoned)
		}
	})
}

// A tool's own running time is not the provider's: a slow tool late in a long
// stream must not push the stream over the ceiling. The stream's next event
// arrives only after the tool is back, when the unadjusted ceiling has passed.
func TestStream_ToolTimeDoesNotCountAgainstTheCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := &sleepingTool{fakeTool: fakeTool{name: "web_search", result: `{"results":[]}`}, sleep: 2 * time.Minute}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(
				text("Searching.").delayed(2*time.Minute),
				toolCall(slow.name).delayed(2*time.Minute),
				text(" Still here.").delayed(150*time.Second),
				done("tool_use"),
			),
			stream(text("Found it."), done("end_turn")),
		}, slow)

		run.wantReply("Searching. Still here.\n\nFound it.")
	})
}

// Nor is it the provider's silence: a tool that outruns the quiet limit must
// not get its stream abandoned when it comes back.
func TestStream_ToolTimeDoesNotCountAsQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := &sleepingTool{fakeTool: fakeTool{name: "web_search", result: `{"results":[]}`}, sleep: streamQuietLimit + time.Minute}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(toolCall(slow.name), done("tool_use").delayed(streamQuietLimit+2*time.Minute)),
			stream(text("Found it."), done("end_turn")),
		}, slow)

		run.wantReply("Found it.")
	})
}

type sleepingTool struct {
	fakeTool
	sleep time.Duration
}

func (s *sleepingTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	time.Sleep(s.sleep)
	return s.fakeTool.Execute(ctx, args)
}

func TestStream_ClientDisconnectCancelsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)

		run := runLoop(t, ctx, "companion", []scriptedStream{{hang: true}})

		if run.took != 10*time.Second {
			t.Errorf("loop ended after %s, want it to end when the client left at 10s", run.took)
		}
		if run.returned != "" || len(run.store.messages) != 0 {
			t.Errorf("returned %q and stored %d messages, want nothing", run.returned, len(run.store.messages))
		}
	})
}

// What the traveler was reading when the connection went is what they find
// when they come back.
func TestTurn_ClientDisconnectKeepsWhatWasSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)

		run := runLoop(t, ctx, "companion", []scriptedStream{
			{steps: []step{text("The ferry leaves from")}, hang: true},
		})

		want := "The ferry leaves from\n\nThe connection closed before I could finish. Nothing was changed, so please ask again."
		stored := run.stored()
		if len(stored) != 1 || stored[0].Content != want || run.returned != want {
			t.Errorf("stored %d replies, returned %q, want one reply %q", len(stored), run.returned, want)
		}
	})
}

// The client is gone, so nothing can be sent, but the plan was changed: the
// traveler must find what was done when the conversation is opened again.
func TestTurn_ClientDisconnectAfterToolsRanStoresWhatWasDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)
		tool := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":24,"persisted":true}`}

		run := runLoop(t, ctx, "planning", []scriptedStream{
			stream(text("Drafting the week."), toolCall(tool.name), done("tool_use")),
			{hang: true},
		}, tool)

		want := "Drafting the week.\n\n" +
			"The connection closed before I could finish. Here is what was done:\n\n" +
			"- Adding plan items: 24 added\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		stored := run.stored()
		if len(stored) != 1 || stored[0].Content != want {
			t.Fatalf("history holds %+v, want one reply:\n%q", stored, want)
		}
		if run.returned != want {
			t.Errorf("returned %q, want the stored reply", run.returned)
		}
		if run.took != 10*time.Second {
			t.Errorf("loop ended after %s, want it to end when the client left at 10s", run.took)
		}
	})
}

func TestTurn_AbandonedAfterToolsRanStillGetsAReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		trip := &fakeTool{name: "create_trip", result: `{"trip_id":"t1","status":"planning"}`}
		search := &fakeTool{name: "web_search", result: `{"results":[]}`}
		run := runLoop(t, t.Context(), "selection", []scriptedStream{
			toolStream(trip.name),
			stream(toolCall(search.name), toolCall(search.name), done("tool_use")),
			{steps: []step{text("I'll draft the full week.")}, hang: true},
		}, trip, search)

		want := "I'll draft the full week.\n\n" +
			"The AI model stopped responding before I could finish. Here is what was done:\n\n" +
			"- Creating the trip: done\n" +
			"- Searching the web: done, in 2 calls\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
		run.wantStreamed(want)
		if run.took != streamQuietLimit {
			t.Errorf("gave up after %s, want %s", run.took, streamQuietLimit)
		}
	})
}

func TestTurn_ProviderErrorAfterToolsRanStillGetsAReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "delete_itinerary_items", result: `{"removed_count":3}`}
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			toolStream(tool.name),
			stream(step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
		}, tool)

		want := "The AI model stopped responding before I could finish. Here is what was done:\n\n" +
			"- Removing plan items: 3 removed\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
		run.wantStreamed(want)
	})
}

func TestTurn_ProviderErrorWithNothingSaidOrDoneIsOneError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
		})

		run.wantOnlyError("upstream closed")
	})
}

// Text that reached the traveler before the stream died stays in the
// conversation, closed with a sentence saying it was cut off, so that what is
// on screen is what history holds.
func TestTurn_AbandonedBeforeAnyToolKeepsWhatWasSaid(t *testing.T) {
	cutOff := "\n\nThe AI model stopped responding before I could finish. Nothing was changed, so please ask again."
	cases := map[string]scriptedStream{
		"goes quiet":    {steps: []step{text("Day one starts in Alfama.")}, hang: true},
		"errors midway": stream(text("Day one starts in Alfama."), step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
	}
	for name, failing := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := runLoop(t, t.Context(), "companion", []scriptedStream{failing})

				run.wantReply("Day one starts in Alfama." + cutOff)
				run.wantStreamed("Day one starts in Alfama." + cutOff)
				if run.whole {
					t.Error("a reply the loop had to close was reported as whole")
				}
			})
		})
	}
}

func TestTurn_CeilingEndsATurnOfManySlowStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":4,"persisted":true}`}
		slow := stream(toolCall(tool.name).delayed(170*time.Second), done("tool_use"))
		run := runLoop(t, t.Context(), "planning", []scriptedStream{slow, slow, slow, slow, slow, {hang: true}}, tool)

		if run.took != TurnCeiling {
			t.Errorf("turn ended after %s, want %s", run.took, TurnCeiling)
		}
		want := "This reply ran out of time before I could finish. Here is what was done:\n\n" +
			"- Adding plan items: 20 added, in 5 calls\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
		run.wantStreamed(want)
		if run.abandoned != 1 {
			t.Errorf("the loop cancelled %d provider streams, want the one in progress", run.abandoned)
		}
	})
}

// waitingTool runs until its context ends, as a slow lookup would.
type waitingTool struct{ fakeTool }

func (w *waitingTool) Execute(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	w.calls++
	<-ctx.Done()
	return nil, errors.New("lookup did not finish")
}

func TestTurn_CeilingStopsAToolThatIsStillRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &waitingTool{fakeTool{name: "web_search"}}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{toolStream(tool.name)}, tool)

		if run.took != TurnCeiling {
			t.Errorf("turn ended after %s, want %s", run.took, TurnCeiling)
		}
		want := "This reply ran out of time before I could finish. Here is what was done:\n\n" +
			"- Searching the web: did not go through\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
	})
}

// The model calls made before the reply starts use up the turn's time too.
func TestTurn_TimeSpentBeforeTheLoopCountsAgainstTheCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoopLate(t, t.Context(), "companion", 14*time.Minute, []scriptedStream{
			{steps: []step{text("Here is")}, hang: true},
		}, tools.NewRegistry())

		if run.took != time.Minute {
			t.Errorf("turn ended after %s, want the minute it had left", run.took)
		}
		run.wantReply("Here is\n\nThis reply ran out of time before I could finish. Nothing was changed, so please ask again.")
	})
}

const outOfTimeNote = "This reply ran out of time before I could finish. Nothing was changed, so please ask again."

// Unlike a stream that fails at once, a turn that used all its time is
// answered even with nothing said: the reply is what the traveler finds.
func TestTurn_CeilingWithNothingSaidOrDoneStillGetsAReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoopLate(t, t.Context(), "companion", 14*time.Minute, []scriptedStream{{hang: true}}, tools.NewRegistry())

		if run.took != time.Minute {
			t.Errorf("turn ended after %s, want the minute it had left", run.took)
		}
		run.wantReply(outOfTimeNote)
		run.wantStreamed(outOfTimeNote)
		if run.whole {
			t.Error("a reply the loop had to write was reported as the model's own")
		}
	})
}

func TestTurn_NoStreamStartsOnceTheTurnIsOutOfTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoopLate(t, t.Context(), "companion", TurnCeiling, []scriptedStream{stream(text("Too late."), done("end_turn"))}, tools.NewRegistry())

		run.wantReply(outOfTimeNote)
		if len(run.provider.requests) != 0 {
			t.Errorf("model was called %d times, want none", len(run.provider.requests))
		}
	})
}

func TestTurn_EmptyModelTurnAfterToolsRanStillGetsAReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			toolStream(tool.name),
			stream(done("end_turn")),
			stream(done("end_turn")),
		}, tool)

		want := "The AI model stopped responding before I could finish. Here is what was done:\n\n" +
			"- Updating the trip details: done\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
		run.wantStreamed(want)
	})
}

func TestTurn_EndingOnAToolCallWithNothingSaidStillGetsAReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "move_itinerary_items", result: `{"moved_count":2}`}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(toolCall(tool.name), done("end_turn")),
		}, tool)

		want := "The AI model stopped responding before I could finish. Here is what was done:\n\n" +
			"- Moving plan items: 2 moved\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		run.wantReply(want)
		run.wantStreamed(want)
	})
}

// capStreams is a turn that uses every iteration on tool calls: a plan deleted
// and recreated, over and over, until the cap.
func capStreams(firstText string) (streams []scriptedStream, del, create *fakeTool) {
	del = &fakeTool{name: "delete_itinerary_items", result: `{"removed_count":24,"message":"Removed 24 items; removed lists each one."}`}
	create = &fakeTool{name: "create_itinerary_items", result: `{"created_count":24,"newly_created_count":24,"persisted":true}`}
	for i := range maxToolLoopIterations {
		name := del.name
		if i%2 == 1 {
			name = create.name
		}
		if i == 0 && firstText != "" {
			streams = append(streams, stream(text(firstText), toolCall(name), done("tool_use")))
			continue
		}
		streams = append(streams, toolStream(name))
	}
	return streams, del, create
}

const capNote = "I reached the limit on steps for one reply before I could finish. Here is what was done:\n\n" +
	"- Removing plan items: 96 removed, in 4 calls\n" +
	"- Adding plan items: 72 added, in 3 calls\n\n" +
	"Please check your trip, and ask again for anything that is still missing."

func TestCap_WithTextClosesWithTheModelsSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("Reworking the plan now.")
		streams = append(streams, stream(text("Kyoto now comes first. "), text("Day 4 is still empty."), done("end_turn")))

		run := runLoop(t, t.Context(), "planning", streams, del, create)

		want := "Reworking the plan now.\n\nKyoto now comes first. Day 4 is still empty."
		run.wantReply(want)
		run.wantStreamed(want)
		if strings.Contains(run.returned, "may be incomplete") {
			t.Errorf("reply still carries the old iteration-limit note: %q", run.returned)
		}

		if got := run.provider.calls(); got != maxToolLoopIterations+1 {
			t.Fatalf("model was called %d times, want %d tool iterations and one summary", got, maxToolLoopIterations)
		}
		summary := run.provider.requests[maxToolLoopIterations]
		if len(summary.Tools) != 0 {
			t.Errorf("summary call offered %d tools, want none", len(summary.Tools))
		}
		if last := summary.Messages[len(summary.Messages)-1]; last.Role != "user" || last.Content != capSummaryNudge {
			t.Errorf("summary call ends with %+v, want the summary request", last)
		}
		if del.calls != 4 || create.calls != 3 {
			t.Errorf("tools ran %d and %d times, want 4 and 3", del.calls, create.calls)
		}
	})
}

func TestCap_WithoutTextClosesWithTheModelsSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("")
		streams = append(streams, stream(text("Kyoto now comes first; day 4 is still empty."), done("end_turn")))

		run := runLoop(t, t.Context(), "planning", streams, del, create)

		run.wantReply("Kyoto now comes first; day 4 is still empty.")
		run.wantStreamed("Kyoto now comes first; day 4 is still empty.")
	})
}

func TestCap_SummaryCallFailsFallsBackToTheToolResults(t *testing.T) {
	for name, summary := range map[string]scriptedStream{
		"cannot start":     {startErr: errors.New("503")},
		"errors midway":    stream(step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
		"goes quiet":       {hang: true},
		"returns nothing":  stream(done("end_turn")),
		"returns only air": stream(text("\n"), done("end_turn")),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				streams, del, create := capStreams("")
				streams = append(streams, summary)

				run := runLoop(t, t.Context(), "planning", streams, del, create)

				run.wantReply(capNote)
				if got := strings.TrimSpace(run.streamed()); got != capNote {
					t.Errorf("streamed text =\n%q\nwant\n%q", got, capNote)
				}
			})
		})
	}
}

func TestCap_SummaryCallMayNotRunTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		search := &fakeTool{name: "web_search", result: `{"results":[]}`}
		registry := tools.NewRegistry()
		registry.Register(search)
		streams, del, create := capStreams("")
		streams = append(streams, toolStream(search.name))

		run := runLoopWithRegistry(t, t.Context(), "planning", streams, registry, del, create)

		run.wantReply(capNote)
		if search.calls != 0 {
			t.Errorf("the summary call ran a tool %d times, want its tool call ignored", search.calls)
		}
		for _, e := range run.events {
			if e.Type == "tool_call" && e.ToolName == search.name {
				t.Error("the summary call's tool call was sent to the client")
			}
		}
	})
}

func TestCap_TextThenFallbackKeepsBoth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("Reworking the plan now.")
		streams = append(streams, stream(done("end_turn")))

		run := runLoop(t, t.Context(), "planning", streams, del, create)

		want := "Reworking the plan now.\n\n" + capNote
		run.wantReply(want)
		run.wantStreamed(want)
	})
}

// The model speaks, calls a tool, and speaks again. Both passages are the
// reply, once each, live and in history.
func TestReply_TextBeforeAndAfterAToolIsOneMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":3,"persisted":true}`}
		const before, after = "Here's what I'm thinking for Tuesday.", "All set — three new items saved."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			stream(text(before), toolCall(tool.name), done("tool_use")),
			stream(text(after), done("end_turn")),
		}, tool)

		run.wantReply(before + "\n\n" + after)
		run.wantStreamed(before + "\n\n" + after)
		for _, passage := range []string{before, after} {
			if n := strings.Count(run.returned, passage); n != 1 {
				t.Errorf("reply holds %q %d times, want once", passage, n)
			}
		}
		for _, m := range run.store.messages {
			if len(m.ToolCalls) > 0 && m.Content != "" {
				t.Errorf("tool-call record carries text %q; history would show it as a second message", m.Content)
			}
		}
	})
}

// The model answers, the loop rejects the answer and re-prompts, and the model
// answers again. Only the second answer is the reply.
func TestReply_RejectedDraftIsNotPartOfTheReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reorder := &fakeTool{name: "get_weather", result: `{"forecast":"sunny"}`}
		create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":0,"persisted":false,"status":"nothing_added_already_present"}`}
		const draft = "All fixed. I've added them to your itinerary on the right days."
		const final = "All fixed! Xcaret is on Tuesday and the turtles on Thursday."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			toolStream(reorder.name),
			stream(text(draft), done("end_turn")),
			toolStream(create.name),
			stream(text(final), done("end_turn")),
		}, reorder, create)

		run.wantReply(final)
		if strings.Contains(run.returned, "I've added them") {
			t.Errorf("reply still holds the rejected draft: %q", run.returned)
		}
	})
}

// A reply after a move or a delete describes the plan it changed. Asking for
// create_itinerary_items then had the model save a copy of every item it had
// just moved.
func TestReply_AfterAMoveOrADeleteTheModelIsNotAskedToCreateWhatItDescribed(t *testing.T) {
	for _, tool := range []*fakeTool{
		{name: "move_itinerary_items", result: `{"moved_count":3,"plan_now":[]}`},
		{name: "delete_itinerary_items", result: `{"removed_count":1,"plan_now":[]}`},
	} {
		synctest.Test(t, func(t *testing.T) {
			create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":3,"persisted":true}`}
			const reply = "Done! I've updated your itinerary: day 5 now has the garden and the museum, and the hike is now on your itinerary for day 7."
			run := runLoop(t, t.Context(), "planning", []scriptedStream{
				toolStream(tool.name),
				stream(text(reply), done("end_turn")),
			}, tool, create)

			run.wantReply(reply)
			if create.calls != 0 || tool.calls != 1 {
				t.Errorf("%s: create ran %d times and the tool %d, want 0 and 1", tool.name, create.calls, tool.calls)
			}
			// A third would be the classifier, asked about a change already made.
			if n := run.provider.calls(); n != 2 {
				t.Errorf("%s: the model was called %d times, want 2", tool.name, n)
			}
		})
	}
}

// A provider can end the turn in the same stream that called the tool.
func TestReply_AMoveInTheStreamThatEndsTheTurnCountsAsAPlanChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		move := &fakeTool{name: "move_itinerary_items", result: `{"moved_count":1,"plan_now":[]}`}
		create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":1,"persisted":true}`}
		const reply = "Your itinerary now has the hike on day 7."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			stream(text(reply), toolCall(move.name), done("end_turn")),
		}, move, create)

		run.wantReply(reply)
		if n := run.provider.calls(); n != 1 || move.calls != 1 || create.calls != 0 {
			t.Errorf("the model was called %d times, the move %d and create %d, want 1, 1 and 0", n, move.calls, create.calls)
		}
	})
}

// "Clear day 7 and add packing": the clear went through, and nothing was
// created. The change that was made does not vouch for the one that was not.
func TestReply_AfterADeleteAClaimToHaveAddedItemsIsStillRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remove := &fakeTool{name: "delete_itinerary_items", result: `{"removed_count":2,"plan_now":[{"day":7,"items":[]}]}`}
		create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":1,"persisted":true}`}
		const final = "Day 7 is packing, and nothing else."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			toolStream(remove.name),
			stream(text("Done! I've added these to your itinerary for Day 7: packing."), done("end_turn")),
			toolStream(create.name),
			stream(text(final), done("end_turn")),
		}, remove, create)

		run.wantReply(final)
		if create.calls != 1 {
			t.Fatalf("create ran %d times, want 1", create.calls)
		}
		asked := run.provider.requests[2].Messages
		nudge := asked[len(asked)-1].Content
		for _, want := range []string{"create_itinerary_items", "What you moved is already on the plan"} {
			if !strings.Contains(nudge, want) {
				t.Errorf("the re-prompt is %q, want it to say %q", nudge, want)
			}
		}
	})
}

// Clearing a day that was already empty changes nothing.
func TestReply_AfterADeleteThatFoundNothingAClaimIsStillRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remove := &fakeTool{name: "delete_itinerary_items", result: `{"removed_count":0,"plan_now":[{"day":3,"items":[]}]}`}
		create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":1,"persisted":true}`}
		const final = "Day 3 was already empty, so nothing changed."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			toolStream(remove.name),
			stream(text("Done! Your itinerary now has a picnic on day 3."), done("end_turn")),
			stream(text(final), done("end_turn")),
		}, remove, create)

		run.wantReply(final)
	})
}

// A move the tool refused changed nothing, so a reply that says the plan was
// updated is still a claim with nothing behind it.
func TestReply_AfterARefusedMoveAClaimIsStillRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		move := &fakeTool{name: "move_itinerary_items", result: `{"error":"day_outside_trip","moved_count":0}`}
		create := &fakeTool{name: "create_itinerary_items", result: `{"newly_created_count":3,"persisted":true}`}
		const draft = "Done! I've updated your itinerary: day 9 now has the garden."
		const final = "The trip has no day 9, so nothing moved."
		run := runLoop(t, t.Context(), "planning", []scriptedStream{
			toolStream(move.name),
			stream(text(draft), done("end_turn")),
			stream(text(final), done("end_turn")),
		}, move, create)

		run.wantReply(final)
	})
}

func TestReply_RejectedHandoffClaimIsNotPartOfTheReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const final = "Fado houses in Alfama start around nine; book Mesa de Frades ahead."
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(text("Let me bring in a specialist for this."), done("end_turn")),
			stream(text(final), done("end_turn")),
		})

		run.wantReply(final)
	})
}

// Gemini repeats what it said before a tool call when it continues.
func TestReply_ReEmittedTextAppearsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "get_weather", result: `{"forecast":"sunny"}`}
		const before = "Let me check the forecast for your dates."
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(text(before), toolCall(tool.name), done("tool_use")),
			stream(text(before+" It looks sunny all week."), done("end_turn")),
		}, tool)

		run.wantReply(before + "\n\nIt looks sunny all week.")
	})
}

// Only the end of what was said before the tool call comes back.
func TestReply_PartlyReEmittedTextAppearsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "get_weather", result: `{"forecast":"sunny"}`}
		const repeated = "Let me check the forecast for your dates."
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(text("Good question. "+repeated), toolCall(tool.name), done("tool_use")),
			stream(text(repeated+" It looks sunny all week."), done("end_turn")),
		}, tool)

		run.wantReply("Good question. " + repeated + "\n\nIt looks sunny all week.")
	})
}

// After two tool calls the model repeats both earlier passages before going on.
func TestReply_ReEmittedTextAcrossTwoToolCallsAppearsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "get_weather", result: `{"forecast":"sunny"}`}
		const first, second = "Let me check the forecast for your dates.", "Sunny in Lisbon; now checking Porto."
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(text(first), toolCall(tool.name), done("tool_use")),
			stream(text(first+" "+second), toolCall(tool.name), done("tool_use")),
			stream(text(first+" "+second+" Porto is sunny too."), done("end_turn")),
		}, tool)

		run.wantReply(first + "\n\n" + second + "\n\nPorto is sunny too.")
	})
}

func TestClosingNote(t *testing.T) {
	cases := []struct {
		name string
		work []toolRun
		want string
	}{
		{
			name: "counts come from the results and add up per tool",
			work: []toolRun{
				{"delete_itinerary_items", `{"removed_count":22,"not_found":["x"]}`},
				{"create_itinerary_items", `{"created_count":24,"newly_created_count":24,"persisted":true}`},
				{"delete_itinerary_items", `{"removed_count":0}`},
				{"move_itinerary_items", `{"moved_count":2}`},
			},
			want: "- Removing plan items: 22 removed, in 2 calls\n- Adding plan items: 24 added\n- Moving plan items: 2 moved",
		},
		{
			name: "a move that replaced what the day held says what it moved and what it removed",
			work: []toolRun{
				{"move_itinerary_items", `{"moved_count":3,"removed_count":2}`},
				{"moveItineraryItems", `{"moved_count":1,"removed_count":0}`},
				{"delete_itinerary_items", `{"removed_count":4}`},
			},
			want: "- Moving plan items: 4 moved, 2 removed, in 2 calls\n- Removing plan items: 4 removed",
		},
		{
			name: "edits that were made, and one that was refused",
			work: []toolRun{
				{"edit_itinerary_items", `{"changed_count":2}`},
				{"edit_itinerary_items", `{"error":"booked_items","changed_count":0}`},
			},
			want: "- Changing plan items: 2 changed, in 2 calls (1 failed)",
		},
		{
			name: "a move that only removed, and one that was refused",
			work: []toolRun{
				{"move_itinerary_items", `{"moved_count":0,"removed_count":2}`},
				{"move_itinerary_items", `{"error":"day_outside_trip","moved_count":0}`},
			},
			want: "- Moving plan items: 2 removed, in 2 calls (1 failed)",
		},
		{
			name: "the counts of the tools this replaced are not read",
			work: []toolRun{
				{"delete_itinerary_items", `{"deleted_count":9}`},
				{"reorder_itinerary_items", `{"moved_count":9}`},
			},
			want: "- Removing plan items: none removed\n- reorder itinerary items: done",
		},
		{
			name: "a call that changed nothing says so",
			work: []toolRun{
				{"create_itinerary_items", `{"newly_created_count":0,"persisted":false,"status":"nothing_added_already_present"}`},
				{"delete_itinerary_items", `{"error":"no_such_item","removed_count":0}`},
			},
			want: "- Adding plan items: none added\n- Removing plan items: none removed (1 failed)",
		},
		{
			name: "failures are counted",
			work: []toolRun{
				{"create_itinerary_items", `{"error":"missing_day_number","newly_created_count":0}`},
				{"create_itinerary_items", `{"newly_created_count":5,"persisted":true}`},
				{"update_trip", `{"error":"invalid_end_date"}`},
				{"web_search", `{"results":[]}`},
				{"web_search", `{"error":"timeout"}`},
			},
			want: "- Adding plan items: 5 added, in 2 calls (1 failed)\n- Updating the trip details: did not go through\n- Searching the web: done, in 2 calls (1 failed)",
		},
		{
			name: "a provider-mangled name and an unknown tool",
			work: []toolRun{
				{"createItineraryItemsItems", `{"newly_created_count":1}`},
				{"book_table", `not json`},
			},
			want: "- Adding plan items: 1 added\n- book table: done",
		},
	}
	if got, want := closingNote("Lead.", nil), "Lead. Nothing was changed, so please ask again."; got != want {
		t.Errorf("closingNote with no tools run = %q, want %q", got, want)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := "Lead. Here is what was done:\n\n" + tc.want + "\n\nPlease check your trip, and ask again for anything that is still missing."
			if got := closingNote("Lead.", tc.work); got != want {
				t.Errorf("closingNote =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// sessionStore is a memStore that can also carry a whole SendMessage call.
type sessionStore struct {
	memStore
	// loadTakes is how long reading the history takes: time a turn spends
	// before its reply begins.
	loadTakes time.Duration
	// messageCount is how long the conversation already is; past
	// summaryMessageThreshold the turn starts by asking for a summary.
	messageCount int
	// turnCtx is the context the last history read was given.
	turnCtx context.Context
}

func (s *sessionStore) CreateSession(ctx context.Context, _, _, _ string) (*chatstore.ChatSession, error) {
	return &chatstore.ChatSession{ID: "session"}, s.stuck(ctx, "CreateSession")
}

func (s *sessionStore) GetSession(ctx context.Context, _, _, _ string) (*chatstore.ChatSession, error) {
	if err := s.stuck(ctx, "GetSession"); err != nil {
		return nil, err
	}
	return &chatstore.ChatSession{ID: "session", MessageCount: s.messageCount}, nil
}

func (s *sessionStore) DeleteSession(context.Context, string, string, string) error { return nil }

func (s *sessionStore) AddMessageWithMode(ctx context.Context, userID, tripID, sessionID string, msg *chatstore.ChatMessage, _ string) error {
	if err := s.stuck(ctx, "AddMessageWithMode"); err != nil {
		return err
	}
	return s.AddMessages(ctx, userID, tripID, sessionID, msg)
}

func (s *sessionStore) GetMessages(ctx context.Context, _, _, _ string, _ int) ([]*chatstore.ChatMessage, error) {
	s.turnCtx = ctx
	if s.loadTakes > 0 {
		select {
		case <-time.After(s.loadTakes):
		case <-ctx.Done():
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.messages, nil
}

func (s *sessionStore) GetOldestMessages(context.Context, string, string, string, int) ([]*chatstore.ChatMessage, error) {
	return []*chatstore.ChatMessage{{Role: "user", Content: "Where did we leave the plan?"}}, nil
}

var traveler = uuid.New()

// send plays one whole SendMessage call and returns the events it produced.
func send(t *testing.T, svc *Service, content string) []StreamEvent {
	t.Helper()
	return sendWith(t, svc, SendMessageParams{UserID: traveler, Content: content, Mode: "selection"})
}

func sendWith(t *testing.T, svc *Service, params SendMessageParams) []StreamEvent {
	t.Helper()
	events, _, err := svc.SendMessage(t.Context(), params)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	var got []StreamEvent
	for e := range events {
		got = append(got, e)
	}
	return got
}

func completed(events []StreamEvent) string {
	for _, e := range events {
		if e.Type == "message_complete" {
			return e.Text
		}
	}
	return ""
}

// A reply the loop had to close is not the answer to the question, and must
// not be served from the cache to the next traveler who asks it.
func TestSendMessage_ACutOffReplyIsNotCached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{
			stream(text("Lisbon is"), step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
			stream(text("Lisbon is best in May."), done("end_turn")),
		}}
		svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
		svc.chatStore = &sessionStore{}
		svc.SetCache(ai.NewResponseCache())

		if got := completed(send(t, svc, "When should I go?")); !strings.HasPrefix(got, "Lisbon is\n\nThe AI model stopped responding") {
			t.Fatalf("first reply = %q, want the cut-off one", got)
		}
		if got, want := completed(send(t, svc, "When should I go?")), "Lisbon is best in May."; got != want {
			t.Errorf("second reply = %q, want %q from the model", got, want)
		}
		if len(provider.requests) != 2 {
			t.Errorf("model was called %d times, want 2", len(provider.requests))
		}
	})
}

func TestSendMessage_TheTurnsClockStartsBeforeTheHistoryIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{{steps: []step{text("Here is")}, hang: true}}}
		svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
		svc.chatStore = &sessionStore{loadTakes: 14 * time.Minute}

		start := time.Now()
		reply := completed(send(t, svc, "What is on today?"))

		if took := time.Since(start); took != TurnCeiling {
			t.Errorf("turn ended after %s, want %s from when the message arrived", took, TurnCeiling)
		}
		if !strings.Contains(reply, "ran out of time") {
			t.Errorf("reply = %q, want it to say the turn ran out of time", reply)
		}
	})
}

// Every model call a turn makes before its reply begins, and the history read
// after them, is on the turn's clock. A turn they use up is answered in the
// conversation, not failed.
func TestSendMessage_WorkBeforeTheReplyIsBoundByTheTurn(t *testing.T) {
	neverAnswers := func(ctx context.Context, _ *persona.IdentityRequest) (*persona.IdentityResult, error) {
		<-ctx.Done()
		return nil, context.Cause(ctx)
	}
	for name, tc := range map[string]struct {
		store    *sessionStore
		streams  []scriptedStream
		identity persona.IdentityGenerator
		params   SendMessageParams
	}{
		"reading the history": {
			store: &sessionStore{loadTakes: 20 * time.Minute},
		},
		"summarising a long conversation": {
			store:   &sessionStore{messageCount: summaryMessageThreshold + 10},
			streams: []scriptedStream{{unanswered: true}},
		},
		"composing a persona": {
			store:    &sessionStore{},
			identity: neverAnswers,
			params:   SendMessageParams{DestinationCountry: "PT", TripThemes: []string{"food"}},
		},
		"reading the session": {
			store: &sessionStore{memStore: memStore{stuckOn: "GetSession"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := &scriptedProvider{streams: tc.streams}
				svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(tc.identity)))
				svc.chatStore = tc.store
				tc.params.UserID, tc.params.Content, tc.params.Mode = traveler, "What is on today?", "selection"

				start := time.Now()
				events := sendWith(t, svc, tc.params)

				if took := time.Since(start); took != TurnCeiling {
					t.Errorf("turn ended after %s, want %s", took, TurnCeiling)
				}
				if got := completed(events); got != outOfTimeNote {
					t.Errorf("reply = %q, want %q", got, outOfTimeNote)
				}
				for _, e := range events {
					if e.Type == "error" {
						t.Errorf("error event %q, want the reply alone", e.Error)
					}
				}
				last := tc.store.messages[len(tc.store.messages)-1]
				if len(tc.store.messages) != 2 || last.Role != "assistant" || last.Content != outOfTimeNote {
					t.Errorf("history holds %d messages ending in %+v, want the question and the reply", len(tc.store.messages), last)
				}
			})
		})
	}
}

func TestNewService_UsesTheRealLimits(t *testing.T) {
	svc := NewService(&scriptedProvider{}, nil, tools.NewRegistry(), nil)
	if want := (timeLimits{quiet: 3 * time.Minute, ceiling: 5 * time.Minute, turn: 15 * time.Minute}); svc.limits != want {
		t.Errorf("limits = %+v, want %+v", svc.limits, want)
	}
}

// The reply was finished: the client leaving while the loop checks it (here,
// during the planning-mode classifier call) must not lose it.
func TestTurn_ClientGoneWhileAFinishedReplyIsCheckedKeepsTheReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		create := &fakeTool{name: "create_itinerary_items", result: `{}`}
		const reply = "Tuesday could start at the market, then the castle."
		classifier := stream(text("NO"), done("end_turn"))
		classifier.onRequest = cancel

		run := runLoop(t, ctx, "planning", []scriptedStream{stream(text(reply), done("end_turn")), classifier}, create)

		stored := run.stored()
		if len(stored) != 1 || stored[0].Content != reply || run.returned != reply {
			t.Errorf("stored %d replies, returned %q, want one reply %q", len(stored), run.returned, reply)
		}
	})
}

type cancellingTool struct {
	fakeTool
	cancel func()
}

func (c *cancellingTool) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	c.cancel()
	return c.fakeTool.Execute(ctx, args)
}

// The client goes while a tool runs and the stream then ends: whichever the
// loop sees first, the trip was changed and history must say so.
func TestTurn_ClientGoneAsTheLastStreamEndsKeepsTheReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tool := &cancellingTool{fakeTool: fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}, cancel: cancel}

		run := runLoop(t, ctx, "companion", []scriptedStream{
			stream(text("Renaming the trip."), toolCall(tool.name), done("end_turn")),
		}, tool)

		stored := run.stored()
		if len(stored) != 1 || !strings.HasPrefix(stored[0].Content, "Renaming the trip.") || run.returned != stored[0].Content {
			t.Errorf("stored %+v, returned %q, want one reply beginning with what was said", stored, run.returned)
		}
	})
}

func TestTurn_NoModelCallIsMadeOnceTheClientHasGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tool := &fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}
		store := &memStore{}
		store.onAdd = func(msg *chatstore.ChatMessage) {
			if len(msg.ToolResults) > 0 {
				cancel()
			}
		}

		run := runLoopInto(t, ctx, "companion", 0, []scriptedStream{
			toolStream(tool.name),
			stream(text("Renamed."), done("end_turn")),
		}, tools.NewRegistry(), store, tool)

		if got := run.provider.calls(); got != 1 {
			t.Errorf("model was called %d times, want only the call made while the client was there", got)
		}
		want := "The connection closed before I could finish. Here is what was done:\n\n" +
			"- Updating the trip details: done\n\n" +
			"Please check your trip, and ask again for anything that is still missing."
		if stored := run.stored(); len(stored) != 1 || stored[0].Content != want {
			t.Errorf("history holds %+v, want one reply:\n%q", stored, want)
		}
		if run.whole {
			t.Error("a reply the loop had to write was reported as the model's own")
		}
	})
}

func TestStream_ProviderThatNeverAnswersIsAbandonedAtTheQuietLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoop(t, t.Context(), "companion", []scriptedStream{{unanswered: true}})

		if run.took != streamQuietLimit {
			t.Errorf("gave up after %s, want %s", run.took, streamQuietLimit)
		}
		run.wantOnlyError("no response from AI for 3 minutes")
	})
}

// The provider's answer is a sign of life like any other.
func TestStream_ALateAnswerIsNotSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		late := stream(text("Here it is.").delayed(2*time.Minute), done("end_turn"))
		late.answersAfter = 2 * time.Minute

		run := runLoop(t, t.Context(), "companion", []scriptedStream{late})

		run.wantReply("Here it is.")
	})
}

// However long the provider took to answer (its adapter's retries included),
// the stream is over five minutes after the request was sent.
func TestStream_CeilingCountsFromWhenTheRequestWasSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steps []step
		for range 20 {
			steps = append(steps, text(".").delayed(40*time.Second))
		}
		slow := stream(steps...)
		slow.answersAfter = 2 * time.Minute

		run := runLoop(t, t.Context(), "companion", []scriptedStream{slow})

		if run.took != streamCeiling {
			t.Errorf("gave up after %s, want %s", run.took, streamCeiling)
		}
		run.wantReply("....\n\n" + outOfTimeNote)
	})
}

// The closing call is one more model call of the turn, not time on top of it.
func TestCap_SummaryCallIsBoundByTheTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("")
		streams = append(streams, scriptedStream{hang: true})

		run := runLoopLate(t, t.Context(), "planning", 14*time.Minute, streams, tools.NewRegistry(), del, create)

		if run.took != time.Minute {
			t.Errorf("turn ended after %s, want the minute it had left", run.took)
		}
		run.wantReply(capNote)
		if run.whole {
			t.Error("a reply the loop had to write was reported as the model's own")
		}
	})
}

type failingTool struct {
	fakeTool
	err error
}

func (f *failingTool) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	return nil, f.err
}

// A tool's error text can hold anything; what the model and the closing note
// are given must still be JSON.
func TestTurn_AToolErrorIsReportedAsJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &failingTool{fakeTool{name: "web_search"}, errors.New("upstream said \x07 and gave up")}
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			toolStream(tool.name),
			stream(step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}),
		}, tool)

		var result map[string]string
		for _, e := range run.events {
			if e.Type == "tool_result" {
				if err := json.Unmarshal([]byte(e.ToolResult), &result); err != nil {
					t.Fatalf("tool result %q is not JSON: %v", e.ToolResult, err)
				}
			}
		}
		if result["error"] != tool.err.Error() {
			t.Errorf("tool result error = %q, want %q", result["error"], tool.err.Error())
		}
		run.wantReply("The AI model stopped responding before I could finish. Here is what was done:\n\n" +
			"- Searching the web: did not go through\n\n" +
			"Please check your trip, and ask again for anything that is still missing.")
	})
}

func TestAddPassage(t *testing.T) {
	const checking = "Let me check the forecast for your dates."
	for _, tc := range []struct {
		name     string
		passages []string
		want     string
	}{
		{"a short passage is not cut out of a longer word", []string{"Day 1", "Day 10 is free."}, "Day 1\n\nDay 10 is free."},
		{"a one-letter passage is not cut out of a sentence", []string{"I", "I found three options."}, "I\n\nI found three options."},
		{"a short repeat is the model's own", []string{"Done.", "Done. Both days are saved."}, "Done.\n\nDone. Both days are saved."},
		{"a long repeat is dropped", []string{checking, checking + " Sunny all week."}, checking + "\n\nSunny all week."},
		{"a long match that ends inside a word is not a repeat", []string{"The plan for the week covers Day 1", "The plan for the week covers Day 10 and 11."}, "The plan for the week covers Day 1\n\nThe plan for the week covers Day 10 and 11."},
		{"a match the sentence carries on from is not a repeat", []string{"I'll look that up for you now", "I'll look that up for you now, and the weather as well."}, "I'll look that up for you now\n\nI'll look that up for you now, and the weather as well."},
		{"a long repeat before a line break is dropped", []string{checking, checking + "\nSunny all week."}, checking + "\n\nSunny all week."},
		{"a passage said again in full is dropped", []string{checking, "Sunny all week.", checking}, checking + "\n\nSunny all week."},
		{"a stream that said nothing adds nothing", []string{"", "Hello", " \n"}, "Hello"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var said []string
			for _, p := range tc.passages {
				said = addPassage(said, p)
			}
			if got := replyText(said); got != tc.want {
				t.Errorf("reply = %q, want %q", got, tc.want)
			}
		})
	}
}

type stuckBudget struct{}

func (stuckBudget) Check(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// Before the question is in history there is nothing to answer in: a turn
// that runs out of time there fails, and still no later than its deadline.
func TestSendMessage_ATurnThatCannotStoreItsQuestionFailsAtTheTurnCeiling(t *testing.T) {
	for name, prepare := range map[string]func(*Service){
		"checking the budget":     func(svc *Service) { svc.SetBudgetChecker(stuckBudget{}) },
		"starting a conversation": func(svc *Service) { svc.chatStore = &sessionStore{memStore: memStore{stuckOn: "CreateSession"}} },
		"storing the question":    func(svc *Service) { svc.chatStore = &sessionStore{memStore: memStore{stuckOn: "AddMessageWithMode"}} },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				svc := NewService(&scriptedProvider{}, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
				svc.chatStore = &sessionStore{}
				prepare(svc)

				start := time.Now()
				_, _, err := svc.SendMessage(t.Context(), SendMessageParams{UserID: traveler, Content: "What is on today?", Mode: "selection"})

				if err == nil {
					t.Error("SendMessage succeeded, want an error")
				}
				if took := time.Since(start); took != TurnCeiling {
					t.Errorf("call ended after %s, want %s", took, TurnCeiling)
				}
			})
		})
	}
}

func TestSendMessage_ACachedReplyIsSentAndStoredLikeAnyOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const reply = "Lisbon is best in May."
		provider := &scriptedProvider{streams: []scriptedStream{stream(text(reply), done("end_turn"))}}
		store := &sessionStore{}
		svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
		svc.chatStore = store
		svc.SetCache(ai.NewResponseCache())
		send(t, svc, "When should I go?")
		store.messages = nil

		events := send(t, svc, "When should I go?")

		if provider.calls() != 1 {
			t.Fatalf("model was called %d times, want the second reply from the cache", provider.calls())
		}
		var streamed, messageID string
		for _, e := range events {
			switch e.Type {
			case "text_delta":
				streamed += e.Text
			case "message_complete":
				messageID = e.MessageID
			}
		}
		if streamed != reply || completed(events) != reply {
			t.Errorf("streamed %q and completed %q, want %q", streamed, completed(events), reply)
		}
		last := store.messages[len(store.messages)-1]
		if last.Role != "assistant" || last.Content != reply || last.ID != messageID {
			t.Errorf("history ends in %+v, want the reply message_complete names (%q)", last, messageID)
		}
		if store.turnCtx.Err() == nil {
			t.Error("the turn's context is still live after a turn the cache answered")
		}
	})
}

// Each write of the turn has a limit of its own, so a store that hangs holds
// the turn for that long per write and no longer: here once for the tool call
// and its result, and once for the reply.
func TestTurn_AStoreThatHangsDoesNotHoldTheTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}
		store := &memStore{stuckOn: "AddMessages"}

		run := runLoopInto(t, t.Context(), "companion", 0, []scriptedStream{
			toolStream(tool.name),
			stream(text("Renamed."), done("end_turn")),
		}, tools.NewRegistry(), store, tool)

		if run.took != 10*time.Second {
			t.Errorf("turn ended after %s, want 10s", run.took)
		}
		if got := completed(run.events); got != "Renamed." {
			t.Errorf("message_complete text = %q, want the reply", got)
		}
	})
}

func toolRecords(messages []*chatstore.ChatMessage) (calls, results int) {
	for _, m := range messages {
		calls += len(m.ToolCalls)
		results += len(m.ToolResults)
	}
	return calls, results
}

// A tool call and its result are one write, made whether or not the client
// is still there: a client that leaves as the call is being stored does not
// leave it in history without its result.
func TestTurn_AToolCallIsStoredWithItsResultOrNotAtAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tool := &fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}
		store := &memStore{}
		store.onAdd = func(msg *chatstore.ChatMessage) {
			if len(msg.ToolCalls) > 0 {
				cancel()
			}
		}

		runLoopInto(t, ctx, "companion", 0, []scriptedStream{
			toolStream(tool.name),
			stream(text("Renamed."), done("end_turn")),
		}, tools.NewRegistry(), store, tool)

		if calls, results := toolRecords(store.messages); calls != 1 || results != 1 {
			t.Errorf("history holds %d tool calls and %d results, want the one call with its result", calls, results)
		}
		if len(store.writes) == 0 || store.writes[0] != 2 {
			t.Errorf("writes held %v messages, want the call and its result in the first", store.writes)
		}
	})
}

// A client that leaves while the tool runs is seen either before the stream's
// end or after it. The pair is stored only in the second case; in both, the
// reply says what the tool did.
func TestTurn_AToolTheClientLeftDuringLeavesNoHalfRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		tool := &cancellingTool{fakeTool: fakeTool{name: "update_trip", result: `{"message":"Trip updated successfully."}`}, cancel: cancel}

		run := runLoop(t, ctx, "companion", []scriptedStream{
			toolStream(tool.name),
			stream(text("Renamed."), done("end_turn")),
		}, tool)

		if calls, results := toolRecords(run.store.messages); calls != results {
			t.Errorf("history holds %d tool calls and %d results, want as many of each", calls, results)
		}
		if stored := run.stored(); len(stored) != 1 || !strings.Contains(stored[0].Content, "Updating the trip details: done") {
			t.Errorf("history holds %+v, want one reply saying what the tool did", stored)
		}
	})
}

// History that holds half a tool pair, from before the two were stored
// together or because the window of recent messages starts between them, is
// not sent to the model that way: a strict provider refuses it, every turn.
func TestSendMessage_HalfAToolPairInHistoryIsNotSentToTheModel(t *testing.T) {
	call := func(ids ...string) *chatstore.ChatMessage {
		m := &chatstore.ChatMessage{Role: "assistant"}
		for _, id := range ids {
			m.ToolCalls = append(m.ToolCalls, chatstore.StoredToolCall{ID: id, Name: "update_trip", Arguments: `{}`})
		}
		return m
	}
	result := func(ids ...string) *chatstore.ChatMessage {
		m := &chatstore.ChatMessage{Role: "user"}
		for _, id := range ids {
			m.ToolResults = append(m.ToolResults, chatstore.StoredToolResult{ToolCallID: id, Name: "update_trip", Content: `{}`})
		}
		return m
	}
	said := func(role, content string) *chatstore.ChatMessage {
		return &chatstore.ChatMessage{Role: role, Content: content}
	}
	// What the model is sent, a message at a time: its text, or the ids of
	// the tool calls (C) and results (R) it holds.
	shape := func(messages []ai.Message) []string {
		var all []string
		for _, m := range messages {
			s := m.Content
			for _, c := range m.ToolCalls {
				s += " C" + c.ID
			}
			for _, r := range m.ToolResults {
				s += " R" + r.ToolCallID
			}
			all = append(all, strings.TrimSpace(s))
		}
		return all
	}

	for name, tc := range map[string]struct {
		history []*chatstore.ChatMessage
		want    []string
	}{
		"a call with no result": {
			history: []*chatstore.ChatMessage{said("user", "Rename it."), call("a"), said("assistant", "The connection closed.")},
			want:    []string{"Rename it.", "The connection closed.", "Did that work?"},
		},
		"a result with no call": {
			history: []*chatstore.ChatMessage{said("user", "Rename it."), result("a"), said("assistant", "Renamed.")},
			want:    []string{"Rename it.", "Renamed.", "Did that work?"},
		},
		"a pair the window cut in two": {
			history: []*chatstore.ChatMessage{result("a"), said("assistant", "Renamed.")},
			want:    []string{"Renamed.", "Did that work?"},
		},
		"several calls and one result missing": {
			history: []*chatstore.ChatMessage{said("user", "Rename it."), call("a", "b", "c"), result("a", "c"), said("assistant", "Renamed.")},
			want:    []string{"Rename it.", "Ca Cc", "Ra Rc", "Renamed.", "Did that work?"},
		},
		"every call answered": {
			history: []*chatstore.ChatMessage{said("user", "Rename it."), call("a", "b"), result("a", "b"), said("assistant", "Renamed.")},
			want:    []string{"Rename it.", "Ca Cb", "Ra Rb", "Renamed.", "Did that work?"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := &scriptedProvider{streams: []scriptedStream{stream(text("It did."), done("end_turn"))}}
				store := &sessionStore{memStore: memStore{messages: tc.history}}
				svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
				svc.chatStore = store

				send(t, svc, "Did that work?")

				if len(provider.requests) != 1 {
					t.Fatalf("model was called %d times, want once", len(provider.requests))
				}
				if got := shape(provider.requests[0].Messages); !slices.Equal(got, tc.want) {
					t.Errorf("model was sent %q, want %q", got, tc.want)
				}
			})
		})
	}
}

// What is cleaned out of a reply is cleaned out once, of the one text that is
// stored, completed and returned. The live text had it; that cannot be undone.
func TestReply_IsCleanedBeforeItIsStoredAndCompleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runLoop(t, t.Context(), "companion", []scriptedStream{
			stream(text("Book the tram early. {{DISCLOSURE_STUB}}"), done("end_turn")),
		})

		run.wantReply("Book the tram early.")
	})
}

func TestSendMessage_TheTurnsContextEndsWithTheTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{stream(text("Fado starts at nine."), done("end_turn"))}}
		store := &sessionStore{}
		svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
		svc.chatStore = store

		send(t, svc, "When does it start?")
		synctest.Wait()

		if store.turnCtx.Err() == nil {
			t.Error("the turn's context is still live after the turn")
		}
	})
}

// A stream that shows life for five minutes and says nothing leaves nothing
// to keep: the traveler gets the error, in words.
func TestStream_CeilingWithNothingSaidIsOneError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steps []step
		for range 20 {
			steps = append(steps, step{after: 40 * time.Second, event: ai.Event{Type: ai.EventActivity}})
		}

		run := runLoop(t, t.Context(), "companion", []scriptedStream{stream(steps...)})

		if run.took != streamCeiling {
			t.Errorf("gave up after %s, want %s", run.took, streamCeiling)
		}
		run.wantOnlyError("AI response did not finish within 5 minutes")
	})
}

// The planning-mode check of a finished reply is one more model call of the
// turn: with two seconds left it gets two, not its own five.
func TestTurn_TheCheckOfAFinishedReplyIsBoundByTheTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		create := &fakeTool{name: "create_itinerary_items", result: `{}`}
		const reply = "Tuesday could start at the market, then the castle."

		run := runLoopLate(t, t.Context(), "planning", TurnCeiling-2*time.Second, []scriptedStream{
			stream(text(reply), done("end_turn")),
			{unanswered: true},
		}, tools.NewRegistry(), create)

		if run.took != 2*time.Second {
			t.Errorf("turn ended after %s, want the two seconds it had left", run.took)
		}
		run.wantReply(reply)
	})
}

func TestCap_SummaryCutOffMidwayKeepsWhatItSaidAndAddsTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("")
		streams = append(streams, stream(text("Kyoto now comes"), step{event: ai.Event{Type: ai.EventError, Error: errors.New("upstream closed")}}))

		run := runLoop(t, t.Context(), "planning", streams, del, create)

		want := "Kyoto now comes\n\n" + capNote
		run.wantReply(want)
		run.wantStreamed(want)
	})
}
