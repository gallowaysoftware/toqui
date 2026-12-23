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

func TestUpdateTripTool_Definition(t *testing.T) {
	tool := NewUpdateTripTool(nil, [16]byte{}, [16]byte{}, nil)
	def := tool.Definition()

	if def.Name != "update_trip" {
		t.Errorf("expected name %q, got %q", "update_trip", def.Name)
	}

	if def.Description == "" {
		t.Error("expected non-empty description")
	}

	// Verify parameters is valid JSON
	var params map[string]any
	if err := json.Unmarshal(def.Parameters, &params); err != nil {
		t.Fatalf("parameters is not valid JSON: %v", err)
	}

	// All fields are optional, so there should be no required array
	if _, ok := params["required"]; ok {
		t.Error("expected no required fields — all update_trip parameters are optional")
	}

	// Verify the properties exist
	props, ok := params["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties in parameters")
	}
	for _, field := range []string{"title", "description", "destination_countries"} {
		if _, ok := props[field]; !ok {
			t.Errorf("expected %q in properties", field)
		}
	}
}

func TestUpdateTripTool_Execute_InvalidJSON(t *testing.T) {
	tool := NewUpdateTripTool(nil, [16]byte{}, [16]byte{}, nil)

	_, err := tool.Execute(context.Background(), json.RawMessage(`not json`))
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestUpdateTripTool_Execute_NoFields(t *testing.T) {
	tool := NewUpdateTripTool(nil, [16]byte{}, [16]byte{}, nil)

	result, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var resp map[string]string
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("expected valid JSON response: %v", err)
	}
	if resp["error"] != "no_fields" {
		t.Errorf("expected error 'no_fields', got %q", resp["error"])
	}
}

func TestUpdateTripTool_Execute_EmptyStrings(t *testing.T) {
	// Empty strings and empty array should be treated as no-op
	tool := NewUpdateTripTool(nil, [16]byte{}, [16]byte{}, nil)

	result, err := tool.Execute(context.Background(), json.RawMessage(`{"title": "", "description": "", "destination_countries": []}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var resp map[string]string
	if err := json.Unmarshal(result, &resp); err != nil {
		t.Fatalf("expected valid JSON response: %v", err)
	}
	if resp["error"] != "no_fields" {
		t.Errorf("expected error 'no_fields', got %q", resp["error"])
	}
}

func TestUpdateTripArgs_ParseTitle(t *testing.T) {
	var args updateTripArgs
	if err := json.Unmarshal([]byte(`{"title": "New Title"}`), &args); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if args.Title != "New Title" {
		t.Errorf("expected title %q, got %q", "New Title", args.Title)
	}
	if args.Description != "" {
		t.Errorf("expected empty description, got %q", args.Description)
	}
	if len(args.DestinationCountries) != 0 {
		t.Errorf("expected empty destination_countries, got %v", args.DestinationCountries)
	}
}

func TestUpdateTripArgs_ParseDescription(t *testing.T) {
	var args updateTripArgs
	if err := json.Unmarshal([]byte(`{"description": "A relaxing beach trip"}`), &args); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if args.Title != "" {
		t.Errorf("expected empty title, got %q", args.Title)
	}
	if args.Description != "A relaxing beach trip" {
		t.Errorf("expected description %q, got %q", "A relaxing beach trip", args.Description)
	}
}

func TestUpdateTripArgs_ParseDestinations(t *testing.T) {
	var args updateTripArgs
	if err := json.Unmarshal([]byte(`{"destination_countries": ["GR", "TR"]}`), &args); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(args.DestinationCountries) != 2 {
		t.Fatalf("expected 2 destination countries, got %d", len(args.DestinationCountries))
	}
	if args.DestinationCountries[0] != "GR" || args.DestinationCountries[1] != "TR" {
		t.Errorf("expected [GR, TR], got %v", args.DestinationCountries)
	}
}

func TestUpdateTripArgs_ParseAllFields(t *testing.T) {
	var args updateTripArgs
	if err := json.Unmarshal([]byte(`{
		"title": "Mediterranean Adventure",
		"description": "Exploring coastal towns",
		"destination_countries": ["IT", "HR", "GR"]
	}`), &args); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if args.Title != "Mediterranean Adventure" {
		t.Errorf("expected title %q, got %q", "Mediterranean Adventure", args.Title)
	}
	if args.Description != "Exploring coastal towns" {
		t.Errorf("expected description %q, got %q", "Exploring coastal towns", args.Description)
	}
	if len(args.DestinationCountries) != 3 {
		t.Errorf("expected 3 countries, got %d", len(args.DestinationCountries))
	}
}

func TestUpdateTripTool_Execute_RefusesBadDatesBeforeSaving(t *testing.T) {
	// A nil trip service: a refusal that came after the save would panic.
	tool := NewUpdateTripTool(nil, [16]byte{}, [16]byte{}, nil)
	tests := []struct {
		name, args, wantError string
	}{
		{"start is prose", `{"start_date":"next Friday"}`, "invalid_start_date"},
		{"end is not a calendar day", `{"end_date":"2027-02-30"}`, "invalid_end_date"},
		{"end before start", `{"start_date":"2026-12-24","end_date":"2026-12-23"}`, "end_before_start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := tool.Execute(context.Background(), json.RawMessage(tt.args))
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			var result map[string]string
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if result["error"] != tt.wantError {
				t.Errorf("error = %q, want %q", result["error"], tt.wantError)
			}
		})
	}
}

// stubTripUpdater holds one trip and applies update_trip's dates to it the way
// the UpdateTrip query does: a date that is not sent is kept.
type stubTripUpdater struct {
	trip  dbgen.Trip
	calls int
}

func (s *stubTripUpdater) Update(_ context.Context, _, _ uuid.UUID, title, _, _ string, startDate, endDate *time.Time, _ *int64, _, _, _, _ string) (*dbgen.Trip, error) {
	s.calls++
	if title != "" {
		s.trip.Title = title
	}
	if startDate != nil {
		s.trip.StartDate = pgtype.Date{Time: *startDate, Valid: true}
	}
	if endDate != nil {
		s.trip.EndDate = pgtype.Date{Time: *endDate, Valid: true}
	}
	updated := s.trip
	return &updated, nil
}

func (s *stubTripUpdater) SetDestinations(context.Context, uuid.UUID, uuid.UUID, []string) error {
	return nil
}

func runUpdateTrip(t *testing.T, svc *stubTripUpdater, args string) map[string]string {
	t.Helper()
	tool := &UpdateTripTool{tripSvc: svc, tripID: svc.trip.ID, userID: uuid.New()}
	raw, err := tool.Execute(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var result map[string]string
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("result is not a flat JSON object: %v\n%s", err, raw)
	}
	return result
}

func TestUpdateTripTool_MovingTheDatesSaysTheNewDaysReplaceThePrompts(t *testing.T) {
	svc := &stubTripUpdater{trip: dbgen.Trip{ID: uuid.New(), Title: "Mexico", StartDate: pgDay(t, "2027-03-13"), EndDate: pgDay(t, "2027-03-21")}}

	// Only the end is sent: the table still starts from the stored start.
	result := runUpdateTrip(t, svc, `{"end_date":"2027-03-15"}`)
	if rows := dayRows(result["trip_days"]); len(rows) != 3 || rows[0] != "Day 1: Sat Mar 13 2027" || rows[2] != "Day 3: Mon Mar 15 2027" {
		t.Errorf("trip_days rows = %q, want the three days from Sat Mar 13 2027", rows)
	}
	want := `Trip updated successfully. The trip's dates changed: for the rest of this turn trip_days in this result replaces the "Trip days" list and the day labels on the existing itinerary in your instructions, which show the dates as they were before.`
	if result["message"] != want {
		t.Errorf("message = %q\nwant      %q", result["message"], want)
	}

	result = runUpdateTrip(t, svc, `{"start_date":"2027-03-14"}`)
	if rows := dayRows(result["trip_days"]); len(rows) != 2 || rows[0] != "Day 1: Sun Mar 14 2027" {
		t.Errorf("trip_days rows = %q, want the two days from Sun Mar 14 2027", rows)
	}
	if !strings.Contains(result["message"], "replaces the \"Trip days\" list") {
		t.Errorf("message = %q, want the note that these days replace the prompt's", result["message"])
	}
}

func TestUpdateTripTool_ARenameLeavesThePromptsDaysStanding(t *testing.T) {
	svc := &stubTripUpdater{trip: dbgen.Trip{ID: uuid.New(), Title: "Mexico", StartDate: pgDay(t, "2027-03-13"), EndDate: pgDay(t, "2027-03-21")}}
	result := runUpdateTrip(t, svc, `{"title":"Mexico Family Week"}`)
	if svc.calls != 1 || result["title"] != "Mexico Family Week" {
		t.Fatalf("rename did not go through: %v", result)
	}
	if _, ok := result["trip_days"]; ok {
		t.Errorf("a rename returned a day table, which tells the model the dates moved: %v", result)
	}
	if result["message"] != "Trip updated successfully." {
		t.Errorf("message = %q", result["message"])
	}
}

func TestUpdateTripTool_RefusesATripLongerThanTenYears(t *testing.T) {
	svc := &stubTripUpdater{trip: dbgen.Trip{ID: uuid.New()}}
	result := runUpdateTrip(t, svc, `{"start_date":"2027-03-13","end_date":"2207-03-21"}`)
	if result["error"] != "trip_too_long" || svc.calls != 0 {
		t.Errorf("result = %v after %d saves, want a trip_too_long refusal and no save", result, svc.calls)
	}
}
