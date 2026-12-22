//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// The app keeps the bundle on the device for offline use and shows its
// bookings only to the person it was fetched for, which holds only if the
// bundle carries that person's bookings alone and no cache can replay one
// person's answer to another.
func TestBundle_CarriesOnlyTheAskersBookingsAndIsNotStored(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	person := func(name string) dbgen.User {
		t.Helper()
		u, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
			GoogleID: pgtype.Text{String: "bundle-" + name, Valid: true},
			Email:    name + "@example.com",
			Name:     pgtype.Text{String: name, Valid: true},
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	owner, editor := person("owner"), person("editor")

	tripSvc := trip.NewService(env.Pool)
	tr, err := tripSvc.Create(ctx, owner.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	if _, err := queries.AddCollaborator(ctx, dbgen.AddCollaboratorParams{
		TripID:      tr.ID,
		Email:       "editor@example.com",
		Role:        "editor",
		InviteToken: pgtype.Text{String: "bundle-editor-token", Valid: true},
		InvitedBy:   owner.ID,
	}); err != nil {
		t.Fatalf("invite editor: %v", err)
	}
	if _, err := queries.AcceptInvite(ctx, dbgen.AcceptInviteParams{
		InviteToken: pgtype.Text{String: "bundle-editor-token", Valid: true},
		UserID:      pgtype.UUID{Bytes: editor.ID, Valid: true},
	}); err != nil {
		t.Fatalf("accept invite: %v", err)
	}

	book := func(userID uuid.UUID, code string) {
		t.Helper()
		if _, err := queries.CreateBooking(ctx, dbgen.CreateBookingParams{
			UserID:           userID,
			TripID:           pgtype.UUID{Bytes: tr.ID, Valid: true},
			Type:             "hotel",
			ConfirmationCode: pgtype.Text{String: code, Valid: true},
			Title:            "Stay " + code,
			Source:           "manual",
		}); err != nil {
			t.Fatalf("create booking %s: %v", code, err)
		}
	}
	book(owner.ID, "OWNER-1")
	book(editor.ID, "EDITOR-1")

	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-bundles-32-chars!!")
	h := handlers.NewBundleHandler(tripSvc, booking.NewService(env.Pool, nil), authSvc, nil, nil, env.Pool, nil)

	codesFor := func(userID uuid.UUID) []string {
		t.Helper()
		token, err := authSvc.GenerateAccessToken(userID)
		if err != nil {
			t.Fatalf("access token: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/trips/"+tr.ID.String()+"/bundle", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.HandleBundle(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("Cache-Control = %q, want %q", got, "private, no-store")
		}
		var resp struct {
			Bookings []struct {
				Type             string `json:"type"`
				ConfirmationCode string `json:"confirmation_code"`
			} `json:"bookings"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		codes := make([]string, 0, len(resp.Bookings))
		for _, b := range resp.Bookings {
			if b.Type != "hotel" {
				t.Errorf("type = %q, want the stored word", b.Type)
			}
			codes = append(codes, b.ConfirmationCode)
		}
		return codes
	}

	if got := codesFor(owner.ID); len(got) != 1 || got[0] != "OWNER-1" {
		t.Errorf("owner's bundle has codes %v, want only OWNER-1", got)
	}
	if got := codesFor(editor.ID); len(got) != 1 || got[0] != "EDITOR-1" {
		t.Errorf("editor's bundle has codes %v, want only EDITOR-1", got)
	}
}
