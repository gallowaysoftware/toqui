//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func otherMail(kind, bookingType, code, provider, title, start, end, details string) string {
	return fmt.Sprintf(`{"mail_kind":%q,"type":%q,"confirmation_code":%q,"provider":%q,"title":%q,"start_time":%q,"end_time":%q,"timezone":"Europe/Paris","details":%s}`,
		kind, bookingType, code, provider, title, start, end, details)
}

func table(kind, code, name, start string) string {
	return otherMail(kind, "restaurant", code, "TheFork", "Dinner at "+name, start, "", fmt.Sprintf(`{"restaurant_name":%q}`, name))
}

func ride(kind, code, number, from, to, start string) string {
	return otherMail(kind, "train", code, "SBB", "Train "+from+" to "+to, start, "",
		fmt.Sprintf(`{"train_number":%q,"departure_station":%q,"arrival_station":%q,"seat":"61"}`, number, from, to))
}

func room(kind, code, name, from, to string) string {
	return otherMail(kind, "hotel", code, "Booking.com", name, from, to, fmt.Sprintf(`{"hotel_name":%q}`, name))
}

// A mail about another thing than the one booked is a booking of its own,
// whoever sold both and whatever code they share.
func TestIngestBooking_AnotherBookingDoesNotTakeTheFirstsPlace(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const it, notice, off = "itinerary", "notice", "cancellation"
	luzern := ride(it, "BHK", "IR 2325 / EC 321", "Luzern", "Milano Centrale", "2027-05-30T13:18")
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"two tables of one site", []string{table(it, "", "Trattoria Mario", "2027-06-02T20:30"), table(it, "", "Trattoria Sostanza", "2027-06-03T20:00")},
			"Dinner at Trattoria Mario 06-02 18:30; Dinner at Trattoria Sostanza 06-03 18:00"},
		{"one table, sent twice", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(it, "", "Canoe", "2027-06-02T20:30")}, "Dinner at Canoe 06-02 18:30"},
		{"one table, moved", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(notice, "", "Canoe", "2027-06-03T20:00")}, "Dinner at Canoe 06-03 18:00"},
		{"one place on two nights", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(it, "", "Canoe", "2027-06-04T20:30")},
			"Dinner at Canoe 06-02 18:30; Dinner at Canoe 06-04 18:30"},
		{"the other table cancelled", []string{table(it, "", "Mario", "2027-06-02T20:30"), strings.Replace(table(off, "", "Sostanza", "2027-06-03T20:00"), "Dinner", "Cancelled: Dinner", 1)},
			"Cancelled: Dinner at Sostanza 06-03 18:00; Dinner at Mario 06-02 18:30"},
		{"two trains, one without a code", []string{ride(it, "R9W", "FR 9639", "Milano Centrale", "Firenze S. M. Novella", "2027-06-01T14:10"), ride(it, "", "4107", "Firenze S. M. Novella", "Siena", "2027-06-02T09:10")},
			"Train Firenze S. M. Novella to Siena 06-02 07:10; Train Milano Centrale to Firenze S. M. Novella 06-01 12:10"},
		{"two trains of one order", []string{ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04")},
			"Train Basel SBB to Luzern 05-27 08:04; Train Strasbourg to Basel SBB 05-26 09:21"},
		{"and each sent again", []string{ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04"),
			ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04"), ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21")},
			"Train Basel SBB to Luzern 05-27 08:04; Train Strasbourg to Basel SBB 05-26 09:21"},
		{"there and back", []string{ride(it, "5521", "11", "Paris Est", "Strasbourg", "2027-05-26T11:21"), ride(it, "5521", "12", "Strasbourg", "Paris Est", "2027-05-28T10:04")},
			"Train Paris Est to Strasbourg 05-26 09:21; Train Strasbourg to Paris Est 05-28 08:04"},
		{"the platform of a train of a journey", []string{luzern, ride(notice, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57")}, "Train Luzern to Milano Centrale 05-30 11:18"},
		{"and one the ticket does not number", []string{ride(it, "BHK", "IR 2325", "Luzern", "Milano Centrale", "2027-05-30T13:18"), ride(notice, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57")},
			"Train Luzern to Milano Centrale 05-30 11:18"},
		{"a train moved", []string{luzern, ride(notice, "BHK", "EC 321", "Luzern", "Milano Centrale", "2027-05-30T14:18")}, "Train Luzern to Milano Centrale 05-30 12:18"},
		{"a train for another", []string{luzern, ride(notice, "BHK", "EC 323", "Luzern", "Milano Centrale", "2027-05-30T15:18")}, "Train Luzern to Milano Centrale 05-30 13:18"},
		{"two hotels under one code", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "AG1", "Hotel Cathedrale", "2027-05-23T15:00", "2027-05-26T11:00")},
			"Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"a stay made shorter, with no code", []string{room(it, "", "Hotel des Balances", "2027-05-26T15:00", "2027-05-29T11:00"), room(it, "", "Hotel des Balances", "2027-05-27T15:00", "2027-05-29T11:00")},
			"Hotel des Balances 05-27 13:00"},
		{"two stays at one hotel", []string{room(it, "", "Hotel Lutetia", "2027-05-20T15:00", "2027-05-21T11:00"), room(it, "", "Hotel Lutetia", "2027-05-25T15:00", "2027-05-26T11:00")},
			"Hotel Lutetia 05-20 13:00; Hotel Lutetia 05-25 13:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range tc.mails {
				pasteBooking(t, env, user, tripID, m)
			}
			var got, items string
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||' '||to_char(start_time AT TIME ZONE 'UTC','MM-DD HH24:MI'), '; ' ORDER BY title, start_time) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||' '||to_char(start_time AT TIME ZONE 'UTC','MM-DD HH24:MI'), '; ' ORDER BY title, start_time) FROM itinerary_items WHERE trip_id = $1`, tripID).Scan(&items); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("booked %s\nwant   %s", got, tc.want)
			}
			if items != tc.want {
				t.Errorf("planned %s\nwant    %s", items, tc.want)
			}
		})
	}
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, luzern)
	b := pasteBooking(t, env, user, tripID, otherMail(notice, "train", "BHK", "SBB", "Platform", "2027-05-30T13:18", "", `{"train_number":"IR 2325","platform":"5"}`)).Booking
	if !strings.Contains(b.DetailsJson, `"seat": "61"`) && !strings.Contains(b.DetailsJson, `"seat":"61"`) {
		t.Errorf("a platform took the seat away: %s", b.DetailsJson)
	}
}
