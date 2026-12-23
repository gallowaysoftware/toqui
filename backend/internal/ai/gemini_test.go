package ai

import "testing"

// Gemini sends chunks that carry nothing for the traveler: thinking, usage
// counts, a finish reason. Each is a sign the stream is alive.
func TestGeminiProcessStream_ChunksWithNoContentSignalActivity(t *testing.T) {
	feed := newLineFeed(t, (&GeminiProvider{}).processStream)

	for _, silent := range []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"thoughtSignature":"c2lnbmF0dXJl"}]}}]}`,
		`{"usageMetadata":{"promptTokenCount":812,"thoughtsTokenCount":96}}`,
		`{"candidates":[]}`,
	} {
		feed.send(silent)
		feed.wantOnlyActivity(silent)
	}

	feed.send(`{"candidates":[{"content":{"role":"model","parts":[{"text":"Lisbon"}]}}]}`)
	feed.wantOnlyActivity("the text chunk, first,")
	if ev := feed.next(); ev.Type != EventTextDelta || ev.Text != "Lisbon" {
		t.Fatalf("got %+v, want the text", ev)
	}

	feed.send(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"create_trip","args":{"title":"Lisbon"}}}]}}]}`)
	feed.wantOnlyActivity("the function call chunk, first,")
	if ev := feed.next(); ev.Type != EventToolCall || ev.Tool.Name != "create_trip" || ev.Tool.Arguments != `{"title":"Lisbon"}` {
		t.Fatalf("got %+v, want the tool call", ev)
	}
}
