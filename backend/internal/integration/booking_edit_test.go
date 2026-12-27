//go:build integration

package integration

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type editedBooking struct {
	*testing.T
	env        *TestEnv
	user, trip uuid.UUID
	id         string
}

func newEditedBooking(t *testing.T, mail string) editedBooking {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	e := editedBooking{t, env, user, newTrip(t, env, user), ""}
	e.id = pasteBooking(t, env, user, e.trip, mail).Booking.Id
	return e
}

func (e editedBooking) edit(req *toquiv1.UpdateBookingRequest) (*toquiv1.Booking, error) {
	e.Helper()
	req.Id = e.id
	resp, err := bookingHandler(e.env, "").UpdateBooking(auth.ContextWithUserID(context.Background(), e.user), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.Booking, nil
}

func (e editedBooking) mustEdit(req *toquiv1.UpdateBookingRequest) *toquiv1.Booking {
	e.Helper()
	b, err := e.edit(req)
	if err != nil {
		e.Fatalf("UpdateBooking(%v): %v", req, err)
	}
	return b
}

func tourMail(kind, title, address, from, to, price string) string {
	return fmt.Sprintf(`{"type":"tour","mail_kind":%q,"confirmation_code":"T1","provider":"Blue Boats","title":%q,"address":%q,
		"start_time":%q,"end_time":%q,"timezone":"America/Cancun","price":%s,"currency":"USD","price_is":"total",
		"details":{"tour_name":"Reef","date":"2027-03-14","start_time":"09:00","duration":"3h","meeting_point":"Pier 4"}}`,
		kind, title, address, from, to, price)
}

func TestUpdateBooking_TimesAreThoseOfThePlace(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	b := e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-03-15T10:30", LocalEnd: "2027-03-15T14:00"})
	if b.LocalStart != "2027-03-15T10:30" || b.LocalEnd != "2027-03-15T14:00" || b.StartTime.AsTime().Format("02T15:04") != "15T15:30" || !b.ClosedToMails {
		t.Errorf("edited: %v", b)
	}
	if d := b.GetTourDetails(); d.Date != "2027-03-15" || d.StartTime != "10:30" || d.Duration != "" || d.MeetingPoint != "Pier 4" {
		t.Errorf("details: %v", d)
	}
	wantPlanLines(t, e.env, e.trip, "Reef tour | 0 | 2027-03-15 | 1 | 03-15 15:30 | 03-15 19:00 | America/Cancun")

	pasteBooking(t, e.env, e.user, e.trip, tourMail("notice", "Reef tour", "", "2027-03-16T08:00", "2027-03-16T11:00", "80"))
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{}); b.LocalStart != "2027-03-15T10:30" {
		t.Errorf("a mail moved a start a person set, to %s", b.LocalStart)
	}

	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-03-15", Clear: []string{"end_time"}}); b.LocalStart != "2027-03-15" || b.LocalEnd != "" || b.EndTime != nil {
		t.Errorf("a day with no hours: %v", b)
	}
}

func TestUpdateBooking_LaterMailsLeaveWhatWasCorrected(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	b := e.mustEdit(&toquiv1.UpdateBookingRequest{Title: "Snorkelling", Address: "Pier 9", PriceCents: 6000, LocalStart: "2027-03-14T09:00", LocalEnd: "2027-03-14T12:00"})
	if b.ClosedToMails {
		t.Error("times sent back as they were closed the booking")
	}
	aDayLater(t, e.env, e.trip)
	moved := tourMail("itinerary", "Reef tour", "Pier 5", "2027-03-15T13:00", "2027-03-15T16:00", "95")
	if got := pasteBooking(t, e.env, e.user, e.trip, moved); !got.WasUpdated || got.Booking.Id != e.id {
		t.Fatalf("the change of time did not reach the booking: %v", got)
	}
	b = e.mustEdit(&toquiv1.UpdateBookingRequest{})
	if b.Title != "Snorkelling" || b.Address != "Pier 9" || b.PriceCents != 6000 || b.LocalStart != "2027-03-15T13:00" {
		t.Errorf("after the mail: %v", b)
	}

	b = e.mustEdit(&toquiv1.UpdateBookingRequest{Clear: []string{"price", "address"}})
	if b.PriceCents != 0 || b.Address != "" {
		t.Errorf("emptied: %v", b)
	}
	aDayLater(t, e.env, e.trip)
	pasteBooking(t, e.env, e.user, e.trip, moved)
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{}); b.PriceCents != 0 || b.Address != "" {
		t.Errorf("a mail filled what was emptied: %v", b)
	}

	aDayLater(t, e.env, e.trip)
	pasteBooking(t, e.env, e.user, e.trip, tourMail("cancellation", "Cancelled: Reef tour", "", "2027-03-15T13:00", "", "0"))
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{}); b.Title != "Cancelled: Snorkelling" {
		t.Errorf("cancelled: %q", b.Title)
	}
}

func TestUpdateBooking_ACorrectedCodeReachesThePlan(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	description := func() (s string) {
		t.Helper()
		if err := e.env.Pool.QueryRow(context.Background(), "SELECT description FROM itinerary_items WHERE trip_id = $1", e.trip).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T2"})
	if got := description(); got != "Booking: Blue Boats (confirmation: T2)" {
		t.Errorf("described as %q", got)
	}
	if _, err := e.env.Pool.Exec(context.Background(), "UPDATE itinerary_items SET description = 'Bring T2 and towels' WHERE trip_id = $1", e.trip); err != nil {
		t.Fatal(err)
	}
	e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T3"})
	if got := description(); got != "Bring T2 and towels" {
		t.Errorf("the traveler's words became %q", got)
	}
}

func TestUpdateBooking_ANewNameReachesThePlan(t *testing.T) {
	ctx := context.Background()
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	title := func() (s string) {
		t.Helper()
		if err := e.env.Pool.QueryRow(ctx, "SELECT title FROM itinerary_items WHERE trip_id = $1", e.trip).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	e.mustEdit(&toquiv1.UpdateBookingRequest{Title: "Snorkelling"})
	if got := title(); got != "Snorkelling" {
		t.Errorf("titled %q", got)
	}
	if _, err := e.env.Pool.Exec(ctx, "UPDATE itinerary_items SET title = 'Fish!' WHERE trip_id = $1", e.trip); err != nil {
		t.Fatal(err)
	}
	e.mustEdit(&toquiv1.UpdateBookingRequest{Title: "Reef"})
	if got := title(); got != "Fish!" {
		t.Errorf("the traveler's title became %q", got)
	}
}

func TestUpdateBooking_ACodeAloneOnThePlan(t *testing.T) {
	ctx := context.Background()
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	// As the import described it until 2026-12-27.
	for _, q := range []string{
		"UPDATE bookings SET provider = NULL WHERE trip_id = $1",
		"UPDATE itinerary_items SET description = 'Booking:  (confirmation: ' || (SELECT confirmation_code FROM bookings WHERE trip_id = $1) || ')' WHERE trip_id = $1",
	} {
		if _, err := e.env.Pool.Exec(ctx, q, e.trip); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		edit *toquiv1.UpdateBookingRequest
		want string
	}{
		{&toquiv1.UpdateBookingRequest{ConfirmationCode: "T2"}, "Booking (confirmation: T2)"},
		{&toquiv1.UpdateBookingRequest{Clear: []string{"confirmation_code"}}, ""},
	} {
		e.mustEdit(step.edit)
		var got string
		if err := e.env.Pool.QueryRow(ctx, "SELECT COALESCE(description, '') FROM itinerary_items WHERE trip_id = $1", e.trip).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != step.want {
			t.Errorf("described as %q, want %q", got, step.want)
		}
	}
}

func TestUpdateBooking_Refused(t *testing.T) {
	tour := tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80")
	flight := flightMail("PNR1", "Flights", readLegs(thereAndBack), true)
	for name, tc := range map[string]struct {
		mail string
		req  *toquiv1.UpdateBookingRequest
		want string
	}{
		"ends first":          {tour, &toquiv1.UpdateBookingRequest{LocalEnd: "2027-03-14T08:00"}, "end before"},
		"starts after it":     {tour, &toquiv1.UpdateBookingRequest{LocalStart: "2027-03-14T13:00"}, "end before"},
		"ends the day before": {tour, &toquiv1.UpdateBookingRequest{LocalEnd: "2027-03-13"}, "end before"},
		"no time":             {tour, &toquiv1.UpdateBookingRequest{LocalStart: "tomorrow"}, "YYYY"},
		"a flight":            {flight, &toquiv1.UpdateBookingRequest{LocalStart: "2027-03-14T13:00"}, "flights"},
		"a flight's end":      {flight, &toquiv1.UpdateBookingRequest{Clear: []string{"end_time"}}, "flights"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEditedBooking(t, tc.mail)
			before := planLines(t, e.env, e.trip)
			_, err := e.edit(tc.req)
			if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it refused for %q", err, tc.want)
			}
			if after := planLines(t, e.env, e.trip); !slices.Equal(before, after) {
				t.Errorf("plan %q became %q", before, after)
			}
		})
	}
	e := newEditedBooking(t, tour)
	if b := e.mustEdit(&toquiv1.UpdateBookingRequest{LocalEnd: "2027-03-14"}); b.LocalEnd != "2027-03-14" {
		t.Errorf("an end with no hour on the day it starts: %v", b)
	}
}
