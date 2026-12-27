//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/go-pdf/fpdf"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
)

const thereAndBack = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"

func issued(mail, at string) string {
	return strings.Replace(mail, "{", fmt.Sprintf(`{"issued_at":%q,`, at), 1)
}

// inTurn sends a trip each mail a day after the one before.
func inTurn(t *testing.T, env *TestEnv, userID, tripID uuid.UUID, mails ...string) {
	t.Helper()
	for _, mail := range mails {
		pasteBooking(t, env, userID, tripID, mail)
		flightState(t, env, userID, tripID, t.Errorf)
		aDayLater(t, env, tripID)
	}
}

// However often a flight is changed, the booking, its items and the trip's
// dates follow the last mail.
func TestIngestBooking_ChangeAfterChange(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const connecting = "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	for _, tc := range []struct {
		name, booked string
		changes      []string
		want         string
	}{
		{"the way out, twice", thereAndBack, []string{"M1 YOW-CUN 14T08:00>14T12:00", "M1 YOW-CUN 15T09:30>15T13:30"}, "M1 YOW-CUN 15T09:30, M2 CUN-YOW 20T12:00"},
		{"and back to what it was", thereAndBack, []string{"M1 YOW-CUN 14T08:00>14T12:00", "M1 YOW-CUN 13T08:00>13T12:00"}, "M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00"},
		{"the way home, three times", thereAndBack, []string{"M2 CUN-YOW 20T15:00>20T20:00", "M2 CUN-YOW 21T12:00>21T17:00", "M2 CUN-YOW 22T06:00>"}, "M1 YOW-CUN 13T08:00, M2 CUN-YOW 22T06:00"},
		{"one, the other, then both", thereAndBack, []string{"M1 YOW-CUN 14T08:00>", "M2 CUN-YOW 21T12:00>", "M1 YOW-CUN 15T08:00>, M2 CUN-YOW 22T12:00>"}, "M1 YOW-CUN 15T08:00, M2 CUN-YOW 22T12:00"},
		{"to other flights, one after another", thereAndBack, []string{"M7 YOW-CUN 13T10:00>", "M8 YOW-CUN 14T10:00>", "M9 CUN-YOW 21T10:00>"}, "M8 YOW-CUN 14T10:00, M9 CUN-YOW 21T10:00"},
		{"a connection, now non-stop, now not", connecting, []string{"M5 YOW-CUN 13T10:00>13T14:00", "M1 YOW-YYZ 14T06:00>14T07:00, M3 YYZ-CUN 14T09:00>14T12:00"}, "M1 YOW-YYZ 14T06:00, M3 YYZ-CUN 14T09:00, M2 CUN-YOW 20T12:00"},
		{"one flight of a connection, twice", connecting, []string{"M3 YYZ-CUN 13T10:00>13T13:00", "M3 YYZ-CUN 13T11:00>13T14:00"}, "M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T11:00, M2 CUN-YOW 20T12:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			mails := []string{flightMail("PNR1", "Trip flights", readLegs(tc.booked), true)}
			for _, legs := range tc.changes {
				mails = append(mails, flightNotice("PNR1", "Schedule change", readLegs(legs), true))
			}
			inTurn(t, env, user, tripID, append(mails, mails[len(mails)-1])...)
			got := bookedFlights(t, env, user, tripID)
			if len(got) != 1 || got[0] != tc.want {
				t.Errorf("booked %q, want %s", got, tc.want)
			}
		})
	}

	tripID := newTrip(t, env, user)
	for _, day := range []string{"20", "21", "22", "19"} {
		inTurn(t, env, user, tripID, stay("PNR1", hotel, "2027-03-14", "2027-03-"+day))
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-"+day)
	}
}

// Mails that say when they were issued end alike in whatever order they come,
// and in whatever order they are sent again.
func TestIngestBooking_ByWhenAMailWasIssued(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	flights := func(legs ...string) (mails []string) {
		for i, l := range legs {
			mail := strings.Replace(flightMail("PNR1", fmt.Sprintf("Trip %d", i+1), readLegs(l), true), "{", fmt.Sprintf(`{"price_cents":%d,"currency":"CAD",`, 100*(i+1)), 1)
			mails = append(mails, issued(mail, fmt.Sprintf("2026-10-0%dT10:00:00Z", i+1)))
		}
		return mails
	}
	hotels := []string{
		issued(stay("PNR1", hotel, "2027-03-14", "2027-03-20"), "2026-10-01"), issued(stay("PNR1", hotel, "2027-03-15", "2027-03-21"), "2026-10-02"),
		issued(stay("PNR1", hotel, "2027-03-13", "2027-03-22"), "2026-10-03"),
	}
	price := func(tripID uuid.UUID) (cents pgtype.Int8) {
		t.Helper()
		if err := env.Pool.QueryRow(context.Background(), "SELECT price_cents FROM bookings WHERE trip_id = $1", tripID).Scan(&cents); err != nil {
			t.Fatal(err)
		}
		return cents
	}
	for _, tc := range []struct {
		name  string
		mails []string
	}{
		{"both ways", flights(thereAndBack, "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 20T15:00>20T20:00", "M1 YOW-CUN 13T10:00>13T14:00, M2 CUN-YOW 22T12:00>22T17:00")},
		{"by other flights", flights(thereAndBack, "M7 YOW-CUN 14T08:00>14T12:00, M8 CUN-YOW 21T12:00>21T17:00", "M9 YOW-CUN 15T08:00>15T12:00, M2 CUN-YOW 22T12:00>22T17:00")},
		{"elsewhere", flights(thereAndBack, "P1 YUL-PUJ 14T08:00>14T12:00, P2 PUJ-YUL 21T12:00>21T17:00", "Q1 LHR-JFK 15T08:00>15T12:00, Q2 JFK-LHR 22T12:00>22T17:00")},
		{"a hotel", hotels},
	} {
		// The last is as it would be on its own.
		alone := newTrip(t, env, user)
		pasteBooking(t, env, user, alone, tc.mails[2])
		want, dates := planLines(t, env, alone), tripState(t, env, alone)
		for _, order := range permutations(3) {
			tripID := newTrip(t, env, user)
			for _, i := range append(order, order...) {
				inTurn(t, env, user, tripID, tc.mails[i])
			}
			if got := planLines(t, env, tripID); !slices.Equal(got, want) || tripState(t, env, tripID) != dates || price(tripID) != price(alone) {
				t.Errorf("%s, in the order %v:\n  %s, trip %s\nwant\n  %s, %s", tc.name, order, strings.Join(got, "\n  "), tripState(t, env, tripID), strings.Join(want, "\n  "), dates)
			}
		}
	}

	first, change := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true), flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true)
	seat := `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Your seat","details":{"flight_number":"M1","seat":"4A"}}`
	const booked, changed = "13T08:00", "14T08:00"
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"with one date unknown, the last to come", []string{issued(change, "2026-10-02"), first}, booked},
		{"with the other unknown, too", []string{change, issued(first, "2026-10-01")}, booked},
		{"on one day, the last to come", []string{issued(first, "2026-10-02T10:00:00Z"), issued(change, "2026-10-02")}, changed},
		{"a reminder that says no time is no later word", []string{issued(first, "2026-10-01"), issued(seat, "2026-10-03"), issued(change, "2026-10-02")}, changed},
		{"nor is the itinerary again", []string{issued(first, "2026-10-01"), issued(first, "2026-10-03"), issued(change, "2026-10-02")}, changed},
		{"nor is a receipt", []string{issued(first, "2026-10-01"), issued(`{"type":"flight","confirmation_code":"PNR1","title":"Receipt","price_cents":100,"currency":"CAD"}`, "2026-10-03"), issued(change, "2026-10-02")}, changed},
		{"a date misread as one to come is none", []string{issued(first, "2027-10-01"), issued(change, "2026-10-02")}, changed},
		{"nor is today's, which the parser is told", []string{issued(first, today.Format("2006-01-02")), issued(change, "2026-10-02")}, changed},
		{"but a mail sent today is the latest", []string{issued(change, today.Add(-time.Hour).Format(time.RFC3339)), issued(first, "2026-10-01")}, changed},
		{"nor is one that came before any flight", []string{issued(`{"type":"flight","confirmation_code":"PNR1","title":"Receipt","price_cents":100,"currency":"CAD"}`, "2026-10-03"), issued(first, "2026-10-01"), issued(change, "2026-10-02")}, changed},
		{"but the way home, added, is one", []string{issued(flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true), "2026-10-01"), issued(first, "2026-10-03"), issued(change, "2026-10-02")}, booked},
		{"one place and a date name no flight", []string{issued(first, "2026-10-01"), issued(`{"type":"flight","mail_kind":"itinerary","confirmation_code":"PNR1","title":"Trip to Cancun","start_time":"2027-03-14","arrival_location":"Cancun","details":{}}`, "2026-10-03")}, booked},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, tc.mails...)
		got := bookedFlights(t, env, user, tripID)
		if len(got) != 1 || !strings.Contains(got[0], "M1 YOW-CUN "+tc.want+", M2") {
			t.Errorf("%s: booked %q, want the way out at %s", tc.name, got, tc.want)
		}
	}

	// Of a hotel, too, a mail that says no time is no later word, and only its
	// own confirmation names it.
	stayed := newTrip(t, env, user)
	inTurn(t, env, user, stayed, issued(stay("PNR1", hotel, "2027-03-14", "2027-03-20"), "2026-10-01"),
		issued(`{"type":"hotel","mail_kind":"notice","confirmation_code":"PNR1","title":"Your stay is coming up"}`, "2026-10-03"))
	if got := bookedFlights(t, env, user, stayed); len(got) != 1 || !strings.HasPrefix(got[0], hotel+":") {
		t.Errorf("booked %q, want %s", got, hotel)
	}
	inTurn(t, env, user, stayed, issued(stay("PNR1", hotel, "2027-03-15", "2027-03-21"), "2026-10-02"))
	wantPlanLines(t, env, stayed, hotel+" | 0 | 2027-03-15 | 1 | 03-15 20:00 | 03-21 16:00 | America/Cancun")

	// Whatever a mail changes of a flight, an older one does not undo it.
	for _, tc := range []struct{ change, want string }{
		{"M2 CUN-YOW 20T14:00>20T19:00", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T14:00>20T19:00"},
		{"M8 CUN-YOW 20T12:00>", "M1 YOW-CUN 13T08:00>13T12:00, M8 CUN-YOW 20T12:00>20T17:00"},
		{"M7 YOW-CUN 13T08:00>", "M7 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"},
		{"M2 CUN-YOW 20T12:00>20T18:30", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T18:30"},
		{"M2 CUN-YUL 20T12:00>", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YUL 20T12:00>20T17:00"},
	} {
		later := issued(flightNotice("PNR1", "Changed", readLegs(tc.change), true), "2026-10-05")
		home, out := flightNotice("PNR1", "Check in", readLegs("M2 CUN-YOW 20T12:00>20T17:00"), true), flightNotice("PNR1", "Check in", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true)
		for what, older := range map[string]string{"the itinerary again": issued(first, "2026-10-01"), "a check-in for the way out": issued(out, "2026-10-03"), "one for the way home": issued(home, "2026-10-03")} {
			tripID := newTrip(t, env, user)
			inTurn(t, env, user, tripID, issued(first, "2026-10-01"), later, older)
			list, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user})
			if err != nil || len(list) != 1 || !slices.EqualFunc(booking.FlightLegs(list[0]), readLegs(tc.want), func(a, b booking.FlightLeg) bool {
				return a.FlightNumber == b.FlightNumber && a.DepartureAirport == b.DepartureAirport && a.ArrivalAirport == b.ArrivalAirport && a.DepartureTime == b.DepartureTime && a.ArrivalTime == b.ArrivalTime
			}) {
				t.Errorf("%s, then %s: booked %q, %v, want %s", tc.change, what, bookedFlights(t, env, user, tripID), err, tc.want)
			}
		}
	}

	// The texts of all its mails are kept, the last taken first, one issued before those last, each once.
	texts := newTrip(t, env, user)
	for _, m := range [][2]string{{issued(change, "2026-10-02"), "newer"}, {issued(first, "2026-10-01"), "older"}, {issued(change, "2026-10-02"), "newer"}} {
		if _, err := bookingHandler(env, m[0]).IngestBooking(auth.ContextWithUserID(context.Background(), user), connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: texts.String(), RawText: m[1]})); err != nil {
			t.Fatal(err)
		}
	}
	var text string
	if err := env.Pool.QueryRow(context.Background(), "SELECT raw_source FROM bookings WHERE trip_id = $1", texts).Scan(&text); err != nil || !slices.Equal(booking.Mails(text), []string{"newer", "older"}) {
		t.Errorf("kept %q, %v", text, err)
	}

	// An older mail adds what the newer had nothing of.
	tripID := newTrip(t, env, user)
	inTurn(t, env, user, tripID, issued(change, "2026-10-02"),
		issued(strings.Replace(first, "{", `{"price_cents":90000,"currency":"CAD","num_guests":2,`, 1), "2026-10-01"))
	list, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user})
	if err != nil || len(list) != 1 || list[0].PriceCents.Int64 != 90000 || list[0].NumGuests.Int32 != 2 || list[0].Title != roundTitle {
		t.Errorf("booked %+v, %v; want the itinerary's price, guests and name", list, err)
	}
	if got := bookedFlights(t, env, user, tripID); got[0] != "M1 YOW-CUN 14T08:00, M2 CUN-YOW 20T12:00" {
		t.Errorf("booked %q, want the change and the way home", got)
	}
}

// Any run of itineraries, issued one after another and delivered in any order,
// at once or a day apart: the last one issued is what is booked.
func TestIngestBooking_AnyItinerariesInAnyOrder(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const layout = "2006-01-02T15:04"
	for seed := range 200 {
		r := rand.New(rand.NewSource(int64(seed)))
		journeys, _, _ := anyJourneys(r)
		legs := slices.Concat(journeys...)
		var mails []string
		last := ""
		for n := range 2 + r.Intn(3) {
			if n > 0 {
				legs = slices.Clone(legs)
				by := time.Duration(r.Intn(48)) * time.Hour
				for i := range legs {
					for _, s := range []*string{&legs[i].DepartureTime, &legs[i].ArrivalTime} {
						at, err := time.Parse(layout, *s)
						if err != nil {
							t.Fatal(err)
						}
						*s = at.Add(by).Format(layout)
					}
				}
			}
			mails = append(mails, issued(flightMail("PNR1", "Trip flights", legs, true), fmt.Sprintf("2026-10-0%dT10:00:00Z", n+1)))
			last = departures(dbgen.Booking{Type: "flight", DetailsJson: mustJSON(t, map[string]any{"legs": legs})})
		}
		r.Shuffle(len(mails), func(i, j int) { mails[i], mails[j] = mails[j], mails[i] })
		tripID := newTrip(t, env, user)
		for _, mail := range append(mails, mails[r.Intn(len(mails))]) {
			pasteBooking(t, env, user, tripID, mail)
			if seed%2 == 0 {
				aDayLater(t, env, tripID)
			}
		}
		bookings, _ := flightState(t, env, user, tripID, func(format string, args ...any) { t.Errorf("seed %d: "+format, append([]any{seed}, args...)...) })
		for _, b := range bookings {
			if got := departures(b); len(bookings) != 1 || got != last {
				t.Fatalf("seed %d: %d bookings, with %s, want one with %s, after\n%s", seed, len(bookings), got, last, strings.Join(mails, "\n"))
			}
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Changes that come at once end as the last one issued.
func TestIngestBooking_ChangesAtOnce(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	for range 20 {
		tripID := newTrip(t, env, user)
		pasteBooking(t, env, user, tripID, flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true))
		var wg sync.WaitGroup
		for day := range 4 {
			mail := issued(flightNotice("PNR1", "Changed", readLegs(fmt.Sprintf("M1 YOW-CUN %dT08:00>%[1]dT12:00", 14+day)), true), fmt.Sprintf("2026-10-0%d", 1+day))
			wg.Go(func() {
				if _, err := bookingHandlerOn(env, today, mail).IngestBooking(auth.ContextWithUserID(context.Background(), user),
					connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"})); err != nil {
					t.Errorf("IngestBooking: %v", err)
				}
			})
		}
		wg.Wait()
		flightState(t, env, user, tripID, t.Errorf)
		if got := bookedFlights(t, env, user, tripID); len(got) != 1 || !strings.Contains(got[0], "M1 YOW-CUN 17T08:00, M2 CUN-YOW 20T12:00") {
			t.Fatalf("booked %q, want the last change", got)
		}
	}
}

// What a person said of a booking stays, however long after it was made and
// whatever mails came before; a name they gave an item outlives every change.
func TestIngestBooking_APersonsEditIsKept(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, user := context.Background(), datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	first := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true)
	change := func(day int) string {
		return issued(flightNotice("PNR1", "Changed", readLegs(fmt.Sprintf("M1 YOW-CUN %dT08:00>%[1]dT12:00", day)), true), fmt.Sprintf("2026-10-%d", day))
	}
	tripID := newTrip(t, env, user)
	inTurn(t, env, user, tripID, first, change(14))
	if _, err := bookingHandler(env, "").UpdateBooking(auth.ContextWithUserID(ctx, user), connect.NewRequest(&toquiv1.UpdateBookingRequest{
		Id: bookingID(t, env, tripID, "PNR1"), Title: "Off to the sun",
	})); err != nil {
		t.Fatal(err)
	}
	want := planLines(t, env, tripID)
	for _, mail := range []string{change(15), first, change(16)} {
		aDayLater(t, env, tripID)
		if pasteBooking(t, env, user, tripID, mail).WasUpdated {
			t.Error("a mail changed a booking a person had edited")
		}
		if got := planLines(t, env, tripID); !slices.Equal(got, want) {
			t.Errorf("planned %q, want %q", got, want)
		}
		if got := bookedFlights(t, env, user, tripID); len(got) != 1 || got[0] != "Off to the sun: M1 YOW-CUN 14T08:00, M2 CUN-YOW 20T12:00" {
			t.Errorf("booked %q, want what it was at the edit", got)
		}
	}

	tripID = newTrip(t, env, user)
	inTurn(t, env, user, tripID, first)
	if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET title = 'Up early!' WHERE trip_id = $1 AND booking_part = 0", tripID); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, env, user, tripID, change(14))
	aDayLater(t, env, tripID)
	if !pasteBooking(t, env, user, tripID, change(15)).WasUpdated {
		t.Error("naming an item closed its booking to mails")
	}
	if got := planLines(t, env, tripID); len(got) != 2 || !strings.HasPrefix(got[1], "Up early! | 0 | 2027-03-15 | 1 |") {
		t.Errorf("planned %q, want the traveler's name on the new day", got)
	}
}

// A date alone, which may be the day of purchase, fills in when a flight leaves
// and never moves it.
func TestIngestBooking_ADateAloneMovesNoFlight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	first := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true)
	const bought = "2027-02-05"
	receipt := func(start, details string) string {
		return fmt.Sprintf(`{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Receipt","start_time":%q,"timezone":"America/Toronto","price_cents":90000,"currency":"CAD","details":%s}`, start, details)
	}
	tripID := newTrip(t, env, user)
	inTurn(t, env, user, tripID, first)
	want, dates := planLines(t, env, tripID), tripState(t, env, tripID)
	for _, mail := range []string{
		receipt(bought, `{"flight_number":"M1"}`), receipt(bought, `{"flight_number":"M2"}`), receipt(bought, `{"departure_airport":"YOW","arrival_airport":"CUN"}`),
		receipt(bought, `{"flight_number":"M1","legs":[{"flight_number":"M1"},{"flight_number":"M2"}]}`),
		receipt(bought, `{"legs":[{"flight_number":"M1","departure_time":"2027-02-05"},{"flight_number":"M2","departure_time":"2027-02-05"}]}`),
		receipt("2027-03-14", `{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN"}`),
	} {
		inTurn(t, env, user, tripID, mail)
		if got := planLines(t, env, tripID); !slices.Equal(got, want) || tripState(t, env, tripID) != dates {
			t.Errorf("planned %q, want %q, after %s", got, want, mail)
		}
	}

	// For a flight with no date it is the date, until a mail has the time.
	tripID = newTrip(t, env, user)
	inTurn(t, env, user, tripID, `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Your seat","details":{"flight_number":"M1"}}`, receipt(bought, `{"flight_number":"M1"}`))
	wantTripDates(t, env, tripID, bought, bought)
	inTurn(t, env, user, tripID, first)
	if got := planLines(t, env, tripID); !slices.Equal(got, want) {
		t.Errorf("planned %q, want %q", got, want)
	}
}

// One airport spelled another way is no change to the flight or to what its
// item is called.
func TestIngestBooking_AnAirportSpelledAnotherWay(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	spelled := map[string][2]string{"code": {"YOW", "CUN"}, "both": {"Ottawa (YOW)", "Cancun (CUN)"}, "city": {"Ottawa", "Cancun"}}
	mail := func(as string) string {
		legs := readLegs(thereAndBack)
		for i := range legs {
			for _, a := range []*string{&legs[i].DepartureAirport, &legs[i].ArrivalAirport} {
				*a = spelled[as][map[string]int{"YOW": 0, "CUN": 1}[*a]]
			}
		}
		return flightMail("PNR1", "Trip flights", legs, true)
	}
	for _, tc := range []struct{ first, then, want string }{
		{"code", "both", "CUN → YOW"}, {"code", "city", "CUN → YOW"}, {"both", "code", "Cancun (CUN) → Ottawa (YOW)"}, {"both", "city", "Cancun (CUN) → Ottawa (YOW)"},
		{"city", "code", "CUN → YOW"}, {"city", "both", "Cancun (CUN) → Ottawa (YOW)"},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, mail(tc.first), mail(tc.then), mail(tc.first))
		var from, to string
		if err := env.Pool.QueryRow(context.Background(), "SELECT departure_location, arrival_location FROM bookings WHERE trip_id = $1", tripID).Scan(&from, &to); err != nil || to+" → "+from != tc.want {
			t.Errorf("booked from %s to %s, %v; want the way home %s", from, to, err, tc.want)
		}
		out, home := "Ottawa → Cancun", "Cancun → Ottawa"
		if tc.want == "CUN → YOW" {
			out, home = "YOW → CUN", tc.want
		}
		wantPlanLines(t, env, tripID, "Flight "+home+" (M2) | 1 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun", "Flight "+out+" (M1) | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto")
	}
}

// A flight is called what it is, whatever its mails are called, until the
// traveler calls its item something else.
func TestIngestBooking_TheNameOfAFlightIsNotTheMails(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	checkIn := flightNotice("PNR1", "Time to check in", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false)
	first := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true)
	const out, home = " | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto", "Flight CUN → YOW (M2) | 1 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun"

	tripID := newTrip(t, env, user)
	inTurn(t, env, user, tripID, checkIn, checkIn)
	wantPlanLines(t, env, tripID, "Flight YOW → CUN (M1)"+out)
	inTurn(t, env, user, tripID, first, checkIn)
	wantPlanLines(t, env, tripID, home, "Flight YOW → CUN (M1)"+out)

	tripID = newTrip(t, env, user)
	inTurn(t, env, user, tripID, strings.Replace(checkIn, `"mail_kind":"notice",`, "", 1))
	wantPlanLines(t, env, tripID, "Flight YOW → CUN (M1)"+out)

	tripID = newTrip(t, env, user)
	inTurn(t, env, user, tripID, checkIn)
	if _, err := env.Pool.Exec(context.Background(), "UPDATE itinerary_items SET title = 'Up early!' WHERE trip_id = $1", tripID); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, env, user, tripID, first)
	wantPlanLines(t, env, tripID, home, "Up early!"+out)
}

// A list of flights with no times and a new start beside it moves the first
// flight and the booking together, or neither.
func TestIngestBooking_ANewStartBesideAListWithNoTimes(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	first := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true)
	mail := func(start string) string {
		return fmt.Sprintf(`{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Schedule change","start_time":%q,"timezone":"America/Toronto",
			"details":{"flight_number":"M1","legs":[{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN"},{"flight_number":"M2","departure_airport":"CUN","arrival_airport":"YOW"}]}}`, start)
	}
	for start, want := range map[string]string{
		"2027-03-13T09:15": "13T09:15", "2027-03-15T09:15": "15T09:15", "2027-03-13": "13T08:00", "2027-03-15": "13T08:00",
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, first, mail(start))
		list, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		b := list[slices.IndexFunc(list, func(b dbgen.Booking) bool { return b.ApartKey == "" })]
		if at, _ := time.LoadLocation("America/Toronto"); b.StartTime.Time.In(at).Format("02T15:04") != want || !strings.HasPrefix(departures(b), "M1 2027-03-"+want) {
			t.Errorf("start %s: booked at %s, with %s, want both at %s", start, b.StartTime.Time, departures(b), want)
		}
	}
}

// A notice may guess the airline from a flight number. It names one only where
// nothing does, or with a flight of another airline.
func TestIngestBooking_ANoticeKeepsTheAirline(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	mail := func(kind, provider, number, details string) string {
		return fmt.Sprintf(`{"type":"flight","mail_kind":%q,"confirmation_code":"PNR1","provider":%q,"title":"Out","start_time":"2027-03-13T08:00","timezone":"America/Toronto","details":{"airline":%[2]q,"flight_number":%q,"departure_airport":"YOW","arrival_airport":"CUN"%s}}`, kind, provider, number, details)
	}
	const legs = `,"legs":[{"flight_number":"NW412","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T08:00","departure_timezone":"America/Toronto"},{"flight_number":"NW413","departure_airport":"CUN","arrival_airport":"YOW","departure_time":"2027-03-20T12:00","departure_timezone":"America/Cancun"}]`
	const receipt = `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","provider":"Northway Air","title":"Receipt","details":{"airline":"Northway Air"}}`
	for name, tc := range map[string]struct{ first, then, provider, airline string }{
		"a non-stop":           {mail("itinerary", "Northway Air", "NW412", ""), mail("notice", "Northwest Airlines", "NW412", ""), "Northway Air", "Northway Air"},
		"by another number":    {mail("itinerary", "Northway Air", "NW412", ""), mail("notice", "NW", "NW612", ""), "Northway Air", "Northway Air"},
		"by another airline":   {mail("itinerary", "Northway Air", "NW412", ""), mail("notice", "WestJet", "WS612", ""), "Northway Air", "WestJet"},
		"there and back":       {mail("itinerary", "Northway Air", "NW412", legs), mail("notice", "NW", "NW412", ""), "Northway Air", "Northway Air"},
		"a list":               {mail("itinerary", "Northway Air", "NW412", legs), mail("notice", "NW", "NW412", legs), "Northway Air", "Northway Air"},
		"none so far":          {mail("itinerary", "", "NW412", ""), mail("notice", "NW", "NW412", ""), "NW", "NW"},
		"after a receipt":      {receipt, mail("notice", "NW", "NW412", ""), "Northway Air", "Northway Air"},
		"legs nobody can read": {mail("itinerary", "Northway Air", "NW412", `,"legs":"NW412, NW413"`), mail("notice", "NW", "NW412", legs), "Northway Air", "Northway Air"},
		"but an itinerary":     {mail("notice", "NW", "NW412", ""), mail("itinerary", "Northway Air", "NW412", ""), "Northway Air", "Northway Air"},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, tc.first, tc.then)
		var provider, airline string
		if err := env.Pool.QueryRow(context.Background(), "SELECT provider, details_json->>'airline' FROM bookings WHERE trip_id = $1", tripID).Scan(&provider, &airline); err != nil || provider != tc.provider || airline != tc.airline {
			t.Errorf("%s: booked with %q, flying %q, %v; want %q and %q", name, provider, airline, err, tc.provider, tc.airline)
		}
	}
}

// Nothing in a booking but its title says that it is cancelled.
func TestIngestBooking_ACancelledHotelSaysSo(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	first := issued(stay("PNR1", hotel, "2027-03-14", "2027-03-20"), "2026-10-01")
	const title = "Cancelled: " + hotel
	for _, cancelled := range []string{
		stay("PNR1", title, "2027-03-14", "2027-03-20"),
		`{"type":"hotel","confirmation_code":"PNR1","title":"` + title + `"}`,
	} {
		cancelled = issued(strings.Replace(cancelled, "{", `{"mail_kind":"cancellation",`, 1), "2026-10-03")
		reminder := issued(`{"type":"hotel","mail_kind":"notice","confirmation_code":"PNR1","provider":"Riu","title":"Your refund"}`, "2026-10-04")
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, first, cancelled, reminder, first)
		if got := bookedFlights(t, env, user, tripID); len(got) != 1 || !strings.HasPrefix(got[0], title+":") {
			t.Errorf("booked %q, want %s", got, title)
		}
		var provider string
		if err := env.Pool.QueryRow(context.Background(), "SELECT provider FROM bookings WHERE trip_id = $1", tripID).Scan(&provider); err != nil || provider == "Riu" {
			t.Errorf("booked with %q, %v, after a reminder", provider, err)
		}
	}
}

// promptedProvider is cannedAIProvider that keeps what it was asked.
type promptedProvider struct {
	cannedAIProvider
	asked string
}

func (p *promptedProvider) ChatStream(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	for _, m := range req.Messages {
		p.asked += m.Content
	}
	return p.cannedAIProvider.ChatStream(ctx, req)
}

// The date in the header is the forward's, not that of the mail forwarded.
func TestIngestEmail_KeepsTheForwardsDateFromTheParser(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const date = "Tue, 02 Mar 2027 09:30:00 -0500"
	ai := &promptedProvider{cannedAIProvider: cannedAIProvider{json: stay("PNR1", hotel, "2027-03-14", "2027-03-20")}}
	h := handlers.NewBookingHandler(booking.NewService(env.Pool, ai), dbgen.New(env.Pool))
	if _, err := h.IngestEmail(auth.ContextWithUserID(context.Background(), user), connect.NewRequest(&toquiv1.IngestEmailRequest{
		RawEmail: "From: a@example.com\r\nDate: " + date + "\r\n\r\nYour stay is confirmed\r\n",
	})); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ai.asked, "Your stay is confirmed") || strings.Contains(ai.asked, date) {
		t.Errorf("asked %q, want the text without the date in the header", ai.asked)
	}
}

func TestIngestEmail_HandsOverSubjectAndTicket(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	doc := fpdf.New("P", "mm", "A4", "")
	doc.AddPage()
	doc.SetFont("Helvetica", "", 11)
	doc.Cell(40, 6, "Check-in")
	doc.Cell(40, 6, "15:00")
	var ticket bytes.Buffer
	if err := doc.Output(&ticket); err != nil {
		t.Fatal(err)
	}
	ai := &promptedProvider{cannedAIProvider: cannedAIProvider{json: stay("PNR1", hotel, "2027-03-14", "2027-03-20")}}
	h := handlers.NewBookingHandler(booking.NewService(env.Pool, ai), dbgen.New(env.Pool))
	resp, err := h.IngestEmail(auth.ContextWithUserID(context.Background(), user), connect.NewRequest(&toquiv1.IngestEmailRequest{
		RawEmail: "From: a@example.com\r\nSubject: Fwd: Your stay PNR1\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
			"--b\r\nContent-Type: text/html\r\n\r\n<table><tr><td>Nights</td><td>6</td></tr></table>\r\n" +
			"--b\r\nContent-Type: application/pdf; name=v.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(ticket.Bytes()) + "\r\n--b--\r\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	const want = "Subject: Your stay PNR1\n\nNights | 6\n\nAttached: v.pdf\nCheck-in | 15:00"
	if got := resp.Msg.Bookings[0].RawSource; got != want || !strings.Contains(ai.asked, want) {
		t.Errorf("kept %q and asked %q, want %q in both", got, ai.asked, want)
	}
}

// Whether a person or a mail changed a row before the column was there is not
// known, so each that was changed stays as closed to mails as it was.
func TestMigration_BookingLaterMails(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, user := context.Background(), datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	first := flightMail("PNR1", "Trip flights", readLegs(thereAndBack), true)
	change := flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true)
	touched, untouched := newTrip(t, env, user), newTrip(t, env, user)
	for _, tripID := range []uuid.UUID{touched, untouched} {
		inTurn(t, env, user, tripID, first)
	}
	if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET updated_at = created_at + interval '1 hour' WHERE trip_id = $1", touched); err != nil {
		t.Fatal(err)
	}
	rows := func() (all []string) {
		t.Helper()
		if err := env.Pool.QueryRow(ctx, "SELECT array_agg((to_jsonb(b) - 'edited_by_person' - 'mail_issued_at' - 'same_as' - 'outdated' - 'cancelled_flights' - 'zone_guessed')::text ORDER BY id) FROM bookings b").Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	before := rows()
	down, up := migratorTo(t, 20261224120000)
	down()
	if got := rows(); !slices.Equal(got, before) {
		t.Errorf("the down migration changed %q to %q", before, got)
	}
	up()
	if got := rows(); !slices.Equal(got, before) {
		t.Errorf("the up migration changed %q to %q", before, got)
	}
	for tripID, want := range map[uuid.UUID]bool{touched: false, untouched: true} {
		if got := pasteBooking(t, env, user, tripID, change).WasUpdated; got != want {
			t.Errorf("a booking changed before: %v, by a mail now: %v", !want, got)
		}
	}
}

// A rebooking gives the cities and another flight number, and the booking says
// which airports those are. One end is not enough.
func TestIngestBooking_ARebookingThatNamesCities(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	coded := strings.NewReplacer(`"YOW"`, `"Ottawa (YOW)"`, `"CUN"`, `"Cancun (CUN)"`)
	cities := strings.NewReplacer(`"YOW"`, `"Ottawa"`, `"CUN"`, `"Cancun"`, `"HAV"`, `"Havana"`)
	rebooked := func(legs string) string {
		return issued(cities.Replace(flightNotice("PNR1", "Cancelled: Flight M1", readLegs(legs), true)), "2026-12-18T16:30:00")
	}
	cancelled := func(legs string) string {
		return strings.Replace(rebooked(legs), `"notice"`, `"cancellation"`, 1)
	}
	itinerary := issued(coded.Replace(flightMail("PNR1", "Booking PNR1: Ottawa to Cancun", readLegs(thereAndBack), true)), "2026-12-01T09:12:00")
	// The legs have the codes alone, and where the booking leaves from and
	// arrives says which cities they are.
	var beside map[string]any
	if err := json.Unmarshal([]byte(issued(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), "2026-12-01T09:12:00")), &beside); err != nil {
		t.Fatal(err)
	}
	beside["departure_location"], beside["arrival_location"] = "Ottawa (YOW)", "Cancun (CUN)"
	bare, err := json.Marshal(beside)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		mails []string
		want  []string
	}{
		{"the way out", []string{itinerary, rebooked("M8 YOW-CUN 13T15:10>13T19:45")}, []string{"M8 Ottawa-Cancun 13T15:10, M2 Cancun-Ottawa 20T12:00"}},
		{"before the itinerary", []string{rebooked("M8 YOW-CUN 13T15:10>13T19:45"), itinerary}, []string{"M8 Ottawa-Cancun 13T15:10, M2 Cancun-Ottawa 20T12:00"}},
		{"codes in the legs", []string{string(bare), rebooked("M8 YOW-CUN 13T15:10>13T19:45")}, []string{"M8 YOW-CUN 13T15:10, M2 CUN-YOW 20T12:00"}},
		{"the way home", []string{itinerary, rebooked("M9 CUN-YOW 20T18:00>20T23:00")}, []string{"M1 Ottawa-Cancun 13T08:00, M9 Cancun-Ottawa 20T18:00"}},
		{"called a cancellation", []string{itinerary, cancelled("M8 YOW-CUN 13T15:10>13T19:45")}, []string{"M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00"}},
		{"a cancellation to another city", []string{itinerary, cancelled("M8 YOW-HAV 13T15:10>13T19:45")}, []string{"M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00"}},
		{"cancelled, and no other flight", []string{itinerary, cancelled("M2 CUN-YOW 20T12:00>")}, []string{"M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00"}},
		{"to another city", []string{itinerary, rebooked("M8 YOW-HAV 13T15:10>13T19:45")}, []string{"M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00", "M8 Ottawa-Havana 13T15:10"}},
		{"from another city", []string{itinerary, rebooked("M8 HAV-CUN 13T15:10>13T19:45")}, []string{"M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00", "M8 Havana-Cancun 13T15:10"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			inTurn(t, env, user, tripID, tc.mails...)
			for range 2 {
				got := bookedFlights(t, env, user, tripID)
				for i := range got {
					got[i] = strings.NewReplacer(" (YOW)", "", " (CUN)", "").Replace(got[i])
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("booked %q, want %q", got, tc.want)
				}
				inTurn(t, env, user, tripID, tc.mails...)
			}
		})
	}
}

// Once a flight is rebooked, what a mail says of the one before changes nothing,
// is no flight beside it, and is no news that an older change would lose to.
func TestIngestBooking_AMailAboutTheFlightBefore(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	coded := strings.NewReplacer(`"YOW"`, `"Ottawa (YOW)"`, `"CUN"`, `"Cancun (CUN)"`, `"MID"`, `"Merida (MID)"`)
	cities := strings.NewReplacer(`"YOW"`, `"Ottawa"`, `"CUN"`, `"Cancun"`, `"MID"`, `"Merida"`)
	mail := func(kind, legs, at string) string {
		m := strings.Replace(flightNotice("PNR1", "Mail", readLegs(legs), true), `"notice"`, `"`+kind+`"`, 1)
		m = strings.ReplaceAll(m, `"2027-03-"`, `""`)
		if at == "" {
			return m
		}
		return issued(m, at)
	}
	const (
		booked   = "M1 Ottawa-Cancun 13T08:00, M2 Cancun-Ottawa 20T12:00"
		renewed  = "M8 Ottawa-Cancun 14T10:00, M9 Cancun-Ottawa 21T15:30"
		partly   = "M8 Ottawa-Cancun 13T15:10, M2 Cancun-Ottawa 20T12:00"
		newLegs  = "M8 YOW-CUN 14T10:00>14T14:35, M9 CUN-YOW 21T15:30>21T20:40"
		partLegs = "M8 YOW-CUN 13T15:10>13T19:45"
	)
	first := coded.Replace(mail("itinerary", thereAndBack, "2026-12-01T09:12:00"))
	second := coded.Replace(mail("itinerary", newLegs, "2026-12-15T12:00:00"))
	part := coded.Replace(mail("notice", partLegs, "2026-12-15T12:00:00"))
	for _, tc := range []struct {
		name  string
		mails []string
		last  string
		want  []string
	}{
		{"the way home cancelled", []string{first, second}, mail("cancellation", "M2 CUN-YOW 20T12:00>", "2026-12-18T16:30:00"), []string{renewed}},
		{"cancelled, undated", []string{first, second}, mail("cancellation", "M2 CUN-YOW 20T12:00>", ""), []string{renewed}},
		{"cancelled, issued before", []string{first, second}, mail("cancellation", "M2 CUN-YOW 20T12:00>", "2026-12-15T11:00:00"), []string{renewed}},
		{"cancelled, its date alone", []string{first, second}, mail("cancellation", "M2 CUN-YOW 20>", "2026-12-18T16:30:00"), []string{renewed}},
		{"all of it cancelled", []string{first, second}, mail("cancellation", thereAndBack, "2026-12-15T13:00:00"), []string{renewed}},
		{"the way out cancelled", []string{first, part}, mail("cancellation", "M1 YOW-CUN 13T08:00>", "2026-12-18T16:30:00"), []string{partly}},
		{"cancelled as booked", []string{first}, mail("cancellation", "M1 YOW-CUN 13T09:00>", "2026-12-18T16:30:00"), []string{booked}},
		{"a refund, its date alone", []string{first, part}, mail("notice", "M1 YOW-CUN 13>", "2026-12-19T10:00:00"), []string{partly}},
		{"a refund, another date", []string{first, second}, mail("notice", "M1 YOW-CUN 13>", "2026-12-19T10:00:00"), []string{renewed}},
		{"a refund, its number alone", []string{first, part}, mail("notice", "M1 - >", "2026-12-19T10:00:00"), []string{partly}},
		{"a refund, no date", []string{first, part}, mail("notice", "M1 YOW-CUN >", "2026-12-19T10:00:00"), []string{partly}},
		{"a refund for both, no dates", []string{first, second}, mail("notice", "M1 YOW-CUN >, M2 CUN-YOW >", "2026-12-19T10:00:00"), []string{renewed}},
		{"one flight with a time and one without", []string{first, part}, mail("notice", "M1 YOW-CUN 13>, M2 CUN-YOW 20T12:30>", "2026-12-19T10:00:00"),
			[]string{"M8 Ottawa-Cancun 13T15:10, M2 Cancun-Ottawa 20T12:30"}},
		{"a refund, its number and another date", []string{first, second}, mail("notice", "M1 - 13>", "2026-12-19T10:00:00"), []string{renewed}},
		{"another route, with neither number nor date", []string{first}, mail("notice", "? CUN-MID >", "2026-12-19T10:00:00"), []string{booked}},
		{"cancelled, with neither number nor code", []string{first}, strings.Replace(mail("cancellation", "? YOW-CUN 13T09:00>", "2026-12-18T16:30:00"), `"PNR1"`, `""`, 1), []string{booked}},
		{"a flight on a route that is not booked", []string{first}, mail("notice", "M5 CUN-MID 16>", "2026-12-19T10:00:00"), []string{booked, "M5 Cancun-Merida 16"}},
	} {
		for how, said := range map[string]*strings.Replacer{"codes": coded, "cities": cities} {
			t.Run(tc.name+", "+how, func(t *testing.T) {
				tripID := newTrip(t, env, user)
				inTurn(t, env, user, tripID, tc.mails...)
				var before, after string
				state := func(to *string) {
					t.Helper()
					if err := env.Pool.QueryRow(ctx, `SELECT string_agg(concat_ws('|', title, start_time, end_time, price_cents, mail_issued_at, provider, details_json), '; ' ORDER BY created_at)
						FROM bookings WHERE trip_id = $1`, tripID).Scan(to); err != nil {
						t.Fatal(err)
					}
				}
				state(&before)
				for range 2 {
					inTurn(t, env, user, tripID, said.Replace(tc.last))
					got := bookedFlights(t, env, user, tripID)
					for i := range got {
						got[i] = strings.NewReplacer(" (YOW)", "", " (CUN)", "", " (MID)", "").Replace(got[i])
					}
					if !slices.Equal(got, tc.want) {
						t.Errorf("booked %q, want %q", got, tc.want)
					}
				}
				if state(&after); before != after && !strings.HasPrefix(tc.name, "one flight") && len(tc.want) == 1 {
					t.Errorf("was %s\nis %s", before, after)
				}
			})
		}
	}
	for name, mails := range map[string][]string{
		"two receipts":   {mail("notice", "M1 - >", ""), mail("notice", "M2 - >", "")},
		"a cancellation": {mail("cancellation", "M1 - >", "")},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, mails...)
		var n int
		if err := env.Pool.QueryRow(ctx, "SELECT count(*) FROM bookings WHERE trip_id = $1", tripID).Scan(&n); err != nil || n != len(mails) {
			t.Errorf("%s before the itinerary are %d bookings, %v", name, n, err)
		}
	}
	// Such a mail adds who is booked, and not what is of the flight before.
	for _, tc := range []struct {
		name, last    string
		seat, airline bool
	}{
		{"a refund", mail("notice", "M1 YOW-CUN 13>", ""), false, false},
		{"a cancellation", mail("cancellation", "M1 YOW-CUN 13T08:00>", ""), false, false},
		{"a seat on the flight that is booked", mail("notice", "? YOW-CUN 13>", ""), true, false},
		{"a seat fee that names no flight", `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Seat fee","details":{"row":"9"}}`, true, true},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, coded.Replace(flightNotice("PNR1", "Trip", readLegs("? YOW-CUN 13T15:10>13T19:45"), true)),
			strings.Replace(strings.Replace(cities.Replace(tc.last), "{", `{"num_guests":2,`, 1), `"details":{`, `"details":{"seat":"9Z","airline":"Other Air",`, 1))
		var n, guests int
		var details string
		if err := env.Pool.QueryRow(ctx, "SELECT count(*) OVER (), COALESCE(num_guests, 0), details_json::text FROM bookings WHERE trip_id = $1", tripID).Scan(&n, &guests, &details); err != nil {
			t.Fatal(err)
		}
		if n != 1 || guests != 2 || strings.Contains(details, `"M1"`) || strings.Contains(details, "9Z") != tc.seat || strings.Contains(details, "Other Air") != tc.airline {
			t.Errorf("%s: %d bookings, for %d, %s", tc.name, n, guests, details)
		}
	}
	// Under a code with no flight yet, a cancellation is taken as any mail is.
	receipt := newTrip(t, env, user)
	inTurn(t, env, user, receipt, `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Bag fee"}`, mail("cancellation", "M1 YOW-CUN 13T08:00>", ""))
	if got := bookedFlights(t, env, user, receipt); !slices.Equal(got, []string{"M1 YOW-CUN 13T08:00"}) {
		t.Errorf("a receipt and a cancellation are %q", got)
	}
	// With no code to tell by, it may be a companion's flight.
	companion := newTrip(t, env, user)
	for _, legs := range []string{"M1 YOW-CUN 13T08:00>13T12:00", "M8 YOW-CUN 13>"} {
		inTurn(t, env, user, companion, strings.Replace(mail("notice", legs, ""), `"PNR1"`, `""`, 1))
	}
	if got := bookedFlights(t, env, user, companion); len(got) != 2 {
		t.Errorf("two flights with no code are %q", got)
	}
	// When it was issued does not make a change issued before it an old one.
	tripID := newTrip(t, env, user)
	inTurn(t, env, user, tripID, first, part, coded.Replace(mail("notice", "M1 YOW-CUN 13>", "2026-12-19T10:00:00")),
		coded.Replace(mail("notice", "M8 YOW-CUN 13T16:00>13T20:35", "2026-12-18T10:00:00")))
	if got := bookedFlights(t, env, user, tripID); len(got) != 1 || !strings.Contains(got[0], "13T16:00") {
		t.Errorf("booked %q after a change issued before the refund", got)
	}
}

// The app says that a booking was updated only where it says something else now.
func TestIngestBooking_UpdatedOnlyIfItChanged(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	itinerary := func(legs string) string {
		return strings.ReplaceAll(flightMail("PNR1", "Trip", readLegs(legs), true), `"2027-03-"`, `""`)
	}
	notice := func(legs string) string {
		return strings.ReplaceAll(flightNotice("PNR1", "Mail", readLegs(legs), true), `"2027-03-"`, `""`)
	}
	cancelled := func(legs string) string {
		return strings.Replace(notice(legs), `"notice"`, `"cancellation"`, 1)
	}
	with := func(mail, field string) string { return strings.Replace(mail, "{", "{"+field+",", 1) }
	const outbound = "M1 YOW-CUN 13T08:00>13T12:00"
	const hotel = `{"type":"hotel","mail_kind":"itinerary","confirmation_code":"HB1","title":"Hotel Sol","start_time":"2027-03-13T15:00","end_time":"2027-03-20T11:00","timezone":"America/Cancun","details":{"hotel_name":"Hotel Sol"}}`
	for _, tc := range []struct {
		name, first, then string
		want              bool
	}{
		{"the same again", itinerary(thereAndBack), itinerary(thereAndBack), false},
		{"the same again, its airline beside the legs", strings.Replace(itinerary(thereAndBack), `"details":{`, `"details":{"airline":"MA",`, 1), strings.Replace(itinerary(thereAndBack), `"details":{`, `"details":{"airline":"MA",`, 1), false},
		{"by another airline", strings.Replace(itinerary(outbound), `"details":{`, `"details":{"airline":"MA",`, 1), strings.Replace(itinerary(outbound), `"details":{`, `"details":{"airline":"Other Air",`, 1), true},
		{"another number, the date alone", itinerary(thereAndBack), notice("M8 YOW-CUN 13>"), false},
		{"another number, another date alone", itinerary(thereAndBack), notice("M8 YOW-CUN 14>"), false},
		{"one with a time and one without", itinerary(thereAndBack), itinerary("M8 YOW-CUN 13>, M2 CUN-YOW 20T14:00>20T19:00"), true},
		{"both with no time", itinerary(thereAndBack), itinerary("M8 YOW-CUN 13>, M9 CUN-YOW 20>"), false},
		{"both with no date", itinerary(thereAndBack), itinerary("M8 YOW-CUN >, M9 CUN-YOW >"), false},
		{"another number, when it lands alone", itinerary(thereAndBack), notice("M8 YOW-CUN 13>13T15:00"), false},
		{"another number and time", itinerary(thereAndBack), notice("M8 YOW-CUN 13T10:00>"), true},
		{"another number and date, for a date alone", itinerary("M1 YOW-CUN 13>"), notice("M8 YOW-CUN 14>"), false},
		{"a cancellation that gives another", itinerary(thereAndBack), cancelled("M8 YOW-CUN 13T15:10>"), false},
		{"all of it cancelled", itinerary(thereAndBack), cancelled(thereAndBack), false},
		{"another route, with no date", itinerary(thereAndBack), notice("M5 CUN-MID >"), false},
		{"another number and date, no route", itinerary(thereAndBack), notice("M5 - 16>"), false},
		{"the way home, with no date", itinerary(outbound), itinerary("M2 CUN-YOW >"), false},
		{"a refund that gives a price", itinerary(outbound), with(notice("M8 YOW-CUN 13>"), `"price_cents":2500,"currency":"CAD"`), true},
		{"a bag fee that says nothing new", itinerary(outbound), `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Bag fee"}`, false},
		{"a bag fee that says for how many", itinerary(outbound), `{"type":"flight","mail_kind":"notice","confirmation_code":"PNR1","title":"Bag fee","num_guests":2}`, true},
		{"an older mail", issued(itinerary("M1 YOW-CUN 13T10:00>13T14:00"), "2026-12-15T12:00:00"), issued(itinerary(outbound), "2026-12-01T09:00:00"), false},
		{"a hotel again", hotel, strings.Replace(hotel, `"itinerary"`, `"notice"`, 1), false},
		{"a hotel an hour later", hotel, strings.Replace(hotel, "T15:00", "T16:00", 1), true},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, tc.first)
		for i, want := range []bool{tc.want, false} {
			got := pasteBooking(t, env, user, tripID, tc.then)
			if got.WasUpdated != want || got.PreviousBookingId == "" {
				t.Errorf("%s, sent %d times: updated %v, for %q, want %v", tc.name, i+1, got.WasUpdated, got.PreviousBookingId, want)
			}
			aDayLater(t, env, tripID)
		}
	}
}

// A flight that only a cancellation has named, or a mail that does not say when
// it leaves, gives way to an itinerary issued before that mail.
func TestIngestBooking_ACancellationOrRefundBeforeTheItinerary(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const renewed = "M8 YOW-CUN 14T10:00>14T14:35, M9 CUN-YOW 21T15:30>21T20:40"
	for _, tc := range []struct{ kind, legs string }{
		{"cancellation", thereAndBack}, {"cancellation", "M2 CUN-YOW 20T12:00>"}, {"cancellation", "M1 YOW-CUN 13>"}, {"notice", "M1 YOW-CUN 13>"},
	} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID,
			issued(strings.Replace(flightNotice("PNR1", "Mail", readLegs(tc.legs), true), `"notice"`, `"`+tc.kind+`"`, 1), "2026-12-18T16:30:00"),
			issued(flightMail("PNR1", "New itinerary", readLegs(renewed), true), "2026-12-15T12:00:00"))
		if got := bookedFlights(t, env, user, tripID); !slices.Equal(got, []string{"M8 YOW-CUN 14T10:00, M9 CUN-YOW 21T15:30"}) {
			t.Errorf("after a %s of %s booked %q", tc.kind, tc.legs, got)
		}
	}
}

// The parser is told today's date, and gives it for a mail that has none.
func TestIngestBooking_IssuedTodayAtMidnight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	date := today.Format(time.DateOnly)
	for at, want := range map[string]string{date: "09:25", date + "T00:00:00": "09:25", date + "T00:00:01": "08:00"} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, issued(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), at),
			issued(flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 13T09:25>13T13:25"), true), "2026-12-10T09:00:00"))
		if got := bookedFlights(t, env, user, tripID); len(got) != 1 || !strings.Contains(got[0], "13T"+want) {
			t.Errorf("after an itinerary issued %s booked %q, want it at %s", at, got, want)
		}
	}
}

// What was named before a flight was called what it is keeps its name until a
// mail changes the booking, and an item the traveler named keeps it then too.
func TestIngestBooking_ATitleFromBefore(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	coded := strings.NewReplacer(`"YOW"`, `"Ottawa (YOW)"`, `"CUN"`, `"Cancun (CUN)"`)
	itinerary := coded.Replace(flightMail("PNR1", "Booking PNR1: Ottawa to Cancun", readLegs(thereAndBack), true))
	const old, oldHome = "Booking PNR1: Ottawa to Cancun", "Flight Cancun (CUN) → Ottawa (YOW) (M2)"
	for _, mine := range []string{"", "A day in the sun"} {
		tripID := newTrip(t, env, user)
		inTurn(t, env, user, tripID, itinerary)
		for _, sql := range []string{
			"UPDATE bookings SET title = '" + old + "' WHERE trip_id = $1",
			"UPDATE itinerary_items SET title = CASE booking_part WHEN 0 THEN '" + old + "' ELSE '" + oldHome + "' END WHERE trip_id = $1",
		} {
			if _, err := env.Pool.Exec(ctx, sql, tripID); err != nil {
				t.Fatal(err)
			}
		}
		out, home := "Flight Ottawa → Cancun (M1)", "Flight Cancun → Ottawa (M9)"
		if mine != "" {
			home = mine
			if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET title = $2 WHERE trip_id = $1 AND booking_part = 1", tripID, mine); err != nil {
				t.Fatal(err)
			}
		}
		pasteBooking(t, env, user, tripID, coded.Replace(flightNotice("PNR1", "Changed", readLegs("M9 CUN-YOW 21T12:00>21T17:00"), true)))
		wantPlanLines(t, env, tripID, home+" | 1 | 2027-03-21 | 9 | 03-21 17:00 | - | America/Cancun", out+" | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto")
		if got := pasteBooking(t, env, user, tripID, itinerary).Booking.Title; strings.Contains(got, "PNR1") {
			t.Errorf("the booking is called %q", got)
		}
	}
}

// A confirmation code is in no title, whatever is booked, and a booking stored
// with it there is the one its mail is about.
func TestIngestBooking_NoCodeInATitle(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	for mail, want := range map[string]string{
		`{"type":"hotel","confirmation_code":"HB99120","title":"Hotel Sol (HB99120)","start_time":"2027-03-13","end_time":"2027-03-20","timezone":"America/Cancun"}`:                       "Hotel Sol",
		`{"type":"other","confirmation_code":"HB99120","title":"Lounge pass HB99120"}`:                                                                                                     "Lounge pass",
		`{"type":"tour","confirmation_code":"HB99120","provider":"Ruins Co","title":"HB99120","start_time":"2027-03-14T09:00","timezone":"America/Cancun"}`:                                "Ruins Co",
		`{"type":"hotel","confirmation_code":"HB99120","title":"HB99120","start_time":"2027-03-13","timezone":"America/Cancun"}`:                                                           "Hotel",
		`{"type":"car_rental","confirmation_code":"HB99120","title":" ","start_time":"2027-03-13","timezone":"America/Cancun"}`:                                                            "Car rental",
		`{"type":"hotel","confirmation_code":"HB99120","provider":"Book Co","title":"HB99120","start_time":"2027-03-13","timezone":"America/Cancun","details":{"hotel_name":"Hotel Sol"}}`: "Hotel Sol",
		`{"type":"flight","confirmation_code":"HB99120","title":"Receipt HB99120","price_cents":100,"currency":"CAD"}`:                                                                     "Receipt",
	} {
		tripID := newTrip(t, env, user)
		if got := pasteBooking(t, env, user, tripID, mail).Booking.Title; got != want {
			t.Errorf("%s is called %q, want %q", mail, got, want)
		}
		if _, err := env.Pool.Exec(context.Background(), "UPDATE bookings SET title = title || ' HB99120' WHERE trip_id = $1", tripID); err != nil {
			t.Fatal(err)
		}
		pasteBooking(t, env, user, tripID, mail)
		if list, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user}); err != nil || len(list) != 1 {
			t.Errorf("%d bookings of %s, sent again, %v", len(list), mail, err)
		}
	}
}

// A flight ends when it lands, on the clock there, through every later mail.
func TestIngestBooking_WhenAFlightLands(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	mail := func(start, end, details string) string {
		return fmt.Sprintf(`{"type":"flight","confirmation_code":"PNR1","mail_kind":"notice","timezone":"America/Halifax","start_time":%q,"end_time":%q,"details":{%s}}`, start, end, details)
	}
	const flight = `"flight_number":"M1","departure_airport":"YHZ","arrival_airport":"CUN"`
	const lands = flight + `,"arrival_timezone":"America/Cancun"`
	leg := func(departs, arrives string) string {
		return lands + fmt.Sprintf(`,"legs":[{%s,"departure_time":%q,"departure_timezone":"America/Halifax","arrival_time":%q}]`, lands, departs, arrives)
	}
	tripID := newTrip(t, env, user)
	for _, tc := range []struct {
		name string
		mail string
		want string // when it lands, in UTC; "" if not known
	}{
		{"booked", mail("2027-03-10T08:00", "2027-03-10T11:30", lands), "2027-03-10T16:30:00Z"},
		{"a seat, with no arrival", mail("2027-03-10T08:00", "", flight), "2027-03-10T16:30:00Z"},
		{"a delay", mail("2027-03-10T10:00", "2027-03-10T13:45", lands), "2027-03-10T18:45:00Z"},
		{"a delay that says no zone", mail("2027-03-10T11:00", "2027-03-10T14:45", flight), "2027-03-10T19:45:00Z"},
		{"to an airport whose zone it does not say", mail("2027-03-10T11:00", "2027-03-10T15:00", `"flight_number":"M1","departure_airport":"YHZ","arrival_airport":"CZM"`), "2027-03-10T19:45:00Z"},
		{"a new departure alone", mail("2027-03-10T12:00", "", flight), ""},
		{"listed as a leg", mail("2027-03-10T12:00", "", leg("2027-03-10T12:00:00", "2027-03-10T15:30:00")), "2027-03-10T20:30:00Z"},
		{"no longer listed as a leg", mail("2027-03-10T12:00:00", "2027-03-10T15:30:00", lands), "2027-03-10T20:30:00Z"},
		{"a later leg", mail("2027-03-11T23:00", "", leg("2027-03-11T23:00", "2027-03-12T02:30")), "2027-03-12T07:30:00Z"},
	} {
		if pasteBooking(t, env, user, tripID, tc.mail).WasUpdated && tc.name == "no longer listed as a leg" {
			t.Errorf("%s: it is news", tc.name)
		}
		aDayLater(t, env, tripID)
		if pasteBooking(t, env, user, tripID, tc.mail).WasUpdated {
			t.Errorf("%s: sent again, it is news", tc.name)
		}
		for _, table := range []string{"bookings", "itinerary_items"} {
			var ends pgtype.Timestamptz
			if err := env.Pool.QueryRow(context.Background(), "SELECT end_time FROM "+table+" WHERE trip_id = $1", tripID).Scan(&ends); err != nil {
				t.Fatal(err)
			}
			got := ""
			if ends.Valid {
				got = ends.Time.UTC().Format(time.RFC3339)
			}
			if got != tc.want {
				t.Errorf("%s: %s lands %q, want %q", tc.name, table, got, tc.want)
			}
		}
	}
}

// A long journey told again as one flight still lands when its flights say.
func TestIngestBooking_ALongJourneyToldAsOneFlight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const (
		start    = `"type":"flight","confirmation_code":"PNR1","timezone":"America/Halifax","start_time":"2027-07-10T08:00:00","end_time":"2027-07-12T01:00:00"`
		ends     = `"departure_airport":"YHZ","arrival_airport":"BKK","arrival_timezone":"Asia/Bangkok"`
		whole    = `{` + start + `,"mail_kind":"notice","details":{` + ends + `}}`
		wholeLeg = `{` + start + `,"mail_kind":"notice","details":{` + ends + `,"legs":[{` + ends + `,"departure_time":"2027-07-10T08:00:00","departure_timezone":"America/Halifax","arrival_time":"2027-07-12T01:00:00"}]}}`
		flights  = `{` + start + `,"mail_kind":"itinerary","details":{"legs":[
			{"flight_number":"M1","departure_airport":"YHZ","arrival_airport":"YYZ","departure_time":"2027-07-10T08:00:00","departure_timezone":"America/Halifax","arrival_time":"2027-07-10T09:30:00","arrival_timezone":"America/Toronto"},
			{"flight_number":"M2","departure_airport":"YYZ","arrival_airport":"HKG","departure_time":"2027-07-10T14:00:00","departure_timezone":"America/Toronto","arrival_time":"2027-07-11T17:00:00","arrival_timezone":"Asia/Hong_Kong"},
			{"flight_number":"M3","departure_airport":"HKG","arrival_airport":"BKK","departure_time":"2027-07-11T23:00:00","departure_timezone":"Asia/Hong_Kong","arrival_time":"2027-07-12T01:00:00","arrival_timezone":"Asia/Bangkok"}]}}`
	)
	for name, mails := range map[string][]string{
		"alone": {whole}, "alone, as a leg": {wholeLeg}, "after its flights": {flights, whole}, "after its flights, as a leg": {flights, wholeLeg},
	} {
		tripID := newTrip(t, env, user)
		for _, mail := range mails {
			pasteBooking(t, env, user, tripID, mail)
			aDayLater(t, env, tripID)
		}
		var ends, last time.Time
		if err := env.Pool.QueryRow(context.Background(), "SELECT i.end_time, t.end_date FROM itinerary_items i JOIN trips t ON t.id = i.trip_id WHERE t.id = $1", tripID).Scan(&ends, &last); err != nil {
			t.Fatal(err)
		}
		if got := ends.UTC().Format(time.RFC3339) + " " + last.Format(time.DateOnly); got != "2027-07-11T18:00:00Z 2027-07-12" {
			t.Errorf("%s: lands, and the trip ends, %s", name, got)
		}
	}
}

// A seat's price is not that of the flights, even where it came first.
func TestIngestBooking_WhatANoticeCosts(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "price").ID
	tripID := newTrip(t, env, user)
	mail := func(kind string, cents int) string {
		return fmt.Sprintf(`{"type":"flight","mail_kind":%q,"confirmation_code":"PNR1","price_cents":%d,"currency":"CAD","timezone":"America/Toronto","start_time":"2027-03-13T06:10:00","details":{"flight_number":"AC1","departure_airport":"YOW","arrival_airport":"CUN"}}`, kind, cents)
	}
	for _, tc := range []struct {
		kind        string
		cents, want int64
	}{
		{"notice", 2500, 2500}, {"notice", 431855, 431855}, {"notice", 2500, 431855}, {"cancellation", 2500, 431855},
		{"itinerary", 420000, 420000},
	} {
		if got := pasteBooking(t, env, user, tripID, mail(tc.kind, int(tc.cents))).Booking.GetPriceCents(); got != tc.want {
			t.Errorf("after the %s of %d: %d, want %d", tc.kind, tc.cents, got, tc.want)
		}
		aDayLater(t, env, tripID)
	}
}
