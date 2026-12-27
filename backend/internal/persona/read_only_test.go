package persona

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func toquiAndExpert(t *testing.T) map[string]*Persona {
	t.Helper()
	r := NewRegistry(NewComposer(nil))
	expert, err := r.Resolve(context.Background(), "IT", []string{"food", "history"})
	if err != nil || expert.ID == "toqui" {
		t.Fatalf("resolve expert: %v (%v)", expert, err)
	}
	return map[string]*Persona{"toqui": r.Default(), "expert": expert}
}

// The prompts an owner or editor gets were tuned against the model, so a
// change to one has to be meant: it comes with a new hash here.
func TestSystemPrompt_ForOwnersAndEditorsIsPinned(t *testing.T) {
	want := map[string]string{
		"toqui/":           "51443cdcf896c7a807f820526fa5186e19a8e89b53c0a8ee99e15a6346ae5d17",
		"toqui/selection":  "5648503dfe68934f1e59a7478e04854d8e7f3a88b262d85cd59a853deca0cfc3",
		"toqui/planning":   "046bd8b81595b7645142c13c13b28089ba4b15803836f4759dd37a2047ed07f6",
		"toqui/companion":  "6f7cec21b666b7f8c22f08b860ef3c24187862e60f34bf72e7879a695d83f77e",
		"expert/":          "5d5385c0ad1fb48b3df96337a14cf488af95a480e44ee50bcd42077d8716837f",
		"expert/selection": "0dd8671255d595812504b44b74f15a5b7e11105ccfab16511b245373a8d2a7d0",
		"expert/planning":  "ea7c5baafce5d571c908532f26d9513239e865e0dbe7b5547c83d28776e336af",
		"expert/companion": "c3c1ad10ee07cb2cfb0279bec53c2a29f5387c3eeb2827036b47f1df4d0f24d3",
	}
	for name, p := range toquiAndExpert(t) {
		for _, mode := range []string{"", "selection", "planning", "companion"} {
			key := name + "/" + mode
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(p.SystemPrompt(mode, false)))); got != want[key] {
				t.Errorf("%s: the prompt changed (sha256 %s, pinned %s)", key, got, want[key])
			}
		}
	}
}

func TestSystemPrompt_ForAViewerNamesNoToolThatChangesTheTrip(t *testing.T) {
	for name, p := range toquiAndExpert(t) {
		for _, mode := range []string{"planning", "companion"} {
			got := p.SystemPrompt(mode, true)
			for _, tool := range []string{"create_itinerary_items", "delete_itinerary_items", "move_itinerary_items", "update_trip"} {
				if strings.Contains(got, tool) {
					t.Errorf("%s/%s: a viewer's prompt names %s", name, mode, tool)
				}
			}
			for _, kept := range []string{"suggest_expert", "there is NO booking tool"} {
				if mode == "planning" && !strings.Contains(got, kept) {
					t.Errorf("%s/%s: a viewer's prompt lost %q", name, mode, kept)
				}
			}
		}
	}
}

func TestSystemPrompt_ForAViewerNumbersItsRulesWithoutGaps(t *testing.T) {
	got := toquiAndExpert(t)["toqui"].SystemPrompt("planning", true)
	_, rules, _ := strings.Cut(got, "TOOL USAGE — READ THIS EVERY TURN:")
	rules, _, _ = strings.Cut(rules, "\n\n")
	lines := strings.Split(strings.TrimPrefix(rules, "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("a viewer's tool rules: %q", rules)
	}
	for i, line := range lines {
		if !strings.HasPrefix(line, fmt.Sprintf("%d. ", i+1)) {
			t.Errorf("rule %d starts %q", i+1, line[:min(len(line), 12)])
		}
	}
}
