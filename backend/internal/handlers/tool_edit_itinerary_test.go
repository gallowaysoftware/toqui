package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

func clockAt(t *testing.T, text string) clock.Time {
	t.Helper()
	at, ok := clock.Parse(text)
	if !ok {
		t.Fatalf("bad time %q", text)
	}
	return at
}

func editTool(plan *fakePlan) *EditItineraryTool {
	return NewEditItineraryTool(plan, uuid.New(), uuid.New())
}

func TestClockArg(t *testing.T) {
	for raw, want := range map[string]string{
		`"15:00"`: "15:00", `"9:05"`: "09:05", `"15:00:00"`: "15:00", `"00:00"`: "00:00",
		`"3pm"`: "15:00", `"3 PM"`: "15:00", `"3:30 p.m."`: "15:30", `"12am"`: "00:00", `"12:15 pm"`: "12:15",
	} {
		at, given, err := clockArg("start_time", "", json.RawMessage(raw))
		if err != nil || !given || at.String() != want {
			t.Errorf("%s = %q, given %v, err %v, want %q", raw, at, given, err, want)
		}
	}
	for _, raw := range []string{``, `null`, `""`, `"  "`} {
		if _, given, err := clockArg("start_time", "", json.RawMessage(raw)); given || err != nil {
			t.Errorf("%q: given %v, err %v, want it read as left out", raw, given, err)
		}
	}
	if at, given, err := clockArg("start_time", "", json.RawMessage(`"None"`)); at.Valid() || !given || err != nil {
		t.Errorf("none = %q, %v, %v", at, given, err)
	}
	for _, raw := range []string{`"afternoon"`, `"25:00"`, `"15:75"`, `"13pm"`, `"0am"`, `15`, `"15"`, `"2027-10-18T15:00:00Z"`, `"15:00+09:00"`, `"15:00-16:00"`, `"24:00"`, `["15:00"]`} {
		if at, _, err := clockArg("start_time", ` of "Tea"`, json.RawMessage(raw)); err == nil || !strings.Contains(argsProblem(err), `start_time of "Tea"`) {
			t.Errorf("%s = %q, err %v, want a refusal naming the argument", raw, at, err)
		}
	}
	if at, _, err := clockArg("end_time", "", json.RawMessage(`"24:00"`)); err != nil || at.String() != "00:00" {
		t.Errorf("an end of 24:00 = %q, %v, want midnight", at, err)
	}
}

func TestEditItineraryTool_PassesWhatWasSaidAndNoMore(t *testing.T) {
	plan := &fakePlan{items: kyoto()}
	runPlanTool(t, editTool(plan), `{"items":[
		{"ref":"04fa2fc7","start_time":"15:00"},
		{"ref":"[d41d16ab] Lunch & coffee in Arashiyama","end_time":"13:30"},
		{"ref":"d9486f84","start_time":"none"}]}`)
	if len(plan.calls) != 1 || len(plan.calls[0].edits) != 3 {
		t.Fatalf("calls = %+v, want one with three changes", plan.calls)
	}
	var got []string
	for _, c := range plan.calls[0].edits {
		say := func(at *clock.Time) string {
			if at == nil {
				return "kept"
			}
			return fmt.Sprintf("%q", at.String())
		}
		got = append(got, c.ItemID.String()[:4]+" "+say(c.Start)+" "+say(c.End))
	}
	if want := `04fa "15:00" kept, d41d kept "13:30", d948 "" kept`; strings.Join(got, ", ") != want {
		t.Errorf("changes = %s, want %s", strings.Join(got, ", "), want)
	}

	single := &fakePlan{items: kyoto()}
	runPlanTool(t, editTool(single), `{"items":{"ref":"04fa2fc7","start_time":"3pm"}}`)
	if len(single.calls) != 1 || single.calls[0].edits[0].Start.String() != "15:00" {
		t.Errorf("one entry sent bare: calls = %+v", single.calls)
	}
}

func TestEditItineraryTool_ReadsEveryField(t *testing.T) {
	plan := &fakePlan{items: kyoto()}
	runPlanTool(t, editTool(plan), `{"items":[
		{"ref":"04fa2fc7","title":" Kurama walk ","description":"none","location_name":"Kurama, Kyoto","type":"Sightseeing","estimated_cost_cents":"2500","cost_currency":"jpy"},
		{"ref":"d41d16ab","add_to_description":"Bring cash","location_name":"none","estimated_cost_cents":"none","title":""}]}`)
	if len(plan.calls) != 1 || len(plan.calls[0].edits) != 2 {
		t.Fatalf("calls = %+v, want one with two edits", plan.calls)
	}
	first, second := plan.calls[0].edits[0], plan.calls[0].edits[1]
	if *first.Title != "Kurama walk" || *first.Description != "" || *first.Place != "Kurama, Kyoto" || *first.Type != "sightseeing" ||
		first.Cost.Int64 != 2500 || !first.Cost.Valid || *first.Currency != "JPY" || first.Start != nil || first.End != nil {
		t.Errorf("first = %+v", first)
	}
	if second.Title != nil || second.Description != nil || second.AddToDescription != "Bring cash" || *second.Place != "" || second.Cost == nil || second.Cost.Valid || second.Currency != nil {
		t.Errorf("second = %+v", second)
	}

	flat := &fakePlan{items: kyoto()}
	runPlanTool(t, editTool(flat), `{"ref":"04fa2fc7","title":"Hike"}`)
	if len(flat.calls) != 1 || *flat.calls[0].edits[0].Title != "Hike" {
		t.Errorf("one item with no list: calls = %+v", flat.calls)
	}
}

func TestEditItineraryTool_RefusesInASentenceAndChangesNothing(t *testing.T) {
	for args, want := range map[string]string{
		`{"items":[{"ref":"04fa2fc7","start_time":"teatime"}]}`:                                    `start_time of "04fa2fc7" could not be read as a time`,
		`{"items":[{"ref":"04fa2fc7","start_time":"15:00"},{"ref":"d41d16ab","end_time":"late"}]}`: `end_time of "d41d16ab" could not be read`,
		`{"items":[{"ref":"04fa2fc7"}]}`:                                                           "says nothing to change",
		`{"items":[{"start_time":"15:00"}]}`:                                                       "needs one ref",
		`{"items":["04fa2fc7"]}`:                                                                   "list of objects",
		`{"items":[{"ref":"04fa2fc7","day_number":4,"title":"Hike"}]}`:                             "day_number of \"04fa2fc7\" cannot be changed here",
		`{"items":[{"ref":"04fa2fc7","title":"  "}]}`:                                              "says nothing to change",
		`{"items":[{"ref":"04fa2fc7","title":"None"}]}`:                                            "cannot be taken away",
		`{"items":[{"ref":"04fa2fc7","title":"Hi\u0000ke"}]}`:                                      "NUL character",
		`{"items":[{"ref":"04fa2fc7","add_to_description":"\u0000"}]}`:                             "NUL character",
		`{"items":[{"ref":"04fa2fc7","location_name":"` + strings.Repeat("é", 513) + `"}]}`:        "location_name of \"04fa2fc7\" is longer than 512",
		`{"items":[{"ref":"04fa2fc7","description":"` + strings.Repeat("a", 5001) + `"}]}`:         "longer than 5000",
		`{"items":[{"ref":"04fa2fc7","title":["Hike"]}]}`:                                          "has to be text",
		`{"items":[{"ref":"04fa2fc7","type":"museum"}]}`:                                           "has to be one of activity",
		`{"items":[{"ref":"04fa2fc7","estimated_cost_cents":-1}]}`:                                 "whole number of cents",
		`{"items":[{"ref":"04fa2fc7","estimated_cost_cents":900,"cost_currency":"yen!"}]}`:         "three-letter code",
		`{"items":[{"ref":"04fa2fc7","description":"a","add_to_description":"b"}]}`:                "send one of them",
		`{"items":[]}`: "Give items",
		`{}`:           "Give items",
		`{"items":[{"ref":"04fa2fc7","start_time":"15:00"},{"ref":"04fa2fc7","start_time":"16:00"}]}`: "twice",
		`{"items":[{"ref":"deadbeef","start_time":"15:00"}]}`:                                         "no such item",
		`{"items":[{"ref":"Hike: Kurama to Kibune","start_time":"15:00"}]}`:                           "no such item",
	} {
		plan := &fakePlan{items: kyoto()}
		out, raw := runPlanTool(t, editTool(plan), args)
		if out.Error == "" || !strings.HasPrefix(out.Message, "NOTHING WAS CHANGED. ") || !strings.Contains(out.Message, want) {
			t.Errorf("%s: result = %s, want a refusal saying %q", args, raw, want)
		}
		if len(plan.calls) != 0 {
			t.Errorf("%s: the plan was changed: %+v", args, plan.calls)
		}
		if !strings.Contains(raw, "plan_now") {
			noGoText(t, args, raw)
		}
	}

	plan := &fakePlan{items: kyoto(), editErr: &trip.ItemEditError{Item: kyoto()[0], Err: trip.ErrEndWithoutStart}}
	out, raw := runPlanTool(t, editTool(plan), `{"items":[{"ref":"04fa2fc7","end_time":"15:00"}]}`)
	if out.Error != "invalid_edit" || !strings.Contains(out.Message, `"Hike: Kurama to Kibune"`) || !strings.Contains(out.Message, "needs a start time") {
		t.Errorf("result = %s, want the item and the reason", raw)
	}
}

func TestEditItineraryTool_ABookedItemIsRefusedWithTheReason(t *testing.T) {
	items := kyoto()
	plan := &fakePlan{items: items, edit: &trip.PlanEdit{Booked: items[3:], Days: []int{7}, Plan: items}}
	out, raw := runPlanTool(t, editTool(plan), `{"items":[{"ref":"1992b136","start_time":"20:00"}]}`)
	if out.Error != "booked_items" || len(out.LeftInPlace) != 1 || *out.ChangedCount != 0 {
		t.Errorf("result = %s, want booked_items with the dinner left in place", raw)
	}
	for _, want := range []string{"NOTHING WAS CHANGED", "come from its booking", "Bookings screen"} {
		if !strings.Contains(out.Message, want) {
			t.Errorf("message %q lacks %q", out.Message, want)
		}
	}
}

func TestEditItineraryTool_SaysWhatChangedAndWhatDidNot(t *testing.T) {
	items := kyoto()
	was := items[0]
	was.LocalStartTime = clockAt(t, "09:00")
	was.Description = textOf("Bring water.\nStart early")
	items[0].LocalStartTime, items[0].LocalEndTime = clockAt(t, "22:00"), clockAt(t, "01:00")
	plan := &fakePlan{items: items, edit: &trip.PlanEdit{
		Edited: []trip.EditedItem{{Item: items[0], Was: was}},
		Booked: items[3:], Days: []int{3}, Plan: items,
	}}
	out, raw := runPlanTool(t, editTool(plan), `{"items":[{"ref":"04fa2fc7","start_time":"22:00","end_time":"01:00"},{"ref":"1992b136","start_time":"20:00"},{"ref":"deadbeef","start_time":"20:00"}]}`)
	if out.Error != "" || *out.ChangedCount != 1 || len(out.Changed) != 1 || len(out.NotFound) != 1 || len(out.LeftInPlace) != 1 {
		t.Fatalf("result = %s, want one changed, one booked, one not found", raw)
	}
	changes := `"changes":{"description":{"from":"Bring water. Start early","to":"none"},"time":{"from":"09:00","to":"22:00 to 01:00 the next day"}}`
	if got := out.Changed[0]; !strings.Contains(raw, changes) || got["start_time"] != "22:00" || got["end_time"] != "01:00" || got["day"] != "Day 3" {
		t.Errorf("changed = %v", got)
	}
	if !strings.Contains(raw, "Hike: Kurama to Kibune (22:00 to 01:00 the next day)") {
		t.Errorf("plan_now does not show the time: %s", raw)
	}
}

func TestPlanItemLabel_ShowsTimes(t *testing.T) {
	item := kyoto()[0]
	item.LocalStartTime = clockAt(t, "15:00")
	if got := planItemLabel(item, "04fa2fc7"); got != "[04fa2fc7] Hike: Kurama to Kibune (15:00)" {
		t.Errorf("a start: %q", got)
	}
	item.LocalEndTime = clockAt(t, "16:30")
	if got := planItemLabel(item, ""); got != "Hike: Kurama to Kibune (15:00 to 16:30)" {
		t.Errorf("both: %q", got)
	}

	flight := booked(planItem(dinnerID, 7, 1, "Flight"))
	flight.StartTime = timeOf(icsNow)
	if got := planItemLabel(flight, ""); got != "Flight (booked)" {
		t.Errorf("a booking with no zone: %q, want no time claimed", got)
	}
	flight.Timezone = pgtype.Text{String: "Asia/Tokyo", Valid: true}
	zone, _ := trip.LoadZone("Asia/Tokyo")
	if got, want := planItemLabel(flight, ""), "Flight (booked, "+icsNow.In(zone).Format("15:04")+")"; got != want {
		t.Errorf("a booking in Tokyo: %q, want %q", got, want)
	}
}

func TestCreateItineraryItemArg_Times(t *testing.T) {
	var params createItineraryArgs
	if err := json.Unmarshal([]byte(`{"items":[{"title":"Tea","start_time":"3pm","end_time":"16:30"},{"title":"Walk","start_time":null,"end_time":""}]}`), &params); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := timesText(params.Items[0].times); got != "15:00 to 16:30" {
		t.Errorf("tea = %q", got)
	}
	if params.Items[1].times != (trip.Times{}) {
		t.Errorf("walk = %+v, want no time", params.Items[1].times)
	}

	tool := NewCreateItineraryTool(nil, [16]byte{}, [16]byte{}, nil)
	for args, want := range map[string]string{
		`{"items":[{"title":"Tea","description":"a\u0000b"}]}`:                           "NUL character",
		`{"items":[{"title":"Tea","location_name":"` + strings.Repeat("a", 513) + `"}]}`: "longer than 512",
		`{"items":[{"title":"Tea","start_time":"around 3"}]}`:                            `start_time of "Tea" could not be read as a time`,
		`{"items":[{"title":"Tea","end_time":"16:00"}]}`:                                 "an end time needs a start time",
		`{"items":[{"title":"Tea","start_time":"16:00","end_time":"16:00"}]}`:            "same as the start time",
		`{"items":[{"title":"Walk"},{"title":"Tea","start_time":"2027-10-18"}]}`:         `start_time of "Tea"`,
	} {
		out, raw := runPlanTool(t, tool, args)
		if out.Error != "invalid_arguments" || !strings.HasPrefix(out.Message, "NOTHING WAS ADDED. ") || !strings.Contains(out.Message, want) {
			t.Errorf("%s: result = %s, want a refusal saying %q", args, raw, want)
		}
	}
}

func TestGenerateICS_TimesTheClocksSkip(t *testing.T) {
	// New York goes from 02:00 to 03:00 on 14 March 2027.
	tr := &dbgen.Trip{ID: uuid.New(), StartDate: pgDay(t, "2027-03-14"), Timezone: textOf("America/New_York")}
	events := exportedEvents(t, tr, []dbgen.ItineraryItem{
		plannedAt(t, "Ends in it", 1, "01:30", "02:30"),
		plannedAt(t, "Starts in it", 1, "02:30", "03:00"),
		plannedAt(t, "Over it", 1, "01:30", "03:30"),
	}, nil)
	for title, want := range map[string][2]string{
		"Ends in it":   {"20270314T063000Z", "20270314T073000Z"},
		"Starts in it": {"20270314T073000Z", "20270314T080000Z"},
		"Over it":      {"20270314T063000Z", "20270314T073000Z"},
	} {
		if ev := events[title]; ev["DTSTART"] != want[0] || ev["DTEND"] != want[1] {
			t.Errorf("%s is %s to %s, want %v", title, ev["DTSTART"], ev["DTEND"], want)
		}
	}
}

func TestPlan_ShowsADayInTheOrderOfTheClock(t *testing.T) {
	plan := []dbgen.ItineraryItem{plannedAt(t, "Dinner", 2, "19:00", ""), plannedAt(t, "Stroll", 2, "", ""), plannedAt(t, "Tea", 2, "15:00", "")}
	for i := range plan {
		plan[i].OrderInDay = pgtype.Int4{Int32: int32(i + 1), Valid: true}
	}
	if got := planListing(plan, nil, 0, false); !strings.Contains(got, "1. Tea (15:00)\n    2. Stroll\n    3. Dinner (19:00)") {
		t.Errorf("listing = %s", got)
	}
	result := planEditResult(&trip.PlanEdit{Plan: plan, Days: []int{2}, Moved: []trip.MovedItem{{Item: plan[0], FromDay: 1}}}, false)
	now := result["plan_now"].([]planDay)[0].Items
	if at := result["moved"].([]map[string]any)[0]["position"]; at != 3 || !strings.Contains(now[0], "Tea") || !strings.Contains(now[2], "Dinner") {
		t.Errorf("position = %v, want 3 as plan_now shows it: %v", at, now)
	}
}

func TestItemChanges_SaysAnEndWasLost(t *testing.T) {
	from := time.Date(2027, 10, 18, 6, 0, 0, 0, time.UTC)
	was := dbgen.ItineraryItem{StartTime: pgtype.Timestamptz{Time: from, Valid: true}, EndTime: pgtype.Timestamptz{Time: from.Add(48 * time.Hour), Valid: true}}
	got := itemChanges(trip.EditedItem{Was: was, Item: dbgen.ItineraryItem{LocalStartTime: clockAt(t, "16:00")}})
	if got["end_time"]["to"] != "none" || got["time"]["from"] == "none" || got["time"]["to"] != "16:00" {
		t.Errorf("changes = %v", got)
	}
}

func plannedAt(t *testing.T, title string, day int32, start, end string) dbgen.ItineraryItem {
	t.Helper()
	item := dbgen.ItineraryItem{ID: uuid.New(), Title: textOf(title), DayNumber: dayOf(day)}
	if start != "" {
		item.LocalStartTime = clockAt(t, start)
	}
	if end != "" {
		item.LocalEndTime = clockAt(t, end)
	}
	return item
}

func TestGenerateICS_PlannedTimes(t *testing.T) {
	items := []dbgen.ItineraryItem{
		plannedAt(t, "Tea", 3, "15:00", "16:30"),
		plannedAt(t, "Bar", 3, "22:00", "01:00"),
		plannedAt(t, "Meet", 4, "09:00", ""),
		plannedAt(t, "Someday", 0, "09:00", ""),
	}
	tr := &dbgen.Trip{ID: uuid.New(), Title: "Kyoto", StartDate: pgDay(t, "2027-10-16")}

	check := func(name string, want map[string][2]string) {
		t.Helper()
		events := exportedEvents(t, tr, items, nil)
		if len(events) != 3 {
			t.Fatalf("%s: events = %v, want the three with a day", name, events)
		}
		for title, times := range want {
			if ev := events[title]; ev["DTSTART"] != times[0] || ev["DTEND"] != times[1] {
				t.Errorf("%s: %s is %s to %s, want %v", name, title, ev["DTSTART"], ev["DTEND"], times)
			}
		}
	}
	check("no zone: floating", map[string][2]string{
		"Tea": {"20271018T150000", "20271018T163000"}, "Bar": {"20271018T220000", "20271019T010000"}, "Meet": {"20271019T090000", ""},
	})
	tr.Timezone = textOf("Asia/Tokyo")
	check("Tokyo", map[string][2]string{
		"Tea": {"20271018T060000Z", "20271018T073000Z"}, "Bar": {"20271018T130000Z", "20271018T160000Z"}, "Meet": {"20271019T000000Z", ""},
	})

	tr.StartDate = pgtype.Date{}
	if events := exportedEvents(t, tr, items, nil); len(events) != 0 {
		t.Errorf("a trip with no dates exported %v", events)
	}
}

func TestClockRange(t *testing.T) {
	for want, times := range map[string][2]string{
		"3:00 PM": {"15:00", ""}, "9:05 AM - 12:00 PM": {"09:05", "12:00"}, "10:00 PM - 12:30 AM (next day)": {"22:00", "00:30"},
	} {
		in := trip.Times{Start: clockAt(t, times[0])}
		if times[1] != "" {
			in.End = clockAt(t, times[1])
		}
		if got := clockRange(in); got != want {
			t.Errorf("clockRange(%v) = %q, want %q", times, got, want)
		}
	}
	if got := clockRange(trip.Times{}); got != "" {
		t.Errorf("no time = %q", got)
	}
}
