//go:build integration

package integration

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
)

type sharedTrip struct {
	*testing.T
	env      *TestEnv
	id       uuid.UUID
	ann, ben uuid.UUID
}

func newSharedTrip(t *testing.T) *sharedTrip {
	env := NewTestEnv(t)
	env.CleanDB(t)
	q := dbgen.New(env.Pool)
	ann, ben := datesTestUser(t, q, "ann"), datesTestUser(t, q, "ben")
	id := newTrip(t, env, ann.ID)
	addEditor(t, q, id, ann, ben)
	return &sharedTrip{t, env, id, ann.ID, ben.ID}
}

func (s *sharedTrip) reads(userID uuid.UUID) []*toquiv1.Booking {
	s.Helper()
	res, err := bookingHandler(s.env, "").ListBookings(auth.ContextWithUserID(context.Background(), userID),
		connect.NewRequest(&toquiv1.ListBookingsRequest{TripId: s.id.String()}))
	if err != nil {
		s.Fatalf("list bookings: %v", err)
	}
	return res.Msg.Bookings
}

// one is the only booking someone reads, theirs or not.
func (s *sharedTrip) one(who string, userID uuid.UUID, own bool) *toquiv1.Booking {
	s.Helper()
	got := s.reads(userID)
	if len(got) != 1 || got[0].AddedByOther == own {
		s.Fatalf("%s reads %v; want one booking, their own: %v", who, got, own)
	}
	return got[0]
}

func (s *sharedTrip) removeBen() {
	s.Helper()
	svc := booking.NewService(s.env.Pool, nil)
	if err := svc.ChangeMembers(context.Background(), s.id, func(ctx context.Context, q *dbgen.Queries) ([]pgtype.UUID, error) {
		_, err := s.env.Pool.Exec(ctx, `DELETE FROM trip_collaborators WHERE trip_id = $1 AND user_id = $2`, s.id, s.ben)
		return []pgtype.UUID{{Bytes: s.ben, Valid: true}}, err
	}); err != nil {
		s.Fatalf("remove: %v", err)
	}
}

const (
	outItem  = outbound + " | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto"
	homeItem = homeward + " | 1 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun"
)

func TestSharedReservation_ImportedByTwoIsThereOnce(t *testing.T) {
	s := newSharedTrip(t)
	priced := strings.Replace(roundTrip(outbound, "2027-03-13", "2027-03-20"), "{", `{"price_cents":50000,"currency":"CAD",`, 1)
	pasteBooking(t, s.env, s.ann, s.id, priced)
	pasteBooking(t, s.env, s.ben, s.id, priced)
	s.one("Ann", s.ann, true)
	s.one("Ben", s.ben, true)
	wantPlanLines(t, s.env, s.id, homeItem, outItem)

	for _, userID := range []uuid.UUID{s.ann, s.ben} {
		ctx := auth.ContextWithUserID(context.Background(), userID)
		cost, err := bookingHandler(s.env, "").GetTripCostSummary(ctx, connect.NewRequest(&toquiv1.GetTripCostSummaryRequest{TripId: s.id.String()}))
		if err != nil || cost.Msg.BookingCount != 1 || cost.Msg.Totals[0].TotalCents != 50000 {
			t.Errorf("cost %v, err %v", cost.Msg, err)
		}
		tr, err := dbgen.New(s.env.Pool).GetTripByIDOrCollaborator(context.Background(), dbgen.GetTripByIDOrCollaboratorParams{ID: s.id, UserID: userID})
		if err != nil {
			t.Fatal(err)
		}
		items, err := dbgen.New(s.env.Pool).ListItineraryItemsByTrip(context.Background(), s.id)
		if err != nil {
			t.Fatal(err)
		}
		bookings, err := booking.ForMember(context.Background(), dbgen.New(s.env.Pool), userID, s.id)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(handlers.GenerateICS(&tr, items, bookings, today), "BEGIN:VEVENT"); n != 2 {
			t.Errorf("%d events on the calendar, want the two flights", n)
		}
	}
}

func TestSharedReservation_OnesCopyStaysWhenTheOtherGoes(t *testing.T) {
	mail := roundTrip(outbound, "2027-03-13", "2027-03-20")
	t.Run("deleted", func(t *testing.T) {
		s := newSharedTrip(t)
		pasteBooking(t, s.env, s.ann, s.id, mail)
		pasteBooking(t, s.env, s.ben, s.id, mail)
		deleteBooking(t, s.env, s.ann, s.one("Ann", s.ann, true).Id)
		s.one("Ann", s.ann, false)
		wantPlanLines(t, s.env, s.id, homeItem, outItem)
		wantTripDates(t, s.env, s.id, "2027-03-13", "2027-03-20")
		deleteBooking(t, s.env, s.ben, s.one("Ben", s.ben, true).Id)
		if got := s.reads(s.ann); len(got) != 0 {
			t.Errorf("with both deleted Ann reads %v", got)
		}
		wantPlanLines(t, s.env, s.id)
	})
	t.Run("the copy deleted", func(t *testing.T) {
		s := newSharedTrip(t)
		pasteBooking(t, s.env, s.ann, s.id, mail)
		pasteBooking(t, s.env, s.ben, s.id, mail)
		deleteBooking(t, s.env, s.ben, s.one("Ben", s.ben, true).Id)
		s.one("Ann", s.ann, true)
		wantPlanLines(t, s.env, s.id, homeItem, outItem)
	})
	t.Run("off the trip", func(t *testing.T) {
		s := newSharedTrip(t)
		pasteBooking(t, s.env, s.ben, s.id, mail)
		pasteBooking(t, s.env, s.ann, s.id, mail)
		s.one("Ann", s.ann, true)
		s.removeBen()
		s.one("Ann", s.ann, true)
		wantPlanLines(t, s.env, s.id, homeItem, outItem)
		wantTripDates(t, s.env, s.id, "2027-03-13", "2027-03-20")
	})
}

// A change that one of them forwards is the reservation's: the other's older
// copy is not shown beside it, to anyone, and does not hold the trip's dates.
func TestSharedReservation_AChangeOnlyOneForwards(t *testing.T) {
	mail := issued(roundTrip(outbound, "2027-03-13", "2027-03-20"), "2026-11-01T09:00:00Z")
	change := issued(roundTrip(outbound, "2027-03-13", "2027-03-22"), "2026-12-01T09:00:00Z")
	movedItem := homeward + " | 1 | 2027-03-22 | 10 | 03-22 17:00 | - | America/Cancun"
	for name, byBen := range map[string]bool{"by who added it second": true, "by who added it first": false} {
		t.Run(name, func(t *testing.T) {
			s := newSharedTrip(t)
			pasteBooking(t, s.env, s.ann, s.id, mail)
			pasteBooking(t, s.env, s.ben, s.id, mail)
			if _, err := s.env.Pool.Exec(context.Background(), `UPDATE itinerary_items SET title = 'Fly out!' WHERE title = $1`, outbound); err != nil {
				t.Fatal(err)
			}
			who, other := s.ann, s.ben
			if byBen {
				who, other = s.ben, s.ann
			}
			pasteBooking(t, s.env, who, s.id, change)
			s.one("who forwarded it", who, true)
			s.one("the other", other, false)
			wantPlanLines(t, s.env, s.id, movedItem, strings.Replace(outItem, outbound, "Fly out!", 1))
			wantTripDates(t, s.env, s.id, "2027-03-13", "2027-03-22")

			pasteBooking(t, s.env, other, s.id, change)
			s.one("the other, up to date again", other, true)
			wantPlanLines(t, s.env, s.id, movedItem, strings.Replace(outItem, outbound, "Fly out!", 1))
		})
	}
}

func TestSharedReservation_EditedApartBothAreShown(t *testing.T) {
	s := newSharedTrip(t)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	pasteBooking(t, s.env, s.ann, s.id, room)
	pasteBooking(t, s.env, s.ben, s.id, room)
	edit := func(code string, start *timestamppb.Timestamp) {
		t.Helper()
		var id string
		if err := s.env.Pool.QueryRow(context.Background(), `SELECT id::text FROM bookings WHERE trip_id = $1 AND user_id = $2`, s.id, s.ben).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := bookingHandler(s.env, "").UpdateBooking(auth.ContextWithUserID(context.Background(), s.ben),
			connect.NewRequest(&toquiv1.UpdateBookingRequest{Id: id, ConfirmationCode: code, StartTime: start})); err != nil {
			t.Fatal(err)
		}
	}
	apart := func() {
		t.Helper()
		if a, b, items := s.reads(s.ann), s.reads(s.ben), planLines(t, s.env, s.id); len(a) != 2 || len(b) != 2 || len(items) != 2 {
			t.Errorf("%d and %d bookings, %d items; want two of each", len(a), len(b), len(items))
		}
	}
	edit("H2", nil)
	apart()
	edit("H1", timestamppb.New(time.Date(2027, 3, 14, 20, 0, 0, 0, time.UTC)))
	apart()
	edit("", timestamppb.New(time.Date(2027, 3, 13, 20, 0, 0, 0, time.UTC)))
	s.one("Ann", s.ann, true)
	s.one("Ben", s.ben, true)
	if items := planLines(t, s.env, s.id); len(items) != 1 {
		t.Errorf("plan: %v", items)
	}
}

func (s *sharedTrip) retitle(from, to string) {
	s.Helper()
	if _, err := s.env.Pool.Exec(context.Background(), `UPDATE itinerary_items SET title = $2 WHERE trip_id = $3 AND title = $1`, from, to, s.id); err != nil {
		s.Fatal(err)
	}
}

func (s *sharedTrip) titles() string {
	s.Helper()
	var titles []string
	for _, line := range planLines(s.T, s.env, s.id) {
		title, _, _ := strings.Cut(line, " | ")
		titles = append(titles, title)
	}
	return strings.Join(titles, ", ")
}

// Each has news of another flight of the trip, so neither has it all.
func TestSharedReservation_EachForwardsAnotherChange(t *testing.T) {
	s := newSharedTrip(t)
	mail := issued(roundTrip(outbound, "2027-03-13", "2027-03-20"), "2026-11-01T09:00:00Z")
	pasteBooking(t, s.env, s.ann, s.id, mail)
	pasteBooking(t, s.env, s.ben, s.id, mail)
	pasteBooking(t, s.env, s.ann, s.id, issued(roundTrip(outbound, "2027-03-12", "2027-03-20"), "2026-12-01T09:00:00Z"))
	s.one("Ben", s.ben, false)
	pasteBooking(t, s.env, s.ben, s.id, issued(homeWithLegs, "2026-12-05T09:00:00Z"))
	if a, b := s.reads(s.ann), s.reads(s.ben); len(a) != 2 || len(b) != 2 {
		t.Errorf("%d and %d bookings, want both", len(a), len(b))
	}
}

func TestSharedReservation_ACancellationReachesEveryone(t *testing.T) {
	s := newSharedTrip(t)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	pasteBooking(t, s.env, s.ann, s.id, issued(room, "2026-11-01T09:00:00Z"))
	pasteBooking(t, s.env, s.ben, s.id, issued(room, "2026-11-01T09:00:00Z"))
	cancelled := strings.Replace(stay("H1", "Cancelled: Noma", "2027-03-13", "2027-03-15"), "{", `{"mail_kind":"cancellation",`, 1)
	pasteBooking(t, s.env, s.ben, s.id, issued(cancelled, "2026-12-01T09:00:00Z"))
	if got := s.one("Ann", s.ann, false).Title; got != "Cancelled: Noma" {
		t.Errorf("Ann reads %q", got)
	}
	if got := s.titles(); got != "Cancelled: Noma" {
		t.Errorf("plan: %s", got)
	}
}

func TestSharedReservation_ACancellationByWhoHadNoCopy(t *testing.T) {
	s := newSharedTrip(t)
	pasteBooking(t, s.env, s.ann, s.id, issued(stay("H1", "Noma", "2027-03-13", "2027-03-15"), "2026-11-01T09:00:00Z"))
	cancelled := strings.Replace(stay("H1", "Cancelled: Noma", "2027-03-13", "2027-03-15"), "{", `{"mail_kind":"cancellation",`, 1)
	pasteBooking(t, s.env, s.ben, s.id, issued(cancelled, "2026-12-01T09:00:00Z"))
	if got := len(s.reads(s.ann)); got != 2 {
		t.Errorf("Ann reads %d bookings, want hers and the cancellation", got)
	}
	if got := s.titles(); got != "Cancelled: Noma, Noma" {
		t.Errorf("plan: %s", got)
	}
}

// A flight that a mail adds before the others moves which part of the booking
// each item stands for, whoever's copy the mail goes into.
func TestSharedReservation_AnEarlierFlightKeepsTheItems(t *testing.T) {
	const earlier = `{"flight_number":"MA 9","departure_airport":"YYG","arrival_airport":"YOW","departure_time":"2027-03-10T08:00:00","arrival_time":"2027-03-10T10:00:00","departure_timezone":"America/Halifax"},`
	mail := roundTrip(outbound, "2027-03-13", "2027-03-20")
	added := strings.Replace(mail, `"legs":[`, `"legs":[`+earlier, 1)
	added = strings.Replace(added, `"start_time":"2027-03-13T08:00:00","timezone":"America/Toronto"`, `"start_time":"2027-03-10T08:00:00","timezone":"America/Halifax"`, 1)
	for name, byBen := range map[string]bool{"into the one shown": false, "into the copy": true} {
		t.Run(name, func(t *testing.T) {
			s := newSharedTrip(t)
			pasteBooking(t, s.env, s.ann, s.id, mail)
			pasteBooking(t, s.env, s.ben, s.id, mail)
			s.retitle(outbound, "Fly out!")
			who := s.ann
			if byBen {
				who = s.ben
			}
			pasteBooking(t, s.env, who, s.id, added)
			s.one("who forwarded it", who, true)
			wantPlanLines(t, s.env, s.id,
				strings.NewReplacer("| 1 |", "| 2 |", "| 8 |", "| 11 |").Replace(homeItem),
				"Flight YYG → YOW (MA 9) | 0 | 2027-03-10 | 1 | 03-10 12:00 | - | America/Halifax",
				strings.NewReplacer(outbound, "Fly out!", "| 0 |", "| 1 |", "| 1 |", "| 4 |").Replace(outItem))
		})
	}
}

// Whoever joins a reservation to the trip later, what the traveler did to its
// item stays.
func TestSharedReservation_LinkedLaterKeepsThePlan(t *testing.T) {
	s := newSharedTrip(t)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	from := newTrip(t, s.env, s.ann)
	pasteBooking(t, s.env, s.ann, from, room)
	pasteBooking(t, s.env, s.ben, s.id, room)
	s.retitle("Noma", "Our anniversary hotel")
	id := bookingID(t, s.env, from, "H1")
	if _, err := bookingHandler(s.env, "").LinkBookingToTrip(auth.ContextWithUserID(context.Background(), s.ann),
		connect.NewRequest(&toquiv1.LinkBookingToTripRequest{BookingId: id, TripId: s.id.String()})); err != nil {
		t.Fatal(err)
	}
	s.one("Ann", s.ann, true)
	s.one("Ben", s.ben, true)
	if got := s.titles(); got != "Our anniversary hotel" {
		t.Errorf("plan: %s", got)
	}
}

// A booking that never got its item, as its import failed after writing it, is
// given that of the copy.
func TestSharedReservation_TheOneShownHasNoItem(t *testing.T) {
	s := newSharedTrip(t)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	pasteBooking(t, s.env, s.ann, s.id, room)
	if _, err := s.env.Pool.Exec(context.Background(), `DELETE FROM itinerary_items WHERE trip_id = $1`, s.id); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, s.env, s.ben, s.id, room)
	if got := s.titles(); got != "Noma" {
		t.Errorf("plan: %s", got)
	}
}

// Two copies are shown as one still when the account of who had the one shown
// is gone, and the next booking puts one of them on the plan.
func TestSharedReservation_AnAccountDeleted(t *testing.T) {
	s := newSharedTrip(t)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	pasteBooking(t, s.env, s.ben, s.id, room)
	pasteBooking(t, s.env, s.ann, s.id, room)
	if _, err := s.env.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, s.ben); err != nil {
		t.Fatal(err)
	}
	s.one("Ann", s.ann, true)
	pasteBooking(t, s.env, s.ann, s.id, stay("H2", "Tivoli", "2027-03-15", "2027-03-16"))
	var linked int
	if err := s.env.Pool.QueryRow(context.Background(), `SELECT count(*) FROM itinerary_items i JOIN bookings b ON b.id = i.booking_id WHERE b.same_as IS NULL AND i.trip_id = $1`, s.id).Scan(&linked); err != nil || linked != 2 {
		t.Errorf("%d items stand for the two bookings, err %v", linked, err)
	}
}

func TestSharedReservation_ImportedAtOnce(t *testing.T) {
	s := newSharedTrip(t)
	for i := range 10 {
		code := string(rune('A'+i)) + "1"
		mail := stay(code, "Hotel "+code, "2027-03-13", "2027-03-15")
		var wg sync.WaitGroup
		for _, userID := range []uuid.UUID{s.ann, s.ben} {
			wg.Go(func() {
				if _, err := bookingHandler(s.env, mail).IngestBooking(auth.ContextWithUserID(context.Background(), userID),
					connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: s.id.String(), RawText: "confirmation"})); err != nil {
					t.Errorf("import: %v", err)
				}
			})
		}
		wg.Wait()
	}
	if a, b, items := s.reads(s.ann), s.reads(s.ben), planLines(t, s.env, s.id); len(a) != 10 || len(b) != 10 || len(items) != 10 {
		t.Errorf("%d and %d bookings, %d items; want ten of each", len(a), len(b), len(items))
	}
}

// Whoever has a copy, nobody else is shown the mail it came from.
func TestSharedReservation_MailsStayApart(t *testing.T) {
	e := newAccessEnv(t)
	for _, userID := range []uuid.UUID{e.owner.ID, e.editor.ID} {
		h := func(text string) {
			svc := booking.NewService(e.pool, &cannedAIProvider{json: stay("H1", "Noma", "2027-03-13", "2027-03-15")}).WithClock(func() time.Time { return today })
			if _, err := svc.IngestText(context.Background(), userID, e.trip.ID.String(), "", text); err != nil {
				t.Fatal(err)
			}
		}
		h("mail of " + userID.String())
	}
	svc := booking.NewService(e.pool, nil)
	bundle := handlers.NewBundleHandler(e.tripSvc, svc, e.authSvc, nil, nil, e.pool, nil).HandleBundle
	for _, reader := range []uuid.UUID{e.owner.ID, e.editor.ID, e.viewer.ID} {
		got := e.bookings(handlers.NewBookingHandler(svc, e.queries), reader)
		if len(got) != 1 {
			t.Fatalf("%d bookings", len(got))
		}
		text := got[0].RawSource + e.rest(bundle, reader, http.MethodGet, "/api/trips/"+e.trip.ID.String()+"/bundle", "").Body.String()
		for _, writer := range []uuid.UUID{e.owner.ID, e.editor.ID} {
			if writer != reader && strings.Contains(text, "mail of "+writer.String()) {
				t.Error("a reader is shown someone else's mail")
			}
		}
		if own := slices.Contains([]uuid.UUID{e.owner.ID, e.editor.ID}, reader); own == got[0].AddedByOther {
			t.Errorf("added_by_other %v for a reader with a copy: %v", got[0].AddedByOther, own)
		}
	}
}
