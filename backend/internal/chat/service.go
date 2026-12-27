package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/ledongthuc/pdf"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
)

type Service struct {
	provider      ai.Provider
	chatStore     messageStore
	limits        timeLimits
	tools         *tools.Registry
	personas      *persona.Registry
	cache         *ai.ResponseCache // nil when caching is disabled
	budget        *ai.TokenBudget   // nil when budget is unlimited (legacy in-memory)
	budgetChecker costBudgetChecker // nil when cost-based budget is disabled
	aiTokenMetric aiTokenCounter    // nil when metrics are disabled
}

type messageStore interface {
	CreateSession(ctx context.Context, userID, tripID, mode string) (*chatstore.ChatSession, error)
	GetSession(ctx context.Context, userID, tripID, sessionID string) (*chatstore.ChatSession, error)
	DeleteSession(ctx context.Context, userID, tripID, sessionID string) error
	ListSessions(ctx context.Context, userID, tripID string, limit int) ([]*chatstore.ChatSession, error)
	MoveSessionToTrip(ctx context.Context, userID, fromTripID, toTripID, sessionID string) error
	AddMessages(ctx context.Context, userID, tripID, sessionID string, msgs ...*chatstore.ChatMessage) error
	AddMessageWithMode(ctx context.Context, userID, tripID, sessionID string, msg *chatstore.ChatMessage, mode string) error
	GetMessages(ctx context.Context, userID, tripID, sessionID string, limit int) ([]*chatstore.ChatMessage, error)
	GetOldestMessages(ctx context.Context, userID, tripID, sessionID string, limit int) ([]*chatstore.ChatMessage, error)
	UpdateSummary(ctx context.Context, userID, tripID, sessionID, summary string, messageCount int) error
}

// timeLimits bound a turn and each of its model streams; see streamQuietLimit,
// streamCeiling and TurnCeiling.
type timeLimits struct {
	quiet   time.Duration
	ceiling time.Duration
	turn    time.Duration
}

// costBudgetChecker checks the DB-backed daily cost budget before AI calls.
type costBudgetChecker interface {
	Check(ctx context.Context) error
}

// aiTokenCounter records AI token usage as an OpenTelemetry metric.
// Matches the signature of metric.Int64Counter.Add.
type aiTokenCounter interface {
	Add(ctx context.Context, incr int64, options ...metric.AddOption)
}

func NewService(provider ai.Provider, chatStore *chatstore.Store, toolRegistry *tools.Registry, personas *persona.Registry) *Service {
	return &Service{
		provider:  provider,
		chatStore: chatStore,
		limits:    timeLimits{quiet: streamQuietLimit, ceiling: streamCeiling, turn: TurnCeiling},
		tools:     toolRegistry,
		personas:  personas,
	}
}

// SetCache enables LLM response caching. Pass nil to disable.
func (s *Service) SetCache(cache *ai.ResponseCache) {
	s.cache = cache
}

// SetBudget enables daily token budget tracking (legacy in-memory). Pass nil to disable.
func (s *Service) SetBudget(budget *ai.TokenBudget) {
	s.budget = budget
}

// SetBudgetChecker enables DB-backed daily cost budget enforcement. Pass nil to disable.
func (s *Service) SetBudgetChecker(checker costBudgetChecker) {
	s.budgetChecker = checker
}

// SetAITokenMetric enables OpenTelemetry metric recording for AI token usage.
// Pass nil to disable.
func (s *Service) SetAITokenMetric(counter aiTokenCounter) {
	s.aiTokenMetric = counter
}

type StreamEvent struct {
	Type       string
	Text       string
	ToolName   string
	ToolInput  string
	ToolResult string
	MessageID  string
	SessionID  string
	Error      string
	// For trip_created events
	TripID          string
	TripTitle       string
	TripDescription string
}

type SendMessageParams struct {
	UserID             uuid.UUID
	TripID             string
	SessionID          string
	Content            string
	Mode               string
	PersonaID          string   // Optional: override active persona by ID
	DestinationCountry string   // For persona resolution
	TripThemes         []string // For persona resolution

	// LocationContext is the user's current lat/lng for companion mode.
	// PRIVACY: This is ephemeral — injected into the AI request as context
	// but NEVER stored in chat messages or any persistent storage.
	LocationLat float64
	LocationLng float64

	// Attachments are file attachments (images, PDFs, text) sent with the message.
	Attachments []Attachment

	// ExtraTools are additional tools available for this request (e.g., create_trip in selection mode)
	ExtraTools []tools.Tool
	// ExtraSystemContext is appended to the system prompt (e.g., trip list for selection mode)
	ExtraSystemContext string
	// Clock says what time it is where the traveler is. Empty where that is not known.
	Clock string
	// ReadOnly is a viewer of a shared trip: ExtraTools holds nothing that
	// changes it, and the persona prompt drops its rules for such tools.
	ReadOnly bool

	// CurrentPlan reads the trip's plan as it is stored when it is called.
	CurrentPlan PlanReader

	// PersonaSwitchCh is an optional buffered channel (size 1) that signals
	// a mid-turn persona handoff. When suggest_expert fires, the handler
	// writes the new expert to this channel; the chat service drains it
	// between tool loop iterations and rebuilds the system prompt so the
	// expert answers in the same turn (#175).
	PersonaSwitchCh chan *persona.Persona
}

// Attachment represents a file attached to a chat message.
type Attachment struct {
	Filename  string
	MediaType string
	Data      []byte
}

// SendMessage runs one turn. ctx ends when the client goes. What the turn does
// from here on is also bound by the turn's own deadline, except writing down
// what it produced (storeForTurn), which neither ends.
func (s *Service) SendMessage(ctx context.Context, params SendMessageParams) (<-chan StreamEvent, string, error) {
	turnCtx, endTurn := turnContext(ctx, time.Now().Add(s.limits.turn))
	turnRuns := false
	defer func() {
		if !turnRuns {
			endTurn()
		}
	}()
	sessionID := params.SessionID

	// Use "_lobby" as the chat-store trip scope for selection mode (no trip)
	storeTripID := params.TripID
	if storeTripID == "" {
		storeTripID = "_lobby"
	}

	// Check daily token budget BEFORE creating any state. If the budget is
	// exhausted we must bail out before touching the chat store — otherwise we’d
	// leave an orphaned session and an orphaned user message behind (#N-01,
	// #N-02 from Run 4).
	if s.budget != nil {
		if err := s.budget.Check(); err != nil {
			return nil, "", err
		}
	}

	// Check DB-backed daily cost budget. This is the authoritative budget
	// enforcer — it reads actual spend from the ai_usage table. The legacy
	// in-memory token budget above is a fast pre-check; this is the hard limit.
	if s.budgetChecker != nil {
		if err := s.budgetChecker.Check(turnCtx); err != nil {
			return nil, "", ai.ErrBudgetExhausted
		}
	}

	// Create session if needed
	isNewSession := false
	if sessionID == "" {
		session, err := s.chatStore.CreateSession(turnCtx, params.UserID.String(), storeTripID, params.Mode)
		if err != nil {
			return nil, "", fmt.Errorf("create session: %w", err)
		}
		sessionID = session.ID
		isNewSession = true
	}

	// Stored before the first model call of the turn (a new persona, a
	// conversation summary), so that a turn those calls use up still has the
	// question in history to answer.
	userMsg := &chatstore.ChatMessage{
		Role:    "user",
		Content: params.Content,
	}
	if err := s.chatStore.AddMessageWithMode(turnCtx, params.UserID.String(), storeTripID, sessionID, userMsg, params.Mode); err != nil {
		return nil, "", fmt.Errorf("store user message: %w", err)
	}

	// Resolve persona: explicit ID > trip context resolution > default (Toqui)
	var activePersona *persona.Persona
	if params.PersonaID != "" {
		p, err := s.personas.Get(params.PersonaID)
		if err == nil {
			activePersona = p
		}
	}
	if activePersona == nil && params.DestinationCountry != "" && len(params.TripThemes) > 0 {
		p, err := s.personas.Resolve(turnCtx, params.DestinationCountry, params.TripThemes)
		if err == nil {
			activePersona = p
		}
	}
	if activePersona == nil {
		activePersona = s.personas.Default()
	}

	// Load the session to check message count for summarization.
	// Best-effort: if the session can't be loaded, we skip summarization
	// and proceed with the standard 50-message window.
	session, sessionErr := s.chatStore.GetSession(turnCtx, params.UserID.String(), storeTripID, sessionID)
	if sessionErr != nil {
		slog.Warn("failed to load session for summarization check, proceeding without summary",
			"session_id", sessionID,
			"error", sessionErr,
		)
	}

	// Generate or refresh the conversation summary if the session has
	// accumulated enough messages. This is a best-effort background
	// operation — failures are logged but do not block the chat flow.
	if session != nil {
		s.MaybeRefreshSummary(turnCtx, params.UserID.String(), storeTripID, sessionID, session)
	}

	// Load history
	history, err := s.chatStore.GetMessages(turnCtx, params.UserID.String(), storeTripID, sessionID, recentMessageWindow)
	if err != nil {
		if errors.Is(context.Cause(turnCtx), errTurnCeiling) {
			slog.Warn("turn ceiling reached before the reply began", "session_id", sessionID)
			return s.replyWith(ctx, closingNote(turnLimitLead, nil), params.UserID, storeTripID, sessionID), sessionID, nil
		}
		return nil, "", fmt.Errorf("load history: %w", err)
	}

	// Build AI request — reconstruct full messages including tool call/result data
	messages := make([]ai.Message, 0, len(history))
	for _, msg := range history {
		m := ai.Message{
			Role:    msg.Role,
			Content: msg.Content,
		}
		for _, tc := range msg.ToolCalls {
			m.ToolCalls = append(m.ToolCalls, ai.ToolCall{
				ID:               tc.ID,
				Name:             tc.Name,
				Arguments:        tc.Arguments,
				ThoughtSignature: tc.ThoughtSignature,
			})
		}
		for _, tr := range msg.ToolResults {
			m.ToolResults = append(m.ToolResults, ai.ToolResult{
				ToolCallID: tr.ToolCallID,
				Name:       tr.Name,
				Content:    earlierToolResult(tr),
			})
		}
		messages = append(messages, m)
	}
	// Rows from before a call and its results were stored together, and a
	// pair the window above cut in two: a strict provider refuses them, on
	// every turn until they leave the window.
	messages = ai.PairedToolMessages(messages)

	// If the current message has attachments, enrich the last user message
	// with multimodal content blocks so the AI provider receives them.
	if len(params.Attachments) > 0 && len(messages) > 0 {
		last := &messages[len(messages)-1]
		if last.Role == "user" {
			last.ContentBlocks = buildAttachmentBlocks(last.Content, params.Attachments)
			last.Content = "" // Content is now in ContentBlocks
		}
	}

	// buildPrompt assembles the full system prompt for a given persona,
	// including ephemeral location context, extra trip context, and any
	// conversation summary from older messages. Captured as a closure so
	// the tool loop can rebuild the prompt when an expert hands off
	// mid-turn (#175).
	buildPrompt := func(p *persona.Persona) string {
		sp := p.SystemPrompt(params.Mode, params.ReadOnly)

		// Inject conversation summary for context continuity (#250).
		if summaryCtx := BuildSummaryContext(session); summaryCtx != "" {
			sp += "\n\n" + summaryCtx
		}

		if params.LocationLat != 0 && params.LocationLng != 0 {
			sp += fmt.Sprintf("\n\nThe user's current location is approximately: %.4f, %.4f. Use this to provide relevant nearby recommendations. Do NOT repeat these coordinates back to the user.", params.LocationLat, params.LocationLng)
		}
		if params.ExtraSystemContext != "" {
			sp += "\n\n" + params.ExtraSystemContext
		}
		return sp
	}
	systemPrompt := buildPrompt(activePersona)

	// Merge tool definitions
	toolDefs := s.tools.Definitions()
	for _, t := range params.ExtraTools {
		toolDefs = append(toolDefs, t.Definition())
	}

	aiReq := &ai.ChatRequest{
		SystemPrompt: systemPrompt,
		Messages:     messages,
		Tools:        toolDefs,
		Temperature:  0.7,
		Mode:         params.Mode,
	}

	// Classify the request to determine model tier. This uses deterministic
	// heuristics based on mode, message length, and tool availability.
	tier := ai.ClassifyRequest(aiReq)
	aiReq.ModelTier = tier

	// Apply tier-specific max tokens from model config.
	tierCfg := ai.ConfigForTier(tier)
	aiReq.MaxTokens = tierCfg.MaxTokens

	// After the tier is chosen: it goes by the length of the traveler's message.
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		question := ReadsAsQuestion(params.Content)
		if n > 1 || question {
			if plan, ok := params.CurrentPlan.now(turnCtx, sessionID); ok {
				withPlanNote(&messages[n-1], plan.Listing, question)
			}
		}
		// Here and not in the system prompt, where a minute gone by would make
		// the model read the whole conversation anew.
		if params.Clock != "" {
			withNote(&messages[n-1], params.Clock)
		}
	}

	slog.Info("chat request classified",
		"mode", params.Mode,
		"tier", tier,
		"provider", s.provider.Name(),
		"has_tools", len(toolDefs) > 0,
	)

	// Check response cache before calling the LLM.
	userIDStr := params.UserID.String()
	if s.cache != nil && s.cache.Eligible(userIDStr, aiReq) {
		if cached, ok := s.cache.Get(userIDStr, aiReq); ok {
			slog.Info("llm cache hit, returning cached response",
				"mode", params.Mode,
				"msg_len", len(params.Content),
			)
			return s.replyWith(ctx, cached, params.UserID, storeTripID, sessionID), sessionID, nil
		}
	}

	// Build extra tools map for execution
	extraToolsMap := make(map[string]tools.Tool, len(params.ExtraTools))
	for _, t := range params.ExtraTools {
		extraToolsMap[t.Definition().Name] = t
	}

	outCh := make(chan StreamEvent, 64)
	turnRuns = true
	go func() {
		defer endTurn()
		defer close(outCh)
		// Panic recovery: any panic in the AI provider, tool execution, or
		// downstream persistence must NOT crash the server goroutine silently.
		// Without this recover, a panic terminates the goroutine without
		// closing the stream cleanly, which surfaces to the client as a
		// mid-stream RST_STREAM INTERNAL_ERROR (Run 5 N-05/N-06/N-10).
		defer func() {
			if r := recover(); r != nil {
				slog.Error("chat goroutine panic recovered",
					"panic", fmt.Sprintf("%v", r),
					"user_id", params.UserID.String(),
					"session_id", sessionID,
				)
				// Best-effort: emit an error event so the handler's
				// stream.Send can relay it to the client before the
				// deferred close(outCh) fires.
				select {
				case outCh <- StreamEvent{Type: "error", Error: "internal server error — please try again"}:
				default:
					// Channel full or already closed; nothing to do.
				}
			}
		}()
		responseText, whole := s.processEventsWithToolLoop(ctx, turnCtx, aiReq, outCh, extraToolsMap, params.UserID, storeTripID, sessionID, params.PersonaSwitchCh, buildPrompt, params.CurrentPlan)

		// Clean up on AI failure: only delete the session if it was freshly
		// created and the AI produced zero response text. We no longer delete
		// user messages on failure — the user sent a real message and
		// deleting it causes messages to go "missing" from history when the
		// AI partially responded (tool calls succeeded but final text was
		// empty). Run 16 N-05/R-03/R-20 P2: messages vanished because the
		// cleanup code deleted them based on empty responseText even though
		// the AI had streamed useful tool call content to the client.
		if responseText == "" && isNewSession {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			slog.Warn("cleaning up orphaned session with no AI response",
				"session_id", sessionID,
				"user_id", params.UserID.String(),
			)
			if err := s.chatStore.DeleteSession(cleanupCtx, params.UserID.String(), storeTripID, sessionID); err != nil {
				slog.Error("failed to delete orphaned session", "session_id", sessionID, "error", err)
			}
		}

		// Cache the response after streaming completes (only for eligible requests).
		if s.cache != nil && s.cache.Eligible(userIDStr, aiReq) && whole && responseText != "" {
			s.cache.Put(userIDStr, aiReq, responseText)
			slog.Debug("llm response cached",
				"mode", params.Mode,
				"response_len", len(responseText),
			)
		}
	}()

	return outCh, sessionID, nil
}

const (
	// maxToolLoopIterations prevents infinite tool call loops.
	// Selection mode needs more headroom because a single turn can
	// trigger create_trip + suggest_expert + create_itinerary_items +
	// web_search (Run 16 R-02 P2: exhausted at 5).
	maxToolLoopIterations = 7

	// maxHeldSteps is how many steps held calls may add to a turn: the gates have
	// several reasons, and a call may meet more than one.
	maxHeldSteps = 3

	// streamQuietLimit is how long one model stream may deliver nothing before
	// it is abandoned. Some OpenAI-compatible servers send a tool call as a
	// single chunk and nothing while the model writes it: 22 plan items took
	// about 80 s on a busy local model at ~20 tokens/s, and this allows a call
	// twice that size.
	streamQuietLimit = 3 * time.Minute

	// streamCeiling stops a stream that keeps sending but never finishes. The
	// providers' HTTP clients allow a whole request the same five minutes, so
	// a longer ceiling would not be honoured.
	streamCeiling = 5 * time.Minute

	// TurnCeiling ends a whole turn: every stream, tool and retry of one
	// reply. Seven streams at their own ceiling would hold a connection for
	// over half an hour; this allows three, or seven of two minutes each. The
	// server's write deadline for the chat stream is set from it.
	TurnCeiling = 15 * time.Minute
)

// calledTool reports whether any call's canonical name (tools.CanonicalToolName,
// which absorbs provider mangling) contains fragment.
func calledTool(calls []ai.ToolCall, fragment string) bool {
	for _, tc := range calls {
		if strings.Contains(tools.CanonicalToolName(tc.Name), fragment) {
			return true
		}
	}
	return false
}

// itinerarySettled reports whether a create_itinerary_items call in this turn
// left nothing more to save: it persisted items, or found them all present.
// A rejected or failed call does not count, so a reply that then claims
// success is still caught as fabricated.
func itinerarySettled(calls []ai.ToolCall, results []ai.ToolResult) bool {
	// processOneTurn appends a call and its result together, so they pair by
	// position; IDs can be empty or repeated on OpenAI-compatible servers.
	for i, tc := range calls {
		if i >= len(results) {
			break
		}
		if !strings.Contains(tools.CanonicalToolName(tc.Name), "createitinerary") {
			continue
		}
		var out struct {
			Persisted bool   `json:"persisted"`
			Status    string `json:"status"`
		}
		if json.Unmarshal([]byte(results[i].Content), &out) == nil && (out.Persisted || out.Status == "nothing_added_already_present") {
			return true
		}
	}
	return false
}

// planEdited reports whether a move, a delete or an edit in this turn changed
// the plan or found every item it named already so. One that was refused, or had
// nothing to act on, did not.
func planEdited(calls []ai.ToolCall, results []ai.ToolResult) bool {
	for i, tc := range calls {
		if i >= len(results) {
			break
		}
		canon := tools.CanonicalToolName(tc.Name)
		if !strings.Contains(canon, "moveitinerary") && !strings.Contains(canon, "deleteitinerary") && !strings.Contains(canon, "edititinerary") {
			continue
		}
		var out struct {
			Moved     int               `json:"moved_count"`
			Removed   int               `json:"removed_count"`
			Changed   int               `json:"changed_count"`
			Unchanged []json.RawMessage `json:"unchanged"`
		}
		if json.Unmarshal([]byte(results[i].Content), &out) == nil && (out.Moved > 0 || out.Removed > 0 || out.Changed > 0 || len(out.Unchanged) > 0) {
			return true
		}
	}
	return false
}

// processEventsWithToolLoop handles the AI stream and implements the tool call
// continuation loop. When the AI stops for tool use, tool results are sent back
// and the AI continues generating. This loops until the AI produces a final
// response (stop_reason=end_turn) or the iteration limit is reached.
//
// The reply is the text of every stream the loop accepted, in order, plus a
// closing note when the loop had to write one. A draft the loop rejected and
// re-prompted is not part of it. The same text is stored as the turn's one
// assistant message, sent in message_complete and returned. whole is false
// when the loop, not the model, had to end the reply.
//
// ctx ends when the client goes; turnCtx, from turnContext, also ends at the
// turn's deadline.
func (s *Service) processEventsWithToolLoop(ctx, turnCtx context.Context, aiReq *ai.ChatRequest, outCh chan<- StreamEvent, extraTools map[string]tools.Tool, userID uuid.UUID, tripID, sessionID string, personaSwitchCh <-chan *persona.Persona, buildPrompt func(*persona.Persona) string, currentPlan PlanReader) (reply string, whole bool) {
	// Sends go by the client's context: the turn's own deadline must not drop
	// the events that close it.
	emit := func(event StreamEvent) { sendOrDrop(outCh, ctx, event) }

	var said []string // the text of each stream accepted so far
	var streamed bool // some text has reached the client, accepted or not
	var work []toolRun
	var totalInputTokens, totalOutputTokens int
	// Retry guards. fabricationRetries allows up to 2 retries per request
	// because Gemini sometimes ignores the first nudge (Run 7 R-05 — both
	// retries fired via user_intent trigger but Gemini didn't comply).
	// The second retry uses a more imperative tone. Expert and empty-stream
	// guards remain one-shot since a single retry suffices for those.
	var fabricationRetries int  // create_itinerary_items missing (max 2)
	var expertRetried bool      // suggest_expert claimed but not called
	var emptyStreamRetried bool // provider returned no events
	var itineraryDone bool      // a create_itinerary_items call settled in ANY iteration, under any persona
	var planChanged bool        // likewise a move, a delete or an edit (planEdited)
	var held bool               // a plan call was held for confirmation (HeldStatus)
	var dayHeld bool            // or because its day is over or none of the trip (HeldDayStatus, HeldNoSuchDayStatus), and nothing was changed since
	var dayRetried bool         // told once that a change held for its day was not made
	var heldToRedo bool         // or to be made again for other days (HeldSomeDaysStatus, HeldOtherDayStatus) or with its time (HeldTimeStatus) or for the items named (HeldWholeDayStatus)
	var moveHeld bool           // the last of these was a move (HeldWholeDayStatus), and nothing was changed since
	var bookedHeld bool         // or because it would move what is booked (HeldBookedStatus), and nothing was changed since
	heldSteps := 0              // the steps that ended with a held call, up to maxHeldSteps
	steps := maxToolLoopIterations

	// The model can say it made a change that was held and that it never made.
	unchanged := func(passages []string) bool {
		saidSo := len(passages) > 0 && strings.HasSuffix(passages[len(passages)-1], nothingDone)
		return held && !saidSo && !planWasChanged(work) && !tripWasChanged(work)
	}
	complete := func(passages []string, modelCalls int) string {
		if unchanged(passages) {
			delta := nothingChangedNote
			if streamed || len(passages) > 0 {
				delta = "\n\n" + delta
			}
			emit(StreamEvent{Type: "text_delta", Text: delta})
			passages = append(passages, nothingChangedNote)
		}
		if note := phoneNote(replyText(passages), aiReq, work); note != "" {
			emit(StreamEvent{Type: "text_delta", Text: "\n\n" + note})
			passages = append(passages, note)
		}
		text := replyText(passages)
		s.completeTurn(ctx, emit, userID, tripID, sessionID, text)
		s.logUsage(ctx, userID, aiReq.ModelTier, modelCalls, totalInputTokens, totalOutputTokens)
		return text
	}
	nothingToKeep := func() bool {
		return len(work) == 0 && strings.TrimSpace(replyText(said)) == ""
	}
	// interrupted ends a turn whose client has gone. Nothing can be sent, but
	// what was said and done is stored for the traveler to find.
	interrupted := func() (string, bool) {
		if nothingToKeep() {
			return "", false
		}
		passages := slices.Concat(said, []string{closingNote(interruptedLead, work)})
		if unchanged(passages) {
			passages = append(passages, nothingChangedNote)
		}
		if note := phoneNote(replyText(passages), aiReq, work); note != "" {
			passages = append(passages, note)
		}
		text := replyText(passages)
		s.storeReply(ctx, userID, tripID, sessionID, text)
		return text, false
	}
	// fail ends a turn the model did not finish. With nothing said and
	// nothing changed, an error and a retry lose nothing. Otherwise the reply
	// so far is kept and closed with a note, so that history holds what the
	// traveler saw and they are told what the tools did. A turn that used all
	// its time is always answered: the traveler has waited that long, and the
	// reply is what tells them so when they come back.
	fail := func(err error, lead string, modelCalls int) (string, bool) {
		if nothingToKeep() && !errors.Is(err, errTurnCeiling) {
			emit(StreamEvent{Type: "error", Error: err.Error()})
			return "", false
		}
		return complete(s.appendClosingNote(emit, said, streamed, lead, work), modelCalls), false
	}

	turnCtx = withAnswered(turnCtx, aiReq.Messages)
	for iteration := 0; iteration < steps; iteration++ {
		if ctx.Err() != nil {
			slog.Info("tool loop: client disconnected, stopping", "iteration", iteration)
			return interrupted()
		}
		if turnCtx.Err() != nil {
			slog.Warn("tool loop: turn ceiling reached", "session_id", sessionID, "iteration", iteration, "tools_run", len(work))
			return fail(context.Cause(turnCtx), turnLimitLead, iteration)
		}

		saidBefore := len(said)

		// Start (or continue) streaming.
		// Log session_id on every iteration so cross-user contamination can be
		// traced in Cloud Logging if it recurs (see toqui-backend#125).
		slog.Debug("tool loop: starting AI stream",
			"session_id", sessionID,
			"user_id", userID,
			"iteration", iteration,
			"messages", len(aiReq.Messages),
		)
		turn, streamErr := s.runStream(withModelCall(turnCtx, iteration), aiReq, emit, streamOpts{extraTools: extraTools, paragraphBreak: streamed})
		turnText, toolCalls, toolResults := turn.text, turn.toolCalls, turn.toolResults
		streamed = streamed || turnText != ""
		said = addPassage(said, turnText)
		work = append(work, turn.work()...)

		// Accumulate token usage across tool loop iterations.
		if turn.usage != nil {
			totalInputTokens += turn.usage.InputTokens
			totalOutputTokens += turn.usage.OutputTokens
		}

		if streamErr != nil {
			if ctx.Err() != nil {
				return interrupted()
			}
			lead := cutShortLead
			if errors.Is(streamErr, errStreamCeiling) {
				lead = turnLimitLead
			}
			// At the turn's deadline the provider's own error can win the race.
			if turnCtx.Err() != nil {
				streamErr, lead = context.Cause(turnCtx), turnLimitLead
			}
			slog.Warn("tool loop: model stream failed",
				"session_id", sessionID,
				"iteration", iteration,
				"tools_run", len(work),
				"cause", streamFailure(streamErr),
			)
			return fail(streamErr, lead, iteration+1)
		}

		// A held call asks the model something, so it is never the last step:
		// the turn goes on, and has a step more to make the call again in.
		heldNow := slices.ContainsFunc(toolResults, func(tr ai.ToolResult) bool { return wasHeld(tr.Content) })
		for _, tr := range toolResults {
			switch statusOf(tr.Content) {
			case HeldDayStatus, HeldNoSuchDayStatus:
				dayHeld = true
			case HeldSomeDaysStatus, HeldOtherDayStatus, HeldTimeStatus:
				heldToRedo = true
			case HeldWholeDayStatus:
				heldToRedo, moveHeld = true, true
			case HeldBookedStatus:
				bookedHeld = true
			}
		}
		held = held || heldNow
		if heldNow && heldSteps < maxHeldSteps {
			heldSteps++
			steps++
		}

		// If the AI stopped for tool use and we have results, continue the loop
		if (turn.stopReason == "tool_use" || heldNow) && len(toolCalls) > 0 {
			slog.Info("tool loop: continuing after tool use",
				"iteration", iteration+1,
				"tools_called", len(toolCalls),
			)
			if itinerarySettled(toolCalls, toolResults) {
				itineraryDone = true
				dayHeld, bookedHeld = false, false
			}
			if planEdited(toolCalls, toolResults) {
				planChanged = true
				dayHeld, bookedHeld, moveHeld = false, false, false
			}

			// Mid-loop persona swap: if suggest_expert fired, drain the channel
			// and rebuild the system prompt so the expert answers in the same
			// turn instead of requiring a follow-up user message (#175).
			var swappedPersona *persona.Persona
			if personaSwitchCh != nil && buildPrompt != nil {
				select {
				case newPersona := <-personaSwitchCh:
					if newPersona != nil {
						aiReq.SystemPrompt = buildPrompt(newPersona)
						swappedPersona = newPersona
						// Reset the retry budgets so the expert gets a fresh
						// chance to call its own tools without being treated
						// as a continuation of the previous persona's turn.
						// itineraryDone survives: saved items stay saved, and
						// re-prompting the expert would only save them again.
						fabricationRetries = 0
						expertRetried = false
						emptyStreamRetried = false
						slog.Info("tool loop: persona swapped mid-turn",
							"session_id", sessionID,
							"new_persona_id", newPersona.ID,
							"new_persona_name", newPersona.Name,
						)
					}
				default:
					// no swap pending
				}
			}

			// Append the assistant message (with text + tool_use blocks) to the request
			assistantMsg := ai.Message{
				Role:      "assistant",
				Content:   turnText,
				ToolCalls: toolCalls,
			}
			aiReq.Messages = append(aiReq.Messages, assistantMsg)

			// Append the user message with tool results. If a persona swap
			// happened, include the nudge as Content on this same message
			// rather than as a separate user turn (Gemini 3 strict ordering).
			toolResultMsg := ai.Message{
				Role:        "user",
				ToolResults: toolResults,
			}
			if swappedPersona != nil {
				toolResultMsg.Content = fmt.Sprintf(
					"(Automated follow-up: you are now responding as %s. The handoff is complete. Answer my most recent question DIRECTLY and substantively using your specialised expertise. Do NOT introduce yourself, do NOT defer to anyone else, and do NOT call suggest_expert again.)",
					swappedPersona.Name,
				)
			}
			aiReq.Messages = append(aiReq.Messages, toolResultMsg)

			// Persist intermediate messages so history reconstruction includes
			// the tool_call/tool_result pairing on subsequent turns. They are
			// stored without the text spoken before the call: that text is
			// part of the reply, and a second copy here would show in history
			// as a separate message the live conversation never had.
			storedAssistant := &chatstore.ChatMessage{
				Role: "assistant",
			}
			for _, tc := range toolCalls {
				storedAssistant.ToolCalls = append(storedAssistant.ToolCalls, chatstore.StoredToolCall{
					ID:               tc.ID,
					Name:             tc.Name,
					Arguments:        tc.Arguments,
					ThoughtSignature: tc.ThoughtSignature,
				})
			}
			storedToolResult := &chatstore.ChatMessage{
				Role: "user",
			}
			for _, tr := range toolResults {
				storedToolResult.ToolResults = append(storedToolResult.ToolResults, chatstore.StoredToolResult{
					ToolCallID: tr.ToolCallID,
					Name:       tr.Name,
					Content:    tr.Content,
				})
			}
			// Together: a strict provider refuses a history that holds a
			// call without its results.
			if err := s.storeForTurn(ctx, userID, tripID, sessionID, storedAssistant, storedToolResult); err != nil {
				slog.Error("failed to store tool call and result messages", "error", err)
			}

			continue // Next iteration of the tool loop
		}

		responseText := turnText

		// Check which tools were actually called this turn so the recovery
		// branches below can distinguish "the AI did the right thing" from
		// "the AI talked about doing it but didn't".
		if itinerarySettled(toolCalls, toolResults) {
			itineraryDone = true
		}
		if planEdited(toolCalls, toolResults) {
			planChanged = true
		}
		calledSuggestExpert := calledTool(toolCalls, "expert")

		// Find the most recent user message in the request so we can detect
		// the user's intent. Skips system-injected nudges from previous
		// fabrication retries (those have a "(Automated follow-up:" prefix).
		latestUserMsg := mostRecentUserContent(aiReq.Messages)

		// Empty-turn recovery: in Run 6 several personas (R-03, R-16, N-02,
		// N-06, N-07, N-16) hit a Gemini path where the stream returns no
		// text and no tool calls at all. Previously we suppressed the turn
		// and emitted an error. Now we retry once with a stronger nudge if
		// we still have iteration budget — most of these recover on the
		// second attempt.
		if responseText == "" && len(toolCalls) == 0 {
			if !emptyStreamRetried && iteration < steps-1 {
				emptyStreamRetried = true
				slog.Warn("tool loop: empty turn detected — retrying with nudge",
					"session_id", sessionID,
					"iteration", iteration,
				)
				nudge := "(Automated follow-up: your last turn produced no output. Please answer my previous message — call any tools you need and reply with text.)"
				if held && !planWasChanged(work) {
					nudge = "(Automated follow-up: your last turn produced no output. The change you were going to make to my plan was held, because my message does not plainly ask for it. If I asked for that change or agreed to it, make the same call again now. If I only asked something, answer it with text and change nothing.)"
				}
				if heldToRedo && !planWasChanged(work) {
					nudge = "(Automated follow-up: your last turn produced no output. Nothing was changed. Make the call again now as the result of the last one says, and tell me what you did and what you left out.)"
				}
				if dayHeld {
					nudge = "(Automated follow-up: your last turn produced no output. The change was held because the day it is for is over or not in the trip. Tell me so and ask which day I mean. Change nothing.)"
				}
				if bookedHeld {
					nudge = "(Automated follow-up: your last turn produced no output. The move was held because the item is booked for the day it is on. Tell me that the booking itself has to be changed first. Move only what the last result says can be moved without it.)"
				}
				aiReq.Messages = append(aiReq.Messages, ai.Message{Role: "user", Content: nudge})
				continue
			}
			slog.Warn("suppressing empty assistant turn — no content and no tool calls",
				"session_id", sessionID,
				"iteration", iteration,
				"tools_run", len(work),
			)
			if held && len(work) == 0 {
				return complete(said, iteration+1), false
			}
			return fail(errors.New("no response from AI — please try again"), cutShortLead, iteration+1)
		}

		// Asked to note down last night's dinner, the model said that it had.
		if dayHeld && !dayRetried && (claimsASave(responseText) || saysDone.MatchString(responseText)) {
			dayRetried = true
			slog.Warn("tool loop: a change held for its day was said to be made — re-prompting", "session_id", sessionID, "iteration", iteration)
			aiReq.Messages = append(aiReq.Messages, ai.Message{Role: "user", Content: "(Automated follow-up: nothing was saved, because the day it is for is over or not in the trip. If I was telling you what we have already done, make the same call again now. Otherwise change nothing, tell me that and ask which day I mean.)"})
			said = said[:saidBefore]
			continue
		}

		// Fabrication detection: planning mode, the AI sometimes claims it
		// has added items to the itinerary without calling
		// create_itinerary_items. Run 5 R-02/R-11/N-06 fixed the past-tense
		// claim form. Run 6 R-05/R-16/N-06/N-07/N-12/N-16 surfaced a broader
		// failure mode: the AI describes the plan in present tense and just
		// stops, with NO past-tense claim text to match. Both forms are
		// caught here:
		//
		//   1. impliesItineraryCreation(responseText) — past-tense claim
		//   2. userRequestsItineraryCreation(latestUserMsg) — user explicitly
		//      asked for items to be created and the AI didn't comply
		//
		// Either trigger fires a retry (up to 2 per turn with escalating
		// tone). The retry message names the tool explicitly so the AI
		// can't talk its way out of calling it.
		//
		// After a move or a delete that changed the plan, a reply rightly says
		// what the plan now has, and the request need not have been for new
		// items: re-prompted, the model saved copies of what it had moved. Only
		// a claim to have added or saved something is still held against it.
		//
		// A viewer is offered no create tool: re-prompting for it could only
		// get the call written out as text.
		_, canCreateItems := extraTools["create_itinerary_items"]
		// After a day that is over the reply asks which one is meant; told to
		// save something, the model saved it on that day.
		if aiReq.Mode == "planning" && canCreateItems && fabricationRetries < 2 && !itineraryDone && !dayHeld && !bookedHeld {
			// Neither asks for anything to be saved, so only a claim to have
			// saved something is held against the reply.
			plainQuestion := onlyAsksWhatIsPlanned(latestUserMsg)
			nothingToSave := plainQuestion || wantsOnlyIdeas(latestUserMsg)
			triggered := ""
			switch {
			case planChanged:
				if impliesItemsAdded(responseText) {
					triggered = "added_after_plan_change"
				}
			case plainQuestion:
				if claimsANewSave(responseText, func() (PlanSnapshot, bool) { return currentPlan.now(turnCtx, sessionID) }) {
					triggered = "claimed_a_save"
				}
			case nothingToSave:
				if claimsASave(responseText) {
					triggered = "claimed_a_save"
				}
			case impliesItineraryCreation(responseText):
				triggered = "past_tense_claim"
			case userRequestsItineraryCreation(latestUserMsg):
				triggered = "user_intent"
			case fabricationRetries == 0 && s.classifyItineraryIntent(turnCtx, latestUserMsg, responseText):
				triggered = "llm_classifier"
			}
			if triggered != "" {
				fabricationRetries++
				slog.Warn("tool loop: fabricated/missing itinerary tool call — re-prompting",
					"session_id", sessionID,
					"iteration", iteration,
					"trigger", triggered,
					"retry_attempt", fabricationRetries,
					"other_tool_calls", len(toolCalls),
					"response_preview", responseText[:min(len(responseText), 120)],
				)
				// Escalating nudge: the first retry is polite; the second is
				// imperative with explicit instructions. Run 7 R-05 showed
				// Gemini ignoring both user_intent retries with the same
				// wording, so the second attempt must be materially different.
				// The nudge is phrased as a user follow-up, not a "System note"
				// — Claude's safety layer interprets "(Automated follow-up:" as a
				// potential injection attack and refuses to comply (Run 9 N-16).
				nudge := "(Automated follow-up: you described an itinerary but did not actually call create_itinerary_items. Please call it now — pass the exact items you just described as a structured list. Do not reply with text; just call the tool.)"
				if fabricationRetries >= 2 {
					nudge = "(Automated follow-up: IMPORTANT — please call create_itinerary_items now with all the items you described. Output ONLY the tool call, no text.)"
				}
				if held || nothingToSave {
					nudge = "(Automated follow-up: nothing was saved in this reply. If I asked for something to be put on the plan, or agreed to it, call create_itinerary_items now with those items. If I only asked a question or for ideas, call no tool and give your answer again, without saying that anything was saved.)"
				}
				if moveHeld {
					nudge = "(Automated follow-up: nothing was moved in this reply. If I asked for a move, call move_itinerary_items now, as its last result says. Do not add an item that is on the plan already. If I asked for no change, call no tool and give your answer again, without saying that anything was moved.)"
				}
				if planChanged {
					nudge = "(Automated follow-up: you said you added or saved something, but create_itinerary_items was not called, so nothing new is on the plan. If you meant new items, call it now with those items only. What you moved is already on the plan, and so is every item you changed: do not add any of it again. If there was nothing new, call no tool and say again what you changed, without saying you added or saved anything.)"
				}
				// Only append the user nudge — NOT the assistant response.
				// Gemini 3 enforces strict turn ordering (user → model → user)
				// and inserting an assistant message here creates model → model
				// which triggers a 400 error. The AI already generated the
				// response text so it has context without us echoing it back.
				aiReq.Messages = append(aiReq.Messages,
					ai.Message{Role: "user", Content: nudge},
				)
				said = said[:saidBefore]
				continue
			}
		}

		// suggest_expert fabrication detection: Run 6 R-16, N-07, N-12 all
		// hit a pattern where the AI says "let me bring in a specialist" or
		// equivalent without actually calling suggest_expert. Same one-shot
		// guard as itinerary fabrication.
		if !expertRetried && !calledSuggestExpert && impliesExpertHandoff(responseText) {
			expertRetried = true
			slog.Warn("tool loop: fabricated expert handoff — re-prompting",
				"session_id", sessionID,
				"iteration", iteration,
				"response_preview", responseText[:min(len(responseText), 120)],
			)
			// Only user nudge — no assistant echo (Gemini 3 turn ordering).
			aiReq.Messages = append(aiReq.Messages,
				ai.Message{Role: "user", Content: "(Automated follow-up: you said you would hand this off to a specialist but did not actually call suggest_expert. Call it now to make the handoff happen — do not reply with text.)"},
			)
			said = said[:saidBefore]
			continue
		}

		// A turn can end on tool calls with nothing said at all.
		if strings.TrimSpace(replyText(said)) == "" && len(work) > 0 {
			return complete(s.appendClosingNote(emit, said, streamed, cutShortLead, work), iteration+1), false
		}
		return complete(said, iteration+1), true
	}

	slog.Warn("tool loop: hit max iterations",
		"session_id", sessionID,
		"iterations", steps,
	)

	plan, planRead := currentPlan.now(turnCtx, sessionID)
	summary, usage, summaryErr := s.summariseWork(turnCtx, aiReq, emit, streamed, plan.Listing)
	said = addPassage(said, summary)
	if usage != nil {
		totalInputTokens += usage.InputTokens
		totalOutputTokens += usage.OutputTokens
	}
	streamed = streamed || summary != ""
	if summaryErr != nil || strings.TrimSpace(summary) == "" {
		slog.Warn("tool loop: no closing summary from the model, describing the tool results instead",
			"session_id", sessionID,
			"cause", streamFailure(summaryErr),
		)
		return complete(s.appendClosingNote(emit, said, streamed, capLead, work), steps+1), false
	}
	// The summary is still the model's word. What is gone is not left to it.
	if planRead {
		if note := goneNote(work, plan); note != "" {
			emit(StreamEvent{Type: "text_delta", Text: "\n\n" + note})
			said = append(said, note)
		}
	}
	return complete(said, steps+1), true
}

// completeTurn ends a turn: text is stored as its assistant message and sent,
// unchanged, in message_complete.
func (s *Service) completeTurn(ctx context.Context, emit func(StreamEvent), userID uuid.UUID, tripID, sessionID, text string) {
	emit(StreamEvent{
		Type:      "message_complete",
		Text:      text,
		SessionID: sessionID,
		MessageID: s.storeReply(ctx, userID, tripID, sessionID, text),
	})
}

// storeReply is the one place a turn's reply is written.
func (s *Service) storeReply(ctx context.Context, userID uuid.UUID, tripID, sessionID, text string) (messageID string) {
	assistantMsg := &chatstore.ChatMessage{
		Role:    "assistant",
		Content: text,
	}
	if err := s.storeForTurn(ctx, userID, tripID, sessionID, assistantMsg); err != nil {
		slog.Error("failed to store assistant message", "error", err)
	}
	return assistantMsg.ID
}

const turnStoreTimeout = 5 * time.Second

// storeForTurn writes down what a turn produced: its reply, and each tool
// call with its results. That is kept whether or not the client is still
// there or the turn has time left, so the write is cut loose from ctx and
// given a limit of its own. Messages given together are stored together or
// not at all.
func (s *Service) storeForTurn(ctx context.Context, userID uuid.UUID, tripID, sessionID string, msgs ...*chatstore.ChatMessage) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnStoreTimeout)
	defer cancel()
	return s.chatStore.AddMessages(ctx, userID.String(), tripID, sessionID, msgs...)
}

func cleanReply(text string) string {
	// Strip post-retry meta-narration: after a fabrication retry the AI
	// sometimes includes self-referential artifacts like "I actually did
	// call create_itinerary_items in my previous response" or "As I
	// mentioned, the items have been saved". These confuse the user.
	text = stripRetryArtifacts(text)
	text = stripTrailingStutter(text)
	return stripTemplatePlaceholders(text)
}

// addPassage adds one stream's text to the reply's passages. Gemini sometimes
// re-emits what it said before a tool call when it continues; a head of text
// that repeats the end of an earlier passage is dropped, so the reply holds it
// once (Run 19 N-01/N-02 stutter).
func addPassage(passages []string, text string) []string {
	for _, p := range passages {
		text = stripOverlappingPrefix(strings.Trim(p, " \n"), strings.TrimLeft(text, " \n"))
	}
	if strings.TrimSpace(text) == "" {
		return passages
	}
	return append(passages, text)
}

// replyText is the reply a turn's passages make: each a paragraph of its own.
// A lone passage is kept as it was streamed.
func replyText(passages []string) string {
	paragraphs := passages
	if len(passages) != 1 {
		paragraphs = nil
		for _, p := range passages {
			if p = strings.Trim(p, " \n"); p != "" {
				paragraphs = append(paragraphs, p)
			}
		}
	}
	return cleanReply(strings.Join(paragraphs, "\n\n"))
}

const (
	capLead         = "I reached the limit on steps for one reply before I could finish."
	cutShortLead    = "The AI model stopped responding before I could finish."
	turnLimitLead   = "This reply ran out of time before I could finish."
	interruptedLead = "The connection closed before I could finish."

	nothingDone = "Nothing was changed, so please ask again."

	capSummaryPlan = "\n\n(Automated follow-up: my plan as it is stored now, after everything above. Say that something is on it only if this list shows it.\n"

	capSummaryNudge = "(Automated follow-up: this reply has used every tool call it is allowed, and no more can run. Do not call a tool. In two to four sentences, tell me what you changed in my trip during this reply and what is still left to do, going only by the tool results above. Do not repeat what you have already told me.)"
)

// summariseWork asks the model, with tools withheld, to close a turn that ran
// out of iterations. Whatever it says is streamed as it arrives. listing is
// the stored plan, or "" when it is not known.
func (s *Service) summariseWork(ctx context.Context, aiReq *ai.ChatRequest, emit func(StreamEvent), paragraphBreak bool, listing string) (string, *ai.Usage, error) {
	req := *aiReq
	req.Tools = nil
	nudge := capSummaryNudge
	if listing != "" {
		nudge += capSummaryPlan + listing + ")"
	}
	req.Messages = append(slices.Clone(aiReq.Messages), ai.Message{Role: "user", Content: nudge})
	turn, err := s.runStream(ctx, &req, emit, streamOpts{withholdTools: true, paragraphBreak: paragraphBreak})
	return turn.text, turn.usage, err
}

// appendClosingNote ends the reply with a plain account of the tools that ran,
// for when the model is not there to give one. The note is streamed.
func (s *Service) appendClosingNote(emit func(StreamEvent), passages []string, streamed bool, lead string, work []toolRun) []string {
	note := closingNote(lead, work)
	delta := note
	if streamed {
		delta = "\n\n" + note
	}
	emit(StreamEvent{Type: "text_delta", Text: delta})
	return append(passages, note)
}

type toolRun struct {
	name   string
	result string
}

// itemCount is a result field that holds how many items a call changed, and
// the word for what it did to them.
type itemCount struct{ key, verb string }

// toolWorkKinds says how each tool's work reads in a closing note. fragment is
// matched against tools.CanonicalToolName. The count keys are the plan tools'
// own (internal/handlers): a move that replaces what a day held reports both.
var toolWorkKinds = []struct {
	fragment, label string
	counts          []itemCount
}{
	{"createitinerary", "Adding plan items", []itemCount{{"newly_created_count", "added"}}},
	{"deleteitinerary", "Removing plan items", []itemCount{{"removed_count", "removed"}}},
	{"moveitinerary", "Moving plan items", []itemCount{{"moved_count", "moved"}, {"removed_count", "removed"}}},
	{"edititinerary", "Changing plan items", []itemCount{{"changed_count", "changed"}}},
	{"createtrip", "Creating the trip", nil},
	{"updatetrip", "Updating the trip details", nil},
	{"selecttrip", "Opening the trip", nil},
	{"expert", "Bringing in a specialist", nil},
	{"websearch", "Searching the web", nil},
	{"placelookup", "Looking up places", nil},
	{"nearbyplaces", "Finding places nearby", nil},
	{"weather", "Checking the weather", nil},
	{"currency", "Converting currency", nil},
}

// closingNote lists, per tool in the order first used, how often it ran and
// how many items its results say were added, removed, moved or changed.
func closingNote(lead string, work []toolRun) string {
	type tally struct {
		label         string
		counts        []itemCount
		items         map[string]int
		calls, failed int
	}
	var order []string
	tallies := make(map[string]*tally)
	for _, run := range work {
		label, counts := strings.ReplaceAll(run.name, "_", " "), []itemCount(nil)
		canon := tools.CanonicalToolName(run.name)
		for _, kind := range toolWorkKinds {
			if strings.Contains(canon, kind.fragment) {
				label, counts = kind.label, kind.counts
				break
			}
		}
		t, ok := tallies[label]
		if !ok {
			t = &tally{label: label, counts: counts, items: make(map[string]int)}
			tallies[label] = t
			order = append(order, label)
		}
		t.calls++
		var result map[string]json.RawMessage
		if json.Unmarshal([]byte(run.result), &result) != nil {
			continue
		}
		if e, ok := result["error"]; ok && string(e) != "null" {
			t.failed++
		}
		for _, c := range counts {
			var n int
			if json.Unmarshal(result[c.key], &n) == nil {
				t.items[c.verb] += n
			}
		}
	}

	if len(order) == 0 {
		return lead + " " + nothingDone
	}

	var b strings.Builder
	b.WriteString(lead)
	b.WriteString(" Here is what was done:\n")
	for _, label := range order {
		t := tallies[label]
		b.WriteString("\n- " + t.label + ": ")
		var did []string
		for _, c := range t.counts {
			if n := t.items[c.verb]; n > 0 {
				did = append(did, fmt.Sprintf("%d %s", n, c.verb))
			}
		}
		switch {
		case len(did) > 0:
			b.WriteString(strings.Join(did, ", "))
		case len(t.counts) > 0:
			b.WriteString("none " + t.counts[0].verb)
		case t.failed == t.calls:
			b.WriteString("did not go through")
		default:
			b.WriteString("done")
		}
		if t.calls > 1 {
			fmt.Fprintf(&b, ", in %d calls", t.calls)
		}
		if t.failed > 0 && (len(t.counts) > 0 || t.failed < t.calls) {
			fmt.Fprintf(&b, " (%d failed)", t.failed)
		}
	}
	b.WriteString("\n\nPlease check your trip, and ask again for anything that is still missing.")
	return b.String()
}

// sendOrDrop sends a stream event without ever blocking on a dead channel.
// If the handler has already returned (ctx cancelled) the event is silently
// dropped — the client has disconnected and won't see it anyway. This
// prevents the goroutine from hanging indefinitely on `outCh <- ...` when
// the buffer is full and no one is reading, which was a suspected cause of
// the Run 5 RST_STREAM INTERNAL_ERROR reports.
func sendOrDrop(outCh chan<- StreamEvent, ctx context.Context, event StreamEvent) {
	select {
	case outCh <- event:
	case <-ctx.Done():
	}
}

// estimateCostUSD returns the estimated cost in USD for a request based on
// provider and model tier pricing. Rates are approximate and should be updated
// when pricing changes.
func estimateCostUSD(provider string, tier ai.ModelTier, inputTokens, outputTokens int) float64 {
	// Per-million-token rates (as of April 2026)
	var inputRate, outputRate float64
	switch provider {
	case "claude":
		switch tier {
		case ai.ModelTierFast:
			// Claude Haiku 4.5
			inputRate, outputRate = 0.80, 4.00
		case ai.ModelTierSmart, ai.ModelTierBest:
			// Claude Sonnet 4.6
			inputRate, outputRate = 3.00, 15.00
		default:
			inputRate, outputRate = 0.80, 4.00
		}
	case "gemini":
		switch tier {
		case ai.ModelTierFast:
			// Gemini 3.1 Flash-Lite Preview
			inputRate, outputRate = 0.25, 1.50
		case ai.ModelTierSmart:
			// Gemini 3 Flash Preview
			inputRate, outputRate = 0.50, 3.00
		case ai.ModelTierBest:
			// Gemini 3.1 Pro Preview
			inputRate, outputRate = 2.00, 12.00
		default:
			inputRate, outputRate = 0.25, 1.50
		}
	default:
		return 0
	}
	return (float64(inputTokens)*inputRate + float64(outputTokens)*outputRate) / 1_000_000
}

// logUsage logs token usage with provider and environment labels for cost tracking
// and records against the daily token budget if configured.
func (s *Service) logUsage(ctx context.Context, userID uuid.UUID, tier ai.ModelTier, iterations, inputTokens, outputTokens int) {
	if inputTokens == 0 && outputTokens == 0 {
		return
	}
	totalTokens := inputTokens + outputTokens
	costUSD := estimateCostUSD(s.provider.Name(), tier, inputTokens, outputTokens)
	slog.Info("ai_request_completed",
		"provider", s.provider.Name(),
		"env", os.Getenv("TARGET_ENV"),
		"user_id", userID,
		"input_tokens", inputTokens,
		"output_tokens", outputTokens,
		"total_tokens", totalTokens,
		"estimated_cost_usd", costUSD,
		"tool_loop_iterations", iterations,
		"model_tier", string(tier),
	)

	if s.budget != nil {
		s.budget.Record(totalTokens)
	}

	// Record OpenTelemetry metric for AI token usage.
	if s.aiTokenMetric != nil {
		attrs := metric.WithAttributes(
			attribute.String("ai.provider", s.provider.Name()),
			attribute.String("ai.model_tier", string(tier)),
			attribute.String("deployment.environment", os.Getenv("TARGET_ENV")),
		)
		s.aiTokenMetric.Add(ctx, int64(totalTokens), attrs)
	}
}

var (
	errStreamQuiet   = errors.New("no response from AI")
	errStreamCeiling = errors.New("AI response did not finish")
	errTurnCeiling   = errors.New("the reply did not finish in time")
)

// The limits are whole minutes, and these errors are shown to the traveler.
func minutes(d time.Duration) string {
	return fmt.Sprintf("%d minutes", d/time.Minute)
}

func (s *Service) quietError() error {
	return fmt.Errorf("%w for %s — please try again", errStreamQuiet, minutes(s.limits.quiet))
}

// turnContext bounds everything one turn does: it ends when the client goes
// or at ends, whichever comes first.
func turnContext(client context.Context, ends time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadlineCause(client, ends, errTurnCeiling)
}

// streamFailure names why a stream failed, for logs. A provider's own error
// text can quote the request, so it is not logged from here.
func streamFailure(err error) string {
	switch {
	case err == nil:
		return "empty"
	case errors.Is(err, errStreamQuiet):
		return "quiet_limit"
	case errors.Is(err, errStreamCeiling):
		return "ceiling"
	case errors.Is(err, errTurnCeiling):
		return "turn_ceiling"
	default:
		return "provider_error"
	}
}

type turnResult struct {
	text        string
	toolCalls   []ai.ToolCall
	toolResults []ai.ToolResult
	stopReason  string
	usage       *ai.Usage
}

// work is the tool calls that were carried out, or tried. One that was held
// was not.
func (t turnResult) work() []toolRun {
	// processOneTurn appends a call and its result together, so they pair by position.
	runs := make([]toolRun, 0, len(t.toolResults))
	for i, tr := range t.toolResults {
		if wasHeld(tr.Content) {
			continue
		}
		runs = append(runs, toolRun{name: t.toolCalls[i].Name, result: tr.Content})
	}
	return runs
}

type streamOpts struct {
	extraTools map[string]tools.Tool
	// withholdTools ignores any tool call the model makes.
	withholdTools bool
	// paragraphBreak starts this stream's text on a new paragraph, because
	// earlier text of the same reply is already on the client's screen.
	paragraphBreak bool
}

// Both stream limits run from here, where the request is sent: a provider that
// never answers is as quiet as one that stops mid-stream, and however often
// the adapter retries inside ChatStream, its attempts share the one allowance.
func (s *Service) runStream(ctx context.Context, req *ai.ChatRequest, emit func(StreamEvent), opts streamOpts) (turnResult, error) {
	sent := time.Now()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	unanswered := time.AfterFunc(s.limits.quiet, func() { cancel(s.quietError()) })
	eventCh, err := s.provider.ChatStream(ctx, req)
	unanswered.Stop()
	if cause := context.Cause(ctx); errors.Is(cause, errStreamQuiet) {
		return turnResult{}, cause
	}
	if err != nil {
		return turnResult{}, fmt.Errorf("start chat stream: %w", err)
	}
	return s.processOneTurn(ctx, eventCh, emit, opts, sent)
}

// processOneTurn drains a single AI stream, executing any tool calls. It gives
// up on a stream that sends nothing for s.limits.quiet or is still going
// s.limits.ceiling after its request was sent, and returns what the stream
// produced until then.
func (s *Service) processOneTurn(ctx context.Context, eventCh <-chan ai.Event, emit func(StreamEvent), opts streamOpts, sent time.Time) (turn turnResult, err error) {
	var turnText strings.Builder
	defer func() { turn.text = turnText.String() }()

	quiet := time.NewTimer(s.limits.quiet)
	defer quiet.Stop()
	ceilingAt := sent.Add(s.limits.ceiling)
	ceiling := time.NewTimer(time.Until(ceilingAt))
	defer ceiling.Stop()

	for {
		select {
		case <-ctx.Done():
			return turn, context.Cause(ctx)

		case <-quiet.C:
			return turn, s.quietError()

		case <-ceiling.C:
			return turn, fmt.Errorf("%w within %s — please try again", errStreamCeiling, minutes(s.limits.ceiling))

		case event, ok := <-eventCh:
			if !ok {
				// Channel closed without an EventDone — log and return what we have.
				slog.Warn("ai stream closed without EventDone",
					"text_len", turnText.Len(),
					"tool_calls", len(turn.toolCalls),
				)
				return turn, nil
			}

			switch event.Type {
			case ai.EventTextDelta:
				if opts.paragraphBreak && turnText.Len() == 0 {
					emit(StreamEvent{Type: "text_delta", Text: "\n\n"})
				}
				turnText.WriteString(event.Text)
				emit(StreamEvent{Type: "text_delta", Text: event.Text})

			case ai.EventToolCall:
				if event.Tool == nil || opts.withholdTools {
					break
				}
				emit(StreamEvent{
					Type:      "tool_call",
					ToolName:  event.Tool.Name,
					ToolInput: event.Tool.Arguments,
				})

				// Track this tool call for the continuation message
				turn.toolCalls = append(turn.toolCalls, *event.Tool)

				// Execute tool — check extra tools first, then global registry.
				// We tolerate provider name mangling (e.g. Gemini emitting
				// "createItineraryItemsItems" for "create_itinerary_items") via
				// the canonicalized fallback; see tools.canonicalizeToolName.
				var result json.RawMessage
				var execErr error
				toolStarted := time.Now()
				if extra, ok := lookupExtraTool(opts.extraTools, event.Tool.Name); ok {
					result, execErr = extra.Execute(ctx, json.RawMessage(event.Tool.Arguments))
				} else {
					result, execErr = s.tools.Execute(ctx, event.Tool.Name, []byte(event.Tool.Arguments))
				}
				// The ceiling is on the provider; a tool's running time is ours.
				ceilingAt = ceilingAt.Add(time.Since(toolStarted))
				ceiling.Reset(time.Until(ceilingAt))

				var resultStr string
				if execErr != nil {
					slog.Error("tool execution failed",
						"tool", event.Tool.Name,
						"error", execErr.Error(),
					)
					failure, _ := json.Marshal(map[string]string{"error": execErr.Error()})
					resultStr = string(failure)
				} else {
					resultStr = string(result)
				}

				emit(StreamEvent{
					Type:       "tool_result",
					ToolName:   event.Tool.Name,
					ToolResult: resultStr,
				})

				// Collect tool result for the continuation message
				turn.toolResults = append(turn.toolResults, ai.ToolResult{
					ToolCallID: event.Tool.ID,
					Name:       event.Tool.Name,
					Content:    resultStr,
				})

			case ai.EventDone:
				turn.stopReason = event.StopReason
				turn.usage = event.Usage
				return turn, nil

			case ai.EventError:
				if event.Error == nil {
					return turn, errors.New("AI provider error — please try again")
				}
				return turn, event.Error
			}

			// Restarted only now, so that time spent running a tool or
			// writing to a slow client is not taken for the provider's silence.
			quiet.Reset(s.limits.quiet)
		}
	}
}

// impliesItineraryCreation returns true when the text contains confident
// past-tense assertions that itinerary items were persisted. Used to detect
// fabricated tool success: Gemini sometimes claims to have called
// create_itinerary_items without actually doing so (#171, Run 5 R-02/R-11/N-06).
//
// The phrase list is intentionally broad: any future-proof, past-tense, or
// confident claim that the itinerary was updated must be caught. Prefer false
// positives (which harmlessly nudge the AI to actually call the tool) over
// false negatives (which leak "hallucinated success" to the user).
func impliesItineraryCreation(text string) bool {
	return impliesItemsAdded(text) || holdsAny(text, []string{
		// "updated" claims
		"updated your itinerary",
		"updated the itinerary with",

		// Generic "your itinerary now has/includes" assertions
		"your itinerary now has",
		"your itinerary now includes",
		"your itinerary now contains",
		"your trip plan now has",
		"your trip plan now includes",

		// Where the items are now (Run 5 R-02/R-11 phrasings)
		"now in your itinerary",
		"now on your itinerary",
		"officially in your itinerary",
		"officially on your itinerary",
		"officially part of your",
		"properly in your itinerary",
		"locked in for your trip",
		"locked into your itinerary",
		"locked into your trip",
	})
}

var addedNothing = regexp.MustCompile(`(?i)\b(?:added|saved) nothing\b|\bnothing (?:\w+ )?(?:was|were|is|has been) (?:added|saved)\b`)

// impliesItemsAdded is the part of impliesItineraryCreation that says items
// were added, saved or built. The rest says what the itinerary holds or that
// it was updated, which a move or a delete makes true as well.
func impliesItemsAdded(text string) bool {
	return holdsAny(addedNothing.ReplaceAllString(text, ""), []string{
		// Explicit past-tense "added" claims
		"added to your itinerary",
		"added to the itinerary",
		"added them to your itinerary",
		"added those to your itinerary",
		"added these to your itinerary",
		"added it to your itinerary",
		"have been added to your itinerary",
		"have been added to the itinerary",
		"has been added to your itinerary",
		"already been added to your itinerary",
		"now added to your itinerary",

		// "saved" variants
		"saved to your itinerary",
		"saved to the itinerary",
		"saved them to your itinerary",
		"saved those to your itinerary",
		"saved these to your itinerary",
		"saved it to your itinerary",

		"officially added to your",
		"properly added to your",

		// "created" / "built" claims
		"created your itinerary",
		"built your itinerary",
		"built out your itinerary",
		"i've already added",
		"i've put together a",
		"i've added",
		"i've saved",
		"i've added them",
		"i've added these",
		"i've added those",
	})
}

func holdsAny(text string, phrases []string) bool {
	lower := strings.ReplaceAll(strings.ToLower(text), "’", "'")
	return slices.ContainsFunc(phrases, func(phrase string) bool { return strings.Contains(lower, phrase) })
}

// userRequestsItineraryCreation returns true when the user's most recent
// message clearly asks the AI to build, add, or modify itinerary items.
// This is the user-intent half of the fabrication detector — it fires the
// retry whenever the user explicitly asked for itinerary work and the
// response had no create_itinerary_items tool call, regardless of what
// the response text said. Catches the Run 6 "AI describes plan and stops"
// failure mode that the response-text detector misses (R-05 Iceland,
// R-16 Crete, N-06 India, N-07 Japan preamble, N-12 Israel/SA/MM, N-16 Peru).
//
// Phrases are matched case-insensitively as substrings, but a negation
// guard short-circuits "don't add", "stop adding", "forget the X" and
// other cancel/refusal patterns so the retry never forces items the user
// explicitly didn't want (review W1).
func userRequestsItineraryCreation(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)

	// Negation / cancellation guard. If any of these patterns appear at all
	// in the message, the user is steering AWAY from itinerary changes —
	// suppress the trigger entirely. This is conservative (we may miss a
	// genuine "don't worry, build me an itinerary" with both phrases) but
	// the cost of a missed retry is much lower than the cost of forcing
	// items the user explicitly rejected.
	for _, neg := range []string{
		"don't add", "do not add", "dont add",
		"don't build", "do not build",
		"don't create", "do not create",
		"don't make", "do not make",
		"don't put", "do not put",
		"stop adding", "stop building",
		"forget the create_itinerary",
		"forget about the itinerary",
		"cancel the itinerary",
		"not the itinerary", "not my itinerary",
		"without adding",
	} {
		if strings.Contains(lower, neg) {
			return false
		}
	}

	for _, phrase := range []string{
		// Direct tool name mention — strongest signal. Must appear with
		// an action verb to avoid matching error-discussion contexts like
		// "the create_itinerary_items error is weird".
		"call create_itinerary_items",
		"use create_itinerary_items",
		"use the create_itinerary_items",
		"call the create_itinerary_items",
		"invoke create_itinerary_items",

		// "Build me / build out" — require an itinerary-context noun on
		// the right-hand side so we don't catch "build me a packing list".
		"build me an itinerary",
		"build me a day-by-day",
		"build me a day by day",
		"build me a 3-day",
		"build me a 4-day",
		"build me a 5-day",
		"build me a 7-day",
		"build me a 10-day",
		"build me a 14-day",
		"build me a 21-day",
		"build me a complete itinerary",
		"build me a detailed itinerary",
		"build me a full itinerary",
		"build me a plan for",
		"build me a trip",
		"build out a day-by-day",
		"build out my itinerary",
		"build out the itinerary",
		"build my itinerary",
		"build the itinerary",
		"build a day-by-day itinerary",
		"build a day by day itinerary",

		// "Create" — same noun-on-right rule
		"create a day-by-day itinerary",
		"create a day by day itinerary",
		"create me an itinerary",
		"create me a day-by-day",
		"create me a day by day",
		"create my itinerary",
		"create the itinerary",
		"create an itinerary",
		"create a 3-day itinerary",
		"create a 4-day itinerary",
		"create a 5-day itinerary",
		"create a 7-day itinerary",
		"create a 10-day itinerary",
		"create a 14-day itinerary",
		"create a 21-day itinerary",
		"create a 3-day plan",
		"create a 5-day plan",
		"create a 7-day plan",
		"create a 10-day plan",

		// "Give me a [N-day] itinerary / plan"
		"give me a day-by-day",
		"give me a day by day",
		"give me an itinerary",
		"give me a detailed itinerary",
		"give me a complete itinerary",
		"give me a full itinerary",

		// "Plan me / plan a [N] day"
		"plan me a",
		"plan a day-by-day",
		"plan a day by day",
		"plan a 3-day",
		"plan a 5-day",
		"plan a 7-day",
		"plan a 10-day",

		// "Add to my itinerary" / "add X to day Y"
		"add to my itinerary",
		"add to the itinerary",
		"add it to my itinerary",
		"add them to my itinerary",
		"add these to my itinerary",
		"add those to my itinerary",
		"add this to my itinerary",
		"add to day",
		"add a day trip",
		"add a stop",

		// Direct verb + structured-noun patterns
		"day-by-day itinerary",
		"day by day itinerary",
		"day-by-day plan",
		"full itinerary",
		"complete itinerary",
		"detailed itinerary",
		"my itinerary for",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// impliesExpertHandoff returns true when the AI's response text claims
// it will or did hand off to a specialist persona, without actually
// calling suggest_expert. Catches Run 6 R-16/N-07/N-12 cases where the
// AI role-plays the handoff in text but never fires the tool, so the
// frontend never receives the personaSwitch event.
//
// Detection requires BOTH an action phrase ("let me bring in", "I'll
// hand you off", etc.) AND a target token ("expert", "specialist") in
// the same response. This catches "I'll hand you off to our food
// specialist" while rejecting "let me bring in some examples" and
// "I'll connect you with the restaurant" (review W4).
func impliesExpertHandoff(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)

	// Target tokens — at least one of these must appear in the response.
	hasTarget := strings.Contains(lower, "expert") ||
		strings.Contains(lower, "specialist")
	if !hasTarget {
		return false
	}

	// Action phrases — at least one must appear. Each phrase must be a
	// verb construction that semantically means "I am about to delegate
	// to someone else", not a passive observation about an expert.
	for _, action := range []string{
		"let me bring in",
		"i'll bring in",
		"i am going to bring in",
		"i'm going to bring in",

		"let me hand you off",
		"let me hand this off",
		"i'll hand you off",
		"i'll hand this off",
		"handing you off",

		"passing you to",
		"transferring you to",

		"let me connect you with",
		"i'll connect you with",

		"let me pull in",
		"i'll pull in",

		"let me get our",
		"i'll get our",

		"the expert here is",
		"our specialist on",
		"our expert on",
		"our local expert on",
	} {
		if strings.Contains(lower, action) {
			// Extra guard: if the action is a generic "connect you with"
			// or "passing you to", make sure it's connecting them to a
			// PERSON (expert/specialist) and not a thing (restaurant,
			// hotel concierge, support desk). The hasTarget check above
			// ensures expert/specialist appears SOMEWHERE in the message,
			// but for these generic actions we additionally require the
			// target token to follow within ~80 chars.
			if action == "let me connect you with" ||
				action == "i'll connect you with" ||
				action == "passing you to" ||
				action == "transferring you to" {
				idx := strings.Index(lower, action)
				windowEnd := idx + len(action) + 80
				if windowEnd > len(lower) {
					windowEnd = len(lower)
				}
				window := lower[idx:windowEnd]
				if !strings.Contains(window, "expert") && !strings.Contains(window, "specialist") {
					continue
				}
			}
			return true
		}
	}
	return false
}

// mostRecentUserContent returns the text of the most recent message in the
// conversation that came from the user (Role == "user") and is NOT a
// system-injected nudge from a previous fabrication retry. The retry
// nudges have a "(Automated follow-up:" prefix that we explicitly skip so the
// detector keeps reading the real user intent across retries.
func mostRecentUserContent(messages []ai.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != "user" {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(m.Content), "(Automated follow-up:") {
			continue
		}
		// Skip messages that only carry tool results (no human prose).
		if m.Content == "" && len(m.ToolResults) > 0 {
			continue
		}
		said, _, _ := strings.Cut(m.Content, planNoteHead)
		return said
	}
	return ""
}

// lookupExtraTool resolves a per-request tool by name, falling back to a
// canonicalized match so provider-side name mangling (e.g. Gemini returning
// "createItineraryItemsItems" for "create_itinerary_items") still finds the
// right tool.
func lookupExtraTool(extras map[string]tools.Tool, name string) (tools.Tool, bool) {
	if t, ok := extras[name]; ok {
		return t, true
	}
	if len(extras) == 0 {
		return nil, false
	}
	canon := tools.CanonicalToolName(name)
	for registered, t := range extras {
		if tools.CanonicalToolName(registered) == canon {
			return t, true
		}
	}
	return nil, false
}

// replyWith answers a turn with text the model is not asked for (a cached
// reply, a turn out of time before it began): sent, stored and completed as a
// reply from the loop is.
func (s *Service) replyWith(ctx context.Context, text string, userID uuid.UUID, tripID, sessionID string) <-chan StreamEvent {
	outCh := make(chan StreamEvent, 4)
	go func() {
		defer close(outCh)
		defer func() {
			if r := recover(); r != nil {
				slog.Error("fixed reply goroutine panic recovered",
					"panic", fmt.Sprintf("%v", r),
					"session_id", sessionID,
				)
			}
		}()

		emit := func(event StreamEvent) { sendOrDrop(outCh, ctx, event) }
		emit(StreamEvent{Type: "text_delta", Text: text})
		s.completeTurn(ctx, emit, userID, tripID, sessionID, text)
	}()
	return outCh
}

// Personas returns the persona registry for use by handlers.
func (s *Service) Personas() *persona.Registry {
	return s.personas
}

// MoveSessionToTrip retroactively links a selection-mode session (stored under
// "_lobby") to the trip that was created during that conversation. This makes
// the initial conversation visible via ListSessions(tripID) and GetHistory.
func (s *Service) MoveSessionToTrip(ctx context.Context, userID uuid.UUID, sessionID, toTripID string) error {
	return s.chatStore.MoveSessionToTrip(ctx, userID.String(), "_lobby", toTripID, sessionID)
}

func (s *Service) ListSessions(ctx context.Context, userID uuid.UUID, tripID string, limit int) ([]*chatstore.ChatSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.chatStore.ListSessions(ctx, userID.String(), tripID, limit)
}

func (s *Service) GetHistory(ctx context.Context, userID uuid.UUID, tripID, sessionID string, limit int) ([]*chatstore.ChatMessage, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	// If no session ID specified, fetch the latest session for the trip.
	// This also avoids querying the store with an empty session ID, which has
	// undefined behavior.
	if sessionID == "" {
		sessions, err := s.chatStore.ListSessions(ctx, userID.String(), tripID, 1)
		if err != nil {
			return nil, fmt.Errorf("list sessions: %w", err)
		}
		if len(sessions) == 0 {
			// No sessions yet — return empty history
			return nil, nil
		}
		sessionID = sessions[0].ID
	}

	// Verify session exists and belongs to user
	_, err := s.chatStore.GetSession(ctx, userID.String(), tripID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session not found: %w", err)
	}
	all, err := s.chatStore.GetMessages(ctx, userID.String(), tripID, sessionID, limit)
	if err != nil {
		return nil, err
	}
	// Filter out synthetic tool-loop continuation messages: user messages with
	// no text content that exist only to carry tool results back to the AI.
	// These are internal protocol messages and should not appear in chat history.
	filtered := all[:0]
	for _, msg := range all {
		if msg.Role == "user" && msg.Content == "" && len(msg.ToolResults) > 0 {
			continue
		}
		filtered = append(filtered, msg)
	}
	return filtered, nil
}

// buildAttachmentBlocks converts the user's text content and attachments into
// multimodal content blocks suitable for the AI provider.
//
// Images are sent as base64-encoded image blocks (Claude vision / Gemini inlineData).
// Text files and CSVs are inlined as text blocks.
// PDFs are noted by filename (full PDF parsing is not yet implemented).
func buildAttachmentBlocks(textContent string, attachments []Attachment) []ai.ContentBlock {
	blocks := make([]ai.ContentBlock, 0, 1+len(attachments))

	// Lead with the user's text message
	if textContent != "" {
		blocks = append(blocks, ai.ContentBlock{
			Type: "text",
			Text: textContent,
		})
	}

	for _, att := range attachments {
		switch {
		case strings.HasPrefix(att.MediaType, "image/"):
			// Image attachments → vision content blocks
			blocks = append(blocks, ai.ContentBlock{
				Type: "image",
				Source: &ai.ImageSource{
					Type:      "base64",
					MediaType: att.MediaType,
					Data:      base64.StdEncoding.EncodeToString(att.Data),
				},
			})

		case att.MediaType == "text/plain" || att.MediaType == "text/csv":
			// Text/CSV attachments → inline text blocks
			label := "text file"
			if att.MediaType == "text/csv" {
				label = "CSV file"
			}
			blocks = append(blocks, ai.ContentBlock{
				Type: "text",
				Text: fmt.Sprintf("[Attached %s: %s]\n%s", label, att.Filename, string(att.Data)),
			})

		case att.MediaType == "application/pdf":
			// PDF attachments → extract text and inject as context.
			// Falls back to a filename-only note if extraction fails.
			extractedText, err := extractPDFText(att.Data)
			if err != nil || strings.TrimSpace(extractedText) == "" {
				slog.Warn("pdf text extraction failed, falling back to filename note",
					"filename", att.Filename,
					"error", err,
				)
				blocks = append(blocks, ai.ContentBlock{
					Type: "text",
					Text: fmt.Sprintf("[Attached PDF: %s (%d bytes) — the PDF content could not be extracted. Please ask the user to copy and paste the relevant text.]",
						att.Filename, len(att.Data)),
				})
			} else {
				blocks = append(blocks, ai.ContentBlock{
					Type: "text",
					Text: fmt.Sprintf("[Attached PDF: %s]\n%s", att.Filename, extractedText),
				})
			}

		default:
			slog.Warn("unsupported attachment media type in content block builder",
				"media_type", att.MediaType,
				"filename", att.Filename,
			)
		}
	}

	return blocks
}

// maxPDFTextBytes is the maximum number of characters extracted from a PDF
// to avoid overflowing the AI context window.
const maxPDFTextBytes = 10_000

// extractPDFText extracts plain text from a PDF given its raw bytes.
// It uses the ledongthuc/pdf library for pure-Go extraction.
// The returned text is capped at maxPDFTextBytes characters.
func extractPDFText(data []byte) (string, error) {
	r := bytes.NewReader(data)
	reader, err := pdf.NewReader(r, int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("open pdf: %w", err)
	}

	plainTextReader, err := reader.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("get plain text: %w", err)
	}

	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, readErr := plainTextReader.Read(buf)
		if n > 0 {
			remaining := maxPDFTextBytes - sb.Len()
			if remaining <= 0 {
				sb.WriteString("\n[... content truncated to stay within context limit ...]")
				break
			}
			chunk := buf[:n]
			if len(chunk) > remaining {
				chunk = chunk[:remaining]
				sb.Write(chunk)
				sb.WriteString("\n[... content truncated to stay within context limit ...]")
				break
			}
			sb.Write(chunk)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return sb.String(), fmt.Errorf("read pdf text: %w", readErr)
		}
	}

	return sb.String(), nil
}

// stripRetryArtifacts removes self-referential meta-narration that the AI
// sometimes produces after a fabrication retry. These sentences reference the
// retry mechanism or prior turns in a way that confuses the user.
//
// Run 7 N-16 example: "I actually did call create_itinerary_items in my
// previous response — here's a summary of what was saved:"
//
// The approach: scan for sentences containing artifact patterns, remove them,
// and trim leftover whitespace. This is deliberately conservative — only
// removing sentences that explicitly reference prior tool calls or responses.
func stripRetryArtifacts(text string) string {
	if text == "" {
		return text
	}

	lower := strings.ToLower(text)

	// Quick check: skip the expensive splitting if no artifact markers exist.
	hasArtifact := false
	for _, marker := range retryArtifactMarkers {
		if strings.Contains(lower, marker) {
			hasArtifact = true
			break
		}
	}
	if !hasArtifact {
		return text
	}

	// Split into sentences and filter. We use a simple heuristic: split on
	// sentence-ending punctuation followed by a space or newline.
	var cleaned strings.Builder
	remaining := text
	for remaining != "" {
		// Find the next sentence boundary.
		endIdx := -1
		for i := 0; i < len(remaining)-1; i++ {
			if (remaining[i] == '.' || remaining[i] == '!' || remaining[i] == '?') &&
				(remaining[i+1] == ' ' || remaining[i+1] == '\n') {
				endIdx = i + 1
				break
			}
		}

		var sentence string
		if endIdx == -1 {
			sentence = remaining
			remaining = ""
		} else {
			sentence = remaining[:endIdx]
			remaining = remaining[endIdx:]
		}

		sentLower := strings.ToLower(sentence)
		isArtifact := false
		for _, marker := range retryArtifactMarkers {
			if strings.Contains(sentLower, marker) {
				isArtifact = true
				break
			}
		}

		if !isArtifact {
			cleaned.WriteString(sentence)
		}
	}

	result := strings.TrimSpace(cleaned.String())
	if result == "" {
		// If stripping removed everything, return the original to avoid
		// sending an empty response.
		return text
	}
	return result
}

// classifyItineraryIntent uses a cheap LLM call to determine whether the
// user's message implies they want itinerary items created. This is a fallback
// for when the substring-based userRequestsItineraryCreation misses a phrasing.
//
// The classifier runs on the fast model tier with a small token budget to keep
// costs negligible (~$0.001/call). It returns true only when the LLM responds
// with "YES" — any error or ambiguous response defaults to false (no retry).
//
// This was introduced based on Run 7 analysis: the user suggested "you can
// always use a 2nd LLM call with a cheap model" to derive intent when the
// substring matcher fails.
func (s *Service) classifyItineraryIntent(ctx context.Context, userMsg, aiResponse string) bool {
	if userMsg == "" {
		return false
	}

	// Short-circuit: if the user message is very short and clearly not about
	// itinerary creation, skip the LLM call.
	if len(userMsg) < 15 {
		return false
	}

	classifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req := &ai.ChatRequest{
		SystemPrompt: `You are a classification bot. Your ONLY job is to determine whether the user's message is asking for itinerary items to be created, added, or built.

Answer with exactly ONE word: YES or NO.

YES means: the user wants structured itinerary items (days, activities, meals, sightseeing) to be created or added to their trip plan.
NO means: the user is asking a question, making a comment, or discussing something that does NOT require creating itinerary items.

Examples:
"Build me a 10-day itinerary for Italy" → YES
"What's the best time to visit?" → NO
"Add a day trip to Pompeii" → YES
"Tell me about the food in Tokyo" → NO
"Plan my entire 7-day trip" → YES
"How do I get from the airport?" → NO
"What's on Tuesday?" → NO
"Which day is the museum on?" → NO`,
		Messages: []ai.Message{
			{Role: "user", Content: fmt.Sprintf("User message: %s\n\nAI response (no tool call made): %s", userMsg, aiResponse[:min(len(aiResponse), 200)])},
		},
		MaxTokens:   8,
		Temperature: 0,
		ModelTier:   ai.ModelTierFast,
	}

	eventCh, err := s.provider.ChatStream(classifyCtx, req)
	if err != nil {
		slog.Debug("intent classifier failed to start", "error", err)
		return false
	}

	var response strings.Builder
	for event := range eventCh {
		if event.Type == ai.EventTextDelta {
			response.WriteString(event.Text)
		}
		if event.Type == ai.EventError {
			slog.Debug("intent classifier error", "error", event.Error)
			return false
		}
	}

	result := strings.TrimSpace(strings.ToUpper(response.String()))
	isYes := strings.HasPrefix(result, "YES")
	if isYes {
		slog.Info("llm intent classifier: itinerary creation detected",
			"user_msg_preview", userMsg[:min(len(userMsg), 80)],
		)
	}
	return isYes
}

// A shorter repeat is as likely the model's own words ("Done." twice).
const minOverlap = 20

// stripOverlappingPrefix returns newText without a head that repeats the end
// of existing (Gemini re-emitting pre-tool text in continuation turns). The
// repeat has to be followed by a space, a line break or nothing: a match that
// newText carries straight on from ("Day 1" at the head of "Day 10", "for you
// now" before ", and the weather") is the start of a different sentence, and
// cutting it would leave half of one.
func stripOverlappingPrefix(existing, newText string) string {
	overlap := 0
	for i := minOverlap; i <= min(len(existing), len(newText)); i++ {
		if existing[len(existing)-i:] == newText[:i] && breaksAt(newText, i) {
			overlap = i
		}
	}
	return newText[overlap:]
}

func breaksAt(s string, at int) bool {
	next, _ := utf8.DecodeRuneInString(s[at:])
	return at == len(s) || unicode.IsSpace(next)
}

// stripTrailingStutter removes repeated trailing phrases that occur when the
// completeResponse accumulator captures overlapping text from tool loop
// iterations. Example: "...the best temples in Kyoto! the best temples in Kyoto!"
// The approach: split into sentences and check if the trailing sentences
// duplicate an earlier block.
func stripTrailingStutter(text string) string {
	if len(text) < 40 {
		return text
	}
	// Split on sentence boundaries (simple: ". ", "! ", "? " and newlines).
	// Then check if the second half of the sentence list duplicates the first.
	sentences := splitSentences(text)
	if len(sentences) < 2 {
		return text
	}
	// Try to find the longest trailing run of sentences that matches a
	// preceding run of the same length at the same relative position.
	n := len(sentences)
	for dupLen := n / 2; dupLen >= 1; dupLen-- {
		start := n - dupLen
		preceding := sentences[start-dupLen : start]
		trailing := sentences[start:]
		if sentenceSlicesEqual(preceding, trailing) {
			// Keep only up to the start of the duplicate.
			result := strings.TrimSpace(strings.Join(sentences[:start], ""))
			if result != "" {
				return result
			}
		}
	}
	return text
}

// splitSentences splits text into sentence-like chunks, preserving their
// trailing punctuation and whitespace as part of each chunk.
func splitSentences(text string) []string {
	var sentences []string
	remaining := text
	for remaining != "" {
		endIdx := -1
		for i := 0; i < len(remaining)-1; i++ {
			if (remaining[i] == '.' || remaining[i] == '!' || remaining[i] == '?') &&
				(remaining[i+1] == ' ' || remaining[i+1] == '\n') {
				endIdx = i + 2 // include the punctuation and following space
				break
			}
		}
		if endIdx == -1 {
			sentences = append(sentences, remaining)
			break
		}
		sentences = append(sentences, remaining[:endIdx])
		remaining = remaining[endIdx:]
	}
	return sentences
}

// sentenceSlicesEqual compares two sentence slices after trimming whitespace.
func sentenceSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimSpace(a[i]) != strings.TrimSpace(b[i]) {
			return false
		}
	}
	return true
}

// retryArtifactMarkers are phrases that indicate self-referential meta-narration
// from a post-retry response. Sentences containing these are removed.
var retryArtifactMarkers = []string{
	"i actually did call",
	"i did call create_itinerary",
	"in my previous response",
	"in my earlier response",
	"as i mentioned in my previous",
	"as mentioned earlier",
	"i already called",
	"i have already called",
	"i've already called",
	"the tool was already called",
	"the items were already saved in my previous",
	"i called create_itinerary_items",
	"i used create_itinerary_items",
}

// stripTemplatePlaceholders removes {{...}} template-like tokens that the AI
// sometimes hallucinates (e.g. "{{DISCLOSURE_REPLACER_RECOMMEND_BOOKING_STUB}}").
// These are never valid user-facing content; legitimate Markdown never uses
// double-brace syntax. Run 19 N-12 P2.
func stripTemplatePlaceholders(text string) string {
	for {
		start := strings.Index(text, "{{")
		if start == -1 {
			break
		}
		end := strings.Index(text[start:], "}}")
		if end == -1 {
			break
		}
		// Remove the placeholder and any surrounding whitespace collapse
		before := text[:start]
		after := text[start+end+2:]
		// Trim a single leading/trailing space to avoid double-spaces
		if strings.HasSuffix(before, " ") && strings.HasPrefix(after, " ") {
			after = after[1:]
		}
		text = before + after
	}
	// Clean up any trailing whitespace left behind
	return strings.TrimRight(text, " \t")
}
