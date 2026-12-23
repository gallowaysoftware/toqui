package ai

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func toolCallMessage(ids ...string) Message {
	m := Message{Role: "assistant"}
	for _, id := range ids {
		m.ToolCalls = append(m.ToolCalls, ToolCall{ID: id, Name: "tool_" + id, Arguments: `{}`})
	}
	return m
}

func toolResultMessage(ids ...string) Message {
	m := Message{Role: "user"}
	for _, id := range ids {
		m.ToolResults = append(m.ToolResults, ToolResult{ToolCallID: id, Name: "tool_" + id, Content: `{"ok":true}`})
	}
	return m
}

var (
	question = Message{Role: "user", Content: "Add three things to day 2."}
	closed   = Message{Role: "assistant", Content: "The connection closed before I could finish."}
	saved    = Message{Role: "assistant", Content: "Saved."}
	followUp = Message{Role: "user", Content: "Did that work?"}
)

var brokenHistories = []struct {
	name     string
	history  []Message
	wantKept []Message
}{
	{
		name:     "a tool call with no result",
		history:  []Message{question, toolCallMessage("a"), closed, followUp},
		wantKept: []Message{question, closed, followUp},
	},
	{
		name:     "a tool result with no call",
		history:  []Message{question, toolResultMessage("a"), saved, followUp},
		wantKept: []Message{question, saved, followUp},
	},
	{
		name:     "a pair cut in two where the window of recent messages begins",
		history:  []Message{toolResultMessage("a"), saved, followUp},
		wantKept: []Message{saved, followUp},
	},
	{
		name:     "three calls in one message and the second result missing",
		history:  []Message{question, toolCallMessage("a", "b", "c"), toolResultMessage("a", "c"), saved, followUp},
		wantKept: []Message{question, toolCallMessage("a", "c"), toolResultMessage("a", "c"), saved, followUp},
	},
	{
		name:     "a result for a call that was not made, beside one that was",
		history:  []Message{question, toolCallMessage("a"), toolResultMessage("a", "b"), saved, followUp},
		wantKept: []Message{question, toolCallMessage("a"), toolResultMessage("a"), saved, followUp},
	},
	{
		name: "text stored with a call that has no result",
		history: []Message{question, {Role: "assistant", Content: "Adding them now.", ToolCalls: toolCallMessage("a").ToolCalls},
			closed, followUp},
		wantKept: []Message{question, {Role: "assistant", Content: "Adding them now."}, closed, followUp},
	},
	{
		name:     "a result that is not right after its call",
		history:  []Message{question, toolCallMessage("a"), closed, toolResultMessage("a"), followUp},
		wantKept: []Message{question, closed, followUp},
	},
	{
		name:     "a call with no result and then a call with one",
		history:  []Message{question, toolCallMessage("a"), toolCallMessage("b"), toolResultMessage("b"), saved, followUp},
		wantKept: []Message{question, toolCallMessage("b"), toolResultMessage("b"), saved, followUp},
	},
	{
		name:     "a call the history ends on",
		history:  []Message{question, toolCallMessage("a")},
		wantKept: []Message{question},
	},
	{
		name:     "one result given twice",
		history:  []Message{question, toolCallMessage("a"), toolResultMessage("a", "a"), saved, followUp},
		wantKept: []Message{question, toolCallMessage("a"), toolResultMessage("a"), saved, followUp},
	},
	{
		name:     "two calls under one id and a single result",
		history:  []Message{question, toolCallMessage("a", "a"), toolResultMessage("a"), saved, followUp},
		wantKept: []Message{question, toolCallMessage("a"), toolResultMessage("a"), saved, followUp},
	},
}

func TestPairedToolMessages(t *testing.T) {
	for _, tc := range brokenHistories {
		t.Run(tc.name, func(t *testing.T) {
			if got := PairedToolMessages(tc.history); !reflect.DeepEqual(got, tc.wantKept) {
				t.Errorf("kept\n%+v\nwant\n%+v", got, tc.wantKept)
			}
		})
	}

	whole := []Message{question, toolCallMessage("a", "b"), toolResultMessage("a", "b"), toolCallMessage("c"), toolResultMessage("c"), saved, followUp}
	if got := PairedToolMessages(whole); !reflect.DeepEqual(got, whole) {
		t.Errorf("a history with every call answered came back changed:\n%+v", got)
	}

	photo := Message{Role: "user", ContentBlocks: []ContentBlock{{Type: "text", Text: "What is this?"}}}
	withPhoto := photo
	withPhoto.ToolResults = toolResultMessage("a").ToolResults
	if got := PairedToolMessages([]Message{withPhoto}); !reflect.DeepEqual(got, []Message{photo}) {
		t.Errorf("kept %+v of a message with content blocks and a result nothing called for, want the blocks alone", got)
	}
}

// requestTokens reduces the messages of a provider request to what matters
// here: per message, the tool calls it makes (C), the results it gives (R)
// and whether it says anything else (T).
type requestTokens func(messages []map[string]any) [][]string

func claudeTokens(messages []map[string]any) [][]string {
	var all [][]string
	for _, m := range messages {
		blocks, ok := m["content"].([]any)
		if !ok {
			all = append(all, []string{"T"})
			continue
		}
		var tokens []string
		for _, b := range blocks {
			block := b.(map[string]any)
			switch block["type"] {
			case "tool_use":
				tokens = append(tokens, fmt.Sprint("C:", block["id"]))
			case "tool_result":
				tokens = append(tokens, fmt.Sprint("R:", block["tool_use_id"]))
			default:
				tokens = append(tokens, "T")
			}
		}
		all = append(all, tokens)
	}
	return all
}

func openAITokens(messages []map[string]any) [][]string {
	var all [][]string
	for _, m := range messages {
		calls, _ := m["tool_calls"].([]any)
		switch {
		case m["role"] == "tool":
			all = append(all, []string{fmt.Sprint("R:", m["tool_call_id"])})
		case len(calls) > 0:
			var tokens []string
			for _, c := range calls {
				tokens = append(tokens, fmt.Sprint("C:", c.(map[string]any)["id"]))
			}
			all = append(all, tokens)
		default:
			all = append(all, []string{"T"})
		}
	}
	return all
}

func geminiTokens(messages []map[string]any) [][]string {
	var all [][]string
	for _, m := range messages {
		var tokens []string
		for _, p := range m["parts"].([]any) {
			part := p.(map[string]any)
			if call, ok := part["functionCall"].(map[string]any); ok {
				tokens = append(tokens, fmt.Sprint("C:", call["name"]))
			} else if result, ok := part["functionResponse"].(map[string]any); ok {
				tokens = append(tokens, fmt.Sprint("R:", result["name"]))
			} else {
				tokens = append(tokens, "T")
			}
		}
		all = append(all, tokens)
	}
	return all
}

// unpaired says what a strict provider would refuse the request for: a call
// whose results do not come straight after it, or a result nothing called for.
func unpaired(messages [][]string) string {
	pending := map[string]int{}
	waiting := 0
	for _, tokens := range messages {
		for _, token := range tokens {
			id := token[1:]
			switch token[0] {
			case 'R':
				if pending[id] == 0 {
					return "a result with no call (" + id + ")"
				}
				pending[id]--
				waiting--
			default:
				if waiting > 0 {
					return "a call was not answered before the conversation went on"
				}
			}
		}
		for _, token := range tokens {
			if token[0] == 'C' {
				pending[token[1:]]++
				waiting++
			}
		}
	}
	if waiting > 0 {
		return "a call was never answered"
	}
	return ""
}

// What each adapter sends for a history with a broken tool pair in it: broken
// as stored, whole after PairedToolMessages.
func TestPairedToolMessages_EveryAdapterSendsOnlyWholePairs(t *testing.T) {
	adapters := map[string]struct {
		messages func(*ChatRequest) any
		tokens   requestTokens
	}{
		"claude": {func(r *ChatRequest) any { return (&ClaudeProvider{}).buildRequest(r)["messages"] }, claudeTokens},
		"openai": {func(r *ChatRequest) any { return (&OpenAIProvider{}).buildRequest(r)["messages"] }, openAITokens},
		"gemini": {func(r *ChatRequest) any { return (&GeminiProvider{}).buildRequest(r)["contents"] }, geminiTokens},
	}
	for adapter, a := range adapters {
		sent := func(t *testing.T, history []Message) [][]string {
			t.Helper()
			raw, err := json.Marshal(a.messages(&ChatRequest{Messages: history}))
			if err != nil {
				t.Fatal(err)
			}
			var messages []map[string]any
			if err := json.Unmarshal(raw, &messages); err != nil {
				t.Fatal(err)
			}
			return a.tokens(messages)
		}
		for _, tc := range brokenHistories {
			t.Run(adapter+"/"+tc.name, func(t *testing.T) {
				if problem := unpaired(sent(t, tc.history)); problem == "" {
					t.Fatalf("the history as stored is sent as %v, which this test takes for whole", sent(t, tc.history))
				}
				if problem := unpaired(sent(t, PairedToolMessages(tc.history))); problem != "" {
					t.Errorf("%s: sent %v", problem, sent(t, PairedToolMessages(tc.history)))
				}
			})
		}
	}
}
