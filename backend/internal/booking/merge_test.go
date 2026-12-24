package booking

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// Each leg is "number from-to departure>arrival", times as day or dayThh:mm.
func testLegs(t *testing.T, legs string) []FlightLeg {
	t.Helper()
	var out []FlightLeg
	for _, l := range strings.Split(legs, ", ") {
		f := strings.Fields(l)
		from, to, _ := strings.Cut(f[1], "-")
		departs, lands, _ := strings.Cut(f[2], ">")
		when := func(s string) string {
			if s == "" {
				return ""
			}
			return "2027-03-" + s
		}
		if f[0] == "?" {
			f[0] = ""
		}
		out = append(out, FlightLeg{FlightNumber: f[0], DepartureAirport: from, ArrivalAirport: to, DepartureTime: when(departs), ArrivalTime: when(lands)})
	}
	return out
}

func showLegs(legs []FlightLeg) string {
	var out []string
	for _, l := range legs {
		number := l.FlightNumber
		if number == "" {
			number = "?"
		}
		out = append(out, number+" "+l.DepartureAirport+"-"+l.ArrivalAirport+" "+
			strings.ReplaceAll(l.DepartureTime, "2027-03-", "")+">"+strings.ReplaceAll(l.ArrivalTime, "2027-03-", ""))
	}
	return strings.Join(out, ", ")
}

func TestMergeFlight(t *testing.T) {
	const round = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	const connecting = "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00"
	const twice = "M1 YOW-CUN 13>, M2 CUN-YOW 16>, M1 YOW-CUN 21>, M2 CUN-YOW 26>"
	const thrice = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 16T08:00>16T12:00, M1 YOW-CUN 21T08:00>21T12:00"
	const once = "M1 YOW-CUN 13T08:00>13T12:00"
	const apart = ""
	// own is which of the booking's fields the mail gives: all of them, those
	// of a flight that is as it was, or none, where it is of a later flight.
	const all, same, none = "TUTCadl", "UTCadl", ""
	// Or those of the booking's own flight that is the first now.
	const turned = "CUNYOW"
	for _, tc := range []struct {
		name           string
		booked, mailed string
		want, own      string
	}{
		{"the way home", round, "M2 CUN-YOW 21T13:00>21T18:00", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 21T13:00>21T18:00", none},
		{"moved, with no arrival", round, "M2 CUN-YOW 21T13:00>", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 21T13:00>", none},
		{"as it was, with no arrival", round, "? CUN-YOW 20T12:00>", round, none},
		{"by a number spaced another way", round, "m2 Cancun-Ottawa 21>", "M1 YOW-CUN 13T08:00>13T12:00, M2 Cancun-Ottawa 21>", none},
		{"by its airports, on another flight", round, "M9 CUN-YOW 22T15:00>", "M1 YOW-CUN 13T08:00>13T12:00, M9 CUN-YOW 22T15:00>", none},
		{"to another airport", round, "M9 CUN-YYZ 20T15:00>20T19:00", apart, none},
		{"by its number, to another airport", round, "M2 CUN-YYZ 20T15:00>20T19:00", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YYZ 20T15:00>20T19:00", none},
		{"by its date alone", round, "? Cancun-Ottawa 20T13:00>", apart, none},
		{"by its time alone", round, "? Cancun-Ottawa 20T12:00>", "M1 YOW-CUN 13T08:00>13T12:00, M2 Cancun-Ottawa 20T12:00>20T17:00", none},
		{"two flights for two", connecting, "M4 CUN-YYZ 21T12:00>21T17:00, M5 YYZ-YOW 21T19:00>21T20:00",
			"M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M4 CUN-YYZ 21T12:00>21T17:00, M5 YYZ-YOW 21T19:00>21T20:00", none},
		{"one flight for two", connecting, "M6 CUN-YOW 20T12:00>20T18:00",
			"M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M6 CUN-YOW 20T12:00>20T18:00", none},
		{"two flights for one", round, "M3 CUN-YYZ 20T12:00>20T17:00, M4 YYZ-YOW 20T19:00>20T20:00",
			"M1 YOW-CUN 13T08:00>13T12:00, M3 CUN-YYZ 20T12:00>20T17:00, M4 YYZ-YOW 20T19:00>20T20:00", none},
		{"a connection's sum", connecting, "? CUN-YOW 20T12:00>20T20:00", connecting, none},
		{"a connection's sum, moved", connecting, "M4 CUN-YOW 21T12:00>21T20:00", apart, none},
		{"a connection of the way out, later that day", connecting, "M3 YYZ-CUN 13T10:00>13T13:00", strings.Replace(connecting, "13T09:00>13T12:00", "13T10:00>13T13:00", 1), none},
		{"the first flight of the way out", connecting, "M1 YOW-YYZ 13T05:00>13T06:00", strings.Replace(connecting, "13T06:00>13T07:00", "13T05:00>13T06:00", 1), "UTCad"},
		{"a connection of the way out, another day", connecting, "M3 YYZ-CUN 14T10:00>14T13:00", apart, none},
		{"a way home not booked before", "M1 YOW-CUN 13T08:00>13T12:00", "M2 CUN-YOW 20T12:00>20T17:00", apart, none},
		{"the whole trip moved", round, "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 21T12:00>21T17:00", "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 21T12:00>21T17:00", same},
		{"the whole trip, listed out of order", round, "M2 CUN-YOW 21T12:00>21T17:00, M1 YOW-CUN 14T08:00>14T12:00", "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 21T12:00>21T17:00", same},
		{"to one listed out of order", "M2 CUN-YOW 20>, M1 YOW-CUN 13>", "M1 YOW-CUN 14>", "M1 YOW-CUN 14>, M2 CUN-YOW 20>", same},
		{"the way out", round, "M1 YOW-CUN 14T08:00>14T12:00", "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 20T12:00>20T17:00", same},
		{"the way out, past the way home", round, "M1 YOW-CUN 24T08:00>24T12:00", "M2 CUN-YOW 20T12:00>20T17:00, M1 YOW-CUN 24T08:00>24T12:00", turned},
		{"flights that overlap", round, "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 13T10:00>13T17:00", apart, none},
		{"another itinerary, listed out of order", round, "M8 JFK-LHR 28T08:00>, M9 LHR-JFK 25T08:00>", "M9 LHR-JFK 25T08:00>, M8 JFK-LHR 28T08:00>", all},
		{"the way out, by another flight", round, "M7 YOW-CUN 14T08:00>14T12:00", "M7 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 20T12:00>20T17:00", all},
		{"the way home and a flight more", round, "M2 CUN-YOW 20T12:00>20T17:00, M3 YOW-YYZ 25>", apart, none},
		{"another flight altogether", round, "M9 LHR-JFK 25>", apart, none},
		{"another itinerary altogether", round, "M9 LHR-JFK 25T08:00>, M8 JFK-LHR 28T08:00>", "M9 LHR-JFK 25T08:00>, M8 JFK-LHR 28T08:00>", all},
		{"perhaps another, by its names", round, "M9 London-JFK 25T08:00>, M8 JFK-London 28T08:00>", apart, none},
		{"one of two alike, by its date", twice, "M1 YOW-CUN 20>", "M1 YOW-CUN 13>, M2 CUN-YOW 16>, M1 YOW-CUN 20>, M2 CUN-YOW 26>", none},
		{"one of two alike, as near to each", twice, "M1 YOW-CUN 17>", apart, none},
		{"one of two alike, half way between", thrice, "M1 YOW-CUN 17T20:00>17T23:00", apart, none},
		{"all of them moved past each other", thrice, "M1 YOW-CUN 18T08:00>18T12:00, M2 CUN-YOW 21T08:00>21T12:00, M1 YOW-CUN 26T08:00>26T12:00",
			"M1 YOW-CUN 18T08:00>18T12:00, M2 CUN-YOW 21T08:00>21T12:00, M1 YOW-CUN 26T08:00>26T12:00", same},
		{"its number and airports before its airports", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 16T08:00>16T12:00, M7 YOW-CUN 23T08:00>23T12:00", "M1 YOW-CUN 20T08:00>20T12:00",
			"M2 CUN-YOW 16T08:00>16T12:00, M1 YOW-CUN 20T08:00>20T12:00, M7 YOW-CUN 23T08:00>23T12:00", turned},
		{"two as near to the one", once, "M1 YOW-CUN 10T08:00>10T12:00, M1 YOW-CUN 16T08:00>16T12:00", apart, none},
		{"the one and one more alike", once, "M1 YOW-CUN 14T08:00>14T12:00, M1 YOW-CUN 20T08:00>20T12:00", "M1 YOW-CUN 14T08:00>14T12:00, M1 YOW-CUN 20T08:00>20T12:00", same},
		{"the last two flights of three", "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-MIA 13T09:00>13T11:00, M4 MIA-CUN 13T13:00>13T15:00", "M3 YYZ-MIA 13T09:30>13T11:30, M4 MIA-CUN 13T13:30>13T15:30",
			"M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-MIA 13T09:30>13T11:30, M4 MIA-CUN 13T13:30>13T15:30", none},
		{"a connection by its airports alone", connecting, "? YYZ-CUN 13T10:00>13T13:00", apart, none},
		{"a connection by its number, to another airport", connecting, "M3 YYZ-MEX 13T10:00>13T13:00", apart, none},
		{"two that could be one", round, "M1 YOW-CUN 14>, M1 YOW-CUN 20>", apart, none},
		{"past the next, on whose day it would be part of it", twice, "M1 YOW-CUN 14T08:00>, M2 CUN-YOW 14T20:00>", apart, none},
		{"the way home, its date alone", round, "M2 CUN-YOW 20>20", round, none},
		{"the way home, to a date alone", round, "M2 CUN-YOW 21>21", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 21>21", none},
		{"the way out, to a date alone", round, "M1 YOW-CUN 14>", "M1 YOW-CUN 14>, M2 CUN-YOW 20T12:00>20T17:00", same},
		{"an arrival on another date, with no time", round, "M2 CUN-YOW 20>21", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>21", none},
		{"all of it, dates alone", connecting, "M1 YOW-YYZ 13>, M3 YYZ-CUN 13>, M4 CUN-YYZ 20>, M5 YYZ-YOW 20>20", connecting, same},
		{"a connection's ends, its date alone", connecting, "? CUN-YOW 20>", connecting, none},
		{"a connection's ends, another date alone", connecting, "? CUN-YOW 21>", apart, none},
		{"a connection's ends, with no time", connecting, "? YOW-CUN >", connecting, same},
		{"the only flight that day, by its date alone", round, "? Cancun-Ottawa 20>", "M1 YOW-CUN 13T08:00>13T12:00, M2 Cancun-Ottawa 20T12:00>20T17:00", none},
		{"one of two that day, by its date alone", connecting, "? Cancun-Toronto 20>", apart, none},
		{"times for a date alone", "M1 YOW-CUN 13>, M2 CUN-YOW 20>", "M2 CUN-YOW 20T12:00>20T17:00", "M1 YOW-CUN 13>, M2 CUN-YOW 20T12:00>20T17:00", none},
		{"the connection of a flight booked alone", "M3 YYZ-CUN 13T09:00>13T12:00", "M1 YOW-YYZ 13>13, M3 YYZ-CUN 13>13", "M1 YOW-YYZ 13>13, M3 YYZ-CUN 13T09:00>13T12:00", all},
		{"the connection of one booked with no date", "M3 YYZ-CUN >", "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00", "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00", all},
		{"the connection of that flight another day", "M3 YYZ-CUN 14T09:00>14T12:00", "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00", apart, none},
		{"the last flight of one that ends where it is from", "M1 CUN-MEX 13T06:00>13T08:00, M2 MEX-CUN 13T10:00>13T12:00, M3 CUN-YOW 13T14:00>13T18:00", "M3 CUN-YOW 13>",
			"M1 CUN-MEX 13T06:00>13T08:00, M2 MEX-CUN 13T10:00>13T12:00, M3 CUN-YOW 13T14:00>13T18:00", none},
		{"a flight of a connection, now from elsewhere", connecting, "M3 YUL-CUN 13T09:00>13T12:00", apart, none},
		{"the last flight of that one, with no date", "M1 CUN-MEX 13T06:00>13T08:00, M2 MEX-CUN 13T10:00>13T12:00, M3 CUN-YOW 13T14:00>13T18:00", "M3 CUN-YOW >",
			"M1 CUN-MEX 13T06:00>13T08:00, M2 MEX-CUN 13T10:00>13T12:00, M3 CUN-YOW 13T14:00>13T18:00", none},
		{"into the day of the next, whose connection it would seem", round, "M1 YOW-CUN 19T18:00>19T22:00", apart, none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existing := dbgen.Booking{Type: "flight", DetailsJson: withLegs([]byte(`{"seat":"4A"}`), testLegs(t, tc.booked), false)}
			mail := ParsedBooking{Type: "flight", Title: "T", Timezone: "UTC", Address: "a", DepartureLocation: "d", ArrivalLocation: "l", PriceCents: 5,
				Details: withLegs(nil, testLegs(t, tc.mailed), false)}
			m, ok := mergeFlight(existing, mail, true)
			if ok != (tc.want != apart) {
				t.Fatalf("merged = %v with legs %s", ok, showLegs(flightLegs("flight", m.mail.Details)))
			}
			if !ok {
				return
			}
			if got := showLegs(flightLegs("flight", m.mail.Details)); got != tc.want {
				t.Errorf("legs %s\nwant %s", got, tc.want)
			}
			if own := m.mail.Title + m.mail.Timezone + m.mail.Address + m.mail.DepartureLocation + m.mail.ArrivalLocation; own != tc.own {
				t.Errorf("the mail gives %q, want %q", own, tc.own)
			}
			if kept := strings.Contains(string(m.mail.Details), `"seat":"4A"`); kept != (tc.own != all && tc.own != turned) {
				t.Errorf("the first flight's seat kept: %v, in %s", kept, m.mail.Details)
			}
		})
	}
}

func TestMergeFlight_AMailWithNoLegs(t *testing.T) {
	const round = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	const connecting = "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	const itself = `{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN"}`
	start := pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 13, 0, 0, 0, time.UTC), Valid: true}
	for _, tc := range []struct {
		name          string
		details       string
		mailed, when  string
		want          string
		merged, moved bool
	}{
		{"the way home", round, `{"flight_number":"M2"}`, "2027-03-21T13:00", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 21T13:00>", true, false},
		{"the way home, with no time", round, `{"flight_number":"M2"}`, "", round, true, false},
		{"the way out", round, `{"flight_number":"M1"}`, "2027-03-13T09:00", "M1 YOW-CUN 13T09:00>, M2 CUN-YOW 20T12:00>20T17:00", true, true},
		{"the way out, by one flight for two", connecting, `{"departure_airport":"YOW","arrival_airport":"CUN"}`, "2027-03-13T06:00", connecting, true, false},
		{"a flight of a connection, with no date", connecting, `{"flight_number":"M3"}`, "", connecting, true, false},
		{"the way out, now one flight, with no time", connecting, `{"flight_number":"M6","departure_airport":"YOW","arrival_airport":"CUN"}`, "", "", false, false},
		{"the way home, now one flight, with no time", "M1 YOW-CUN 13T08:00>13T12:00, M4 CUN-YYZ 20T12:00>20T17:00, M5 YYZ-YOW 20T19:00>20T20:00",
			`{"flight_number":"M6","departure_airport":"CUN","arrival_airport":"YOW"}`, "", "", false, false},
		{"nothing it can be told by", round, `{"seat":"5B"}`, "2027-03-25T09:00", "", false, false},
		{"to a flight with no legs", itself, `{"flight_number":"M1"}`, "2027-03-13T09:00", "", true, true},
		{"to one with no legs, of another", itself, `{"flight_number":"M2","departure_airport":"CUN","arrival_airport":"YOW"}`, "2027-03-20T12:00", "", false, false},
		{"to legs that cannot be read, by its start", `{"flight_number":"M1","legs":"M1, M2"}`, `{}`, "2027-03-13T08:00", "", true, false},
		{"to legs that cannot be read, by its number", `{"flight_number":"M1","legs":"M1, M2"}`, `{"flight_number":"M1"}`, "2027-03-15T08:00", "", true, false},
		{"to legs that cannot be read, by neither", `{"flight_number":"M1","legs":"M1, M2"}`, `{"flight_number":"M2"}`, "2027-03-15T08:00", "", false, false},
		{"to legs that cannot be read, by several out of order", `{"flight_number":"M1","legs":"M1, M2"}`,
			`{"legs":[{"flight_number":"M2","departure_time":"2027-03-20T12:00"},{"flight_number":"M1","departure_time":"2027-03-13T08:00"}]}`, "2027-03-13T08:00", "M1 - 13T08:00>, M2 - 20T12:00>", true, false},
		{"legs that overlap, by their start, to a flight with none", itself,
			`{"legs":[{"departure_time":"2027-03-13T08:00","arrival_time":"2027-03-13T12:00"},{"departure_time":"2027-03-13T10:00"}]}`, "2027-03-13T08:00", "", true, false},
		{"legs that overlap, by their start", round,
			`{"legs":[{"departure_time":"2027-03-13T08:00","arrival_time":"2027-03-13T12:00"},{"departure_time":"2027-03-13T10:00"}]}`, "2027-03-13T08:00", "", true, false},
		{"to legs that overlap, by their start", "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 13T10:00>13T17:00", `{"seat":"5B"}`, "2027-03-13T08:00", "", true, false},
		{"legs that cannot be read, by their start", round, `{"legs":"M1, M2"}`, "2027-03-13T08:00", "", true, false},
		{"legs that cannot be read, by their number", round, `{"flight_number":"M1","legs":"M1, M2"}`, "2027-03-15T08:00", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existing := dbgen.Booking{Type: "flight", StartTime: start, Timezone: pgtype.Text{String: "America/Toronto", Valid: true}, DetailsJson: []byte(tc.details)}
			if tc.details[0] != '{' {
				existing.DetailsJson = withLegs([]byte(itself), testLegs(t, tc.details), false)
			}
			mail := ParsedBooking{Type: "flight", StartTime: tc.when, Timezone: "America/Toronto", Details: json.RawMessage(tc.mailed)}
			m, ok := mergeFlight(existing, mail, true)
			if ok != tc.merged {
				t.Fatalf("merged = %v, want %v", ok, tc.merged)
			}
			if got := showLegs(flightLegs("flight", m.mail.Details)); got != tc.want {
				t.Errorf("legs %s\nwant %s", got, tc.want)
			}
			if m.newTimes != tc.moved {
				t.Errorf("newTimes = %v, want %v", m.newTimes, tc.moved)
			}
		})
	}
}

// Without one code for both, another itinerary is another booking.
func TestMergeFlight_ReplacesOnlyUnderOneCode(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", DetailsJson: withLegs(nil, testLegs(t, "M1 YOW-CUN 13>, M2 CUN-YOW 20>"), false)}
	mail := ParsedBooking{Type: "flight", Timezone: "UTC", Details: withLegs(nil, testLegs(t, "P1 YUL-PUJ 14T08:00>14T12:00, P2 PUJ-YUL 21>"), false)}
	if _, ok := mergeFlight(existing, mail, false); ok {
		t.Error("a booking was replaced by a mail that does not have its code")
	}
	m, ok := mergeFlight(existing, mail, true)
	if !ok || !m.replaced || m.mail.DepartureLocation != "YUL" || m.mail.ArrivalLocation != "PUJ" || m.mail.Title != "Flight YUL → PUJ (P1)" {
		t.Errorf("replaced = %v, by %+v", ok, m.mail)
	}
}

// The booking ends when its first journey does, whichever flight of it the
// mail is about.
func TestMergeFlight_EndsWithTheFirstJourney(t *testing.T) {
	legs := testLegs(t, "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00")
	for i := range legs {
		legs[i].DepartureTimezone, legs[i].ArrivalTimezone = "UTC", "UTC"
	}
	existing := dbgen.Booking{Type: "flight", DetailsJson: withLegs(nil, legs, false)}
	for mail, want := range map[string]string{
		"M1 YOW-YYZ 13T05:00>13T06:00": "2027-03-13T12:00:00Z",
		"M3 YYZ-CUN 13T10:00>13T13:00": "2027-03-13T13:00:00Z",
		"M2 CUN-YOW 21T12:00>21T17:00": "",
	} {
		leg := testLegs(t, mail)
		m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: leg[0].DepartureTime, EndTime: leg[0].ArrivalTime + ":00Z", Timezone: "UTC", Details: withLegs(nil, leg, false)}, true)
		if !ok || m.mail.EndTime != want {
			t.Errorf("%s: merged %v, ends %q, want %q", mail, ok, m.mail.EndTime, want)
		}
	}
}

// Which of several bookings a mail is about goes by how close it is to each.
func TestMergeFlight_HowClose(t *testing.T) {
	const round = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	for _, tc := range []struct {
		name, mailed       string
		apart              int
		repeats, same, all bool
	}{
		{"the same", round, 0, true, true, true},
		{"a part", "M2 CUN-YOW 20T13:00>", 0, true, true, false},
		{"and more", round + ", M3 YOW-YYZ 25T08:00>", 0, true, false, true},
		{"moved", "M1 YOW-CUN 14T08:00>14T12:00, M2 CUN-YOW 18T12:00>18T17:00", 3, false, false, true},
		{"by another flight", "M1 YOW-CUN 13T08:00>13T12:00, M9 CUN-YOW 20T12:00>20T17:00", 0, false, false, true},
	} {
		m, ok := mergeFlight(dbgen.Booking{Type: "flight", DetailsJson: withLegs(nil, testLegs(t, round), false)},
			ParsedBooking{Type: "flight", Details: withLegs(nil, testLegs(t, tc.mailed), false)}, true)
		if !ok || m.apart != tc.apart || m.repeats != tc.repeats || m.same != tc.same || m.all != tc.all {
			t.Errorf("%s: merged %v, %d days apart, repeats %v, same %v, all %v; want %d, %v, %v, %v",
				tc.name, ok, m.apart, m.repeats, m.same, m.all, tc.apart, tc.repeats, tc.same, tc.all)
		}
	}
}

// A parser may name the places only beside the details, and then they are all
// there is to tell a flight by.
func TestMergeFlight_ByThePlacesBesideTheDetails(t *testing.T) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	existing := dbgen.Booking{Type: "flight", DepartureLocation: text("Ottawa (YOW)"), ArrivalLocation: text("Cancun (CUN)"), Timezone: text("America/Toronto"),
		StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 13, 0, 0, 0, time.UTC), Valid: true}}
	for _, tc := range []struct {
		from, to string
		want     bool
	}{{"YOW", "CUN", true}, {"CUN", "YOW", false}, {"YOW", "MEX", false}, {"MEX", "CUN", false}} {
		_, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-14T09:00", Timezone: "America/Toronto", DepartureLocation: tc.from, ArrivalLocation: tc.to}, true)
		if ok != tc.want {
			t.Errorf("%s to %s: merged = %v, want %v", tc.from, tc.to, ok, tc.want)
		}
	}
}

// A booking with no zone has its dates in its legs alone.
func TestMergeFlight_ADateIsNotLostToAMailWithNone(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", DetailsJson: withLegs(nil, testLegs(t, "M1 YOW-YYZ 13T06:00>13T07:00, M3 YYZ-CUN 13T09:00>13T12:00"), false)}
	if m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", Details: []byte(`{"flight_number":"M6","departure_airport":"YOW","arrival_airport":"CUN"}`)}, true); ok {
		t.Errorf("merged into %s, with no date for the flight", m.mail.Details)
	}
}

func TestMergeFlight_WithNoTimeOnEitherSideKeepsTheEnd(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", DetailsJson: []byte(`{"flight_number":"M1"}`)}
	if m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", Details: []byte(`{"flight_number":"M1"}`)}, true); !ok || m.newTimes {
		t.Errorf("merged = %v, newTimes = %v, want the end kept", ok, m.newTimes)
	}
}

// With no zone a start cannot be stored, and the booking would keep one its
// flight no longer has.
func TestMergeFlight_ANewStartWithNoZone(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 8, 0, 0, 0, time.UTC), Valid: true},
		DetailsJson: withLegs(nil, testLegs(t, "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"), false)}
	for mailed, want := range map[string]bool{
		"M1 YOW-CUN 14T08:00>":                       false,
		"P1 YUL-PUJ 14T08:00>, P2 PUJ-YUL 21T08:00>": false,
		"M1 YOW-CUN 13T08:00>, M2 CUN-YOW 21T12:00>": true,
	} {
		if _, ok := mergeFlight(existing, ParsedBooking{Type: "flight", Details: withLegs(nil, testLegs(t, mailed), false)}, true); ok != want {
			t.Errorf("%s: merged = %v, want %v", mailed, ok, want)
		}
	}
}

func TestFillLeg_AZoneIsOfItsAirport(t *testing.T) {
	was := FlightLeg{FlightNumber: "M1", DepartureAirport: "YOW", ArrivalAirport: "CUN", DepartureTimezone: "America/Toronto", ArrivalTimezone: "America/Cancun"}
	if got := fillLeg(FlightLeg{FlightNumber: "M1"}, was); got.DepartureTimezone != was.DepartureTimezone || got.ArrivalTimezone != was.ArrivalTimezone {
		t.Errorf("filled in %+v, want the zones of the same airports", got)
	}
	was.Airline = "Maple Air"
	if a, b := fillLeg(FlightLeg{FlightNumber: "m 1"}, was), fillLeg(FlightLeg{FlightNumber: "P1"}, was); a.Airline != "Maple Air" || b.Airline != "" {
		t.Errorf("filled in %+v and %+v, want the airline of the same flight only", a, b)
	}
	if got := fillLeg(FlightLeg{FlightNumber: "M1", DepartureAirport: "YVR", ArrivalAirport: "MEX", DepartureTime: "2027-03-13T08:00"}, was); got.DepartureTimezone != "" || got.ArrivalTimezone != "" {
		t.Errorf("filled in %+v, want no zone of another airport", got)
	}
}

func TestWithLegs_TheFirstLegsOwnDetails(t *testing.T) {
	legs := []FlightLeg{{FlightNumber: "M9", Airline: "Maple Air", DepartureAirport: "YYZ", ArrivalAirport: "MEX"}}
	details := []byte(`{"flight_number":"M1","airline":"Other","departure_airport":"YOW","arrival_airport":"CUN","fare":"flex"}`)
	for first, want := range map[bool]FlightLeg{true: legs[0], false: {FlightNumber: "M1", Airline: "Other", DepartureAirport: "YOW", ArrivalAirport: "CUN"}} {
		var got struct {
			FlightLeg
			Fare string      `json:"fare"`
			Legs []FlightLeg `json:"legs"`
		}
		if err := json.Unmarshal(withLegs(details, legs, first), &got); err != nil || got.FlightLeg != want || got.Fare != "flex" || len(got.Legs) != 1 {
			t.Errorf("first %v: details %+v, %v; want %+v", first, got, err, want)
		}
	}
}

func TestSameNumber(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"AC1234", "ac 1234", true}, {"1234", "AC1234", true}, {"AC1234", "1234", true}, {"AC0123", "AC123", true}, {"0123", "AC 123", true},
		{"U21234", "1234", true}, {"9W45", "45", true}, {"ACA123", "123", true},
		{"AC1234", "UA1234", false}, {"1234", "1235", false}, {"AC1234", "234", false}, {"", "", false}, {"", "AC1", false}, {"M1", "1", false}, {"0", "AC0", false},
	} {
		if got := sameNumber(FlightLeg{FlightNumber: tc.a}, FlightLeg{FlightNumber: tc.b}); got != tc.want {
			t.Errorf("%q and %q: %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
	// The booking keeps the fuller of the two, and its own spelling.
	for mailed, want := range map[string]string{"1234": "AC 1234", "ac1234": "AC 1234", "": "AC 1234", "UA1": "UA1"} {
		if got := fillLeg(FlightLeg{FlightNumber: mailed}, FlightLeg{FlightNumber: "AC 1234"}).FlightNumber; got != want {
			t.Errorf("%q over AC 1234 is %q, want %q", mailed, got, want)
		}
	}
	if got := fillLeg(FlightLeg{FlightNumber: "AC1234"}, FlightLeg{FlightNumber: "1234"}).FlightNumber; got != "AC1234" {
		t.Errorf("AC1234 over 1234 is %q", got)
	}
}

func TestPicksOut(t *testing.T) {
	const home = "M2 CUN-YOW 20T13:00>"
	for _, tc := range []struct {
		mailed, booked string
		want           bool
	}{
		{"? - 20T13:00>", home, true}, {"? CUN- 20T13:00>", home, true}, {"? - 20>", home, true}, {"? - 20T14:00>", "? CUN-YOW 20>", true}, {"M2 - 20T13:00>", "? CUN-YOW 20T13:00>", true},
		{"? - 20T14:00>", home, false}, {"? - 21>", home, false}, {"? - >", home, false}, {"? CZM- 20T13:00>", home, false}, {"? -YUL 20T13:00>", home, false}, {"M9 - 20T13:00>", home, false}, {"M9 - 20>", home, false},
	} {
		if got := picksOut(testLegs(t, tc.mailed)[0], testLegs(t, tc.booked)[0]); got != tc.want {
			t.Errorf("%q and %q: %v, want %v", tc.mailed, tc.booked, got, tc.want)
		}
	}
}

func TestDropEmptyLegs(t *testing.T) {
	for details, want := range map[string]string{
		`{"seat":"4A","legs":[{"airline":"Air Canada","cabin":"Economy","flight_number":" "}]}`: `{"seat":"4A"}`,
		`{"legs":[{"cabin":"Economy"},{"flight_number":"M1","fare":"flex"},null]}`:              `{"legs":[{"flight_number":"M1","fare":"flex"}]}`,
		`{"legs":[{"departure_airport":"YOW"},{"arrival_airport":"YOW"}]}`:                      "",
		`{"legs":[{"departure_time":"2027-03-13"},{"arrival_time":"2027-03-13"}]}`:              "",
		`{"legs":[{"flight_number":12}]}`:                                                       "", `{"legs":"M1"}`: "", `{"legs":[]}`: "", `null`: "", ``: "",
	} {
		if want == "" {
			want = details
		}
		if got := string(dropEmptyLegs([]byte(details))); got != want {
			t.Errorf("%s: %s, want %s", details, got, want)
		}
	}
}

// The legs of anything but a flight are not ours to read.
func TestParse_DropsTheEmptyLegsOfAFlight(t *testing.T) {
	for kind, want := range map[string]string{"flight": `{}`, "train": `{"legs":[{"coach":"4"}]}`} {
		svc := newTestService(&stubQueries{tb: t}, &stubAIProvider{tb: t, chatStream: streamingResponse(`{"type":"` + kind + `","details":{"legs":[{"coach":"4"}]}}`)})
		if p, err := svc.parseWithAI(context.Background(), "raw", "", ""); err != nil || string(p.Details) != want {
			t.Errorf("%s: %+v, %v, want details %s", kind, p, err, want)
		}
	}
}

// A sole leg is the flight the details name, unless it is another.
func TestFlightAsLegs_ASoleLegThatSaysLittle(t *testing.T) {
	for leg, want := range map[string]string{
		`{"arrival_airport":"CUN"}`:                        "M1 YOW-CUN >",
		`{"departure_airport":"YOW","airline":"MA"}`:       "M1 YOW-CUN >",
		`{"flight_number":"M1"}`:                           "M1 YOW-CUN >",
		`{"flight_number":"M2"}`:                           "M2 - >",
		`{"departure_airport":"CUN"}`:                      "? CUN- >",
		`{"arrival_airport":"YYZ"}`:                        "? -YYZ >",
		`{"arrival_airport":"CUN"},{"flight_number":"M1"}`: "? -CUN >, M1 - >",
	} {
		legs, _, _ := flightAsLegs([]byte(`{"flight_number":"M1","departure_airport":"YOW","legs":[`+leg+`]}`), "", "CUN")
		if got := showLegs(legs); got != want {
			t.Errorf("%s: %s, want %s", leg, got, want)
		}
	}
}

func TestBookedLegs(t *testing.T) {
	const toronto, cancun = "America/Toronto", "America/Cancun"
	for _, tc := range []struct{ name, legs, zone, wantAt, wantZone string }{
		{"none", ``, toronto, "2027-03-20T08:00:00", toronto},
		{"no time", `{"flight_number":"M1"}`, toronto, "2027-03-20T08:00:00", toronto},
		{"a date", `{"departure_time":"2027-03-20"}`, toronto, "2027-03-20T08:00:00", toronto},
		{"a zone of its own", `{"departure_timezone":"America/Cancun"}`, toronto, "2027-03-20T07:00:00", cancun},
		{"no zone", `{"flight_number":"M1"}`, "", "2027-03-20T14:00:00", ""},
		{"a time", `{"departure_time":"2027-03-20T09:00"}`, toronto, "2027-03-20T09:00", ""},
		{"two", `{"flight_number":"M1"},{"flight_number":"M2"}`, toronto, "", ""},
	} {
		b := dbgen.Booking{Type: "flight", DetailsJson: []byte(`{"legs":[` + tc.legs + `]}`), Timezone: pgtype.Text{String: tc.zone, Valid: true},
			StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 20, 12, 0, 0, 0, time.UTC), Valid: true}}
		legs, _, _ := bookedLegs(b, time.FixedZone("", 2*60*60))
		if got := legs[0]; got.DepartureTime != tc.wantAt || got.DepartureTimezone != tc.wantZone {
			t.Errorf("%s: %q in %q, want %q in %q", tc.name, got.DepartureTime, got.DepartureTimezone, tc.wantAt, tc.wantZone)
		}
	}
}

// The start of a mail is when the one flight it lists leaves.
func TestMergeFlight_AListedFlightWithNoTime(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", DetailsJson: withLegs(nil, testLegs(t, "M1 YOW-CUN 13T08:00>"), true)}
	m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-14T09:00", Timezone: "America/Toronto", Details: withLegs(nil, testLegs(t, "M1 YOW-CUN >"), false)}, true)
	legs := flightLegs("flight", m.mail.Details)
	if got := showLegs(legs); !ok || !m.newTimes || got != "M1 YOW-CUN 14T09:00>" || legs[0].DepartureTimezone != "America/Toronto" {
		t.Errorf("merged %v, moved %v: %s in %+v", ok, m.newTimes, got, legs)
	}

	// Of several it need not be, and may be the day they were bought.
	const booked = "M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 20T12:00>20T17:00"
	existing.DetailsJson = withLegs(nil, testLegs(t, booked), true)
	m, ok = mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2026-12-20", Details: withLegs(nil, testLegs(t, "M1 YOW-CUN >, M2 CUN-YOW >"), false)}, true)
	if got := showLegs(flightLegs("flight", m.mail.Details)); !ok || m.newTimes || got != booked {
		t.Errorf("merged %v, moved %v: %s, want %s", ok, m.newTimes, got, booked)
	}
}

func TestRepeatsBooking(t *testing.T) {
	const round = "M1 YOW-CUN 13T08:00>, M2 CUN-YOW 20T12:00>"
	for _, tc := range []struct {
		name, booked, merged, from, to string
		want                           bool
	}{
		{"nothing new", "", "", "", "", true},
		{"the places again", "", "", "YOW", "CUN", true},
		{"another place to leave from", "", "", "YUL", "", false},
		{"another to land at", "", "", "", "MEX", false},
		{"its one flight as a list", "", "M1 YOW-CUN 13T08:00>", "", "", true},
		{"a list with no time", "M1 YOW-CUN >", "M1 YOW-CUN 13T08:00>", "", "", true},
		{"a list with its arrival", "", "M1 YOW-CUN 13T08:00>13T12:00", "", "", false},
		{"the same list", round, round, "", "", true},
		{"another time home", round, "M1 YOW-CUN 13T08:00>, M2 CUN-YOW 21T12:00>", "", "", false},
	} {
		details := func(legs string) []byte {
			d := []byte(`{"flight_number":"M1"}`)
			if legs == "" {
				return d
			}
			return withLegs(d, testLegs(t, legs), false)
		}
		start := pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 8, 0, 0, 0, time.UTC), Valid: true}
		b := dbgen.Booking{Type: "flight", StartTime: start, DetailsJson: details(tc.booked), DepartureLocation: pgtype.Text{String: "YOW", Valid: true}, ArrivalLocation: pgtype.Text{String: "CUN", Valid: true}}
		mail := ParsedBooking{Type: "flight", DepartureLocation: tc.from, ArrivalLocation: tc.to, Details: details(tc.merged)}
		if got := repeatsBooking(b, flightMerge{mail: mail}, start, pgtype.Timestamptz{}); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNamesFlight(t *testing.T) {
	for _, tc := range []struct {
		details, from, to string
		hasStart, want    bool
	}{
		{``, "", "", true, false}, {`null`, "", "", false, false}, {`{"seat":"4A","airline":"Air Canada","legs":[]}`, "", "", true, false}, {`{"legs":[{"airline":"Air Canada"}]}`, " ", "", true, false},
		{`{"flight_number":"AC1"}`, "", "", false, true}, {`{"legs":[{"departure_time":"2027-03-13T08:00"}]}`, "", "", false, true},
		{`{"legs":[{"flight_number":"AC1"}]}`, "", "", false, true}, {`{"legs":"AC1, AC2"}`, "", "", false, true},
		{`{"arrival_airport":"CUN"}`, "Ottawa", "", false, true}, {``, "Ottawa", "Cancun", false, true},
		{`{"arrival_airport":"CUN"}`, "", "", false, false}, {``, "", "Cancun", false, false}, {``, "Ottawa", "", false, false},
		{``, "", "Cancun", true, true}, {``, "Ottawa", "", true, true},
	} {
		if got := namesFlight([]byte(tc.details), tc.from, tc.to, tc.hasStart); got != tc.want {
			t.Errorf("%s, %q to %q: %v, want %v", tc.details, tc.from, tc.to, got, tc.want)
		}
	}
}

// The first mail to name the flight of a receipt is taken whole.
func TestMergeFlight_FillsABookingThatNamesNone(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", Title: "Receipt", DetailsJson: []byte(`{"seat":"4A"}`)}
	m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", Title: "Out", StartTime: "2027-03-13", Timezone: "UTC", Details: []byte(`{"flight_number":"M1"}`)}, false)
	if !ok || !m.fills || !m.newTimes || m.mail.Title != "Out" || m.mail.StartTime != "" {
		t.Errorf("merged = %v, %+v", ok, m)
	}
	if got := showLegs(flightLegs("flight", m.mail.Details)); got != "M1 - 13>" || !strings.Contains(string(m.mail.Details), "4A") {
		t.Errorf("details %s, want its flight on its date, and the seat there was", m.mail.Details)
	}
	// Before one it may be about at all, never after.
	for _, other := range []flightMerge{{same: true}, {repeats: true}, {apart: maxDaysApart}} {
		if m.closeTo(other) <= 0 {
			t.Errorf("filling a booking is closer than %+v", other)
		}
	}
}

// A mail with a date and no time leaves a flight with no legs its time, or
// gives it a date whose time is not known: never midnight.
func TestMergeFlight_ADateAloneToAFlightWithNoLegs(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 13, 0, 0, 0, time.UTC), Valid: true},
		Timezone: pgtype.Text{String: "America/Toronto", Valid: true}, DetailsJson: []byte(`{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN"}`)}
	for _, tc := range []struct {
		when, legs string
		moved      bool
	}{{"2027-03-13", "", false}, {"2027-03-14", "M1 YOW-CUN 14>", true}} {
		m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: tc.when, Timezone: "America/Cancun", Details: []byte(`{"flight_number":"M1"}`)}, true)
		if got := showLegs(flightLegs("flight", m.mail.Details)); !ok || m.mail.StartTime != "" || m.newTimes != tc.moved || got != tc.legs || (m.mail.Timezone == "") == tc.moved {
			t.Errorf("%s: merged %v, starts %q in %q, moved %v, legs %q; want no start, moved %v, %q", tc.when, ok, m.mail.StartTime, m.mail.Timezone, m.newTimes, got, tc.moved, tc.legs)
		}
	}
	// With legs that cannot be read the date has nowhere to go, and says
	// nothing of another flight that day.
	existing.DetailsJson = []byte(`{"flight_number":"M1","legs":"M1, M2"}`)
	for number, want := range map[string]bool{"M1": true, "M9": false} {
		m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-13", Timezone: "UTC", Details: []byte(`{"flight_number":"` + number + `"}`)}, true)
		if ok != want || m.mail.StartTime != "" {
			t.Errorf("%s on its date: merged %v, starts %q", number, ok, m.mail.StartTime)
		}
	}
	existing.StartTime.Valid = false
	if _, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-14", Timezone: "UTC", Details: []byte(`{"flight_number":"M1"}`)}, true); ok {
		t.Error("merged a date there is no place for")
	}
}

// A flight booked by its date whose traveler has since given it a start leaves
// then, not at an unknown hour.
func TestMergeFlight_ADateTheTravelerGaveATime(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 13, 0, 0, 0, time.UTC), Valid: true},
		Timezone: pgtype.Text{String: "America/Toronto", Valid: true}, DetailsJson: []byte(`{"legs":[{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13"}]}`)}
	m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-13T08:00:00", Timezone: "America/Toronto", Details: []byte(`{"flight_number":"M1"}`)}, true)
	if !ok || m.newTimes {
		t.Errorf("merged %v, with new times %v; want the time it has", ok, m.newTimes)
	}
}

// Another itinerary known by its dates has no start, and not midnight's.
func TestMergeFlight_ReplacedByDatesAlone(t *testing.T) {
	existing := dbgen.Booking{Type: "flight", Title: "Trip", StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 13, 0, 0, 0, time.UTC), Valid: true},
		DetailsJson: []byte(`{"legs":[{"flight_number":"M1","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T08:00","departure_timezone":"America/Toronto"}]}`)}
	m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", StartTime: "2027-03-15", Timezone: "Europe/London",
		Details: []byte(`{"legs":[{"flight_number":"P1","departure_airport":"LHR","arrival_airport":"PUJ","departure_time":"2027-03-15","departure_timezone":"Europe/London"}]}`)}, true)
	if !ok || !m.replaced || !m.newTimes || m.mail.StartTime != "" {
		t.Errorf("merged %v, replaced %v, new times %v, starts %q", ok, m.replaced, m.newTimes, m.mail.StartTime)
	}
}

// A mail that is the first to say when a booked flight leaves gives it its name
// too; a reminder does not.
func TestMergeFlight_TheNameOfTheFirstMailWithADate(t *testing.T) {
	for booked, want := range map[string]string{"": "Trip flights", `,"departure_time":"2027-03-13"`: ""} {
		existing := dbgen.Booking{Type: "flight", Title: "Your seat", DetailsJson: []byte(`{"legs":[{"flight_number":"M1"` + booked + `}]}`)}
		m, ok := mergeFlight(existing, ParsedBooking{Type: "flight", Title: "Trip flights", StartTime: "2027-03-13T08:00", Timezone: "UTC", Details: []byte(`{"flight_number":"M1"}`)}, true)
		if !ok || m.mail.Title != want {
			t.Errorf("booked %s: merged %v, renamed %q, want %q", existing.DetailsJson, ok, m.mail.Title, want)
		}
	}
}

func TestCompareDepartures(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2027-03-13", "2027-03-13T08:00", 0}, {"2027-03-13T08:00", "2027-03-13", 0}, {"2027-03-13T23:00", "2027-03-14", -1},
		{"2027-03-14", "2027-03-13T08:00", 1}, {"2027-03-13T08:00", "2027-03-13T07:00", 1}, {"", "2027-03-13", 0},
	} {
		if got := compareDepartures(FlightLeg{DepartureTime: tc.a}, FlightLeg{DepartureTime: tc.b}); got != tc.want {
			t.Errorf("%q and %q: %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestApartKey_WhatIsNoFlight(t *testing.T) {
	pass := ParsedBooking{Type: "other", Title: "Lounge pass", StartTime: "2027-03-13T05:00", Address: "Gate 1"}
	seen := map[string]string{apartKey(pass): "itself"}
	for name, change := range map[string]func(p *ParsedBooking){
		"type":                   func(p *ParsedBooking) { p.Type = "transfer" },
		"title":                  func(p *ParsedBooking) { p.Title = "Parking" },
		"start":                  func(p *ParsedBooking) { p.StartTime = "2027-03-14T05:00" },
		"place":                  func(p *ParsedBooking) { p.Address = "Gate 2" },
		"from":                   func(p *ParsedBooking) { p.DepartureLocation = "Ottawa" },
		"a flight nothing names": func(p *ParsedBooking) { p.Type = "flight" },
	} {
		p := pass
		change(&p)
		if other, taken := seen[apartKey(p)]; taken {
			t.Errorf("another %s has the key of %s", name, other)
		}
		seen[apartKey(p)] = name
	}
	pass.Title, pass.Provider = " lounge pass", "Lounge"
	if seen[apartKey(pass)] != "itself" {
		t.Error("one pass written two ways has two keys")
	}
}

func TestApartKey(t *testing.T) {
	mail := func(legs, title string) ParsedBooking {
		return ParsedBooking{Type: "flight", Title: title, StartTime: "2027-03-13T08:00", Details: withLegs(nil, testLegs(t, legs), false)}
	}
	key := apartKey(mail("M1 YOW-CUN 13T08:00>", "Out"))
	if got := apartKey(mail("m1 Ottawa(YOW)-Cancun(CUN) 13T08:00>13T12:00", "Again")); got != key {
		t.Error("one flight written two ways has two keys")
	}
	for _, legs := range []string{"M2 YOW-CUN 13T08:00>", "M1 YYZ-CUN 13T08:00>", "M1 YOW-MEX 13T08:00>", "M1 YOW-CUN 14T08:00>", "M1 YOW-CUN 13T08:00>, M2 CUN-YOW 20T08:00>"} {
		if apartKey(mail(legs, "Out")) == key {
			t.Errorf("%s has the key of another flight", legs)
		}
	}
	// With no legs the start is all that tells two days of one flight apart.
	on := func(start string) string {
		return apartKey(ParsedBooking{Type: "flight", StartTime: start, Details: []byte(`{"flight_number":"M1"}`)})
	}
	if on("2027-03-13T08:00") == on("2027-03-14T08:00") {
		t.Error("one flight on two days has one key")
	}
}
