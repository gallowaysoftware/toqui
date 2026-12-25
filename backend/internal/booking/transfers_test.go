package booking

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// tripsOf reads trips written "pickup > drop-off, time, flight, driver", times
// as ddThh:mm of March 2027.
func tripsOf(lines ...string) []TransferTrip {
	var out []TransferTrip
	for _, l := range lines {
		f := append(strings.Split(l, ","), "", "", "")
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		from, to, _ := strings.Cut(f[0], ">")
		if f[1] != "" {
			f[1] = "2027-03-" + f[1]
		}
		out = append(out, TransferTrip{PickupLocation: strings.TrimSpace(from), DropoffLocation: strings.TrimSpace(to), PickupTime: f[1], FlightNumber: f[2], DriverName: f[3]})
	}
	return out
}

func transferMail(lines ...string) ParsedBooking {
	p := ParsedBooking{Type: "transfer", Title: "Voucher", Timezone: "America/Cancun", MailKind: mailItinerary}
	p.setTrips(tripsOf(lines...))
	return p
}

func bookedTransfer(p ParsedBooking) dbgen.Booking {
	return dbgen.Booking{
		Type: p.Type, Title: p.Title, Timezone: pgtype.Text{String: p.Timezone, Valid: p.Timezone != ""}, DetailsJson: p.Details,
		StartTime: bookingTimestamptz(p.StartTime, p.Timezone), EndTime: bookingTimestamptz(p.EndTime, p.Timezone),
		PriceCents: pgtype.Int8{Int64: p.PriceCents, Valid: p.PriceCents > 0}, MailIssuedAt: p.issuedAt(),
	}
}

func TestMergeTransfer_WhichTripAMailIsAbout(t *testing.T) {
	const (
		out  = "Airport T4 > Casa Tres Ceibas, 13T12:40, MA1812"
		home = "Casa Tres Ceibas lobby > Airport, 21T10:15, MA1813"
	)
	for _, tc := range []struct {
		name               string
		booked, mail, want []string
		became             []int
	}{
		{"another place at the same time", []string{out, home}, []string{"Main gate, 21T10:15"}, []string{out, "Main gate > Airport, 21T10:15, MA1813"}, []int{0, 1}},
		{"another place on the day, the same drop-off", []string{out, home}, []string{"Main gate > Airport, 21T09:00"}, []string{out, "Main gate > Airport, 21T09:00, MA1813"}, []int{0, 1}},
		{"another place on the day, the same flight", []string{out, home}, []string{"Main gate, 21T09:00, MA 1813"}, []string{out, "Main gate > Airport, 21T09:00, MA 1813"}, []int{0, 1}},
		{"another place on the day, nothing in common", []string{out, home}, []string{"Beach club, 21T19:00"}, []string{out, home, "Beach club, 21T19:00"}, []int{0, 1}},
		{"a place that is no name, on the day", []string{out, "Casa Maya > Airport, 21T10:15"}, []string{"Hotel lobby, 21T11:00"}, []string{out, "Casa Maya > Airport, 21T11:00"}, []int{0, 1}},
		{"to a place that is no name", []string{out, home}, []string{"Airport > Your hotel, 13T14:00"}, []string{strings.Replace(out, "12:40", "14:00", 1), home}, []int{0, 1}},
		{"a spot there", []string{out, home}, []string{"Main gate > Airport, 21T11:00"}, []string{out, "Main gate > Airport, 21T11:00, MA1813"}, []int{0, 1}},
		{"another place and day", []string{out, home}, []string{"Beach club > Airport, 19T19:00"}, []string{out, "Beach club > Airport, 19T19:00, MA1813"}, []int{0, 1}},
		{"another flight on another day, nowhere", []string{out}, []string{", 21T10:15, MA1813"}, []string{out, ", 21T10:15, MA1813"}, []int{0}},
		{"another flight on the day", []string{out, home}, []string{", 21T12:00, MA1999"}, []string{out, home, ", 21T12:00, MA1999"}, []int{0, 1}},
		{"another flight on another day, the same place", []string{out, home}, []string{"Casa Tres Ceibas, 22T12:00, MA1999"}, []string{out, "Casa Tres Ceibas lobby > Airport, 22T12:00, MA1999"}, []int{0, 1}},
		{"a place with accents", []string{"Aeropuerto Mérida, 13T12:40", home}, []string{"aeropuerto merida, 14T12:40"}, []string{"Aeropuerto Mérida, 14T12:40", home}, []int{0, 1}},
		{"one way and back between two hotels of a town", []string{"Hotel Maya Tulum > Hotel Azul Tulum, 13T09:00"}, []string{"Hotel Azul Tulum > Hotel Maya Tulum, 13T18:00"},
			[]string{"Hotel Maya Tulum > Hotel Azul Tulum, 13T09:00", "Hotel Azul Tulum > Hotel Maya Tulum, 13T18:00"}, []int{0}},
		{"on from where the first ends", []string{"Airport > Casa Maya, 13T09:00"}, []string{"Casa Maya, 13T18:00"}, []string{"Airport > Casa Maya, 13T09:00", "Casa Maya, 13T18:00"}, []int{0}},
		{"the same way twice, by the day", []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 16T09:00"}, []string{"Casa Maya > Ruins, 16T11:00"},
			[]string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 16T11:00"}, []int{0, 1}},
		{"the same way twice, by the day before the rest", []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya, 16T09:00"}, []string{"Casa Maya > Ruins, 16T11:00"},
			[]string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 16T11:00"}, []int{0, 1}},
		{"the same way twice, by the nearer day", []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 18T09:00"}, []string{"Casa Maya > Ruins, 17T11:00"},
			[]string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 17T11:00"}, []int{0, 1}},
		{"two on a day, by the place before the time", []string{"Casa Maya > Ruins, 14T09:00", "Ruins > Casa Maya, 14T12:00"}, []string{"Casa Maya, 14T12:00"},
			[]string{"Casa Maya > Ruins, 14T12:00", "Ruins > Casa Maya, 14T12:00"}, []int{0, 1}},
		{"a day with two, by what they have in common", []string{"Airport > Casa Maya, 14T09:00", "Airport > Casa Azul, 14T10:00"}, []string{"Airport > Casa Maya, 14T10:30"},
			[]string{"Airport > Casa Azul, 14T10:00", "Airport > Casa Maya, 14T10:30"}, []int{1, 0}},
		{"as near to one as to the other", []string{out, "Casa Tres Ceibas > Airport, 21T12:40"}, []string{", 17T12:40"}, []string{out, ", 17T12:40", "Casa Tres Ceibas > Airport, 21T12:40"}, []int{0, 2}},
		{"a list in which two could be one booked", []string{"Casa Maya > Ruins, 14T09:00"}, []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 16T09:00"},
			[]string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Ruins, 16T09:00"}, []int{0}},
		{"an itinerary with another hotel and other days", []string{out, home}, []string{"Airport T4 > Casa Azul, 14T12:40", "Casa Azul > Airport, 22T10:15, MA1999"},
			[]string{"Airport T4 > Casa Azul, 14T12:40, MA1812", "Casa Azul > Airport, 22T10:15, MA1999"}, []int{0, 1}},
		{"an itinerary that goes back first", []string{out, home}, []string{"Casa Azul > Airport, 09T10:15", "Airport T4 > Casa Azul, 24T12:40"},
			[]string{"Casa Azul > Airport, 09T10:15, MA1813", "Airport T4 > Casa Azul, 24T12:40, MA1812"}, []int{1, 0}},
		{"an itinerary that does not go back", []string{out, home}, []string{out, "Airport T4 > Casa Azul, 23T09:00"}, []string{out, home, "Airport T4 > Casa Azul, 23T09:00"}, []int{0, 1}},
		{"an itinerary of fewer trips", []string{out, home}, []string{"Airport T4 > Casa Azul, 14T12:40"}, []string{"Airport T4 > Casa Azul, 14T12:40, MA1812", home}, []int{0, 1}},
		{"one way with another drop-off on another day", []string{out}, []string{"Airport T4 > Casa Azul, 14T12:40, MA1812"}, []string{"Airport T4 > Casa Azul, 14T12:40, MA1812"}, []int{0}},
		{"a trip that is there beside a like one", []string{"Main gate > Airport, 21T17:00", "> Airport, 21T17:00"}, []string{"> Airport, 21T17:00"}, []string{"Main gate > Airport, 21T17:00", "> Airport, 21T17:00"}, []int{0, 1}},
		{"from another hotel of the town", []string{"Hotel Riu Tulum > Ruins, 14T09:00"}, []string{"Hotel Sol Tulum > Ruins, 15T09:00"}, []string{"Hotel Riu Tulum > Ruins, 14T09:00", "Hotel Sol Tulum > Ruins, 15T09:00"}, []int{0}},
		{"further trips of a list, with only their dates", []string{", 13T09:00"}, []string{", 13T09:00", ", 21"}, []string{", 13T09:00", ", 21"}, []int{0}},
		{"a further flight with its date", []string{out, home}, []string{", 22,MA1999"}, []string{out, home, ", 22,MA1999"}, []int{0, 1}},
		{"another flight in the same minute", []string{", 14T09:00, MA1812"}, []string{", 14T09:00, MA1999"}, []string{", 14T09:00, MA1999"}, []int{0}},
		{"a driver for either of two from one place", []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Beach, 16T09:00"}, []string{"Casa Maya,,, Pedro"}, []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya > Beach, 16T09:00"}, []int{0, 1}},
		{"a day between two", []string{"Casa Maya > Ruins, 14", "Casa Maya > Ruins, 16"}, []string{"Casa Maya > Ruins, 15"}, []string{"Casa Maya > Ruins, 14", "Casa Maya > Ruins, 15", "Casa Maya > Ruins, 16"}, []int{0, 2}},
		{"its own places before the day of another", []string{"Airport > Casa Maya, 13T09:00", "Airport > Casa Azul, 16T09:00"}, []string{"Airport > Casa Azul, 13T15:00"},
			[]string{"Airport > Casa Maya, 13T09:00", "Airport > Casa Azul, 13T15:00"}, []int{0, 1}},
		{"its flight before the day of another", []string{"Airport > Casa Maya, 13T09:00, MA1812", "Airport > Casa Maya, 16T09:00, MA1814"}, []string{"Airport > Casa Maya, 13T15:00, MA1814"},
			[]string{"Airport > Casa Maya, 13T09:00, MA1812", "Airport > Casa Maya, 13T15:00, MA1814"}, []int{0, 1}},
		{"more in common before the time", []string{"Casa Maya > Ruins, 14T09:00", "Casa Maya, 14T12:00"}, []string{"Casa Maya > Ruins, 14T11:00"}, []string{"Casa Maya > Ruins, 14T11:00", "Casa Maya, 14T12:00"}, []int{0, 1}},
		{"back from a hotel with no name", []string{"Hotel > Ruins, 14T09:00"}, []string{"Ruins > Hotel, 14T17:00"}, []string{"Hotel > Ruins, 14T09:00", "Ruins > Hotel, 14T17:00"}, []int{0}},
		{"to the hotel of the airport at another time", []string{"Airport > Airport hotel, 14T09:00"}, []string{"Airport > Airport hotel, 14T10:00"}, []string{"Airport > Airport hotel, 14T10:00"}, []int{0}},
		{"other places in the same minute", []string{"Casa Maya > Ruins, 14T09:00"}, []string{"Casa Azul > Beach, 14T09:00"}, []string{"Casa Maya > Ruins, 14T09:00", "Casa Azul > Beach, 14T09:00"}, []int{0}},
		{"another place on the day, neither with a time", []string{"Casa Maya > Ruins, 14"}, []string{"Casa Azul > Ruins, 14"}, []string{"Casa Maya > Ruins, 14", "Casa Azul > Ruins, 14"}, []int{0}},
		{"a further trip with a date and a place", []string{out}, []string{"Casa Tres Ceibas, 21"}, []string{out, "Casa Tres Ceibas, 21"}, []int{0}},
		{"a further trip with no date, in a list", []string{out}, []string{out, "Casa Tres Ceibas > Airport"}, []string{out, "Casa Tres Ceibas > Airport"}, []int{0}},
		{"a further place with no date", []string{out, home}, []string{"Beach club"}, []string{out, home, "Beach club"}, []int{0, 1}},
		{"a date for one that had none", []string{out, "Casa Tres Ceibas > Airport"}, []string{"Casa Tres Ceibas, 12T10:00"}, []string{"Casa Tres Ceibas > Airport, 12T10:00", out}, []int{1, 0}},
		{"a time for one with its date", []string{out, "Casa Tres Ceibas > Airport, 21"}, []string{", 21T10:00"}, []string{out, "Casa Tres Ceibas > Airport, 21T10:00"}, []int{0, 1}},
		{"another date with no time", []string{out, home}, []string{"Casa Tres Ceibas, 20"}, []string{out, "Casa Tres Ceibas lobby > Airport, 20, MA1813"}, []int{0, 1}},
		{"its date with no time", []string{out, home}, []string{"Casa Tres Ceibas, 21"}, []string{out, home}, []int{0, 1}},
		{"another date with nothing else", []string{out, home}, []string{", 20"}, []string{out, home}, []int{0, 1}},
		{"another date and time with nothing else", []string{out}, []string{", 20T09:00"}, []string{out, ", 20T09:00"}, []int{0}},
		{"an itinerary with other days and no times", []string{out, home}, []string{"Airport T4 > Casa Azul, 14", "Casa Azul > Airport, 22"},
			[]string{"Airport T4 > Casa Azul, 14, MA1812", "Casa Azul > Airport, 22, MA1813"}, []int{0, 1}},
		{"a day trip there and back", []string{out, home}, []string{"Casa Tres Ceibas > Chichen Itza, 15T08:00", "Chichen Itza > Casa Tres Ceibas, 15T17:00"},
			[]string{out, "Casa Tres Ceibas > Chichen Itza, 15T08:00", "Chichen Itza > Casa Tres Ceibas, 15T17:00", home}, []int{0, 3}},
		{"a day trip on the day of the way back", []string{out, home}, []string{"Casa Tres Ceibas > Chichen Itza, 21T06:00"}, []string{out, "Casa Tres Ceibas > Chichen Itza, 21T06:00", home}, []int{0, 2}},
		{"the way out again and a day trip", []string{out, home}, []string{out, "Casa Tres Ceibas > Chichen Itza, 15T08:00"}, []string{out, "Casa Tres Ceibas > Chichen Itza, 15T08:00", home}, []int{0, 2}},
		{"from the hotel to that of the airport", []string{out, home}, []string{"Casa Tres Ceibas > Airport hotel, 20T18:00"}, []string{out, "Casa Tres Ceibas > Airport hotel, 20T18:00", home}, []int{0, 2}},
		{"its own places before a nearer day", []string{"Airport > Casa Maya, 13T09:00", "Airport > Casa Azul, 16T09:00"}, []string{"Airport > Casa Azul, 14T09:00"},
			[]string{"Airport > Casa Maya, 13T09:00", "Airport > Casa Azul, 14T09:00"}, []int{0, 1}},
		{"another place in the same minute, the same drop-off", []string{"Casa Maya > Ruins, 14T09:00"}, []string{"Casa Azul > Ruins, 14T09:00"}, []string{"Casa Azul > Ruins, 14T09:00"}, []int{0}},
		{"another place on the day, the same drop-off for many", []string{"Casa Maya > Ruins, 14T09:00"}, []string{"Casa Azul > Ruins, 14T10:00"}, []string{"Casa Maya > Ruins, 14T09:00", "Casa Azul > Ruins, 14T10:00"}, []int{0}},
		{"its flight with other places", []string{out, home}, []string{"Casa Azul > Merida, 20T09:00, MA1813"}, []string{out, "Casa Azul > Merida, 20T09:00, MA1813"}, []int{0, 1}},
		{"in another language", []string{"Cancun Airport > Casa Maya, 13T09:00"}, []string{"Aeropuerto de Cancún, 14T09:00"}, []string{"Aeropuerto de Cancún > Casa Maya, 14T09:00"}, []int{0}},
		{"only a spot that any place has", []string{"Casa Maya > Ruins, 14T09:00"}, []string{"Main gate, 15T09:00"}, []string{"Casa Maya > Ruins, 14T09:00", "Main gate, 15T09:00"}, []int{0}},
		{"a driver for one", []string{out, home}, []string{"Casa Tres Ceibas,,,Pedro"}, []string{out, home + ", Pedro"}, []int{0, 1}},
		{"a driver for either", []string{out, home}, []string{",,,Pedro"}, []string{out, home}, []int{0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bookedTransfer(transferMail(tc.booked...))
			for i, mail := range []ParsedBooking{transferMail(tc.mail...), {}} {
				if i == 1 {
					mail = transferMail(tc.want...)
				}
				m := mergeOther(b, mail, "")
				b.DetailsJson, b.StartTime = m.mail.Details, bookingTimestamptz(m.mail.StartTime, m.mail.Timezone)
				if got, want := bookedTrips(b), tripsOf(tc.want...); !slices.EqualFunc(got, want, func(a, b TransferTrip) bool {
					a.PickupTime, b.PickupTime = onItsClock(a.PickupTime, "America/Cancun"), onItsClock(b.PickupTime, "America/Cancun")
					return a == b
				}) {
					t.Fatalf("after mail %d:\n %+v\nwant\n %+v", i+1, got, want)
				}
				if i == 0 && (!slices.Equal(m.became, tc.became) || !m.newTimes) {
					t.Errorf("became %v, want %v", m.became, tc.became)
				}
			}
		})
	}
}

func TestMergeTransfer_WhatElseAMailChanges(t *testing.T) {
	const out, home = "Airport > Casa Maya, 13T12:40", "Casa Maya > Airport, 21T10:15"
	both, back, one := transferMail(out, home), transferMail("Casa Maya > Airport, 21T09:00"), transferMail(out)
	both.PriceCents, both.EndTime, one.EndTime = 340000, "2027-03-13T13:40", "2027-03-13T13:40"
	const day = "2027-03-13T"
	for _, tc := range []struct {
		name          string
		booked, mail  ParsedBooking
		change        func(p *ParsedBooking)
		title         string
		price         int64
		start, end    string
		detail, value string
	}{
		{"about one trip", both, back, func(p *ParsedBooking) { p.Title, p.PriceCents, p.EndTime = "Way back", 100, "2027-03-21T10:00" }, "", 0, day + "12:40", day + "13:40", "", ""},
		{"about both", both, both, func(p *ParsedBooking) { p.Title, p.PriceCents = "Both ways", 350000 }, "Both ways", 350000, day + "12:40", day + "13:40", "", ""},
		{"the first at another time", both, transferMail("Airport > Casa Maya, 13T15:00"), func(*ParsedBooking) {}, "", 0, day + "15:00", "", "", ""},
		{"one way at another time", one, transferMail("Airport > Casa Maya, 13T15:00"), func(p *ParsedBooking) { p.EndTime = day + "16:00" }, "Voucher", 0, day + "15:00", day + "16:00", "", ""},
		{"its cancellation", both, back, func(p *ParsedBooking) { p.Title, p.MailKind = "Cancelled: Way back", mailCancellation }, "", 0, day + "12:40", day + "13:40", "", ""},
		{"a cancellation of both", both, both, func(p *ParsedBooking) { p.Title, p.MailKind, p.PriceCents = "Cancelled: Van", mailCancellation, 0 }, "Cancelled: Van", 0, day + "12:40", day + "13:40", "", ""},
		{"a cancellation that names neither", both, transferMail(""), func(p *ParsedBooking) { p.Title, p.MailKind = "Cancelled: Van", mailCancellation }, "Cancelled: Van", 0, day + "12:40", day + "13:40", "", ""},
		{"a cancellation with a time of its own", one, transferMail("Beach club, 20T09:00"), func(p *ParsedBooking) { p.MailKind = mailCancellation }, "", 0, day + "12:40", day + "13:40", "trips", ""},
		{"no pickup time beside the start", ParsedBooking{Type: "transfer", Timezone: "America/Cancun", StartTime: day + "12:40"}, transferMail("Airport > Casa Maya"),
			func(*ParsedBooking) {}, "Voucher", 0, day + "12:40", "", "", ""},
		{"what a mail leaves out", ParsedBooking{Type: "transfer", Timezone: "America/Cancun", StartTime: day + "12:40", Details: []byte(`{"vehicle_type":"Van"}`)}, one,
			func(*ParsedBooking) {}, "Voucher", 0, day + "12:40", day + "13:40", "vehicle_type", "Van"},
		{"with no time, and another zone", one, transferMail("Airport > Casa Maya"), func(p *ParsedBooking) { p.Timezone = "America/Mexico_City" }, "Voucher", 0, day + "12:40", day + "13:40", "", ""},
		{"about one trip, in another zone", both, back, func(p *ParsedBooking) { p.Timezone = "America/Mexico_City" }, "", 0, day + "12:40", day + "13:40", "", ""},
		{"about one trip, at another place in another zone", both, transferMail("Tijuana > Casa Maya, 13T12:40"), func(p *ParsedBooking) { p.Timezone = "America/Los_Angeles" }, "", 0, day + "12:40", day + "13:40", "", ""},
		{"at another place with no time, in another zone", one, transferMail("Airport > Tijuana, 13"), func(p *ParsedBooking) { p.Timezone = "America/Los_Angeles" }, "Voucher", 0, day + "12:40", day + "13:40", "", ""},
		{"a corrected voucher, in another zone", transferMail("Cancun Airport > Casa Maya, 13T12:40", home), transferMail("Cancun Airport > Casa Maya, 13T12:40", home),
			func(p *ParsedBooking) { p.Timezone = "America/Los_Angeles" }, "Voucher", 0, day + "15:40", "", "", ""},
		{"a notice of the same place, in another zone", transferMail("Cancun Airport > Casa Maya, 13T12:40"), transferMail("Cancun Airport > Casa Maya, 13T12:40"), func(p *ParsedBooking) { p.Timezone = "America/Los_Angeles"; p.MailKind = mailNotice }, "", 0, day + "12:40", "", "", ""},
		{"at a spot there, in another zone", one, transferMail("Main gate > Casa Maya, 13T15:00"), func(p *ParsedBooking) { p.Timezone, p.MailKind = "Europe/Paris", mailNotice }, "", 0, day + "15:00", "", "", ""},
		{"to another place, in another zone", one, transferMail("Airport > Tijuana, 13T12:40"), func(p *ParsedBooking) { p.Timezone, p.MailKind = "America/Los_Angeles", mailNotice }, "", 0, day + "15:40", "", "", ""},
		{"with a further trip with no time, in another zone", one, transferMail(out, "Casa Maya > Airport, 21"), func(p *ParsedBooking) { p.Timezone, p.MailKind = "America/Los_Angeles", mailNotice }, "", 0, day + "15:40", "", "", ""},
		{"cancelled at another place, in another zone", one, transferMail("Tijuana > Casa Maya, 13T12:40"), func(p *ParsedBooking) { p.Timezone, p.MailKind = "America/Los_Angeles", mailCancellation }, "Voucher", 0, day + "12:40", day + "13:40", "", ""},
		{"a cancellation with another van", ParsedBooking{Type: "transfer", Timezone: "America/Cancun", StartTime: day + "12:40", Details: []byte(`{"vehicle_type":"Van"}`)}, one,
			func(p *ParsedBooking) { p.MailKind, p.Details = mailCancellation, []byte(`{"vehicle_type":"Bus"}`) }, "Voucher", 0, day + "12:40", day + "13:40", "vehicle_type", "Van"},
		{"at another place, in another zone", one, transferMail("Tijuana > Casa Maya, 13T12:40"), func(p *ParsedBooking) { p.Timezone, p.MailKind = "America/Los_Angeles", mailNotice }, "", 0, day + "15:40", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change(&tc.mail)
			m := mergeOther(bookedTransfer(tc.booked), tc.mail, "").mail
			if m.Title != tc.title || m.PriceCents != tc.price {
				t.Errorf("title %q, price %d", m.Title, m.PriceCents)
			}
			start, end := bookingTimestamptz(m.StartTime, m.Timezone), bookingTimestamptz(m.EndTime, m.Timezone)
			wantStart, wantEnd := bookingTimestamptz(tc.start, "America/Cancun"), bookingTimestamptz(tc.end, "America/Cancun")
			if !start.Time.Equal(wantStart.Time) || !end.Time.Equal(wantEnd.Time) {
				t.Errorf("from %q to %q in %s", m.StartTime, m.EndTime, m.Timezone)
			}
			var d map[string]any
			if _ = json.Unmarshal(m.Details, &d); tc.detail != "" && cmp.Or(d[tc.detail], any("")) != any(tc.value) {
				t.Errorf("details %s", m.Details)
			}
		})
	}
}

// With no zone of its own, a booking has its times by their offsets, until a
// mail gives the zone.
func TestMergeTransfer_AZoneForTheTimes(t *testing.T) {
	booked := ParsedBooking{Type: "transfer"}
	trips := tripsOf("Airport > Casa Maya, 13T01:40", "Casa Maya > Airport, 21T01:15")
	trips[0].PickupTime, trips[1].PickupTime = "2027-03-13T01:40:00Z", "2027-03-21T01:15:00Z"
	booked.setTrips(trips)
	m := mergeOther(bookedTransfer(booked), transferMail("Airport > Casa Maya, 12T20:40", "Casa Maya > Airport, 20T21:00"), "").mail
	trips = listedTrips(m.Details)
	if m.Timezone != "America/Cancun" || len(trips) != 2 || trips[0].PickupTime != "2027-03-12T20:40" || trips[1].PickupTime != "2027-03-20T21:00" {
		t.Errorf("%s in %s", m.Details, m.Timezone)
	}
	m = mergeOther(bookedTransfer(booked), transferMail("Airport > Casa Maya, 12T20:40"), "").mail
	if trips = listedTrips(m.Details); trips[1].PickupTime != "2027-03-20T20:15:00" {
		t.Errorf("the other trip leaves at %s", trips[1].PickupTime)
	}
}

// The offset a parser adds can be that of another time of year.
func TestMailedTrips_OffSeasonOffset(t *testing.T) {
	p := ParsedBooking{Type: "transfer", Timezone: "Europe/Paris", Details: []byte(`{"trips":[
		{"pickup_location":"Orly","pickup_time":"2027-04-01T09:00:00+01:00"},{"pickup_location":"Hotel","pickup_time":"2027-04-08T09:00:00+02:00"}]}`)}
	for i, want := range []string{"2027-04-01T09:00:00", "2027-04-08T09:00:00"} {
		if got := p.mailedTrips()[i].PickupTime; got != want {
			t.Errorf("trip %d leaves at %s, want %s", i, got, want)
		}
	}
}

// Which trips of an older itinerary a booking is given.
func TestMergeTransfer_AnOlderItinerary(t *testing.T) {
	const out, home = "Airport > Casa Maya, 13T12:40", "Casa Maya > Airport, 21T10:15"
	for _, tc := range []struct {
		name         string
		booked, want []string
	}{
		{"the way back is booked", []string{"Casa Maya > Airport, 20T09:00"}, []string{out, "Casa Maya > Airport, 20T09:00"}},
		{"the way back, by its pickup", []string{"Casa Maya, 21T09:00"}, []string{out, "Casa Maya > Airport, 21T09:00"}},
		{"the way back, by no name", []string{"Hotel lobby, 21T09:00"}, []string{out, "Hotel lobby > Airport, 21T09:00"}},
		{"both, the way back from another place", []string{out, "Casa Azul > Airport, 20T09:00"}, []string{out, "Casa Azul > Airport, 20T09:00"}},
		{"both, the way back from an unlike place to none", []string{out, "Casa Azul, 20T09:00"}, []string{out, "Casa Azul, 20T09:00", home}},
		{"the way out, to another place", []string{"Airport > Casa Azul, 14T12:40"}, []string{"Airport > Casa Azul, 14T12:40", home}},
		{"another ride", []string{"Ruins > Beach, 15T09:00"}, []string{out, "Ruins > Beach, 15T09:00", home}},
	} {
		booked, mail := transferMail(tc.booked...), transferMail(out, home)
		booked.IssuedAt, mail.IssuedAt = "2026-12-05T10:00:00Z", "2026-12-01T10:00:00Z"
		b := bookedTransfer(booked)
		b.DetailsJson = mergeOther(b, mail, "").mail.Details
		b.StartTime = pgtype.Timestamptz{}
		if got, want := bookedTrips(b), tripsOf(tc.want...); !slices.Equal(got, want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, want)
		}
	}
}

// What a parser gives in another form than it is asked for.
func TestTransferTrips_WhatCannotBeRead(t *testing.T) {
	b := dbgen.Booking{Type: "transfer", DetailsJson: []byte(`{"num_passengers":"2 adults","trips":[{"pickup_location":"Airport","flight_number":1812,"driver_name":["Ana"]},{"pickup_location":"Casa","flight_number":0}]}`)}
	if got, want := TransferTrips(b), tripsOf("Airport,, 1812", "Casa"); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, details := range []string{`{"trips":"two"}`, `[]`, ``, `{"trips":null}`} {
		if b.DetailsJson = []byte(details); TransferTrips(b) != nil {
			t.Errorf("%s has trips", details)
		}
	}
}

func TestMergeTransfer_KeepsANumberTheMailDoesNotGive(t *testing.T) {
	booked, mail := transferMail("Airport, 13T12:40"), transferMail("Airport, 13T12:40")
	booked.Details, mail.Details = []byte(`{"num_passengers":5}`), []byte(`{"num_passengers":0}`)
	mail.setTrips(mail.mailedTrips())
	if m := mergeOther(bookedTransfer(booked), mail, "").mail; !strings.Contains(string(m.Details), `"num_passengers":5`) {
		t.Errorf("details %s", m.Details)
	}
}

func TestMergeTransfer_WhatTheBookingItselfSays(t *testing.T) {
	booked, mail := transferMail("Airport > Casa Maya"), transferMail("")
	booked.Timezone, mail.Timezone = "America/Toronto", "America/Toronto"
	b := bookedTransfer(booked)
	b.StartTime = bookingTimestamptz("2027-11-07T01:30:00-05:00", "")
	b.DepartureLocation, b.ArrivalLocation = pgtype.Text{String: "Airport", Valid: true}, pgtype.Text{String: "Casa Maya", Valid: true}
	mail.Details = []byte(`{"pickup_location":"Main gate","dropoff_location":"Casa Maya lobby","pickup_time":"2027-11-07T01:30:00-05:00"}`)
	m := mergeOther(b, mail, "").mail
	if m.DepartureLocation != "Main gate" || m.ArrivalLocation != "Casa Maya lobby" || m.StartTime != "2027-11-07T01:30:00-05:00" {
		t.Errorf("from %q to %q at %s", m.DepartureLocation, m.ArrivalLocation, m.StartTime)
	}
}

func TestPickupClock(t *testing.T) {
	for s, want := range map[string]string{
		"2027-11-07T01:30:00-05:00": "2027-11-07T01:30:00-05:00", "2027-11-07T01:30:00-04:00": "2027-11-07T01:30:00", "2027-11-08T01:30:00-05:00": "2027-11-08T01:30:00",
	} {
		if got := pickupClock(s, "America/Toronto"); got != want {
			t.Errorf("%s is %s, want %s", s, got, want)
		}
	}
}

func TestClosestTransfer(t *testing.T) {
	booked := func(provider string, lines ...string) dbgen.Booking {
		b := bookedTransfer(transferMail(lines...))
		b.Title, b.Provider = provider+lines[0], pgtype.Text{String: provider, Valid: true}
		return b
	}
	near, far := booked("Riviera", "Airport > Casa, 10T09:00", "Casa > Airport, 20T09:00"), booked("Riviera", "Airport > Casa, 14T09:00")
	other := booked("Coral", "Casa > Airport, 21T09:00")
	mail := transferMail("Casa > Airport, 21T09:00")
	mail.Provider = "Riviera"
	if got, ok := closestTransfer(&mail, []dbgen.Booking{other, far, near}); !ok || got.Title != near.Title {
		t.Errorf("found %q, %v", got.Title, ok)
	}
	sameDay := transferMail("Airport > Beach club, 10T11:00")
	if _, ok := closestTransfer(&sameDay, []dbgen.Booking{near}); !ok {
		t.Error("with another drop-off on the day: found none")
	}
	for _, line := range []string{"Casa > Airport, 28T09:00", "Casa > Airport", "Airport > Beach club, 12T09:00"} {
		later := transferMail(line)
		if got, ok := closestTransfer(&later, []dbgen.Booking{near}); ok {
			t.Errorf("%s: found %q", line, got.Title)
		}
	}
}

func TestMailedTrips(t *testing.T) {
	p := ParsedBooking{Type: "transfer", StartTime: "2027-03-13T12:40", DepartureLocation: "Airport", Details: []byte(`{"driver_name":"Ana",
		"trips":[{"pickup_time":"2027-03-13"},{},{"pickup_location":"Casa","pickup_time":"2027-03-21T10:15"},{"pickup_location":"Casa","pickup_time":"2027-03-21T10:15"}]}`)}
	if got, want := p.mailedTrips(), tripsOf("Airport, 13T12:40,, Ana", "Casa, 21T10:15"); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// The top-level fields are one trip's, whichever is listed first.
	p.DepartureLocation, p.Details = "", []byte(`{"pickup_location":"Airport","flight_number":"MA1812","trips":[
		{"pickup_location":"Casa","dropoff_location":"Airport","pickup_time":"2027-03-21T10:15"},{"pickup_location":"Airport","dropoff_location":"Casa","pickup_time":"2027-03-13T12:40"}]}`)
	if got, want := p.mailedTrips(), tripsOf("Airport > Casa, 13T12:40, MA1812", "Casa > Airport, 21T10:15"); !slices.Equal(got, want) {
		t.Errorf("listed the other way round: got %+v, want %+v", got, want)
	}
	p.StartTime, p.Details = "", []byte(`{"flight_number":"MA1813","trips":[{"pickup_location":"Airport","flight_number":"MA1812"},{"pickup_location":"Casa"}]}`)
	if got, want := p.mailedTrips(), tripsOf("Airport,, MA1812", "Casa,, MA1813"); !slices.Equal(got, want) {
		t.Errorf("with the flight of the second: got %+v, want %+v", got, want)
	}
	p.Details = []byte(`{"driver_name":"Ana","trips":[{"pickup_location":"Casa","pickup_time":"2027-03-21T10:15"},{"pickup_location":"Airport","pickup_time":"2027-03-13T12:40"}]}`)
	if got, want := p.mailedTrips(), tripsOf("Airport, 13T12:40,, Ana", "Casa, 21T10:15"); !slices.Equal(got, want) {
		t.Errorf("with a driver of either: got %+v, want %+v", got, want)
	}
}
