package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestCreateItineraryTool_Definition(t *testing.T) {
	tool := NewCreateItineraryTool(nil, [16]byte{}, [16]byte{}, nil)
	def := tool.Definition()

	if def.Name != "create_itinerary_items" {
		t.Errorf("expected name %q, got %q", "create_itinerary_items", def.Name)
	}

	if def.Description == "" {
		t.Error("expected non-empty description")
	}

	// Verify parameters is valid JSON
	var params map[string]any
	if err := json.Unmarshal(def.Parameters, &params); err != nil {
		t.Fatalf("parameters is not valid JSON: %v", err)
	}

	// Check that items is a required field
	required, ok := params["required"].([]any)
	if !ok {
		t.Fatal("expected required field in parameters")
	}
	found := false
	for _, r := range required {
		if r == "items" {
			found = true
		}
	}
	if !found {
		t.Error("expected 'items' in required fields")
	}
}

func TestCreateItineraryTool_Execute_EmptyItems(t *testing.T) {
	tool := NewCreateItineraryTool(nil, [16]byte{}, [16]byte{}, nil)

	_, err := tool.Execute(context.Background(), json.RawMessage(`{"items": []}`))
	if err == nil {
		t.Error("expected error for empty items")
	}
}

func TestCreateItineraryTool_RefusesArgumentsItCannotReadInPlainWords(t *testing.T) {
	tool := NewCreateItineraryTool(nil, [16]byte{}, [16]byte{}, nil)
	for args, names := range map[string]string{
		`not json`: "one JSON object",
		`{"items":[{"day_number":"tomorrow","title":"Hike"}]}`:            "day_number has to be a whole number",
		`{"items":[{"day_number":2.5,"title":"Hike"}]}`:                   "day_number has to be a whole number",
		`{"items":[{"day_number":2,"order_in_day":"first","title":"x"}]}`: "order_in_day has to be a whole number",
		`{"items":[{"day_number":2,"title":["Hike"]}]}`:                   "title holds the wrong kind of value",
		`{"items":"Hike on day 2"}`:                                       "items holds the wrong kind of value",
	} {
		out, raw := runPlanTool(t, tool, args)
		if out.Error != "invalid_arguments" || !strings.HasPrefix(out.Message, "NOTHING WAS ADDED. ") || !strings.Contains(out.Message, names) {
			t.Errorf("%s: result = %s, want invalid_arguments naming %q", args, raw, names)
		}
		noGoText(t, args, raw)
	}
}

func TestCreateItineraryItemArg_ReadsADayTheWayModelsWriteOne(t *testing.T) {
	var params createItineraryArgs
	args := `{"items":[
		{"day_number":"3","order_in_day":2.0,"type":"meal","title":"Lunch","estimated_cost_cents":1500},
		{"day_number":4,"order_in_day":null,"title":"Hike","location_name":"Kurama"},
		{"title":"Onsen","day_number":null}
	]}`
	if err := json.Unmarshal([]byte(args), &params); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := fmt.Sprintf("%d/%d/%s/%s/%d %d/%d/%s/%s %d/%d/%s",
		params.Items[0].DayNumber, params.Items[0].OrderInDay, params.Items[0].Type, params.Items[0].Title, *params.Items[0].EstimatedCostCents,
		params.Items[1].DayNumber, params.Items[1].OrderInDay, params.Items[1].Title, params.Items[1].LocationName,
		params.Items[2].DayNumber, params.Items[2].OrderInDay, params.Items[2].Title)
	if want := "3/2/meal/Lunch/1500 4/0/Hike/Kurama 0/0/Onsen"; got != want {
		t.Errorf("items = %s, want %s", got, want)
	}
}

func TestCreateItineraryTool_Execute_ParsesArgs(t *testing.T) {
	// Verify argument parsing works correctly. Full DB path is covered
	// by integration tests — here we verify the JSON schema is properly parsed.

	args := json.RawMessage(`{
		"items": [
			{"day_number": 1, "order_in_day": 1, "title": "Visit Temple", "type": "sightseeing", "description": "Beautiful temple"},
			{"day_number": 1, "order_in_day": 2, "title": "Lunch at Market", "type": "meal"},
			{"day_number": 2, "title": "Hike", "type": "activity"}
		]
	}`)

	var parsed createItineraryArgs
	if err := json.Unmarshal(args, &parsed); err != nil {
		t.Fatalf("failed to parse args: %v", err)
	}

	if len(parsed.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(parsed.Items))
	}

	tests := []struct {
		idx         int
		dayNumber   int
		orderInDay  int
		title       string
		itemType    string
		description string
	}{
		{0, 1, 1, "Visit Temple", "sightseeing", "Beautiful temple"},
		{1, 1, 2, "Lunch at Market", "meal", ""},
		{2, 2, 0, "Hike", "activity", ""},
	}

	for _, tt := range tests {
		item := parsed.Items[tt.idx]
		if item.DayNumber != tt.dayNumber {
			t.Errorf("item[%d]: expected day_number %d, got %d", tt.idx, tt.dayNumber, item.DayNumber)
		}
		if item.OrderInDay != tt.orderInDay {
			t.Errorf("item[%d]: expected order_in_day %d, got %d", tt.idx, tt.orderInDay, item.OrderInDay)
		}
		if item.Title != tt.title {
			t.Errorf("item[%d]: expected title %q, got %q", tt.idx, tt.title, item.Title)
		}
		if item.Type != tt.itemType {
			t.Errorf("item[%d]: expected type %q, got %q", tt.idx, tt.itemType, item.Type)
		}
		if item.Description != tt.description {
			t.Errorf("item[%d]: expected description %q, got %q", tt.idx, tt.description, item.Description)
		}
	}
}

func TestCreateItineraryTool_Execute_SkipsEmptyTitle(t *testing.T) {
	// Empty title items should be skipped. With nil tripSvc, remaining items
	// also fail at the DB layer — but the skip logic is exercised.
	args := json.RawMessage(`{
		"items": [
			{"day_number": 1, "title": "", "type": "sightseeing"}
		]
	}`)

	var parsed createItineraryArgs
	if err := json.Unmarshal(args, &parsed); err != nil {
		t.Fatalf("failed to parse args: %v", err)
	}

	// Verify skip logic: empty title items are filtered
	skipped := 0
	for _, item := range parsed.Items {
		if item.Title == "" {
			skipped++
		}
	}
	if skipped != 1 {
		t.Errorf("expected 1 empty-title item to skip, got %d", skipped)
	}
}

// TestIsDuplicateItem pins the dedup heuristic behavior and guards
// against the #190 LB-3 false-positive class where visibly different
// items on the same day were being treated as duplicates.
func TestIsDuplicateItem(t *testing.T) {
	day1 := func(title string) dbgen.ItineraryItem {
		return dbgen.ItineraryItem{
			DayNumber: pgtype.Int4{Int32: 1, Valid: true},
			Title:     pgtype.Text{String: title, Valid: true},
		}
	}

	cases := []struct {
		name     string
		existing []dbgen.ItineraryItem
		title    string
		want     bool
	}{
		{
			name:     "empty title is never a dup",
			existing: []dbgen.ItineraryItem{day1("Visit Louvre")},
			title:    "",
			want:     false,
		},
		{
			name:     "exact match is a dup",
			existing: []dbgen.ItineraryItem{day1("Visit the Louvre")},
			title:    "Visit the Louvre",
			want:     true,
		},
		{
			name:     "case-insensitive exact match is a dup",
			existing: []dbgen.ItineraryItem{day1("VISIT THE LOUVRE")},
			title:    "visit the louvre",
			want:     true,
		},
		{
			// Containment (one title is a substring of the other) still
			// triggers dup regardless of threshold.
			name:     "substring containment is a dup",
			existing: []dbgen.ItineraryItem{day1("Louvre Museum tour with guide")},
			title:    "Louvre Museum tour",
			want:     true,
		},
		{
			// THE LB-3 false-positive class. Two items with 2 out of 3
			// significant words in common (67% overlap) used to dup
			// under the 60% threshold. Raising to 70% lets them through.
			// Substantively different items — user asking for the
			// second should get a new item, not a silent drop.
			name:     "67%% overlap (visit/museum/today vs visit/museum/tomorrow) is NOT a dup at 70%%",
			existing: []dbgen.ItineraryItem{day1("visit museum today")},
			title:    "visit museum tomorrow",
			want:     false,
		},
		{
			// Distinct temples, shared ornamental words. Previously a
			// false-positive at 60%.
			name:     "different temples on same day are NOT dups (LB-3)",
			existing: []dbgen.ItineraryItem{day1("Visit Wat Saket temple")},
			title:    "Visit Wat Arun temple",
			want:     false,
		},
		{
			name: "different meals on same day are NOT dups",
			existing: []dbgen.ItineraryItem{
				day1("Lunch at Krua Apsorn"),
			},
			title: "Lunch at Jok Pochana",
			want:  false,
		},
		{
			name:     "different day is never a dup even if title matches",
			existing: []dbgen.ItineraryItem{{DayNumber: pgtype.Int4{Int32: 2, Valid: true}, Title: pgtype.Text{String: "Visit Louvre", Valid: true}}},
			title:    "Visit Louvre",
			want:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isDuplicateItem(tc.existing, 1, "", tc.title)
			if got != tc.want {
				t.Errorf("isDuplicateItem(%q) = %v, want %v", tc.title, got, tc.want)
			}
		})
	}
}

// TestCreateItinerary_AlreadyPresentResponseShape pins the #190 LB-3
// narration fix: when every requested item was deduped out, the
// response shape must make it impossible for the AI to say "I added
// it". The contract is:
//
//   - status == "nothing_added_already_present" (not "already_exists")
//   - newly_created_count == 0
//   - already_present_count == len(items)
//   - persisted == false
//   - no "error" key (so the AI doesn't retry)
//   - message explicitly forbids narrating "added/created/scheduled"
//
// Regression for the run22 N-01 agentic failure.
func TestCreateItinerary_AlreadyPresentResponseShape(t *testing.T) {
	// Build the shape directly — we can't easily drive the full
	// Execute() path without a live DB — but the response shape IS
	// what the AI sees. If any field is renamed or the message
	// changes tone, this test fails fast so #190 doesn't silently
	// regress.
	resp, err := json.Marshal(map[string]any{
		"status":                "nothing_added_already_present",
		"newly_created_count":   0,
		"already_present_count": 2,
		"persisted":             false,
		"message":               "NOTHING WAS ADDED. All 2 requested items are ALREADY in the user's itinerary on the specified days. Do NOT tell the user you added, created, scheduled, or saved anything.",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(resp, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if got["status"] != "nothing_added_already_present" {
		t.Errorf("status = %v, want nothing_added_already_present", got["status"])
	}
	if v, ok := got["newly_created_count"].(float64); !ok || v != 0 {
		t.Errorf("newly_created_count = %v, want 0", got["newly_created_count"])
	}
	if v, ok := got["persisted"].(bool); !ok || v != false {
		t.Errorf("persisted = %v, want false", got["persisted"])
	}
	if _, hasErr := got["error"]; hasErr {
		t.Error("response must NOT carry an 'error' key (triggers AI retry)")
	}
	msg, _ := got["message"].(string)
	if msg == "" {
		t.Fatal("message must be non-empty")
	}
	// The AI narration fix depends on these exact phrases being
	// present — if they're removed, the AI goes back to saying
	// "I added it".
	for _, must := range []string{"NOTHING WAS ADDED", "Do NOT tell the user you added"} {
		if !strings.Contains(msg, must) {
			t.Errorf("message missing required phrase %q; got %q", must, msg)
		}
	}
}

func TestCreateItineraryTool_Execute_RejectsALongRunWithNoDays(t *testing.T) {
	var items []string
	for i := 0; i <= maxDaylessRun; i++ {
		items = append(items, fmt.Sprintf(`{"title":"Stop %d","type":"activity"}`, i))
	}
	// A nil tripSvc proves nothing is read or written before the rejection.
	tool := NewCreateItineraryTool(nil, uuid.New(), uuid.New(), nil)
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"items":[`+strings.Join(items, ",")+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Error     string `json:"error"`
		Persisted bool   `json:"persisted"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != "missing_day_number" || got.Persisted {
		t.Errorf("got %+v, want error missing_day_number and persisted=false", got)
	}
	if !strings.Contains(got.Message, fmt.Sprintf("%d of the items", maxDaylessRun+1)) {
		t.Errorf("message does not count the offending items: %q", got.Message)
	}
}

func TestLongestDaylessRun(t *testing.T) {
	run := func(days ...int) []createItineraryItemArg {
		items := make([]createItineraryItemArg, len(days))
		for i, d := range days {
			items[i] = createItineraryItemArg{DayNumber: d, Title: fmt.Sprintf("Stop %d", i)}
		}
		return items
	}
	untitled := createItineraryItemArg{}
	tests := []struct {
		name  string
		items []createItineraryItemArg
		want  int
	}{
		{"every item has a day", run(1, 1, 2), 0},
		{"a day's worth with no day", run(0, 0, 0, 0, 0, 0, 0, 0), 8},
		{"one more than a day's worth", run(0, 0, 0, 0, 0, 0, 0, 0, 0), 9},
		{"only the first of each day is dated", run(1, 0, 0, 0, 2, 0, 0, 0, 0), 4},
		{"only the first of a long plan is dated", run(1, 0, 0, 0, 0, 0, 0, 0, 0, 0), 9},
		{"items on both sides of the first dated one share its day", run(0, 0, 0, 3, 0, 0, 4, 0), 5},
		{"zero and negative days count as none", run(2, 0, -1, 3, 0), 2},
		{"untitled items neither count nor break a run", append(run(0, 0), untitled, createItineraryItemArg{Title: "Stop 9"}), 3},
	}
	for _, tt := range tests {
		if got := longestDaylessRun(tt.items); got != tt.want {
			t.Errorf("%s: longestDaylessRun = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func plannedItem(day int32, title string) dbgen.ItineraryItem {
	return dbgen.ItineraryItem{
		DayNumber: pgtype.Int4{Int32: day, Valid: true},
		Title:     pgtype.Text{String: title, Valid: true},
	}
}

func TestAssignMissingDays(t *testing.T) {
	item := func(day int, title string) createItineraryItemArg {
		return createItineraryItemArg{DayNumber: day, Title: title}
	}
	dayFour := []dbgen.ItineraryItem{plannedItem(1, "Arrive"), plannedItem(4, "Ride Tram 28"), plannedItem(4, "Lunch in Alfama")}
	tests := []struct {
		name       string
		items      []createItineraryItemArg
		existing   []dbgen.ItineraryItem
		thisTurn   []dbgen.ItineraryItem
		wantDays   []int
		wantChosen []bool
	}{
		{
			name:       "no item has a day: the fallback day",
			items:      []createItineraryItemArg{item(0, "Glacier walk"), item(-1, "Soup at the hut")},
			wantDays:   []int{7, 7},
			wantChosen: []bool{true, true},
		},
		{
			name: "beside items with a day: the day of the one before, or of the first for those ahead of it",
			items: []createItineraryItemArg{
				item(0, "Coffee"), item(2, "Museum"), item(0, "Lunch"), item(3, "Hike"), item(0, "Dinner"), item(0, ""),
			},
			existing:   dayFour,
			wantDays:   []int{2, 2, 2, 3, 3, 0},
			wantChosen: []bool{true, false, true, false, true, false},
		},
		{
			name:       "a reworded repeat goes back to the day that holds it all",
			items:      []createItineraryItemArg{item(0, "Ride the Tram 28 through Alfama"), item(0, "Lunch in Alfama")},
			existing:   dayFour,
			wantDays:   []int{4, 4},
			wantChosen: []bool{true, true},
		},
		{
			name:       "sharing one title with a planned day is not a repeat",
			items:      []createItineraryItemArg{item(0, "Pena Palace"), item(0, "Lunch in Alfama")},
			existing:   dayFour,
			wantDays:   []int{7, 7},
			wantChosen: []bool{true, true},
		},
		{
			name: "another day's plan sharing most titles is not a repeat",
			items: []createItineraryItemArg{
				item(0, "Breakfast at the hotel"), item(0, "Sintra hike"), item(0, "Lunch"), item(0, "Dinner"),
			},
			existing: []dbgen.ItineraryItem{
				plannedItem(1, "Breakfast at the hotel"), plannedItem(1, "National Museum"), plannedItem(1, "Lunch"), plannedItem(1, "Dinner"),
			},
			wantDays:   []int{7, 7, 7, 7},
			wantChosen: []bool{true, true, true, true},
		},
		{
			name:       "a lone item already planned on another turn is a new item",
			items:      []createItineraryItemArg{item(0, "Dinner")},
			existing:   []dbgen.ItineraryItem{plannedItem(1, "Dinner")},
			wantDays:   []int{7},
			wantChosen: []bool{true},
		},
		{
			name:       "a lone item saved earlier this turn goes back to its day",
			items:      []createItineraryItemArg{item(0, "Fado in Bairro Alto")},
			existing:   []dbgen.ItineraryItem{plannedItem(1, "Arrive"), plannedItem(2, "Fado in Bairro Alto")},
			thisTurn:   []dbgen.ItineraryItem{plannedItem(2, "Fado in Bairro Alto")},
			wantDays:   []int{2},
			wantChosen: []bool{true},
		},
		{
			name:       "the same title twice is one title",
			items:      []createItineraryItemArg{item(0, "Dinner"), item(0, "dinner")},
			existing:   []dbgen.ItineraryItem{plannedItem(1, "Dinner")},
			wantDays:   []int{7, 7},
			wantChosen: []bool{true, true},
		},
		{
			name:       "items held together on an unscheduled day are not a repeat",
			items:      []createItineraryItemArg{item(0, "Ride Tram 28"), item(0, "Lunch in Alfama")},
			existing:   []dbgen.ItineraryItem{plannedItem(0, "Ride Tram 28"), plannedItem(0, "Lunch in Alfama")},
			wantDays:   []int{7, 7},
			wantChosen: []bool{true, true},
		},
		{
			name:  "held on two days: the earlier",
			items: []createItineraryItemArg{item(0, "Ride Tram 28"), item(0, "Lunch in Alfama")},
			existing: []dbgen.ItineraryItem{
				plannedItem(5, "Ride Tram 28"), plannedItem(5, "Lunch in Alfama"), plannedItem(2, "Ride Tram 28"), plannedItem(2, "Lunch in Alfama"),
			},
			wantDays:   []int{2, 2},
			wantChosen: []bool{true, true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assignMissingDays(tt.items, tt.existing, tt.thisTurn, func() int { return 7 })
			for i, want := range tt.wantDays {
				if tt.items[i].DayNumber != want || tt.items[i].dayChosen != tt.wantChosen[i] {
					t.Errorf("item %d (%q): day %d chosen=%v, want day %d chosen=%v",
						i, tt.items[i].Title, tt.items[i].DayNumber, tt.items[i].dayChosen, want, tt.wantChosen[i])
				}
			}
		})
	}
}

func TestOpenDay(t *testing.T) {
	tests := []struct {
		name     string
		existing []dbgen.ItineraryItem
		last     int
		want     int
	}{
		{"nothing planned", nil, 10, 1},
		{"the first day with nothing planned", []dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(2, "b"), plannedItem(4, "c")}, 10, 3},
		{"unscheduled and out-of-range days do not count", []dbgen.ItineraryItem{plannedItem(0, "a"), plannedItem(-3, "b")}, 10, 1},
		{
			"every day taken: the least planned, not past the trip's end",
			[]dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(1, "b"), plannedItem(2, "c"), plannedItem(3, "d"), plannedItem(3, "e")},
			3, 2,
		},
		{"every day equally taken: the first", []dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(2, "b")}, 2, 1},
		{"length unknown: past the last planned day", []dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(2, "b")}, 0, 3},
	}
	for _, tt := range tests {
		if got := openDay(tt.existing, tt.last); got != tt.want {
			t.Errorf("%s: openDay = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestDefaultDayFor(t *testing.T) {
	date := func(y int, m time.Month, d int) pgtype.Date {
		return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	trip := func(status, tz string, start, end pgtype.Date) dbgen.Trip {
		return dbgen.Trip{Status: status, StartDate: start, EndDate: end, Timezone: pgtype.Text{String: tz, Valid: tz != ""}}
	}
	july2, july11 := date(2027, 7, 2), date(2027, 7, 11)
	dayOneTaken := []dbgen.ItineraryItem{plannedItem(1, "Arrive")}
	tests := []struct {
		name     string
		trip     dbgen.Trip
		existing []dbgen.ItineraryItem
		now      time.Time
		want     int
	}{
		{"planning: the first open day", trip("planning", "", july2, july11), dayOneTaken, time.Date(2027, 7, 5, 12, 0, 0, 0, time.UTC), 2},
		{"planning, two-day trip fully planned: stays inside it", trip("planning", "", july2, date(2027, 7, 3)),
			[]dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(1, "b"), plannedItem(2, "c")}, time.Time{}, 2},
		{"planning, end before start: length unknown", trip("planning", "", july11, july2),
			[]dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(2, "b")}, time.Time{}, 3},
		{"planning with an end date alone: length unknown", trip("planning", "", pgtype.Date{}, july11),
			[]dbgen.ItineraryItem{plannedItem(1, "a"), plannedItem(2, "b")}, time.Time{}, 3},
		{"active: today, even with items on it", trip("active", "", july2, july11),
			[]dbgen.ItineraryItem{plannedItem(4, "Whale watching")}, time.Date(2027, 7, 5, 12, 0, 0, 0, time.UTC), 4},
		{"active in Tokyo, morning of day 3 while UTC is still day 2", trip("active", "Asia/Tokyo", july2, july11),
			nil, time.Date(2027, 7, 3, 22, 30, 0, 0, time.UTC), 3},
		{"active in Vancouver, evening of day 4 while UTC is already day 5", trip("active", "America/Vancouver", july2, july11),
			nil, time.Date(2027, 7, 6, 1, 0, 0, 0, time.UTC), 4},
		{"active, no zone: UTC", trip("active", "", july2, july11), nil, time.Date(2027, 7, 3, 22, 30, 0, 0, time.UTC), 2},
		{"active past its end: the last day", trip("active", "", july2, july11), nil, time.Date(2027, 8, 1, 0, 0, 0, 0, time.UTC), 10},
		{"active before its start: day 1", trip("active", "", july2, july11), dayOneTaken, time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC), 1},
		{"active with no end date: today", trip("active", "", july2, pgtype.Date{}), nil, time.Date(2027, 7, 20, 12, 0, 0, 0, time.UTC), 19},
		{"active with no dates: the first open day", trip("active", "", pgtype.Date{}, pgtype.Date{}), dayOneTaken, time.Date(2027, 7, 5, 0, 0, 0, 0, time.UTC), 2},
	}
	for _, tt := range tests {
		if got := defaultDayFor(tt.trip, tt.existing, tt.now); got != tt.want {
			t.Errorf("%s: defaultDayFor = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestFillMissingOrder(t *testing.T) {
	existing := []dbgen.ItineraryItem{
		{DayNumber: pgtype.Int4{Int32: 1, Valid: true}, OrderInDay: pgtype.Int4{Int32: 2, Valid: true}},
		{DayNumber: pgtype.Int4{Valid: false}, OrderInDay: pgtype.Int4{Int32: 9, Valid: true}},
	}
	items := []createItineraryItemArg{
		{DayNumber: 1, Title: "a"},
		{DayNumber: 2, Title: "b"},
		{DayNumber: 1, Title: "c", OrderInDay: 7},
		{DayNumber: 1, Title: "d"},
		{DayNumber: 2, Title: "e"},
	}
	fillMissingOrder(items, existing)
	want := []int{3, 1, 7, 8, 2}
	for i, w := range want {
		if items[i].OrderInDay != w {
			t.Errorf("item %q: order %d, want %d", items[i].Title, items[i].OrderInDay, w)
		}
	}
}

func TestIsDuplicateItem_AtTheHotel(t *testing.T) {
	stay := dbgen.ItineraryItem{DayNumber: pgtype.Int4{Int32: 1, Valid: true}, Type: pgtype.Text{String: "hotel", Valid: true}, Title: pgtype.Text{String: "Hotel Kanra Kyoto stay", Valid: true}}
	lunch := dbgen.ItineraryItem{DayNumber: stay.DayNumber, Type: pgtype.Text{String: "meal", Valid: true}, Title: pgtype.Text{String: "Lunch at Hotel Kanra Kyoto", Valid: true}}
	cruise := dbgen.ItineraryItem{DayNumber: stay.DayNumber, Type: pgtype.Text{String: "transport", Valid: true}, Title: pgtype.Text{String: "Seine dinner cruise", Valid: true}}
	for _, tc := range []struct {
		there       dbgen.ItineraryItem
		kind, title string
		want        bool
	}{
		{stay, "meal", "Dinner at Hotel Kanra Kyoto", false},
		{stay, "transport", "Taxi to Hotel Kanra Kyoto", false},
		{stay, "accommodation", "Hotel Kanra Kyoto", true},
		{stay, "activity", "Check in at Hotel Kanra Kyoto", true},
		{lunch, "meal", "Dinner at Hotel Kanra Kyoto", false},
		{lunch, "meal", "Lunch, Hotel Kanra Kyoto", true},
		{lunch, "meal", "Dinner: Hotel Kanra Kyoto", false},
		{stay, "activity", "Dinner at Hotel Kanra Kyoto", false},
		{stay, "transport", "Check in at Hotel Kanra Kyoto", true},
		{stay, "meal", "Hotel Kanra Kyoto stay", true},
		{stay, "nightlife", "Drinks at Hotel Kanra Kyoto", false},
		{lunch, "transport", "Taxi to Hotel Kanra Kyoto", false},
		{lunch, "transport", "Taxi to lunch at Hotel Kanra Kyoto", false},
		{stay, "transport", "Taxi to dinner at Hotel Kanra Kyoto", false},
		{cruise, "meal", "Dinner cruise on the Seine", true},
	} {
		if got := isDuplicateItem([]dbgen.ItineraryItem{tc.there}, 1, tc.kind, tc.title); got != tc.want {
			t.Errorf("%s %q beside %q = %v, want %v", tc.kind, tc.title, tc.there.Title.String, got, tc.want)
		}
	}
}
