//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
)

const cardLine = "Paid with the card ending 0000"

// bookWithMail books for someone, with a price and the mail it came from.
func (e *accessEnv) bookWithMail(userID uuid.UUID, code string) uuid.UUID {
	e.t.Helper()
	b := e.book(userID, code)
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE bookings SET raw_source = $2, price_cents = 10000, currency = 'EUR' WHERE id = $1`, b.ID, cardLine+" "+code); err != nil {
		e.t.Fatalf("add the mail: %v", err)
	}
	return b.ID
}

func (e *accessEnv) bookings(h *handlers.BookingHandler, userID uuid.UUID) []*toquiv1.Booking {
	e.t.Helper()
	res, err := h.ListBookings(auth.ContextWithUserID(context.Background(), userID),
		connect.NewRequest(&toquiv1.ListBookingsRequest{TripId: e.trip.ID.String()}))
	if err != nil {
		e.t.Fatalf("list bookings: %v", err)
	}
	return res.Msg.Bookings
}

func codes(bookings []*toquiv1.Booking) []string {
	out := make([]string, len(bookings))
	for i, b := range bookings {
		out[i] = b.ConfirmationCode
	}
	slices.Sort(out)
	return out
}

func TestMemberBookings_EveryoneOnTheTripSeesThemAll(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewBookingHandler(booking.NewService(e.pool, nil), e.queries)
	all := []string{"EDITOR1", "OWNER1", "VIEWER1"}
	mine := map[uuid.UUID]string{e.owner.ID: "OWNER1", e.editor.ID: "EDITOR1", e.viewer.ID: "VIEWER1"}
	for userID, code := range mine {
		e.bookWithMail(userID, code)
	}
	// One with no currency counts as dollars, beside those that say so.
	if _, err := e.pool.Exec(context.Background(), `UPDATE bookings SET currency = CASE WHEN confirmation_code = 'OWNER1' THEN NULL ELSE 'USD' END`); err != nil {
		t.Fatalf("set currencies: %v", err)
	}
	// Neither of these is on the trip, whatever a row of theirs says.
	e.bookWithMail(e.stranger.ID, "STRANGER1")
	e.bookWithMail(e.invited.ID, "INVITED1")

	for userID, own := range mine {
		got := e.bookings(h, userID)
		if !slices.Equal(codes(got), all) {
			t.Errorf("%s sees %v, want %v", own, codes(got), all)
		}
		for _, b := range got {
			if isOwn := b.ConfirmationCode == own; b.AddedByOther == isOwn || (b.RawSource != "") != isOwn {
				t.Errorf("%s reading %s: added_by_other %v, mail %q", own, b.ConfirmationCode, b.AddedByOther, b.RawSource)
			}
			if b.PriceCents != 10000 {
				t.Errorf("%s reading %s: price %d", own, b.ConfirmationCode, b.PriceCents)
			}
		}
		cost, err := h.GetTripCostSummary(auth.ContextWithUserID(context.Background(), userID),
			connect.NewRequest(&toquiv1.GetTripCostSummaryRequest{TripId: e.trip.ID.String()}))
		if err != nil {
			t.Fatalf("cost summary: %v", err)
		}
		if len(cost.Msg.Totals) != 1 || cost.Msg.Totals[0].TotalCents != 30000 || cost.Msg.BookingCount != 3 {
			t.Errorf("%s: cost %v over %d bookings, want 30000 over 3", own, cost.Msg.Totals, cost.Msg.BookingCount)
		}
	}

	e.remove(e.editor)
	for who, userID := range map[string]uuid.UUID{"a stranger": e.stranger.ID, "an invitee": e.invited.ID, "someone taken off": e.editor.ID} {
		if got := e.bookings(h, userID); len(got) != 0 {
			t.Errorf("%s sees %v, want nothing", who, codes(got))
		}
		cost, err := h.GetTripCostSummary(auth.ContextWithUserID(context.Background(), userID),
			connect.NewRequest(&toquiv1.GetTripCostSummaryRequest{TripId: e.trip.ID.String()}))
		if err != nil || cost.Msg.BookingCount != 0 {
			t.Errorf("%s: cost over %d bookings, err %v; want none", who, cost.Msg.GetBookingCount(), err)
		}
	}
	if got := codes(e.bookings(h, e.owner.ID)); !slices.Equal(got, []string{"OWNER1", "VIEWER1"}) {
		t.Errorf("once the editor is off the trip the owner sees %v", got)
	}
}

func TestMemberBookings_ReadingIsNotChanging(t *testing.T) {
	e := newAccessEnv(t)
	h := handlers.NewBookingHandler(booking.NewService(e.pool, nil), e.queries)
	id := e.bookWithMail(e.editor.ID, "EDITOR1")
	ctx := auth.ContextWithUserID(context.Background(), e.owner.ID)

	_, err := h.UpdateBooking(ctx, connect.NewRequest(&toquiv1.UpdateBookingRequest{Id: id.String(), Title: "Mine now"}))
	wantDenied(t, "the owner editing an editor's booking", err, connect.CodeNotFound)
	if _, err := h.DeleteBooking(ctx, connect.NewRequest(&toquiv1.DeleteBookingRequest{Id: id.String()})); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM bookings WHERE id = $1 AND title = 'Stay EDITOR1'`, id); n != 1 {
		t.Error("the owner changed or deleted an editor's booking")
	}
}

func TestMemberBookings_OfflineCopy(t *testing.T) {
	e := newAccessEnv(t)
	e.bookWithMail(e.owner.ID, "OWNER1")
	e.bookWithMail(e.viewer.ID, "VIEWER1")
	h := handlers.NewBundleHandler(e.tripSvc, booking.NewService(e.pool, nil), e.authSvc, nil, nil, e.pool, nil).HandleBundle
	rec := e.rest(h, e.viewer.ID, http.MethodGet, "/api/trips/"+e.trip.ID.String()+"/bundle", "")
	var got struct {
		Bookings []struct {
			ConfirmationCode string `json:"confirmation_code"`
			AddedByOther     bool   `json:"added_by_other"`
		} `json:"bookings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("status %d: %v", rec.Code, err)
	}
	if len(got.Bookings) != 2 {
		t.Fatalf("%d bookings, want 2", len(got.Bookings))
	}
	for _, b := range got.Bookings {
		if b.AddedByOther != (b.ConfirmationCode == "OWNER1") {
			t.Errorf("%s: added_by_other %v", b.ConfirmationCode, b.AddedByOther)
		}
	}
	if strings.Contains(rec.Body.String(), cardLine) {
		t.Error("the offline copy carries a mail")
	}
}

func TestMemberBookings_Chat(t *testing.T) {
	e := newAccessEnv(t)
	e.bookWithMail(e.owner.ID, "OWNER1")
	e.bookWithMail(e.editor.ID, "EDITOR1")
	provider := &recordingAIProvider{turns: [][]ai.Event{textTurn("You stay at one hotel each.")}}
	if _, err := e.send(e.chatClient(provider), e.editor.ID, &toquiv1.SendMessageRequest{
		TripId: e.trip.ID.String(), Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING, Content: "Where are we staying?",
	}); err != nil {
		t.Fatalf("send: %v", err)
	}
	prompt := provider.prompts[0]
	const other = "another traveler's booking"
	for _, line := range strings.Split(prompt, "\n") {
		switch {
		case strings.Contains(line, "Confirmation: OWNER1") && !strings.Contains(line, other):
			t.Errorf("the owner's booking is not marked as another's: %q", line)
		case strings.Contains(line, "Confirmation: EDITOR1") && strings.Contains(line, other):
			t.Errorf("the editor's own booking is marked as another's: %q", line)
		}
	}
	mine, theirs := strings.Index(prompt, "Confirmation: EDITOR1"), strings.Index(prompt, "Confirmation: OWNER1")
	if mine < 0 || theirs < mine {
		t.Errorf("own booking at %d, the owner's at %d: want both, own first", mine, theirs)
	}
	if !strings.Contains(prompt, cardLine+" EDITOR1") || strings.Contains(prompt, cardLine+" OWNER1") {
		t.Error("the prompt should quote the editor's own mail and not the owner's")
	}
}
