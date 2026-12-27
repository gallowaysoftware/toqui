//go:build integration

package integration

import (
	"cmp"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// Everything a package mail confirms is on the trip, under one code, once
// however often the mail comes, and its price is counted once.
func TestIngestBooking_APackage(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	hotel := stay("PNR1", "Hacienda", "2027-03-13", "2027-03-20")
	ride := `{"type":"transfer","confirmation_code":"PNR1","title":"Shuttle","start_time":"2027-03-13T13:00","timezone":"America/Cancun","details":{"pickup_location":"Cancun Airport","dropoff_location":"Hacienda","pickup_time":"2027-03-13T13:00"}}`
	mail := flightMail("PNR1", "Package", readLegs(thereAndBack), true)
	mail = strings.Replace(mail, "{", `{"price_cents":500000,"currency":"CAD","also_booked":[`+hotel+`,`+ride+`],`, 1)
	want := "Flight YOW → CUN and back (M1, M2); Hacienda; Shuttle / Flight CUN → YOW (M2); Flight YOW → CUN (M1); Hacienda; Shuttle"
	for i, times := range []string{"first", "again"} {
		res, err := bookingHandler(env, mail).IngestBooking(auth.ContextWithUserID(ctx, user), connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "package"}))
		if err != nil {
			t.Fatalf("%s: %v", times, err)
		}
		if n := len(res.Msg.AlsoIngested); n != 2 {
			t.Fatalf("%s: %d further bookings, want 2", times, n)
		}
		for _, one := range res.Msg.AlsoIngested {
			if (one.PreviousBookingId != "") != (i > 0) || one.WasUpdated {
				t.Errorf("%s: %s is said to be of %q, updated %v", times, one.Booking.Title, one.PreviousBookingId, one.WasUpdated)
			}
		}
		if got := shown(t, env, user, tripID); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", times, got, want)
		}
	}
	costs, err := booking.NewService(env.Pool, nil).GetTripCostSummary(ctx, user, tripID)
	if err != nil || len(costs) != 1 || costs[0].TotalCents != 500000 {
		t.Errorf("costs %v, %v", costs, err)
	}
}

// A ticket for two trains is two bookings under its code, and news of the second
// is news of the second.
func TestIngestBooking_TwoTrainsOfOneOrder(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	first := ride("itinerary", "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21")
	second := ride("itinerary", "", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04")
	order := strings.Replace(first, "{", `{"also_booked":[`+second+`],`, 1)
	for _, m := range []string{order, order, ride("notice", "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T11:04")} {
		pasteBooking(t, env, user, tripID, m)
	}
	const want = "Train Basel SBB to Luzern 5521 09:04; Train Strasbourg to Basel SBB 5521 09:21"
	var got string
	if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||' '||confirmation_code||' '||to_char(start_time AT TIME ZONE 'UTC','HH24:MI'), '; ' ORDER BY title) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// One text is behind all bookings of a mail, which does not make them one.
func TestIngestBooking_OneMailForTwoOfAKind(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	table := func(code, at string) string {
		return `{"type":"restaurant","mail_kind":"itinerary","confirmation_code":"` + code + `","title":"Dinner at Lipp","start_time":"` + at + `","timezone":"Europe/Paris","details":{"restaurant_name":"Lipp"}}`
	}
	both := func(first, second string) string {
		return strings.Replace(first, "{", `{"also_booked":[`+second+`],`, 1)
	}
	whole := func(numbers string) string {
		return until(ride("itinerary", "5521", numbers, "Strasbourg", "Luzern", "2027-05-26T11:21"), "2027-05-26T15:00")
	}
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"two nights at one place", []string{both(table("", "2027-06-01T19:00"), table("", "2027-06-02T19:00"))},
			"Dinner at Lipp  06-01 17:00; Dinner at Lipp  06-02 17:00"},
		{"under one code", []string{both(table("T1", "2027-06-01T19:00"), table("T1", "2027-06-02T19:00"))},
			"Dinner at Lipp T1 06-01 17:00; Dinner at Lipp T1 06-02 17:00"},
		{"two trains one way", []string{both(ride("itinerary", "R1", "9501", "Roma", "Firenze", "2027-06-01T08:00"), ride("itinerary", "R1", "9525", "Roma", "Firenze", "2027-06-04T08:00"))},
			"Train Roma to Firenze R1 06-01 06:00; Train Roma to Firenze R1 06-04 06:00"},
		{"two rides on one line", []string{both(ride("itinerary", "", "IC 8, IC 61", "Zurich", "Interlaken", "2027-06-01T08:00"), ride("itinerary", "", "IC 61", "Bern", "Basel", "2027-06-03T08:00"))},
			"Train Bern to Basel  06-03 06:00; Train Zurich to Interlaken  06-01 06:00"},
		{"a receipt for two trains to one town", []string{both(ride("notice", "R3", "9501", "Milano", "Roma", "2027-06-01T08:00"), ride("notice", "R3", "9525", "Napoli", "Roma", "2027-06-04T08:00"))},
			"Train Milano to Roma R3 06-01 06:00; Train Napoli to Roma R3 06-04 06:00"},
		{"a journey that both trains are of", []string{whole("TGV 9211, IR 2465"), both(ride("itinerary", "5521", "9211", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride("itinerary", "5521", "2465", "Basel SBB", "Luzern", "2027-05-26T13:04"))},
			"Train Strasbourg to Luzern 5521 05-26 09:21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range append(tc.mails, tc.mails[len(tc.mails)-1]) {
				pasteBooking(t, env, user, tripID, m)
			}
			var got string
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||' '||coalesce(confirmation_code,'')||' '||to_char(start_time AT TIME ZONE 'UTC','MM-DD HH24:MI'), '; ' ORDER BY title, start_time) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// Once a booking of a mail has moved, its neighbour may be nearer to where the
// mail has it, and must not become it when the mail is imported again.
func TestIngestBooking_OneMailAgainAfterAChange(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	list := func(one string, more ...string) string {
		return strings.Replace(one, "{", `{"also_booked":[`+strings.Join(more, ",")+`],`, 1)
	}
	train := func(kind, number, at string) string { return ride(kind, "R1", number, "Roma", "Firenze", at) }
	hotel := func(name, from, to string) string {
		return `{"type":"hotel","mail_kind":"itinerary","confirmation_code":"H1","title":"` + name + `","start_time":"` + from + `","end_time":"` + to + `","timezone":"Europe/Paris","details":{"hotel_name":"` + name + `"}}`
	}
	table := func(at string) string {
		return `{"type":"restaurant","mail_kind":"itinerary","title":"Dinner at Lipp","start_time":"` + at + `","timezone":"Europe/Paris","details":{"restaurant_name":"Lipp"}}`
	}
	const to = "2027-06-07 08:00+02"
	for _, tc := range []struct {
		name, mail, then, move, again, want string
	}{
		{name: "a train moved by a notice", mail: list(train("itinerary", "9501", "2027-06-01T08:00"), train("itinerary", "9525", "2027-06-04T08:00")),
			then: train("notice", "9501", "2027-06-07T08:00"), want: "Train Roma to Firenze 9501 06-07; Train Roma to Firenze 9525 06-04"},
		{name: "a train moved by hand", mail: list(train("itinerary", "9501", "2027-06-01T08:00"), train("itinerary", "9525", "2027-06-04T08:00")),
			move: "%9501%", want: "Train Roma to Firenze 9501 06-07; Train Roma to Firenze 9525 06-04"},
		{name: "a hotel moved by hand", mail: list(hotel("Hilton Paris", "2027-06-01", "2027-06-03"), hotel("Hilton Lyon", "2027-06-03", "2027-06-05")),
			move: "%Paris%", want: "Hilton Lyon  06-02; Hilton Paris  06-07"},
		{name: "a night at one place", mail: list(table("2027-06-01T19:00"), table("2027-06-02T19:00")),
			move: "first", want: "Dinner at Lipp  06-02; Dinner at Lipp  06-07"},
		{name: "and the mail read as one booking", mail: list(train("itinerary", "9501", "2027-06-01T08:00"), train("itinerary", "9525", "2027-06-04T08:00")),
			move: "%9501%", again: train("itinerary", "9501", "2027-06-01T08:00"), want: "Train Roma to Firenze 9501 06-07; Train Roma to Firenze 9525 06-04"},
		{name: "a package with no dates", mail: list(hotel("Hacienda", "2027-06-01", "2027-06-05"), `{"type":"transfer","mail_kind":"itinerary","title":"Shuttle"}`, `{"type":"other","mail_kind":"itinerary","title":"Airport parking"}`),
			want: "Airport parking  ; Hacienda  05-31; Shuttle  "},
		{name: "two flights with no code", mail: `[` + flightMail("P1", "There", readLegs("M1 YOW-CUN 13T06:10>13T11:40"), true) + `,` + flightMail("", "Back", readLegs("M2 CUN-YOW 20T13:55>20T19:20"), true) + `]`,
			want: "Flight YOW → CUN and back (M1, M2) M1 03-13"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			send := func(answer, text string) {
				t.Helper()
				if _, err := bookingHandler(env, answer).IngestBooking(auth.ContextWithUserID(ctx, user), connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: text})); err != nil {
					t.Fatal(err)
				}
			}
			send(tc.mail, "the order")
			if tc.then != "" {
				send(tc.then, "news")
			}
			switch tc.move {
			case "":
			case "first":
				_, err := env.Pool.Exec(ctx, "UPDATE bookings SET start_time = $2, edited_by_person = TRUE WHERE id = (SELECT id FROM bookings WHERE trip_id = $1 ORDER BY start_time LIMIT 1)", tripID, to)
				if err != nil {
					t.Fatal(err)
				}
			default:
				if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET start_time = $2, edited_by_person = TRUE WHERE trip_id = $1 AND title||details_json::text LIKE $3", tripID, to, tc.move); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				send(cmp.Or(tc.again, tc.mail), "the order")
			}
			var got string
			if err := env.Pool.QueryRow(ctx, `SELECT string_agg(title||' '||coalesce(details_json->>'train_number',details_json->>'flight_number','')||' '||coalesce(to_char(start_time AT TIME ZONE 'UTC','MM-DD'),''), '; ' ORDER BY title, details_json->>'train_number', start_time) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// The rest of a mail is imported where one of its bookings cannot be.
func TestIngestBooking_OneOfSeveralFails(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	mail := `{"type":"hotel","title":"No\u0000tell","also_booked":[{"type":"restaurant","title":"Lipp"},{"type":"tour","title":"Louvre"}]}`
	if _, err := bookingHandler(env, mail).IngestBooking(auth.ContextWithUserID(ctx, user), connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "package"})); err == nil {
		t.Error("nothing says that the hotel is missing")
	}
	var n int
	if err := env.Pool.QueryRow(ctx, "SELECT count(*) FROM bookings WHERE trip_id = $1", tripID).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d bookings, %v; want the other 2", n, err)
	}
}
