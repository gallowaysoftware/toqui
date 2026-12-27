//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// The parser may give the dates and leave out the zone they are in.
func TestIngestBooking_ABookingWithNoZoneKeepsItsDates(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const (
		room   = `{"type":"hotel","confirmation_code":"H1","title":"Casa Azul","start_time":"2027-04-08","end_time":"2027-04-12"}`
		dinner = `{"type":"restaurant","title":"Ratanà","start_time":"2027-05-31T20:15"}`
	)
	for _, tc := range []struct{ name, zone, mail, first, last, item string }{
		{"a stay", "", room, "2027-04-08", "2027-04-12", "Casa Azul | 0 | 2027-04-08 | 1 | 04-08 00:00 | 04-12 00:00 | UTC"},
		{"a stay, the trip's zone known", "America/Mexico_City", room, "2027-04-08", "2027-04-12", "Casa Azul | 0 | 2027-04-08 | 1 | 04-08 06:00 | 04-12 06:00 | America/Mexico_City"},
		{"a train with a zone that does not exist", "", `{"type":"train","title":"TER","start_time":"2027-05-26T11:21","end_time":"2027-05-26T12:39","timezone":"Europe/Strasbourg","end_timezone":"Europe/Zurich"}`,
			"2027-05-26", "2027-05-26", "TER | 0 | 2027-05-26 | 1 | 05-26 09:21 | 05-26 10:39 | Europe/Zurich"},
		{"a dinner", "", dinner, "2027-05-31", "2027-05-31", "Ratanà | 0 | 2027-05-31 | 1 | 05-31 20:15 | - | UTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			if tc.zone != "" {
				if _, err := env.Pool.Exec(context.Background(), "UPDATE trips SET timezone = $2 WHERE id = $1", tripID, tc.zone); err != nil {
					t.Fatal(err)
				}
			}
			pasteBooking(t, env, user, tripID, tc.mail)
			wantTripDates(t, env, tripID, tc.first, tc.last)
			wantPlanLines(t, env, tripID, tc.item)
		})
	}
}

// An arrival is on the clock of where it is.
func TestIngestBooking_WhatCrossesZonesHasAnEnd(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	for _, tc := range []struct{ name, mail, want string }{
		{"a train", `{"type":"train","title":"Eurostar","start_time":"2027-05-20T10:31","end_time":"2027-05-20T13:47","timezone":"Europe/London","end_timezone":"Europe/Paris"}`, "2027-05-20T11:47:00Z"},
		{"a night train", `{"type":"train","title":"Nuit","start_time":"2027-05-20T18:45","end_time":"2027-05-21T07:08","timezone":"Europe/Paris","end_timezone":"Europe/Paris"}`, "2027-05-21T05:08:00Z"},
		{"a train whose arrival has no zone", `{"type":"train","title":"Eurostar","start_time":"2027-05-20T10:31","end_time":"2027-05-20T13:47","timezone":"Europe/London"}`, ""},
		{"a zone that puts the end before the start", `{"type":"bus","title":"Bus","start_time":"2027-05-20T10:00","end_time":"2027-05-20T11:00","timezone":"Europe/Paris","end_timezone":"Asia/Tokyo"}`, ""},
		{"a car brought back", `{"type":"car_rental","title":"Compact","start_time":"2027-03-13T12:30","end_time":"2027-03-20T11:30","timezone":"America/Cancun",
			"details":{"pickup_location":"Cancun airport","dropoff_location":"Cancun Airport"}}`, "2027-03-20T16:30:00Z"},
		{"a car left elsewhere", `{"type":"car_rental","title":"Compact","start_time":"2027-03-13T12:30","end_time":"2027-03-20T11:30","timezone":"America/Cancun",
			"details":{"pickup_location":"Cancun","dropoff_location":"Mexico City"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if end := pasteBooking(t, env, user, newTrip(t, env, user), tc.mail).Booking.EndTime; end != nil {
				got = end.AsTime().Format(time.RFC3339)
			}
			if got != tc.want {
				t.Errorf("ends %q, want %q", got, tc.want)
			}
		})
	}
}

// A zone that was a guess gives way to one a mail says, either way round, and
// the hours stay those of the mails.
func TestIngestBooking_AGuessedZoneGivesWay(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	room := func(kind, start, end, zone string) string {
		return fmt.Sprintf(`{"mail_kind":%q,"type":"hotel","confirmation_code":"H1","title":"Inn","start_time":%q,"end_time":%q,"timezone":%q}`, kind, start, end, zone)
	}
	train := func(kind, start, end, zone, endZone string) string {
		return fmt.Sprintf(`{"mail_kind":%q,"type":"train","confirmation_code":"T1","title":"Train","start_time":%q,"end_time":%q,"timezone":%q,"end_timezone":%q,"details":{"train_number":"9"}}`, kind, start, end, zone, endZone)
	}
	car := func(start, end, zone, endZone string) string {
		return fmt.Sprintf(`{"type":"car_rental","title":"Car","start_time":%q,"end_time":%q,"timezone":%q,"end_timezone":%q,"details":{"pickup_location":"A","dropoff_location":"B"}}`, start, end, zone, endZone)
	}
	issued := func(mail, on string) string {
		return strings.Replace(mail, "{", fmt.Sprintf(`{"issued_at":%q,`, on), 1)
	}
	lounge := func(start, end, zone string) string {
		return fmt.Sprintf(`{"mail_kind":"notice","type":"other","confirmation_code":"O1","title":"Lounge","start_time":%q,"end_time":%q,"timezone":%q}`, start, end, zone)
	}
	hired := func(start, end, zone, details string) string {
		return fmt.Sprintf(`{"mail_kind":"notice","type":"car_rental","confirmation_code":"C1","title":"Car","start_time":%q,"end_time":%q,"timezone":%q%s}`, start, end, zone, details)
	}
	tour := func(kind, start, end, zone string) string {
		mailKind, place := "itinerary", `"address":"1 Harbour Road",`
		if end == "" {
			mailKind, place = "notice", `"timezone_place":"",`
		}
		return fmt.Sprintf(`{%s"mail_kind":%q,"type":%q,"confirmation_code":"S5","title":"Food walk","start_time":%q,"end_time":%q,"timezone":%q}`, place, mailKind, kind, start, end, zone)
	}
	const back, away = `,"details":{"pickup_location":"Haneda","dropoff_location":"Haneda"}`, `,"end_timezone":"America/New_York","details":{"pickup_location":"LAX","dropoff_location":"JFK"}`
	unzoned := room("itinerary", "2027-04-08T15:00", "2027-04-12T11:00", "")
	offset := room("itinerary", "2027-04-08T15:00+09:00", "2027-04-12T11:00+09:00", "")
	const kept = "04-08 06:00 - 04-12 02:00 none; trip 2027-04-08 to 2027-04-12"
	const it, notice, off, tokyo, cancun, paris = "itinerary", "notice", "cancellation", "Asia/Tokyo", "America/Cancun", "Europe/Paris"
	stay := room(it, "2027-04-08T15:00", "2027-04-12T11:00", tokyo)
	const same = "04-08 15:00 - 04-12 11:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-12"
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"the same mail, now with no zone", []string{stay, room(it, "2027-04-08T15:00", "2027-04-12T11:00", "")}, same},
		{"a notice with the date alone", []string{room(it, "2027-04-08T08:00", "2027-04-12T07:00", tokyo), room(notice, "2027-04-08", "", "")},
			"04-08 08:00 - 04-12 07:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-12"},
		{"a cancellation with dates alone", []string{stay, room(off, "2027-04-08", "2027-04-12", "")}, same},
		{"a zone that does not exist", []string{stay, room(it, "2027-04-08T15:00", "2027-04-12T11:00", "Asia/Kyoto")}, same},
		{"the zone comes with a notice", []string{room(it, "2027-04-08T15:00", "2027-04-12T11:00", ""), room(notice, "", "", tokyo)}, same},
		{"the zone comes with the date", []string{room(it, "2027-04-08T15:00", "2027-04-12T11:00", ""), room(notice, "2027-04-08", "", tokyo)}, same},
		{"the zone comes with the same mail", []string{room(it, "2027-04-08T15:00", "2027-04-12T11:00", ""), stay}, same},
		{"an offset and no zone", []string{room(it, "2027-04-08T15:00", "2027-04-12T11:00", ""), room(it, "2027-04-08T15:00+09:00", "2027-04-12T11:00+09:00", "")},
			"04-08 15:00 - 04-12 11:00 UTC guessed; trip 2027-04-08 to 2027-04-12"},
		{"a move with an offset and no zone", []string{unzoned, room(notice, "2027-04-09T17:00+09:00", "2027-04-13T10:00+09:00", "")},
			"04-09 17:00 - 04-13 10:00 UTC guessed; trip 2027-04-09 to 2027-04-13"},
		{"offsets, then the same mail without", []string{offset, unzoned}, kept},
		{"offsets, then the date alone", []string{offset, room(notice, "2027-04-08", "", "")}, kept},
		{"and then the zone", []string{offset, room(notice, "2027-04-08", "", ""), room(notice, "", "", tokyo)}, same},
		{"a type of its own, now with no zone", []string{lounge("2027-04-08T08:00", "2027-04-08T10:00", tokyo), lounge("2027-04-08T08:00", "2027-04-08T10:00", "")},
			"04-08 08:00 - 04-08 10:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-08"},
		{"a type of its own, then the zone", []string{lounge("2027-04-08", "2027-04-09", ""), lounge("", "", cancun)},
			"04-08 00:00 - 04-09 00:00 America/Cancun; trip 2027-04-08 to 2027-04-09"},
		{"a zone from a receipt, then a change issued before it", []string{issued(unzoned, "2026-12-01"), issued(room(notice, "", "", tokyo), "2026-12-20"), issued(room(notice, "2027-04-09T15:00", "2027-04-13T11:00", tokyo), "2026-12-15")},
			"04-09 15:00 - 04-13 11:00 Asia/Tokyo; trip 2027-04-09 to 2027-04-13"},
		{"a reminder, then the older confirmation with the zone", []string{issued(room(notice, "2027-04-08T15:00", "", ""), "2026-12-20"), issued(stay, "2026-12-10")}, same},
		{"a made-up zone, then the real one", []string{unzoned, room(notice, "", "", "Asia/Kyoto"), room(notice, "", "", tokyo)}, same},
		{"a car brought back, then the zone", []string{hired("2027-04-02T15:00", "2027-04-10T09:00", "", back), hired("", "", tokyo, "")},
			"04-02 15:00 - 04-10 09:00 Asia/Tokyo; trip 2027-04-02 to 2027-04-10"},
		{"a car left elsewhere, then brought back", []string{hired("2027-04-02T15:00", "2027-04-10T09:00", "America/Los_Angeles", away), hired("2027-04-02T15:00", "2027-04-10T09:00", "America/Los_Angeles", back)},
			"04-02 15:00 - 04-10 09:00 America/Los_Angeles; trip 2027-04-02 to 2027-04-10"},
		{"dates alone, then a receipt from the west", []string{room(it, "2027-04-08", "2027-04-12", ""), room(notice, "", "", cancun)},
			"04-08 00:00 - 04-12 00:00 America/Cancun; trip 2027-04-08 to 2027-04-12"},
		{"two mails with no zone", []string{room(it, "2027-04-08T15:00", "2027-04-12T11:00", ""), room(notice, "2027-04-08T16:00", "", "")},
			"04-08 16:00 - 04-12 11:00 UTC guessed; trip 2027-04-08 to 2027-04-12"},
		{"a train moved, with no word of its arrival", []string{train(it, "2027-05-25T10:31", "2027-05-25T13:47", paris, paris), train(notice, "2027-05-20T10:31", "", paris, "")},
			"05-20 10:31 - none Europe/Paris; trip 2027-05-20 to 2027-05-20"},
		{"a train moved, its arrival on the clock it had", []string{train(it, "2027-05-25T10:31", "2027-05-25T13:47", paris, paris), train(notice, "2027-05-20T10:31", "2027-05-20T14:47", paris, "")},
			"05-20 10:31 - 05-20 14:47 Europe/Paris; trip 2027-05-20 to 2027-05-20"},
		{"a train's reminder", []string{train(it, "2027-05-25T10:31", "2027-05-25T13:47", paris, paris), train(notice, "2027-05-25T10:31", "", paris, "")},
			"05-25 10:31 - 05-25 13:47 Europe/Paris; trip 2027-05-25 to 2027-05-25"},
		{"a train that arrives late by another clock", []string{train(it, "2027-05-20T21:13", "2027-05-20T23:30", paris, "Europe/London")},
			"05-20 21:13 - 05-21 00:30 Europe/Paris; trip 2027-05-20 to 2027-05-20"},
		{"and sent again without that clock", []string{train(it, "2027-05-20T21:13", "2027-05-20T23:30", paris, "Europe/London"), train(it, "2027-05-20T21:13", "2027-05-20T23:30", paris, "")},
			"05-20 21:13 - 05-21 00:30 Europe/Paris; trip 2027-05-20 to 2027-05-20"},
		{"a stay with no zone, moved past its end", []string{unzoned, room(notice, "2027-04-15T15:00", "", tokyo)},
			"04-15 15:00 - none Asia/Tokyo; trip 2027-04-15 to 2027-04-15"},
		{"a night bus's reminder by its dates", []string{train(it, "2027-05-20T21:13", "2027-05-20T23:30", paris, "Europe/London"), train(notice, "2027-05-20", "2027-05-20", paris, "Europe/London")},
			"05-20 21:13 - 05-21 00:30 Europe/Paris; trip 2027-05-20 to 2027-05-20"},
		{"the ticket after its reminder", []string{issued(room(notice, "2027-04-08", "", ""), "2026-12-20"), issued(room(it, "2027-04-08T15:00", "2027-04-12T11:00", tokyo), "2026-12-10")},
			"04-08 15:00 - 04-12 11:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-12"},
		{"the ticket after its reminder of both dates", []string{issued(room(notice, "2027-04-08", "2027-04-12", ""), "2026-12-20"), issued(room(it, "2027-04-08T15:00", "2027-04-12T11:00", tokyo), "2026-12-10")},
			"04-08 15:00 - 04-12 11:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-12"},
		{"news of the journey for one train of it", []string{strings.Replace(train(it, "2027-05-20T14:26", "", "", ""), `"9"`, `"9277"`, 1), strings.Replace(train(notice, "2027-05-20T10:00", "", "Europe/London", ""), `"9"`, `"9014 / 9277"`, 1)},
			"05-20 14:26 - none UTC guessed; trip 2027-05-20 to 2027-05-20"},
		{"moved by a mail that names no place", []string{stay, strings.Replace(room(notice, "2027-04-08T17:00", "2027-04-12T11:00", "Europe/London"), "{", `{"timezone_place":"Inn",`, 1)},
			"04-08 17:00 - 04-12 11:00 Asia/Tokyo; trip 2027-04-08 to 2027-04-12"},
		{"a tour moved, read as another type", []string{tour("tour", "2027-04-08T10:30", "2027-04-08T13:30", tokyo), tour("activity", "2027-04-08T08:30", "", "Europe/Madrid")},
			"04-08 08:30 - 04-08 11:30 Asia/Tokyo; trip 2027-04-08 to 2027-04-08"},
		{"a car left further east", []string{car("2027-05-10", "2027-05-20", "America/Los_Angeles", "America/New_York")},
			"05-10 00:00 - 05-19 21:00 America/Los_Angeles; trip 2027-05-10 to 2027-05-20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range tc.mails {
				if !strings.Contains(m, `"timezone_place"`) {
					// A zone comes from a place that the mail names.
					m = strings.Replace(m, `"timezone":`, `"address":"1 Harbour Road","timezone":`, 1)
				}
				pasteBooking(t, env, user, tripID, m)
			}
			var got string
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(to_char(b.start_time AT TIME ZONE COALESCE(b.timezone,'UTC'),'MM-DD HH24:MI')||' - '||COALESCE(to_char(b.end_time AT TIME ZONE COALESCE(b.timezone,'UTC'),'MM-DD HH24:MI'),'none')
				||' '||COALESCE(b.timezone,'none')||CASE WHEN b.zone_guessed THEN ' guessed' ELSE '' END||'; trip '||t.start_date||' to '||t.end_date, ' / ')
				FROM bookings b JOIN trips t ON t.id = b.trip_id WHERE t.id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// News with no details says nothing against those there.
func TestIngestBooking_AMailWithNoDetailsKeepsThem(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	mail := func(kind, details string) string {
		return fmt.Sprintf(`{"mail_kind":%q,"type":"train","confirmation_code":"T1","title":"Train","start_time":"2027-05-25T10:31","end_time":"2027-05-25T13:47","timezone":"Europe/Paris","end_timezone":"Europe/Paris"%s}`, kind, details)
	}
	for _, kind := range []string{"itinerary", "notice", "cancellation"} {
		for _, none := range []string{"", `,"details":{}`} {
			tripID := newTrip(t, env, user)
			pasteBooking(t, env, user, tripID, mail("itinerary", `,"details":{"train_number":"9","seat":"61"}`))
			if d := pasteBooking(t, env, user, tripID, mail(kind, none)).Booking.DetailsJson; !strings.Contains(d, "61") || !strings.Contains(d, "arrival_timezone") {
				t.Errorf("%s%s left %s", kind, none, d)
			}
		}
	}
}
