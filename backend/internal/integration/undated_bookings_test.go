//go:build integration

package integration

import (
	"context"
	"testing"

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

func TestIngestBooking_ACarBroughtBackHasAnEnd(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, `{"type":"car_rental","title":"Compact","start_time":"2027-03-13T12:30","end_time":"2027-03-20T11:30","timezone":"America/Cancun",
		"details":{"pickup_location":"Cancun airport","dropoff_location":"Cancun Airport"}}`)
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-20")
}
