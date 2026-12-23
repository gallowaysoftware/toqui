package booking

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// Home from Cancun through Toronto; the outbound left Ottawa on Toronto time.
var (
	fromOttawa = FlightLeg{DepartureAirport: "Ottawa (YOW)", ArrivalAirport: "Cancun (CUN)", DepartureTime: "2027-03-13T06:10:00", ArrivalTime: "2027-03-13T12:40:00", DepartureTimezone: "America/Toronto"}
	toToronto  = FlightLeg{DepartureAirport: "Cancun (CUN)", ArrivalAirport: "Toronto (YYZ)", DepartureTime: "2027-03-21T13:55:00", ArrivalTime: "2027-03-21T19:20:00", DepartureTimezone: "America/Cancun"}
	toOttawa   = FlightLeg{DepartureAirport: "Toronto (YYZ)", ArrivalAirport: "YOW", DepartureTime: "2027-03-21T21:10:00", ArrivalTime: "2027-03-21T22:14:00", DepartureTimezone: "America/Toronto"}
)

func TestJourneyArrival(t *testing.T) {
	all := []FlightLeg{fromOttawa, toToronto, toOttawa}
	withArrival := func(l FlightLeg, arrivalTime, zone string) FlightLeg {
		l.ArrivalTime, l.ArrivalTimezone = arrivalTime, zone
		return l
	}
	inZone := func(l FlightLeg, zone string) FlightLeg {
		l.DepartureTimezone = zone
		return l
	}
	nowhere := func(l FlightLeg) FlightLeg {
		l.DepartureAirport, l.ArrivalAirport = " ", ""
		return l
	}
	unreadable := toToronto
	unreadable.ArrivalTime = "21 Mar"

	cases := []struct {
		name    string
		journey []FlightLeg
		all     []FlightLeg
		want    time.Time
	}{
		{"zone of the leg that leaves the same airport", []FlightLeg{toToronto, toOttawa}, all, time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)},
		{"outbound lands where the return takes off", []FlightLeg{fromOttawa}, all, time.Date(2027, 3, 13, 17, 40, 0, 0, time.UTC)},
		{"the leg's own arrival zone", []FlightLeg{withArrival(toOttawa, "2027-03-21T22:14:00", "America/Halifax")}, all, time.Date(2027, 3, 22, 1, 14, 0, 0, time.UTC)},
		{"an offset on the time", []FlightLeg{withArrival(toOttawa, "2027-03-21T22:14:00-04:00", "")}, nil, time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)},
		{"no leg leaves the arrival airport", []FlightLeg{toToronto, toOttawa}, []FlightLeg{toToronto, toOttawa}, time.Time{}},
		{"a zone that does not load", []FlightLeg{withArrival(toOttawa, "2027-03-21T22:14:00", "Ottawa")}, nil, time.Time{}},
		{"a date with no time", []FlightLeg{withArrival(toOttawa, "2027-03-21", "America/Toronto")}, all, time.Time{}},
		{"no arrival time", []FlightLeg{withArrival(toOttawa, "", "America/Toronto")}, all, time.Time{}},
		{"an earlier leg's arrival is unreadable", []FlightLeg{unreadable, toOttawa}, all, time.Time{}},
		{"an offset wins over every zone, as it does for a start", []FlightLeg{withArrival(toOttawa, "2027-03-21T22:14:00Z", "America/Halifax")}, all, time.Date(2027, 3, 21, 22, 14, 0, 0, time.UTC)},
		{"a leg with an unusable zone is passed over", []FlightLeg{toOttawa}, []FlightLeg{inZone(fromOttawa, "Ottawa"), fromOttawa}, time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)},
		{"legs that name one airport's zone two ways", []FlightLeg{toOttawa}, []FlightLeg{fromOttawa, inZone(fromOttawa, "America/New_York")}, time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)},
		{"legs that disagree about an airport's zone, first way round", []FlightLeg{toOttawa}, []FlightLeg{fromOttawa, inZone(fromOttawa, "America/Vancouver")}, time.Time{}},
		{"legs that disagree about an airport's zone, other way round", []FlightLeg{toOttawa}, []FlightLeg{inZone(fromOttawa, "America/Vancouver"), fromOttawa}, time.Time{}},
		{"unnamed airports are not one airport", []FlightLeg{nowhere(toOttawa)}, []FlightLeg{nowhere(fromOttawa)}, time.Time{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := JourneyArrival(c.journey, c.all)
			if ok != !c.want.IsZero() || !got.Equal(c.want) {
				t.Errorf("arrival = %v (%v), want %v", got, ok, c.want)
			}
		})
	}
}

func TestFlightEnd(t *testing.T) {
	const roundTripLegs = `{"legs":[
		{"departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T12:40:00"%s},
		{"departure_airport":"CUN","arrival_airport":"YOW","departure_time":"2027-03-21T13:55:00","arrival_time":"2027-03-21T22:14:00"%s}]}`
	const toronto, cancun = `,"departure_timezone":"America/Toronto"`, `,"departure_timezone":"America/Cancun"`
	outbound := time.Date(2027, 3, 13, 11, 10, 0, 0, time.UTC)
	outboundLands := time.Date(2027, 3, 13, 17, 40, 0, 0, time.UTC)
	back := time.Date(2027, 3, 21, 18, 55, 0, 0, time.UTC)
	backLands := time.Date(2027, 3, 22, 2, 14, 0, 0, time.UTC)
	unknown := time.Time{}

	startingAt := func(b dbgen.Booking, start time.Time) dbgen.Booking {
		b.StartTime = pgtype.Timestamptz{Time: start, Valid: true}
		return b
	}
	roundTrip := flightWithLegs(t, fmt.Sprintf(roundTripLegs, toronto, cancun))
	// The return's two legs are swapped, so the last one listed lands in
	// Toronto on the 21st: read as the outbound's end, an eight-day flight.
	outOfOrder := flightWithLegs(t, `{"legs":[
		{"departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T12:40:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"YYZ","arrival_airport":"YOW","departure_time":"2027-03-21T21:10:00","arrival_time":"2027-03-21T22:14:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"CUN","arrival_airport":"YYZ","departure_time":"2027-03-21T13:55:00","arrival_time":"2027-03-21T19:20:00","departure_timezone":"America/Cancun"}]}`)
	// Out and back inside a day: FlightJourneys reads the return as a connection.
	dayTrip := flightWithLegs(t, `{"legs":[
		{"departure_airport":"YOW","arrival_airport":"YYZ","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T07:15:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"YYZ","arrival_airport":"yow ","departure_time":"2027-03-13T18:00:00","arrival_time":"2027-03-13T19:05:00","departure_timezone":"America/Toronto"}]}`)
	dayTripLands := time.Date(2027, 3, 14, 0, 5, 0, 0, time.UTC)
	// The same, with home written two ways and an offset that gives the
	// return's arrival an instant without any zone lookup.
	dayTripRespelled := flightWithLegs(t, `{"legs":[
		{"departure_airport":"Ottawa (YOW)","arrival_airport":"YYZ","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T07:15:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"YYZ","arrival_airport":"YOW","departure_time":"2027-03-13T18:00:00","arrival_time":"2027-03-13T19:05:00-05:00","departure_timezone":"America/Toronto"}]}`)
	// Out on the 13th, back 30 hours after landing: two journeys, and the
	// return's arrival is still inside maxFlight of the outbound's departure.
	const twoDayLegs = `{"legs":[
		{"departure_airport":"YOW","arrival_airport":"YYZ","departure_time":"%s","arrival_time":"2027-03-13T07:15:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"YYZ","arrival_airport":"YOW","departure_time":"2027-03-14T13:15:00","arrival_time":"2027-03-14T14:20:00"%s}]}`
	twoDays := flightWithLegs(t, fmt.Sprintf(twoDayLegs, "2027-03-13T06:10:00", toronto))
	twoDaysLands := time.Date(2027, 3, 13, 12, 15, 0, 0, time.UTC)
	twoDaysBack := time.Date(2027, 3, 14, 17, 15, 0, 0, time.UTC)
	twoDaysBackLands := time.Date(2027, 3, 14, 18, 20, 0, 0, time.UTC)
	oneWay := func(arrival string) dbgen.Booking {
		return flightWithLegs(t, fmt.Sprintf(`{"legs":[{"departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T06:10:00-05:00","arrival_time":%q}]}`, arrival))
	}
	noLegs := startingAt(flightWithLegs(t, `{}`), outbound)
	// A country after the city is not an airport code: Vancouver is not
	// Toronto, so no leg gives the return's arrival a zone.
	openJaw := flightWithLegs(t, `{"legs":[
		{"departure_airport":"Toronto, CAN","arrival_airport":"Cancun, MEX","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T12:40:00","departure_timezone":"America/Toronto"},
		{"departure_airport":"Cancun, MEX","arrival_airport":"Vancouver, CAN","departure_time":"2027-03-21T13:55:00","arrival_time":"2027-03-21T18:30:00","departure_timezone":"America/Cancun"}]}`)
	sameCountry := flightWithLegs(t, `{"legs":[
		{"departure_airport":"Orlando, USA","arrival_airport":"Miami, USA","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T07:15:00-05:00","departure_timezone":"America/New_York"}]}`)

	cases := []struct {
		name    string
		booking dbgen.Booking
		departs time.Time
		own     time.Time
		want    time.Time
	}{
		{"outbound", roundTrip, outbound, unknown, outboundLands},
		{"return", roundTrip, back, unknown, backLands},
		{"first journey by the booking's start, its leg having no zone", startingAt(flightWithLegs(t, fmt.Sprintf(roundTripLegs, "", cancun)), outbound), outbound, unknown, outboundLands},
		{"own end before the return leaves", roundTrip, outbound, outbound.Add(5 * time.Hour), outbound.Add(5 * time.Hour)},
		{"own end is the return's arrival", roundTrip, outbound, backLands, outboundLands},
		{"own end a day on, the return's departure unknown", flightWithLegs(t, fmt.Sprintf(roundTripLegs, toronto, "")), outbound, outbound.Add(24 * time.Hour), unknown},
		{"own end on the last journey", roundTrip, back, back.Add(5 * time.Hour), back.Add(5 * time.Hour)},
		{"own end on the last journey, the outbound's departure unknown", flightWithLegs(t, fmt.Sprintf(roundTripLegs, "", cancun)), back, back.Add(5 * time.Hour), back.Add(5 * time.Hour)},
		{"own end too far out, legs arrive sooner", roundTrip, back, back.Add(49 * time.Hour), backLands},
		{"a time no journey departs at", roundTrip, outbound.Add(time.Hour), unknown, unknown},
		{"a time no journey departs at, with its own end", roundTrip, outbound.Add(time.Hour), outbound.Add(5 * time.Hour), outbound.Add(5 * time.Hour)},
		{"legs out of order", outOfOrder, outbound, unknown, unknown},
		{"legs out of order, with its own end", outOfOrder, outbound, outbound.Add(5 * time.Hour), unknown},
		{"back the same day", dayTrip, outbound, unknown, unknown},
		{"back the same day, own end the return's arrival", dayTrip, outbound, dayTripLands, unknown},
		{"back the same day, home written two ways", dayTripRespelled, outbound, unknown, unknown},
		{"back the same day, home written two ways, own end the return's arrival", dayTripRespelled, outbound, dayTripLands, unknown},
		{"own end is the return's arrival, inside the bound", twoDays, outbound, twoDaysBackLands, twoDaysLands},
		{"own end is the instant the return leaves", twoDays, outbound, twoDaysBack, twoDaysLands},
		{"own end is the second before the return leaves", twoDays, outbound, twoDaysBack.Add(-time.Second), twoDaysBack.Add(-time.Second)},
		{"a time no journey departs at, own end past the return's departure", startingAt(twoDays, outbound), outbound.Add(30 * time.Minute), twoDaysBackLands, unknown},
		{"a time no journey departs at, a journey's departure unknown", flightWithLegs(t, fmt.Sprintf(twoDayLegs, "2027-03-13T06:10:00", "")), outbound.Add(30 * time.Minute), outbound.Add(5 * time.Hour), unknown},
		{"the booking's start is not quite its first leg's", startingAt(flightWithLegs(t, fmt.Sprintf(twoDayLegs, "2027-03-13T06:15:00", toronto)), outbound), outbound, outbound.Add(time.Hour), outbound.Add(time.Hour)},
		{"open jaw, the countries written like codes, outbound", openJaw, outbound, unknown, outboundLands},
		{"open jaw, the countries written like codes, return", openJaw, back, unknown, unknown},
		{"one way between two cities of one country", sameCountry, outbound, unknown, time.Date(2027, 3, 13, 12, 15, 0, 0, time.UTC)},
		{"one way, moved to before it leaves, own end after", oneWay("2027-03-13T12:40:00-05:00"), outbound.Add(-2 * time.Hour), outbound.Add(5 * time.Hour), unknown},
		{"one way, moved to after it leaves, own end after", oneWay("2027-03-13T12:40:00-05:00"), outbound.Add(30 * time.Minute), outbound.Add(5 * time.Hour), outbound.Add(5 * time.Hour)},
		{"lands before it leaves", oneWay("2027-03-13T05:00:00-05:00"), outbound, unknown, unknown},
		{"lands as it leaves", oneWay("2027-03-13T06:10:00-05:00"), outbound, unknown, unknown},
		{"lands two days on", oneWay("2027-03-15T06:10:00-05:00"), outbound, unknown, outbound.Add(48 * time.Hour)},
		{"lands a year on", oneWay("2028-03-13T12:40:00-05:00"), outbound, unknown, unknown},
		{"no legs", noLegs, outbound, unknown, unknown},
		{"no legs, own end", noLegs, outbound, outbound.Add(5 * time.Hour), outbound.Add(5 * time.Hour)},
		{"no legs, own end before the start", noLegs, outbound, outbound.Add(-time.Hour), unknown},
		{"no legs, own end nine days on", noLegs, outbound, backLands, unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := FlightEnd(c.booking, c.departs, pgtype.Timestamptz{Time: c.own, Valid: !c.own.IsZero()})
			if ok != !c.want.IsZero() || !got.Equal(c.want) {
				t.Errorf("end = %v (%v), want %v", got, ok, c.want)
			}
		})
	}
}
