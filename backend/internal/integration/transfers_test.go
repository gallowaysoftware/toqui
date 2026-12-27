//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	"github.com/gallowaysoftware/toqui/backend/internal/places"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

const (
	shuttleOut  = `"pickup_location":"Cancun Airport T4","dropoff_location":"Hacienda Tres Ceibas","pickup_time":"2027-03-13T12:40","flight_number":"MA1812"`
	shuttleHome = `"pickup_location":"Hacienda Tres Ceibas lobby","dropoff_location":"Cancun Airport","pickup_time":"2027-03-21T10:15","flight_number":"MA1813"`

	toHotel   = "Transfer Cancun Airport T4 → Hacienda Tres Ceibas"
	toAirport = "Transfer Hacienda Tres Ceibas lobby → Cancun Airport"
	outLine   = toHotel + " | 0 | 2027-03-13 | 1 | 03-13 17:40 | - | America/Cancun"
	homeLine  = toAirport + " | 1 | 2027-03-21 | 9 | 03-21 15:15 | - | America/Cancun"
)

// shuttle is a mail about a transfer: top are its fields, details its details.
func shuttle(top, details string) string {
	return fmt.Sprintf(`{"type":"transfer","confirmation_code":"RS-553901","provider":"Riviera Shuttle Co.","title":"Private transfer voucher",
		"timezone":"America/Cancun","mail_kind":"itinerary",%s"details":{"operator":"Riviera Shuttle Co.","vehicle_type":"Van","num_passengers":5,%s}}`, top, details)
}

var shuttleVoucher = shuttle(`"start_time":"2027-03-13T12:40","price_cents":340000,"currency":"MXN","num_guests":5,`,
	shuttleOut+`,"trips":[{`+shuttleOut+`},{`+shuttleHome+`}]`)

func uncoded(mail string) string {
	return strings.Replace(mail, `"confirmation_code":"RS-553901",`, "", 1)
}

func notice(mail string) string { return strings.Replace(mail, `"itinerary"`, `"notice"`, 1) }

func transfersOn(t *testing.T, env *TestEnv, userID, tripID uuid.UUID) []dbgen.Booking {
	t.Helper()
	list, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: userID})
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(list, func(b dbgen.Booking) bool { return b.Type != "transfer" })
}

func TestIngestBooking_BothTripsOfATransfer(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, queries := context.Background(), dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent").ID
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, shuttleVoucher)
	for range 2 {
		wantPlanLines(t, env, tripID, outLine, homeLine)
		if got := tripState(t, env, tripID); !strings.HasPrefix(got, "2027-03-13 to 2027-03-21") {
			t.Errorf("trip is %s", got)
		}
		if again := pasteBooking(t, env, user, tripID, shuttleVoucher); again.WasUpdated || again.PreviousBookingId == "" {
			t.Errorf("sent again: updated %v, previous %q", again.WasUpdated, again.PreviousBookingId)
		}
	}
	list := transfersOn(t, env, user, tripID)
	if len(list) != 1 || len(booking.TransferTrips(list[0])) != 2 || list[0].DepartureLocation.String != "Cancun Airport T4" || list[0].ArrivalLocation.String != "Hacienda Tres Ceibas" {
		t.Fatalf("booked: %v", list)
	}

	tr, err := queries.GetTripByID(ctx, dbgen.GetTripByIDParams{ID: tripID, UserID: user})
	if err != nil {
		t.Fatal(err)
	}
	items, err := queries.ListItineraryItemsByTrip(ctx, tripID)
	if err != nil {
		t.Fatal(err)
	}
	ics := strings.ReplaceAll(handlers.GenerateICS(&tr, items, list, today), "\r\n ", "")
	if n := strings.Count(ics, "BEGIN:VEVENT"); n != 2 {
		t.Errorf("%d events:\n%s", n, ics)
	}
	for _, want := range []string{"DTSTART:20270313T174000Z\r\nSUMMARY:" + toHotel, "DTSTART:20270321T151500Z\r\nSUMMARY:" + toAirport} {
		if !strings.Contains(ics, want) {
			t.Errorf("calendar has no %q:\n%s", want, ics)
		}
	}

	unplaced, err := places.NewPGStore(env.Pool).Unplaced(ctx, tripID)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, item := range unplaced {
		for _, q := range places.Candidates(item) {
			asked = append(asked, q.Text)
		}
	}
	if want := []string{"Cancun Airport T4", "Hacienda Tres Ceibas lobby"}; !slices.Equal(asked, want) {
		t.Errorf("places asked for: %q, want %q", asked, want)
	}
}

func TestIngestBooking_LaterMailsAboutATransfer(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	line := func(title string, part int, date, start string) string {
		at, err := time.Parse("2006-01-02 15:04", "2027-"+date+" "+start)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%s | %d | 2027-%s | %d | %s | - | America/Cancun", title, part, date, at.Day()-12, at.Add(5*time.Hour).Format("01-02 15:04"))
	}
	oneWay := shuttle(`"start_time":"2027-03-13T12:40",`, shuttleOut)
	wayBack := shuttle(`"start_time":"2027-03-21T10:15",`, shuttleHome)
	const (
		toRuins   = `"pickup_location":"Hacienda Tres Ceibas","dropoff_location":"Chichen Itza","pickup_time":"2027-03-15T08:00"`
		ruinsLine = "Transfer Hacienda Tres Ceibas → Chichen Itza | 1 | 2027-03-15 | 3 | 03-15 13:00 | - | America/Cancun"
	)
	const single = "Private transfer voucher | 0 | 2027-03-13 | 1 | 03-13 17:40 | - | America/Cancun"
	for _, tc := range []struct {
		name  string
		mails []string
		want  []string
	}{
		{"the way back at another time", []string{shuttleVoucher, notice(shuttle(`"start_time":"2027-03-21T09:30",`, `"pickup_location":"Hacienda Tres Ceibas"`))},
			[]string{outLine, line(toAirport, 1, "03-21", "09:30")}},
		{"by its date alone", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-21T09:30"`))},
			[]string{outLine, line(toAirport, 1, "03-21", "09:30")}},
		{"by its flight, on another day", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-20T09:30","flight_number":"MA 1813"`))},
			[]string{outLine, line(toAirport, 1, "03-20", "09:30")}},
		{"by its place, on a day nearer the other's", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-14T09:30","pickup_location":"Hacienda Tres Ceibas lobby"`))},
			[]string{outLine, line(toAirport, 1, "03-14", "09:30")}},
		{"with no code", []string{shuttleVoucher, uncoded(notice(shuttle("", `"pickup_time":"2027-03-21T09:30","pickup_location":"Hacienda Tres Ceibas lobby"`)))},
			[]string{outLine, line(toAirport, 1, "03-21", "09:30")}},
		{"the way out at another time and terminal", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-13T14:00","pickup_location":"Cancún Airport T3"`))},
			[]string{line("Transfer Cancún Airport T3 → Hacienda Tres Ceibas", 0, "03-13", "14:00"), homeLine}},
		{"each in turn", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-13T14:00"`)), notice(shuttle("", `"pickup_time":"2027-03-21T11:00"`))},
			[]string{line(toHotel, 0, "03-13", "14:00"), line(toAirport, 1, "03-21", "11:00")}},
		{"the way back moved ahead of the way out", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-13T08:00","pickup_location":"Hacienda Tres Ceibas lobby"`))},
			[]string{line(toHotel, 1, "03-13", "12:40"), line(toAirport, 0, "03-13", "08:00")}},
		{"a receipt with its own date", []string{shuttleVoucher, notice(shuttle(`"start_time":"2027-01-10",`, `"vehicle_type":"Van"`))}, []string{outLine, homeLine}},
		{"a mail with neither time nor place", []string{shuttleVoucher, notice(shuttle("", `"driver_name":"Pedro"`))}, []string{outLine, homeLine}},
		{"a cancellation of the way back", []string{shuttleVoucher, strings.Replace(shuttle(`"start_time":"2027-01-10T09:00",`, `"flight_number":"MA1813"`), "itinerary", "cancellation", 1)},
			[]string{outLine, homeLine}},
		{"the way back again, with no code and over a week after the way out", []string{uncoded(shuttleVoucher), uncoded(wayBack)}, []string{outLine, homeLine}},
		{"one way, and then the other", []string{oneWay, wayBack}, []string{outLine, homeLine}},
		{"the other, and then the one", []string{wayBack, oneWay}, []string{outLine, homeLine}},
		{"one way, and then both", []string{oneWay, shuttleVoucher}, []string{outLine, homeLine}},
		{"one way at another time", []string{oneWay, shuttle(`"start_time":"2027-03-13T14:00",`, `"pickup_location":"Cancun Airport"`)},
			[]string{line("Private transfer voucher", 0, "03-13", "14:00")}},
		{"one way with only its date", []string{oneWay, shuttle(`"start_time":"2027-03-13",`, `"pickup_location":"Cancun Airport"`)}, []string{single}},
		{"one way with only another date", []string{oneWay, shuttle(`"start_time":"2027-03-14",`, `"pickup_location":"Cancun Airport"`)},
			[]string{"Private transfer voucher | 0 | 2027-03-14 | 1 | 03-14 05:00 | - | America/Cancun"}},
		{"other days, and the times to follow", []string{shuttleVoucher, strings.NewReplacer("03-13T12:40", "03-14", "03-21T10:15", "03-22", "Hacienda Tres Ceibas", "Hotel Sol").Replace(shuttleVoucher)},
			[]string{"Transfer Cancun Airport T4 → Hotel Sol | 0 | 2027-03-14 | 1 | - | - | -", "Transfer Hotel Sol lobby → Cancun Airport | 1 | 2027-03-22 | 9 | - | - | -"}},
		{"the way back on another day, and its time to follow", []string{shuttleVoucher, notice(shuttle("", `"pickup_time":"2027-03-20","pickup_location":"Hacienda Tres Ceibas"`))},
			[]string{outLine, toAirport + " | 1 | 2027-03-20 | 8 | - | - | -"}},
		{"the way out again and a day trip", []string{shuttleVoucher, shuttle("", shuttleOut+`,"trips":[{`+shuttleOut+`},{`+toRuins+`}]`)},
			[]string{outLine, strings.Replace(homeLine, "| 1 |", "| 2 |", 1), ruinsLine}},
		{"one way with only a date, twice", []string{shuttle(`"start_time":"2027-03-13",`, `"vehicle_type":"Van"`), shuttle(`"start_time":"2027-03-13",`, `"vehicle_type":"Van"`)},
			[]string{line("Private transfer voucher", 0, "03-13", "00:00")}},
		{"an older mail about both", []string{issued(notice(shuttle("", `"pickup_time":"2027-03-21T09:30","pickup_location":"Hacienda Tres Ceibas lobby"`)), "2027-01-05T10:00:00Z"), issued(shuttleVoucher, "2027-01-02T10:00:00Z")},
			[]string{outLine, line(toAirport, 1, "03-21", "09:30")}},
		{"a voucher that corrects the zone", []string{strings.Replace(shuttleVoucher, "America/Cancun", "America/Los_Angeles", 1), shuttleVoucher}, []string{outLine, homeLine}},
		{"a guessed zone, and then the voucher", []string{strings.Replace(wayBack, "America/Cancun", "Europe/Paris", 1), shuttleVoucher, shuttleVoucher}, []string{outLine, homeLine}},
		{"the voucher, and then a guessed zone", []string{shuttleVoucher, strings.Replace(wayBack, "America/Cancun", "Europe/Paris", 1)}, []string{outLine, homeLine}},
		{"passengers in words, and then a change", []string{strings.Replace(shuttleVoucher, `"num_passengers":5`, `"num_passengers":"5 people"`, 1), notice(shuttle("", `"pickup_time":"2027-03-21T09:30"`))},
			[]string{outLine, line(toAirport, 1, "03-21", "09:30")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, mail := range tc.mails {
				pasteBookingOn(t, env, time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC), user, tripID, mail)
			}
			wantPlanLines(t, env, tripID, tc.want...)
			list := transfersOn(t, env, user, tripID)
			if len(list) != 1 {
				t.Fatalf("%d bookings", len(list))
			}
			if tc.mails[0] == shuttleVoucher && list[0].PriceCents.Int64 != 340000 {
				t.Errorf("price is %d", list[0].PriceCents.Int64)
			}
		})
	}
}

// Each item stays with its trip, whether a voucher is issued again or is for
// other rides under the same code.
func TestIngestBooking_ATransferVoucherIssuedAgain(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, shuttleVoucher)
	if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET title = 'Van ' || booking_part, description = 'note ' || booking_part WHERE trip_id = $1", tripID); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, env, user, tripID, shuttle("", `"trips":[{"pickup_location":"Hacienda Tres Ceibas","dropoff_location":"Chichen Itza","pickup_time":"2027-03-15T08:00"},
		{"pickup_location":"Chichen Itza","dropoff_location":"Hacienda Tres Ceibas","pickup_time":"2027-03-15T17:00"}]`))
	dayTrip := []string{
		"Transfer Chichen Itza → Hacienda Tres Ceibas | 2 | 2027-03-15 | %d | 03-15 22:00 | - | America/Cancun",
		"Transfer Hacienda Tres Ceibas → Chichen Itza | 1 | 2027-03-15 | %d | 03-15 13:00 | - | America/Cancun",
	}
	onDay := func(lines []string, day int) []string {
		var out []string
		for _, l := range lines {
			out = append(out, fmt.Sprintf(l, day))
		}
		return out
	}
	wantPlanLines(t, env, tripID, append(onDay(dayTrip, 3),
		"Van 0 | 0 | 2027-03-13 | 1 | 03-13 17:40 | - | America/Cancun",
		"Van 1 | 3 | 2027-03-21 | 9 | 03-21 15:15 | - | America/Cancun")...)
	again := strings.NewReplacer("03-13T", "03-14T", "03-21T", "03-22T", "Hacienda Tres Ceibas", "Hotel Sol").Replace(shuttleVoucher)
	for range 2 {
		pasteBooking(t, env, user, tripID, again)
		wantPlanLines(t, env, tripID, append(onDay(dayTrip, 2),
			"Van 0 | 0 | 2027-03-14 | 1 | 03-14 17:40 | - | America/Cancun",
			"Van 1 | 3 | 2027-03-22 | 9 | 03-22 15:15 | - | America/Cancun")...)
	}
	var notes string
	if err := env.Pool.QueryRow(ctx, "SELECT string_agg(description, ', ' ORDER BY booking_part) FROM itinerary_items WHERE trip_id = $1 AND title LIKE 'Van%'", tripID).Scan(&notes); err != nil || notes != "note 0, note 1" {
		t.Errorf("notes: %q, %v", notes, err)
	}
	if b := transfersOn(t, env, user, tripID)[0]; b.ArrivalLocation.String != "Hotel Sol" {
		t.Errorf("goes to %q", b.ArrivalLocation.String)
	}
}

// Two one-way transfers that nothing says are one booking stay two.
func TestIngestBooking_TransfersWithNoCodeInCommon(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	out := uncoded(shuttle("", shuttleOut))
	home := uncoded(strings.Replace(shuttle("", strings.Replace(shuttleHome, "03-21", "03-16", 1)), voucher, "Return transfer", 1))
	for _, mail := range []string{out, home, out, home} {
		pasteBooking(t, env, user, tripID, mail)
	}
	wantPlanLines(t, env, tripID,
		"Private transfer voucher | 0 | 2027-03-13 | 1 | 03-13 17:40 | - | America/Cancun",
		"Return transfer | 0 | 2027-03-16 | 4 | 03-16 15:15 | - | America/Cancun")
}

// What the parser made of the voucher before it was asked for each trip: one
// trip's pickup, or a mix of the two, and no start.
func TestIngestBooking_ATransferStoredBeforeTripsWere(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	for name, details := range map[string]string{
		"the way out": `{"operator":"Riviera Shuttle Co.","pickup_time":"2027-03-13T12:40","vehicle_type":"Van","flight_number":"MA1812","num_passengers":5,"pickup_location":"Cancun Airport T4","dropoff_location":"Hacienda Tres Ceibas"}`,
		"a mix":       `{"operator":"Riviera Shuttle Co.","pickup_time":"2027-03-21T10:15","vehicle_type":"Van","flight_number":"MA1812","num_passengers":5,"pickup_location":"Hacienda Tres Ceibas lobby"}`,
	} {
		for _, part := range []string{"0", "NULL"} {
			t.Run(name+", part "+part, func(t *testing.T) {
				tripID := newTrip(t, env, user)
				pasteBooking(t, env, user, tripID, cancunTransfer)
				if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET details_json = $2 WHERE trip_id = $1", tripID, details); err != nil {
					t.Fatal(err)
				}
				if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET booking_part = "+part+" WHERE trip_id = $1", tripID); err != nil {
					t.Fatal(err)
				}
				pasteBooking(t, env, user, tripID, cancunResort)
				if got := planLines(t, env, tripID); !slices.ContainsFunc(got, func(l string) bool {
					return strings.HasPrefix(l, voucher) && strings.HasSuffix(l, "| - | 0 | - | - | -")
				}) {
					t.Errorf("another mail changed it: %q", got)
				}
				deleteBooking(t, env, user, bookingID(t, env, tripID, "HTC-88204417"))
				pasteBooking(t, env, user, tripID, shuttleVoucher)
				wantPlanLines(t, env, tripID, outLine, homeLine)
			})
		}
	}
}

func TestIngestBooking_OneWayTransferStartsAtItsPickup(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	for name, mail := range map[string]string{
		"only a pickup time":            shuttle("", shuttleOut),
		"a list of one":                 shuttle("", `"trips":[{`+shuttleOut+`}]`),
		"a start with only its date":    shuttle(`"start_time":"2027-03-13",`, shuttleOut),
		"the date apart from the time":  shuttle(`"start_time":"2027-03-13",`, `"pickup_time":"12:40"`),
		"a pickup time with its offset": shuttle("", `"pickup_time":"2027-03-13T17:40:00Z"`),
	} {
		t.Run(name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for i := range 2 {
				if got := pasteBooking(t, env, user, tripID, mail); got.WasUpdated {
					t.Errorf("mail %d changed the booking", i+1)
				}
				wantPlanLines(t, env, tripID, voucher+" | 0 | 2027-03-13 | 1 | 03-13 17:40 | - | America/Cancun")
			}
		})
	}
}

func TestIngestBooking_TransferTripsAsParsed(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	both := func(out, home string) string { return `"trips":[{` + out + `},{` + home + `}]` }
	for _, tc := range []struct {
		name, mail string
		want       []string
	}{
		{"in the wrong order", shuttle(`"start_time":"2027-03-13T12:40",`, both(shuttleHome, shuttleOut)), []string{outLine, homeLine}},
		{"only the further trip listed", shuttle(`"start_time":"2027-03-13T12:40",`, shuttleOut+`,"trips":[{`+shuttleHome+`}]`), []string{outLine, homeLine}},
		{"an end that is the way back's", shuttle(`"start_time":"2027-03-13T12:40","end_time":"2027-03-21T13:55",`, both(shuttleOut, shuttleHome)), []string{outLine, homeLine}},
		{"an end of its own", shuttle(`"start_time":"2027-03-13T12:40","end_time":"2027-03-13T13:40",`, both(shuttleOut, shuttleHome)),
			[]string{strings.Replace(outLine, "| - |", "| 03-13 18:40 |", 1), homeLine}},
		{"no zone: the dates, and no times", strings.Replace(shuttle("", both(shuttleOut, shuttleHome)), `"timezone":"America/Cancun",`, "", 1),
			[]string{toHotel + " | 0 | 2027-03-13 | 1 | - | - | -", toAirport + " | 1 | 2027-03-21 | 9 | - | - | -"}},
		{"dates with no time", shuttle(`"start_time":"2027-03-13",`, both(strings.Replace(shuttleOut, "T12:40", "", 1), strings.Replace(shuttleHome, "T10:15", "", 1))),
			[]string{toHotel + " | 0 | 2027-03-13 | 1 | - | - | -", toAirport + " | 1 | 2027-03-21 | 9 | - | - | -"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for range 2 {
				pasteBooking(t, env, user, tripID, uncoded(tc.mail))
				wantPlanLines(t, env, tripID, tc.want...)
			}
		})
	}
}

func TestTransferTrips_WhatTheTravelerDoes(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	ctx := auth.ContextWithUserID(context.Background(), user)
	remind := notice(shuttle("", `"pickup_time":"2027-03-21T09:30"`))

	t.Run("an edit of the booking is one of its first trip, and closes it", func(t *testing.T) {
		tripID := newTrip(t, env, user)
		pasteBooking(t, env, user, tripID, shuttleVoucher)
		id := bookingID(t, env, tripID, "RS-553901")
		if _, err := bookingHandler(env, "").UpdateBooking(ctx, connect.NewRequest(&toquiv1.UpdateBookingRequest{
			Id: id, DepartureLocation: "Gate 3", StartTime: timestamppb.New(time.Date(2027, 3, 14, 13, 0, 0, 0, time.UTC)),
		})); err != nil {
			t.Fatal(err)
		}
		pasteBooking(t, env, user, tripID, remind)
		wantPlanLines(t, env, tripID, "Transfer Gate 3 → Hacienda Tres Ceibas | 0 | 2027-03-14 | 1 | 03-14 13:00 | - | America/Cancun", strings.Replace(homeLine, "| 9 |", "| 8 |", 1))

		other := newTrip(t, env, user)
		if _, err := bookingHandler(env, "").LinkBookingToTrip(ctx, connect.NewRequest(&toquiv1.LinkBookingToTripRequest{BookingId: id, TripId: other.String()})); err != nil {
			t.Fatal(err)
		}
		wantPlanLines(t, env, tripID)
		wantPlanLines(t, env, other, "Transfer Gate 3 → Hacienda Tres Ceibas | 0 | 2027-03-14 | 1 | 03-14 13:00 | - | America/Cancun", strings.Replace(homeLine, "| 9 |", "| 8 |", 1))
	})
	t.Run("a deleted item stays deleted, and a name given stays", func(t *testing.T) {
		tripID := newTrip(t, env, user)
		pasteBooking(t, env, user, tripID, shuttleVoucher)
		if _, err := env.Pool.Exec(ctx, "DELETE FROM itinerary_items WHERE trip_id = $1 AND booking_part = 0", tripID); err != nil {
			t.Fatal(err)
		}
		if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET title = 'Van home' WHERE trip_id = $1", tripID); err != nil {
			t.Fatal(err)
		}
		pasteBooking(t, env, user, tripID, shuttle("", strings.Replace(shuttleHome, "lobby", "gate", 1)))
		wantPlanLines(t, env, tripID, "Van home | 1 | 2027-03-21 | 9 | 03-21 15:15 | - | America/Cancun")
	})
}

func TestIngestBooking_BothTripsReadIntoLastYear(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	// The way back is after the trip's last day, and so is no reason of its own.
	from, to := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 16, 0, 0, 0, 0, time.UTC)
	tr, err := trip.NewService(env.Pool).Create(context.Background(), user, "March break", "", &from, &to)
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"2027-", "2027-03-13"} {
		pasteBooking(t, env, user, tr.ID, strings.ReplaceAll(shuttleVoucher, wrong, strings.Replace(wrong, "2027", "2026", 1)))
		wantPlanLines(t, env, tr.ID, outLine, homeLine)
	}
	to = to.AddDate(0, 0, 5)
	if tr, err = trip.NewService(env.Pool).Create(context.Background(), user, "March break", "", &from, &to); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, env, user, tr.ID, strings.ReplaceAll(shuttleVoucher, "2027-03-21", "2026-03-21"))
	wantPlanLines(t, env, tr.ID, outLine, homeLine)
}

// Where a transfer picks up can be a home: whoever has the link reads only that
// there is one, and the traveler all of it.
func TestSharedView_SaysNotWhereATransferGoes(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, queries := context.Background(), dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent").ID
	tripID := newTrip(t, env, user)
	home := strings.NewReplacer("Cancun Airport T4", "12 Elm Street", "RS-553901", "RS-2", voucher, "Pickup at 12 Elm Street", "Riviera Shuttle Co.", "Elm Cars")
	pasteBooking(t, env, user, tripID, shuttleVoucher)
	pasteBooking(t, env, user, tripID, home.Replace(shuttle("", shuttleOut)))
	pasteBooking(t, env, user, tripID, cancunResort)
	// An item whose type is another than its booking's, and one whose booking is gone.
	if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET type = 'activity', description = 'Ring at 12 Elm Street' WHERE trip_id = $1 AND booking_part = 1", tripID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET booking_id = NULL WHERE trip_id = $1 AND title LIKE 'Pickup at%'", tripID); err != nil {
		t.Fatal(err)
	}

	tripSvc := trip.NewService(env.Pool)
	token, _, err := tripSvc.EnableSharing(ctx, user, tripID)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handlers.NewSharedHandler(tripSvc, nil, "http://localhost").WithBookingService(booking.NewService(env.Pool, nil)).
		HandlePublicView(rec, httptest.NewRequest(http.MethodGet, "/shared/"+token, nil))
	body := rec.Body.String()
	if n := strings.Count(body, `{"title":"Transfer","type":"transfer"}`); rec.Code != http.StatusOK || n != 3 {
		t.Errorf("%d, %d bare transfers:\n%s", rec.Code, n, body)
	}
	for _, place := range []string{"Elm", "Airport", "lobby"} {
		if strings.Contains(body, place) {
			t.Errorf("the public view says %q:\n%s", place, body)
		}
	}
	if !strings.Contains(body, `"title":"`+hotel+`"`) {
		t.Errorf("the hotel is gone too:\n%s", body)
	}
	if got := strings.Join(planLines(t, env, tripID), "\n"); !strings.Contains(got, toHotel) || !strings.Contains(got, "Pickup at 12 Elm Street") {
		t.Errorf("the traveler's own plan:\n%s", got)
	}
}

// Answers the live model gave.
func TestIngestBooking_TransferMailsAsTheModelReadsThem(t *testing.T) {
	const (
		// "Voucher RS-553901. Your return pickup on 21/03 is now at 11:00 at the hotel lobby (was 10:15)."
		changedReturn = `{"type":"transfer","confirmation_code":"RS-553901","provider":"Riviera Shuttle Co.","title":"Return pickup rescheduled to 11:00","start_time":"2027-03-21T11:00:00","end_time":"","address":"","departure_location":"","arrival_location":"","num_guests":0,"price_cents":0,"currency":"","timezone":"Europe/Paris","details":{"operator":"Riviera Shuttle Co.","pickup_location":"Hotel lobby","pickup_time":"2027-03-21T11:00:00","trips":[{"pickup_location":"Hotel lobby","pickup_time":"2027-03-21T11:00:00"}]},"mail_kind":"notice","issued_at":""}`
		// "Your arrival transfer on 13/03 has been cancelled. Your return on 21/03 at 10:15 is not affected."
		cancelledArrival = `{"type":"transfer","confirmation_code":"RS-553901","provider":"","title":"Cancelled: Arrival transfer","start_time":"2027-03-21T10:15:00","end_time":"","address":"","departure_location":"","arrival_location":"","num_guests":0,"price_cents":0,"currency":"","timezone":"","details":{"operator":"","vehicle_type":"","pickup_location":"","dropoff_location":"","pickup_time":"2027-03-21T10:15:00","num_passengers":0,"driver_name":"","flight_number":"","trips":[{"pickup_location":"","dropoff_location":"","pickup_time":"2027-03-21T10:15:00","flight_number":"","driver_name":""}]},"mail_kind":"cancellation","issued_at":""}`
		// "Return transfer 20 March 2027, pickup time will be sent the day before."
		returnWithNoTime = `{"type":"transfer","confirmation_code":"SH-9","provider":"","title":"Cancun Airport to Hotel Sol shuttle","start_time":"2027-03-13T13:00:00","end_time":"","address":"","departure_location":"Cancun Airport","arrival_location":"Hotel Sol","num_guests":0,"price_cents":0,"currency":"","timezone":"","details":{"operator":"","vehicle_type":"Shuttle","pickup_location":"Cancun Airport","dropoff_location":"Hotel Sol","pickup_time":"2027-03-13T13:00:00","num_passengers":0,"trips":[{"pickup_location":"Cancun Airport","dropoff_location":"Hotel Sol","pickup_time":"2027-03-13T13:00:00"},{"pickup_location":"Hotel Sol","dropoff_location":"Cancun Airport","pickup_time":"2027-03-20"}]},"mail_kind":"","issued_at":""}`
		sentLater        = `{"type":"transfer","confirmation_code":"SH-9","timezone":"America/Cancun","mail_kind":"notice",
			"details":{"pickup_location":"Hotel Sol","pickup_time":"2027-03-20T09:30:00"}}`
		solOut  = "Transfer Cancun Airport → Hotel Sol | 0 | 2027-03-13 | 1 | "
		solHome = "Transfer Hotel Sol → Cancun Airport | 1 | 2027-03-20 | 8 | "
	)
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	onZone := func(mail, zone string) string {
		return strings.Replace(mail, `"timezone":""`, `"timezone":"`+zone+`"`, 1)
	}
	changedLine := strings.Replace(homeLine, "15:15", "16:00", 1)
	for _, tc := range []struct {
		name, title, zone string
		mails, want       []string
	}{
		{"the way back changed", voucher, "America/Cancun", []string{shuttleVoucher, changedReturn}, []string{outLine, changedLine}},
		{"the way back changed, alone", voucher, "America/Cancun", []string{shuttle("", shuttleHome), changedReturn},
			[]string{voucher + " | 0 | 2027-03-21 | 1 | 03-21 16:00 | - | America/Cancun"}},
		{"the way out cancelled", voucher, "America/Cancun", []string{shuttleVoucher, cancelledArrival}, []string{outLine, homeLine}},
		{"no time for the way back, nor a zone", "Cancun Airport to Hotel Sol shuttle", "", []string{returnWithNoTime}, []string{solOut + "- | - | -", solHome + "- | - | -"}},
		{"no time for the way back", "Cancun Airport to Hotel Sol shuttle", "America/Cancun", []string{onZone(returnWithNoTime, "America/Cancun")},
			[]string{solOut + "03-13 18:00 | - | America/Cancun", solHome + "- | - | -"}},
		{"its time sent later", "Cancun Airport to Hotel Sol shuttle", "America/Cancun", []string{onZone(returnWithNoTime, "America/Cancun"), sentLater},
			[]string{solOut + "03-13 18:00 | - | America/Cancun", solHome + "03-20 14:30 | - | America/Cancun"}},
		{"its time and the zone sent later", "Cancun Airport to Hotel Sol shuttle", "America/Cancun", []string{returnWithNoTime, sentLater},
			[]string{solOut + "03-13 18:00 | - | America/Cancun", solHome + "03-20 14:30 | - | America/Cancun"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, mail := range append(tc.mails, tc.mails[len(tc.mails)-1]) {
				pasteBooking(t, env, user, tripID, mail)
			}
			wantPlanLines(t, env, tripID, tc.want...)
			if list := transfersOn(t, env, user, tripID); len(list) != 1 || list[0].Title != tc.title || list[0].Timezone.String != tc.zone {
				t.Errorf("booked: %d, %q in %q", len(list), list[0].Title, list[0].Timezone.String)
			}
		})
	}
}
