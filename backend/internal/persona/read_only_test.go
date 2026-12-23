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
		"toqui/":           "ccd3ede984cae81f201fa8fa2af757298728a8a6b0f0af2b5c5e9e45e710734a",
		"toqui/selection":  "e3755fd3f19a17f6d3d14c1697bad9d4258ab000eea5fd06dba996b74ea419a9",
		"toqui/planning":   "14ce0d064cc477538d78bc0b7bbb7423497391636e0c32e872a9d48bade773d3",
		"toqui/companion":  "0dac1fa2dc7e49c5efd5000949a8b2c928e2cd09e32a19843fbdd5e0081fbc0d",
		"expert/":          "35d1215334ab07a36deb982c74637dada42216f9df6490d36571e3650e595183",
		"expert/selection": "89e52ef8677aba056a1af96784dfc3f135cbefc586261648c51e952b542215e0",
		"expert/planning":  "dcb89dbafbdd4f37e21a84dd3960aa8f0f332eef3d54ae36f15d6e93e00058ab",
		"expert/companion": "2178f9d27ee87d5d1c6320eb885f8913058b8f3bdb43e1ae8b350770d75438d7",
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
			for _, tool := range []string{"create_itinerary_items", "delete_itinerary_items", "reorder_itinerary_items", "update_trip"} {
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
