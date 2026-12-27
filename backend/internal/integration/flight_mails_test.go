//go:build integration

package integration

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

var airportZones = map[string]string{
	"YOW": "America/Toronto", "YYZ": "America/Toronto", "YUL": "America/Toronto", "YTZ": "America/Toronto", "CUN": "America/Cancun", "CZM": "America/Cancun",
	"MEX": "America/Mexico_City", "PUJ": "America/Santo_Domingo", "LHR": "Europe/London", "JFK": "America/New_York",
}

// aDayLater makes a trip's bookings a day older, as they are when the next mail
// comes.
func aDayLater(t *testing.T, env *TestEnv, tripID uuid.UUID) {
	t.Helper()
	if _, err := env.Pool.Exec(context.Background(), "UPDATE bookings SET created_at = created_at - interval '1 day', updated_at = updated_at - interval '1 day' WHERE trip_id = $1", tripID); err != nil {
		t.Fatal(err)
	}
}

// readLegs reads legs written "number from-to departure>arrival", times as
// dayThh:mm of March 2027 and "?" for a number not given.
func readLegs(legs string) []booking.FlightLeg {
	var out []booking.FlightLeg
	for _, l := range strings.Split(legs, ", ") {
		f := strings.Fields(l)
		from, to, _ := strings.Cut(f[1], "-")
		departs, lands, _ := strings.Cut(f[2], ">")
		leg := booking.FlightLeg{FlightNumber: strings.TrimPrefix(f[0], "?"), DepartureAirport: from, ArrivalAirport: to, DepartureTime: "2027-03-" + departs, DepartureTimezone: airportZones[from]}
		if lands != "" {
			leg.ArrivalTime = "2027-03-" + lands
		}
		out = append(out, leg)
	}
	return out
}

// flightMail is a parsed flight confirmation; one not listed is given the way
// the parser gives a non-stop, with no legs and here no arrival.
func flightMail(code, title string, legs []booking.FlightLeg, listed bool) string {
	last := legs[0]
	if !listed {
		last = legs[len(legs)-1]
	}
	details := map[string]any{"flight_number": legs[0].FlightNumber, "departure_airport": legs[0].DepartureAirport, "arrival_airport": last.ArrivalAirport}
	if listed {
		details["legs"] = legs
	}
	out, err := json.Marshal(map[string]any{
		"type": "flight", "mail_kind": "itinerary", "confirmation_code": code, "provider": "MA", "title": title, "start_time": legs[0].DepartureTime, "timezone": legs[0].DepartureTimezone,
		"departure_location": legs[0].DepartureAirport, "arrival_location": last.ArrivalAirport, "details": details,
	})
	if err != nil {
		panic(err)
	}
	return string(out)
}

// flightNotice is flightMail for a mail that is not the itinerary.
func flightNotice(code, title string, legs []booking.FlightLeg, listed bool) string {
	return strings.Replace(flightMail(code, title, legs, listed), `"mail_kind":"itinerary"`, `"mail_kind":"notice"`, 1)
}

// bookedFlights is each booking of a trip, first to last, as its legs, or its
// start for one with none, after the title of any but a flight named after
// itself (flightState).
func bookedFlights(t *testing.T, env *TestEnv, userID, tripID uuid.UUID) []string {
	t.Helper()
	bookings, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: userID})
	if err != nil {
		t.Fatalf("list bookings: %v", err)
	}
	slices.SortStableFunc(bookings, func(a, b dbgen.Booking) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var out []string
	for _, b := range bookings {
		var legs []string
		for _, l := range booking.FlightLegs(b) {
			legs = append(legs, fmt.Sprintf("%s %s-%s %s", l.FlightNumber, l.DepartureAirport, l.ArrivalAirport, strings.TrimPrefix(l.DepartureTime, "2027-03-")))
		}
		if len(legs) == 0 {
			legs = []string{b.StartTime.Time.UTC().Format("02T15:04Z")}
		}
		title := b.Title + ": "
		if b.Type == "flight" && strings.HasPrefix(title, "Flight ") {
			title = ""
		}
		out = append(out, title+strings.Join(legs, ", "))
	}
	return out
}

// A later mail about a flight, by what it is about: the journeys it has take
// the place of those booked, an itinerary with nothing in common replaces the
// booking, and a mail that could mean either is kept beside it. Sent again,
// in either order, none adds a booking.
func TestIngestBooking_ALaterMailAboutAFlight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	for _, tc := range flightMailCases {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			pasteBooking(t, env, user.ID, tripID, tc.first)
			found := pasteBooking(t, env, user.ID, tripID, tc.then).PreviousBookingId != ""
			if apart := len(tc.booked) == 2; found == apart {
				t.Errorf("found its booking = %v, want %v", found, !apart)
			}
			check := func(when string) {
				t.Helper()
				if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, tc.booked) {
					t.Errorf("%s, booked:\n  %s\nwant:\n  %s", when, strings.Join(got, "\n  "), strings.Join(tc.booked, "\n  "))
				}
				var plan []string
				for _, l := range planLines(t, env, tripID) {
					f := strings.Split(l, " | ")
					plan = append(plan, f[0]+" | "+f[2]+" | "+f[3])
				}
				slices.Sort(plan)
				if !slices.Equal(plan, tc.plan) {
					t.Errorf("%s, planned:\n  %s\nwant:\n  %s", when, strings.Join(plan, "\n  "), strings.Join(tc.plan, "\n  "))
				}
				flightState(t, env, user.ID, tripID, func(format string, args ...any) { t.Errorf(when+", "+format, args...) })
			}
			check("once")
			pasteBooking(t, env, user.ID, tripID, tc.then)
			check("sent again")
			if len(tc.booked) == 2 {
				pasteBooking(t, env, user.ID, tripID, tc.first)
				check("and the first again")
			}
		})
	}
}

var flightMailCases = []struct {
	name, first, then string
	booked, plan      []string
}{
	{"A1 check-in, connecting way out, unchanged",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Check in", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00"), true),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
		}},
	{"A2 check-in, connecting way home",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Check in", readLegs("M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
		}},
	{"A3 way out nonstop check-in no legs",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Check in", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"A4 way out nonstop check-in, listed",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Check in", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"B1 way home: connection rebooked to a nonstop 2 days later",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Changed", readLegs("M9 CUN-YOW 22T10:00>22T15:00"), false),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M9 CUN-YOW 22T10:00",
		}, []string{
			"Flight CUN → YOW (M9) | 2027-03-22 | 10",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
		}},
	{"B2 way out: connection rebooked to a nonstop next day",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Changed", readLegs("M9 YOW-CUN 14T10:00>14T14:00"), false),
		[]string{
			"M9 YOW-CUN 14T10:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 7",
			"Flight YOW → CUN (M9) | 2027-03-14 | 1",
		}},
	{"B3 way out: connection rebooked to a nonstop 3 days later",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Changed", readLegs("M9 YOW-CUN 16T10:00>16T14:00"), false),
		[]string{
			"M9 YOW-CUN 16T10:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 5",
			"Flight YOW → CUN (M9) | 2027-03-16 | 1",
		}},
	{"B4 way home listed nonstop",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Changed", readLegs("M9 CUN-YOW 22T10:00>22T15:00"), true),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M9 CUN-YOW 22T10:00",
		}, []string{
			"Flight CUN → YOW (M9) | 2027-03-22 | 10",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
		}},
	{"C1 middle leg a day later",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-MEX 16T09:00>16T11:00, M3 MEX-YOW 20T09:00>20T15:00"), true),
		flightMail("PNR1", "Trip flights", readLegs("M2 CUN-MEX 17T09:00>17T11:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-MEX 17T09:00, M3 MEX-YOW 20T09:00",
		}, []string{
			"Flight CUN → MEX (M2) | 2027-03-17 | 5",
			"Flight MEX → YOW (M3) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"C2 middle leg past the last",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-MEX 16T09:00>16T11:00, M3 MEX-YOW 20T09:00>20T15:00"), true),
		flightMail("PNR1", "Trip flights", readLegs("M2 CUN-MEX 21T09:00>21T11:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-MEX 16T09:00, M3 MEX-YOW 20T09:00",
			"21T14:00Z",
		}, []string{
			"Flight CUN → MEX (M2) | 2027-03-16 | 4",
			"Flight CUN → MEX (M2) | 2027-03-21 | 9",
			"Flight MEX → YOW (M3) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"C3 way out past the way home",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 22T08:00>22T12:00"), false),
		[]string{
			"M2 CUN-YOW 20T12:00, M1 YOW-CUN 22T08:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 1",
			"Flight YOW → CUN (M1) | 2027-03-22 | 3",
		}},
	{"D1 whole rebooking from another airport, on the old return date",
		flightMail("PNR1", "Trip flights", readLegs("M1 YYZ-YUL 13T08:00>13T09:00, M2 YUL-YYZ 15T17:00>15T18:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("P1 YTZ-YUL 15T08:00>15T09:00, P2 YUL-YTZ 17T17:00>17T18:00"), true),
		[]string{
			"M1 YYZ-YUL 13T08:00, M2 YUL-YYZ 15T17:00",
			"P1 YTZ-YUL 15T08:00, P2 YUL-YTZ 17T17:00",
		}, []string{
			"Flight YTZ → YUL (P1) | 2027-03-15 | 3",
			"Flight YUL → YTZ (P2) | 2027-03-17 | 5",
			"Flight YUL → YYZ (M2) | 2027-03-15 | 3",
			"Flight YYZ → YUL (M1) | 2027-03-13 | 1",
		}},
	{"D2 whole rebooking, other route, old return date",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("P1 YUL-PUJ 20T08:00>20T12:00, P2 PUJ-YUL 27T12:00>27T17:00"), true),
		[]string{
			"P1 YUL-PUJ 20T08:00, P2 PUJ-YUL 27T12:00",
		}, []string{
			"Flight PUJ → YUL (P2) | 2027-03-27 | 8",
			"Flight YUL → PUJ (P1) | 2027-03-20 | 1",
		}},
	{"D3 whole rebooking without the feeder",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("M3 YYZ-CUN 14T09:00>14T12:00, M4 CUN-YYZ 21T12:00>21T17:00"), true),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
			"M3 YYZ-CUN 14T09:00, M4 CUN-YYZ 21T12:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 8",
			"Flight CUN → YYZ (M4) | 2027-03-21 | 9",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
			"Flight YYZ → CUN (M3) | 2027-03-14 | 2",
		}},
	{"D4 whole rebooking a week later",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("M1 YOW-CUN 20T08:00>20T12:00, M2 CUN-YOW 27T12:00>27T17:00"), true),
		[]string{
			"M1 YOW-CUN 20T08:00, M2 CUN-YOW 27T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-27 | 8",
			"Flight YOW → CUN (M1) | 2027-03-20 | 1",
		}},
	{"D5 way home from another airport and day",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("P7 CZM-YOW 22T12:00>22T17:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
			"22T17:00Z",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight CZM → YOW (P7) | 2027-03-22 | 10",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"D6 way home from another airport same day",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("P7 CZM-YOW 20T12:00>20T17:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
			"20T17:00Z",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight CZM → YOW (P7) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"D7 way home via another hub next day",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("M8 CUN-YYZ 21T12:00>21T17:00, M9 YYZ-YOW 21T19:00>21T20:00"), true),
		[]string{
			"M1 YOW-CUN 13T08:00, M8 CUN-YYZ 21T12:00, M9 YYZ-YOW 21T19:00",
		}, []string{
			"Flight CUN → YOW (M8, M9) | 2027-03-21 | 9",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"E1 route flown twice, second way home a day later",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T08:00>13T09:00, M2 YYZ-YOW 15T18:00>15T19:00, M1 YOW-YYZ 18T08:00>18T09:00, M2 YYZ-YOW 20T18:00>20T19:00"), true),
		flightMail("PNR1", "Trip flights", readLegs("M2 YYZ-YOW 21T18:00>21T19:00"), false),
		[]string{
			"M1 YOW-YYZ 13T08:00, M2 YYZ-YOW 15T18:00, M1 YOW-YYZ 18T08:00, M2 YYZ-YOW 21T18:00",
		}, []string{
			"Flight YOW → YYZ (M1) | 2027-03-13 | 1",
			"Flight YOW → YYZ (M1) | 2027-03-18 | 6",
			"Flight YYZ → YOW (M2) | 2027-03-15 | 3",
			"Flight YYZ → YOW (M2) | 2027-03-21 | 9",
		}},
	{"E2 same-day there and back, back moved a day",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M2 YYZ-YOW 13T20:00>13T21:00"), true),
		flightMail("PNR1", "Trip flights", readLegs("M2 YYZ-YOW 14T20:00>14T21:00"), false),
		[]string{
			"M1 YOW-YYZ 13T06:00, M2 YYZ-YOW 13T20:00",
			"15T00:00Z",
		}, []string{
			"Flight YOW → YYZ and back (M1, M2) | 2027-03-13 | 1",
			"Flight YYZ → YOW (M2) | 2027-03-14 | 2",
		}},
	{"F1 no codes: way out then way home, 5 days",
		flightMail("", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false),
		flightMail("", "Home", readLegs("M2 CUN-YOW 18T12:00>18T17:00"), false),
		[]string{
			"13T13:00Z",
			"18T17:00Z",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-18 | 6",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"F2 no codes: two unrelated flights",
		flightMail("", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false),
		flightMail("", "Other", readLegs("M7 LHR-JFK 18T12:00>18T17:00"), false),
		[]string{
			"13T13:00Z",
			"18T12:00Z",
		}, []string{
			"Flight LHR → JFK (M7) | 2027-03-18 | 6",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"F3 way home first, then way out",
		flightMail("PNR1", "Home", readLegs("M2 CUN-YOW 20T12:00>20T17:00"), false),
		flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false),
		[]string{
			"20T17:00Z",
			"13T13:00Z",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"G1 seat change on a connection",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"), true),
		flightNotice("PNR1", "Seat", readLegs("M3 YYZ-CUN 13T09:00>13T12:00"), false),
		[]string{
			"M1 YOW-YYZ 13T06:00, M3 YYZ-CUN 13T09:00, M4 CUN-YYZ 20T12:00, M5 YYZ-YOW 20T19:00",
		}, []string{
			"Flight CUN → YOW (M4, M5) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1, M3) | 2027-03-13 | 1",
		}},
	{"G2 one-way corrected to a round trip",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false),
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"G3 round trip, way home cancelled, one way listed",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Way home cancelled", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true),
		[]string{
			"M1 YOW-CUN 14T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 7",
			"Flight YOW → CUN (M1) | 2027-03-14 | 1",
		}},
	{"H1 one of two alike, as near to each",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-YYZ 12T08:00>12T09:00, M2 YYZ-YOW 14T18:00>14T19:00, M1 YOW-YYZ 16T08:00>16T09:00"), true),
		flightNotice("PNR1", "Changed", readLegs("M1 YOW-YYZ 14T08:00>14T09:00"), true),
		[]string{
			"M1 YOW-YYZ 12T08:00, M2 YYZ-YOW 14T18:00, M1 YOW-YYZ 16T08:00",
			"M1 YOW-YYZ 14T08:00",
		}, []string{
			"Flight YOW → YYZ (M1) | 2027-03-12 | 1",
			"Flight YOW → YYZ (M1) | 2027-03-14 | 3",
			"Flight YOW → YYZ (M1) | 2027-03-16 | 5",
			"Flight YYZ → YOW (M2) | 2027-03-14 | 3",
		}},
	{"H2 more of the same itinerary, in front",
		flightMail("PNR1", "Trip flights", readLegs("M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Whole trip", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"H3 by a number alone",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Check in", readLegs("M2 - 20T14:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T14:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"H4 by a time alone",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Check in", readLegs("? - 20T12:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"H5 by a time that is no flight's",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightNotice("PNR1", "Check in", readLegs("? CUN- 20T13:00"), false),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
			"Check in: 20T18:00Z",
		}, []string{
			"Check in | 2027-03-20 | 8",
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
		}},
	{"H6 fewer journeys, elsewhere",
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		flightMail("PNR1", "Rebooked", readLegs("P1 YUL-PUJ 14T08:00>14T12:00"), true),
		[]string{
			"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00",
			"P1 YUL-PUJ 14T08:00",
		}, []string{
			"Flight CUN → YOW (M2) | 2027-03-20 | 8",
			"Flight YOW → CUN (M1) | 2027-03-13 | 1",
			"Flight YUL → PUJ (P1) | 2027-03-14 | 2",
		}},
}

// builtTitle is what a flight booking is to be called, after its flights
// whatever its mails were called.
func builtTitle(b dbgen.Booking) string {
	legs := booking.FlightLegs(b)
	if len(legs) == 0 {
		var one booking.FlightLeg
		_ = json.Unmarshal(jsonOr(b.DetailsJson), &one)
		one.DepartureAirport = cmp.Or(one.DepartureAirport, b.DepartureLocation.String)
		one.ArrivalAirport = cmp.Or(one.ArrivalAirport, b.ArrivalLocation.String)
		legs = []booking.FlightLeg{one}
	}
	goesBack := func(legs []booking.FlightLeg) bool {
		return len(legs) > 1 && legs[0].DepartureAirport != "" && legs[0].DepartureAirport == legs[len(legs)-1].ArrivalAirport
	}
	named := legs
	if !goesBack(legs) {
		named = booking.FlightJourneys(legs)[0]
	}
	return journeyName(named, goesBack(named), b.Title)
}

func journeyName(legs []booking.FlightLeg, back bool, none string) string {
	out := booking.FlightJourneys(legs)[0]
	from, to := out[0].DepartureAirport, out[len(out)-1].ArrivalAirport
	if back && from == to {
		to = out[0].ArrivalAirport
	}
	var numbers []string
	for _, l := range legs {
		if l.FlightNumber != "" {
			numbers = append(numbers, l.FlightNumber)
		}
	}
	switch {
	case from != "" && to != "":
	case len(numbers) > 0:
		return "Flight " + numbers[0]
	default:
		return none
	}
	parts := booking.FlightJourneys(legs)
	if from == out[len(out)-1].ArrivalAirport {
		parts = nil
		for _, l := range legs {
			parts = append(parts, []booking.FlightLeg{l})
		}
	}
	var stops []string
	places := map[string]bool{}
	for _, j := range parts {
		for _, stop := range []string{j[0].DepartureAirport, j[len(j)-1].ArrivalAirport} {
			places[stop] = true
			if len(stops) == 0 || stops[len(stops)-1] != stop {
				stops = append(stops, stop)
			}
		}
	}
	title := "Flight " + strings.Split(from, " (")[0] + " → " + strings.Split(to, " (")[0]
	switch {
	case back && len(places) > 2:
		for i := range stops {
			stops[i] = strings.Split(stops[i], " (")[0]
		}
		title = "Flight " + strings.Join(stops, " → ")
	case back:
		title += " and back"
	}
	if len(numbers) > 0 {
		title += " (" + strings.Join(numbers, ", ") + ")"
	}
	return title
}

// roundTitle is what M1 YOW-CUN and M2 CUN-YOW are called.
const roundTitle = "Flight YOW → CUN and back (M1, M2)"

// flightState is what must hold between a trip's bookings, its plan and its
// dates, whatever mails came: legs in departure order, an item for each
// journey of each flight and for each other booking, on its own date and under
// its own name, none for a flight nothing names, and the trip's dates from the
// first of them to the last. It returns each booking and each item's id by
// booking and part.
func flightState(t *testing.T, env *TestEnv, userID, tripID uuid.UUID, fail func(string, ...any)) (bookings map[uuid.UUID]dbgen.Booking, items map[string]uuid.UUID) {
	t.Helper()
	ctx, queries := context.Background(), dbgen.New(env.Pool)
	list, err := queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: userID})
	if err != nil {
		t.Fatalf("list bookings: %v", err)
	}
	plan, err := queries.ListItineraryItemsByTrip(ctx, tripID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	tr, err := queries.GetTripByID(ctx, dbgen.GetTripByIDParams{ID: tripID, UserID: userID})
	if err != nil {
		t.Fatalf("read trip: %v", err)
	}
	bookings, items = map[uuid.UUID]dbgen.Booking{}, map[string]uuid.UUID{}
	key := func(b uuid.UUID, part int) string { return fmt.Sprintf("%s/%d", b, part) }
	byKey := map[string]dbgen.ItineraryItem{}
	for _, it := range plan {
		k := key(it.BookingID.Bytes, int(it.BookingPart.Int16))
		if _, twice := byKey[k]; twice || !it.BookingPart.Valid {
			fail("item %q is a second one for its part, or for none", it.Title.String)
		}
		byKey[k], items[k] = it, it.ID
	}
	var first, last string
	// Of two times one of which is a date alone, only the dates compare.
	before := func(a, b string) bool {
		if a != "" && (len(a) == 10 || len(b) == 10) {
			return a[:min(10, len(a))] < b[:min(10, len(b))]
		}
		return a != "" && a < b
	}
	span := func(at string) {
		if at != "" {
			day := at[:10]
			if first == "" || day < first {
				first = day
			}
			last = max(last, day)
		}
	}
	for _, b := range list {
		bookings[b.ID] = b
		journeys := booking.FlightJourneys(booking.FlightLegs(b))
		if len(journeys) == 0 {
			loc, err := time.LoadLocation(b.Timezone.String)
			if err != nil {
				t.Fatalf("zone of %q: %v", b.Title, err)
			}
			at := ""
			if b.StartTime.Valid {
				at = b.StartTime.Time.In(loc).Format("2006-01-02T15:04")
			}
			journeys = [][]booking.FlightLeg{{{DepartureTime: at}}}
			if b.Type != "flight" && b.StartTime.Valid && b.EndTime.Valid && !b.EndTime.Time.Before(b.StartTime.Time) {
				span(b.EndTime.Time.In(loc).Format(time.DateOnly))
			}
			var names booking.FlightLeg
			if err := json.Unmarshal(jsonOr(b.DetailsJson), &names); b.Type == "flight" && at == "" && names.FlightNumber == "" &&
				(names.DepartureAirport+b.DepartureLocation.String == "" || names.ArrivalAirport+b.ArrivalLocation.String == "") {
				if it, ok := byKey[key(b.ID, 0)]; ok || err != nil {
					fail("%q names no flight and has item %q, %v", b.Title, it.Title.String, err)
				}
				continue
			}
		}
		if j := journeys[0]; b.Type == "flight" && b.EndTime.Valid && b.StartTime.Valid {
			start, end := b.StartTime.Time, b.EndTime.Time
			if end.Before(start) || end.Sub(start) > 48*time.Hour || (j[len(j)-1].ArrivalTime == "" && !strings.Contains(string(b.DetailsJson), "arrival_time")) {
				fail("%q runs %s to %s, for %v", b.Title, start, end, j)
			}
		}
		last := ""
		for part, j := range journeys {
			for _, l := range j {
				if before(l.DepartureTime, last) {
					fail("%q lists %s after %s", b.Title, l.DepartureTime, last)
				}
				last = max(l.DepartureTime, l.ArrivalTime)
				span(l.DepartureTime)
				span(l.ArrivalTime)
			}
			it, ok := byKey[key(b.ID, part)]
			delete(byKey, key(b.ID, part))
			if !ok {
				fail("%q has no item for journey %d, %v", b.Title, part, j)
				continue
			}
			title := b.Title
			if b.Type != "flight" {
				title = it.Title.String // as it was first named
			} else if part > 0 {
				title = booking.JourneyTitle(j)
			} else if b.EditedByPerson {
				title = it.Title.String
			} else if want := builtTitle(b); title != want {
				fail("flight %q, want it called %q", title, want)
			} else if len(journeys) > 1 {
				title = journeyName(j, len(j) > 1 && j[0].DepartureAirport == j[len(j)-1].ArrivalAirport, title)
			}
			switch off := len(slices.DeleteFunc(slices.Clone(j), func(l booking.FlightLeg) bool { return !booking.LegCancelled(b, l) })); off {
			case 0:
			case len(j):
				title = "Cancelled: " + title
			default:
				title = "Part cancelled: " + title
			}
			leaves := j[0].DepartureTime
			if leaves == "" {
				if it.Title.String != title || it.BookingDate.Valid || it.DayNumber.Int32 != 0 || it.StartTime.Valid {
					fail("item %q, for a booking that does not say when, is on day %d at %v", it.Title.String, it.DayNumber.Int32, it.StartTime)
				}
				continue
			}
			if date := it.BookingDate.Time.Format(time.DateOnly); it.Title.String != title || date != leaves[:10] {
				fail("journey %d of %q, %v, is item %q on %s", part, b.Title, j, it.Title.String, date)
			}
			if day := tr.StartDate.Time.AddDate(0, 0, int(it.DayNumber.Int32)-1); !day.Equal(it.BookingDate.Time) {
				fail("item %q for %s is shown on %s", it.Title.String, it.BookingDate.Time.Format(time.DateOnly), day.Format(time.DateOnly))
			}
			if len(leaves) == 10 || (j[0].DepartureTimezone == "" && b.Timezone.String == "" && (part > 0 || !b.StartTime.Valid)) {
				if it.StartTime.Valid || (part == 0 && b.StartTime.Valid) {
					fail("item %q leaves at %s, and the hour or its zone is not known", it.Title.String, it.StartTime.Time)
				}
			} else if zone, err := time.LoadLocation(it.Timezone.String); err != nil || it.StartTime.Time.In(zone).Format("2006-01-02T15:04") != leaves[:16] {
				fail("item %q leaves %s in %q, want %s", it.Title.String, it.StartTime.Time, it.Timezone.String, leaves)
			}
		}
	}
	for _, it := range byKey {
		fail("item %q stands for no journey", it.Title.String)
	}
	date := func(d pgtype.Date) string {
		if !d.Valid {
			return ""
		}
		return d.Time.Format(time.DateOnly)
	}
	if start, end := date(tr.StartDate), date(tr.EndDate); start != first || end != last {
		fail("the trip runs %s to %s, its flights %s to %s", start, end, first, last)
	}
	return bookings, items
}

func departures(b dbgen.Booking) string {
	var out []string
	for _, l := range booking.FlightLegs(b) {
		out = append(out, l.FlightNumber+" "+l.DepartureTime)
	}
	return strings.Join(out, ", ")
}

// anyJourneys makes up a trip of one to four journeys of one to three flights,
// and says where and when a next one could start.
func anyJourneys(r *rand.Rand) (journeys [][]booking.FlightLeg, here string, at time.Time) {
	airports := []string{"YOW", "YYZ", "CUN", "MEX", "JFK"}
	// May, as no clock changes then: an hour that is skipped has no time.
	here, at = airports[r.Intn(5)], time.Date(2027, 5, 5, 6, 0, 0, 0, time.UTC)
	for range 1 + r.Intn(4) {
		var j []booking.FlightLeg
		for range 1 + r.Intn(3) {
			to := airports[r.Intn(5)]
			for to == here {
				to = airports[r.Intn(5)]
			}
			// One number a route, as one flown twice has.
			j = append(j, booking.FlightLeg{FlightNumber: "M" + here[:1] + to[:1], DepartureAirport: here, ArrivalAirport: to,
				DepartureTime: at.Format("2006-01-02T15:04"), ArrivalTime: at.Add(2 * time.Hour).Format("2006-01-02T15:04"), DepartureTimezone: airportZones[here]})
			here, at = to, at.Add(time.Duration(3+r.Intn(3))*time.Hour)
		}
		journeys = append(journeys, j)
		at = at.Add(time.Duration(30+r.Intn(80)) * time.Hour)
	}
	return journeys, here, at
}

// Any itinerary, then any mail about some of it: the invariants of
// flightState, and that a mail either changes the booking it is about, no more
// journeys of it than the mail has, or leaves it as it was and is kept beside
// it. Sent again, neither adds a booking.
func TestIngestBooking_AnyMailAboutAnyFlight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	const layout = "2006-01-02T15:04"
	shift := func(legs []booking.FlightLeg, by time.Duration) []booking.FlightLeg {
		out := slices.Clone(legs)
		for i := range out {
			for _, s := range []*string{&out[i].DepartureTime, &out[i].ArrivalTime} {
				if at, err := time.Parse(layout, *s); err == nil {
					*s = at.Add(by).Format(layout)
				}
			}
		}
		return out
	}
	edit := func(legs []booking.FlightLeg, change func(i int, l *booking.FlightLeg)) []booking.FlightLeg {
		out := slices.Clone(legs)
		for i := range out {
			change(i, &out[i])
		}
		return out
	}
	renumber := func(i int, l *booking.FlightLeg) { l.FlightNumber = fmt.Sprintf("Z%d", i) }
	dateOnly := func(_ int, l *booking.FlightLeg) {
		l.DepartureTime, l.ArrivalTime = l.DepartureTime[:10], l.ArrivalTime[:min(10, len(l.ArrivalTime))]
	}
	outcomes := map[string]int{}

	for seed := range 1500 {
		r := rand.New(rand.NewSource(int64(seed)))
		journeys, here, at := anyJourneys(r)
		all := slices.Concat(journeys...)
		if r.Intn(5) == 0 {
			all = edit(all, func(_ int, l *booking.FlightLeg) { l.ArrivalTime = "" })
		}
		about := journeys[r.Intn(len(journeys))]
		moved := shift(about, time.Duration(r.Intn(145)-72)*time.Hour)
		direct := booking.FlightLeg{FlightNumber: "Z9", DepartureAirport: about[0].DepartureAirport, ArrivalAirport: about[len(about)-1].ArrivalAirport,
			DepartureTime: moved[0].DepartureTime, ArrivalTime: moved[len(moved)-1].ArrivalTime, DepartureTimezone: about[0].DepartureTimezone}
		one := about[r.Intn(len(about))]
		kinds := []struct {
			name   string
			legs   []booking.FlightLeg
			listed bool
		}{
			{"the itinerary again", all, true},
			{"the itinerary, moved", shift(all, time.Duration(r.Intn(240)-24)*time.Hour), true},
			{"the itinerary by other flights", edit(shift(all, 24*time.Hour), renumber), true},
			{"the itinerary without its first flight", append(slices.Clone(all[1:]), all[0])[:max(1, len(all)-1)], true},
			{"the itinerary without its last journey", slices.Concat(journeys[:max(1, len(journeys)-1)]...), true},
			{"the itinerary and more", append(slices.Clone(all), booking.FlightLeg{FlightNumber: "N1", DepartureAirport: here, ArrivalAirport: "LHR", DepartureTime: at.Format(layout), DepartureTimezone: airportZones[here]}), true},
			{"one journey", about, true},
			{"one journey, moved", moved, true},
			{"one journey, moved, with no arrivals", edit(moved, func(_ int, l *booking.FlightLeg) { l.ArrivalTime = "" }), true},
			{"one journey by other flights", edit(moved, renumber), true},
			{"one journey, now non-stop", []booking.FlightLeg{direct}, true},
			{"one journey, now non-stop, with no legs", []booking.FlightLeg{direct}, false},
			{"one flight", []booking.FlightLeg{one}, r.Intn(2) == 0},
			{"one flight, moved", shift([]booking.FlightLeg{one}, time.Duration(r.Intn(97)-48)*time.Hour), r.Intn(2) == 0},
			{"one flight by its number", edit([]booking.FlightLeg{one}, func(_ int, l *booking.FlightLeg) { l.DepartureAirport, l.ArrivalAirport = "", "" }), false},
			{"one flight by its time", edit([]booking.FlightLeg{one}, func(_ int, l *booking.FlightLeg) { l.FlightNumber, l.DepartureAirport, l.ArrivalAirport = "", "", "" }), false},
			{"the itinerary, with dates only", edit(all, dateOnly), true},
			{"one journey, with dates only", edit(about, dateOnly), true},
			{"one journey by its ends, with no time", []booking.FlightLeg{{DepartureAirport: direct.DepartureAirport, ArrivalAirport: direct.ArrivalAirport}}, false},
			{"another itinerary", edit(shift(all, 72*time.Hour), func(i int, l *booking.FlightLeg) {
				renumber(i, l)
				l.DepartureAirport, l.ArrivalAirport = []string{"LHR", "PUJ"}[i%2], []string{"LHR", "PUJ"}[(i+1)%2]
				l.DepartureTimezone = airportZones[l.DepartureAirport]
			}), true},
			{"another flight", []booking.FlightLeg{{FlightNumber: "Z1", DepartureAirport: "YUL", ArrivalAirport: "YTZ", DepartureTime: at.Format(layout), DepartureTimezone: airportZones["YUL"]}}, false},
		}
		kind := kinds[seed%len(kinds)]
		mail := flightMail("PNR1", "Trip flights", all, true)
		then := flightNotice("PNR1", "A later mail", kind.legs, kind.listed)
		fail := func(what string) func(string, ...any) {
			return func(format string, args ...any) {
				t.Errorf("seed %d, %s, %s: %s\nbooked %s\nmail   %s", seed, kind.name, what, fmt.Sprintf(format, args...), mail, then)
			}
		}

		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, mail)
		was, hadItems := flightState(t, env, user.ID, tripID, fail("the first mail"))
		updated := pasteBooking(t, env, user.ID, tripID, then).PreviousBookingId != ""
		now, items := flightState(t, env, user.ID, tripID, fail("the later mail"))

		for id, b := range was {
			if !updated {
				if a := now[id]; len(now) != 2 || string(a.DetailsJson) != string(b.DetailsJson) || a.Title != b.Title || a.StartTime != b.StartTime || a.UpdatedAt != b.UpdatedAt {
					fail("kept apart")("the booking changed, or the mail is not beside it: %v", now)
				}
				outcomes["apart"]++
				break
			}
			var legs []string
			for _, j := range booking.FlightJourneys(booking.FlightLegs(now[id])) {
				legs = append(legs, fmt.Sprint(j))
			}
			gone := 0
			for _, j := range booking.FlightJourneys(booking.FlightLegs(b)) {
				if !slices.Contains(legs, fmt.Sprint(j)) {
					gone++
				}
			}
			mailed := len(booking.FlightJourneys(kind.legs))
			whole := strings.HasPrefix(kind.name, "the itinerary") || kind.name == "another itinerary"
			if len(now) != 1 || (gone > mailed && !whole) {
				fail("merged")("%d bookings, %d journeys changed by a mail with %d", len(now), gone, mailed)
			}
			if departures(now[id]) != departures(b) && (strings.HasSuffix(kind.name, "dates only") || strings.HasSuffix(kind.name, "no time")) {
				fail("merged")("%s, by a mail that says nothing new, were %s", departures(now[id]), departures(b))
			}
			if kind.name == "another itinerary" {
				outcomes["replaced"]++
				break
			}
			outcomes["updated"]++
			ids := slices.Collect(maps.Values(items))
			for k, item := range hadItems {
				if !slices.Contains(ids, item) {
					fail("merged")("item %s is gone, and its journey is not", k)
				}
			}
		}
		for _, again := range []string{then, mail, then} {
			pasteBooking(t, env, user.ID, tripID, again)
			if again, _ := flightState(t, env, user.ID, tripID, fail("sent again")); len(again) > max(len(now), 2) || (!updated && len(again) != 2) {
				fail("sent again")("%d bookings, %d before", len(again), len(now))
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	if outcomes["updated"] < 100 || outcomes["apart"] < 100 || outcomes["replaced"] < 20 {
		t.Errorf("outcomes = %v: the mails no longer try all three", outcomes)
	}
}

// Mails of every kind about one trip, true to its itinerary or not, in any
// order: none fails, the invariants of flightState hold after each, one sent
// again at once adds nothing, and where all are true to it, and it is the
// first, no departure is lost.
func TestIngestBooking_MailsInAnyOrder(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	count := func(tripID uuid.UUID) (n int) {
		t.Helper()
		if err := env.Pool.QueryRow(context.Background(), "SELECT count(*) FROM bookings WHERE trip_id = $1", tripID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for seed := range 600 {
		r := rand.New(rand.NewSource(int64(seed)))
		journeys, _, _ := anyJourneys(r)
		// No flight has the number of another that day.
		onDay := map[string]int{}
		for i, l := range slices.Concat(journeys...) {
			onDay[l.FlightNumber+l.DepartureTime[:10]] = i
		}
		if len(onDay) < len(slices.Concat(journeys...)) {
			continue
		}
		asBooked := seed%2 == 0
		known := map[string]bool{}
		var sent []string
		tripID := newTrip(t, env, user.ID)
		for n := range 7 {
			about := journeys[r.Intn(len(journeys))]
			legs := slices.Concat(journeys...)
			if !asBooked && r.Intn(3) == 0 {
				// Something about the trip is not as it was.
				by := time.Duration(r.Intn(97)-48) * time.Hour
				legs, about = slices.Clone(legs), slices.Clone(about)
				for _, ls := range [][]booking.FlightLeg{legs, about} {
					for i := range ls {
						for _, s := range []*string{&ls[i].DepartureTime, &ls[i].ArrivalTime} {
							at, err := time.Parse("2006-01-02T15:04", *s)
							if err != nil {
								t.Fatal(err)
							}
							*s = at.Add(by).Format("2006-01-02T15:04")
						}
						if r.Intn(3) == 0 {
							ls[i].FlightNumber = fmt.Sprintf("Z%d", r.Intn(3))
						}
						if r.Intn(5) == 0 {
							ls[i].ArrivalTime = ""
						}
					}
				}
			}
			for i := range legs {
				if legs[i].ArrivalTime == "" {
					legs[i].ArrivalTime = legs[i].DepartureTime
				}
			}
			mail := map[string]any{}
			if asBooked && n == 0 {
				mail = mailKinds[0].mail(legs, nil, booking.FlightLeg{})
				mail["type"], mail["confirmation_code"] = "flight", "PNR1"
			} else if r.Intn(4) == 0 {
				if err := json.Unmarshal([]byte(otherMails[r.Intn(len(otherMails))]), &mail); err != nil {
					t.Fatal(err)
				}
			} else {
				mail = mailKinds[r.Intn(len(mailKinds))].mail(legs, about, about[r.Intn(len(about))])
				mail["type"] = "flight"
			}
			if r.Intn(8) != 0 {
				mail["confirmation_code"] = "PNR1"
			}
			if r.Intn(2) == 0 {
				mail["issued_at"] = fmt.Sprintf("2026-10-%02dT10:00:00Z", 1+r.Intn(5))
			}
			if r.Intn(6) == 0 {
				delete(mail, "mail_kind")
			}
			odd := r.Intn(12)
			if asBooked {
				odd = -1
			}
			switch odd {
			case 0:
				mail["type"] = "other"
			case 1:
				delete(mail, "timezone")
			case 2:
				mail["details"] = map[string]any{"flight_number": "M1", "legs": "M1, M2"}
				delete(mail, "end_time")
			case 3:
				delete(mail, "start_time")
				delete(mail, "end_time")
			}
			raw, err := json.Marshal(mail)
			if err != nil {
				t.Fatal(err)
			}
			// All in May: a trip follows no bookings months apart.
			raw = regexp.MustCompile("2027-0[234]-").ReplaceAll(raw, []byte("2027-05-"))
			sent = append(sent, string(raw))
			fail := func(format string, args ...any) {
				t.Errorf("seed %d: %s, after\n%s", seed, fmt.Sprintf(format, args...), strings.Join(sent, "\n"))
			}
			for again := range 2 {
				if seed%4 < 2 {
					aDayLater(t, env, tripID)
				}
				had := count(tripID)
				if _, err := bookingHandler(env, string(raw)).IngestBooking(auth.ContextWithUserID(context.Background(), user.ID),
					connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"})); err != nil {
					fail("IngestBooking: %v", err)
				}
				bookings, _ := flightState(t, env, user.ID, tripID, fail)
				leaves := map[string]bool{}
				for _, b := range bookings {
					if legs := booking.FlightLegs(b); len(legs) > 0 {
						for _, l := range legs {
							leaves[l.FlightNumber+" "+l.DepartureTime] = len(l.DepartureTime) > 10
						}
					} else if b.Type == "flight" && b.StartTime.Valid {
						leaves[b.StartTime.Time.String()] = true
					}
				}
				for at, timed := range known {
					if timed && !leaves[at] && asBooked {
						fail("%s is not known any longer", at)
					}
				}
				known = leaves
				if now := count(tripID); now != had && again == 1 && (mail["type"] == "flight" || mail["confirmation_code"] != nil) {
					fail("sent again, %d bookings became %d", had, now)
				}
			}
			if t.Failed() {
				t.FailNow()
			}
		}
	}
}

// An item is called what its flight is until the traveler calls it something
// else, and one they deleted stays deleted, wherever its journey comes to be
// in the booking.
func TestIngestBooking_ItemsKeepWithTheirJourneys(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	round := flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true)
	const home = "Flight CUN → YOW (M2)"
	for _, tc := range []struct{ name, change, then, want string }{
		{"a new flight, a new name", "", "M9 CUN-YOW 21T12:00", "Flight CUN → YOW (M9) | Flight YOW → CUN (M1)"},
		{"but not the traveler's", "UPDATE itinerary_items SET title = 'Home!' WHERE title = $1 AND trip_id = $2", "M9 CUN-YOW 21T12:00", "Flight YOW → CUN (M1) | Home!"},
		{"nor when it was deleted", "DELETE FROM itinerary_items WHERE title = $1 AND trip_id = $2", "M9 CUN-YOW 21T12:00", "Flight YOW → CUN (M1)"},
		{"nor when it is the first now", "DELETE FROM itinerary_items WHERE title = $1 AND trip_id = $2", "M1 YOW-CUN 24T08:00", "Flight YOW → CUN (M1)"},
		{"the first now, and the traveler's name", "UPDATE itinerary_items SET title = 'Home!' WHERE title = $1 AND trip_id = $2", "M1 YOW-CUN 24T08:00", "Flight YOW → CUN (M1) | Home!"},
		{"a journey in front", "UPDATE itinerary_items SET title = 'Home!' WHERE title = $1 AND trip_id = $2", "M0 YYZ-YOW 10T08:00>10T09:00, M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00",
			"Flight YOW → CUN (M1) | Flight YYZ → YOW (M0) | Home!"},
		{"another itinerary, all of it on the plan", "DELETE FROM itinerary_items WHERE title = $1 AND trip_id = $2", "P1 YUL-PUJ 14T08:00>14T12:00, P2 PUJ-YUL 21T12:00>21T17:00", "Flight PUJ → YUL (P2) | Flight YUL → PUJ (P1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			pasteBooking(t, env, user.ID, tripID, round)
			if tc.change != "" {
				if tag, err := env.Pool.Exec(ctx, tc.change, home, tripID); err != nil || tag.RowsAffected() != 1 {
					t.Fatalf("change the item: %v, %v", tag, err)
				}
			}
			if !pasteBooking(t, env, user.ID, tripID, flightNotice("PNR1", "Changed", readLegs(tc.then), true)).WasUpdated {
				t.Fatal("the mail was not merged into the booking")
			}
			var titles []string
			for _, l := range planLines(t, env, tripID) {
				titles = append(titles, strings.Split(l, " | ")[0])
			}
			if got := strings.Join(titles, " | "); got != tc.want {
				t.Errorf("planned %s, want %s", got, tc.want)
			}
		})
	}
}

// A price in a notice is most often a fee, and bookings of two types under one code,
// as an agency's and a package's are, stay two, whichever came first.
func TestIngestBooking_AMailAboutAFlightAndTheRestOfABooking(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	priced := func(mail string, cents int) string {
		return strings.Replace(mail, "{", fmt.Sprintf(`{"price_cents":%d,"currency":"CAD",`, cents), 1)
	}
	round := priced(flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true), 90000)
	bookings := func(tripID uuid.UUID) (out []dbgen.Booking) {
		t.Helper()
		out, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user.ID})
		if err != nil {
			t.Fatalf("list bookings: %v", err)
		}
		return out
	}
	for _, tc := range []struct {
		name, legs string
		want       int64
	}{
		{"a part", "M2 CUN-YOW 21T12:00>21T17:00", 90000},
		{"the first part", "M1 YOW-CUN 14T08:00>14T12:00", 90000},
		{"all of it", "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 21T12:00>21T17:00", 90000},
	} {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, round)
		pasteBooking(t, env, user.ID, tripID, priced(flightNotice("PNR1", "Changed", readLegs(tc.legs), true), 5000))
		if got := bookings(tripID); len(got) != 1 || got[0].PriceCents.Int64 != tc.want {
			t.Errorf("%s: %d bookings at %d, want one at %d", tc.name, len(got), got[0].PriceCents.Int64, tc.want)
		}
	}

	pass := `{"type":"other","confirmation_code":"PNR1","provider":"MA","title":"Lounge pass","start_time":"2027-03-20T10:00:00","timezone":"America/Cancun","details":{"notes":"Two guests"}}`
	resort := stay("PNR1", hotel, "2027-03-14", "2027-03-21")
	alone := flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false)
	for _, mails := range [][]string{
		{round, pass, resort}, {pass, round, resort}, {resort, pass, round}, {alone, resort, pass}, {resort, alone, pass}, {pass, resort, alone},
	} {
		tripID := newTrip(t, env, user.ID)
		for range 2 {
			for _, mail := range mails {
				pasteBooking(t, env, user.ID, tripID, mail)
			}
			got := bookings(tripID)
			for _, b := range got {
				if want := map[string]string{"flight": b.Title, "other": "Lounge pass", "hotel": hotel}[b.Type]; b.Title != want || len(got) != 3 {
					t.Errorf("%d bookings, the %s is %q, want three and %q", len(got), b.Type, b.Title, want)
				}
			}
			flightState(t, env, user.ID, tripID, t.Errorf)
		}
		// A later mail finds the booking of its own type, wherever that is.
		if got := pasteBooking(t, env, user.ID, tripID, strings.Replace(resort, "2027-03-21", "2027-03-22", 1)); !got.WasUpdated || got.Booking.Title != hotel {
			t.Errorf("a change to the hotel went to %q, updated %v", got.Booking.Title, got.WasUpdated)
		}
		if got := pasteBooking(t, env, user.ID, tripID, flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 13T09:00>13T13:00"), true)); !got.WasUpdated || !strings.HasPrefix(got.Booking.Title, "Flight YOW → CUN") {
			t.Errorf("a change to the flight went to %q, updated %v", got.Booking.Title, got.WasUpdated)
		}
		flightState(t, env, user.ID, tripID, t.Errorf)
	}

	// Three things of no type of their own, on one date, are three.
	tripWith := newTrip(t, env, user.ID)
	for range 2 {
		for _, title := range []string{"Insurance", "Parking", "Lounge"} {
			pasteBooking(t, env, user.ID, tripWith, fmt.Sprintf(`{"type":"other","confirmation_code":"PNR1","title":%q,"start_time":"2027-03-13","timezone":"America/Toronto"}`, title))
		}
	}
	if got := bookings(tripWith); len(got) != 3 {
		t.Errorf("%d bookings of three things on one date", len(got))
	}

	// With no code there is nothing to join the first two, and the third has
	// one that is another booking's.
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, stay("", hotel, "2027-03-14", "2027-03-21"))
	pasteBooking(t, env, user.ID, tripID, round)
	if got := pasteBooking(t, env, user.ID, tripID, resort); !got.WasUpdated || len(bookings(tripID)) != 2 {
		t.Errorf("the hotel's own mail, now with a code: updated %v, %d bookings", got.WasUpdated, len(bookings(tripID)))
	}
	flightState(t, env, user.ID, tripID, t.Errorf)
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, flightMail("", "No code", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true))
	pasteBooking(t, env, user.ID, tripID, resort)
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Package", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true))
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Contains(got, "M1 YOW-CUN 13T08:00") || len(got) != 2 {
		t.Errorf("booked %q, want the flight with no code to have the later mail, and the hotel", got)
	}
}

// Two bookings kept apart under one code are both there for later mails, and
// the same mail twice at once is kept once.
func TestIngestBooking_MailsKeptApartUnderOneCode(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	out := flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true)
	home := flightMail("PNR1", "Home", readLegs("M2 CUN-YOW 20T12:00>20T17:00"), true)
	moved := flightMail("PNR1", "Home, moved", readLegs("M2 CUN-YOW 22T12:00>22T17:00"), true)

	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, home)
	if !pasteBooking(t, env, user.ID, tripID, moved).WasUpdated {
		t.Error("a change to the flight kept apart was not merged into it")
	}
	want := []string{"M1 YOW-CUN 13T08:00", "M2 CUN-YOW 22T12:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}
	// Neither is the whole of the code, so neither gives way to another
	// itinerary.
	if pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Other", readLegs("P1 YUL-PUJ 14T08:00>14T12:00"), true)).WasUpdated {
		t.Error("a booking kept apart was replaced")
	}

	// The way out and the way home, each booked by its own mail, and then one
	// with both.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, home)
	both := flightMail("PNR1", "Both", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true)
	if !pasteBooking(t, env, user.ID, tripID, both).WasUpdated {
		t.Error("a mail with all of two bookings became a third")
	}
	pasteBooking(t, env, user.ID, tripID, both)
	if got := pasteBooking(t, env, user.ID, tripID, home); got.Booking.Title != "Flight CUN → YOW (M2)" {
		t.Errorf("the mail of the booking kept apart went to %q", got.Booking.Title)
	}
	want = []string{"M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00", "M2 CUN-YOW 20T12:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}

	// The same flight booked twice under codes of their own, and a mail with
	// none that is as near to each.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR2", "Out again", readLegs("M1 YOW-CUN 17T08:00>17T12:00"), true))
	if pasteBooking(t, env, user.ID, tripID, flightMail("", "Moved", readLegs("M1 YOW-CUN 15T08:00>15T12:00"), true)).WasUpdated {
		t.Error("a mail as near to two bookings was merged into one")
	}
	if pasteBooking(t, env, user.ID, tripID, flightMail("PNR3", "Other", readLegs("M1 YOW-CUN 25T08:00>25T12:00"), true)).WasUpdated {
		t.Fatal("a booking under another code was merged")
	}
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR4", "Beside it", readLegs("M7 YOW-CUN 25T10:00>25T14:00"), true))
	if pasteBooking(t, env, user.ID, tripID, flightNotice("", "Changed", readLegs("M9 YOW-CUN 25T12:00>25T16:00"), true)).WasUpdated {
		t.Error("a mail for another flight on the day of two was merged into one")
	}

	// Another itinerary replaces neither of two, even one with no more
	// journeys than it has.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, both)
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Side trip", readLegs("M3 YOW-YYZ 25T08:00>25T09:00"), true))
	if pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Other", readLegs("P1 YUL-PUJ 14T08:00>14T12:00"), true)).WasUpdated {
		t.Error("another itinerary replaced one of two bookings under its code")
	}

	// One it is the same as, before one it would add to, before one on that
	// day by another flight.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR2", "Another", readLegs("M7 YOW-CUN 13T09:00>13T13:00"), true))
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, flightMail("", "All", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true))
	want = []string{"M7 YOW-CUN 13T09:00", "M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, strings.ReplaceAll(both, "PNR1", "PNR2"))
	pasteBooking(t, env, user.ID, tripID, strings.ReplaceAll(both, "PNR1", ""))
	want = []string{"M1 YOW-CUN 13T08:00", "M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}

	// More than a week from the one there is, on either side of it.
	for _, day := range []string{"05", "21"} {
		tripID = newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, flightMail("", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true))
		if pasteBooking(t, env, user.ID, tripID, flightMail("", "Out", readLegs("M1 YOW-CUN "+day+"T08:00>"+day+"T12:00"), true)).WasUpdated {
			t.Errorf("a flight on the %s was merged into one on the 13th, with no code to join them", day)
		}
	}

	// Nearer to one of them.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	pasteBooking(t, env, user.ID, tripID, flightMail("PNR2", "Out again", readLegs("M1 YOW-CUN 17T08:00>17T12:00"), true))
	pasteBooking(t, env, user.ID, tripID, flightMail("", "Moved", readLegs("M1 YOW-CUN 16T08:00>16T12:00"), true))
	want = []string{"M1 YOW-CUN 13T08:00", "M1 YOW-CUN 16T08:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}

	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, out)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			_, err := bookingHandlerOn(env, today, home).IngestBooking(auth.ContextWithUserID(context.Background(), user.ID),
				connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"}))
			if err != nil {
				t.Errorf("IngestBooking: %v", err)
			}
		})
	}
	wg.Wait()
	want = []string{"M1 YOW-CUN 13T08:00", "M2 CUN-YOW 20T12:00"}
	if got := bookedFlights(t, env, user.ID, tripID); !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}
	flightState(t, env, user.ID, tripID, t.Errorf)
}

// Each of the statements that put a booking's items in line changes those of
// the trip it is given and, where it is told which to keep, not those.
func TestBookingItemStatements_ReachOnlyTheItemsTheyAreGiven(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, queries := context.Background(), dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripID, other := newTrip(t, env, user.ID), newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, homeNoLegs)
	id := pgtype.UUID{Bytes: uuid.MustParse(bookingID(t, env, tripID, "RT-1")), Valid: true}
	var kept uuid.UUID
	reset := func(part any) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, "DELETE FROM itinerary_items WHERE booking_id = $1", id); err != nil {
			t.Fatalf("clear items: %v", err)
		}
		for trip, titles := range map[uuid.UUID][]string{tripID: {"kept", "changed"}, other: {"elsewhere"}} {
			for _, title := range titles {
				var item uuid.UUID
				if err := env.Pool.QueryRow(ctx, "INSERT INTO itinerary_items (trip_id, booking_id, booking_part, title, day_number, order_in_day) VALUES ($1, $2, $3, $4, 5, 1) RETURNING id",
					trip, id, part, title).Scan(&item); err != nil {
					t.Fatalf("add item: %v", err)
				}
				if title == "kept" {
					kept = item
				}
			}
		}
	}
	items := func() string {
		t.Helper()
		var out string
		if err := env.Pool.QueryRow(ctx, "SELECT string_agg(concat_ws(' ', title, COALESCE(booking_part::text, '-'), day_number), ', ' ORDER BY title) FROM itinerary_items WHERE booking_id = $1", id).Scan(&out); err != nil {
			t.Fatalf("read items: %v", err)
		}
		return out
	}

	reset(0)
	if err := queries.ReleaseBookingItems(ctx, dbgen.ReleaseBookingItemsParams{BookingID: id, TripID: tripID, Parts: 1, Kept: []uuid.UUID{kept}}); err != nil {
		t.Fatalf("release: %v", err)
	}
	if got, want := items(), "changed - 5, elsewhere 0 5, kept 0 5"; got != want {
		t.Errorf("released: %s, want %s", got, want)
	}
	reset(1)
	if err := queries.DropLostBookingItems(ctx, dbgen.DropLostBookingItemsParams{BookingID: id, TripID: tripID, Parts: 1, Kept: []uuid.UUID{kept}}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if got, want := items(), "elsewhere 1 5, kept 1 5"; got != want {
		t.Errorf("dropped: %s, want %s", got, want)
	}
	reset(nil)
	if err := queries.KeepUnplacedItems(ctx, dbgen.KeepUnplacedItemsParams{TripID: tripID, Days: 2}); err != nil {
		t.Fatalf("keep: %v", err)
	}
	if got, want := items(), "changed - 7, elsewhere - 5, kept - 7"; got != want {
		t.Errorf("kept on their dates: %s, want %s", got, want)
	}
}

// Two flights that leave at one minute stay in the order they were booked in.
func TestIngestBooking_AnItemAtTheSameTimeGoesAfter(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, flightMail("AAA", "First", readLegs("M1 YOW-CUN 13T08:00"), false))
	pasteBooking(t, env, user.ID, tripID, flightMail("BBB", "Second", readLegs("P1 YUL-PUJ 13T08:00"), false))
	items, err := dbgen.New(env.Pool).ListItineraryItemsByTrip(context.Background(), tripID)
	if err != nil || len(items) != 2 || items[0].Title.String != "Flight YOW → CUN (M1)" || items[0].OrderInDay.Int32 != 1 || items[1].OrderInDay.Int32 != 2 {
		t.Errorf("items = %+v, %v; want First, then Second", items, err)
	}
}

// mailKinds are the mails an airline or an agency sends about a trip that is
// booked and stays as booked, given its flights and which of them, for one
// about a single flight, the mail is about.
var mailKinds = []struct {
	name string
	// names is set for a mail that says which flight it is about.
	names bool
	mail  func(legs []booking.FlightLeg, journey []booking.FlightLeg, one booking.FlightLeg) map[string]any
}{
	{"the itinerary again", true, func(legs, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "itinerary", "title": "Trip flights", "start_time": legs[0].DepartureTime, "timezone": legs[0].DepartureTimezone, "price_cents": 90000, "currency": "CAD", "details": map[string]any{"legs": legs}}
	}},
	{"an e-ticket receipt, with dates only", true, func(legs, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		legs = slices.Clone(legs)
		for i := range legs {
			legs[i].DepartureTime, legs[i].ArrivalTime = legs[i].DepartureTime[:10], legs[i].ArrivalTime[:10]
		}
		return map[string]any{"mail_kind": "itinerary", "title": "Trip flights", "start_time": legs[0].DepartureTime, "timezone": legs[0].DepartureTimezone, "details": map[string]any{"legs": legs, "flight_number": legs[0].FlightNumber}}
	}},
	{"an invoice, with the flights and no dates", true, func(legs, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		legs = slices.Clone(legs)
		for i := range legs {
			legs[i].DepartureTime, legs[i].ArrivalTime = "", ""
		}
		return map[string]any{"mail_kind": "notice", "title": "Invoice", "details": map[string]any{"legs": legs}}
	}},
	{"check-in is open", true, func(_, journey []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Check in now", "start_time": journey[0].DepartureTime, "timezone": journey[0].DepartureTimezone, "details": map[string]any{"legs": journey}}
	}},
	{"a reminder, by the ends of the journey and its date", true, func(_, journey []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "7 days to go", "start_time": journey[0].DepartureTime[:10], "timezone": journey[0].DepartureTimezone,
			"departure_location": journey[0].DepartureAirport, "arrival_location": journey[len(journey)-1].ArrivalAirport}
	}},
	{"a reminder, by the ends of the journey", true, func(_, journey []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Get ready to fly", "departure_location": journey[0].DepartureAirport, "arrival_location": journey[len(journey)-1].ArrivalAirport}
	}},
	{"a boarding pass", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Boarding pass", "start_time": one.DepartureTime, "end_time": one.ArrivalTime, "timezone": one.DepartureTimezone, "num_guests": 1,
			"details": map[string]any{"flight_number": one.FlightNumber, "departure_airport": one.DepartureAirport, "arrival_airport": one.ArrivalAirport, "seat": "4A", "departure_terminal": "1"}}
	}},
	{"a seat, by number and date", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your seat", "start_time": one.DepartureTime[:10], "timezone": one.DepartureTimezone, "details": map[string]any{"flight_number": one.FlightNumber, "seat": "4A"}}
	}},
	{"a seat, by number and date with no zone", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your seat", "start_time": one.DepartureTime[:10], "details": map[string]any{"flight_number": one.FlightNumber, "seat": "4A"}}
	}},
	{"a seat, by number", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your seat", "details": map[string]any{"flight_number": strings.ToLower(one.FlightNumber), "seat": "4A"}}
	}},
	{"a meal, by number without the airline", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your meal", "start_time": one.DepartureTime, "timezone": one.DepartureTimezone, "details": map[string]any{"flight_number": strings.TrimPrefix(one.FlightNumber, "AC "), "airline": "Air Canada"}}
	}},
	{"a gate, by airports and date", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Gate B12", "start_time": one.DepartureTime[:10], "timezone": one.DepartureTimezone,
			"details": map[string]any{"departure_airport": one.DepartureAirport, "arrival_airport": one.ArrivalAirport, "flight_number": one.FlightNumber}}
	}},
	{"another aircraft, by number, airports and times", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		one.Airline = "Operated by Partner Air"
		return map[string]any{"mail_kind": "notice", "title": "Change of aircraft", "start_time": one.DepartureTime, "end_time": one.ArrivalTime, "timezone": one.DepartureTimezone,
			"details": map[string]any{"legs": []booking.FlightLeg{one}, "aircraft": "A220"}}
	}},
	{"another terminal, by number", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your terminal has changed", "details": map[string]any{"flight_number": one.FlightNumber, "departure_terminal": "3"}}
	}},
	{"a flight cancelled", true, func(_, _ []booking.FlightLeg, one booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Flight cancelled", "start_time": one.DepartureTime, "timezone": one.DepartureTimezone, "details": map[string]any{"legs": []booking.FlightLeg{one}}}
	}},
	{"a receipt", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your receipt", "price_cents": 90000, "currency": "CAD"}
	}},
	{"a receipt, on the day it was bought", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your receipt", "start_time": "2027-02-05T10:00", "timezone": "America/Toronto", "address": "1 Airline Way, Dorval", "price_cents": 90000, "currency": "CAD"}
	}},
	{"a bag fee, on the day it was bought", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Bag fee", "start_time": "2027-03-03", "timezone": "America/Toronto", "price_cents": 5000, "currency": "CAD", "details": map[string]any{"airline": "Air Canada", "legs": []any{}}}
	}},
	{"a seat fee, with no details", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Seat fee", "price_cents": 2500, "currency": "USD", "details": nil}
	}},
	{"a booking cancelled", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your booking is cancelled", "start_time": "2027-03-01T10:00:00Z", "end_time": "2027-03-01T11:00:00Z", "details": map[string]any{"passengers": []string{"A. Traveler"}}}
	}},
	{"a refund", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Refund issued", "price_cents": -90000, "currency": "CAD", "details": map[string]any{"legs": nil}}
	}},
	{"an upgrade, with a cabin alone", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "You are upgraded", "details": map[string]any{"cabin_class": "Business", "seat": "2C"}}
	}},
	{"your trip to somewhere", false, func(_, journey []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "Your trip is coming up", "arrival_location": journey[0].ArrivalAirport}
	}},
	{"points earned, after the trip", false, func(_, _ []booking.FlightLeg, _ booking.FlightLeg) map[string]any {
		return map[string]any{"mail_kind": "notice", "title": "You earned 1,200 points", "start_time": "2027-04-02", "timezone": "America/Toronto"}
	}},
}

// otherMails are what comes under an airline's or an agency's code and is no
// flight, with the days it is for.
var otherMails = []string{
	`{"type":"hotel","title":"Hacienda","provider":"Agency","start_time":"2027-03-14T15:00","end_time":"2027-03-19T11:00","timezone":"America/Cancun"}`,
	`{"type":"hotel","title":"Hacienda","provider":"Agency","start_time":"2027-03-14","end_time":"2027-03-19","timezone":"America/Cancun","details":{"hotel_name":"Hacienda"}}`,
	`{"type":"vacation_rental","title":"Villa","start_time":"2027-03-14T15:00","end_time":"2027-03-22T11:00","timezone":"America/Cancun"}`,
	`{"type":"car_rental","title":"Compact car","provider":"Rentals","start_time":"2027-03-13T14:00","end_time":"2027-03-20T10:00-05:00","timezone":"America/Cancun"}`,
	`{"type":"transfer","title":"Airport transfer","start_time":"2027-03-13T12:30","timezone":"America/Cancun","details":{"flight_number":"AC 101"}}`,
	`{"type":"other","title":"Lounge pass","provider":"Lounge","start_time":"2027-03-13T05:00","end_time":"2027-03-13T07:00","timezone":"America/Toronto"}`,
	`{"type":"other","title":"Lounge pass","start_time":"2027-03-12T20:00","timezone":"America/Toronto"}`,
	`{"type":"other","title":"Lounge pass"}`,
	`{"type":"other","title":"Travel insurance","start_time":"2027-03-13","end_time":"2027-03-20","timezone":"America/Toronto","price_cents":4000,"currency":"CAD"}`,
	`{"type":"other","title":"Airport parking","address":"Lot 4, Ottawa"}`,
	`{"type":"other","title":"Seat maps","start_time":"2027-03-13","timezone":"America/Toronto"}`,
	`{"type":"train","title":"Rail to the airport","start_time":"2027-03-13T03:00","timezone":"America/Toronto"}`,
	`{"type":"tour","title":"Reef tour","start_time":"2027-03-15T09:00","timezone":"America/Cancun"}`,
}

// Every kind of mail there is about a trip that stays as booked, before its
// itinerary and after it, and each sent twice: none fails, none adds a flight
// or takes a time away, one that names no flight changes neither the plan nor
// the trip's dates, and what is no flight is a booking of its own.
func TestIngestBooking_EveryKindOfMailAboutATrip(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	itineraries := []struct {
		name, legs string
		listed     bool
	}{
		{"one flight", "AC101 YOW-CUN 13T08:00>13T12:00", false},
		{"there and back", "AC101 YOW-CUN 13T08:00>13T12:00, AC102 CUN-YOW 20T12:00>20T17:00", true},
		{"one way with a connection", "AC101 YOW-YYZ 13T06:00>13T07:00, AC103 YYZ-CUN 13T09:00>13T12:00", true},
		{"there and back with connections", "AC101 YOW-YYZ 13T06:00>13T07:00, AC103 YYZ-CUN 13T09:00>13T12:00, AC104 CUN-YYZ 20T12:00>20T17:00, AC105 YYZ-YOW 20T19:00>20T20:00", true},
	}
	encode := func(mail map[string]any) string {
		mail["confirmation_code"] = "PNR1"
		if mail["type"] == nil {
			mail["type"], mail["provider"] = "flight", "Air Canada"
		}
		out, err := json.Marshal(mail)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	list := func(tripID uuid.UUID, ofFlights bool) (out []dbgen.Booking) {
		t.Helper()
		all, err := dbgen.New(env.Pool).ListBookingsByTrip(context.Background(), dbgen.ListBookingsByTripParams{TripID: pgtype.UUID{Bytes: tripID, Valid: true}, UserID: user.ID})
		if err != nil {
			t.Fatalf("list bookings: %v", err)
		}
		return slices.DeleteFunc(all, func(b dbgen.Booking) bool { return (b.Type == "flight") != ofFlights })
	}
	for _, it := range itineraries {
		legs := readLegs(it.legs)
		for i := range legs {
			legs[i].FlightNumber = strings.Replace(legs[i].FlightNumber, "AC", "AC ", 1)
		}
		itinerary := strings.Replace(flightMail("PNR1", "Trip flights", legs, it.listed), `"provider":"MA"`, `"provider":"Air Canada"`, 1)
		journeys := booking.FlightJourneys(legs)
		booked := func(t *testing.T, tripID uuid.UUID, when string) {
			t.Helper()
			flights := list(tripID, true)
			if len(flights) != 1 {
				t.Errorf("%s: %d flight bookings, want one: %q", when, len(flights), bookedFlights(t, env, user.ID, tripID))
				return
			}
			b := flights[0]
			if got := b.StartTime.Time.UTC().Format("2006-01-02T15:04"); !b.StartTime.Valid || got != utcOf(t, legs[0]) {
				t.Errorf("%s: starts %s, want %s", when, got, utcOf(t, legs[0]))
			}
			got := booking.FlightLegs(b)
			if len(got) == 0 && !it.listed {
				return
			}
			if len(got) != len(legs) {
				t.Errorf("%s: %d legs, want %d", when, len(got), len(legs))
				return
			}
			for i, l := range got {
				if w := legs[i]; !strings.HasPrefix(l.DepartureTime, w.DepartureTime) || (it.listed && l.ArrivalTime != w.ArrivalTime) || l.DepartureAirport != w.DepartureAirport || l.ArrivalAirport != w.ArrivalAirport {
					t.Errorf("%s: flight %d is %+v, want %+v", when, i, l, w)
				}
			}
		}
		for _, kind := range mailKinds {
			for i, j := range journeys {
				for k, one := range j {
					if i+k > 0 && !kind.names {
						continue
					}
					mail := encode(kind.mail(legs, j, one))
					t.Run(fmt.Sprintf("%s, %s, journey %d flight %d", it.name, kind.name, i, k), func(t *testing.T) {
						tripID := newTrip(t, env, user.ID)
						pasteBooking(t, env, user.ID, tripID, itinerary)
						plan, dates := planLines(t, env, tripID), tripState(t, env, tripID)
						for _, m := range []string{mail, mail, itinerary, mail} {
							aDayLater(t, env, tripID)
							pasteBooking(t, env, user.ID, tripID, m)
							booked(t, tripID, "after")
							flightState(t, env, user.ID, tripID, t.Errorf)
							if got := planLines(t, env, tripID); !slices.Equal(got, plan) || tripState(t, env, tripID) != dates {
								t.Errorf("after: plan %q, trip %s\nwant %q, %s", got, tripState(t, env, tripID), plan, dates)
							}
						}

						tripID = newTrip(t, env, user.ID)
						for range 2 {
							pasteBooking(t, env, user.ID, tripID, mail)
							flightState(t, env, user.ID, tripID, t.Errorf)
							if got := planLines(t, env, tripID); len(list(tripID, true)) != 1 || (len(got) == 0) == kind.names {
								t.Errorf("before: %d bookings, plan %q", len(list(tripID, true)), got)
							}
						}
						for _, m := range []string{itinerary, itinerary, mail} {
							aDayLater(t, env, tripID)
							pasteBooking(t, env, user.ID, tripID, m)
							booked(t, tripID, "before")
							flightState(t, env, user.ID, tripID, t.Errorf)
						}
						// A mail that spells a number its own way gives the booking that.
						if got := planLines(t, env, tripID); !slices.EqualFunc(got, plan, strings.EqualFold) || !strings.EqualFold(tripState(t, env, tripID), dates) {
							t.Errorf("before: plan %q, trip %s\nwant %q, %s", got, tripState(t, env, tripID), plan, dates)
						}
					})
				}
			}
		}
		for i, raw := range otherMails {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
				t.Fatal(err)
			}
			mail := encode(parsed)
			t.Run(fmt.Sprintf("%s, %s %d", it.name, parsed["title"], i), func(t *testing.T) {
				for _, order := range [][]string{{itinerary, mail, mail, itinerary}, {mail, mail, itinerary, itinerary, mail}} {
					tripID := newTrip(t, env, user.ID)
					for _, m := range order {
						aDayLater(t, env, tripID)
						pasteBooking(t, env, user.ID, tripID, m)
						flightState(t, env, user.ID, tripID, t.Errorf)
					}
					booked(t, tripID, "in all")
					if got := list(tripID, false); len(got) != 1 || got[0].Title != parsed["title"] || got[0].Type != parsed["type"] {
						t.Errorf("beside the flight: %+v, want the %s", got, parsed["title"])
					}
				}
			})
		}
	}
}

func utcOf(t *testing.T, l booking.FlightLeg) string {
	t.Helper()
	loc, err := time.LoadLocation(l.DepartureTimezone)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02T15:04", l.DepartureTime, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at.UTC().Format("2006-01-02T15:04")
}

func jsonOr(details []byte) []byte {
	if len(details) == 0 {
		return []byte("{}")
	}
	return details
}

// A receipt adds what a booking has nothing of and changes nothing else, even
// where the traveler has edited it; one that comes first is filled by the mail
// that names its flight, unless the traveler has made it theirs.
func TestIngestBooking_AMailThatNamesNoFlight(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	round := flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true)
	const fee = `{"type":"flight","confirmation_code":"PNR1","provider":"Shop","title":"Seat fee","num_guests":2,"price_cents":2500,"currency":"USD","details":{"seat":"4A","cabin_class":"Economy"}}`
	const fare = `{"type":"flight","confirmation_code":"PNR1","provider":"Shop","title":"Receipt","start_time":"2027-02-05T10:00","timezone":"America/Toronto","price_cents":90000,"currency":"CAD","details":{"cabin_class":"Business"}}`
	read := func(tripID uuid.UUID) string {
		t.Helper()
		var out string
		if err := env.Pool.QueryRow(ctx, `SELECT string_agg(concat_ws(' | ', title, provider, num_guests, price_cents, currency, details_json->>'seat', details_json->>'cabin_class', details_json->'legs'->0->>'departure_time'), E'\n' ORDER BY apart_key)
			FROM bookings WHERE trip_id = $1`, tripID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	edit := func(tripID uuid.UUID) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET title = 'Mine', edited_by_person = TRUE WHERE trip_id = $1", tripID); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		then []any // mails, and edit
		want string
	}{
		{"fills what is empty, once", []any{round, fee, fare}, roundTitle + " | MA | 2 | 2500 | USD | 2027-03-13T08:00"},
		{"but for a refund, and what is of another type", []any{flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true),
			`{"type":"flight","confirmation_code":"PNR1","title":"Refund","price_cents":-90000,"currency":"CAD"}`,
			`{"type":"other","confirmation_code":"PNR1","title":"","details":{"cabin_class":"Business"}}`}, "Flight YOW → CUN (M1) | MA | 2027-03-13T08:00"},
		{"after the traveler's edit", []any{round, edit, fee}, "Mine | MA | 2 | 2500 | USD | 2027-03-13T08:00"},
		{"before a change", []any{round, fee, fare, flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true)}, roundTitle + " | MA | 2 | 2500 | USD | 2027-03-14T08:00"},
		{"a reminder and the itinerary again, before a change", []any{round, `{"type":"flight","confirmation_code":"PNR1","title":"Seat","details":{"flight_number":"M1"}}`, round,
			flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true)}, roundTitle + " | MA | 2027-03-14T08:00"},
		{"two changes", []any{round, flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true),
			flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 15T08:00>15T12:00"), true)}, roundTitle + " | MA | 2027-03-15T08:00"},
		{"two new names", []any{stay("PNR1", "Hacienda", "2027-03-13", "2027-03-20"), stay("PNR1", "Villa", "2027-03-13", "2027-03-20"), stay("PNR1", "Casa", "2027-03-13", "2027-03-20")}, "Casa | Casa"},
		{"first, then the itinerary", []any{fee, fare, round}, roundTitle + " | MA | 2 | 2500 | USD | 4A | Economy | 2027-03-13T08:00"},
		{"first, then the itinerary and a change", []any{fee, round, flightNotice("PNR1", "Changed", readLegs("M1 YOW-CUN 14T08:00>14T12:00"), true)}, roundTitle + " | MA | 2 | 2500 | USD | 4A | Economy | 2027-03-14T08:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			for _, step := range tc.then {
				aDayLater(t, env, tripID)
				if change, ok := step.(func(uuid.UUID)); ok {
					change(tripID)
				} else {
					pasteBooking(t, env, user.ID, tripID, step.(string))
				}
			}
			if got := read(tripID); got != tc.want {
				t.Errorf("booked %s, want %s", got, tc.want)
			}
		})
	}

	// And two of the way home alone.
	tripID := newTrip(t, env, user.ID)
	for _, legs := range []string{"M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00", "M2 CUN-YOW 21T12:00>21T17:00", "M2 CUN-YOW 22T12:00>22T17:00"} {
		pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Trip flights", readLegs(legs), true))
		aDayLater(t, env, tripID)
	}
	if got, want := bookedFlights(t, env, user.ID, tripID), []string{"M1 YOW-CUN 13T08:00, M2 CUN-YOW 22T12:00"}; !slices.Equal(got, want) {
		t.Errorf("booked %q, want %q", got, want)
	}

	// Nor is it a second flight, which might be the way back.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, strings.Replace(fee, "PNR1", "PNR9", 1))
	pasteBooking(t, env, user.ID, tripID, stay("PNR8", hotel, "2027-03-13", "2027-03-20"))
	if gap := pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true)).CoverageGap; gap == nil || gap.Type != booking.GapNoReturnTransport {
		t.Errorf("gap = %v, want no return", gap)
	}

	// With no code it is nobody's, though a flight leaves the day it was bought.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, round)
	planned := planLines(t, env, tripID)
	for range 2 {
		got := pasteBooking(t, env, user.ID, tripID, `{"type":"flight","title":"Bag fee","provider":"MA","start_time":"2027-03-13","timezone":"America/Toronto","price_cents":5000,"currency":"CAD"}`)
		if now := planLines(t, env, tripID); got.Booking.Title != "Bag fee" || !slices.Equal(now, planned) || strings.Count(read(tripID), "Bag fee") != 1 {
			t.Errorf("a fee with no code went to %q: %q, planned %q", got.Booking.Title, read(tripID), now)
		}
	}

	// The traveler's own booking is not taken for the itinerary's, which is
	// beside it, and stays one.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, fee)
	edit(tripID)
	for range 2 {
		pasteBooking(t, env, user.ID, tripID, round)
		if got := bookedFlights(t, env, user.ID, tripID); len(got) != 2 || !strings.HasPrefix(got[0], "Mine: ") || got[1] != "M1 YOW-CUN 13T08:00, M2 CUN-YOW 20T12:00" {
			t.Errorf("booked %q, want the traveler's and the itinerary", got)
		}
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-20")
	}
	// The itinerary is still the only one of its code.
	if got := pasteBooking(t, env, user.ID, tripID, flightMail("PNR1", "Rebooked", readLegs("P1 YUL-PUJ 14T08:00>14T12:00, P2 PUJ-YUL 21T12:00>21T17:00"), true)); !got.WasUpdated || got.Booking.Title != "Flight YUL → PUJ and back (P1, P2)" {
		t.Errorf("another itinerary went to %q, updated %v", got.Booking.Title, got.WasUpdated)
	}

	// Of several bookings under the code, the one that had it first.
	for _, before := range [][]string{nil, {stay("PNR1", hotel, "2027-03-13", "2027-03-20")}} {
		tripID = newTrip(t, env, user.ID)
		for _, mail := range append(before, flightMail("PNR1", "Out", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), true), flightMail("PNR1", "Home", readLegs("M2 CUN-YOW 20T12:00>20T17:00"), true)) {
			pasteBooking(t, env, user.ID, tripID, mail)
		}
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET created_at = created_at + interval '1 minute', updated_at = updated_at + interval '1 minute' WHERE trip_id = $1 AND title LIKE 'Flight YOW%'", tripID); err != nil {
			t.Fatal(err)
		}
		if got := pasteBooking(t, env, user.ID, tripID, fee); got.Booking.Title != "Flight YOW → CUN (M1)" {
			t.Errorf("the fee went to %q", got.Booking.Title)
		}
	}

	// Something with no type of its own is known by its name.
	tripID = newTrip(t, env, user.ID)
	for _, when := range []string{"", `,"start_time":"2027-03-13T05:00","timezone":"America/Toronto"`, ""} {
		got := pasteBooking(t, env, user.ID, tripID, `{"type":"other","confirmation_code":"PNR1","title":"Parking"`+when+`}`)
		pasteBooking(t, env, user.ID, tripID, `{"type":"other","confirmation_code":"PNR1","title":"Insurance"}`)
		var n int
		if err := env.Pool.QueryRow(ctx, "SELECT count(*) FROM bookings WHERE trip_id = $1", tripID).Scan(&n); err != nil || n != 2 {
			t.Errorf("%d bookings of parking and insurance, %v", n, err)
		}
		if when != "" && got.Booking.StartTime == nil {
			t.Errorf("the parking's time was not taken: %v", got.Booking)
		}
	}

	// One mail read as another type the second time, or whose booking the
	// traveler has renamed, is still one.
	mail := func(kind, title, rest string) string {
		return fmt.Sprintf(`{"type":%q,"confirmation_code":"PNR1","title":%q%s}`, kind, title, rest)
	}
	const at = `,"start_time":"2027-03-13T15:00","timezone":"America/Cancun"`
	for _, tc := range []struct {
		first, then string
		want        int
	}{
		{mail("flight", "Way out", at+`,"mail_kind":"itinerary","details":{"flight_number":"M1"}`), mail("other", "Way out", at), 2},
		{mail("other", "Way out", at), mail("flight", "Way out", at+`,"details":{"flight_number":"M1"}`), 1},
		{mail("hotel", "Villa", at), mail("vacation_rental", "The villa", at), 1},
		{mail("hotel", "Villa", at), mail("tour", "Villa", at), 2},
		{round, mail("other", "", `,"price_cents":100,"currency":"CAD"`), 1},
	} {
		tripID = newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, tc.first)
		for range 2 {
			pasteBooking(t, env, user.ID, tripID, tc.then)
		}
		if got := strings.Split(read(tripID), "\n"); len(got) != tc.want {
			t.Errorf("%s, then %s: %q, want %d", tc.first, tc.then, got, tc.want)
		}
	}
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, round)
	pasteBooking(t, env, user.ID, tripID, mail("other", "Lounge pass", ""))
	if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET title = 'Our lounge', edited_by_person = TRUE WHERE trip_id = $1 AND type = 'other'", tripID); err != nil {
		t.Fatal(err)
	}
	pasteBooking(t, env, user.ID, tripID, mail("other", "Lounge pass", ""))
	if got := strings.Split(read(tripID), "\n"); len(got) != 2 {
		t.Errorf("a pass sent again after the traveler renamed it: %q", got)
	}

	// Whatever hotel mail is first under a flight's code, its key is the one,
	// so that two at once cannot both be first.
	pasteBooking(t, env, user.ID, tripID, stay("PNR1", hotel, "2027-03-13", "2027-03-20"))
	var key string
	if err := env.Pool.QueryRow(ctx, "SELECT apart_key FROM bookings WHERE trip_id = $1 AND type = 'hotel'", tripID).Scan(&key); err != nil || key != "-hotel" {
		t.Errorf("the hotel's key is %q, %v", key, err)
	}

	// A second booking of one type under a code is found before one of
	// another type that had the code first.
	tripID = newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, stay("PNR1", hotel, "2027-03-13", "2027-03-20"))
	pasteBooking(t, env, user.ID, tripID, `{"type":"train","confirmation_code":"PNR1","title":"Rail","start_time":"2027-03-13T05:00","timezone":"America/Toronto"}`)
	if got := pasteBooking(t, env, user.ID, tripID, `{"type":"train","confirmation_code":"PNR1","title":"Rail","start_time":"2027-03-13T06:00","timezone":"America/Toronto"}`); !got.WasUpdated || got.Booking.Title != "Rail" {
		t.Errorf("the train's new time went to %q, updated %v", got.Booking.Title, got.WasUpdated)
	}
}

// The one flight of a list that leaves out when it leaves, or most of which it
// is, is the one the rest of the mail names: nothing of it is lost, no mail of
// it is another flight, and it takes a change.
func TestIngestBooking_AListOfOneFlightThatSaysLittle(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	mail := func(title, when, details string) string {
		if when != "" {
			when = fmt.Sprintf(`"start_time":%q,"timezone":"America/Toronto",`, when)
		}
		kind := "notice"
		if title == "Out" {
			kind = "itinerary"
		}
		return fmt.Sprintf(`{"type":"flight","mail_kind":%q,"confirmation_code":"PNR1","title":%q,%s"details":{%s}}`, kind, title, when, details)
	}
	const flight = `"flight_number":"AC100","departure_airport":"YOW","arrival_airport":"CUN"`
	itinerary := func(when, legs string) string {
		if legs == "" {
			return mail("Out", when, flight)
		}
		return mail("Out", when, flight+`,"legs":[`+legs+`]`)
	}
	const at, later = "2027-03-13T08:00", "2027-03-14T08:00"
	seat, seatOnDate := mail("Seat", "", `"flight_number":"AC100","seat":"14C"`), mail("Seat", "2027-03-13", `"flight_number":"AC100","seat":"14C"`)
	noZone := strings.Replace(seatOnDate, `"timezone":"America/Toronto",`, "", 1)
	route := mail("Seat", "", flight+`,"seat":"14C"`)
	for _, legs := range []string{
		`{"flight_number":"AC100","departure_airport":"YOW","arrival_airport":"CUN"}`, `{"flight_number":"AC100"}`, `{"arrival_airport":"CUN"}`, `{"departure_airport":"YOW"}`,
		`{"airline":"Air Canada","cabin":"Economy"}`, `{"cabin":"Economy"},{"cabin":"Economy"}`,
	} {
		receipt := mail("Receipt", "", `"legs":[`+legs+`]`)
		// Of one that names no flight, no leg is the itinerary's.
		two := mail("Receipt", "", `"legs":[{"arrival_airport":"CUN"},{"arrival_airport":"YOW"}]`)
		for _, mails := range [][]string{
			{itinerary(at, legs), seat}, {itinerary(at, legs), seatOnDate}, {itinerary(at, legs), noZone}, {itinerary(at, legs), route}, {itinerary(at, legs), itinerary(at, legs)},
			{itinerary(at, legs), receipt, seatOnDate}, {itinerary(at, ""), itinerary(at, legs), seat}, {itinerary(at, ""), receipt, route}, {itinerary(at, ""), receipt, receipt, itinerary(at, "")},
			{receipt, itinerary(at, ""), route}, {receipt, itinerary(at, legs), seatOnDate}, {receipt, receipt, itinerary(at, ""), noZone, itinerary(at, "")},
			{two, itinerary(at, ""), route}, {itinerary(at, ""), two, seatOnDate, itinerary(at, legs)},
		} {
			for _, change := range []string{"", itinerary(later, "")} {
				tripID := newTrip(t, env, user)
				for _, m := range append(slices.Clone(mails), change) {
					if m != "" {
						aDayLater(t, env, tripID)
						pasteBooking(t, env, user, tripID, m)
					}
				}
				flightState(t, env, user, tripID, t.Errorf)
				want := "Flight YOW → CUN (AC100) | 0 | 2027-03-13 | 1 | 03-13 13:00 | "
				if change != "" {
					want = "Flight YOW → CUN (AC100) | 0 | 2027-03-14 | 1 | 03-14 12:00 | "
				}
				if got := planLines(t, env, tripID); len(got) != 1 || !strings.HasPrefix(got[0], want) {
					t.Errorf("planned %q, want %s, after\n%s\n%s", got, want, strings.Join(mails, "\n"), change)
				}
			}
		}
	}
}

// A mail with a date and no time of day never gives midnight for a time, and a
// time the traveler or a later mail gives is taken.
func TestIngestBooking_ADateWithNoTime(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	on := func(when string) string {
		return fmt.Sprintf(`{"type":"flight","mail_kind":"itinerary","confirmation_code":"PNR1","title":"Out","start_time":%q,"timezone":"America/Toronto","details":{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN"}}`, when)
	}
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"alone", []string{on("2027-03-13")}, "Flight YOW → CUN (M1) | 0 | 2027-03-13 | 1 | - | "},
		{"then its time", []string{on("2027-03-13"), on("2027-03-13T08:00")}, "Flight YOW → CUN (M1) | 0 | 2027-03-13 | 1 | 03-13 13:00 | "},
		{"after its time", []string{on("2027-03-13T08:00"), on("2027-03-13")}, "Flight YOW → CUN (M1) | 0 | 2027-03-13 | 1 | 03-13 13:00 | "},
		{"after a time another day", []string{on("2027-03-13T08:00"), on("2027-03-15")}, "Flight YOW → CUN (M1) | 0 | 2027-03-13 | 1 | 03-13 13:00 | "},
	} {
		tripID := newTrip(t, env, user)
		for _, mail := range tc.mails {
			pasteBooking(t, env, user, tripID, mail)
		}
		if got := planLines(t, env, tripID); len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
			t.Errorf("%s: planned %q, want %s", tc.name, got, tc.want)
		}
		flightState(t, env, user, tripID, t.Errorf)
	}

	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, stay("PNR1", hotel, "2027-03-13", "2027-03-20"))
	planned := planLines(t, env, tripID)
	pasteBooking(t, env, user, tripID, `{"type":"hotel","confirmation_code":"PNR1","title":"Your stay","start_time":"2027-03-13","end_time":"2027-03-20","timezone":"America/Cancun"}`)
	if got := planLines(t, env, tripID); !slices.Equal(got, planned) {
		t.Errorf("a reminder of the stay: planned %q, want %q", got, planned)
	}

	tripID = newTrip(t, env, user)
	id := pasteBooking(t, env, user, tripID, on("2027-03-13")).Booking.Id
	at := time.Date(2027, 3, 14, 13, 0, 0, 0, time.UTC)
	if _, err := bookingHandler(env, "").UpdateBooking(auth.ContextWithUserID(context.Background(), user), connect.NewRequest(&toquiv1.UpdateBookingRequest{Id: id, StartTime: timestamppb.New(at)})); err != nil {
		t.Fatal(err)
	}
	if got := planLines(t, env, tripID); len(got) != 1 || !strings.HasPrefix(got[0], "Flight YOW → CUN (M1) | 0 | 2027-03-14 | 1 | 03-14 13:00") {
		t.Errorf("the traveler's own time: planned %q", got)
	}
	flightState(t, env, user, tripID, t.Errorf)
}

// Mails of every kind at once end as they would one after another: one flight,
// one hotel, and no error.
func TestIngestBooking_ManyMailsAtOnce(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	mails := []string{
		flightMail("PNR1", "Trip flights", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), true),
		stay("PNR1", hotel, "2027-03-13", "2027-03-20"),
		`{"type":"flight","confirmation_code":"PNR1","title":"Receipt","price_cents":90000,"currency":"CAD"}`,
		`{"type":"other","confirmation_code":"PNR1","title":"Lounge pass","start_time":"2027-03-13T05:00","timezone":"America/Toronto"}`,
	}
	for round := range 20 {
		tripID := newTrip(t, env, user.ID)
		var wg sync.WaitGroup
		for i := range 2 * len(mails) {
			wg.Go(func() {
				if _, err := bookingHandlerOn(env, today, mails[(i+round)%len(mails)]).IngestBooking(auth.ContextWithUserID(context.Background(), user.ID),
					connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"})); err != nil {
					t.Errorf("IngestBooking: %v", err)
				}
			})
		}
		wg.Wait()
		bookings, _ := flightState(t, env, user.ID, tripID, t.Errorf)
		kinds := map[string]int{}
		for _, b := range bookings {
			kinds[b.Type]++
			if b.Type == "flight" && (b.Title != roundTitle || b.PriceCents.Int64 != 90000) {
				t.Errorf("the flight is %q at %d", b.Title, b.PriceCents.Int64)
			}
		}
		if want := map[string]int{"flight": 1, "hotel": 1, "other": 1}; !maps.Equal(kinds, want) {
			t.Fatalf("booked %v, want %v", kinds, want)
		}
	}
}

// A merge goes only into the booking the mail was compared with.
func TestMergeBooking_OnlyAsItWasSeen(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, queries := context.Background(), dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, stay("PNR1", hotel, "2027-03-13", "2027-03-20"))
	on := pgtype.UUID{Bytes: tripID, Valid: true}
	list, err := queries.ListBookingsByTrip(ctx, dbgen.ListBookingsByTripParams{TripID: on, UserID: user.ID})
	if err != nil || len(list) != 1 {
		t.Fatalf("%d bookings, %v", len(list), err)
	}
	seen := list[0]
	filled, err := queries.FillBooking(ctx, dbgen.FillBookingParams{ID: seen.ID, UserID: user.ID, TripID: on, PriceCents: 100, Currency: "CAD", DetailsJson: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	merge := dbgen.MergeBookingParams{ID: seen.ID, UserID: user.ID, TripID: on, Title: "Villa", Seen: seen.UpdatedAt}
	if _, err := queries.MergeBooking(ctx, merge); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("merged into a booking filled since: %v", err)
	}
	merge.Seen = filled.UpdatedAt
	if got, err := queries.MergeBooking(ctx, merge); err != nil || got.Title != "Villa" || got.PriceCents.Int64 != 100 {
		t.Errorf("merged as %q at %d, %v", got.Title, got.PriceCents.Int64, err)
	}
}
