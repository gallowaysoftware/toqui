package ai

// PairedToolMessages returns messages without the tool calls that have no
// result and the tool results that have no call. A strict provider refuses a
// conversation that holds one without the other, and stored history can hold
// it: in rows written before a call and its results were stored together, and
// where the window of recent messages cuts a pair in two.
//
// A call is answered only by a result in the message right after it, which is
// where the providers require it. Of several calls in one message, those
// answered are kept with their results and the rest are dropped. A message
// that held nothing else is dropped with them.
func PairedToolMessages(messages []Message) []Message {
	paired := make([]Message, 0, len(messages))
	keep := func(m Message) {
		if m.Content != "" || len(m.ContentBlocks) > 0 || len(m.ToolCalls) > 0 || len(m.ToolResults) > 0 {
			paired = append(paired, m)
		}
	}
	for i := 0; i < len(messages); i++ {
		m := messages[i]
		switch {
		case len(m.ToolCalls) > 0:
			var answer Message
			answered := i+1 < len(messages) && len(messages[i+1].ToolResults) > 0
			if answered {
				i++
				answer = messages[i]
			}
			m.ToolCalls, answer.ToolResults = matchToolCalls(m.ToolCalls, answer.ToolResults)
			keep(m)
			keep(answer)
		case len(m.ToolResults) > 0:
			// Its call would be the message before, which would have taken it.
			m.ToolResults = nil
			keep(m)
		default:
			paired = append(paired, m)
		}
	}
	return paired
}

func matchToolCalls(calls []ToolCall, results []ToolResult) ([]ToolCall, []ToolResult) {
	unanswered := make(map[string]int, len(calls))
	for _, c := range calls {
		unanswered[c.ID]++
	}
	answered := make(map[string]int, len(results))
	var keptResults []ToolResult
	for _, r := range results {
		if unanswered[r.ToolCallID] > 0 {
			unanswered[r.ToolCallID]--
			answered[r.ToolCallID]++
			keptResults = append(keptResults, r)
		}
	}
	var keptCalls []ToolCall
	for _, c := range calls {
		if answered[c.ID] > 0 {
			answered[c.ID]--
			keptCalls = append(keptCalls, c)
		}
	}
	return keptCalls, keptResults
}
