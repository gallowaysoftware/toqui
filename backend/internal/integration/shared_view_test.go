//go:build integration

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// A share link is passed around, and whoever reads a confirmation code can
// change or cancel the booking: the public view must name none of the trip's,
// whoever added the booking and wherever the code was written.
func TestSharedView_NamesNoConfirmationCode(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	person := func(name string) dbgen.User {
		t.Helper()
		u, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
			GoogleID: pgtype.Text{String: "shared-" + name, Valid: true},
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
	tr, err := tripSvc.Create(ctx, owner.ID, "Mexico (OWNR77)", "Ask the desk about OWNR77", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	token, err := tripSvc.EnableSharing(ctx, owner.ID, tr.ID)
	if err != nil {
		t.Fatalf("enable sharing: %v", err)
	}

	book := func(userID uuid.UUID, code string) {
		t.Helper()
		if _, err := queries.CreateBooking(ctx, dbgen.CreateBookingParams{
			UserID:           userID,
			TripID:           pgtype.UUID{Bytes: tr.ID, Valid: true},
			Type:             "flight",
			Provider:         pgtype.Text{String: "Air Canada, ref " + code, Valid: true},
			ConfirmationCode: pgtype.Text{String: code, Valid: true},
			Title:            "Flight out, ref " + code,
			Source:           "manual",
		}); err != nil {
			t.Fatalf("create booking %s: %v", code, err)
		}
	}
	book(owner.ID, "OWNR77")
	// A member's booking: the handler lists only the owner's, and this code must go all the same.
	book(editor.ID, "EDTR88")

	plan := func(day int32, title, description string) {
		t.Helper()
		if _, err := queries.CreateItineraryItem(ctx, dbgen.CreateItineraryItemParams{
			TripID:      tr.ID,
			DayNumber:   pgtype.Int4{Int32: day, Valid: true},
			OrderInDay:  pgtype.Int4{Int32: 0, Valid: true},
			Type:        pgtype.Text{String: "flight", Valid: true},
			Title:       pgtype.Text{String: title, Valid: true},
			Description: pgtype.Text{String: description, Valid: true},
		}); err != nil {
			t.Fatalf("create item %q: %v", title, err)
		}
	}
	plan(1, "Flight out", "Booking: Air Canada (confirmation: OWNR77)")
	plan(1, "Check in with edtr88", "Show EDTR88 at the desk")
	// Its booking is gone, so its code is no longer known; the note's shape is all there is to go on.
	plan(2, "Old hotel", "Booking: Hyatt (confirmation: GONE99)")
	// A stored code can hold brackets of its own; the note must not end at the first.
	plan(2, "Two airlines", "Booking: Expedia (confirmation: AAA111 (Air Canada) / BBB222 (WestJet))")
	plan(3, "Pick up the car", "Quote own-r77 at the counter")

	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-sharedview-32chr!")
	h := handlers.NewSharedHandler(tripSvc, authSvc, "http://localhost").
		WithBookingService(booking.NewService(env.Pool, nil))

	rec := httptest.NewRecorder()
	h.HandlePublicView(rec, httptest.NewRequest(http.MethodGet, "/shared/"+token, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	for _, code := range []string{"OWNR77", "EDTR88", "GONE99", "AAA111", "BBB222", "OWN-R77"} {
		if strings.Contains(strings.ToUpper(body), code) {
			t.Errorf("the public view names %s:\n%s", code, body)
		}
	}
	for _, kept := range []string{`"Booking: Air Canada"`, `"Booking: Hyatt"`, `"Booking: Expedia"`, `"Flight out"`, `"Old hotel"`, "at the desk", "at the counter"} {
		if !strings.Contains(body, kept) {
			t.Errorf("the public view lost %s:\n%s", kept, body)
		}
	}
}
