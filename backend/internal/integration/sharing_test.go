//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

type sharingEnv struct {
	t       *testing.T
	pool    *pgxpool.Pool
	queries *dbgen.Queries
	tripSvc *trip.Service
	authSvc *auth.Service
	h       *handlers.SharedHandler
}

func newSharingEnv(t *testing.T) *sharingEnv {
	t.Helper()
	env := NewTestEnv(t)
	env.CleanDB(t)
	tripSvc := trip.NewService(env.Pool)
	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-sharing-32-chars!")
	return &sharingEnv{
		t:       t,
		pool:    env.Pool,
		queries: dbgen.New(env.Pool),
		tripSvc: tripSvc,
		authSvc: authSvc,
		h: handlers.NewSharedHandler(tripSvc, authSvc, "http://localhost").
			WithBookingService(booking.NewService(env.Pool, nil)),
	}
}

func (e *sharingEnv) person(name string) dbgen.User {
	e.t.Helper()
	u, err := e.queries.UpsertUserByGoogleID(context.Background(), dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "sharing-" + name, Valid: true},
		Email:    name + "@example.com",
		Name:     pgtype.Text{String: name, Valid: true},
	})
	if err != nil {
		e.t.Fatalf("create %s: %v", name, err)
	}
	return u
}

// as answers a request to the owner's sharing routes from the given user, or
// from nobody when userID is uuid.Nil.
func (e *sharingEnv) as(userID uuid.UUID, method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if userID != uuid.Nil {
		token, err := e.authSvc.GenerateAccessToken(userID)
		if err != nil {
			e.t.Fatalf("access token: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	if strings.HasPrefix(target, "/api/trips/unshare") {
		e.h.HandleDisable(rec, req)
	} else {
		e.h.HandleShare(rec, req)
	}
	return rec
}

// public reads a share link as anyone may. No answer of it may be kept by a
// proxy: a kept copy would outlive the owner's stopping.
func (e *sharingEnv) public(token string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.h.HandlePublicView(rec, httptest.NewRequest(http.MethodGet, "/shared/"+token, nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		e.t.Errorf("GET /shared/%s (%d): Cache-Control = %q, want no-store", token, rec.Code, got)
	}
	return rec
}

// auditEvents collects the audit log's event names while the test runs.
type auditEvents struct {
	slog.Handler
	mu    sync.Mutex
	names []string
}

func (a *auditEvents) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "audit_event" {
			a.mu.Lock()
			a.names = append(a.names, attr.Value.String())
			a.mu.Unlock()
		}
		return true
	})
	return nil
}

func (a *auditEvents) count(name string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, got := range a.names {
		if got == name {
			n++
		}
	}
	return n
}

func (e *sharingEnv) updatedAt(tripID uuid.UUID) time.Time {
	e.t.Helper()
	var at time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT updated_at FROM trips WHERE id = $1`, tripID).Scan(&at); err != nil {
		e.t.Fatalf("read updated_at: %v", err)
	}
	return at
}

type sharingStatus struct {
	Shared     bool   `json:"shared"`
	ShareToken string `json:"share_token"`
}

func (e *sharingEnv) status(userID, tripID uuid.UUID) sharingStatus {
	e.t.Helper()
	rec := e.as(userID, http.MethodGet, "/api/trips/share?trip_id="+tripID.String(), "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	// The token is the whole of the link's secret.
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		e.t.Errorf("sharing status: Cache-Control = %q, want private, no-store", got)
	}
	var got sharingStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		e.t.Fatalf("decode status %q: %v", rec.Body.String(), err)
	}
	return got
}

// A link is public the moment it exists and stays so until it is taken off:
// both are the owner's to decide, and taking it off must close the address.
func TestSharing_OnlyTheOwnerTurnsItOnAndOff(t *testing.T) {
	e := newSharingEnv(t)
	ctx := context.Background()
	owner, editor, stranger := e.person("owner"), e.person("editor"), e.person("stranger")
	audited := &auditEvents{Handler: slog.Default().Handler()}
	previous := slog.Default()
	slog.SetDefault(slog.New(audited))
	t.Cleanup(func() { slog.SetDefault(previous) })

	tr, err := e.tripSvc.Create(ctx, owner.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	if _, err := e.queries.AddCollaborator(ctx, dbgen.AddCollaboratorParams{
		TripID:      tr.ID,
		Email:       editor.Email,
		Role:        "editor",
		InviteToken: pgtype.Text{String: "sharing-editor-invite", Valid: true},
		InvitedBy:   owner.ID,
	}); err != nil {
		t.Fatalf("invite editor: %v", err)
	}
	if _, err := e.queries.AcceptInvite(ctx, dbgen.AcceptInviteParams{
		InviteToken: pgtype.Text{String: "sharing-editor-invite", Valid: true},
		UserID:      pgtype.UUID{Bytes: editor.ID, Valid: true},
	}); err != nil {
		t.Fatalf("accept editor invite: %v", err)
	}
	if can, err := e.tripSvc.CanEditTrip(ctx, editor.ID, tr.ID); err != nil || !can {
		t.Fatalf("the editor cannot edit the trip (can %v, err %v): the refusals below would prove nothing", can, err)
	}

	body := fmt.Sprintf(`{"trip_id":%q}`, tr.ID)
	others := []struct {
		name string
		id   uuid.UUID
		want int
	}{
		{"editor", editor.ID, http.StatusNotFound},
		{"stranger", stranger.ID, http.StatusNotFound},
		{"nobody", uuid.Nil, http.StatusUnauthorized},
	}
	refused := func(what, method, target, body string) {
		t.Helper()
		for _, other := range others {
			rec := e.as(other.id, method, target, body)
			if rec.Code != other.want {
				t.Errorf("%s by %s: status = %d, want %d (body %q)", what, other.name, rec.Code, other.want, rec.Body.String())
			}
		}
	}
	statusTarget := "/api/trips/share?trip_id=" + tr.ID.String()

	if got := e.status(owner.ID, tr.ID); got != (sharingStatus{}) {
		t.Fatalf("a new trip's status = %+v, want it unshared", got)
	}
	refused("share", http.MethodPost, "/api/trips/share", body)
	if got := e.status(owner.ID, tr.ID); got.Shared {
		t.Fatalf("someone else shared the trip: %+v", got)
	}

	share := func() string {
		t.Helper()
		rec := e.as(owner.ID, http.MethodPost, "/api/trips/share", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("share by owner: status = %d, body %q", rec.Code, rec.Body.String())
		}
		var resp struct {
			ShareToken string `json:"share_token"`
			ShareURL   string `json:"share_url"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode share: %v", err)
		}
		if resp.ShareToken == "" || resp.ShareURL != "http://localhost/shared/"+resp.ShareToken {
			t.Fatalf("share answered %+v", resp)
		}
		return resp.ShareToken
	}
	first := share()
	if rec := e.public(first); rec.Code != http.StatusOK {
		t.Fatalf("the new link: status = %d, body %q", rec.Code, rec.Body.String())
	}
	// Sharing a shared trip changes nothing: not the link, not the trip's
	// version (every member's offline copy hangs on it), not the audit trail.
	shared := e.updatedAt(tr.ID)
	if again := share(); again != first {
		t.Errorf("sharing a shared trip changed its link from %q to %q", first, again)
	}
	if now := e.updatedAt(tr.ID); !now.Equal(shared) {
		t.Errorf("sharing a shared trip moved updated_at from %v to %v", shared, now)
	}
	if n := audited.count("trip.share"); n != 1 {
		t.Errorf("trip.share audited %d times after one link was made, want 1", n)
	}
	if got := e.status(owner.ID, tr.ID); got != (sharingStatus{Shared: true, ShareToken: first}) {
		t.Errorf("status = %+v, want shared with %q", got, first)
	}

	for _, other := range others {
		rec := e.as(other.id, http.MethodGet, statusTarget, "")
		if rec.Code != other.want || strings.Contains(rec.Body.String(), first) {
			t.Errorf("status read by %s: %d %q, want %d and no token", other.name, rec.Code, rec.Body.String(), other.want)
		}
	}
	refused("unshare", http.MethodPost, "/api/trips/unshare", body)
	if rec := e.public(first); rec.Code != http.StatusOK {
		t.Fatalf("someone else closed the link: status = %d", rec.Code)
	}

	if rec := e.as(owner.ID, http.MethodPost, "/api/trips/unshare", body); rec.Code != http.StatusOK {
		t.Fatalf("unshare by owner: status = %d, body %q", rec.Code, rec.Body.String())
	}
	if rec := e.public(first); rec.Code != http.StatusNotFound {
		t.Errorf("the old link after unsharing: status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}
	if got := e.status(owner.ID, tr.ID); got != (sharingStatus{}) {
		t.Errorf("status after unsharing = %+v, want it unshared", got)
	}
	// Stopping twice is not an error, and the second press, finding nothing
	// to stop, changes nothing.
	stopped := e.updatedAt(tr.ID)
	if rec := e.as(owner.ID, http.MethodPost, "/api/trips/unshare", body); rec.Code != http.StatusOK {
		t.Errorf("unshare of an unshared trip: status = %d", rec.Code)
	}
	if now := e.updatedAt(tr.ID); !now.Equal(stopped) {
		t.Errorf("unsharing an unshared trip moved updated_at from %v to %v", stopped, now)
	}
	if n := audited.count("trip.unshare"); n != 1 {
		t.Errorf("trip.unshare audited %d times after one link was taken off, want 1", n)
	}

	second := share()
	if second == first {
		t.Fatal("sharing again reopened the link that was closed")
	}
	if rec := e.public(first); rec.Code != http.StatusNotFound {
		t.Errorf("the old link after sharing again: status = %d, want 404", rec.Code)
	}
	if rec := e.public(second); rec.Code != http.StatusOK {
		t.Errorf("the new link: status = %d", rec.Code)
	}
}

// keyPaths names every field of a decoded JSON value: "trip.title", "itinerary[].items[].type".
func keyPaths(prefix string, v any, into map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, child := range v {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			keyPaths(path, child, into)
		}
	case []any:
		for _, child := range v {
			keyPaths(prefix+"[]", child, into)
		}
	default:
		into[prefix] = true
	}
}

// Anyone with the link reads the whole answer, shown or not, so it holds what
// the shared page reads (lib/sharedTrip.ts) and nothing else about the trip.
func TestSharedView_SendsOnlyWhatThePageReads(t *testing.T) {
	e := newSharingEnv(t)
	ctx := context.Background()
	owner := e.person("owner")

	start := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 2, 14, 0, 0, 0, 0, time.UTC)
	tr, err := e.tripSvc.Create(ctx, owner.ID, "Mexico", "Two weeks", &start, &end)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	// Every column a trip has, so that one sent by mistake shows up below.
	if _, err := e.pool.Exec(ctx, `UPDATE trips SET status = 'active', destination_country = 'MX',
		destination_countries = '{MX,GT}', budget_cents = 500000, currency = 'CAD', notes = 'Only for us',
		cover_image_url = 'https://example.com/cover.jpg', timezone = 'America/Mexico_City'
		WHERE id = $1`, tr.ID); err != nil {
		t.Fatalf("fill in trip: %v", err)
	}
	if _, err := e.queries.CreateBooking(ctx, dbgen.CreateBookingParams{
		UserID:           owner.ID,
		TripID:           pgtype.UUID{Bytes: tr.ID, Valid: true},
		Type:             "hotel",
		Provider:         pgtype.Text{String: "Hotel Catedral", Valid: true},
		ConfirmationCode: pgtype.Text{String: "HTL4471", Valid: true},
		Title:            "Four nights at Hotel Catedral",
		Source:           "manual",
	}); err != nil {
		t.Fatalf("create booking: %v", err)
	}
	cost := int64(42000)
	if _, err := e.tripSvc.CreateItineraryItemWithCost(ctx, tr.ID, 1, 0, "flight", "Flight out", "Morning", &cost, "CAD"); err != nil {
		t.Fatalf("create item: %v", err)
	}
	token, _, err := e.tripSvc.EnableSharing(ctx, owner.ID, tr.ID)
	if err != nil {
		t.Fatalf("enable sharing: %v", err)
	}

	rec := e.public(token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	var decoded any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	found := map[string]bool{}
	keyPaths("", decoded, found)
	var got []string
	for path := range found {
		got = append(got, path)
	}
	sort.Strings(got)
	want := []string{
		"itinerary[].day_number",
		"itinerary[].items[].description",
		"itinerary[].items[].title",
		"itinerary[].items[].type",
		"trip.description",
		"trip.destination_country",
		"trip.end_date",
		"trip.start_date",
		"trip.title",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the public answer's fields:\n got %v\nwant %v\n%s", got, want, rec.Body.String())
	}

	body := rec.Body.String()
	for _, private := range []string{"Catedral", "HTL4471", "500000", "42000", "CAD", "GT", "active", "Only for us", "cover.jpg", "Mexico_City", token, owner.ID.String(), tr.ID.String(), owner.Email} {
		if strings.Contains(body, private) {
			t.Errorf("the public answer holds %q:\n%s", private, body)
		}
	}
}
