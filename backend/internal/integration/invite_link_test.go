//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// A server with no email service cannot deliver an invitation, so the inviter
// must be handed the link: nobody else will ever see it.
func TestInvite_WithNoEmailServiceReturnsTheLink(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	owner, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "invite-owner", Valid: true},
		Email:    "owner@example.com",
		Name:     pgtype.Text{String: "Owner", Valid: true},
	})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	tr, err := trip.NewService(env.Pool).Create(ctx, owner.ID, "Lisbon", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}

	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-invites-32-chars!!")
	token, err := authSvc.GenerateAccessToken(owner.ID)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	h := handlers.NewCollaborateHandler(authSvc, env.Pool, nil, "https://app.example.test")

	req := httptest.NewRequest(http.MethodPost, "/api/trips/"+tr.ID.String()+"/invite",
		strings.NewReader(`{"email":"Guest@Example.com","role":"viewer"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.HandleInvite(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	var resp struct {
		Email     string `json:"email"`
		EmailSent bool   `json:"email_sent"`
		AcceptURL string `json:"accept_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Email != "guest@example.com" {
		t.Errorf("email = %q, want it lowercased", resp.Email)
	}
	if resp.EmailSent {
		t.Error("email_sent = true with no email service")
	}
	const prefix = "https://app.example.test/trips/invite?token="
	if !strings.HasPrefix(resp.AcceptURL, prefix) || len(resp.AcceptURL) == len(prefix) {
		t.Errorf("accept_url = %q, want the invite link", resp.AcceptURL)
	}

	guest, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "invite-guest", Valid: true},
		Email:    "guest@example.com",
		Name:     pgtype.Text{String: "Guest", Valid: true},
	})
	if err != nil {
		t.Fatalf("create guest: %v", err)
	}
	guestToken, err := authSvc.GenerateAccessToken(guest.ID)
	if err != nil {
		t.Fatalf("guest token: %v", err)
	}
	accept := httptest.NewRequest(http.MethodPost, "/api/trips/accept-invite",
		strings.NewReader(`{"token":"`+strings.TrimPrefix(resp.AcceptURL, prefix)+`"}`))
	accept.Header.Set("Authorization", "Bearer "+guestToken)
	accepted := httptest.NewRecorder()
	h.HandleAcceptInvite(accepted, accept)
	if accepted.Code != http.StatusOK {
		t.Fatalf("accepting with the returned link: status %d, body %q", accepted.Code, accepted.Body.String())
	}
	// The app's accept screen reads these two to offer the trip.
	var joined struct {
		TripID string `json:"trip_id"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal(accepted.Body.Bytes(), &joined); err != nil {
		t.Fatalf("decode accept: %v", err)
	}
	if joined.TripID != tr.ID.String() || joined.Title != tr.Title {
		t.Errorf("accept answered trip %q %q, want %q %q", joined.TripID, joined.Title, tr.ID, tr.Title)
	}
}
