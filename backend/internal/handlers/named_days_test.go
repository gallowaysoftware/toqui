package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

func TestDatesNamed(t *testing.T) {
	for said, want := range map[string]string{
		`Add "Thermal bath" on 22 Nov pleaes`:          "11-22",
		"Can you add it on 3 May please?":              "05-03",
		"Move the train to November 2, not the 1st.":   "11-02",
		"on March 20th, 2027":                          "03-20-2027",
		"am 5. März und am 7. Dezember":                "03-05 12-07",
		"le vendredi 18 juin à 13h00":                  "06-18",
		"el lunes 11 de enero, por favor":              "01-11",
		"il 1º febbraio, em 4 de março":                "02-01 03-04",
		"6月18日に":                                       "06-18",
		"2027-03-14":                                   "03-14-2027",
		"in March 2027, day 5, 12 marbles, at 18:45":   "",
		"may 1 person skip it? we are 2 mayors":        "",
		"Day 3 may be better, dinner at 7 may be late": "",
		"Plan May 3-5 for us":                          "",
		"from 3 to 5 May":                              "",
		"du 3 au 5 mai":                                "",
		"move the hike from December 29 to day 4":      "",
		"the week starting on December 26":             "",
		"from December 26 to December 29":              "",
		"December 26 to December 29":                   "",
		"26. Dezember bis 29. Dezember":                "",
		"On 22 May, get us a table":                    "05-22",
		"a spa on 22 Nov, 2-3 hours":                   "11-22",
		"December 26, 2026 to December 29, 2026":       "",
		"Tasting on 22 Nov, 14-16 Uhr":                 "11-22",
		"el día 22 de noviembre":                       "11-22",
		"flight on 5 March 1130":                       "03-05",
		"room 12, table for 4 on Friday, flight 1130":  "",
	} {
		var got []string
		for _, d := range datesNamed(said, false) {
			s := time.Date(2000, d.month, d.day, 0, 0, 0, 0, time.UTC).Format("01-02")
			if d.year != 0 {
				s += "-" + time.Date(d.year, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006")
			}
			got = append(got, s)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("datesNamed(%q) = %v, want %s", said, got, want)
		}
	}
}

func TestTimeNamed(t *testing.T) {
	for said, want := range map[string]string{
		`Add "Swimming pool break" to our Friday plans at 18:45, please.`: "18:45",
		"Jazz evening le vendredi 18 juin à 13h00 ?":                      "13:00",
		"dinner at 7pm":                       "19:00",
		"brunch 11.30 am? no: 11:30 a.m.":     "11:30",
		"um 9 Uhr":                            "09:00",
		"12am snack":                          "00:00",
		"18時30分にラーメン":                         "18:30",
		"add ramen, we land at 18:45":         "18:45", // held once, and then saved without
		"nothing before 10am":                 "",
		"from 9:00 to 11:00":                  "",
		"we want ramen and it closes by 9 pm": "",
		"add a hike of 3 hours":               "",
		"add a 2h walking tour":               "",
		"1h30 food tour":                      "",
		"une balade de 2 heures":              "",
		"3時間のハイキング":                           "",
		"Jazz à 9h30":                         "09:30",
		"Jazz 18h30":                          "18:30",
		"it costs 12.50":                      "",
	} {
		if got := timeNamed(said); got != want {
			t.Errorf("timeNamed(%q) = %q, want %q", said, got, want)
		}
	}
}

// saves stands for create_itinerary_items, and keeps what it was sent.
type saves struct{ sent []string }

func (s *saves) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{Name: "create_itinerary_items"}
}

func (s *saves) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	s.sent = append(s.sent, string(args))
	return json.RawMessage(`{}`), nil
}

func TestHoldWrongDays_ByWhatTheMessageNames(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC) // a Friday; today is Day 3 of 7
	for _, tc := range []struct{ name, said, args, status, sent string }{
		{"a date that is not of the trip", "add a spa on 22 Nov", `{"items":[{"day_number":4,"title":"Spa"}]}`, "date_outside_trip", ""},
		{"in Spanish, by its day", "Añade un spa el día 22 de noviembre por la mañana", `{"items":[{"day_number":4,"title":"Spa"}]}`, "date_outside_trip", ""},
		{"in Portuguese", "Adicione um spa no dia 22 de novembro", `{"items":[{"day_number":4,"title":"Spa"}]}`, "date_outside_trip", ""},
		{"in German, in the morning", "Füge am 22. November am Morgen ein Spa hinzu", `{"items":[{"day_number":4,"title":"Spa"}]}`, "date_outside_trip", ""},
		{"a rental over several days", "Add a rental car from December 26 to December 29", `{"items":[{"title":"Car"}]}`, "", `{"items":[{"title":"Car"}]}`},
		{"a day that is over", "We went to the spa on December 26. Add another spa visit", `{"items":[{"title":"Spa"}]}`, "another_day_was_named", ""},
		{"beside another, with a date", "Add a coffee after the spa on December 26", `{"items":[{"title":"Coffee","after":"3a20af00"}]}`, "", `{"items":[{"title":"Coffee","after":"3a20af00"}]}`},
		{"yesterday morning in Spanish", "Ayer por la mañana desayunamos en Marlow, apúntalo", `{"items":[{"day_number":3,"title":"Breakfast"}]}`, "another_day_was_named", ""},
		{"with its weekday", "add a spa on Friday 8 January", `{"items":[{"title":"Spa"}]}`, "date_outside_trip", ""},
		{"a date that is not of the trip, and a day", "we fly home on 8 January, add a spa on day 4", `{"items":[{"day_number":4,"title":"Spa"}]}`, "", `{"items":[{"day_number":4,"title":"Spa"}]}`},
		{"another date than the one named", "add a spa on December 29", `{"items":[{"day_number":4,"title":"Spa"}]}`, "another_day_was_named", ""},
		{"the date named", "add a spa on December 29", `{"items":[{"day_number":5,"title":"Spa"}]}`, "", `{"items":[{"day_number":5,"title":"Spa"}]}`},
		{"no day, and a date named", "add a spa on December 29", `{"items":[{"title":"Spa"}]}`, "", `{"items":[{"day_number":5,"title":"Spa"}]}`},
		{"no day, and a weekday named", "add a spa to our Monday plans", `{"items":[{"title":"Spa"}]}`, "", `{"items":[{"day_number":4,"title":"Spa"}]}`},
		{"no day, and two named", "add a spa on Monday or on Tuesday", `{"items":[{"title":"Spa"}]}`, "", `{"items":[{"title":"Spa"}]}`},
		{"beside another item", "add a spa on Monday", `{"items":[{"title":"Spa","after":"3a20af00"}]}`, "", `{"items":[{"title":"Spa","after":"3a20af00"}]}`},
		{"yesterday on today", "we had lunch at Marlow yesterday, note it", `{"items":[{"day_number":3,"title":"Lunch"}]}`, "another_day_was_named", ""},
		{"yesterday", "lunch at Marlow yesterday, note it", `{"items":[{"day_number":2,"title":"Lunch"}]}`, "", `{"items":[{"day_number":2,"title":"Lunch"}]}`},
		{"yesterday, with no day", "Mittagessen gestern im Marlow, bitte notieren", `{"items":[{"title":"Lunch"}]}`, "another_day_was_named", ""},
		{"yesterday in French", "on a déjeuné chez Marlow hier, note-le", `{"items":[{"day_number":3,"title":"Lunch"}]}`, "another_day_was_named", ""},
		{"here in German", "Such ein Café hier in der Nähe und füg es hinzu", `{"items":[{"day_number":3,"title":"Cafe"}]}`, "", `{"items":[{"day_number":3,"title":"Cafe"}]}`},
		{"the last night", "Add a special dinner for our last night", `{"items":[{"day_number":7,"title":"Dinner"}]}`, "", `{"items":[{"day_number":7,"title":"Dinner"}]}`},
		{"yesterday, and a day by number", "The museum was closed yesterday, put it on day 5", `{"items":[{"day_number":5,"title":"Museum"}]}`, "", `{"items":[{"day_number":5,"title":"Museum"}]}`},
		{"yesterday, and what is left", "Yesterday was exhausting. Plan easy things for the rest of the trip", `{"items":[{"day_number":4,"title":"Spa"}]}`, "", `{"items":[{"day_number":4,"title":"Spa"}]}`},
		{"a date of something else", "Add a spa on Monday, we fly home on 8 January", `{"items":[{"day_number":4,"title":"Spa"}]}`, "", `{"items":[{"day_number":4,"title":"Spa"}]}`},
		{"a date of something else, and tomorrow", "Add a spa tomorrow, her birthday is on 8 January", `{"items":[{"day_number":4,"title":"Spa"}]}`, "", `{"items":[{"day_number":4,"title":"Spa"}]}`},
		{"a date it is on now", "add the hike of December 29 to day 4 too", `{"items":[{"day_number":4,"title":"Hike"}]}`, "", `{"items":[{"day_number":4,"title":"Hike"}]}`},
		{"next Sunday, on a Sunday", "add a spa for next Sunday", `{"items":[{"title":"Spa"}]}`, "", `{"items":[{"title":"Spa"}]}`},
		{"nothing at all", "add a spa on December 29", `{"items":[null]}`, "", `{"items":[null]}`},
		{"several with no day", "add a spa and tea on December 29", `{"items":[{"title":"Spa"},{"title":"Tea"}]}`, "", `{"items":[{"title":"Spa"},{"title":"Tea"}]}`},
		{"yesterday, and another day", "yesterday was hard, add a spa today", `{"items":[{"day_number":3,"title":"Spa"}]}`, "", `{"items":[{"day_number":3,"title":"Spa"}]}`},
		{"a time that is left out", "add jazz at 18:45", `{"items":[{"day_number":4,"title":"Jazz"}]}`, "a_time_was_named", ""},
		{"a time", "add jazz at 18:45", `{"items":[{"day_number":4,"title":"Jazz","start_time":"18:45"}]}`, "", `{"items":[{"day_number":4,"title":"Jazz","start_time":"18:45"}]}`},
		{"a time and several items", "plan day 4, dinner at 18:45", `{"items":[{"day_number":4,"title":"Jazz"},{"day_number":4,"title":"Tea"}]}`, "", `{"items":[{"day_number":4,"title":"Jazz"},{"day_number":4,"title":"Tea"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			save := &saves{}
			raw, err := holdWrongDays([]tools.Tool{save}, tc.said, start, 3, 7)[0].Execute(context.Background(), json.RawMessage(tc.args))
			if err != nil {
				t.Fatal(err)
			}
			var got struct{ Status string }
			_ = json.Unmarshal(raw, &got)
			if got.Status != tc.status || strings.Join(save.sent, " ") != tc.sent && !sameJSON(save.sent, tc.sent) {
				t.Errorf("status %q, sent %v: %s", got.Status, save.sent, raw)
			}
		})
	}
}

// A plan is saved day by day: each reason holds the calls of one step alone.
func TestHeldDays_HoldsOnceForEachReason(t *testing.T) {
	held := &heldDays{}
	for i, tc := range []struct {
		why  string
		call int
		want bool
	}{{"yesterday", 0, true}, {"yesterday", 0, true}, {"time", 1, true}, {"yesterday", 1, false}, {"yesterday", 2, false}, {"time", 2, false}} {
		if got := held.holdsOnce(tc.why, tc.call); got != tc.want {
			t.Errorf("%d: %s in call %d held = %v", i, tc.why, tc.call, got)
		}
	}
}

type tripUpdate struct{ saves }

func (*tripUpdate) Definition() ai.ToolDefinition { return ai.ToolDefinition{Name: "update_trip"} }

func TestHoldWrongDays_NotOnceTheTripIsChanged(t *testing.T) {
	save, start := &saves{}, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	gated := holdWrongDays([]tools.Tool{save, &tripUpdate{}}, "the trip starts on 3 May now, add a spa that day", start, 1, 7)
	for i, tc := range []struct {
		tool int
		args string
		sent int
	}{
		{1, `{"title":"Rome"}`, 0},
		{0, `{"items":[{"day_number":1,"title":"Spa"}]}`, 0},
		{1, `{"start_date":"2027-05-03"}`, 0},
		{0, `{"items":[{"day_number":1,"title":"Spa"}]}`, 1},
	} {
		if _, err := gated[tc.tool].Execute(context.Background(), json.RawMessage(tc.args)); err != nil {
			t.Fatal(err)
		}
		if len(save.sent) != tc.sent {
			t.Errorf("%d: %d saved, want %d", i, len(save.sent), tc.sent)
		}
	}
}

func sameJSON(sent []string, want string) bool {
	if len(sent) != 1 || want == "" {
		return false
	}
	var a, b any
	_ = json.Unmarshal([]byte(sent[0]), &a)
	_ = json.Unmarshal([]byte(want), &b)
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestOverLine(t *testing.T) {
	end := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at, zone string
		over     bool
	}{
		{"2026-12-26T14:00:00Z", "Asia/Tokyo", false},
		{"2026-12-26T16:00:00Z", "Asia/Tokyo", true},
		{"2026-12-27T01:00:00Z", "America/Toronto", false},
		{"2026-12-27T06:00:00Z", "Asia/Tokyo+Pacific/Honolulu", false},
		{"2026-12-27T11:00:00Z", "Asia/Tokyo+Pacific/Honolulu", true},
		{"2026-12-27T06:00:00Z", "", false}, // still the 26th somewhere
		{"2026-12-27T13:00:00Z", "", true},
	} {
		now, _ := time.Parse(time.RFC3339, tc.at)
		zone, device, _ := strings.Cut(tc.zone, "+")
		if got := overLine(now, device, zone, &end); strings.Contains(got, "THIS TRIP IS OVER: its last day was Saturday, December 26, 2026, yesterday.") != tc.over {
			t.Errorf("at %s in %q: %q", tc.at, tc.zone, got)
		}
	}
}

func TestMove_WhatIsBookedIsHeldOnce(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	plan := func(dinnerOn int) *fakePlan {
		items := kyoto()
		items[3].BookingDate = pgtype.Date{Time: start.AddDate(0, 0, dinnerOn-1), Valid: true}
		return &fakePlan{items: items, trip: dbgen.Trip{StartDate: pgtype.Date{Time: start, Valid: true}}}
	}
	const dinner, hike = dinnerID, hikeID
	for _, tc := range []struct {
		name, args string
		bookedFor  int
		held       bool
	}{
		{"off its day", `{"items":["` + dinner + `"],"to_day":5,"existing":"keep"}`, 7, true},
		{"next to an item of another day", `{"items":["` + dinner + `"],"after":"` + hike + `","existing":"keep"}`, 7, true},
		{"within its day", `{"items":["` + dinner + `"],"to_day":7,"existing":"keep"}`, 7, false},
		{"back to its day", `{"items":["` + dinner + `"],"to_day":6,"existing":"keep"}`, 6, false},
		{"with one that is not booked", `{"items":["` + hike + `","` + dinner + `"],"to_day":5,"existing":"keep"}`, 7, true},
		{"what is not booked", `{"items":["` + hike + `"],"to_day":5,"existing":"keep"}`, 7, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := plan(tc.bookedFor)
			move := NewMoveItineraryTool(p, uuid.New(), uuid.New())
			move.turn = &planTurn{}
			_, raw := runPlanTool(t, move, tc.args)
			if held := strings.Contains(raw, "it_is_booked"); held != tc.held || (len(p.calls) == 0) != tc.held {
				t.Fatalf("held = %v with %d changes: %s", held, len(p.calls), raw)
			}
		})
	}
	turn, dinnerItem, hikeItem := &planTurn{}, kyoto()[3:], kyoto()[:1]
	for i, tc := range []struct {
		items []dbgen.ItineraryItem
		call  int
		want  bool
	}{{nil, 0, false}, {dinnerItem, 0, true}, {dinnerItem, 0, true}, {hikeItem, 1, true}, {dinnerItem, 1, false}} {
		if got := turn.holdsBooked(tc.items, tc.call); got != tc.want {
			t.Errorf("%d: held = %v", i, got)
		}
	}
}

func TestHoldWrongDays_AMoveFromOneDateToAnother(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		said   string
		day    int
		status string
	}{
		{"Move the spa from December 28 to January 5", 5, "date_outside_trip"},
		{"Move the spa from December 28 to 5 January", 5, "date_outside_trip"},
		{"Move the spa from December 28 to December 30", 5, "another_day_was_named"},
		{"Move the spa on December 28 to December 30", 5, "another_day_was_named"},
		{"Move the spa from December 28 to December 30", 6, ""},
		{"move the hike from December 29 to day 4", 4, ""},
	} {
		plan := &fakePlan{items: kyoto()}
		move := holdWrongDays([]tools.Tool{NewMoveItineraryTool(plan, uuid.New(), uuid.New())}, tc.said, start, 1, 7)[0]
		_, raw := runPlanTool(t, move, fmt.Sprintf(`{"items":[%q],"to_day":%d,"existing":"keep"}`, hikeID, tc.day))
		var got struct{ Status string }
		_ = json.Unmarshal([]byte(raw), &got)
		if got.Status != tc.status || (len(plan.calls) == 0) != (tc.status != "") {
			t.Errorf("%q to day %d: %s", tc.said, tc.day, raw)
		}
	}
	if got := daysByNumber("day 5 may be better"); len(got) != 1 || got[0] != 5 {
		t.Errorf("daysByNumber = %v", got)
	}
}

func TestMoveTool_OneItemNamedIsNotItsDay(t *testing.T) {
	plan := func() []dbgen.ItineraryItem {
		return append(kyoto(), planItem(uuid.NewString(), 7, 2, "Picnic lunch"), booked(planItem(uuid.NewString(), 3, 4, "Train 4136 Kyoto - Osaka")))
	}
	for name, tc := range map[string]struct {
		said, args string
		held       bool
	}{
		"an item on the day":               {"Push Onsen or sento soak to day 5", `{"from_day":3,"to_day":5}`, true},
		"two items to swap":                {"swap onsen or sento soak and picnic lunch", `{"from_day":3,"to_day":7,"existing":"swap"}`, true},
		"only on the other day of a swap":  {"swap picnic lunch to day 3", `{"from_day":3,"to_day":7,"existing":"swap"}`, true},
		"on the day moved to, and no swap": {"put day 3 with the picnic lunch", `{"from_day":3,"to_day":7,"existing":"keep"}`, false},
		"a booked ride by its kind":        {"Move the train to November 2", `{"from_day":3,"to_day":5}`, true},
		"another ride":                     {"Move the flight to November 2", `{"from_day":3,"to_day":5}`, false},
		"alone among what can move":        {"move picnic lunch to day 5", `{"from_day":7,"to_day":5}`, false},
		"the day":                          {"move day 3 to day 5", `{"from_day":3,"to_day":5}`, false},
		"the whole day, by an item":        {"move everything on the day of the onsen or sento soak to day 5", `{"from_day":3,"to_day":5}`, false},
		"the day called by an item":        {"move the onsen or sento soak day to day 5", `{"from_day":3,"to_day":5}`, false},
		"an item and then its day":         {"put onsen or sento soak day 5", `{"from_day":3,"to_day":5}`, true},
		"an item and the rest":             {"move onsen or sento soak and the rest of that day to day 5", `{"from_day":3,"to_day":5}`, false},
		"a day without one item":           {"move day 3 to day 5 but leave onsen or sento soak", `{"from_day":3,"to_day":5}`, true},
		"two days":                         {"day 3 and day 7 should trade, so onsen or sento soak is later", `{"from_day":3,"to_day":7,"existing":"swap"}`, false},
		"an item from day to day":          {"move onsen or sento soak from day 3 to day 5", `{"from_day":3,"to_day":5}`, true},
		"the last day of the trip":         {"move onsen or sento soak to the last day of the trip", `{"from_day":3,"to_day":7}`, true},
		"the rest stays":                   {"move onsen or sento soak to day 5 and leave the rest as it is", `{"from_day":3,"to_day":5}`, true},
		"everything else stays":            {"move onsen or sento soak to day 5, everything else stays", `{"from_day":3,"to_day":5}`, true},
		"items by their days":              {"swap day 3's onsen or sento soak with day 7's picnic lunch", `{"from_day":3,"to_day":7,"existing":"swap"}`, true},
		"an item, and another by its day":  {"swap onsen or sento soak on day 3 with day 7's picnic lunch", `{"from_day":3,"to_day":7,"existing":"swap"}`, true},
		"an item by its day":               {"move day 3 onsen or sento soak to day 5", `{"from_day":3,"to_day":5}`, true},
		"a day, with what is on it":        {"move day 3 to day 5, onsen or sento soak and all", `{"from_day":3,"to_day":5}`, false},
		"a part of a word":                 {"we want picnic lunches on day 5", `{"from_day":7,"to_day":5}`, false},
		"a run of days":                    {"move onsen or sento soak and the rest", `{"from_day":3,"to_day":5,"day_count":2}`, false},
	} {
		p := &fakePlan{items: plan(), edit: &trip.PlanEdit{}}
		move := NewMoveItineraryTool(p, uuid.New(), uuid.New())
		move.turn = &planTurn{said: tc.said}
		_, raw := runPlanTool(t, move, tc.args)
		if held := strings.Contains(raw, chat.HeldWholeDayStatus); held != tc.held || (len(p.calls) == 0) != held {
			t.Errorf("%s: %s", name, raw)
		}
	}
	for said, tc := range map[string]struct{ args, want string }{
		"move onsen or sento soak to day 7 and drop whatever was there": {`{"from_day":3,"to_day":7,"existing":"remove"}`, `Send existing "remove" with it`},
		"swap onsen or sento soak with what is on day 7":                {`{"from_day":3,"to_day":7,"existing":"swap"}`, "move that with a call of its own"},
		"onsen or sento soak and lunch & coffee in arashiyama to day 5": {`{"from_day":3,"to_day":5}`, `", "`},
	} {
		move := NewMoveItineraryTool(&fakePlan{items: plan(), edit: &trip.PlanEdit{}}, uuid.New(), uuid.New())
		move.turn = &planTurn{said: said}
		var got struct{ Message string }
		_, raw := runPlanTool(t, move, tc.args)
		_ = json.Unmarshal([]byte(raw), &got)
		if !strings.Contains(got.Message, tc.want) {
			t.Errorf("%q: %s", said, got.Message)
		}
	}
	p := &fakePlan{items: plan(), edit: &trip.PlanEdit{}}
	move := NewMoveItineraryTool(p, uuid.New(), uuid.New())
	move.turn = &planTurn{said: "swap onsen or sento soak and picnic lunch"}
	args := json.RawMessage(`{"from_day":3,"to_day":7,"existing":"swap"}`)
	for call, want := range []int{0, 0, 1} {
		if call == 2 { // the one before was in the same model call
			earlier := -1
			move.turn.day = &earlier
		}
		raw, err := move.Execute(context.Background(), args)
		if err != nil || len(p.calls) != want {
			t.Errorf("model call %d: %d moves, %v: %s", call, len(p.calls), err, raw)
		}
		if call == 0 && (!strings.Contains(string(raw), "to_day 7 for") || !strings.Contains(string(raw), "to_day 3 for")) {
			t.Errorf("the answer does not give both calls: %s", raw)
		}
	}
}
