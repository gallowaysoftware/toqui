package booking

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// An open jaw: out to MEX, home from CUN eight days later, each way via YYZ.
var openJaw = []FlightLeg{
	{FlightNumber: "AC 629", DepartureAirport: "YYG", ArrivalAirport: "YYZ", DepartureTime: "2027-03-20T05:00:00", ArrivalTime: "2027-03-20T06:48:00"},
	{FlightNumber: "AC 991", DepartureAirport: "YYZ", ArrivalAirport: "MEX", DepartureTime: "2027-03-20T08:35:00", ArrivalTime: "2027-03-20T11:45:00"},
	{FlightNumber: "AC 1373", DepartureAirport: "CUN", ArrivalAirport: "YYZ", DepartureTime: "2027-03-28T14:10:00", ArrivalTime: "2027-03-28T19:15:00", DepartureTimezone: "America/Cancun"},
	{FlightNumber: "AC 632", DepartureAirport: "YYZ", ArrivalAirport: "YYG", DepartureTime: "2027-03-28T21:55:00", ArrivalTime: "2027-03-29T01:10:00"},
}

func TestFlightJourneys(t *testing.T) {
	cases := []struct {
		name string
		legs []FlightLeg
		want []int
	}{
		{"open jaw", openJaw, []int{2, 2}},
		{"connections only", openJaw[:2], []int{2}},
		{"no legs", nil, nil},
		{"overnight connection under a day", []FlightLeg{
			{ArrivalTime: "2027-03-20T22:00:00"}, {DepartureTime: "2027-03-21T20:00:00"},
		}, []int{2}},
		{"unreadable time never splits", []FlightLeg{
			{ArrivalTime: "20 Mar"}, {DepartureTime: "2027-03-28T14:10:00"},
		}, []int{2}},
		{"missing arrival never splits", []FlightLeg{
			{DepartureTime: "2027-03-20T23:40:00"}, {DepartureTime: "2027-03-22T11:00:00"},
		}, []int{2}},
		{"return across the date line eastward", []FlightLeg{
			{DepartureAirport: "YVR", ArrivalAirport: "SYD", DepartureTime: "2027-03-20T23:00:00", ArrivalTime: "2027-03-22T09:00:00"},
			{DepartureAirport: "SYD", ArrivalAirport: "YVR", DepartureTime: "2027-03-28T11:00:00", ArrivalTime: "2027-03-28T06:00:00"},
			{DepartureAirport: "YVR", ArrivalAirport: "YYG", DepartureTime: "2027-03-28T08:00:00", ArrivalTime: "2027-03-28T16:00:00"},
		}, []int{1, 2}},
		{"legs out of order never split", []FlightLeg{
			openJaw[0], openJaw[2], openJaw[1], openJaw[3],
		}, []int{4}},
		{"rfc3339 times", []FlightLeg{
			{ArrivalTime: "2027-03-20T11:45:00-06:00"}, {DepartureTime: "2027-03-28T14:10:00-05:00"},
		}, []int{1, 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FlightJourneys(c.legs)
			sizes := make([]int, len(got))
			for i, j := range got {
				sizes[i] = len(j)
			}
			if len(sizes) != len(c.want) {
				t.Fatalf("journey sizes %v, want %v", sizes, c.want)
			}
			for i := range sizes {
				if sizes[i] != c.want[i] {
					t.Fatalf("journey sizes %v, want %v", sizes, c.want)
				}
			}
		})
	}
}

func flightWithLegs(t *testing.T, details string) dbgen.Booking {
	t.Helper()
	return dbgen.Booking{ID: uuid.New(), Type: "flight", DetailsJson: []byte(details)}
}

func TestLaterJourneys(t *testing.T) {
	later := LaterJourneys(flightWithLegs(t, `{"legs":[
		{"flight_number":"AC 991","arrival_time":"2027-03-20T11:45:00"},
		{"flight_number":"AC 1373","departure_airport":"CUN","arrival_airport":"YYZ","departure_time":"2027-03-28T14:10:00","departure_timezone":"America/Cancun"},
		{"flight_number":"AC 632","departure_airport":"YYZ","arrival_airport":"YYG","departure_time":"2027-03-28T21:55:00"}]}`))
	if len(later) != 1 || len(later[0]) != 2 {
		t.Fatalf("later journeys = %+v", later)
	}
	if got, want := JourneyTitle(later[0]), "Flight CUN → YYG (AC 1373, AC 632)"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
	instant, hasInstant, local, hasLocal := JourneyDeparture(later[0])
	if !hasInstant || !instant.Equal(time.Date(2027, 3, 28, 19, 10, 0, 0, time.UTC)) {
		t.Errorf("instant = %v (%v), want 2027-03-28 19:10 UTC", instant, hasInstant)
	}
	if !hasLocal || local.Day() != 28 || local.Hour() != 14 {
		t.Errorf("local = %v (%v), want 28th 14:10", local, hasLocal)
	}

	for name, b := range map[string]dbgen.Booking{
		"one way":     flightWithLegs(t, `{"legs":[{"departure_time":"2027-03-20T05:00:00","arrival_time":"2027-03-20T06:48:00"},{"departure_time":"2027-03-20T08:35:00"}]}`),
		"no details":  flightWithLegs(t, ``),
		"bad details": flightWithLegs(t, `{"legs":"nope"}`),
		"not flight":  {ID: uuid.New(), Type: "hotel", DetailsJson: []byte(`{"legs":[{"arrival_time":"2027-03-20T00:00:00"},{"departure_time":"2027-03-28T00:00:00"}]}`)},
	} {
		if got := LaterJourneys(b); got != nil {
			t.Errorf("%s: later journeys %+v, want none", name, got)
		}
	}
}

func TestLaterJourneys_OtherFieldsInAnyShape(t *testing.T) {
	later := LaterJourneys(flightWithLegs(t, `{"passengers":[{"name":"A","seats":["CUN-YYZ: 09A"]}],"legs":[
		{"departure_airport":"YYG","arrival_airport":"MEX","departure_time":"2027-03-20T05:00:00","arrival_time":"2027-03-20T11:45:00"},
		{"departure_airport":"CUN","arrival_airport":"YYG","departure_time":"2027-03-28T14:10:00","arrival_time":"2027-03-29T01:10:00"}]}`))
	if len(later) != 1 {
		t.Errorf("later journeys = %+v, want the return", later)
	}
}

func TestJourneyDeparture_UTCTimeReadInAirportZone(t *testing.T) {
	_, hasInstant, local, _ := JourneyDeparture([]FlightLeg{{DepartureTime: "2027-03-28T03:10:00Z", DepartureTimezone: "America/Vancouver"}})
	if !hasInstant || local.Day() != 27 || local.Hour() != 20 {
		t.Errorf("local = %v, want 2027-03-27 20:10 in Vancouver", local)
	}
}

func TestJourneyDeparture_DateOnlyHasNoInstant(t *testing.T) {
	_, hasInstant, local, hasLocal := JourneyDeparture([]FlightLeg{{DepartureTime: "2027-03-28", DepartureTimezone: "America/Cancun"}})
	if hasInstant {
		t.Error("a date without a time must not become a midnight departure")
	}
	if !hasLocal || local.Day() != 28 {
		t.Errorf("local = %v (%v)", local, hasLocal)
	}
}

func TestIsRoundTrip(t *testing.T) {
	home := flightWithLegs(t, `{"legs":[
		{"departure_airport":"YYG","arrival_airport":"MEX","departure_time":"2027-03-20T05:00:00","arrival_time":"2027-03-20T11:45:00"},
		{"departure_airport":"CUN","arrival_airport":"yyg ","departure_time":"2027-03-28T14:10:00","arrival_time":"2027-03-29T01:10:00"}]}`)
	if !IsRoundTrip(home) {
		t.Error("open jaw that ends at its origin: want round trip")
	}
	stopover := flightWithLegs(t, `{"legs":[
		{"departure_airport":"YYZ","arrival_airport":"KEF","departure_time":"2027-03-20T21:00:00","arrival_time":"2027-03-21T06:30:00"},
		{"departure_airport":"KEF","arrival_airport":"CDG","departure_time":"2027-03-24T07:40:00","arrival_time":"2027-03-24T13:00:00"}]}`)
	if IsRoundTrip(stopover) {
		t.Error("one way with a stopover: want not a round trip")
	}
}

func TestJourneyDeparture_NoTimezone(t *testing.T) {
	_, hasInstant, local, hasLocal := JourneyDeparture([]FlightLeg{{DepartureTime: "2027-03-28T14:10:00"}})
	if hasInstant {
		t.Error("an offset-less time without a zone must not become an instant")
	}
	if !hasLocal || local.Day() != 28 {
		t.Errorf("local = %v (%v)", local, hasLocal)
	}
}

func TestJourneyTitle_NoFlightNumbers(t *testing.T) {
	if got := JourneyTitle([]FlightLeg{{DepartureAirport: "CUN", ArrivalAirport: "YYG"}}); got != "Flight CUN → YYG" {
		t.Errorf("title %q", got)
	}
}

func TestLegClock(t *testing.T) {
	tests := map[string]string{
		"2027-03-23T07:50:00":       "Tue Mar 23 07:50",
		"2027-03-23T13:50:00Z":      "Tue Mar 23 13:50",
		"2027-03-23T11:26:00-05:00": "Tue Mar 23 11:26",
		"2027-03-23":                "Tue Mar 23",
		"":                          "",
		"tomorrow morning":          "",
	}
	for in, want := range tests {
		if got := LegClock(in); got != want {
			t.Errorf("LegClock(%q) = %q, want %q", in, got, want)
		}
	}
}
