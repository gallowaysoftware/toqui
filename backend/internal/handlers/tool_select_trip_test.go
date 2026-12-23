package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type stubTripGetter struct{ trip dbgen.Trip }

func (s stubTripGetter) GetByID(context.Context, uuid.UUID, uuid.UUID) (*dbgen.Trip, error) {
	return &s.trip, nil
}

// A trip picked in selection mode is written to in the same turn, under a
// prompt built before it was picked: the result is where its days are read.
func TestSelectTripTool_ResultCarriesTheTripsDays(t *testing.T) {
	run := func(tr dbgen.Trip) map[string]string {
		t.Helper()
		tool := &SelectTripTool{tripSvc: stubTripGetter{trip: tr}, userID: uuid.New()}
		raw, err := tool.Execute(context.Background(), json.RawMessage(`{"trip_id":"`+tr.ID.String()+`"}`))
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		var result map[string]string
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return result
	}

	dated := run(dbgen.Trip{ID: uuid.New(), Title: "Mexico", Status: "planning", StartDate: pgDay(t, "2027-03-13"), EndDate: pgDay(t, "2027-03-21")})
	if dated["start_date"] != "2027-03-13" || dated["end_date"] != "2027-03-21" {
		t.Errorf("dates = %q to %q, want 2027-03-13 to 2027-03-21", dated["start_date"], dated["end_date"])
	}
	if rows := dayRows(dated["trip_days"]); len(rows) != 9 || rows[3] != "Day 4: Tue Mar 16 2027" {
		t.Errorf("trip_days rows = %q, want the nine days with Tue Mar 16 2027 as Day 4", rows)
	}

	undated := run(dbgen.Trip{ID: uuid.New(), Title: "Someday", Status: "planning"})
	if _, ok := undated["start_date"]; ok || !strings.Contains(undated["trip_days"], "Travel dates: none yet") {
		t.Errorf("an undated trip's result should say it has no dates: %v", undated)
	}
}

func TestSelectTripTool_Definition(t *testing.T) {
	tool := NewSelectTripTool(nil, uuid.New(), nil)
	def := tool.Definition()

	if def.Name != "select_trip" {
		t.Errorf("name = %q, want %q", def.Name, "select_trip")
	}
	if def.Description == "" {
		t.Error("description is empty")
	}

	var params map[string]any
	if err := json.Unmarshal(def.Parameters, &params); err != nil {
		t.Fatalf("parameters is not valid JSON: %v", err)
	}
	props, _ := params["properties"].(map[string]any)
	if _, ok := props["trip_id"]; !ok {
		t.Error("trip_id property missing")
	}
	required, _ := params["required"].([]any)
	if len(required) != 1 || required[0] != "trip_id" {
		t.Errorf("required = %v, want [trip_id]", required)
	}
}

func TestSelectTripTool_Execute_InvalidJSON(t *testing.T) {
	tool := NewSelectTripTool(nil, uuid.New(), nil)
	_, err := tool.Execute(context.Background(), json.RawMessage(`not json`))
	if err == nil {
		t.Fatal("expected error for non-JSON args")
	}
	if !strings.Contains(err.Error(), "parse args") {
		t.Errorf("error = %q, want 'parse args'", err)
	}
}

func TestSelectTripTool_Execute_InvalidUUID(t *testing.T) {
	// Garbage trip_id must fail at uuid.Parse, before any service call.
	// Without this gate a malformed ID would either land as a 404 (if the
	// service is forgiving) or a confusing internal error.
	tool := NewSelectTripTool(nil, uuid.New(), nil)
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"trip_id":"not-a-uuid"}`))
	if err == nil {
		t.Fatal("expected error for malformed trip_id")
	}
	if !strings.Contains(err.Error(), "invalid trip_id") {
		t.Errorf("error = %q, want 'invalid trip_id'", err)
	}
}

func TestSelectTripTool_Execute_EmptyTripID(t *testing.T) {
	tool := NewSelectTripTool(nil, uuid.New(), nil)
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"trip_id":""}`))
	if err == nil {
		t.Fatal("expected error for empty trip_id")
	}
	// uuid.Parse("") returns an error — mirror the same code path as
	// arbitrary garbage, no separate "trip_id is required" gate.
	if !strings.Contains(err.Error(), "invalid trip_id") {
		t.Errorf("error = %q, want 'invalid trip_id' (empty falls through to uuid.Parse)", err)
	}
}
