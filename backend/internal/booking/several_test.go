package booking

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestParsedMail_Each(t *testing.T) {
	const (
		flight = `{"type":"flight","title":"F","confirmation_code":"P1","mail_kind":"itinerary","issued_at":"2026-12-01","details":{"flight_number":"M1"}`
		hotel  = `{"type":"hotel","title":"H"}`
	)
	for _, tc := range []struct{ name, answer, want string }{
		{"one booking", flight + `}`, "flight F"},
		{"a package", flight + `,"also_booked":[` + hotel + `,{"type":"transfer","title":"T"}]}`, "flight F, hotel H, transfer T"},
		{"a bare list", `[` + flight + `},` + hotel + `]`, "flight F, hotel H"},
		{"an empty list", `[]`, "none "},
		{"none further", flight + `,"also_booked":null}`, "flight F"},
		{"one with no type of ours", flight + `,"also_booked":[{"type":"none"},{"type":"insurance","title":"I"},{"title":"X"}]}`, "flight F"},
		{"a second flight, with no code", flight + `,"also_booked":[{"type":"flight","title":"G","details":{"flight_number":"M2"}}]}`, "flight F M1+M2"},
		{"and with the same code", flight + `,"also_booked":[{"type":"flight","title":"G","confirmation_code":"p1"}]}`, "flight F"},
		{"and the same flight", flight + `,"also_booked":[{"type":"flight","title":"G","details":{"flight_number":"M 1"}}]}`, "flight F"},
		{"and with its own", flight + `,"also_booked":[{"type":"flight","title":"G","confirmation_code":"P2"}]}`, "flight F, flight G"},
		{"two trains of one order", `{"type":"train","title":"A","confirmation_code":"O1","details":{"train_number":"TER 96","departure_station":"Strasbourg","arrival_station":"Basel"},"also_booked":[
			{"type":"train","title":"B","details":{"train_number":"IR 27 2465","departure_station":"Basel","arrival_station":"Luzern"}}]}`, "train A, train B"},
		{"the order, then its trains", `{"type":"train","title":"Both","confirmation_code":"O1","start_time":"2027-05-26T11:21","also_booked":[
			{"type":"train","title":"A","start_time":"2027-05-26T11:21","details":{"train_number":"TER 96"}},{"type":"train","title":"B","start_time":"2027-05-27T10:04","details":{"train_number":"2465"}}]}`, "train A, train B"},
		{"one train twice", `{"type":"train","title":"A","details":{"train_number":"TER 96"},"also_booked":[{"type":"train","title":"B","details":{"train_number":"96"}}]}`, "train A"},
		{"two rooms of one hotel", `{"type":"hotel","title":"H","details":{"hotel_name":"Inn"},"also_booked":[{"type":"hotel","title":"Room 2","details":{"hotel_name":"The Inn"}}]}`, "hotel H"},
		{"one place on two days", `{"type":"restaurant","title":"A","start_time":"2027-06-01T19:00","details":{"restaurant_name":"Lipp"},"also_booked":[{"type":"restaurant","title":"B","start_time":"2027-06-02T19:00","details":{"restaurant_name":"Lipp"}}]}`, "restaurant A, restaurant B"},
		{"and lunch and dinner", `{"type":"restaurant","title":"A","start_time":"2027-06-01T12:00","details":{"restaurant_name":"Lipp"},"also_booked":[{"type":"restaurant","title":"B","start_time":"2027-06-01T19:00","details":{"restaurant_name":"Lipp"}}]}`, "restaurant A, restaurant B"},
		{"one place twice, once with no hour", `{"type":"restaurant","title":"A","start_time":"2027-06-01T12:00","details":{"restaurant_name":"Lipp"},"also_booked":[{"type":"restaurant","title":"B","start_time":"2027-06-01","details":{"restaurant_name":"Lipp"}}]}`, "restaurant A"},
		{"two hotels that share a word", `{"type":"hotel","title":"A","details":{"hotel_name":"Lutetia Paris"},"also_booked":[{"type":"hotel","title":"B","details":{"hotel_name":"Novotel Paris"}}]}`, "hotel A, hotel B"},
		{"a stay read as two types", `{"type":"hotel","title":"Villa Nice","also_booked":[{"type":"vacation_rental","title":"Villa Nice"}]}`, "hotel Villa Nice"},
		{"a hotel and a rental", `{"type":"hotel","title":"Hilton Paris","also_booked":[{"type":"vacation_rental","title":"Villa Nice"}]}`, "hotel Hilton Paris, vacation_rental Villa Nice"},
		{"a tour and an activity", `{"type":"tour","title":"Vatican tour","confirmation_code":"G1","start_time":"2027-06-01","also_booked":[{"type":"activity","title":"Pasta class","confirmation_code":"G1","start_time":"2027-06-03"}]}`, "tour Vatican tour, activity Pasta class"},
		{"tickets with dates alone", `{"type":"train","title":"A","start_time":"2027-05-26","details":{"departure_station":"Strasbourg","arrival_station":"Basel"},"also_booked":[
			{"type":"train","title":"B","start_time":"2027-05-26","details":{"departure_station":"Basel","arrival_station":"Luzern"}},{"type":"train","title":"C","start_time":"2027-05-27","details":{"departure_station":"Luzern","arrival_station":"Lugano"}}]}`, "train A, train B, train C"},
		{"the order, then its trains, with dates alone", `{"type":"train","title":"Both","start_time":"2027-05-26","details":{"departure_station":"Strasbourg","arrival_station":"Lugano"},"also_booked":[
			{"type":"train","title":"A","start_time":"2027-05-26","details":{"departure_station":"Strasbourg","arrival_station":"Basel"}},{"type":"train","title":"B","start_time":"2027-05-27","details":{"departure_station":"Basel","arrival_station":"Lugano"}}]}`, "train A, train B"},
		{"one line on two days", `{"type":"train","title":"A","start_time":"2027-06-01T08:00","details":{"train_number":"IC 8, IC 61","departure_station":"Zurich","arrival_station":"Interlaken"},"also_booked":[
			{"type":"train","title":"B","start_time":"2027-06-03T08:00","details":{"train_number":"IC 61","departure_station":"Bern","arrival_station":"Basel"}}]}`, "train A, train B"},
		{"a train, then its journey", `{"type":"train","title":"A","start_time":"2027-06-01T08:00","details":{"train_number":"9211","departure_station":"Strasbourg","arrival_station":"Basel"},"also_booked":[
			{"type":"train","title":"All","start_time":"2027-06-01T08:00","details":{"train_number":"9211, 2465","departure_station":"Strasbourg","arrival_station":"Luzern"}},
			{"type":"train","title":"B","start_time":"2027-06-01T10:00","details":{"train_number":"2465","departure_station":"Basel","arrival_station":"Luzern"}}]}`, "train All"},
		{"a night train and a part of it", `{"type":"train","title":"A","start_time":"2027-06-01T22:00","end_time":"2027-06-02T11:00","details":{"train_number":"401, 712","departure_station":"Zurich","arrival_station":"Zadar"},"also_booked":[
			{"type":"train","title":"B","start_time":"2027-06-02T08:00","details":{"train_number":"712","departure_station":"Zagreb","arrival_station":"Zadar"}}]}`, "train A"},
		{"one that cannot be read", flight + `,"also_booked":[{"type":"hotel","title":"I","num_guests":"two"},` + hotel + `]}`, "flight F, hotel H"},
		{"no list", flight + `,"also_booked":"a hotel"}`, "flight F"},
		{"a type of its own", flight + `,"also_booked":[{"type":"shuttle","title":"S","start_time":"2027-06-01"}]}`, "flight F, other S"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mail, err := parsedMail([]byte(tc.answer))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, b := range mail.each() {
				one := b.Type + " " + b.Title
				if legs := flightLegs(b.Type, b.Details); len(legs) > 0 {
					one += " " + strings.Join([]string{legs[0].FlightNumber, legs[1].FlightNumber}, "+")
				}
				got = append(got, one)
			}
			if strings.Join(got, ", ") != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	mail, _ := parsedMail([]byte(flight + `,"also_booked":[` + hotel + `]}`))
	if h := mail.each()[1]; h.MailKind != mailItinerary || h.IssuedAt != "2026-12-01" || h.ConfirmationCode != "" {
		t.Errorf("the hotel has %q, %q and %q of its mail", h.MailKind, h.IssuedAt, h.ConfirmationCode)
	}
	if _, err := parsedMail(json.RawMessage(`[1]`)); err == nil {
		t.Error("a list of numbers was read")
	}
}

func TestParsedMail_PricesAndCodes(t *testing.T) {
	const (
		a = `{"type":"train","title":"A","start_time":"2027-05-26T11:21","details":{"train_number":"9211"}`
		b = `{"type":"train","title":"B","start_time":"2027-05-27T10:04","details":{"train_number":"2465"}`
	)
	order := func(price, first, second string) string {
		return `{"type":"train","title":"Both","confirmation_code":"O1","currency":"EUR","start_time":"2027-05-26T11:21"` + price + `,"also_booked":[` + a + first + `},` + b + second + `}]}`
	}
	ride := func(from, to, at, price string) string {
		return `{"type":"transfer","title":"T","currency":"EUR","start_time":"` + at + `","details":{"pickup_location":"` + from + `","dropoff_location":"` + to + `"},"price":` + price
	}
	for _, tc := range []struct{ name, answer, want string }{
		{"the order's price", order(`,"price":100`, ``, ``), "A O1 100, B O1 0"},
		{"each its own", order(`,"price":100`, `,"currency":"EUR","price":60`, `,"currency":"EUR","price":40`), "A O1 60, B O1 40"},
		{"one with its own", order(`,"price":100`, ``, `,"currency":"EUR","price":40`), "A O1 100, B O1 0"},
		{"codes of their own", order(``, `,"confirmation_code":"P1"`, ``), "A P1 0, B O1 0"},
		{"two transfers", ride("Airport", "Hacienda", "2027-03-13T13:00", "30") + `,"also_booked":[` + ride("Hacienda", "Airport", "2027-03-20T09:00", "45") + `}]}`, "T  75"},
		{"one transfer twice", ride("Airport", "Hacienda", "2027-03-13T13:00", "30") + `,"also_booked":[` + ride("Airport", "Hacienda", "2027-03-13T13:00", "30") + `}]}`, "T  30"},
		{"a hotel with no code", `{"type":"hotel","title":"Hilton Paris","confirmation_code":"H1","also_booked":[{"type":"hotel","title":"Ibis Nice"}]}`, "Hilton Paris H1 0, Ibis Nice  0"},
	} {
		mail, err := parsedMail([]byte(tc.answer))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		mail.tidy()
		var got []string
		for _, b := range mail.each() {
			got = append(got, fmt.Sprintf("%s %s %d", b.Title, b.ConfirmationCode, b.PriceCents/100))
		}
		if strings.Join(got, ", ") != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// What the price is of goes with it, or a lower total is not believed.
func TestParsedMail_ThePriceStaysATotal(t *testing.T) {
	mail, err := parsedMail([]byte(`{"type":"train","title":"Both","currency":"EUR","price":80,"price_is":"total","start_time":"2027-05-26T11:21","also_booked":[
		{"type":"train","title":"A","start_time":"2027-05-26T11:21"},{"type":"train","title":"B","start_time":"2027-05-27T10:04"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	mail.tidy()
	if first := mail.each()[0]; first.PriceCents != 8000 || first.PriceIs != priceTotal {
		t.Errorf("the first train has %d, %q", first.PriceCents, first.PriceIs)
	}
}

// The parser is to list the trips of a transfer, and may give them apart.
func TestParsedMail_TransfersGivenApart(t *testing.T) {
	mail, err := parsedMail([]byte(`{"type":"transfer","title":"There","start_time":"2027-03-13T13:00","timezone":"America/Cancun","details":{"pickup_location":"Cancun Airport","dropoff_location":"Hacienda","pickup_time":"2027-03-13T13:00"},"also_booked":[
		{"type":"transfer","title":"Back","start_time":"2027-03-20T09:00","timezone":"America/Cancun","details":{"pickup_location":"Hacienda","dropoff_location":"Cancun Airport","pickup_time":"2027-03-20T09:00"}},
		{"type":"transfer","title":"There","start_time":"2027-03-13T13:00","timezone":"America/Cancun","details":{"pickup_location":"Cancun Airport","dropoff_location":"Hacienda","pickup_time":"2027-03-13T13:00"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	all := mail.each()
	if len(all) != 1 {
		t.Fatalf("%d bookings, want 1", len(all))
	}
	trips := all[0].mailedTrips()
	if len(trips) != 2 || trips[0].DropoffLocation != "Hacienda" || trips[1].PickupLocation != "Hacienda" {
		t.Errorf("trips %+v", trips)
	}
}
