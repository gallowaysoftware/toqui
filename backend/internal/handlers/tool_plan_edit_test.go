package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

var octoberTrip = dbgen.Trip{StartDate: pgtype.Date{Time: time.Date(2027, 10, 16, 0, 0, 0, 0, time.UTC), Valid: true}}

func ids(texts ...string) []uuid.UUID {
	out := make([]uuid.UUID, len(texts))
	for i, text := range texts {
		out[i] = uuid.MustParse(text)
	}
	return out
}

func wantCalls(t *testing.T, what string, plan *fakePlan, want ...fakePlanCall) {
	t.Helper()
	if fmt.Sprintf("%+v", plan.calls) != fmt.Sprintf("%+v", want) {
		t.Fatalf("%s: calls = %+v, want %+v", what, plan.calls, want)
	}
}

// planned is the days that hold something.
func planned(days []planDay) []int {
	var out []int
	for _, d := range days {
		if len(d.Items) > 0 {
			out = append(out, d.Day)
		}
	}
	return out
}

func TestPlanTools_TakeRefsAndDaysAndNothingElse(t *testing.T) {
	plan := &fakePlan{}
	del := NewDeleteItineraryTool(plan, uuid.New(), uuid.New()).Definition()
	move := NewMoveItineraryTool(plan, uuid.New(), uuid.New()).Definition()
	edit := NewEditItineraryTool(plan, uuid.New(), uuid.New()).Definition()
	for _, tc := range []struct {
		name     string
		params   json.RawMessage
		wantName string
		props    string
		required string
	}{
		{del.Name, del.Parameters, "delete_itinerary_items", "[days items]", "[]"},
		{move.Name, move.Parameters, "move_itinerary_items", "[after before day_count existing from_day items journey_between position to_day]", "[]"},
		{edit.Name, edit.Parameters, "edit_itinerary_items", "[items]", "[items]"},
	} {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(tc.params, &schema); err != nil {
			t.Fatalf("%s: schema is not JSON: %v", tc.wantName, err)
		}
		var props []string
		for name := range schema.Properties {
			props = append(props, name)
		}
		slices.Sort(props)
		if tc.name != tc.wantName || fmt.Sprint(props) != tc.props || fmt.Sprint(schema.Required) != tc.required {
			t.Errorf("%s takes %v (required %v), want %s taking %s (required %s)", tc.name, props, schema.Required, tc.wantName, tc.props, tc.required)
		}
	}
}

func TestDeleteItineraryTool_RemovesTheItemsNamedByRef(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:    octoberTrip,
		Removed: []dbgen.ItineraryItem{before[1]},
		Days:    []int{3},
		Plan:    []dbgen.ItineraryItem{before[0], planItem(onsenID, 3, 2, "Onsen or sento soak"), before[3]},
	}}
	tripID, userID := uuid.New(), uuid.New()

	out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, tripID, userID), `{"items":["d41d16ab"]}`)

	wantCalls(t, "delete by ref", plan, fakePlanCall{op: "remove", userID: userID, tripID: tripID, ids: ids(lunchID)})
	if out.Error != "" || out.RemovedCount == nil || *out.RemovedCount != 1 {
		t.Fatalf("result = %s, want one item removed and no error", raw)
	}
	if got := fmt.Sprint(out.Removed); got != "[map[day:Day 3 ref:d41d16ab title:Lunch & coffee in Arashiyama]]" {
		t.Errorf("removed = %s", got)
	}
	wantNow := []planDay{{Day: 3, Date: "Mon Oct 18 2027", Items: []string{"[04fa2fc7] Hike: Kurama to Kibune", "[d9486f84] Onsen or sento soak"}}}
	if fmt.Sprintf("%+v", out.PlanNow) != fmt.Sprintf("%+v", wantNow) {
		t.Errorf("plan_now = %+v, want %+v", out.PlanNow, wantNow)
	}
	if !strings.Contains(out.Message, "Removed 1 item") || !strings.HasSuffix(out.Message, planNowTouched) {
		t.Errorf("message = %q, want the count, that it is saved, and the note that plan_now replaces the listing", out.Message)
	}
	if strings.Contains(raw, `\u0026`) {
		t.Errorf("the result escapes &: %s", raw)
	}
}

func TestDeleteItineraryTool_ClearsDaysAndSaysWhatStayed(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:   octoberTrip,
		Booked: []dbgen.ItineraryItem{before[3]},
		Days:   []int{7, 8},
		Plan:   before,
	}}

	out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"days":[7,8]}`)

	if len(plan.calls) != 1 || plan.calls[0].op != "remove" || fmt.Sprint(plan.calls[0].days) != "[7 8]" || len(plan.calls[0].ids) != 0 {
		t.Fatalf("calls = %+v, want one removal of days 7 and 8", plan.calls)
	}
	if out.RemovedCount == nil || *out.RemovedCount != 0 || !strings.Contains(out.Message, "NOTHING WAS REMOVED") {
		t.Errorf("result = %s, want it to say nothing was removed", raw)
	}
	if got := fmt.Sprint(out.LeftInPlace); got != "[map[booked:true day:Day 7 ref:1992b136 title:Kaiseki dinner]]" {
		t.Errorf("left_in_place = %s", got)
	}
	if !strings.Contains(out.Message, "1 booked item stayed") || !strings.Contains(out.Message, bookedStay) {
		t.Errorf("message = %q, want it to say the booked item stayed and why", out.Message)
	}
	if len(out.PlanNow) != 2 || out.PlanNow[1].Day != 8 || len(out.PlanNow[1].Items) != 0 {
		t.Errorf("plan_now = %+v, want days 7 and 8 with day 8 empty", out.PlanNow)
	}
}

// "Move the hike to day 7 and drop what was there" reaches the tools as the
// move first and the clear second as often as the other way round.
func TestDeleteItineraryTool_ClearingADaySparesWhatTheTurnPutThere(t *testing.T) {
	before := kyoto()
	moved := planItem(hikeID, 7, 2, "Hike: Kurama to Kibune")
	turn := &planTurn{}
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:  octoberTrip,
		Moved: []trip.MovedItem{{Item: moved, FromDay: 3}},
		Days:  []int{3, 7},
		Plan:  []dbgen.ItineraryItem{before[1], before[2], before[3], moved},
	}}
	tripID, userID := uuid.New(), uuid.New()
	move := NewMoveItineraryTool(plan, tripID, userID)
	del := NewDeleteItineraryTool(plan, tripID, userID)
	move.turn, del.turn = turn, turn

	runPlanTool(t, move, `{"items":["04fa2fc7"],"to_day":7}`)
	plan.edit = &trip.PlanEdit{Trip: octoberTrip, Kept: []dbgen.ItineraryItem{moved}, Days: []int{7}, Plan: plan.edit.Plan}
	out, raw := runPlanTool(t, del, `{"days":[7]}`)

	if len(plan.calls) != 2 || plan.calls[1].op != "remove" || fmt.Sprint(plan.calls[1].keep) != fmt.Sprint(ids(hikeID)) {
		t.Fatalf("calls = %+v, want the clear told to keep the hike", plan.calls)
	}
	if got := fmt.Sprint(out.LeftInPlace); got != "[map[day:Day 7 put_there_this_turn:true ref:04fa2fc7 title:Hike: Kurama to Kibune]]" {
		t.Errorf("left_in_place = %s", got)
	}
	if !strings.Contains(out.Message, "1 item stayed") || !strings.Contains(out.Message, placedStay) {
		t.Errorf("message = %q, want it to say what stayed and why: %s", out.Message, raw)
	}

	other := NewDeleteItineraryTool(plan, tripID, userID)
	runPlanTool(t, other, `{"days":[7]}`)
	if keep := plan.calls[2].keep; len(keep) != 0 {
		t.Errorf("another turn's clear was told to keep %v", keep)
	}
}

func TestDeleteItineraryTool_ActsOnWhatResolvesAndNamesWhatDoesNot(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:    octoberTrip,
		Removed: []dbgen.ItineraryItem{before[0]},
		Days:    []int{3},
		Plan:    before[1:],
	}}

	out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["04fa2fc7","deadbeef"]}`)

	if len(plan.calls) != 1 || fmt.Sprint(plan.calls[0].ids) != fmt.Sprint(ids(hikeID)) {
		t.Fatalf("calls = %+v, want the hike alone removed", plan.calls)
	}
	if len(out.NotFound) != 1 || !strings.Contains(out.NotFound[0], "no such item") || !strings.Contains(out.NotFound[0], "deadbeef") {
		t.Errorf("not_found = %q, want \"no such item\" naming deadbeef", out.NotFound)
	}
	if !strings.Contains(out.Message, "NOT DONE") || !strings.HasSuffix(out.Message, planNowWhole) {
		t.Errorf("message = %q, want it to say what was not done and that plan_now is the whole plan", out.Message)
	}
	if fmt.Sprint(planned(out.PlanNow)) != "[3 7]" {
		t.Errorf("plan_now = %+v, want the whole plan: items on days 3 and 7", out.PlanNow)
	}
	noDatabaseText(t, "unknown ref", raw)
}

func TestDeleteItineraryTool_NothingResolvedRemovesNothing(t *testing.T) {
	for name, tc := range map[string]struct{ args, code, says string }{
		"a ref nothing has":       {`{"items":["deadbeef"]}`, "no_such_item", `"deadbeef"`},
		"a title in place of ref": {`{"items":["Onsen or sento soak"]}`, "no_such_item", "Onsen or sento soak"},
		"part of a title":         {`{"items":["Onsen"]}`, "no_such_item", "Onsen"},
		"the old titles argument": {`{"titles":["Onsen or sento soak"]}`, "no_items_specified", "Titles are not accepted"},
		"no arguments":            {`{}`, "no_items_specified", "Give items"},
		"empty lists":             {`{"items":[],"days":[]}`, "no_items_specified", "Give items"},
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), tc.args)

		if len(plan.calls) != 0 {
			t.Errorf("%s: the plan was changed: %+v", name, plan.calls)
		}
		if out.Error != tc.code || out.RemovedCount == nil || *out.RemovedCount != 0 {
			t.Errorf("%s: result = %s, want error %s and removed_count 0", name, raw, tc.code)
		}
		if !strings.Contains(out.Message, "NOTHING WAS REMOVED") || !strings.Contains(out.Message, tc.says) || !strings.HasSuffix(out.Message, planNowWhole) {
			t.Errorf("%s: message = %q", name, out.Message)
		}
		if fmt.Sprint(planned(out.PlanNow)) != "[3 7]" || out.PlanNow[1].Day != 3 || len(out.PlanNow[1].Items) != 3 || out.PlanNow[1].Items[2] != "[d9486f84] Onsen or sento soak" {
			t.Errorf("%s: plan_now = %+v, want the whole plan with refs to pick from", name, out.PlanNow)
		}
	}
}

func TestDeleteItineraryTool_AnAmbiguousRefRemovesNeither(t *testing.T) {
	items := append(kyoto(), planItem(lunchTwin, 5, 1, "Lunch & coffee in Arashiyama"))
	plan := &fakePlan{items: items}

	out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["d41d16ab"]}`)

	if len(plan.calls) != 0 {
		t.Fatalf("an ambiguous ref reached the plan: %+v", plan.calls)
	}
	for _, want := range []string{"NOTHING WAS REMOVED", "matches 2 items", "[d41d16ab3]", "[d41d16ab9]", "Day 3", "Day 5"} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message lacks %q: %s", want, raw)
		}
	}
}

func TestPlanTools_RefuseInPlainWordsWhenTheChangeFails(t *testing.T) {
	type toolCase struct {
		name string
		tool func(*fakePlan) planTool
		args string
		verb string
	}
	tools := []toolCase{
		{"delete", func(p *fakePlan) planTool { return NewDeleteItineraryTool(p, uuid.New(), uuid.New()) }, `{"items":["04fa2fc7"]}`, "REMOVED"},
		{"move items", func(p *fakePlan) planTool { return NewMoveItineraryTool(p, uuid.New(), uuid.New()) }, `{"items":["04fa2fc7"],"to_day":99}`, "MOVED"},
		{"move days", func(p *fakePlan) planTool { return NewMoveItineraryTool(p, uuid.New(), uuid.New()) }, `{"from_day":3,"to_day":99}`, "MOVED"},
	}
	failures := []struct {
		name string
		err  error
		code string
		says string
	}{
		{"a day outside the trip", &trip.DayOutOfRangeError{Day: 99, LastDay: 8}, "day_outside_trip", "days 1 to 8"},
		{"access lost mid-turn", trip.ErrNotOwnerOrEditor, "forbidden", "can no longer edit"},
		{"the database", errors.New(`pq: no rows in result set`), "temporary_problem", "temporary problem"},
	}
	for _, tc := range tools {
		for _, f := range failures {
			out, raw := runPlanTool(t, tc.tool(&fakePlan{items: kyoto(), editErr: f.err}), tc.args)
			if out.Error != f.code || !strings.Contains(out.Message, "NOTHING WAS "+tc.verb) || !strings.Contains(out.Message, f.says) {
				t.Errorf("%s, %s: result = %s, want error %s saying %q", tc.name, f.name, raw, f.code, f.says)
			}
			if len(out.PlanNow) != 0 || len(out.Moved) != 0 || len(out.Removed) != 0 {
				t.Errorf("%s, %s: a refused change reports changes: %s", tc.name, f.name, raw)
			}
			noDatabaseText(t, tc.name+", "+f.name, raw)
		}
	}
	for _, tc := range tools[:2] {
		out, raw := runPlanTool(t, tc.tool(&fakePlan{loadErr: errors.New("pq: connection reset by peer")}), tc.args)
		if out.Error != "temporary_problem" || !strings.Contains(out.Message, "NOTHING WAS "+tc.verb) {
			t.Errorf("%s, itinerary unreadable: result = %s", tc.name, raw)
		}
		noDatabaseText(t, tc.name+", itinerary unreadable", raw)
	}
}

// Models send a day as "6" or 6.0 and one value where a list is asked for.
func TestPlanTools_ReadArgumentsTheWayModelsWriteThem(t *testing.T) {
	for _, tc := range []struct {
		args string
		want fakePlanCall
	}{
		{`{"from_day":"6","to_day":"7"}`, fakePlanCall{op: "days", from: 6, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":6.0,"to_day":7.0,"day_count":"2"}`, fakePlanCall{op: "days", from: 6, to: 7, count: 2, displaced: trip.DisplacedAsk}},
		{`{"from_day":6,"to_day":" 7 ","day_count":null,"items":null}`, fakePlanCall{op: "days", from: 6, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":1e1,"to_day":7}`, fakePlanCall{op: "days", from: 10, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"items":"04fa2fc7","to_day":4}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 4}},
		{`{"items":["04fa2fc7"],"to_day":"4","position":"2"}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 4, pos: 2}},
		{`{"items":["[04fa2fc7] Hike: Kurama to Kibune"],"to_day":4}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 4}},
		{`{"items":["04fa2fc7"],"after":"d9486f84"}`, fakePlanCall{op: "beside", ids: ids(hikeID), anchor: ids(onsenID)[0], after: true}},
		{`{"items":["04fa2fc7"],"before":["[d9486f84]"],"after":"","position":null,"to_day":3}`, fakePlanCall{op: "beside", ids: ids(hikeID), anchor: ids(onsenID)[0]}},
		{`{"items":["04fa2fc7 Hike: Kurama to Kibune","[d9486f84]"],"to_day":4}`, fakePlanCall{op: "move", ids: ids(hikeID, onsenID), day: 4}},
	} {
		plan := &fakePlan{items: kyoto()}
		tripID, userID := uuid.New(), uuid.New()
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, tripID, userID), tc.args)
		tc.want.tripID, tc.want.userID = tripID, userID
		wantCalls(t, tc.args, plan, tc.want)
		if out.Error != "" || strings.Contains(out.Message, "from_day was ignored") {
			t.Errorf("%s: result = %s", tc.args, raw)
		}
	}
	for _, tc := range []struct {
		args string
		want fakePlanCall
	}{
		{`{"days":7}`, fakePlanCall{op: "remove", days: []int{7}}},
		{`{"days":"7"}`, fakePlanCall{op: "remove", days: []int{7}}},
		{`{"days":["7",8.0,3]}`, fakePlanCall{op: "remove", days: []int{7, 8, 3}}},
		{`{"items":"04fa2fc7","days":null}`, fakePlanCall{op: "remove", ids: ids(hikeID)}},
		{`{"items":["[04fa2fc7] Hike: Kurama to Kibune"]}`, fakePlanCall{op: "remove", ids: ids(hikeID)}},
	} {
		plan := &fakePlan{items: kyoto()}
		tripID, userID := uuid.New(), uuid.New()
		out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, tripID, userID), tc.args)
		tc.want.tripID, tc.want.userID = tripID, userID
		wantCalls(t, tc.args, plan, tc.want)
		if out.Error != "" {
			t.Errorf("%s: result = %s", tc.args, raw)
		}
	}
}

func TestMoveItineraryTool_RefusesAPlaceItCannotUse(t *testing.T) {
	for _, tc := range []struct{ args, code, says string }{
		{`{"items":["04fa2fc7"],"after":"ffffffff"}`, "invalid_place", "nothing on this trip has the ref"},
		{`{"items":["04fa2fc7"],"after":"d9486f84","to_day":6}`, "invalid_place", "is on Day 3, not Day 6"},
		{`{"items":["04fa2fc7"],"after":"d9486f84","before":"d9486f84"}`, "invalid_arguments", "cannot both be given"},
		{`{"items":["04fa2fc7"],"after":"d9486f84","position":2}`, "invalid_arguments", "leave position out"},
		{`{"items":["04fa2fc7"],"after":["d9486f84","04fa2fc7"]}`, "invalid_arguments", "the ref of one item"},
		{`{"items":["04fa2fc7"],"after":"d9486f84","existing":"remove"}`, "invalid_existing", `only be "keep"`},
		{`{"from_day":3,"after":"d9486f84"}`, "no_items_specified", "give items"},
		{`{"items":["04fa2fc7"]}`, "missing_to_day", "give after or before"},
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), tc.args)
		if out.Error != tc.code || !strings.HasPrefix(out.Message, "NOTHING WAS MOVED. ") || !strings.Contains(out.Message, tc.says) || len(plan.calls) != 0 {
			t.Errorf("%s: result = %s, want %s saying %q", tc.args, raw, tc.code, tc.says)
		}
	}
	for want, err := range map[string]error{"beside_itself": trip.ErrAnchorMoves, "no_day": trip.ErrAnchorHasNoDay} {
		if got := planEditProblem(err, "MOVED"); got["error"] != want || !strings.HasPrefix(got["message"].(string), "NOTHING WAS MOVED. ") {
			t.Errorf("%v: %v", err, got)
		}
	}
}

// What cannot be read is refused in words the model can act on: the argument
// and what it should hold, and nothing of how the server is written.
func TestPlanTools_RefuseArgumentsTheyCannotReadInPlainWords(t *testing.T) {
	for _, tc := range []struct{ args, names string }{
		{`{"from_day":"six","to_day":7}`, "from_day has to be a whole number"},
		{`{"from_day":6.5,"to_day":7}`, "from_day has to be a whole number"},
		{`{"from_day":[6],"to_day":7}`, "from_day has to be a whole number"},
		{`{"from_day":6,"to_day":true}`, "to_day has to be a whole number"},
		{`{"from_day":6,"to_day":7,"day_count":"two"}`, "day_count has to be a whole number"},
		{`{"items":["04fa2fc7"],"to_day":4,"position":"first"}`, "position has to be a whole number"},
		{`{"items":{"ref":"04fa2fc7"},"to_day":4}`, "items has to be a list of refs"},
		{`{"items":[["04fa2fc7"]],"to_day":4}`, "items has to be a list of refs"},
		{`{"items":[1.5],"to_day":4}`, "items has to be a list of refs"},
		{`{"from_day":1,"to_day":2,"existing":7}`, "existing has to be text"},
		{`[1,2]`, "one JSON object"},
		{`"move day 6"`, "one JSON object"},
		{`{bad`, "one JSON object"},
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), tc.args)
		if out.Error != "invalid_arguments" || !strings.HasPrefix(out.Message, "NOTHING WAS MOVED. ") || !strings.Contains(out.Message, tc.names) || out.MovedCount == nil || *out.MovedCount != 0 {
			t.Errorf("move %s: result = %s, want invalid_arguments naming %q", tc.args, raw, tc.names)
		}
		if len(plan.calls) != 0 || len(plan.readBy) != 0 {
			t.Errorf("move %s: reached the plan: %+v", tc.args, plan.calls)
		}
		noGoText(t, "move "+tc.args, raw)
	}
	for _, tc := range []struct{ args, names string }{
		{`{"days":"all"}`, "days has to be a list of whole numbers"},
		{`{"days":[6.5]}`, "days has to be a list of whole numbers"},
		{`{"days":{"day":7}}`, "days has to be a list of whole numbers"},
		{`{"days":[[7]]}`, "days has to be a list of whole numbers"},
		{`{"items":[true]}`, "items has to be a list of refs"},
		{`{bad`, "one JSON object"},
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), tc.args)
		if out.Error != "invalid_arguments" || !strings.HasPrefix(out.Message, "NOTHING WAS REMOVED. ") || !strings.Contains(out.Message, tc.names) || out.RemovedCount == nil || *out.RemovedCount != 0 {
			t.Errorf("delete %s: result = %s, want invalid_arguments naming %q", tc.args, raw, tc.names)
		}
		if len(plan.calls) != 0 || len(plan.readBy) != 0 {
			t.Errorf("delete %s: reached the plan: %+v", tc.args, plan.calls)
		}
		noGoText(t, "delete "+tc.args, raw)
	}

	// A ref of digits only can arrive as a number: it is a ref nothing has,
	// not an argument that cannot be read.
	out, raw := runPlanTool(t, NewMoveItineraryTool(&fakePlan{items: kyoto()}, uuid.New(), uuid.New()), `{"items":[12345678],"to_day":4}`)
	if out.Error != "no_such_item" || !strings.Contains(out.Message, `"12345678"`) {
		t.Errorf("a ref sent as a number: result = %s", raw)
	}
}

func noGoText(t *testing.T, what, raw string) {
	t.Helper()
	for _, word := range []string{"json:", "unmarshal", "Unmarshal", "Go ", "struct", "int64", "float64", "[]", "handlers."} {
		if strings.Contains(raw, word) {
			t.Errorf("%s: the result shows %q: %s", what, word, raw)
		}
	}
}

func TestWholeNumber(t *testing.T) {
	for raw, want := range map[string]int{
		`6`: 6, `6.0`: 6, `"6"`: 6, `" 6 "`: 6, `"6.0"`: 6, `-1`: -1, `0`: 0, `1e2`: 100,
		`9223372036854775807`: 9223372036854775807,
	} {
		if got, ok := wholeNumber(json.RawMessage(raw)); !ok || got != want {
			t.Errorf("wholeNumber(%s) = %d, %v, want %d", raw, got, ok, want)
		}
	}
	for _, raw := range []string{`6.5`, `"6.5"`, `"six"`, `"Day 6"`, `true`, `[6]`, `{"day":6}`, `""`, `"NaN"`, `"Inf"`, `"0x7p0"`, `"0X7P0"`, `1e300`, `"6 7"`} {
		if got, ok := wholeNumber(json.RawMessage(raw)); ok {
			t.Errorf("wholeNumber(%s) = %d, want it refused", raw, got)
		}
	}
}

// The tools are built when the turn starts. Someone taken off the trip, or
// made a viewer, before a tool runs is shown none of the plan by it.
func TestPlanTools_ReadThePlanAsTheCallerAndShowNoneOfItToOneWhoMayNotEdit(t *testing.T) {
	tripID, userID := uuid.New(), uuid.New()
	for name, tc := range map[string]struct {
		tool func(planEditor) planTool
		args string
		verb string
	}{
		"move, a ref nothing has":   {func(p planEditor) planTool { return NewMoveItineraryTool(p, tripID, userID) }, `{"items":["deadbeef"],"to_day":7}`, "MOVED"},
		"move, a ref that exists":   {func(p planEditor) planTool { return NewMoveItineraryTool(p, tripID, userID) }, `{"items":["04fa2fc7"],"to_day":7}`, "MOVED"},
		"delete, a ref nothing has": {func(p planEditor) planTool { return NewDeleteItineraryTool(p, tripID, userID) }, `{"items":["deadbeef"]}`, "REMOVED"},
		"delete, nothing named":     {func(p planEditor) planTool { return NewDeleteItineraryTool(p, tripID, userID) }, `{}`, "REMOVED"},
	} {
		plan := &fakePlan{items: kyoto(), loadErr: trip.ErrNotOwnerOrEditor}
		out, raw := runPlanTool(t, tc.tool(plan), tc.args)
		if out.Error != "forbidden" || !strings.Contains(out.Message, "NOTHING WAS "+tc.verb) || len(out.PlanNow) != 0 {
			t.Errorf("%s: result = %s, want forbidden and no plan", name, raw)
		}
		for _, title := range []string{"Hike", "Lunch", "Onsen", "Kaiseki"} {
			if strings.Contains(raw, title) {
				t.Errorf("%s: the result names %q: %s", name, title, raw)
			}
		}
		if len(plan.calls) != 0 {
			t.Errorf("%s: the plan was changed: %+v", name, plan.calls)
		}

		allowed := &fakePlan{items: kyoto()}
		runPlanTool(t, tc.tool(allowed), tc.args)
		if len(allowed.readBy) != 1 || allowed.readBy[0] != [2]uuid.UUID{userID, tripID} {
			t.Errorf("%s: the plan was read as %v, want once as the caller on the chat's trip", name, allowed.readBy)
		}
	}
}

func TestMoveItineraryTool_MovesTheItemsInTheOrderGiven(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip: octoberTrip,
		Moved: []trip.MovedItem{
			{Item: planItem(onsenID, 7, 2, "Onsen or sento soak"), FromDay: 3},
			{Item: planItem(hikeID, 7, 3, "Hike: Kurama to Kibune"), FromDay: 3},
		},
		Days: []int{3, 7},
		Plan: []dbgen.ItineraryItem{
			planItem(lunchID, 3, 1, "Lunch & coffee in Arashiyama"),
			before[3],
			planItem(onsenID, 7, 2, "Onsen or sento soak"),
			planItem(hikeID, 7, 3, "Hike: Kurama to Kibune"),
		},
	}}
	tripID, userID := uuid.New(), uuid.New()

	out, raw := runPlanTool(t, NewMoveItineraryTool(plan, tripID, userID), `{"items":["d9486f84","04fa2fc7"],"to_day":7}`)

	wantCalls(t, "no position means after what the day holds", plan,
		fakePlanCall{op: "move", userID: userID, tripID: tripID, ids: ids(onsenID, hikeID), day: 7, pos: 0, displaced: trip.DisplacedStay})
	if out.MovedCount == nil || *out.MovedCount != 2 {
		t.Fatalf("result = %s, want moved_count 2", raw)
	}
	if got := fmt.Sprint(out.Moved); got != "[map[from:Day 3 position:2 ref:d9486f84 title:Onsen or sento soak to:Day 7] map[from:Day 3 position:3 ref:04fa2fc7 title:Hike: Kurama to Kibune to:Day 7]]" {
		t.Errorf("moved = %s", got)
	}
	wantNow := []planDay{
		{Day: 3, Date: "Mon Oct 18 2027", Items: []string{"[d41d16ab] Lunch & coffee in Arashiyama"}},
		{Day: 7, Date: "Fri Oct 22 2027", Items: []string{"[1992b136] Kaiseki dinner (booked)", "[d9486f84] Onsen or sento soak", "[04fa2fc7] Hike: Kurama to Kibune"}},
	}
	if fmt.Sprintf("%+v", out.PlanNow) != fmt.Sprintf("%+v", wantNow) {
		t.Errorf("plan_now = %+v, want %+v", out.PlanNow, wantNow)
	}
	if !strings.Contains(out.Message, "Moved 2 items to Day 7") || !strings.HasSuffix(out.Message, planNowTouched) {
		t.Errorf("message = %q", out.Message)
	}
	if out.RemovedCount != nil {
		t.Errorf("a move that removes nothing reports removed_count: %s", raw)
	}
}

func TestMoveItineraryTool_PassesPositionAndWhatBecomesOfTheRest(t *testing.T) {
	for _, tc := range []struct {
		args string
		want fakePlanCall
	}{
		{`{"items":["04fa2fc7"],"to_day":3,"position":2}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 3, pos: 2}},
		{`{"items":["04fa2fc7"],"to_day":7,"existing":"keep"}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 7}},
		{`{"items":["04fa2fc7"],"to_day":7,"existing":"remove"}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 7, displaced: trip.DisplacedRemove}},
		{`{"items":["04fa2fc7"],"to_day":7,"existing":" Remove "}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 7, displaced: trip.DisplacedRemove}},
		{`{"items":["04fa2fc7"],"from_day":3,"to_day":7}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 7}},
		{`{"items":["04fa2fc7"],"to_day":0}`, fakePlanCall{op: "move", ids: ids(hikeID), day: 0}},
		{`{"from_day":3,"to_day":0}`, fakePlanCall{op: "days", from: 3, to: 0, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":0,"to_day":3,"existing":"remove"}`, fakePlanCall{op: "days", from: 0, to: 3, count: 1, displaced: trip.DisplacedRemove}},
		{`{"from_day":3,"to_day":7}`, fakePlanCall{op: "days", from: 3, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":3,"to_day":7,"existing":"keep"}`, fakePlanCall{op: "days", from: 3, to: 7, count: 1}},
		{`{"from_day":3,"to_day":7,"existing":" "}`, fakePlanCall{op: "days", from: 3, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":3,"to_day":7,"day_count":0}`, fakePlanCall{op: "days", from: 3, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":1,"to_day":5,"day_count":4,"existing":"swap"}`, fakePlanCall{op: "days", from: 1, to: 5, count: 4, displaced: trip.DisplacedSwap}},
		{`{"from_day":6,"to_day":7,"existing":"remove"}`, fakePlanCall{op: "days", from: 6, to: 7, count: 1, displaced: trip.DisplacedRemove}},
		{`{"items":[],"from_day":6,"to_day":7,"position":1}`, fakePlanCall{op: "days", from: 6, to: 7, count: 1, displaced: trip.DisplacedAsk}},
		{`{"from_day":6,"to_day":7,"day_count":9223372036854775807}`, fakePlanCall{op: "days", from: 6, to: 7, count: 1<<31 - 1, displaced: trip.DisplacedAsk}},
	} {
		plan := &fakePlan{items: kyoto()}
		tripID, userID := uuid.New(), uuid.New()
		runPlanTool(t, NewMoveItineraryTool(plan, tripID, userID), tc.args)
		tc.want.tripID, tc.want.userID = tripID, userID
		wantCalls(t, tc.args, plan, tc.want)
	}
}

func TestMoveItineraryTool_RemovingWhatWasThereSaysWhatWent(t *testing.T) {
	before := kyoto()
	villa := planItem(lunchTwin, 7, 2, "Katsura Imperial Villa")
	edit := &trip.PlanEdit{
		Trip:    octoberTrip,
		Moved:   []trip.MovedItem{{Item: planItem(hikeID, 7, 2, "Hike: Kurama to Kibune"), FromDay: 3}},
		Removed: []dbgen.ItineraryItem{villa},
		Booked:  []dbgen.ItineraryItem{before[3]},
		Days:    []int{3, 7},
		Plan:    []dbgen.ItineraryItem{before[1], before[2], before[3], planItem(hikeID, 7, 2, "Hike: Kurama to Kibune")},
	}
	for _, args := range []string{`{"items":["04fa2fc7"],"to_day":7,"existing":"remove"}`, `{"from_day":3,"to_day":7,"existing":"remove"}`} {
		out, raw := runPlanTool(t, NewMoveItineraryTool(&fakePlan{items: before, edit: edit}, uuid.New(), uuid.New()), args)

		if out.MovedCount == nil || *out.MovedCount != 1 || out.RemovedCount == nil || *out.RemovedCount != 1 {
			t.Fatalf("%s: result = %s, want one moved and one removed", args, raw)
		}
		if got := fmt.Sprint(out.Removed); got != "[map[day:Day 7 ref:d41d16ab9 title:Katsura Imperial Villa]]" {
			t.Errorf("%s: removed = %s", args, got)
		}
		if len(out.LeftInPlace) != 1 || out.LeftInPlace[0]["ref"] != "1992b136" {
			t.Errorf("%s: left_in_place = %v, want the booked dinner", args, out.LeftInPlace)
		}
		for _, want := range []string{"Removed 1 item that Day 7 held", "1 booked item stayed", bookedStay} {
			if !strings.Contains(out.Message, want) {
				t.Errorf("%s: message lacks %q: %s", args, want, out.Message)
			}
		}
		if fmt.Sprint(out.PlanNow[1].Items) != "[[1992b136] Kaiseki dinner (booked) [04fa2fc7] Hike: Kurama to Kibune]" {
			t.Errorf("%s: plan_now = %+v", args, out.PlanNow)
		}
	}

	nothing := &trip.PlanEdit{Trip: octoberTrip, Moved: edit.Moved, Days: []int{3, 7}, Plan: edit.Plan}
	out, _ := runPlanTool(t, NewMoveItineraryTool(&fakePlan{items: before, edit: nothing}, uuid.New(), uuid.New()), `{"from_day":3,"to_day":7,"existing":"remove"}`)
	if !strings.Contains(out.Message, "NOTHING WAS REMOVED") || out.RemovedCount == nil || *out.RemovedCount != 0 {
		t.Errorf("a removal with nothing to remove says %q", out.Message)
	}
}

func TestMoveItineraryTool_AnItemAlreadyThereIsReportedUnchanged(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:      octoberTrip,
		Unchanged: []dbgen.ItineraryItem{before[2]},
		Days:      []int{3},
		Plan:      before,
	}}

	out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["d9486f84"],"to_day":3}`)

	if out.MovedCount == nil || *out.MovedCount != 0 || len(out.Moved) != 0 {
		t.Errorf("result = %s, want nothing moved", raw)
	}
	if got := fmt.Sprint(out.Unchanged); got != "[map[day:Day 3 ref:d9486f84 title:Onsen or sento soak]]" {
		t.Errorf("unchanged = %s", got)
	}
	if !strings.Contains(out.Message, "NOTHING WAS MOVED") || !strings.Contains(out.Message, "1 item was already there") {
		t.Errorf("message = %q", out.Message)
	}
}

func TestMoveItineraryTool_RefusesWhatItCannotMakeSenseOf(t *testing.T) {
	for name, tc := range map[string]struct{ args, code, says string }{
		"no to_day":                           {`{"items":["04fa2fc7"]}`, "missing_to_day", "to_day is required"},
		"a null to_day":                       {`{"from_day":3,"to_day":null}`, "missing_to_day", "to_day is required"},
		"nothing to move":                     {`{"to_day":4}`, "nothing_to_move", "Give items"},
		"the old moves argument":              {`{"moves":[{"item_title":"Onsen","target_day":4}],"to_day":4}`, "nothing_to_move", "Titles are not accepted"},
		"a ref nothing has":                   {`{"items":["deadbeef"],"to_day":4}`, "no_such_item", `"deadbeef"`},
		"a title in place of ref":             {`{"items":["Onsen or sento soak"],"to_day":4}`, "no_such_item", "Onsen or sento soak"},
		"the start of a title too":            {`{"items":["Hike"],"to_day":4}`, "no_such_item", "Hike"},
		"the same day":                        {`{"from_day":5,"to_day":5}`, "same_day", "the same day"},
		"the same day, not one of the trip's": {`{"from_day":99,"to_day":99}`, "same_day", "the same day"},
		"an unknown existing":                 {`{"from_day":3,"to_day":5,"existing":"replace"}`, "invalid_existing", `"keep", "swap" or "remove"`},
		"a swap of named items":               {`{"items":["04fa2fc7"],"to_day":7,"existing":"swap"}`, "swap_needs_from_day", "from_day"},
		// One ref is wrong, so the call is not the one the model meant to
		// make: what it would delete is not to be trusted either.
		"a removal with a ref nothing has": {`{"items":["04fa2fc7","deadbeef"],"to_day":7,"existing":"remove"}`, "no_such_item", "NOTHING WAS MOVED OR REMOVED"},
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), tc.args)

		if len(plan.calls) != 0 {
			t.Errorf("%s: the plan was changed: %+v", name, plan.calls)
		}
		if out.Error != tc.code || out.MovedCount == nil || *out.MovedCount != 0 || !strings.Contains(out.Message, "NOTHING WAS MOVED") || !strings.Contains(out.Message, tc.says) {
			t.Errorf("%s: result = %s, want error %s saying %q", name, raw, tc.code, tc.says)
		}
		if tc.code == "no_such_item" && (fmt.Sprint(planned(out.PlanNow)) != "[3 7]" || !strings.HasSuffix(out.Message, planNowWhole)) {
			t.Errorf("%s: result = %s, want the whole plan to take refs from", name, raw)
		}
	}
}

func TestMoveItineraryTool_ActsOnWhatResolvesAndNamesWhatDoesNot(t *testing.T) {
	plan := &fakePlan{items: kyoto()}
	out, _ := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["deadbeef","04fa2fc7"],"to_day":4}`)

	if len(plan.calls) != 1 || fmt.Sprint(plan.calls[0].ids) != fmt.Sprint(ids(hikeID)) {
		t.Fatalf("calls = %+v, want the hike alone moved", plan.calls)
	}
	if len(out.NotFound) != 1 || !strings.Contains(out.NotFound[0], "deadbeef") || !strings.Contains(out.Message, "NOT DONE") || !strings.HasSuffix(out.Message, planNowWhole) {
		t.Errorf("not_found = %q, message = %q", out.NotFound, out.Message)
	}
	// The move touched no day the fake reports, so only the whole plan can
	// account for these: the model needs every ref to find the one it meant.
	if fmt.Sprint(planned(out.PlanNow)) != "[3 7]" {
		t.Errorf("plan_now = %+v, want the whole plan: items on days 3 and 7", out.PlanNow)
	}
}

// The model often sends the day an item is on along with its ref. The item
// is what moves, and the result says the day was not.
func TestMoveItineraryTool_ItemsWithFromDaySaysTheDayWasIgnored(t *testing.T) {
	plan := &fakePlan{items: kyoto()}
	both, _ := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["04fa2fc7"],"from_day":3,"to_day":7}`)
	if !strings.Contains(both.Message, "from_day was ignored because items were given") {
		t.Errorf("message = %q, want it to say from_day was ignored", both.Message)
	}
	alone, _ := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["04fa2fc7"],"to_day":7}`)
	if strings.Contains(alone.Message, "from_day") {
		t.Errorf("message = %q, want no word of from_day when none was sent", alone.Message)
	}
}

func TestMoveItineraryTool_ASwapOrRemovalWithNothingToMoveSaysNothingChanged(t *testing.T) {
	for args, hint := range map[string]string{
		`{"from_day":5,"to_day":7,"existing":"remove"}`:             "",
		`{"from_day":5,"to_day":7,"existing":"swap"}`:               "If the traveler wants Day 7 moved to Day 5, call again with from_day 7 and to_day 5.",
		`{"from_day":5,"to_day":7,"day_count":2,"existing":"swap"}`: "If the traveler wants Days 7-8 moved to Days 5-6, call again with from_day 7, to_day 5 and day_count 2.",
	} {
		count := 1 + strings.Count(args, "day_count")
		plan := &fakePlan{items: kyoto(), editErr: &trip.NothingToMoveError{FromDay: 5, Count: count}}
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), args)
		span := map[int]string{1: "Day 5", 2: "Days 5-6"}[count]
		if out.Error != "nothing_on_from_day" || !strings.HasPrefix(out.Message, "NOTHING WAS MOVED OR REMOVED. There is nothing on "+span+" to move, so nothing was changed") {
			t.Errorf("%s: result = %s", args, raw)
		}
		if hint == "" && strings.Contains(out.Message, "call again") || !strings.HasSuffix(out.Message, hint) {
			t.Errorf("%s: message = %q, want it to end %q", args, out.Message, hint)
		}
		if len(out.Moved)+len(out.Removed)+len(out.PlanNow) != 0 {
			t.Errorf("%s: a refused move reports a change: %s", args, raw)
		}
	}
}

func TestMoveItineraryTool_ADayThatHoldsOnlyABookedItemIsRefusedNamingIt(t *testing.T) {
	for _, existing := range []string{"swap", "remove"} {
		plan := &fakePlan{items: kyoto(), editErr: &trip.NothingToMoveError{FromDay: 7, Count: 1, Booked: kyoto()[3:], Plan: kyoto()}}
		out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"from_day":7,"to_day":3,"existing":"`+existing+`"}`)
		if out.Error != "nothing_on_from_day" || !strings.HasPrefix(out.Message, "NOTHING WAS MOVED OR REMOVED. All that Day 7 holds is booked: [1992b136] Kaiseki dinner (booked).") || !strings.Contains(out.Message, "name it by its ref") {
			t.Errorf("%s: result = %s, want the booked item named", existing, raw)
		}
	}
}

// Two items in one string: acting on the first alone would leave the second
// where it is, to be deleted by the same call's "remove".
func TestPlanTools_AnEntryThatNamesMoreThanItsItemIsNotActedOn(t *testing.T) {
	const hike, dinner = "04fa2fc7", "1992b136"
	for _, items := range []string{
		`"[` + hike + `], [` + dinner + `]"`,
		`"` + hike + ` ` + dinner + `"`,
		`"` + hike + `, ` + dinner + `"`,
		`"` + hike + `,` + dinner + `"`,
		`"` + hike + `\n` + dinner + `"`,
		`["[` + hike + `] Hike: Kurama to Kibune, [` + dinner + `] Kaiseki dinner (booked)"]`,
		`["[` + hike + `] Hike: Kurama to Kibune", "[` + hike + `] Hike, [` + dinner + `] Kaiseki dinner"]`,
		`"[\"` + hike + `\",\"` + dinner + `\"]"`,
		`"[` + hike + `], [deadbeef]"`,
		`"[` + hike + `], [1992b13]"`,
		`"[` + hike + `], [1992b13g]"`,
		`"[` + hike + `] Hike: Kurama to Kibune, Kaiseki dinner"`,
		`"` + hike + ` and` + dinner + `"`,
	} {
		for _, existing := range []string{"keep", "remove"} {
			plan := &fakePlan{items: kyoto()}
			out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":`+items+`,"to_day":7,"existing":"`+existing+`"}`)
			wellFormedToo := strings.HasPrefix(items, `["`) && strings.Contains(items, `", "`)
			switch {
			case wellFormedToo && existing == "keep":
				if len(plan.calls) != 1 || len(plan.calls[0].ids) != 1 || len(out.NotFound) != 1 || !strings.Contains(out.NotFound[0], "holds more than a ref") {
					t.Errorf("move %s: calls = %+v, result = %s, want the entry with one ref moved and the other reported", items, plan.calls, raw)
				}
			case len(plan.calls) != 0 || out.Error != "no_such_item" || !strings.Contains(out.Message, "holds more than a ref"):
				t.Errorf("move %s, existing %s: calls = %+v, result = %s, want it refused as more than a ref", items, existing, plan.calls, raw)
			}
			if fmt.Sprint(planned(out.PlanNow)) != "[3 7]" {
				t.Errorf("move %s, existing %s: plan_now = %+v, want the whole plan", items, existing, out.PlanNow)
			}
		}
		if strings.Contains(items, `", "`) {
			continue
		}
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"items":`+items+`}`)
		if len(plan.calls) != 0 || out.Error != "no_such_item" || !strings.Contains(out.Message, "holds more than a ref") {
			t.Errorf("delete %s: calls = %+v, result = %s, want it refused as more than a ref", items, plan.calls, raw)
		}
	}
}

func TestCameBack(t *testing.T) {
	item := planItem(hikeID, 1, 1, "Hike")
	for _, tc := range []struct {
		was            int
		fromDay, count int
		want           bool
	}{
		{was: 2, fromDay: 2, count: 3, want: false},
		{was: 4, fromDay: 2, count: 3, want: false},
		{was: 1, fromDay: 2, count: 3, want: true},
		{was: 5, fromDay: 2, count: 3, want: true},
		{was: 7, fromDay: 7, count: 1, want: false},
		{was: 8, fromDay: 7, count: 1, want: true},
	} {
		if got := cameBack([]trip.MovedItem{{Item: item, FromDay: tc.was}}, tc.fromDay, tc.count); got != tc.want {
			t.Errorf("an item that was on day %d, with days %d-%d named: cameBack = %v, want %v", tc.was, tc.fromDay, tc.fromDay+tc.count-1, got, tc.want)
		}
	}
	if cameBack(nil, 2, 3) {
		t.Error("nothing moved, yet something came back")
	}
}

// An item with no day is on no day plan_now could show unless the result
// shows the unscheduled.
func TestDeleteItineraryTool_RemovingAnUnscheduledItemShowsWhatIsLeftUnscheduled(t *testing.T) {
	souvenirs, laundry := planItem(lunchTwin, 0, 1, "Souvenirs"), planItem("aaaaaaaa-0000-4000-8000-000000000000", 0, 2, "Laundry")
	before := append(kyoto(), souvenirs, laundry)
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{
		Trip:    octoberTrip,
		Removed: []dbgen.ItineraryItem{souvenirs},
		Days:    []int{0},
		Plan:    append(kyoto(), laundry),
	}}
	out, raw := runPlanTool(t, NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["d41d16ab9"]}`)
	if len(out.PlanNow) != 1 || !out.PlanNow[0].Unscheduled || fmt.Sprint(out.PlanNow[0].Items) != "[[aaaaaaaa] Laundry]" {
		t.Errorf("result = %s, want plan_now to show the unscheduled items that are left", raw)
	}
	if got := fmt.Sprint(out.Removed); got != "[map[day:Unscheduled ref:d41d16ab9 title:Souvenirs]]" {
		t.Errorf("removed = %s", got)
	}
}

func TestMoveItineraryTool_WholeDaysSayWhatMovedAndWhatStayed(t *testing.T) {
	before := kyoto()
	edit := &trip.PlanEdit{
		Trip:   octoberTrip,
		Moved:  []trip.MovedItem{{Item: planItem(hikeID, 7, 2, "Hike: Kurama to Kibune"), FromDay: 3}},
		Booked: []dbgen.ItineraryItem{before[3]},
		Days:   []int{3, 7},
		Plan:   []dbgen.ItineraryItem{before[3], planItem(hikeID, 7, 2, "Hike: Kurama to Kibune")},
	}
	for _, tc := range []struct{ args, says string }{
		{`{"from_day":3,"to_day":7}`, "Moved 1 item from Day 3 to Day 7"},
		{`{"from_day":1,"to_day":5,"day_count":4}`, "Moved 1 item from Days 1-4 to Days 5-8"},
		{`{"from_day":5,"to_day":1,"day_count":4,"existing":"swap"}`, "Days 5-8 went to Days 1-4 and Days 1-4 went to Days 5-8, and nothing was removed"},
		{`{"from_day":4,"to_day":1,"day_count":5,"existing":"swap"}`, "Days 4-8 went to Days 1-5 and Days 1-3 went to Days 6-8, and nothing was removed"},
		{`{"from_day":2,"to_day":7,"existing":"swap"}`, "Day 2 went to Day 7 and Day 7 went to Day 2, and nothing was removed"},
		// The hike is all that moved, and it came from the day the call
		// named: nothing came the other way, so the result does not say so.
		{`{"from_day":3,"to_day":7,"existing":"swap"}`, "Moved 1 item from Day 3 to Day 7; Day 7 held nothing to move back, and nothing was removed"},
		{`{"from_day":1,"to_day":5,"day_count":4,"existing":"swap"}`, "Moved 1 item from Days 1-4 to Days 5-8; Days 5-8 held nothing to move back, and nothing was removed"},
	} {
		out, raw := runPlanTool(t, NewMoveItineraryTool(&fakePlan{items: before, edit: edit}, uuid.New(), uuid.New()), tc.args)

		if out.MovedCount == nil || *out.MovedCount != 1 || !strings.Contains(out.Message, tc.says) || !strings.HasSuffix(out.Message, planNowTouched) {
			t.Errorf("%s: result = %s, want it to say %q", tc.args, raw, tc.says)
		}
		if got := fmt.Sprint(out.Moved); got != "[map[from:Day 3 position:2 ref:04fa2fc7 title:Hike: Kurama to Kibune to:Day 7]]" {
			t.Errorf("%s: moved = %s", tc.args, got)
		}
		if len(out.LeftInPlace) != 1 || out.LeftInPlace[0]["ref"] != "1992b136" || !strings.Contains(out.Message, "1 booked item stayed") || !strings.Contains(out.Message, bookedStay) {
			t.Errorf("%s: result = %s, want the booked dinner reported as left in place", tc.args, raw)
		}
		if out.RemovedCount != nil {
			t.Errorf("%s: a move that removes nothing reports removed_count: %s", tc.args, raw)
		}
		if len(out.PlanNow) != 2 || len(out.PlanNow[0].Items) != 0 || fmt.Sprint(out.PlanNow[1].Items) != "[[1992b136] Kaiseki dinner (booked) [04fa2fc7] Hike: Kurama to Kibune]" {
			t.Errorf("%s: plan_now = %+v", tc.args, out.PlanNow)
		}
	}
}

func TestMoveItineraryTool_SaysWhenADayHadNothingToMove(t *testing.T) {
	before := kyoto()
	plan := &fakePlan{items: before, edit: &trip.PlanEdit{Trip: octoberTrip, Booked: []dbgen.ItineraryItem{before[3]}, Plan: before}}
	out, raw := runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"from_day":7,"to_day":2}`)
	if out.MovedCount == nil || *out.MovedCount != 0 || !strings.Contains(out.Message, "NOTHING WAS MOVED: there was nothing to move on Day 7") {
		t.Errorf("result = %s", raw)
	}
	if !strings.Contains(out.Message, "1 booked item stayed") {
		t.Errorf("message = %q, want the booked item that stayed", out.Message)
	}
}

func TestMoveItineraryTool_RemembersWhatItPutWhereForTheRestOfTheTurn(t *testing.T) {
	before := kyoto()
	turn := &planTurn{}
	tool := NewMoveItineraryTool(&fakePlan{items: before, edit: &trip.PlanEdit{
		Trip: octoberTrip,
		Moved: []trip.MovedItem{
			{Item: planItem(hikeID, 7, 2, "Hike: Kurama to Kibune"), FromDay: 3},
			{Item: planItem(lunchID, 7, 3, "Lunch & coffee in Arashiyama"), FromDay: 3},
		},
		Plan: before,
	}}, uuid.New(), uuid.New())
	tool.turn = turn

	runPlanTool(t, tool, `{"from_day":3,"to_day":7}`)
	runPlanTool(t, tool, `{"items":["04fa2fc7"],"to_day":7}`)

	if got, want := fmt.Sprint(turn.placedSoFar()), fmt.Sprint(ids(hikeID, lunchID, hikeID, lunchID)); got != want {
		t.Errorf("placed = %s, want %s", got, want)
	}
}

func TestMoveItineraryTool_SaysWhatASwapDidWithJourneys(t *testing.T) {
	journey := func(id string, day int32, title string) dbgen.ItineraryItem {
		it := planItem(id, day, 1, title)
		it.Type = pgtype.Text{String: "transport", Valid: true}
		return it
	}
	train, bus, flight := journey(hikeID, 5, "Train"), journey(lunchID, 2, "Bus"), journey(dinnerID, 5, "Narita to Ueno")
	walk := planItem(onsenID, 1, 1, "Walk")
	hotel, asakusa, ueno := booked(planItem("0a000000-0000-4000-8000-000000000001", 4, 1, "Tokyo hotel")), planItem("0a000000-0000-4000-8000-000000000002", 5, 3, "Asakusa"), planItem("0a000000-0000-4000-8000-000000000003", 6, 1, "Ueno")
	moved := []trip.MovedItem{{Item: walk, FromDay: 5}, {Item: bus, FromDay: 6}, {Item: flight, FromDay: 1}, {Item: asakusa, FromDay: 1}, {Item: ueno, FromDay: 2}}
	plan := []dbgen.ItineraryItem{walk, bus, hotel, train, flight, asakusa, ueno}
	swap := func(args string, edit *trip.PlanEdit) string {
		edit.Trip, edit.Moved, edit.Plan = octoberTrip, moved, plan
		out, _ := runPlanTool(t, NewMoveItineraryTool(&fakePlan{edit: edit}, uuid.New(), uuid.New()), args)
		return out.Message
	}
	const (
		sideBySide = `{"from_day":5,"to_day":1,"day_count":4,"existing":"swap"}`
		carried    = "Journeys that moved with their days: [d41d16ab] Bus, now on Day 2."
		apart      = "The days swapped are not next to each other, so no journey was kept between them."
	)

	got := swap(sideBySide, &trip.PlanEdit{
		Between:  []dbgen.ItineraryItem{train},
		TripEnds: []trip.TripEndJourney{{Item: flight}},
	})
	const right = ` is now on Day 5, which is its right place: that is where the traveler goes from the first part of the trip to the second. Do not move it, delete it or add another. It now runs the other way, from where "Walk" is to where "Asakusa" is, so make its title, place and description say that, with one edit_itinerary_items call on that ref. Moved `
	if want := `[04fa2fc7] "Train"` + right; !strings.HasPrefix(got, want) {
		t.Errorf("a swap that kept the train says %q", got)
	}
	if want := `[1992b136] "Narita to Ueno", which opened the trip, is now on Day 5. If it arrives in the country or the first city, do not turn it round: check with the traveler whether it changes.`; !strings.Contains(got, want) {
		t.Errorf("of the arrival it says %q, want %q", got, want)
	}
	if !strings.Contains(got, carried) || strings.Contains(got, apart) {
		t.Errorf("of the rest it says %q", got)
	}

	got = swap(sideBySide, &trip.PlanEdit{
		Between:  []dbgen.ItineraryItem{bus, journey(hikeID, 2, "Train")},
		TripEnds: []trip.TripEndJourney{{Item: flight, Closed: true}},
	})
	if want := `[d41d16ab] "Bus" and [04fa2fc7] "Train" are now on Day 2, which is their right place: that is where the traveler goes from the first part of the trip to the second. Do not move them, delete them or add others. They now run the other way, from where "Walk" is to where "Asakusa" is, so make their titles, places and descriptions say that, with one edit_itinerary_items call on those refs. Moved `; !strings.HasPrefix(got, want) || strings.Contains(got, "moved with their days") {
		t.Errorf("a swap that kept two journeys says %q", got)
	}
	if !strings.Contains(got, `which closed the trip, is now on Day 5. If it leaves the country or the last city, do not turn it round`) {
		t.Errorf("of the departure it says %q", got)
	}

	if got := swap(`{"from_day":6,"to_day":2,"existing":"swap"}`, &trip.PlanEdit{}); !strings.Contains(got, "[d41d16ab] Bus, now on Day 2") || !strings.Contains(got, apart) {
		t.Errorf("a swap of days apart says %q", got)
	}
	if got := swap(`{"from_day":6,"to_day":2}`, &trip.PlanEdit{}); strings.Contains(got, "Journeys that moved") {
		t.Errorf("a plain move says %q", got)
	}
}

// Without existing, the model that was asked to flip two cities piled one on
// the other.
func TestMoveItineraryTool_AsksWhatBecomesOfTheDaysMovedOnto(t *testing.T) {
	for _, tc := range []struct {
		held trip.DaysHeldError
		says string
	}{
		{trip.DaysHeldError{Day: 1, Count: 4, Items: 8}, "NOTHING WAS MOVED. There is already something on Days 1-4 (8 items)"},
		{trip.DaysHeldError{Day: 2, Count: 1, Items: 1}, "NOTHING WAS MOVED. There is already something on Day 2 (1 item)"},
	} {
		out, raw := runPlanTool(t, NewMoveItineraryTool(&fakePlan{editErr: &tc.held}, uuid.New(), uuid.New()), `{"from_day":5,"to_day":1,"day_count":4}`)
		if out.Error != "existing_needed" || !strings.HasPrefix(out.Message, tc.says) {
			t.Errorf("result = %s, want it to say %q", raw, tc.says)
		}
		for name := range displacedByName {
			if name != "" && !strings.Contains(out.Message, `"`+name+`" to `) {
				t.Errorf("message = %q, want it to offer %q", out.Message, name)
			}
		}
	}
}

func TestMoveItineraryTool_AsksWhichJourneyGoesBetweenTheParts(t *testing.T) {
	journey := func(id string, day, pos int32, title string) dbgen.ItineraryItem {
		it := planItem(id, day, pos, title)
		it.Type = pgtype.Text{String: "train", Valid: true}
		return it
	}
	plan := []dbgen.ItineraryItem{journey(lunchID, 4, 1, "Flight home"), journey(hikeID, 5, 1, "Shinkansen")}
	one := &trip.JourneyNeededError{FromDay: 5, ToDay: 1, Count: 4, Journeys: plan[:1], Plan: plan}
	const (
		call = `{"from_day":5,"day_count":4,"to_day":1,"existing":"swap","journey_between":`
		asks = `Where the two parts meet there is [d41d16ab] "Flight home" on Day 4.`
	)
	for _, tc := range []struct {
		code string
		err  error
		says []string
	}{
		{"journey_needed", one, []string{asks, call + `["d41d16ab"]}`, call + `["none"]}`}},
		{"journey_needed", &trip.JourneyNeededError{FromDay: 5, ToDay: 1, Count: 4, Journeys: plan, Plan: plan, Blocker: &plan[0]},
			[]string{`"Flight home" on Day 4 and [04fa2fc7] "Shinkansen" on Day 5.`, call + `["REF"]}`, call + `["none"]}`, `"Flight home" stands between`}},
		{"existing_needed", &trip.DaysHeldError{FromDay: 5, Day: 1, Count: 4, Items: 1, Journeys: one},
			[]string{"(1 item)", "(from_day 5, day_count 4, to_day 1)", `For "swap": ` + asks, call + `["none"]}`}},
	} {
		out, raw := runPlanTool(t, NewMoveItineraryTool(&fakePlan{editErr: tc.err}, uuid.New(), uuid.New()), `{"from_day":5,"to_day":1,"day_count":4}`)
		if out.Error != tc.code || !strings.HasPrefix(out.Message, "NOTHING WAS MOVED.") {
			t.Errorf("result = %s, want %s", raw, tc.code)
		}
		for _, want := range tc.says {
			if !strings.Contains(out.Message, want) {
				t.Errorf("%s: message = %q, want %q in it", tc.code, out.Message, want)
			}
		}
	}
}

func TestMoveItineraryTool_ReadsWhichJourneyGoesBetween(t *testing.T) {
	for args, want := range map[string]trip.JourneysBetween{
		`"existing":"swap"`:                                             {},
		`"existing":"swap","journey_between":[""]`:                      {},
		`"existing":"swap","journey_between":["none"]`:                  {Said: true},
		`"existing":"swap","journey_between":"None"`:                    {Said: true},
		`"existing":"swap","journey_between":["[04fa2fc7]","d41d16ab"]`: {Said: true, IDs: ids(hikeID, lunchID)},
		`"existing":"swap","journey_between":["ffffffff"]`:              {Said: true, IDs: []uuid.UUID{uuid.Nil}},
		`"existing":"swap","journey_between":["none","04fa2fc7"]`:       {Said: true, IDs: append(ids(hikeID), uuid.Nil)},
		`"journey_between":["none"]`:                                    {Said: true},
		`"existing":"keep","journey_between":["04fa2fc7"]`:              {},
	} {
		plan := &fakePlan{items: kyoto()}
		runPlanTool(t, NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"from_day":5,"to_day":1,`+args+`}`)
		if len(plan.calls) != 1 || !reflect.DeepEqual(plan.calls[0].between, want) {
			t.Errorf("%s: calls = %+v, want %+v", args, plan.calls, want)
		}
	}
}

func TestMoveItineraryTool_SaysWhereARideInsideOneCityBelongs(t *testing.T) {
	metro := planItem(hikeID, 5, 1, "Metro")
	for day, want := range map[int]bool{0: false, 1: true} {
		edit := &trip.PlanEdit{Trip: octoberTrip, Plan: []dbgen.ItineraryItem{metro}, Between: []dbgen.ItineraryItem{metro}, LinkDay: day}
		out, _ := runPlanTool(t, NewMoveItineraryTool(&fakePlan{edit: edit}, uuid.New(), uuid.New()), `{"from_day":5,"to_day":1,"day_count":4,"existing":"swap"}`)
		if got := strings.Contains(out.Message, "an airport train: that belongs with the rest of its day, on Day 1, so move it there"); got != want {
			t.Errorf("LinkDay %d: message = %q", day, out.Message)
		}
	}
}

// The answers to a wrong ref left out the empty days at the end of the trip.
func TestPlanTools_AWrongRefIsAnsweredWithTheWholeTrip(t *testing.T) {
	plan := &fakePlan{items: kyoto(), trip: octoberTrip}
	plan.trip.EndDate = pgtype.Date{Time: octoberTrip.StartDate.Time.AddDate(0, 0, 8), Valid: true}
	for name, call := range map[string]struct {
		tool planTool
		args string
	}{
		"move":             {NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["ffffffff"],"to_day":3}`},
		"move and replace": {NewMoveItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["ffffffff","04fa2fc7"],"to_day":3,"existing":"remove"}`},
		"delete":           {NewDeleteItineraryTool(plan, uuid.New(), uuid.New()), `{"items":["ffffffff"]}`},
		"edit":             {NewEditItineraryTool(plan, uuid.New(), uuid.New()), `{"items":[{"ref":"ffffffff","title":"Tea"}]}`},
	} {
		if _, raw := runPlanTool(t, call.tool, call.args); !strings.Contains(raw, `{"day":8,"through_day":9,"date":"Sat Oct 23 2027 to Sun Oct 24 2027","items":[]}`) {
			t.Errorf("%s: %s, want the days with nothing planned up to the last", name, raw)
		}
	}
}

func TestBuildTripContext_ListsTheEmptyDaysAtTheEndOfTheTrip(t *testing.T) {
	got := buildTripContext(testToday, "Kyoto", "", "JP", nil, pgDay(t, "2027-10-16"), pgDay(t, "2027-10-24"), "planning", nil, kyoto(), nil, 0, nil, "", trip.RoleOwner, uuid.Nil)
	if want := "  Days 8-9 (Sat Oct 23 2027 to Sun Oct 24 2027): nothing planned\n"; !strings.Contains(got, want) {
		t.Errorf("the prompt has no %q:\n%s", want, got)
	}
}
