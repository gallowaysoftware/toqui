package ai

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestGeminiStream_SaysThatAnAnswerWasStopped(t *testing.T) {
	for reason, want := range map[string]string{"STOP": "end_turn", "RECITATION": "content_filter"} {
		ch := make(chan Event, 8)
		(&GeminiProvider{}).processStream(context.Background(), io.NopCloser(strings.NewReader(
			`data: {"candidates":[{"content":{"parts":[{"text":"Museum"}]},"finishReason":"`+reason+`"}]}`+"\n\n")), ch)
		close(ch)
		var got string
		for e := range ch {
			if e.Type == EventDone {
				got = e.StopReason
			}
		}
		if got != want {
			t.Errorf("%s: %q, want %q", reason, got, want)
		}
	}
}
