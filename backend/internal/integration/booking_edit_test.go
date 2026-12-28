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
	for _, words := range []string{"Bring T2 and towels", "Booking under Ana Ruiz, bring passports (confirmation: T2)"} {
		if _, err := e.env.Pool.Exec(context.Background(), "UPDATE itinerary_items SET description = $2 WHERE trip_id = $1", e.trip, words); err != nil {
			t.Fatal(err)
		}
		e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T3"})
		if got := description(); got != words {
			t.Errorf("the traveler's words became %q", got)
		}
		e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T2"})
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
	// As the import described it before.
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
		{&toquiv1.UpdateBookingRequest{ConfirmationCode: "T3"}, "Booking (confirmation: T3)"},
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

func TestUpdateBooking_ACodeAnotherBookingHas(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	pasteBooking(t, e.env, e.user, e.trip, stay("H1", "Noma", "2027-03-13", "2027-03-15"))
	for range 2 {
		if b := e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "H1"}); b.ConfirmationCode != "H1" {
			t.Errorf("code %q", b.ConfirmationCode)
		}
	}
	e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T1"})
}

func TestUpdateBooking_AnAddressOfTheDetailsAlone(t *testing.T) {
	hotel := `{"type":"hotel","mail_kind":"itinerary","confirmation_code":"H1","provider":"Noma","title":"Noma","start_time":"2027-03-13T15:00","end_time":"2027-03-15T11:00",
		"timezone":"America/Cancun","details":{"hotel_name":"Noma","address":"Calle 5","room_type":"Twin"}}`
	e := newEditedBooking(t, hotel)
	b := e.mustEdit(&toquiv1.UpdateBookingRequest{Clear: []string{"address"}})
	if b.Address != "" || b.GetHotelDetails().Address != "" {
		t.Errorf("not emptied: %v", b)
	}
	aDayLater(t, e.env, e.trip)
	pasteBooking(t, e.env, e.user, e.trip, strings.Replace(hotel, "Twin", "King", 1))
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{}); b.Address != "" || b.GetHotelDetails().Address != "" || b.GetHotelDetails().RoomType != "King" {
		t.Errorf("after a mail: %v", b)
	}
}

func TestUpdateBooking_AnArrivalOnNoKnownClock(t *testing.T) {
	e := newEditedBooking(t, `{"type":"train","mail_kind":"itinerary","confirmation_code":"E1","provider":"Eurostar","title":"London to Paris","start_time":"2027-03-14T10:00",
		"end_time":"2027-03-14T12:20Z","timezone":"Europe/London","details":{"train_number":"9010","departure_station":"London","arrival_station":"Paris"}}`)
	b := e.mustEdit(&toquiv1.UpdateBookingRequest{})
	if b.EndTime == nil || b.LocalEnd != "" {
		t.Errorf("ends %v, on the clock %q", b.EndTime, b.LocalEnd)
	}
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{LocalEnd: "2027-03-14T13:30"}); b.LocalEnd != "2027-03-14T13:30" {
		t.Errorf("the arrival typed is shown as %q", b.LocalEnd)
	}

	e = newEditedBooking(t, `{"type":"train","mail_kind":"itinerary","confirmation_code":"E1","provider":"Eurostar","title":"London to Paris","start_time":"2027-03-14T10:00",
		"end_time":"2027-03-14T12:20Z","timezone":"Europe/London","details":{"train_number":"9010"}}`)
	if b = e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-03-14T16:00"}); b.LocalStart != "2027-03-14T16:00" || b.EndTime != nil {
		t.Errorf("a train later than its unseen end: %v", b)
	}
}

func TestUpdateBooking_ADayWithNoMidnight(t *testing.T) {
	e := newEditedBooking(t, strings.ReplaceAll(tourMail("itinerary", "Reef tour", "Pier 4", "2027-09-04T09:00", "2027-09-04T12:00", "80"), "America/Cancun", "America/Santiago"))
	if b := e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-09-05", LocalEnd: "2027-09-05"}); b.LocalStart != "2027-09-05" || b.LocalEnd != "2027-09-05" {
		t.Errorf("%s to %s", b.LocalStart, b.LocalEnd)
	}
}

func TestUpdateBooking_HowLongItLasts(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	if d := e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-03-14T10:00", LocalEnd: "2027-03-14T13:00"}).GetTourDetails().Duration; d != "3h" {
		t.Errorf("moved by an hour it lasts %q", d)
	}
	if d := e.mustEdit(&toquiv1.UpdateBookingRequest{LocalStart: "2027-03-14T11:00"}).GetTourDetails().Duration; d != "" {
		t.Errorf("cut by an hour it lasts %q", d)
	}
}

func TestIngestBooking_ARenamedBookingIsOnAgain(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	e.mustEdit(&toquiv1.UpdateBookingRequest{Title: "Snorkelling"})
	paste := func(kind, title, from, to string) string {
		t.Helper()
		aDayLater(t, e.env, e.trip)
		pasteBooking(t, e.env, e.user, e.trip, tourMail(kind, title, "Pier 4", from, to, "80"))
		return e.mustEdit(&toquiv1.UpdateBookingRequest{}).Title
	}
	if got := paste("cancellation", "Cancelled: Reef tour", "2027-03-14T09:00", ""); got != "Cancelled: Snorkelling" {
		t.Errorf("cancelled: %q", got)
	}
	if got := paste("itinerary", "Reef tour", "2027-03-14T09:00", "2027-03-14T12:00"); got != "Cancelled: Snorkelling" {
		t.Errorf("the first confirmation again: %q", got)
	}
	if got := paste("itinerary", "Reef tour", "2027-03-14T15:00", "2027-03-14T18:00"); got != "Snorkelling" {
		t.Errorf("booked anew: %q", got)
	}
}

func TestIngestBooking_ACodeAMailBringsReachesThePlan(t *testing.T) {
	coded := tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80")
	e := newEditedBooking(t, strings.Replace(coded, `"T1"`, `""`, 1))
	description := func(want string) {
		t.Helper()
		var got string
		if err := e.env.Pool.QueryRow(context.Background(), "SELECT description FROM itinerary_items WHERE trip_id = $1", e.trip).Scan(&got); err != nil || got != want {
			t.Errorf("described as %q (%v), want %q", got, err, want)
		}
	}
	description("Booking: Blue Boats")
	aDayLater(t, e.env, e.trip)
	pasteBooking(t, e.env, e.user, e.trip, coded)
	description("Booking: Blue Boats (confirmation: T1)")
	e.mustEdit(&toquiv1.UpdateBookingRequest{ConfirmationCode: "T2"})
	description("Booking: Blue Boats (confirmation: T2)")
}

func TestUpdateBooking_TimesInTheZoneGivenWithThem(t *testing.T) {
	e := newEditedBooking(t, tourMail("itinerary", "Reef tour", "Pier 4", "2027-03-14T09:00", "2027-03-14T12:00", "80"))
	b := e.mustEdit(&toquiv1.UpdateBookingRequest{Timezone: "America/New_York", LocalStart: "2027-03-20T10:30", LocalEnd: "2027-03-20T12:00"})
	if b.LocalStart != "2027-03-20T10:30" || b.LocalEnd != "2027-03-20T12:00" {
		t.Errorf("%s to %s", b.LocalStart, b.LocalEnd)
	}
}
