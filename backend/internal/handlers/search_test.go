package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestSearchItinerary_MethodNotAllowed(t *testing.T) {
	h := NewSearchHandler(nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/search/itinerary?q=ramen", nil)
	w := httptest.NewRecorder()

	h.HandleSearchItinerary(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func TestSearchItinerary_NoAuth(t *testing.T) {
	// authSvc is nil so any auth check will fail — simulates an unauthenticated request.
	h := &SearchHandler{}

	req := httptest.NewRequest(http.MethodGet, "/api/search/itinerary?q=ramen", nil)
	w := httptest.NewRecorder()

	h.HandleSearchItinerary(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestSearchItinerary_EmptyQuery(t *testing.T) {
	// Even without auth, the method check passes and the empty-query check
	// should return 400. We need auth to pass first though, so test ordering:
	// method -> auth -> query. Without auth it returns 401 before checking q.
	h := &SearchHandler{}

	req := httptest.NewRequest(http.MethodGet, "/api/search/itinerary?q=", nil)
	w := httptest.NewRecorder()

	h.HandleSearchItinerary(w, req)

	// Without auth, returns 401 before checking q.
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestSearchBookings_MethodNotAllowed(t *testing.T) {
	h := NewSearchHandler(nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/search/bookings?q=delta", nil)
	w := httptest.NewRecorder()

	h.HandleSearchBookings(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func TestSearchBookings_NoAuth(t *testing.T) {
	h := &SearchHandler{}

	req := httptest.NewRequest(http.MethodGet, "/api/search/bookings?q=delta", nil)
	w := httptest.NewRecorder()

	h.HandleSearchBookings(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// Search reaches trips shared with the caller, so a hit is the item as
// GetItinerary shows it and nothing else of the row.
func TestItinerarySearchHit_CarriesOnlyWhatTheItineraryShows(t *testing.T) {
	item := dbgen.ItineraryItem{
		ID:           uuid.New(),
		TripID:       uuid.New(),
		DayNumber:    pgtype.Int4{Int32: 2, Valid: true},
		Title:        pgtype.Text{String: "Colosseum", Valid: true},
		Location:     "0101000020E6100000",
		Metadata:     []byte(`{"source":"booking"}`),
		BookingID:    pgtype.UUID{Bytes: uuid.New(), Valid: true},
		LocationName: pgtype.Text{String: "Piazza del Colosseo", Valid: true},
	}

	raw, err := json.Marshal(newItinerarySearchHit(item))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var hit map[string]any
	if err := json.Unmarshal(raw, &hit); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	var got []string
	for key := range hit {
		got = append(got, key)
	}
	slices.Sort(got)
	want := []string{
		"cost_currency", "day_number", "description", "end_time", "estimated_cost_cents",
		"id", "local_end_time", "local_start_time", "order_in_day", "start_time", "timezone", "title", "trip_id", "type",
	}
	if !slices.Equal(got, want) {
		t.Errorf("a hit carries %v, want %v", got, want)
	}
	if hit["id"] != item.ID.String() || hit["trip_id"] != item.TripID.String() || hit["title"] != "Colosseum" || hit["day_number"] != float64(2) {
		t.Errorf("a hit lost the item's own fields: %s", raw)
	}
}
