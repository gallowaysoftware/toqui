package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

func TestHasExplicitModifyIntent(t *testing.T) {
	// These should all match (MODIFY).
	modify := []string{
		"add that to my itinerary",
		"Add this to my plan for tomorrow",
		"please add to my itinerary",
		"actually, add that temple visit to my itinerary for tomorrow morning",
		"put this on my schedule",
		"save this to my plan",
		"remove from my itinerary the museum visit",
		"delete from my plan the lunch",
		"book this for Tuesday",
		"Can you add to the itinerary?",
		"ADD TO MY PLAN please",
		"swap day 2 and day 7",
		"Switch days 3 and 4",
		"move the hike to day 7",
		"Move everything on Day 2 to day 5",
		"push the onsen onto day 6 please",
		"can you reorder day 3 so the museum comes first",
		"rearrange my itinerary so we start in Kyoto",
		"could you move the hike to day 7?",
		"ok, swap day 2 and day 7",
		"What a day. Move the hike to day 7.",
		"is it raining? move the hike to day 7",
		"do the garden first: move the hike to day 7",
	}

	for _, msg := range modify {
		if !hasExplicitModifyIntent(msg) {
			t.Errorf("expected MODIFY for %q, got INFO", msg)
		}
	}

	// These should NOT match (INFO — should fall through to LLM).
	info := []string{
		"what's a good lunch spot?",
		"recommend a restaurant",
		"is the tram worth riding?",
		"what should I do tonight?",
		"suggest something fun",
		"how do I get to the museum?",
		"what's the tipping etiquette?",
		"tell me about the history of this temple",
		"where should I eat?",
		"what's nearby?",
		"what's the address of the temple?",
		"how much does it cost?",
		"what's the best way to move around on day 2?",
		"how do I switch trains at Kyoto station?",
		"we move on to Osaka tomorrow, what should we see there?",
		"is day 3 a good day for the market?",
		"should we swap the ryokan for a hotel?",
		"swap the ryokan for a hotel",
		"should I swap day 2 and day 7?",
		"hey, so should we swap day 2 and day 7?",
		"hey should I swap day 2 and day 7?",
		"\"should I swap day 2 and day 7?\"",
		"'should I swap day 2 and day 7?'",
		"- should I swap day 2 and day 7?",
		"* should I swap day 2 and day 7?",
		"for Thursday, should I move the hike to day 7?",
		"what happens if I swap day 2 and day 7?",
		"what if we move the hike to day 7",
		"would it make sense to move the hike to day 7?",
		"would you move the hike to day 7?",
		"would it help, with the crowds, to move the hike to day 7?",
		"did you move the hike to day 7?",
		"how would I move the hike to day 7?",
		"can I move my flight to day 7?",
		"is it worth it to move the hike to day 7",
		"I wonder if I should move the hike to day 7",
		"Lovely. Should I move the hike to day 7?",
		"don't move the hike to day 7",
		"please don’t swap day 2 and day 7",
		"do not reorder day 3",
		"never mind, no need to move the hike to day 7",
		"I would rather not move the hike to day 7",
		"I want to reorder a coffee, where do I do that?",
		"",
	}

	for _, msg := range info {
		if hasExplicitModifyIntent(msg) {
			t.Errorf("expected INFO for %q, got MODIFY", msg)
		}
	}
}

// verdictProvider answers the gate's classifier with one word and counts how
// often it was asked.
type verdictProvider struct {
	verdict string
	asked   int
	prompt  string
}

func (p *verdictProvider) Name() string { return "verdict" }

func (p *verdictProvider) ChatStream(_ context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	p.asked++
	p.prompt = req.SystemPrompt
	ch := make(chan ai.Event, 1)
	ch <- ai.Event{Type: ai.EventTextDelta, Text: p.verdict}
	close(ch)
	return ch, nil
}

// On an active trip a move is let through on the traveler's own words, and
// held back when they only asked a question.
func TestCompanionGate_LetsARequestedMoveThroughAndHoldsBackAnUnaskedOne(t *testing.T) {
	const args = `{"from_day":2,"to_day":7,"existing":"swap"}`
	for _, tc := range []struct {
		said, verdict string
		asked, moves  int
	}{
		{"swap day 2 and day 7", "INFO", 0, 1},
		{"move the hike to day 7", "INFO", 0, 1},
		{"do the market before the temple instead", "MODIFY", 1, 1},
		{"is day 7 a good day for the hike?", "INFO", 1, 0},
	} {
		plan, provider := &fakePlan{items: kyoto()}, &verdictProvider{verdict: tc.verdict}
		gate := NewCompanionGate(NewMoveItineraryTool(plan, uuid.New(), uuid.New()), provider, func() string { return tc.said })
		out, raw := runPlanTool(t, gate, args)
		if provider.asked != tc.asked || len(plan.calls) != tc.moves {
			t.Errorf("%q: the classifier was asked %d times and the plan changed %d times, want %d and %d", tc.said, provider.asked, len(plan.calls), tc.asked, tc.moves)
		}
		if tc.moves == 0 && (out.MovedCount != nil || !strings.Contains(raw, "not_needed")) {
			t.Errorf("%q: result = %s, want the call held back", tc.said, raw)
		}
		if tc.asked == 1 {
			for _, word := range []string{"move", "swap", "reorder"} {
				if !strings.Contains(provider.prompt, word) {
					t.Errorf("the classifier is not told that to %s is to modify the plan", word)
				}
			}
		}
	}
}

// A refused model went on to other days until one got through, and a verdict
// that came too late read as one that the traveler had only asked.
func TestCompanionGate_OneVerdictForATurn(t *testing.T) {
	plan, provider := &fakePlan{items: kyoto()}, &verdictProvider{verdict: "INFO"}
	verdict := &gateVerdict{}
	for range 3 {
		gate := NewCompanionGate(NewMoveItineraryTool(plan, uuid.New(), uuid.New()), provider, func() string { return "is Friday better for the hike?" })
		gate.verdict = verdict
		runPlanTool(t, gate, `{"from_day":2,"to_day":7,"existing":"swap"}`)
	}
	if provider.asked != 1 || len(plan.calls) != 0 {
		t.Errorf("asked %d times with %d changes, want 1 and 0", provider.asked, len(plan.calls))
	}
}

func TestCompanionGate_NoVerdictIsNotAQuestion(t *testing.T) {
	plan, provider := &fakePlan{items: kyoto()}, &verdictProvider{}
	gate := NewCompanionGate(NewMoveItineraryTool(plan, uuid.New(), uuid.New()), provider, func() string { return "the hike on Friday instead" })
	_, raw := runPlanTool(t, gate, `{"from_day":2,"to_day":7,"existing":"swap"}`)
	if len(plan.calls) != 0 || !strings.Contains(raw, "not_checked") || strings.Contains(raw, "informational") {
		t.Errorf("result = %s with %d changes", raw, len(plan.calls))
	}
}
