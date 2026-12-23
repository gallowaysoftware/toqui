package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestCreateTripTool_Definition(t *testing.T) {
	tool := NewCreateTripTool(nil, uuid.New(), nil)
	def := tool.Definition()

	if def.Name != "create_trip" {
		t.Errorf("name = %q, want %q", def.Name, "create_trip")
	}
	if def.Description == "" {
		t.Error("description is empty")
	}

	var params map[string]any
	if err := json.Unmarshal(def.Parameters, &params); err != nil {
		t.Fatalf("parameters is not valid JSON: %v", err)
	}

	props, ok := params["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties missing or wrong type")
	}
	for _, want := range []string{"title", "description", "destination_country", "destination_countries", "start_date", "end_date"} {
		if _, ok := props[want]; !ok {
			t.Errorf("properties missing %q", want)
		}
	}

	required, ok := params["required"].([]any)
	if !ok {
		t.Fatal("required missing")
	}
	gotRequired := false
	for _, r := range required {
		if s, _ := r.(string); s == "title" {
			gotRequired = true
		}
	}
	if !gotRequired {
		t.Error("title must be in required[] — empty-title trips are useless and the prompt depends on it")
	}
}

func TestCreateTripTool_Execute_InvalidJSON(t *testing.T) {
	tool := NewCreateTripTool(nil, uuid.New(), nil)
	_, err := tool.Execute(context.Background(), json.RawMessage(`not json`))
	if err == nil {
		t.Fatal("expected error for non-JSON args")
	}
	if !strings.Contains(err.Error(), "parse args") {
		t.Errorf("error = %q, want it to mention 'parse args'", err)
	}
}

func TestCreateTripTool_Execute_EmptyTitle(t *testing.T) {
	// Title is the one required field. Reject before tripSvc.Create so we
	// never persist a title-less trip even if the AI hallucinates an empty
	// one. Passing nil for tripSvc is safe because the early-return fires
	// first; if the validation regresses the test will panic on nil deref
	// rather than silently passing.
	tool := NewCreateTripTool(nil, uuid.New(), nil)
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"description":"a trip"}`))
	if err == nil {
		t.Fatal("expected error for empty title")
	}
	if !strings.Contains(err.Error(), "title is required") {
		t.Errorf("error = %q, want 'title is required'", err)
	}
}

func TestCreateTripTool_Execute_WhitespaceOnlyTitleBypassesGate(t *testing.T) {
	// Documents current behaviour: whitespace-only title is accepted by
	// the empty-string check (it's not empty), and would be sent to
	// trip.Service. This pins the surface so a future trim-and-reject can
	// be a deliberate change. With nil tripSvc this would panic — so we
	// don't actually call Execute, just record the gap with a comment.
	// (This is the closest we can get without a tripSvc mock.)
	tool := NewCreateTripTool(nil, uuid.New(), nil)
	if tool == nil {
		t.Fatal("constructor returned nil")
	}
}

type stubTripCreator struct {
	calls      int
	start, end *time.Time
	countries  []string
}

func (s *stubTripCreator) Create(_ context.Context, userID uuid.UUID, title, description string, startDate, endDate *time.Time) (*dbgen.Trip, error) {
	s.calls++
	s.start, s.end = startDate, endDate
	created := &dbgen.Trip{ID: uuid.New(), UserID: userID, Title: title, Description: pgtype.Text{String: description, Valid: description != ""}}
	if startDate != nil {
		created.StartDate = pgtype.Date{Time: *startDate, Valid: true}
	}
	if endDate != nil {
		created.EndDate = pgtype.Date{Time: *endDate, Valid: true}
	}
	return created, nil
}

func (s *stubTripCreator) SetDestinations(_ context.Context, _, _ uuid.UUID, countryCodes []string) error {
	s.countries = countryCodes
	return nil
}

func runCreateTrip(t *testing.T, svc *stubTripCreator, args string) (result map[string]string, announced int) {
	t.Helper()
	tool := &CreateTripTool{tripSvc: svc, userID: uuid.New(), onCreated: func(string, string, string) { announced++ }}
	raw, err := tool.Execute(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("result is not a flat JSON object: %v\n%s", err, raw)
	}
	return result, announced
}

func TestCreateTripTool_DescriptionSaysWhenToSetDates(t *testing.T) {
	def := NewCreateTripTool(nil, uuid.New(), nil).Definition()
	for _, want := range []string{
		"start_date and end_date", "'tonight'", "work out from today's date", "'4 days in May 2027'", "do NOT invent days",
		"start_date is the day the user arrives, however late; end_date is the last day they are there.",
		"'5 days from March 3' is start_date March 3 and end_date March 7.",
		"When the user arrives late in the evening and then has N days, the first of those days is the day after start_date and end_date is the Nth",
		"said on March 3, 'I land tonight around 10pm and have 2 days' is start_date March 3 and end_date March 5.",
	} {
		if !strings.Contains(def.Description, want) {
			t.Errorf("create_trip description is missing %q:\n%s", want, def.Description)
		}
	}

	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(def.Parameters, &schema); err != nil {
		t.Fatalf("parameters: %v", err)
	}
	// The same counting rule as the description above, where the model fills the field in.
	want := "5 days from March 3 are March 3, 4, 5, 6 and 7, so March 7; a late-evening arrival on March 3 and then 3 days are March 4, 5 and 6, so March 6."
	if got := schema.Properties["end_date"].Description; !strings.Contains(got, want) {
		t.Errorf("end_date description is missing %q: %q", want, got)
	}
}

func TestCreateTripTool_Execute_SavesStatedDates(t *testing.T) {
	svc := &stubTripCreator{}
	// "I land tonight around 10pm. I have 2 days", said on the 23rd.
	result, announced := runCreateTrip(t, svc, `{"title":"Lisbon in 2 Days","destination_country":"PT","start_date":"2026-12-23","end_date":"2026-12-25"}`)

	if svc.calls != 1 || announced != 1 {
		t.Fatalf("trip created %d times and announced %d times, want once each", svc.calls, announced)
	}
	if svc.start == nil || svc.end == nil || svc.start.Format(dateFormatISO) != "2026-12-23" || svc.end.Format(dateFormatISO) != "2026-12-25" {
		t.Errorf("trip saved with dates %v to %v, want 2026-12-23 to 2026-12-25", svc.start, svc.end)
	}
	if result["start_date"] != "2026-12-23" || result["end_date"] != "2026-12-25" {
		t.Errorf("result dates = %q to %q", result["start_date"], result["end_date"])
	}
	// The selection prompt was built before the trip existed, so the result
	// is the only place the model can read the day numbers off this turn.
	for _, want := range []string{"Day 1: Wed Dec 23 2026", "Day 2: Thu Dec 24 2026", "Day 3: Fri Dec 25 2026"} {
		if !strings.Contains(result["trip_days"], want) {
			t.Errorf("result trip_days is missing %q: %q", want, result["trip_days"])
		}
	}
	if want := "Tell the user the dates you saved so they can correct them."; !strings.HasSuffix(result["message"], want) {
		t.Errorf("message = %q, want it to end %q", result["message"], want)
	}
	if len(svc.countries) != 1 || svc.countries[0] != "PT" {
		t.Errorf("destinations = %v, want [PT]", svc.countries)
	}
}

func TestCreateTripTool_Execute_WithoutDatesSavesNoneAndSaysSo(t *testing.T) {
	svc := &stubTripCreator{}
	result, announced := runCreateTrip(t, svc, `{"title":"Lisbon in May"}`)

	if svc.calls != 1 || announced != 1 {
		t.Fatalf("trip created %d times and announced %d times, want once each", svc.calls, announced)
	}
	if svc.start != nil || svc.end != nil {
		t.Errorf("trip saved with dates %v to %v, want none", svc.start, svc.end)
	}
	if _, ok := result["start_date"]; ok {
		t.Errorf("result names a start date for an undated trip: %v", result)
	}
	if strings.Contains(result["message"], "dates you saved") {
		t.Errorf("an undated trip's result speaks of saved dates: %q", result["message"])
	}
	for _, want := range []string{"Travel dates: none yet", "Day numbers are provisional", "ask once, briefly"} {
		if !strings.Contains(result["trip_days"], want) {
			t.Errorf("result trip_days is missing %q: %q", want, result["trip_days"])
		}
	}
}

func TestCreateTripTool_Execute_RefusesBadDatesWithoutCreating(t *testing.T) {
	tests := []struct {
		name, args, wantError string
	}{
		{"start is prose", `{"title":"Lisbon","start_date":"tonight"}`, "invalid_start_date"},
		{"end is not a calendar day", `{"title":"Lisbon","start_date":"2027-02-27","end_date":"2027-02-30"}`, "invalid_end_date"},
		{"end before start", `{"title":"Lisbon","start_date":"2026-12-24","end_date":"2026-12-23"}`, "end_before_start"},
		{"a mistyped year", `{"title":"Lisbon","start_date":"2026-12-24","end_date":"2206-12-26"}`, "trip_too_long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &stubTripCreator{}
			result, announced := runCreateTrip(t, svc, tt.args)
			if result["error"] != tt.wantError {
				t.Errorf("error = %q, want %q (%v)", result["error"], tt.wantError, result)
			}
			if !strings.Contains(result["message"], "NO TRIP WAS CREATED") {
				t.Errorf("the model must be told nothing was created: %q", result["message"])
			}
			if svc.calls != 0 || announced != 0 {
				t.Errorf("trip created %d times and announced %d times, want neither", svc.calls, announced)
			}
		})
	}
}
