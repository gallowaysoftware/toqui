package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/clock"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// --- Public view endpoint tests ---

func TestSharedHandler_HandlePublicView_MethodNotAllowed(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodPost, "/shared/abc123", nil)
	w := httptest.NewRecorder()
	handler.HandlePublicView(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}
}

func TestSharedHandler_HandlePublicView_EmptyToken(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodGet, "/shared/", nil)
	w := httptest.NewRecorder()
	handler.HandlePublicView(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
	}
	// "Not found" is as true only for now as the trip itself would be.
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestSharedHandler_HandlePublicView_InvalidToken(t *testing.T) {
	// tripSvc is nil, so GetByShareToken will panic if called.
	// We test that the handler does not crash on a nil tripSvc by testing
	// only the path extraction — a full integration test would need a DB.
	// This tests the 404 for token with slashes (invalid path).
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodGet, "/shared/abc/def", nil)
	w := httptest.NewRecorder()
	handler.HandlePublicView(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
	}
}

// Anyone with the link reads the whole answer, so a field is added to it only
// when the shared page (lib/sharedTrip.ts) starts showing it.
func TestSharedTripResponse_HoldsOnlyWhatThePageReads(t *testing.T) {
	day := func(y int, m time.Month, d int) pgtype.Date {
		return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	tr := &dbgen.Trip{
		ID:                   uuid.New(),
		UserID:               uuid.New(),
		Title:                "Mexico",
		Description:          text("Two weeks"),
		Status:               "active",
		StartDate:            day(2027, 2, 1),
		EndDate:              day(2027, 2, 14),
		DestinationCountry:   text("MX"),
		ShareToken:           text("thelinkitself"),
		DestinationCountries: []string{"MX", "GT"},
		BudgetCents:          pgtype.Int8{Int64: 500000, Valid: true},
		Currency:             text("CAD"),
		Notes:                text("private notes"),
		CoverImageUrl:        text("https://example.com/cover.jpg"),
		Timezone:             text("America/Mexico_City"),
	}
	items := []dbgen.ItineraryItem{{
		ID:                 uuid.New(),
		TripID:             tr.ID,
		DayNumber:          pgtype.Int4{Int32: 1, Valid: true},
		OrderInDay:         pgtype.Int4{Int32: 0, Valid: true},
		Type:               text("flight"),
		Title:              text("Flight out"),
		Description:        text("Morning"),
		EstimatedCostCents: pgtype.Int8{Int64: 42000, Valid: true},
		CostCurrency:       text("CAD"),
	}, {
		DayNumber:      pgtype.Int4{Int32: 1, Valid: true},
		Title:          text("Tacos"),
		LocalStartTime: clock.Of(20 * 60),
		LocalEndTime:   clock.Of(21*60 + 30),
	}, {
		DayNumber: pgtype.Int4{Int32: 1, Valid: true},
		Title:     text("Hotel"),
		BookingID: pgtype.UUID{Bytes: uuid.New(), Valid: true},
		StartTime: pgtype.Timestamptz{Time: time.Date(2027, 2, 1, 21, 0, 0, 0, time.UTC), Valid: true},
		// Not something the app stores; the page leaves them out if it is there.
		LocalStartTime: clock.Of(15 * 60),
		LocalEndTime:   clock.Of(16 * 60),
		Timezone:       text("America/Mexico_City"),
	}}
	asIs := func(s string) string { return s }

	got, err := json.Marshal(sharedTripResponse{
		Trip:      buildSharedTripInfo(tr, asIs),
		Itinerary: buildSharedItinerary(items, asIs),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `{"trip":{"title":"Mexico","description":"Two weeks","destination_country":"MX","start_date":"2027-02-01","end_date":"2027-02-14"},` +
		`"itinerary":[{"day_number":1,"items":[{"title":"Flight out","type":"flight","description":"Morning"},` +
		`{"title":"Tacos","local_start_time":"20:00","local_end_time":"21:30"},{"title":"Hotel"}]}]}`
	if string(got) != want {
		t.Errorf("public answer:\n got %s\nwant %s", got, want)
	}
}

func TestSharedTripResponse_EveryTextPassesTheRedactor(t *testing.T) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	tr := &dbgen.Trip{Title: "a", Description: text("b"), DestinationCountry: text("c")}
	items := []dbgen.ItineraryItem{{Title: text("d"), Type: text("e"), Description: text("f")}}
	var seen []string
	record := func(s string) string {
		seen = append(seen, s)
		return "x"
	}

	got, err := json.Marshal(sharedTripResponse{
		Trip:      buildSharedTripInfo(tr, record),
		Itinerary: buildSharedItinerary(items, record),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Join(seen, "") != "abcdef" {
		t.Errorf("redactor saw %q, want every text of the trip and its plan", seen)
	}
	const want = `{"trip":{"title":"x","description":"x","destination_country":"x"},"itinerary":[{"day_number":0,"items":[{"title":"x","type":"x","description":"x"}]}]}`
	if string(got) != want {
		t.Errorf("public answer:\n got %s\nwant %s", got, want)
	}
}

// --- Sharing status endpoint tests ---

func TestSharedHandler_HandleStatus_MethodNotAllowed(t *testing.T) {
	handler := &SharedHandler{}

	w := httptest.NewRecorder()
	handler.HandleStatus(w, httptest.NewRequest(http.MethodDelete, "/api/trips/share", nil))

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}
}

func TestSharedHandler_HandleStatus_MissingAuth(t *testing.T) {
	handler := &SharedHandler{authSvc: newTestAuthService()}

	w := httptest.NewRecorder()
	handler.HandleStatus(w, httptest.NewRequest(http.MethodGet, "/api/trips/share?trip_id="+uuid.NewString(), nil))

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSharedHandler_HandleStatus_InvalidTripID(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}
	token, err := authSvc.GenerateAccessToken(mustNewUUID(t))
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	for _, query := range []string{"", "?trip_id=", "?trip_id=not-a-uuid"} {
		req := httptest.NewRequest(http.MethodGet, "/api/trips/share"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.HandleStatus(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("%q: expected status %d, got %d", query, http.StatusBadRequest, w.Code)
		}
	}
}

// One path, two methods: each must reach its own handler, and nothing else gets in.
func TestSharedHandler_HandleShare_RoutesByMethod(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}
	token, err := authSvc.GenerateAccessToken(mustNewUUID(t))
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	for _, tc := range []struct {
		method, target, body, wantBody string
		want                           int
	}{
		// A GET reads its trip from the query, a POST from the body.
		{http.MethodGet, "/api/trips/share?trip_id=not-a-uuid", "", "invalid trip_id", http.StatusBadRequest},
		{http.MethodPost, "/api/trips/share?trip_id=" + uuid.NewString(), "not json", "invalid request body", http.StatusBadRequest},
		{http.MethodDelete, "/api/trips/share", "", "method not allowed", http.StatusMethodNotAllowed},
		{http.MethodPut, "/api/trips/share", "", "method not allowed", http.StatusMethodNotAllowed},
	} {
		req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.HandleShare(w, req)

		if w.Code != tc.want || strings.TrimSpace(w.Body.String()) != tc.wantBody {
			t.Errorf("%s %s: got %d %q, want %d %q", tc.method, tc.target, w.Code, w.Body.String(), tc.want, tc.wantBody)
		}
	}
}

// --- Enable sharing endpoint tests ---

func TestSharedHandler_HandleEnable_MethodNotAllowed(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodGet, "/api/trips/share", nil)
	w := httptest.NewRecorder()
	handler.HandleEnable(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}
}

func TestSharedHandler_HandleEnable_MissingAuth(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/share", strings.NewReader(`{"trip_id":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.HandleEnable(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSharedHandler_HandleEnable_InvalidBearerToken(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/share", strings.NewReader(`{"trip_id":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer invalid-token")
	w := httptest.NewRecorder()
	handler.HandleEnable(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSharedHandler_HandleEnable_InvalidTripID(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}

	// Generate a valid token for auth
	userID := mustNewUUID(t)
	token, err := authSvc.GenerateAccessToken(userID)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/share", strings.NewReader(`{"trip_id":"not-a-uuid"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.HandleEnable(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

// --- Disable sharing endpoint tests ---

func TestSharedHandler_HandleDisable_MethodNotAllowed(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodGet, "/api/trips/unshare", nil)
	w := httptest.NewRecorder()
	handler.HandleDisable(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}
}

func TestSharedHandler_HandleDisable_MissingAuth(t *testing.T) {
	handler := &SharedHandler{}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/unshare", strings.NewReader(`{"trip_id":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.HandleDisable(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSharedHandler_HandleDisable_InvalidBearerToken(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/unshare", strings.NewReader(`{"trip_id":"test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer invalid-token")
	w := httptest.NewRecorder()
	handler.HandleDisable(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestSharedHandler_HandleDisable_InvalidTripID(t *testing.T) {
	authSvc := newTestAuthService()
	handler := &SharedHandler{authSvc: authSvc}

	userID := mustNewUUID(t)
	token, err := authSvc.GenerateAccessToken(userID)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/trips/unshare", strings.NewReader(`{"trip_id":"not-a-uuid"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.HandleDisable(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

// --- Helpers ---

func mustNewUUID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewRandom()
	if err != nil {
		t.Fatalf("new UUID: %v", err)
	}
	return id
}
