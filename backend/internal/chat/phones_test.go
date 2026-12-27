package chat

import (
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
)

func TestPhoneNote(t *testing.T) {
	req := &ai.ChatRequest{
		SystemPrompt: "Hotel. Tel +81 75-344-3815, confirmation 20417. Taxi 551 1234, 551 12345. Desk 030 12345. Bar 075\u2011555\u20110199, spa ０７５-６６６-０１２３",
		Messages: []ai.Message{
			{Role: "user", ContentBlocks: []ai.ContentBlock{{Type: "text", Text: "my sister is on 0902 555 0117"}}},
			{Role: "assistant", Content: "Call the clinic, 075-111-2222."},
			{Role: "tool", ToolResults: []ai.ToolResult{{Content: `{"results":[{"snippet":"Tel 075-000-7119"}]}`}}},
		},
	}
	work := []toolRun{{name: "web_search", result: `{"results":[{"snippet":"(075) 000-1188"}]}`}}
	for reply, want := range map[string]string{
		"The hotel: 075-344-3815. The clinic: 075-000-7119 or 075-000-1188. Your sister: +44 902 555 0117.": "",
		"Call the hotel at 075-344-3815 (24 hours).":                                                        "",
		"075-344-3815 (09:00-20:00), 075-344-3815 - 5 min":                                                  "",
		"075-344-3815. 2 rooms. Or 075-344-3815 24 h":                                                       "",
		"+354 551 1234, +49 30 12345, 075 555 0199":                                                         "",
		"the spa, 075-666-0123":                                                                             "",
		"Call 075-222-9119, or 119.":                                                                        "075-222-9119",
		"Tel 075-344-3815 / 075-111-3333":                                                                   "075-111-3333",
		"Again **075-111-2222**, and also +81 3-1234-5678":                                                  "075-111-2222, +81 3-1234-5678",
		"the same exchange, +81 75-344-9999":                                                                "+81 75-344-9999",
		"Phone: 6123 4567":                                                                                  "6123 4567",
		"Call 551 12345 24 hours a day":                                                                     "",
		"Open 0900-1700; ferries at 09.05 10.05 11.05":                                                      "",
		"Closed 05-08.01.2027, 05.01.27-08.01.27":                                                           "",
		"teamLab (2024) 3800 yen, (1397) 1200-1500 yen":                                                     "",
		"Call ahead: 1200-1500 yen each":                                                                    "",
		"Nara clinic: 0742-22-1234, inn 0460-85-1234":                                                       "0742-22-1234, 0460-85-1234",
		"Free dial 0570-00-1234. Call 0120-44-4444":                                                         "0570-00-1234, 0120-44-4444",
		"Call 03-12-34567":                                                                                  "03-12-34567",
		"Call 6123 4567 MON to FRI. Call 2523-1234":                                                         "6123 4567, 2523-1234",
		"01.23.45.67.89":                                                                                    "01.23.45.67.89",
		"Joe's Pizza: (212) 366-1182":                                                                       "(212) 366-1182",
		"From 09.00-12.00, 28-12-2026, 2026-12-28":                                                          "",
		"01.01. - 05.01.2027, vom 01.-04.01.2027":                                                           "",
		"05/01 - 08/01/2027":                                                                                "",
		"typically 1200-1500 yen, the hotel is 1200-1500":                                                   "",
		"Hotels run 15000 - 25000 yen, locally 1500–2500":                                                   "",
		"open since 1907-2024, 600-8176, 2 x 18,000, 09:00":                                                 "",
	} {
		if want != "" {
			want = uncheckedPhones + want
		}
		if got := phoneNote(reply, req, work); got != want {
			t.Errorf("phoneNote(%q) = %q, want %q", reply, got, want)
		}
	}
	req.Messages[0].ContentBlocks = append(req.Messages[0].ContentBlocks, ai.ContentBlock{Type: "image"})
	if got := phoneNote("Call 075-222-9119.", req, work); got != "" {
		t.Errorf("with a photo = %q", got)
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
