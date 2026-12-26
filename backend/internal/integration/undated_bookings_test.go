//go:build integration

package integration

import (
	"context"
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
