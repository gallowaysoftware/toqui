package chat

import (
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

func TestImpliesItineraryCreation(t *testing.T) {
	positive := []string{
		// Original Run 4 fabrication phrases
		"All those activities have been added to your itinerary!",
		"I've added those to your itinerary for you.",
		"I've already added the items to your itinerary.",
		"Here are three essential stops added to your itinerary.",
		"Great choices! I've put together a 10-day itinerary, all saved to your itinerary.",
		"Those have been added to the itinerary.",
		"I've saved those to your itinerary.",
		"I've created your itinerary with 14 items.",
		"already been added to your itinerary",

		// Run 5 R-02 / R-11 phrases that slipped past the original list
		"Let's get these fantastic plans officially in your itinerary.",
		"These are now officially added to your trip plan.",
		"Now properly added to your trip plan.",
		"These items are now locked in for your trip.",
		"Everything is locked into your itinerary.",
		"Your 10-day plan is now locked into your trip.",
		"Your itinerary now has all the food stops we discussed.",
		"Your itinerary now includes the Pompeii day trip.",
		"I've built out your itinerary for you.",
		"I've updated your itinerary with the wine tasting.",
		"I’ve added the wine tasting.",
	}
	negative := []string{
		"Here are some items you could add to your itinerary.",
		"Let me build out a 10-day plan for you.",
		"I recommend visiting the Colosseum — shall I add it to your itinerary?",
		"Your itinerary is looking great.",
		"Would you like me to add these to your itinerary?",
		// False-positive guards — these mention "locked in" but not "to
		// your itinerary/trip", so fabrication detection must NOT fire.
		"I've locked in your dinner reservation at Osteria.",
		"Your flight is locked in, no changes needed.",
		"",
	}

	for _, text := range positive {
		if !impliesItineraryCreation(text) {
			t.Errorf("expected true for: %q", text)
		}
	}
	for _, text := range negative {
		if impliesItineraryCreation(text) {
			t.Errorf("expected false for: %q", text)
		}
	}
}

// TestUserRequestsItineraryCreation locks in the user-intent fabrication
// detector. The Run 6 retrospective showed that the response-text-based
// detector misses the broader "AI describes a plan and stops" failure
// mode (R-05, R-16, N-06, N-07, N-12, N-16). This test pins the user
// utterances we expect to fire the retry.
func TestUserRequestsItineraryCreation(t *testing.T) {
	positive := []string{
		// Direct tool name mentions (must be alongside an action verb)
		"Please call create_itinerary_items with the following items",
		"Use create_itinerary_items to add these",

		// Verb + structured noun
		"Build me a 10-day itinerary for Italy",
		"Build me an itinerary covering all the cities",
		"Build out my itinerary please",
		"Build out the itinerary for my Cusco days",
		"Build a day-by-day itinerary",
		"Create a 7-day itinerary for Iceland",
		"Create my itinerary now",
		"Give me a day-by-day itinerary for Peru",
		"Give me a complete itinerary",
		"Give me a detailed itinerary",
		"Plan me a 14-day trip",
		"Plan a 5-day Tokyo schedule",
		"Plan a day-by-day food trip",

		// Add patterns
		"Add to my itinerary the Pompeii day trip",
		"Add it to my itinerary please",
		"Add these to my itinerary",
		"Add to day 3 the Sacred Valley tour",
		"Add a day trip to Hakone",

		// Structured noun phrases
		"I want a day-by-day itinerary",
		"Give me the full itinerary",
		"What does my detailed itinerary look like",
	}
	negative := []string{
		// Questions about existing trips
		"What's the weather in Lisbon today?",
		"Where should I eat near Khao San Road?",
		"How do I get from Delhi to Agra?",
		"Tell me about visiting Knossos",

		// Discussion that could be part of planning but doesn't ask for items
		"I like the sound of Pompeii — what else is nearby?",
		"That sounds great",
		"Thanks for the recommendation",

		// Negation guards (review W1)
		"Don't add to my itinerary — just tell me about it",
		"Don't add it to my itinerary",
		"Do not build the itinerary yet",
		"Stop adding things to my itinerary",
		"Forget the create_itinerary_items call, just explain it to me",
		"Cancel the itinerary I was building",

		// Non-itinerary "build me" contexts (review W1)
		"Could you build me a packing list?",
		"Build me a budget breakdown for the trip",
		"Build me a list of vocab words to learn",

		// Error/discussion contexts
		"The create_itinerary_items error is weird, can you check it?",

		"",
	}

	for _, text := range positive {
		if !userRequestsItineraryCreation(text) {
			t.Errorf("expected userRequestsItineraryCreation(%q) = true", text)
		}
	}
	for _, text := range negative {
		if userRequestsItineraryCreation(text) {
			t.Errorf("expected userRequestsItineraryCreation(%q) = false", text)
		}
	}
}

// TestImpliesExpertHandoff documents the new suggest_expert fabrication
// detector added in Run 7. R-16 / N-07 / N-12 in Run 6 all hit the
// pattern where the AI says "let me bring in a specialist" without
// actually firing suggest_expert.
func TestImpliesExpertHandoff(t *testing.T) {
	positive := []string{
		"Let me bring in a specialist for this",
		"Let me bring in our local expert",
		"I'll bring in our specialist on craft beer",
		"I'll hand you off to our food specialist",
		"I'll hand this off to our specialist",
		"I'm going to bring in a specialist",
		"I'll connect you with our specialist",
		"Let me connect you with our expert",
		"The expert here is Maria — let me grab her",
		"Our specialist on Mexican cuisine can take this",
		"Handing you off to our expert",
	}
	negative := []string{
		// Self-identification, not a handoff
		"I'm an expert in this area myself",
		"You should consult a local expert when you arrive",
		// Innocuous "bring in" / "connect" usage (review W4)
		"Let me bring in some examples",
		"I'll bring in my suitcase",
		"I'll connect you with the restaurant directly",
		"I'll connect you with the hotel concierge",
		"That bridge was built in 1850",
		"",
	}
	for _, text := range positive {
		if !impliesExpertHandoff(text) {
			t.Errorf("expected impliesExpertHandoff(%q) = true", text)
		}
	}
	for _, text := range negative {
		if impliesExpertHandoff(text) {
			t.Errorf("expected impliesExpertHandoff(%q) = false", text)
		}
	}
}

// TestMostRecentUserContent verifies the helper skips system-injected
// nudges (which would otherwise hide the user's real intent across
// fabrication retries) and falls through to the genuine user message.
func TestMostRecentUserContent(t *testing.T) {
	cases := []struct {
		name     string
		messages []ai.Message
		want     string
	}{
		{
			name:     "empty",
			messages: nil,
			want:     "",
		},
		{
			name: "single user message",
			messages: []ai.Message{
				{Role: "user", Content: "build me an itinerary for Peru"},
			},
			want: "build me an itinerary for Peru",
		},
		{
			name: "skips system-note retry nudges",
			messages: []ai.Message{
				{Role: "user", Content: "build me an itinerary for Peru"},
				{Role: "assistant", Content: "Here's a plan..."},
				{Role: "user", Content: "(Automated follow-up: your last turn produced no output. Please answer my previous message.)"},
			},
			want: "build me an itinerary for Peru",
		},
		{
			name: "skips tool-result-only user messages",
			messages: []ai.Message{
				{Role: "user", Content: "what should I add to day 3"},
				{Role: "assistant", Content: "Let me check"},
				{Role: "user", ToolResults: []ai.ToolResult{{ToolCallID: "x", Name: "web_search", Content: "{}"}}},
			},
			want: "what should I add to day 3",
		},
		{
			name: "returns most recent real user message",
			messages: []ai.Message{
				{Role: "user", Content: "first message"},
				{Role: "assistant", Content: "ok"},
				{Role: "user", Content: "second message"},
			},
			want: "second message",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mostRecentUserContent(c.messages); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestStripRetryArtifacts(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no artifacts — unchanged",
			input: "Here's your 10-day Italy itinerary! Day 1 starts in Rome.",
			want:  "Here's your 10-day Italy itinerary! Day 1 starts in Rome.",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "strips 'I actually did call' sentence",
			input: "I actually did call create_itinerary_items in my previous response. Here's your plan for Peru!",
			want:  "Here's your plan for Peru!",
		},
		{
			name:  "strips 'in my previous response' sentence",
			input: "Great itinerary! In my previous response, I already saved these items. Let me know if you want changes.",
			want:  "Great itinerary! Let me know if you want changes.",
		},
		{
			name:  "strips multiple artifact sentences",
			input: "I called create_itinerary_items with all the items. As mentioned earlier, everything is saved. Here are your highlights.",
			want:  "Here are your highlights.",
		},
		{
			name:  "preserves normal text with 'call' in it",
			input: "Call the restaurant to make a reservation. The number is on their website.",
			want:  "Call the restaurant to make a reservation. The number is on their website.",
		},
		{
			name:  "all-artifact text returns original",
			input: "I actually did call create_itinerary_items in my previous response.",
			want:  "I actually did call create_itinerary_items in my previous response.",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripRetryArtifacts(c.input)
			if got != c.want {
				t.Errorf("stripRetryArtifacts(%q)\n  got:  %q\n  want: %q", c.input, got, c.want)
			}
		})
	}
}

func TestStripTrailingStutter(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no stutter",
			input: "Here are the best temples in Kyoto for your visit.",
			want:  "Here are the best temples in Kyoto for your visit.",
		},
		{
			name:  "exact trailing duplicate",
			input: "Here are the best temples in Kyoto! Here are the best temples in Kyoto!",
			want:  "Here are the best temples in Kyoto!",
		},
		{
			name:  "short text unchanged",
			input: "Hello world",
			want:  "Hello world",
		},
		{
			name:  "empty text",
			input: "",
			want:  "",
		},
		{
			name:  "long text no stutter",
			input: "Day 1: Visit Fushimi Inari. Day 2: Explore Arashiyama. Day 3: See Kinkaku-ji.",
			want:  "Day 1: Visit Fushimi Inari. Day 2: Explore Arashiyama. Day 3: See Kinkaku-ji.",
		},
		{
			name:  "multi-sentence block stutter",
			input: "Visit Fushimi Inari. Explore Arashiyama. See Kinkaku-ji. Visit Fushimi Inari. Explore Arashiyama. See Kinkaku-ji.",
			want:  "Visit Fushimi Inari. Explore Arashiyama. See Kinkaku-ji.",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripTrailingStutter(c.input)
			if got != c.want {
				t.Errorf("stripTrailingStutter(%q)\n  got:  %q\n  want: %q", c.input, got, c.want)
			}
		})
	}
}

func TestStripTemplatePlaceholders(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no placeholders",
			input: "Here are the best temples in Kyoto for your visit.",
			want:  "Here are the best temples in Kyoto for your visit.",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "disclosure placeholder at end",
			input: "Great trip! {{DISCLOSURE_REPLACER_RECOMMEND_BOOKING_STUB}}",
			want:  "Great trip!",
		},
		{
			name:  "disclosure placeholder inline",
			input: "Check this link {{DISCLOSURE_REPLACER_RECOMMEND_BOOKING_STUB}} for more info.",
			want:  "Check this link for more info.",
		},
		{
			name:  "multiple placeholders",
			input: "Hello {{FOO}} world {{BAR}} end",
			want:  "Hello world end",
		},
		{
			name:  "unmatched opening braces",
			input: "Hello {{ world",
			want:  "Hello {{ world",
		},
		{
			name:  "placeholder only",
			input: "{{PLACEHOLDER}}",
			want:  "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripTemplatePlaceholders(c.input)
			if got != c.want {
				t.Errorf("stripTemplatePlaceholders(%q)\n  got:  %q\n  want: %q", c.input, got, c.want)
			}
		})
	}
}

func TestEstimateCostUSD(t *testing.T) {
	cases := []struct {
		name         string
		provider     string
		tier         ai.ModelTier
		inputTokens  int
		outputTokens int
		wantMin      float64
		wantMax      float64
	}{
		{
			name:         "claude fast tier",
			provider:     "claude",
			tier:         ai.ModelTierFast,
			inputTokens:  1000,
			outputTokens: 500,
			wantMin:      0.001,
			wantMax:      0.01,
		},
		{
			name:         "claude smart tier",
			provider:     "claude",
			tier:         ai.ModelTierSmart,
			inputTokens:  1000,
			outputTokens: 500,
			wantMin:      0.005,
			wantMax:      0.02,
		},
		{
			name:         "gemini fast tier",
			provider:     "gemini",
			tier:         ai.ModelTierFast,
			inputTokens:  1000,
			outputTokens: 500,
			wantMin:      0.0001,
			wantMax:      0.005,
		},
		{
			name:         "gemini best tier",
			provider:     "gemini",
			tier:         ai.ModelTierBest,
			inputTokens:  10000,
			outputTokens: 5000,
			wantMin:      0.05,
			wantMax:      0.15,
		},
		{
			name:         "unknown provider returns zero",
			provider:     "unknown",
			tier:         ai.ModelTierSmart,
			inputTokens:  1000,
			outputTokens: 500,
			wantMin:      0,
			wantMax:      0,
		},
		{
			name:         "zero tokens returns zero",
			provider:     "claude",
			tier:         ai.ModelTierFast,
			inputTokens:  0,
			outputTokens: 0,
			wantMin:      0,
			wantMax:      0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := estimateCostUSD(c.provider, c.tier, c.inputTokens, c.outputTokens)
			if got < c.wantMin || got > c.wantMax {
				t.Errorf("estimateCostUSD(%s, %s, %d, %d) = %f, want [%f, %f]",
					c.provider, c.tier, c.inputTokens, c.outputTokens, got, c.wantMin, c.wantMax)
			}
		})
	}
}

func TestStripOverlappingPrefix(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		newText  string
		want     string
	}{
		{
			name:     "no overlap",
			existing: "Here are the best temples.",
			newText:  "Now let me add those to your itinerary.",
			want:     "Now let me add those to your itinerary.",
		},
		{
			name:     "exact suffix-prefix overlap",
			existing: "I recommend visiting Kinkaku-ji temple and Fushimi Inari shrine.",
			newText:  "Fushimi Inari shrine. Next, let me add a booking.",
			want:     " Next, let me add a booking.",
		},
		{
			name:     "short overlap below threshold ignored",
			existing: "Visit the temple.",
			newText:  "temple. Also try the food.",
			want:     "temple. Also try the food.",
		},
		{
			name:     "empty new text",
			existing: "Hello world",
			newText:  "",
			want:     "",
		},
		{
			name:     "full overlap (new is suffix of existing)",
			existing: "The complete response text here.",
			newText:  "The complete response text here.",
			want:     "",
		},
		{
			name:     "long paragraph overlap from Gemini re-emit",
			existing: "Bangkok has amazing street food. Try the pad thai at Thip Samai and the mango sticky rice at Mae Varee.",
			newText:  "the pad thai at Thip Samai and the mango sticky rice at Mae Varee. Don't miss the night markets!",
			want:     " Don't miss the night markets!",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripOverlappingPrefix(c.existing, c.newText)
			if got != c.want {
				t.Errorf("stripOverlappingPrefix()\n  got:  %q\n  want: %q", got, c.want)
			}
		})
	}
}

func TestItinerarySettled(t *testing.T) {
	call := func(name string) []ai.ToolCall { return []ai.ToolCall{{ID: "c1", Name: name}} }
	result := func(content string) []ai.ToolResult { return []ai.ToolResult{{ToolCallID: "c1", Content: content}} }
	tests := []struct {
		name    string
		calls   []ai.ToolCall
		results []ai.ToolResult
		want    bool
	}{
		{"items saved", call("create_itinerary_items"), result(`{"persisted":true,"newly_created_count":2}`), true},
		{"all already present", call("create_itinerary_items"), result(`{"status":"nothing_added_already_present","persisted":false}`), true},
		{"mangled tool name", call("createItineraryItemsItems"), result(`{"persisted":true}`), true},
		{"rejected call", call("create_itinerary_items"), result(`{"error":"missing_day_number","persisted":false}`), false},
		{"execution error", call("create_itinerary_items"), result(`{"error": "parse args: bad"}`), false},
		{"another tool", call("update_trip"), result(`{"persisted":true}`), false},
		{"call whose result never arrived", call("create_itinerary_items"), nil, false},
		{
			"paired by position, not by a repeated ID",
			[]ai.ToolCall{{Name: "create_itinerary_items"}, {Name: "update_trip"}},
			[]ai.ToolResult{{Content: `{"error":"missing_day_number"}`}, {Content: `{"persisted":true}`}},
			false,
		},
		{"no calls", nil, nil, false},
		{"a move that went through", call("move_itinerary_items"), result(`{"moved_count":3,"persisted":true}`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := itinerarySettled(tt.calls, tt.results); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlanEdited(t *testing.T) {
	call := func(name string) []ai.ToolCall { return []ai.ToolCall{{ID: "c1", Name: name}} }
	result := func(content string) []ai.ToolResult { return []ai.ToolResult{{ToolCallID: "c1", Content: content}} }
	tests := []struct {
		name    string
		calls   []ai.ToolCall
		results []ai.ToolResult
		want    bool
	}{
		{"a move that went through", call("move_itinerary_items"), result(`{"moved_count":3,"plan_now":[]}`), true},
		{"a move that found everything in place", call("move_itinerary_items"), result(`{"moved_count":0,"unchanged":[{"ref":"04fa2fc7"}]}`), true},
		{"a move that only removed", call("move_itinerary_items"), result(`{"moved_count":0,"removed_count":2}`), true},
		{"a move of an empty day", call("move_itinerary_items"), result(`{"moved_count":0,"plan_now":[{"day":4,"items":[]}]}`), false},
		{"a move that left only a booked item", call("move_itinerary_items"), result(`{"moved_count":0,"left_in_place":[{"ref":"1992b136"}]}`), false},
		{"a delete that went through", call("delete_itinerary_items"), result(`{"removed_count":1}`), true},
		{"a delete on an empty day", call("delete_itinerary_items"), result(`{"removed_count":0,"plan_now":[]}`), false},
		{"a mangled move", call("moveItineraryItems"), result(`{"moved_count":1}`), true},
		{"an edit", call("edit_itinerary_items"), result(`{"changed_count":1,"changed":[{"ref":"04fa2fc7"}]}`), true},
		{"an edit refused for a booked item", call("edit_itinerary_items"), result(`{"error":"booked_items","changed_count":0}`), false},
		{"a refused move", call("move_itinerary_items"), result(`{"error":"day_outside_trip","moved_count":0}`), false},
		{"a refused delete", call("delete_itinerary_items"), result(`{"error":"no_such_item","removed_count":0}`), false},
		{"a move whose result is not JSON", call("move_itinerary_items"), result(`moved`), false},
		{"a move whose result never arrived", call("move_itinerary_items"), nil, false},
		{"a create", call("create_itinerary_items"), result(`{"moved_count":1,"persisted":true}`), false},
		{
			"an empty day and then a full one",
			[]ai.ToolCall{{Name: "delete_itinerary_items"}, {Name: "move_itinerary_items"}},
			[]ai.ToolResult{{Content: `{"removed_count":0}`}, {Content: `{"moved_count":2}`}},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := planEdited(tt.calls, tt.results); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestImpliesItemsAdded(t *testing.T) {
	for text, want := range map[string]bool{
		"Done! I've added these to your itinerary for Day 7.":       true,
		"I've saved packing and souvenirs for the last day.":        true,
		"All three have been added to your itinerary.":              true,
		"I've updated your itinerary: day 5 has the garden now.":    false,
		"Your itinerary now has a free Day 7.":                      false,
		"Your trip plan now includes Kyoto first, and then Tokyo.":  false,
		"Done. Days 2 and 7 have swapped, and nothing was removed.": false,

		"I’ve added packing for the last day.":                          true,
		"These are officially added to your trip.":                      true,
		"Nothing was added to day 6, and I've added packing to day 7.":  true,
		"The hike is now on your itinerary for Day 7.":                  false,
		"The hike is now in your itinerary for Day 7.":                  false,
		"The hike is officially on your itinerary for Day 7.":           false,
		"The hike is officially in your itinerary for Day 7.":           false,
		"The hike is officially part of your last day.":                 false,
		"The hike is properly in your itinerary.":                       false,
		"The new order is locked in for your trip.":                     false,
		"The new order is locked into your itinerary.":                  false,
		"The new order is locked into your trip.":                       false,
		"I've added nothing, only moved the hike.":                      false,
		"I’ve saved nothing new.":                                       false,
		"Nothing was added to your itinerary.":                          false,
		"Nothing new has been added to your itinerary; the hike moved.": false,
	} {
		if got := impliesItemsAdded(text); got != want {
			t.Errorf("impliesItemsAdded(%q) = %v, want %v", text, got, want)
		}
	}
}
