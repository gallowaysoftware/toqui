package chat

import (
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

func TestPhoneNote(t *testing.T) {
	req := &ai.ChatRequest{
		SystemPrompt: "Hotel. Tel +81 75-344-3815, confirmation 20417",
		Messages: []ai.Message{
			{Role: "user", Content: "my sister is on 0902 555 0117"},
			{Role: "assistant", Content: "Call the clinic, 075-111-2222."},
			{Role: "tool", ToolResults: []ai.ToolResult{{Content: `{"results":[{"snippet":"Tel 075-000-7119"}]}`}}},
		},
	}
	work := []toolRun{{name: "web_search", result: `{"query":"helpline 075-222-9119","results":[{"snippet":"(075) 000-1188"}]}`}}
	for reply, want := range map[string]string{
		"The hotel: 075-344-3815. The clinic: 075-000-7119 or 075-000-1188. Your sister: +44 902 555 0117.": "",
		"Call 075-222-9119, or 119.":                                     "075-222-9119",
		"Again **075-111-2222**, and 075 111 2222; also +81 3-1234-5678": "075-111-2222, +81 3-1234-5678",
		"Phone: 6123 4567":                                               "6123 4567",
		"From 09.00-12.00, 28-12-2026, 2026-12-28":                       "",
		"1200-1500 yen, open since 1907-2024, 600-8176":                  "",
		"24 hours before 09:00, 2 x 18,000":                              "",
	} {
		if want != "" {
			want = uncheckedPhones + want
		}
		if got := phoneNote(reply, req, work); got != want {
			t.Errorf("phoneNote(%q) = %q, want %q", reply, got, want)
		}
	}
}

func TestReply_NamesAPhoneNumberThatNothingHas(t *testing.T) {
	provider := &scriptedProvider{streams: []scriptedStream{stream(text("Call 075-222-9119."), done("end_turn"))}}
	svc, _ := planService(provider)
	events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "mum is ill", Mode: "companion"})
	if got, want := completed(events), "Call 075-222-9119.\n\n"+uncheckedPhones+"075-222-9119"; got != want {
		t.Errorf("reply = %q, want %q", got, want)
	}
}
