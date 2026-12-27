package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
)

// CompanionGate wraps a tool that changes the plan and only allows execution
// when the user's most recent message explicitly requests a change to the
// itinerary.
//
// This prevents the Run 5 / Run 8 regression where Gemini interprets
// "recommend a lunch spot" as "add a lunch spot to the itinerary".
//
// The gate uses a fast-tier LLM classifier to determine intent. This
// handles all languages and natural phrasings that substring matching
// would miss. Cost is ~$0.001 per check on the fast model tier.
//
// When the gate blocks a call, it returns a success-shaped JSON response
// (no "error" key) telling the AI the tool is not needed for this query.
// This prevents retry loops.
//
// The gate is fail-closed: on classifier error or timeout, the tool call
// is blocked rather than allowed. This protects the user's itinerary from
// unwanted modifications (Run 19 N-13 regression).
type CompanionGate struct {
	inner          tools.Tool
	provider       ai.Provider
	lastUserMsg    func() string // returns the most recent user message
	toolNameForLog string
	verdict        *gateVerdict
}

// gateVerdict is what the classifier said of the message, shared by the gates
// of one turn. Asked again for every call, a model that was refused went on to
// other days until one got through.
type gateVerdict struct {
	mu    sync.Mutex
	asked bool
	said  intent
}

type intent int

const (
	intentUnknown intent = iota
	intentModify
	intentInfo
)

// of asks the classifier once, also where no answer came: every call of the turn
// would wait as long.
func (v *gateVerdict) of(ask func() intent) intent {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.asked {
		v.asked, v.said = true, ask()
	}
	return v.said
}

// gateTimeout is longer than an answer takes when the model is busy with other
// requests. The traveler waits either way: at 3 seconds a plain "move the ramen
// to Friday" was turned down as a question.
const gateTimeout = 12 * time.Second

// NewCompanionGate wraps the given tool with an LLM-based intent gate.
// The provider is used for the fast-tier classification call.
// The lastUserMsg function should return the user's most recent message
// content (typically from the SendMessage request).
func NewCompanionGate(inner tools.Tool, provider ai.Provider, lastUserMsg func() string) *CompanionGate {
	return &CompanionGate{
		inner:          inner,
		provider:       provider,
		lastUserMsg:    lastUserMsg,
		toolNameForLog: inner.Definition().Name,
		verdict:        &gateVerdict{},
	}
}

func (g *CompanionGate) Definition() ai.ToolDefinition {
	return g.inner.Definition()
}

func (g *CompanionGate) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	userMsg := ""
	if g.lastUserMsg != nil {
		userMsg = g.lastUserMsg()
	}

	// Fast path: deterministic keyword check for obvious MODIFY phrases.
	// This short-circuits the LLM classifier for explicit requests like
	// "add that to my itinerary" which the classifier sometimes misses
	// (Run 21/22 N-01 P1). The LLM is still used for ambiguous cases.
	if hasExplicitModifyIntent(userMsg) {
		slog.Debug("companion gate: keyword pre-check matched MODIFY",
			"tool", g.toolNameForLog,
			"user_msg_preview", userMsg[:min(len(userMsg), 80)],
		)
		return g.inner.Execute(ctx, args)
	}

	switch g.verdict.of(func() intent { return g.classifyItineraryIntent(ctx, userMsg) }) {
	case intentUnknown:
		slog.Warn("companion gate: no verdict, blocked tool call", "tool", g.toolNameForLog)
		return json.Marshal(map[string]any{
			"status":  "not_checked",
			"message": "NOTHING WAS CHANGED: it could not be checked whether the traveler asked for this change." + chat.ForThisTurn + "do not call this tool again. Tell them that it did not work just now, and to ask again.",
		})
	case intentInfo:
		slog.Info("companion gate: blocked tool call on info query",
			"tool", g.toolNameForLog,
			"user_msg_preview", userMsg[:min(len(userMsg), 80)],
		)
		return json.Marshal(map[string]any{
			"status":  "not_needed",
			"message": "The user's message is an informational query, not a request to modify the itinerary. Answer the question directly in your response text instead. Do NOT call this tool again for this message, with these or other values.",
		})
	}

	return g.inner.Execute(ctx, args)
}

// explicitModifyPhrases are substrings that unambiguously indicate the user
// wants to MODIFY their itinerary. These bypass the LLM classifier to avoid
// false negatives on clear requests like "add that to my itinerary."
//
// Only include phrases that are NEVER used in info queries. "recommend" and
// "suggest" are deliberately excluded since "recommend something to add"
// could be INFO.
var explicitModifyPhrases = []string{
	"add to my itinerary",
	"add to my plan",
	"add to the itinerary",
	"add to the plan",
	"add that to my",
	"add this to my",
	"add it to my",
	"put on my itinerary",
	"put on my plan",
	"put this on my",
	"put that on my",
	"save to my itinerary",
	"save to my plan",
	"save this to my",
	"save that to my",
	"schedule this for",
	"schedule that for",
	"remove from my itinerary",
	"remove from my plan",
	"remove from the itinerary",
	"delete from my itinerary",
	"delete from my plan",
	"take off my itinerary",
	"drop from my plan",
	"add to my schedule",
	"book this for",
}

// modifyTargetWords are words that indicate the user is referring to their
// itinerary/plan as the target of an action.
var modifyTargetWords = []string{
	"itinerary", "plan", "schedule", "planner",
}

// modifyActionWords are verbs that indicate a modification intent.
var modifyActionWords = []string{
	"add", "put", "save", "schedule", "remove", "delete", "drop", "take off", "book",
}

// rearrangeRequests match a request to move things about on the plan that
// never says "plan": "swap day 2 and day 7", "move the hike to day 7",
// "reorder day 3". A bare "move" is not enough: "the best way to move around
// on day 2" asks for nothing to be changed.
var rearrangeRequests = []*regexp.Regexp{
	regexp.MustCompile(`\b(swap|switch|flip|trade)\s+(the\s+)?days?\s*\d`),
	regexp.MustCompile(`\b(move|reschedule|push|shift)\b.*\b(to|onto)\s+day\s*\d`),
	regexp.MustCompile(`\b(reorder|rearrange)\b.*\b(itinerary|plan|schedule|day)\b`),
}

// questionOpening matches words that open a question, after the small words
// people start with. "Can you swap" is a request in the form of one, and does
// not match.
var questionOpening = regexp.MustCompile(`^(?:(?:hey|hi|hello|ok|okay|so|hmm+|um+|well|and|but|also|wait|actually|sorry|please)\b\W*)*` +
	`(?:(?:should|shall|would|what|whats|how|why|when|where|which|who|if|is|are|am|was|were|does|did|has|have|had|may|might|wondering|i\s+wonder|i'm\s+wondering|do\s+(?:i|we|you|they))\b|` +
	`(?:can|could|will)\s+(?:[^y\s]|y[^o\s]))`)

var negation = regexp.MustCompile(`\b(?:\w+n't|dont|not|never|no|without|cancel|undo|stop|forget|nevermind)\b`)

// asksToRearrange reports whether lower plainly asks for things to be moved
// about. A sentence or clause that opens as a question asks about the move, and
// a message with a negation in it may be refusing one: both are left to the
// classifier.
func asksToRearrange(lower string) bool {
	lower = strings.ReplaceAll(lower, "’", "'")
	if negation.MatchString(lower) {
		return false
	}
	for _, request := range rearrangeRequests {
		at := request.FindStringIndex(lower)
		if at == nil {
			continue
		}
		opensAsQuestion := func(marks string) bool {
			start := strings.LastIndexAny(lower[:at[0]], marks) + 1
			return questionOpening.MatchString(strings.TrimLeft(lower[start:], " \t\"'*-"))
		}
		if !opensAsQuestion(".!?\n") && !opensAsQuestion(".!?\n,;:") {
			return true
		}
	}
	return false
}

// hasExplicitModifyIntent checks if the user message contains an
// unambiguous request to modify the itinerary. Uses two strategies:
// 1. Exact phrase matching for common patterns
// 2. Action+target co-occurrence (e.g., "add" + "itinerary" in same message)
//
// This short-circuits the LLM classifier for obvious MODIFY requests,
// avoiding false negatives like "add that temple visit to my itinerary"
// which the classifier sometimes misclassifies as INFO.
func hasExplicitModifyIntent(msg string) bool {
	lower := strings.ToLower(msg)

	// Strategy 1: exact phrase match.
	for _, phrase := range explicitModifyPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}

	// Strategy 2: action + target co-occurrence.
	// If the message contains both an action word (add, remove, save, etc.)
	// AND a target word (itinerary, plan, schedule), it's a MODIFY.
	hasAction := false
	for _, action := range modifyActionWords {
		if strings.Contains(lower, action) {
			hasAction = true
			break
		}
	}
	if hasAction {
		for _, target := range modifyTargetWords {
			if strings.Contains(lower, target) {
				return true
			}
		}
	}

	return asksToRearrange(lower)
}

// classifyItineraryIntent uses a fast-tier LLM call to determine whether
// the user's message is an explicit request to modify the itinerary
// (add, remove, save, move or change items) vs an informational query (recommend, suggest,
// what should I do). This works across all languages.
//
// It is unknown on any error (timeout, provider failure), and the call is
// blocked (fail-closed).
func (g *CompanionGate) classifyItineraryIntent(ctx context.Context, userMsg string) intent {
	if userMsg == "" {
		return intentInfo
	}
	if before := chat.Answered(ctx); before != "" {
		userMsg = fmt.Sprintf("The assistant had said:\n%s\n\nThe user's message to classify:\n%s", lastRunes(before, 600), userMsg)
	}

	classifyCtx, cancel := context.WithTimeout(ctx, gateTimeout)
	defer cancel()

	req := &ai.ChatRequest{
		SystemPrompt: `You are a strict binary classifier. Determine if the user EXPLICITLY asks to MODIFY their travel itinerary (add, remove, save, schedule, delete, move, swap or reorder specific items or days, or change the time, name, place or another detail of an item) or if they want INFORMATION (recommendations, suggestions, questions, opinions, directions, tips, etiquette).

Answer with exactly one word: MODIFY or INFO.

CRITICAL: The user must use EXPLICIT words like "add to my plan/itinerary", "save this", "put this on my schedule", "remove from my itinerary", "move it to Friday", "swap those two days", "change dinner to 8pm", "book this". If the user asks "what should I do", "recommend something", "what's good around here", or "suggest something" — that is ALWAYS INFO, even if they sound enthusiastic. Asking for a recommendation is NOT the same as asking to modify the itinerary.

When in doubt, answer INFO. It is much worse to modify someone's itinerary without permission than to miss a modification request.

MODIFY examples (user explicitly asks to change their plan):
- "add that to my plan" → MODIFY
- "save this for tomorrow" → MODIFY
- "put the temple visit on day 2" → MODIFY
- "remove the museum from my itinerary" → MODIFY
- "move the hike to the last day" → MODIFY
- "swap Tuesday and Thursday" → MODIFY
- "can you move the hike to the last day" → MODIFY
- "schedule this restaurant for dinner" → MODIFY
- "the tea ceremony is at 3pm, not 2" → MODIFY
- "make dinner 8pm" → MODIFY
- "rename the hike to Kurama walk" → MODIFY
- "ajoute ça à mon planning" → MODIFY
- "これを旅程に追加して" → MODIFY
- "actually no, Friday", after the assistant said it added or moved something → MODIFY
- "yes please", after the assistant offered to change the plan → MODIFY

INFO examples (user asks for information, opinions, or recommendations):
- "recommend a good restaurant" → INFO
- "what's a good lunch spot around here?" → INFO
- "what should I do tonight?" → INFO
- "is the tram worth riding?" → INFO
- "should we swap Tuesday and Thursday?" → INFO
- "what if we moved the hike to Friday?" → INFO
- "don't move the hike" → INFO
- "how do I get to the museum?" → INFO
- "what time is the tea ceremony?" → INFO
- "is 8pm too late for dinner?" → INFO
- "recommend something fun" → INFO
- "what's the tipping etiquette?" → INFO
- "what are the best things to see?" → INFO
- "where should I eat?" → INFO
- "suggest something for this evening" → INFO
- "what's nearby?" → INFO
- "quelle est la météo?" → INFO`,
		Messages: []ai.Message{
			{Role: "user", Content: userMsg},
		},
		MaxTokens:   4,
		Temperature: 0,
		ModelTier:   ai.ModelTierFast,
	}

	eventCh, err := g.provider.ChatStream(classifyCtx, req)
	if err != nil {
		slog.Debug("companion gate classifier failed, blocking tool call", "error", err)
		return intentUnknown
	}

	var response strings.Builder
	for event := range eventCh {
		if event.Type == ai.EventTextDelta {
			response.WriteString(event.Text)
		}
		if event.Type == ai.EventError {
			slog.Debug("companion gate classifier error, blocking tool call", "error", event.Error)
			return intentUnknown
		}
	}

	result := strings.TrimSpace(strings.ToUpper(response.String()))
	slog.Debug("companion gate classifier result", "result", result)
	switch {
	case strings.HasPrefix(result, "MODIFY"):
		return intentModify
	case result == "":
		return intentUnknown
	}
	return intentInfo
}

// lastRunes is the end of s, where a reply makes its offer.
func lastRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "..." + string(r[len(r)-n:])
	}
	return s
}
