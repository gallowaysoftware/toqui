package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
)

// planQuestionGate stands in front of the plan tools in a turn whose message
// reads as a question or asks for ideas only (chat.HoldFor). That is a guess:
// "great! and what's on day 6?" accepts an offer as well. So the first call is held, not
// refused: it changes nothing, and the model is asked whether it is wanted.
type planQuestionGate struct {
	inner          tools.Tool
	why            chat.Hold
	hold           *questionHold
	tripSvc        planEditor
	tripID, userID uuid.UUID
}

// questionHold is shared by the gates of one turn.
type questionHold struct {
	mu   sync.Mutex
	used bool
	call int
}

// holds reports whether a plan call is to be held: the turn's first, and those
// the model sent in the same breath, before it could read that answer.
func (h *questionHold) holds(modelCall int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.used {
		h.used, h.call = true, modelCall
	}
	return h.call == modelCall
}

func (g *planQuestionGate) Definition() ai.ToolDefinition {
	return g.inner.Definition()
}

func (g *planQuestionGate) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if !g.hold.holds(chat.ModelCall(ctx)) {
		return g.inner.Execute(ctx, args)
	}
	items, err := g.tripSvc.GetItineraryForOwnerOrEditor(ctx, g.userID, g.tripID)
	if err != nil {
		slog.Warn("plan question gate: failed to load itinerary", "error", err, "trip_id", g.tripID)
		return planResultJSON(planEditProblem(err, "CHANGED"))
	}
	message := chat.HeldMessage + " People often ask for a change in the form of a question (\"is it possible to...\", \"can we...\", \"do you mind...\"). If the traveler asked for this change that way, or agreed to it, make the same call again now and it will be done; do not ask them to confirm. Only if they wanted information, answer without changing anything, going by plan_now, which is the whole plan as it is stored now."
	if g.why == chat.HoldIdeas {
		message = chat.HeldIdeasMessage + " If it does ask for this change, make the same call again now and it will be done. Otherwise give them the ideas in your reply and change nothing, going by plan_now, which is the whole plan as it is stored now; they can say which ones to add."
	}
	slog.Info("plan change held", "ideas_only", g.why == chat.HoldIdeas, "tool", g.inner.Definition().Name, "trip_id", g.tripID)
	return planResultJSON(map[string]any{
		"status":   chat.HeldStatus,
		"plan_now": planAsItIs(ctx, g.tripSvc, g.userID, g.tripID, items),
		"message":  message + " Do NOT say this change was made unless you make the call again.",
	})
}
