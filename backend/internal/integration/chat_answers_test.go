//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
)

const companion = toquiv1.ChatMode_CHAT_MODE_COMPANION

// "What day is the tea ceremony on now?", after it was moved in the app. The
// model saved it again on the day it remembered, and on another run deleted
// the one that had been moved.
func TestChat_AQuestionChangesNothingUnlessTheModelInsists(t *testing.T) {
	for _, mode := range []toquiv1.ChatMode{planning, companion} {
		e := newPlanEnv(t, 8, "3: Dinner | 5: Tea Shops")
		both := planToolTurn("call_copy", "create_itinerary_items", `{"items":[{"day_number":3,"order_in_day":1,"type":"activity","title":"Tea"}]}`)
		both = append(planToolTurn("call_drop", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Tea")))[:1], both...)
		provider := &recordingAIProvider{turns: [][]ai.Event{both, textTurn("Tea is on Day 5.")}}

		reply := e.say(provider, e.owner.ID, mode, "what day is the tea on now?")

		e.wantStored("after a question in "+mode.String(), "3: Dinner | 5: Tea Shops")
		if reply != "Tea is on Day 5.\n\nNothing on your plan was changed in this reply." {
			t.Errorf("reply = %q", reply)
		}
		// The model sent the second before it could read the first's answer.
		for _, call := range []string{"call_drop", "call_copy"} {
			got := e.planResult(call)
			if !strings.Contains(got.Message, chat.HeldMessage) || !strings.Contains(got.raw, "["+e.ref("Tea")+"] Tea") || !strings.Contains(got.raw, `"through_day":8`) {
				t.Errorf("%s: result = %s, want it held, with the whole plan", call, got.raw)
			}
		}
	}
}

// Each of these was refused, as a question, however often the model called.
func TestChat_ARequestThatReadsAsAQuestionIsCarriedOutWhenTheModelRepeatsIt(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea")
	for i, message := range []string{
		"great! and what's on day 6?",
		"Perfect, thanks! What time is dinner on day 3?",
		"is it possible to have the tea on day 5?",
		"do you mind clearing day 3?",
		"are you able to clear day 5?",
		"is it ok to clear day 3?",
		"why not day 5?",
		"What's on day 3 goes to day 5",
		"where's the itinerary for days 6-8?",
	} {
		day := 5 - 2*(i%2)
		first, again := fmt.Sprintf("call_first_%d", i), fmt.Sprintf("call_again_%d", i)
		args := fmt.Sprintf(`{"items":[%q],"to_day":%d}`, e.ref("Tea"), day)
		provider := &recordingAIProvider{turns: [][]ai.Event{
			planToolTurn(first, "move_itinerary_items", args),
			planToolTurn(again, "move_itinerary_items", args),
			textTurn("It is moved."),
		}}

		e.say(provider, e.owner.ID, planning, message)

		e.wantStored(message, fmt.Sprintf("%d: Tea", day))
		if got := e.planResult(first); !strings.Contains(got.Message, chat.HeldMessage) || !strings.Contains(got.Message, "make the same call again") || !strings.Contains(got.Message, "do not ask them to confirm") {
			t.Errorf("%q: the first call was answered %s", message, got.raw)
		}
		if got := e.planResult(again).Message; !strings.Contains(got, "Moved 1 item") {
			t.Errorf("%q: the repeated call was answered %q", message, got)
		}
	}
}

func TestChat_ARequestPutAsAQuestionStillChangesThePlan(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea | 5: Shops")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_move", "move_itinerary_items", fmt.Sprintf(`{"items":[%q],"to_day":5}`, e.ref("Tea"))),
		textTurn("Tea is on Day 5."),
	}}
	e.say(provider, e.owner.ID, planning, "can you move the tea to day 5?")
	e.wantStored("after the request", "5: Shops Tea")
}

// The plan goes with the message in a chat under way, as it is then.
func TestChat_AMoveInTheAppIsShownBesideTheNextMessage(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea Dinner")
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Tea is on Day 3."), textTurn("Tea is on Day 5.")}}
	client := e.chatClient(provider)
	ask := &toquiv1.SendMessageRequest{TripId: e.trip.ID.String(), Content: "which day is tea?", Mode: planning}
	if _, err := e.send(client, e.owner.ID, ask); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM chat_sessions WHERE user_id = $1`, e.owner.ID.String()).Scan(&ask.SessionId); err != nil {
		t.Fatalf("load session: %v", err)
	}
	if _, err := e.reorderRPC(e.owner.ID, e.trip.ID, e.id("Tea"), 5, 1); err != nil {
		t.Fatalf("move tea in the app: %v", err)
	}
	if _, err := e.send(client, e.owner.ID, ask); err != nil {
		t.Fatalf("send again: %v", err)
	}

	if provider.calls() != 2 {
		t.Fatalf("the model was called %d times, want once for each question", provider.calls())
	}
	want := "  Day 3 (Mon Oct 18 2027):\n    1. [" + e.ref("Dinner") + "] Dinner\n" +
		"  Day 4 (Tue Oct 19 2027): nothing planned\n" +
		"  Day 5 (Wed Oct 20 2027):\n    1. [" + e.ref("Tea") + "] Tea\n" +
		"  Days 6-8 (Thu Oct 21 2027 to Sat Oct 23 2027): nothing planned\n"
	if got := provider.said[1]; !strings.HasPrefix(got, ask.Content) || !strings.Contains(got, want) {
		t.Errorf("the second question was sent as\n%s\nwant with it\n%s", got, want)
	}

	if e.count(`SELECT count(*) FROM chat_messages WHERE content LIKE '%Automated note%'`) != 0 {
		t.Error("the note was stored in the conversation")
	}
}

func TestChat_AViewersPlanNoteHasNoRefs(t *testing.T) {
	e := newPlanEnv(t, 8, "3: Tea")
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("Day 3.")}}
	e.say(provider, e.viewer.ID, planning, "which day is tea?")
	if got := provider.said[0]; !strings.Contains(got, "    1. Tea\n") || strings.Contains(got, e.ref("Tea")) {
		t.Errorf("a viewer's question was sent as %s", got)
	}
}

// An item created where another already is takes the place it was sent for.
func TestChat_NewItemsDoNotShareAPosition(t *testing.T) {
	for _, tc := range []struct{ name, plan, items, want string }{
		{"first on a day that has a first", "3: Dinner", `{"day_number":3,"order_in_day":1,"title":"Tea","type":"activity"}`, "3: Tea Dinner"},
		{"between two", "4: Temple Shops Dinner", `{"day_number":4,"order_in_day":2,"title":"Tea","type":"activity"}`, "4: Temple Tea Shops Dinner"},
		{"past the end", "4: Temple", `{"day_number":4,"order_in_day":9,"title":"Tea","type":"activity"}`, "4: Temple Tea"},
		{"several, two with one position", "4: Temple Shops", `{"day_number":4,"order_in_day":2,"title":"Tea","type":"activity"},{"day_number":4,"order_in_day":2,"title":"Lunch","type":"meal"},{"day_number":5,"order_in_day":3,"title":"Museum","type":"activity"}`, "4: Temple Tea Lunch Shops | 5: Museum"},
		{"sent out of order", "4: Temple Shops", `{"day_number":4,"order_in_day":3,"title":"Museum","type":"activity"},{"day_number":4,"order_in_day":1,"title":"Tea","type":"activity"}`, "4: Tea Temple Museum Shops"},
		{"times against the order sent", "5: Hike", `{"day_number":4,"order_in_day":1,"start_time":"16:00","title":"Tea","type":"activity"},{"day_number":4,"order_in_day":2,"title":"Walk","type":"activity"},{"day_number":4,"order_in_day":3,"start_time":"12:00","title":"Lunch","type":"meal"}`, "4: Lunch Walk Tea | 5: Hike"},
		{"with no position", "4: Temple Shops", `{"day_number":4,"title":"Tea","type":"activity"}`, "4: Temple Shops Tea"},
	} {
		e := newPlanEnv(t, 8, tc.plan)
		provider := &recordingAIProvider{turns: [][]ai.Event{
			planToolTurn("call_add", "create_itinerary_items", `{"items":[`+tc.items+`]}`),
			textTurn("Added."),
		}}
		e.say(provider, e.owner.ID, planning, "Add those.")
		e.wantStored(tc.name, tc.want)
	}
}

// A booking's own item is stored at position 0 until someone moves it.
func TestChat_ANewItemGoesAfterABookingThatWasNeverPlaced(t *testing.T) {
	e := newPlanEnv(t, 8, "1: Flight Temple")
	e.bookItem("Flight")
	if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET order_in_day = order_in_day - 1 WHERE trip_id = $1`, e.trip.ID); err != nil {
		t.Fatalf("place the flight at 0: %v", err)
	}
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"day_number":1,"order_in_day":1,"title":"Checkin","type":"activity"}]}`),
		textTurn("Added."),
	}}
	e.say(provider, e.owner.ID, planning, "Add checking in.")
	e.wantStored("beside the flight", "1: Flight Checkin Temple")
}

// The "make the tea 4pm" turn: created and deleted in turn until the steps ran
// out, on a delete.
func TestChat_AReplyOutOfStepsNamesWhatIsNotOnThePlan(t *testing.T) {
	e := newPlanEnv(t, 8, "4: Temple Tea Dinner")
	turns := [][]ai.Event{planToolTurn("call_del", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Tea")))}
	for i := range 5 {
		turns = append(turns, planToolTurn(fmt.Sprintf("call_%d", i), "web_search", `{"query":"tea"}`))
	}
	turns = append(turns, planToolTurn("call_last", "delete_itinerary_items", fmt.Sprintf(`{"items":[%q]}`, e.ref("Dinner"))), textTurn("Tea is at 4pm now, then dinner."))
	provider := &recordingAIProvider{turns: turns}

	reply := e.say(provider, e.owner.ID, planning, "make the tea 4pm")

	e.wantStored("after the turn", "4: Temple")
	if got := e.planResult("call_del").Message; !strings.Contains(got, "say in your reply that it is gone") {
		t.Errorf("the delete answered %q", got)
	}
	if want := "Taken off your plan in this reply, and not on it now: Tea; Dinner."; !strings.HasSuffix(reply, want) {
		t.Errorf("reply = %q, want it to end %q", reply, want)
	}
	if asked := provider.said[len(provider.said)-1]; !strings.Contains(asked, "Existing itinerary (1 items)") || strings.Contains(asked, "] Dinner") {
		t.Errorf("the summary was asked for with %q, want the plan as stored", asked)
	}
}

// Tokyo then Kyoto, flipped. The model deleted the old train and made a new one
// on the wrong day, or turned its title round and left it on day 1. Here it
// does what the result asks for, which is only the edit.
func TestChat_ASwapKeepsTheTrainBetweenTheTwoCities(t *testing.T) {
	e := newPlanEnv(t, 8, "1: Narita Shibuya | 4: Asakusa | 5: Shinkansen Nishiki | 6: Bus Kinkakuji | 8: Fushimi")
	e.journeys("Narita", "Shinkansen", "Bus")
	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_flip", "move_itinerary_items", `{"from_day":5,"to_day":1,"day_count":4,"existing":"swap"}`),
		planToolTurn("call_turn", "edit_itinerary_items", fmt.Sprintf(`{"items":[{"ref":%q,"title":"ToTokyo","location_name":"Tokyo Station"}]}`, e.ref("Shinkansen"))),
		textTurn("Flipped."),
	}}, e.owner.ID, planning, "actually kyoto first, then tokyo. flip it.")

	e.wantStored("after the flip", "1: Nishiki | 2: Bus Kinkakuji | 4: Fushimi | 5: ToTokyo Narita Shibuya | 8: Asakusa")
	got := e.planResult("call_flip")
	if want := "[" + e.ref("Shinkansen") + `] "Shinkansen" is now on Day 5, which is its right place: that is where the traveler goes from the first part of the trip to the second. Do not move it, delete it or add another. It now runs the other way, from where "Fushimi" is to where "Shibuya" is, so make`; !strings.HasPrefix(got.Message, want) {
		t.Errorf("the swap answered %q, want it to begin %q", got.Message, want)
	}
	if want := "[" + e.ref("Narita") + `] "Narita", which opened the trip, is now on Day 5.`; !strings.Contains(got.Message, want) {
		t.Errorf("the swap answered %q, want it to say %q", got.Message, want)
	}
	var result struct {
		Moved, Unchanged []struct{ Ref string }
	}
	if err := json.Unmarshal([]byte(got.raw), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Moved) != 7 || len(result.Unchanged) != 1 || result.Unchanged[0].Ref != e.ref("Shinkansen") {
		t.Errorf("moved = %v and unchanged = %v, want the train alone where it was", result.Moved, result.Unchanged)
	}
}

func (e *planEnv) journeys(names ...string) {
	e.t.Helper()
	for _, name := range names {
		if _, err := e.pool.Exec(context.Background(), `UPDATE itinerary_items SET type = 'transport' WHERE id = $1`, e.id(name)); err != nil {
			e.t.Fatalf("make %s a journey: %v", name, err)
		}
	}
}

func TestChat_ASwapGoesThereAndBack(t *testing.T) {
	const flip = `"from_day":5,"day_count":4,"to_day":1`
	// What a swap asks about, and the answer.
	type question struct{ about, answer string }
	for _, tc := range []struct {
		name, plan, journeys, swap string
		there                      question
		swapped                    string
		back                       question
	}{
		{"a city flip", "1: Shibuya | 4: Asakusa | 5: Train Nishiki | 8: Fushimi", "Train", flip,
			question{}, "1: Nishiki | 4: Fushimi | 5: Train Shibuya | 8: Asakusa", question{}},
		{"with an arrival and a flight home", "1: Narita Shibuya | 4: Asakusa | 5: Train Nishiki | 8: Fushimi Home", "Narita Train Home", flip,
			question{}, "1: Nishiki | 4: Fushimi Home | 5: Train Narita Shibuya | 8: Asakusa", question{"Home Train Narita", "Train"}},
		{"a metro on the evening of the train", "1: Shibuya | 4: Asakusa | 5: Train Nishiki Metro | 8: Fushimi", "Metro Train", flip,
			question{"Train", "Train"}, "1: Nishiki Metro | 4: Fushimi | 5: Train Shibuya | 8: Asakusa", question{}},
		{"a train that comes to a day with a metro", "1: Shibuya Metro | 4: Asakusa | 5: Train Nishiki | 8: Fushimi", "Metro Train", flip,
			question{}, "1: Nishiki | 4: Fushimi | 5: Train Shibuya Metro | 8: Asakusa", question{"Train", "Train"}},
		{"a day trip at the edge of a block", "1: Gion | 2: Out Nara Back | 3: Ueno | 4: Ginza", "Out Back", `"from_day":3,"day_count":2,"to_day":1`,
			question{"Back", "none"}, "1: Ueno | 2: Ginza | 3: Gion | 4: Out Nara Back", question{}},
		{"single days, a day trip", "2: Out Nara Back | 3: Kinkakuji Ramen", "Out Back", `"from_day":2,"to_day":3`,
			question{}, "2: Kinkakuji Ramen | 3: Out Nara Back", question{}},
		{"single days, a metro", "2: Gion | 3: Metro Arashiyama", "Metro", `"from_day":3,"to_day":2`,
			question{}, "2: Metro Arashiyama | 3: Gion", question{}},
		{"single days, an arrival", "1: Arrive Shibuya | 2: Asakusa Ueno", "Arrive", `"from_day":1,"to_day":2`,
			question{}, "1: Asakusa Ueno | 2: Arrive Shibuya", question{}},
	} {
		e := newPlanEnv(t, 8, tc.plan)
		e.journeys(strings.Fields(tc.journeys)...)
		stored := tc.plan
		// What the model sends unasked, the wrong journey here, changes nothing.
		unasked := fmt.Sprintf(`,"journey_between":[%q]`, e.ref(strings.Fields(tc.journeys)[0]))
		for _, way := range []struct {
			name, unasked, want string
			question
		}{
			{tc.name + ", swapped", unasked, tc.swapped, tc.there},
			{tc.name + ", swapped back", "", tc.plan, tc.back},
		} {
			call := `{` + tc.swap + `,"existing":"swap"` + way.unasked + `}`
			if way.about != "" {
				e.say(&recordingAIProvider{turns: [][]ai.Event{
					planToolTurn("call_bare", "move_itinerary_items", `{`+tc.swap+`}`),
					planToolTurn("call_swap", "move_itinerary_items", `{`+tc.swap+`,"existing":"swap"}`),
					textTurn("Which?"),
				}}, e.owner.ID, planning, "swap them.")
				e.wantStored(way.name+", asked", stored)
				for id, code := range map[string]string{"call_bare": "existing_needed", "call_swap": "journey_needed"} {
					got := e.planResult(id)
					if got.Error != code || !strings.Contains(got.Message, `{`+tc.swap+`,"existing":"swap","journey_between":["none"]}`) {
						t.Errorf("%s: %s answered %s, want %s with the call to make", way.name, id, got.raw, code)
					}
					for _, title := range strings.Fields(way.about) {
						if !strings.Contains(got.Message, "["+e.ref(title)+"]") {
							t.Errorf("%s: %s does not name %s", way.name, id, title)
						}
					}
				}
				answer := way.answer
				if answer != "none" {
					answer = e.ref(answer)
				}
				call = fmt.Sprintf(`{%s,"existing":"swap","journey_between":[%q]}`, tc.swap, answer)
			}
			e.say(&recordingAIProvider{turns: [][]ai.Event{
				planToolTurn("call_do", "move_itinerary_items", call),
				textTurn("Swapped."),
			}}, e.owner.ID, planning, "swap them.")
			e.wantStored(way.name, way.want)
			stored = way.want
		}
	}
}

func TestChat_AFlipThatDoesNotSaySwapIsAskedAndNotPiledUp(t *testing.T) {
	const plan = "1: Shibuya | 2: Asakusa | 3: Nishiki | 4: Fushimi"
	e := newPlanEnv(t, 5, plan)
	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_piled", "move_itinerary_items", `{"from_day":3,"to_day":1,"day_count":2}`),
		textTurn("Which way round?"),
	}}, e.owner.ID, planning, "actually kyoto first, then tokyo. flip it.")
	e.wantStored("after the call without existing", plan)
	if got := e.planResult("call_piled"); got.Error != "existing_needed" || !strings.Contains(got.Message, "Days 1-2 (2 items)") {
		t.Errorf("the call answered %s", got.raw)
	}

	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_free", "move_itinerary_items", `{"from_day":4,"to_day":5}`),
		planToolTurn("call_swap", "move_itinerary_items", `{"from_day":3,"to_day":1,"day_count":2,"existing":"swap"}`),
		textTurn("Flipped."),
	}}, e.owner.ID, planning, "move day 4 to day 5 and flip the rest.")
	e.wantStored("after a move onto an empty day and a swap", "1: Nishiki | 3: Shibuya | 4: Asakusa | 5: Fushimi")
}

func TestChat_AQuestionAboutWhatIsNearSavesNothing(t *testing.T) {
	e := newPlanEnv(t, 8, "1: Shrine")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"title":"Ramen","type":"meal"}]}`),
		textTurn("Yes: Gion Duck Noodles."),
	}}
	e.say(provider, e.owner.ID, planning, "is there a good ramen place near day 1's things?")
	e.wantStored("after the question", "1: Shrine")
}

func TestChat_IdeasAskedForAreHeldAndSavedOnlyWhenTheModelInsists(t *testing.T) {
	e := newPlanEnv(t, 8, "1: Shrine")
	const garden = `{"items":[{"title":"Garden","type":"activity","day_number":2}]}`
	reply := e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_ideas", "create_itinerary_items", garden),
		textTurn("The garden is lovely."),
	}}, e.owner.ID, planning, "what could we do on day 2? just ideas for now")
	e.wantStored("after asking for ideas", "1: Shrine")
	if got := e.planResult("call_ideas").Message; !strings.HasPrefix(got, chat.HeldIdeasMessage) || !strings.Contains(got, "give them the ideas") || strings.Contains(got, "in the form of a question") {
		t.Errorf("the create answered %q", got)
	}
	if !strings.HasSuffix(reply, "Nothing on your plan was changed in this reply.") {
		t.Errorf("reply = %q", reply)
	}

	e.say(&recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_first", "create_itinerary_items", garden),
		planToolTurn("call_again", "create_itinerary_items", garden),
		textTurn("Added."),
	}}, e.owner.ID, planning, "the garden on day 2 sounds right. for day 3, just ideas")
	e.wantStored("after the model insisted", "1: Shrine | 2: Garden")
}

func TestChat_AnItemWithNoDayIsReportedAsTheToolsChoice(t *testing.T) {
	e := newPlanEnv(t, 8, "1: Shrine")
	provider := &recordingAIProvider{turns: [][]ai.Event{
		planToolTurn("call_add", "create_itinerary_items", `{"items":[{"title":"Ramen","type":"meal"}]}`),
		textTurn("Added."),
	}}
	e.say(provider, e.owner.ID, planning, "find us a ramen place near day 1's things")
	e.wantStored("after the request", "1: Shrine | 2: Ramen")
	got := e.planResult("call_add").Message
	for _, want := range []string{"came with no day_number, so the tool put them on Day 2.", "the tool's choice, not the user's", "move it there now by its ref"} {
		if !strings.Contains(got, want) {
			t.Errorf("the create answered %q, want it to say %q", got, want)
		}
	}
}
