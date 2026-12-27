package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
)

func TestReadsAsQuestion(t *testing.T) {
	for _, message := range []string{
		"what day is the tea ceremony on now?",
		"what day is the tea ceremony (4pm) on now?",
		"what's on tuesday?",
		"What’s on Tuesday",
		"Hi! What's on day 3?",
		"ok so which day is the hike",
		"where is the tea ceremony now?",
		"can you tell me what's planned for Friday?",
		"Is day 3 too packed?",
		"Do we have anything booked on day 4? And what time is dinner?",
		"what's my itinerary for tuesday?",
		"why is the hike on day 5?",
		"What's on my schedule for Saturday?",
		"is there a good ramen place near day 1's things?",
		"Are there any nice cafés nearby?",
		"do you know a good bakery close to the hotel?",
		"any good ramen near Gion?",
		"do we have any bookings on day 4?",
	} {
		if !ReadsAsQuestion(message) {
			t.Errorf("%q reads as a question", message)
		}
	}
	for _, message := range []string{
		"",
		"Thanks!",
		"day 3 is too much, cut it to two things",
		"make the tea ceremony 4pm instead of 3pm",
		"what should we do on day 3?",
		"is there a ramen place you can add to day 1?",
		"is there a good ramen place near day 1's things you can add?",
		"is there a ramen place near Gion? put it on day 1",
		"is there a café near the hotel to schedule for day 2?",
		"find us a ramen place for day 1",
		"find us a ramen place near day 1's things",
		"can you find a ramen place near day 1's things?",
		"any good museums on day 3?",
		"any ideas near the hotel for day 3?",
		"what about day 3?",
		"how about a museum on tuesday?",
		"can you move the hike to day 7?",
		"what's on tuesday? move the tea ceremony there",
		"what's on tuesday? ramen for dinner",
		"where is the best ramen on day 3?",
		"is there anything fun to do on day 4?",
		"what are the main temples in Kyoto?",
		"when we land on day 1, dinner in Gion",
		"tea ceremony on day 3",
		"Build me an itinerary for 5 days. What day is the hike on?",
		"which day do you recommend for the hike?",
	} {
		if ReadsAsQuestion(message) {
			t.Errorf("%q does not read as a question", message)
		}
	}
}

func TestWantsOnlyIdeas(t *testing.T) {
	for _, message := range []string{
		"what could we do on day 2? just ideas for now",
		"Only ideas please, for day 3",
		"I'm just looking for some ideas",
		"just brainstorming: what is there in Nara?",
		"dinner in Gion, ideas only",
		"what is good in Nara? don’t save anything yet",
		"don't save it yet",
		"where could we eat? please do not add any of them for now.",
		"what else is there? don't add yet",
		"give me some ideas, don't save them",
		"Just give me three ideas for a rainy afternoon on day 5 — ideas only for now, don't book anything.",
		"just need three ideas for now",
		"Just three ideas for something for a rainy afternoon on Sunday please, and that's all for now",
		"Tu peux nous proposer trois idées d'activité calme ? On veut juste des idées pour l'instant.",
		"Nur ein paar Ideen für Samstag bitte",
		"Solo ideas por ahora, gracias",
		"土曜の午後、アイデアだけください",
		"アイデアだけでいいです",
		"Nur Ideen, bitte nichts buchen",
		"Juste des idées, ne réserve rien",
		"Juste quelques idées, ne mets rien dans le plan",
		"Solo idee, non prenotare niente",
		"Solo ideas por ahora, no añadas nada",
		"ideas only please, don't plan anything",
	} {
		if !wantsOnlyIdeas(message) || HoldFor(message) != HoldIdeas {
			t.Errorf("%q asks for ideas only", message)
		}
	}
	for _, message := range []string{
		"",
		"what could we do on day 2?",
		"any ideas for day 2?",
		"not just ideas, put them on the plan",
		"those were only ideas, now plan day 2",
		"don't add anything else to day 3, move the tea to day 4",
		"don't add it to day 3, put it on day 5",
		"the hotel is not yet booked, plan day 2 around Gion",
		"just add the museum",
		"Build me an itinerary for 5 days. Don't add anything before 10am.",
		"Plan days 1-3 for me but don't add anything on day 4",
		"fill day 3 without adding anything expensive",
		"Not yet. Add dinner on day 2 though",
		"Don't save any of that, add ramen instead",
		"save the ideas for now",
		"I have no ideas for now, add something on day 3",
		"I have no ideas, don't add anything",
		"plan a day in Nara but don't save anything yet",
		"just ideas for day 2, but add the museum to day 3",
		"day 3 is full, don't add anything",
		"just some ideas we had: shrine on day 1, ramen on day 2",
		"just add the ideas to day 3",
		"Just give me three ideas for day 2 and add the best one",
		"juste des idées pour lundi, et ajoute le musée à mardi",
		"book anything you like for day 3",
		"Nicht nur Ideen bitte, sondern ein volles Programm für Samstag",
		"Pas seulement des idées, un vrai programme pour samedi",
		"アイデアだけでなく、予定に組み込んでください",
		"Find us a dinner place for Monday, but don't book anything yet.",
		"We need a hotel in Kyoto for the first 3 nights, don't book it yet",
		"Any solo travel ideas for day 3?",
		"Nur ein paar Ideen für Samstag und verschiebe das Museum auf Sonntag",
		"Solo unas ideas para el sábado, y mueve la cena al domingo",
		"Juste des idées pour lundi et supprime le musée mardi",
	} {
		if wantsOnlyIdeas(message) {
			t.Errorf("%q does not ask for ideas only", message)
		}
	}
	if HoldFor("what's on day 3?") != HoldQuestion || HoldFor("move the tea to day 3") != HoldNothing {
		t.Error("a question is held as one, and a request is not held")
	}
}

// The reply describes places nobody asked to have saved.
func TestReply_IdeasAskedForAreNotAskedToBeSaved(t *testing.T) {
	const (
		ideas    = "what could we do on day 2? just ideas for now"
		question = "what's on day 2?"
		day      = "Day 2 morning: the garden. Day 2 afternoon: the museum. Day 3 morning: the market. Day 3 afternoon: the river."
	)
	for _, tc := range []struct {
		message, reply string
		calls          int
	}{
		{ideas, day, 1},
		{ideas, "I've added nothing yet. " + day, 1},
		{ideas, "I've added these: the garden and the museum.", 2},
		{ideas, "They are saved to your itinerary.", 2},
		{question, "Your itinerary now has the garden on day 2.", 1},
		{question, "I’ve just added the garden to day 2.", 2},
		{question, "The tea is at 3pm. I've added a museum too.", 2},
		{question, "I added the garden to day 2 earlier.", 1},
		{question, "I've already added the garden to day 2.", 1},
		{question, "I added the garden last time.", 1},
		{question, "I added the tea to day 2.", 1},
		{question, "The garden has been added to your itinerary on day 2.", 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			provider := &scriptedProvider{streams: []scriptedStream{
				stream(text(tc.reply), done("end_turn")),
				stream(text("They are not saved."), done("end_turn")),
				stream(text("They are not saved."), done("end_turn")),
			}}
			svc, _ := planService(provider)
			create := &fakeTool{name: "create_itinerary_items", result: `{}`}
			sendWith(t, svc, SendMessageParams{UserID: traveler, Content: tc.message, Mode: "planning", ExtraTools: []tools.Tool{create}, CurrentPlan: planOf("Tea ceremony")})
			if len(provider.requests) != tc.calls {
				t.Errorf("%q answered %q: the model was asked %d times, want %d", tc.message, tc.reply, len(provider.requests), tc.calls)
			}
		})
	}
}

func TestClaimsANewSave_NotWhenThePlanCannotBeRead(t *testing.T) {
	const reply = "I've added the garden to day 2."
	for _, readable := range []bool{true, false} {
		if got := claimsANewSave(reply, func() (PlanSnapshot, bool) { return PlanSnapshot{}, readable }); got != readable {
			t.Errorf("plan read = %v: %v", readable, got)
		}
	}
}

func TestOnlyAsksWhatIsPlanned(t *testing.T) {
	for _, message := range []string{
		"what day is the tea ceremony on now?",
		"What’s on Tuesday",
		"Hi! What's on day 3?",
		"what's my itinerary for tuesday?",
		"what time is dinner on day 3?",
		"where is the tea ceremony now?",
		"do we have anything booked on day 4?",
	} {
		if !onlyAsksWhatIsPlanned(message) {
			t.Errorf("%q asks only what is planned", message)
		}
	}
	for _, message := range []string{
		"great! and what's on day 6?",
		"Perfect, thanks! What time is dinner on day 3?",
		"ok so which day is the hike",
		"is it possible to have the tea on day 5?",
		"do you mind clearing day 3?",
		"are you able to clear day 5?",
		"is it ok to clear day 3?",
		"why not day 5?",
		"What's on day 3 goes to day 5",
		"where's the itinerary for days 6-8?",
		"where are days 6-8?",
		"is the itinerary ready?",
		"what's on day 2 is boring, mix it up",
		"what is on day 3 belongs on day 5",
		"is a later start on day 3 ok?",
		"is day 5 still empty?",
		"why is day 5 empty?",
		"what's on day 3? and what's on day 4?",
		"What's on day 3? Tea on day 4.",
		"is there a good ramen place near day 1's things?",
	} {
		if onlyAsksWhatIsPlanned(message) {
			t.Errorf("%q may be answered wrongly by a reply that saved nothing", message)
		}
	}
}

func planService(provider ai.Provider, history ...*chatstore.ChatMessage) (*Service, *sessionStore) {
	store := &sessionStore{memStore: memStore{messages: history}}
	svc := NewService(provider, nil, tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
	svc.chatStore = store
	return svc, store
}

func planOf(titles ...string) PlanReader {
	return func(context.Context) (PlanSnapshot, error) {
		return PlanSnapshot{Listing: "\nExisting itinerary: " + strings.Join(titles, ", ") + "\n", Titles: titles}, nil
	}
}

// The tea ceremony was saved on day 3 by the chat and moved to day 5 in the
// app. The model went by its own older reply and by the old tool result, which
// says that it overrides the plan listing.
func TestSendMessage_AnOngoingChatIsGivenThePlanBesideTheQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{stream(text("Day 5."), done("end_turn"))}}
		svc, store := planService(provider,
			&chatstore.ChatMessage{Role: "user", Content: "Add a tea ceremony on day 3."},
			&chatstore.ChatMessage{Role: "assistant", ToolCalls: []chatstore.StoredToolCall{{ID: "a", Name: "create_itinerary_items", Arguments: `{}`}}},
			&chatstore.ChatMessage{Role: "user", ToolResults: []chatstore.StoredToolResult{{ToolCallID: "a", Name: "create_itinerary_items",
				Content: `{"newly_created_count":1,"persisted":true,"items":[{"title":"Tea & cake"}],"plan_now":[{"day":3,"items":["[05ec4bfe] Tea & cake"]}],"message":"plan_now replaces the list in your instructions"}`}}},
			&chatstore.ChatMessage{Role: "assistant", Content: "The tea ceremony is on Day 3."},
		)
		const question = "what day is the tea ceremony on now?"
		sendWith(t, svc, SendMessageParams{UserID: traveler, Content: question, Mode: "planning", CurrentPlan: planOf("Tea on day 5")})

		sent := provider.requests[0].Messages
		last := sent[len(sent)-1].Content
		if !strings.HasPrefix(last, question+planNoteHead+questionNote) || !strings.Contains(last, "Existing itinerary: Tea on day 5") {
			t.Errorf("the question was sent as %q, want the stored plan with it", last)
		}
		old := sent[2].ToolResults[0].Content
		if strings.Contains(old, "05ec4bfe") || strings.Contains(old, "replaces the list") {
			t.Errorf("an earlier turn's result still claims to be the plan: %s", old)
		}
		if !strings.Contains(old, `"newly_created_count":1`) || !strings.Contains(old, "Tea & cake") {
			t.Errorf("an earlier turn's result no longer says what the call did: %s", old)
		}
		for _, m := range store.messages {
			if m.Role == "user" && strings.Contains(m.Content, "Automated note") {
				t.Errorf("the note was stored as the traveler's words: %q", m.Content)
			}
		}
	})
}

func TestSendMessage_AnOngoingChatIsGivenThePlanWithARequestToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{stream(text("Which day?"), done("end_turn"))}}
		svc, _ := planService(provider,
			&chatstore.ChatMessage{Role: "user", Content: "Hello!"},
			&chatstore.ChatMessage{Role: "assistant", Content: "Hello."},
		)
		sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "make it lighter", Mode: "planning", CurrentPlan: planOf("Tea on day 5")})
		sent := provider.requests[0].Messages
		last := sent[len(sent)-1].Content
		if !strings.HasPrefix(last, "make it lighter"+planNoteHead) || !strings.Contains(last, "Existing itinerary: Tea on day 5") || strings.Contains(last, questionNote) {
			t.Errorf("the request was sent as %q, want the stored plan with it and nothing about a question", last)
		}
	})
}

func TestEarlierToolResult_ACallThatChangedNothingStillSaysSo(t *testing.T) {
	for _, tc := range []struct{ name, result, keeps string }{
		{"held", `{"status":"` + HeldStatus + `","plan_now":[],"message":"` + HeldMessage + ` Make the same call again."}`, HeldMessage},
		{"held for ideas", `{"status":"` + HeldStatus + `","plan_now":[],"message":"` + HeldIdeasMessage + ` Give them the ideas."}`, HeldIdeasMessage},
		{"refused", `{"error":"no_such_item","moved_count":0,"plan_now":[],"message":"NOTHING WAS MOVED. No such item. plan_now in this result is the whole plan."}`, "NOTHING WAS MOVED. No such item."},
		{"companion", `{"status":"not_needed","message":"The user's message is an informational query."}`, "The user's message is an informational query."},
		{"without a message", `{"error":"timeout"}`, ""},
	} {
		got := earlierToolResult(chatstore.StoredToolResult{Name: "move_itinerary_items", Content: tc.result})
		if want := `"message":"` + strings.TrimSpace(tc.keeps+" "+earlierPlanResult) + `"`; !strings.Contains(got, want) || strings.Contains(got, "plan_now") || strings.Contains(got, "call again") {
			t.Errorf("%s: a later turn is sent %s, want %s", tc.name, got, want)
		}
	}
	if got := earlierToolResult(chatstore.StoredToolResult{Name: "move_itinerary_items", Content: `{"moved_count":1,"message":"Moved 1 item."}`}); !strings.Contains(got, `"message":"`+earlierPlanResult+`"`) {
		t.Errorf("a call that moved something is sent as %s", got)
	}
}

const heldResult = `{"status":"` + HeldStatus + `","message":"` + HeldMessage + `"}`

// answersTool gives its results in turn, and the last of them from then on.
type answersTool struct {
	fakeTool
	answers []string
	steps   []int
}

func (f *answersTool) Execute(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	f.steps = append(f.steps, ModelCall(ctx))
	return json.RawMessage(f.answers[min(len(f.steps), len(f.answers))-1]), nil
}

// The model finds out on its last step that its call was held.
func TestReply_AHeldCallIsNeverTheLastStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var streams []scriptedStream
		for range maxToolLoopIterations - 1 {
			streams = append(streams, toolStream("web_search"))
		}
		streams = append(streams, toolStream("move_itinerary_items"), toolStream("move_itinerary_items"), stream(text("Moved it."), done("end_turn")))
		provider := &scriptedProvider{streams: streams}
		svc, _ := planService(provider)
		search := &fakeTool{name: "web_search", result: `{}`}
		move := &answersTool{fakeTool: fakeTool{name: "move_itinerary_items"}, answers: []string{heldResult, `{"moved_count":1}`}}

		sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "great! and what's on day 6?", Mode: "planning", ExtraTools: []tools.Tool{search, move}})

		if fmt.Sprint(move.steps) != fmt.Sprint([]int{maxToolLoopIterations - 1, maxToolLoopIterations}) {
			t.Errorf("the move was called in steps %v, want the held call made again in a step of its own", move.steps)
		}
	})
}

// Some servers end a reply that holds a tool call as if it held none.
func TestReply_AHeldCallGoesBackToTheModelWhateverTheStopReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{
			stream(toolCall("move_itinerary_items"), done("end_turn")),
			stream(text("Day 6 is free."), done("end_turn")),
		}}
		svc, _ := planService(provider)
		move := &answersTool{fakeTool: fakeTool{name: "move_itinerary_items"}, answers: []string{heldResult}}
		events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "what's on day 6?", Mode: "planning", ExtraTools: []tools.Tool{move}})
		if got := completed(events); got != "Day 6 is free.\n\n"+nothingChangedNote {
			t.Errorf("reply = %q", got)
		}
	})
}

func TestReply_AfterAHeldCallItSaysWhenNothingWasChanged(t *testing.T) {
	const moved = `{"moved_count":1}`
	for _, tc := range []struct {
		name    string
		answers []string
		streams []scriptedStream
		want    string
	}{
		{"claimed and not done", []string{heldResult}, []scriptedStream{
			toolStream("move_itinerary_items"),
			stream(text("Done! Tea has been moved."), done("end_turn")),
		}, "Done! Tea has been moved.\n\n" + nothingChangedNote},
		{"called again and refused", []string{heldResult, `{"error":"no_such_item","moved_count":0}`}, []scriptedStream{
			toolStream("move_itinerary_items"), toolStream("move_itinerary_items"),
			stream(text("Done!"), done("end_turn")),
		}, "Done!\n\n" + nothingChangedNote},
		{"done", []string{heldResult, moved}, []scriptedStream{
			toolStream("move_itinerary_items"), toolStream("move_itinerary_items"),
			stream(text("Done!"), done("end_turn")),
		}, "Done!"},
		{"the trip's dates changed instead", []string{heldResult}, []scriptedStream{
			toolStream("move_itinerary_items"), toolStream("update_trip"),
			stream(text("The trip starts a day later now."), done("end_turn")),
		}, "The trip starts a day later now."},
		{"empty twice", []string{heldResult}, []scriptedStream{
			toolStream("move_itinerary_items"), stream(done("end_turn")), stream(done("end_turn")),
		}, nothingChangedNote},
	} {
		synctest.Test(t, func(t *testing.T) {
			provider := &scriptedProvider{streams: tc.streams}
			svc, store := planService(provider)
			move := &answersTool{fakeTool: fakeTool{name: "move_itinerary_items"}, answers: tc.answers}
			dates := &fakeTool{name: "update_trip", result: `{"trip_id":"t1","title":"Japan","message":"Trip updated successfully."}`}
			events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "is it possible to have the tea on day 5?", Mode: "planning", ExtraTools: []tools.Tool{move, dates}})
			if got := completed(events); got != tc.want {
				t.Errorf("%s: reply = %q, want %q", tc.name, got, tc.want)
			}
			if got := store.messages[len(store.messages)-1].Content; got != tc.want {
				t.Errorf("%s: stored reply = %q, want %q", tc.name, got, tc.want)
			}
			if got := strings.TrimSpace((loopRun{events: events}).streamed()); got != tc.want {
				t.Errorf("%s: streamed %q, want %q", tc.name, got, tc.want)
			}
			if tc.name == "empty twice" {
				asked := provider.requests[2].Messages
				if got := asked[len(asked)-1].Content; !strings.Contains(got, "make the same call again now") {
					t.Errorf("after an empty answer the model was told %q", got)
				}
			}
		})
	}
}

func TestClosingNote_LeavesOutAHeldCall(t *testing.T) {
	turn := turnResult{
		toolCalls:   []ai.ToolCall{{Name: "move_itinerary_items"}, {Name: "delete_itinerary_items"}},
		toolResults: []ai.ToolResult{{Content: heldResult}, {Content: `{"removed_count":1}`}},
	}
	if got := closingNote(capLead, turn.work()); strings.Contains(got, "Moving") || !strings.Contains(got, "1 removed") {
		t.Errorf("the closing note says %q", got)
	}
}

// "Great!" takes up an offer, and "where's the itinerary?" asks for one.
func TestReply_AQuestionThatMayWantASaveIsStillHeldToIt(t *testing.T) {
	for _, message := range []string{"great! and what's on day 6?", "where's the itinerary for days 6-8?", "why is day 5 empty?"} {
		synctest.Test(t, func(t *testing.T) {
			provider := &scriptedProvider{streams: []scriptedStream{
				stream(text("I've added the hike."), done("end_turn")),
				toolStream("create_itinerary_items"),
				toolStream("create_itinerary_items"),
				stream(text("It is on day 6."), done("end_turn")),
			}}
			svc, _ := planService(provider)
			create := &answersTool{fakeTool: fakeTool{name: "create_itinerary_items"}, answers: []string{heldResult, `{"persisted":true,"newly_created_count":1}`}}
			events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: message, Mode: "planning", ExtraTools: []tools.Tool{create}})
			if got := completed(events); got != "It is on day 6." || len(create.steps) != 2 {
				t.Errorf("%q: reply %q after %d create calls, want the missing save asked for", message, got, len(create.steps))
			}
		})
	}
}

// Told to save after it had decided the message was only a question, the model
// would save, and nothing would hold that call.
func TestReply_AfterAHeldCallTheMissingSaveIsAskedAboutNotDemanded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{
			toolStream("create_itinerary_items"),
			stream(text("There is Gion Duck Noodles."), done("end_turn")),
			stream(text("YES"), done("end_turn")),
			stream(text("Gion Duck Noodles."), done("end_turn")),
		}}
		svc, _ := planService(provider)
		create := &answersTool{fakeTool: fakeTool{name: "create_itinerary_items"}, answers: []string{heldResult}}
		sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "is there a good ramen place near day 1's things?", Mode: "planning", ExtraTools: []tools.Tool{create}})
		asked := provider.requests[3].Messages
		if got := asked[len(asked)-1].Content; !strings.Contains(got, "If I only asked a question or for ideas, call no tool") {
			t.Errorf("the model was told %q", got)
		}
	})
}

func TestSendMessage_AFirstRequestIsSentAsWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &scriptedProvider{streams: []scriptedStream{stream(text("Sure."), done("end_turn"))}}
		svc, _ := planService(provider)
		sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "Hello!", Mode: "planning", CurrentPlan: planOf("Hike")})
		if got := provider.requests[0].Messages[0].Content; got != "Hello!" {
			t.Errorf("sent %q", got)
		}
	})
}

// The reply to a question describes what is on the plan. Judged by it, the
// classifier said items were wanted, and the traveler got a second answer.
func TestReply_AQuestionAboutThePlanIsAnsweredOnce(t *testing.T) {
	for _, tc := range []struct{ question, answer string }{
		{"what's on tuesday?", "Tuesday is Ryoan-ji, then dinner at Souen."},
		{"what's my itinerary for tuesday?", "Ryoan-ji is now on your itinerary for Tuesday."},
	} {
		synctest.Test(t, func(t *testing.T) {
			provider := &scriptedProvider{streams: []scriptedStream{
				stream(text(tc.answer), done("end_turn")),
				stream(text("YES"), done("end_turn")),
				stream(text("Tuesday again."), done("end_turn")),
			}}
			svc, _ := planService(provider)
			create := &fakeTool{name: "create_itinerary_items", result: `{}`}
			events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: tc.question, Mode: "planning", ExtraTools: []tools.Tool{create}, CurrentPlan: planOf("Ryoan-ji")})
			if got := completed(events); got != tc.answer || provider.calls() != 1 {
				t.Errorf("%q: reply %q after %d model calls, want the first answer and one call", tc.question, got, provider.calls())
			}
		})
	}
}

// The note sent with a message holds words the detectors look for, and is not
// what the traveler said.
func TestReply_ThePlanNoteIsNotReadAsTheTravelersRequest(t *testing.T) {
	note := ai.Message{Role: "user", Content: "Make it lighter."}
	withPlanNote(&note, "\nmy itinerary for October\n", false)
	if got := mostRecentUserContent([]ai.Message{note}); got != "Make it lighter." {
		t.Errorf("the traveler's message reads as %q", got)
	}

	blocks := ai.Message{Role: "user", ContentBlocks: []ai.ContentBlock{{Type: "text", Text: "Is this on day 3?"}}}
	withPlanNote(&blocks, "\nDay 3: tea\n", true)
	if len(blocks.ContentBlocks) != 2 || !strings.Contains(blocks.ContentBlocks[1].Text, "Day 3: tea") || blocks.Content != "" {
		t.Errorf("a message with an attachment became %+v", blocks)
	}
}

// "Make the tea ceremony 4pm" ran out of steps on a delete. The model's
// summary said the new entry was in place.
func TestCap_TheSummaryIsGivenThePlanAndWhatIsGoneIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams, del, create := capStreams("")
		del.result = `{"removed_count":2,"removed":[{"ref":"a","title":"Tea at 4pm"},{"ref":"b","title":"Souen"}]}`
		create.result = `{"newly_created_count":1,"persisted":true,"items":[{"title":"Souen"}]}`
		const summary = "Tea is at 4pm now."
		streams = append(streams, stream(text(summary), done("end_turn")))
		provider := &scriptedProvider{streams: streams}
		svc, store := planService(provider)

		events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "make the tea 4pm", Mode: "planning", ExtraTools: []tools.Tool{del, create}, CurrentPlan: planOf("Ryoan-ji", "Souen")})

		want := summary + "\n\nTaken off your plan in this reply, and not on it now: Tea at 4pm."
		if got := completed(events); got != want {
			t.Errorf("reply = %q, want %q", got, want)
		}
		if got := store.messages[len(store.messages)-1].Content; got != want {
			t.Errorf("stored reply = %q, want %q", got, want)
		}
		if got := (loopRun{events: events}).streamed(); strings.TrimSpace(got) != want {
			t.Errorf("streamed %q, want %q", got, want)
		}
		asked := provider.requests[maxToolLoopIterations].Messages
		if last := asked[len(asked)-1].Content; !strings.Contains(last, "Existing itinerary: Ryoan-ji, Souen") {
			t.Errorf("the summary was asked for without the stored plan: %q", last)
		}
	})
}

func TestGoneNote(t *testing.T) {
	removed := func(titles ...string) toolRun {
		var items []string
		for _, title := range titles {
			items = append(items, `{"title":"`+title+`"}`)
		}
		return toolRun{name: "delete_itinerary_items", result: `{"removed":[` + strings.Join(items, ",") + `]}`}
	}
	if got := goneNote([]toolRun{removed("Hike"), {name: "create_itinerary_items", result: `{"newly_created_count":1,"items":[{"title":"Hike"}]}`}, {name: "web_search", result: "not json"}}, PlanSnapshot{Titles: []string{"Hike"}}); got != "" {
		t.Errorf("an item that was put back is named: %q", got)
	}
	added := toolRun{name: "create_itinerary_items", result: `{"newly_created_count":1,"items":[{"title":"Lunch"}]}`}
	for _, tc := range []struct {
		name string
		work []toolRun
		left []string
		want string
	}{
		{"one of two with a name", []toolRun{removed("Lunch")}, []string{"Lunch"}, ": Lunch (1 of 2)."},
		{"one of two, and put back", []toolRun{removed("Lunch"), added}, []string{"Lunch", "Lunch"}, ""},
		{"both", []toolRun{removed("Lunch", "Lunch")}, nil, ": Lunch (all 2)."},
		{"put back and taken off again", []toolRun{removed("Lunch"), added, removed("Lunch")}, nil, ": Lunch."},
	} {
		if got := goneNote(tc.work, PlanSnapshot{Titles: tc.left}); (tc.want == "") != (got == "") || !strings.HasSuffix(got, tc.want) {
			t.Errorf("%s: %q, want it to end %q", tc.name, got, tc.want)
		}
	}
	many := strings.Split("abcdefghijklmno", "")
	if got := goneNote([]toolRun{removed(many...), removed("a")}, PlanSnapshot{}); !strings.Contains(got, ": a (all 2); b;") || !strings.HasSuffix(got, "; k; l, and 3 more.") {
		t.Errorf("a long list is written %q", got)
	}
}

func TestAnswered(t *testing.T) {
	talk := []ai.Message{{Role: "user", Content: "add ramen on Thursday"}, {Role: "assistant", Content: "Added on Thursday."}, {Role: "assistant"}, {Role: "user", Content: "actually no, Friday"}}
	if got := Answered(withAnswered(t.Context(), talk)); got != "Added on Thursday." {
		t.Errorf("Answered = %q", got)
	}
	if got := Answered(withAnswered(t.Context(), talk[:1])); got != "" {
		t.Errorf("Answered on a first message = %q", got)
	}
}

func TestEarlierToolResult_ADayThatWasOver(t *testing.T) {
	was := `{"status":"day_is_over","message":"NOTHING WAS CHANGED: Day 1 is over.` + ForThisTurn + `make the same call again now."}`
	if !wasHeld(was) {
		t.Fatal("a call held for its day counts as carried out")
	}
	got := earlierToolResult(chatstore.StoredToolResult{Name: "move_itinerary_items", Content: was})
	if !strings.Contains(got, "NOTHING WAS CHANGED: Day 1 is over.") || strings.Contains(got, "again now") {
		t.Errorf("a later turn is shown %s", got)
	}
}

// The loop's own follow-ups are not to talk the model into a day that is over.
func TestReply_ADayThatIsOverStaysHeld(t *testing.T) {
	const over = `{"status":"day_is_over","message":"NOTHING WAS CHANGED: Day 1 is over."}`
	for _, tc := range []struct {
		name, said, tool string
		streams          []scriptedStream
		want             string
		calls            int
	}{
		{"asked which day", "Add a day trip to Arashiyama on Friday", "create_itinerary_items", []scriptedStream{
			toolStream("create_itinerary_items"),
			stream(text("Friday has already passed. Which day do you mean?"), done("end_turn")),
		}, "Friday has already passed. Which day do you mean?\n\n" + nothingChangedNote, 1},
		{"said nothing at first", "Move the ramen to Friday", "move_itinerary_items", []scriptedStream{
			toolStream("move_itinerary_items"), stream(done("end_turn")),
			stream(text("Friday is over. Which day?"), done("end_turn")),
		}, "Friday is over. Which day?\n\n" + nothingChangedNote, 1},
		{"said it was done", "we had okonomiyaki last night, put it in the plan", "create_itinerary_items", []scriptedStream{
			toolStream("create_itinerary_items"),
			stream(text("Adding that memory to yesterday for you.\n\nDone — logged on Day 2 (Sat Dec 26) as the last item of the day: **Okonomiyaki at Issen Yoshoku**."), done("end_turn")),
			toolStream("create_itinerary_items"),
			stream(text("Okonomiyaki is on Day 2 now."), done("end_turn")),
		}, "Okonomiyaki is on Day 2 now.", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := &scriptedProvider{streams: tc.streams}
				svc, _ := planService(provider)
				tool := &answersTool{fakeTool: fakeTool{name: tc.tool}, answers: []string{over, `{"persisted":true,"moved_count":1,"newly_created_count":1}`}}
				events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: tc.said, Mode: "planning", ExtraTools: []tools.Tool{tool}})
				if got := completed(events); got != tc.want {
					t.Errorf("reply = %q, want %q", got, tc.want)
				}
				if len(tool.steps) != tc.calls {
					t.Errorf("the tool was called %d times, want %d", len(tool.steps), tc.calls)
				}
				last := provider.requests[len(provider.requests)-1].Messages
				if got := last[len(last)-1].Content; strings.Contains(got, "call again now") {
					t.Errorf("the model was told %q", got)
				}
			})
		})
	}
}

// The traveler did ask for the move, and nothing but a changed booking makes it
// right.
func TestReply_WhatIsBookedStaysWhereItIs(t *testing.T) {
	const booked, reply = `{"status":"it_is_booked","moved_count":0,"message":"NOTHING WAS MOVED: booked for the day it is on: \"Train\"."}`, "The train is booked for Thursday. Change it with the railway first."
	for name, streams := range map[string][]scriptedStream{
		"said so":               {toolStream("move_itinerary_items"), stream(text(reply), done("end_turn"))},
		"said nothing at first": {toolStream("move_itinerary_items"), stream(done("end_turn")), stream(text(reply), done("end_turn"))},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := &scriptedProvider{streams: streams}
				svc, _ := planService(provider)
				move := &answersTool{fakeTool: fakeTool{name: "move_itinerary_items"}, answers: []string{booked}}
				create := &answersTool{fakeTool: fakeTool{name: "create_itinerary_items"}, answers: []string{`{"persisted":true}`}}
				events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "Add the train to Friday instead", Mode: "planning", ExtraTools: []tools.Tool{move, create}})
				if got := completed(events); got != reply+"\n\n"+nothingChangedNote || len(move.steps) != 1 || len(create.steps) != 0 {
					t.Errorf("reply = %q after %d moves and %d saves", got, len(move.steps), len(create.steps))
				}
				last := provider.requests[len(provider.requests)-1].Messages
				if got := last[len(last)-1].Content; strings.Contains(got, "call again now") {
					t.Errorf("the model was told %q", got)
				}
			})
		})
	}
}

// Of a batch with one item for a day that is over, the others are still wanted.
func TestReply_TheRestOfABatchIsStillSaved(t *testing.T) {
	const over = `{"status":"some_days_are_over","message":"NOTHING WAS CHANGED: Day 3 is over."}`
	for name, second := range map[string]scriptedStream{
		"said nothing":           stream(done("end_turn")),
		"claimed it and did not": stream(text("I've added ramen on Day 5 and tea on Day 6."), done("end_turn")),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := &scriptedProvider{streams: []scriptedStream{
					toolStream("create_itinerary_items"), second, toolStream("create_itinerary_items"),
					stream(text("Ramen and tea are on the plan."), done("end_turn")),
				}}
				svc, _ := planService(provider)
				create := &answersTool{fakeTool: fakeTool{name: "create_itinerary_items"}, answers: []string{over, `{"persisted":true,"newly_created_count":2}`}}
				events := sendWith(t, svc, SendMessageParams{UserID: traveler, Content: "Build my itinerary for the rest of the trip", Mode: "planning", ExtraTools: []tools.Tool{create}})
				if got := completed(events); got != "Ramen and tea are on the plan." || len(create.steps) != 2 {
					t.Errorf("reply = %q after %d calls", got, len(create.steps))
				}
			})
		})
	}
}
