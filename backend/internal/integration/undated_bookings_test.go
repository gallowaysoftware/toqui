//go:build integration

package integration

import (
	"context"
	"fmt"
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
		{"a car left further east", []string{car("2027-05-10", "2027-05-20", "America/Los_Angeles", "America/New_York")},
			"05-10 00:00 - 05-19 21:00 America/Los_Angeles; trip 2027-05-10 to 2027-05-20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range tc.mails {
				pasteBooking(t, env, user, tripID, m)
			}
			var got string
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(to_char(b.start_time AT TIME ZONE b.timezone,'MM-DD HH24:MI')||' - '||COALESCE(to_char(b.end_time AT TIME ZONE b.timezone,'MM-DD HH24:MI'),'none')
				||' '||b.timezone||CASE WHEN b.zone_guessed THEN ' guessed' ELSE '' END||'; trip '||t.start_date||' to '||t.end_date, ' / ')
				FROM bookings b JOIN trips t ON t.id = b.trip_id WHERE t.id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
