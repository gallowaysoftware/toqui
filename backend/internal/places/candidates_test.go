package places

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func place(text string) Query   { return Query{Text: text} }
func airport(text string) Query { return Query{Text: text, Kind: KindAirport} }

const roundTrip = `{"departure_airport":"YYZ","legs":[
	{"flight_number":"AC 991","departure_airport":"YYZ","arrival_airport":"MEX","departure_time":"2027-03-20 09:00","arrival_time":"2027-03-20 13:30"},
	{"flight_number":"AC 992","departure_airport":"MEX Ciudad de Mexico","arrival_airport":"YYZ","departure_time":"2027-03-28 15:00","arrival_time":"2027-03-28 21:10"}]}`

func TestCandidates(t *testing.T) {
	flight := &dbgen.Booking{Type: "flight", DetailsJson: []byte(roundTrip)}
	tests := []struct {
		name string
		item Item
		want []Query
	}{
		{
			name: "a title alone names no place",
			item: Item{Title: "Dinner near the hotel"},
		},
		{
			name: "the place its creator named",
			item: Item{Title: "Morning at the shrine", LocationName: " Fushimi Inari Shrine,  Kyoto, Japan "},
			want: []Query{place("Fushimi Inari Shrine, Kyoto, Japan")},
		},
		{
			name: "a hotel by its address, then by its name and town",
			item: Item{Booking: &dbgen.Booking{Type: "hotel", DetailsJson: []byte(
				`{"hotel_name":"Hotel Lutetia","address":"45 Boulevard Raspail, Paris, FR 75006"}`)}},
			want: []Query{place("45 Boulevard Raspail, Paris, FR 75006"), place("Hotel Lutetia, Paris, FR")},
		},
		{
			name: "a hotel with no address is never asked for by name alone",
			item: Item{Booking: &dbgen.Booking{Type: "hotel", DetailsJson: []byte(`{"hotel_name":"Holiday Inn Express"}`)}},
		},
		{
			name: "nor is one whose address stops at the street",
			item: Item{Booking: &dbgen.Booking{Type: "hotel", DetailsJson: []byte(
				`{"hotel_name":"Marriott","address":"Av. Reforma 500"}`)}},
			want: []Query{place("Av. Reforma 500")},
		},
		{
			name: "an airport and a place of the same words are two questions",
			item: Item{LocationName: "YYZ airport", Booking: &dbgen.Booking{Type: "flight",
				DepartureLocation: pgtype.Text{String: "YYZ", Valid: true}}},
			want: []Query{place("YYZ airport"), airport("YYZ")},
		},
		{
			name: "text too long to be a place is not sent",
			item: Item{LocationName: strings.Repeat("Somewhere ", 40)},
		},
		{
			name: "the booking's own address before the one in its details",
			item: Item{Booking: &dbgen.Booking{Type: "hotel",
				Address:     pgtype.Text{String: "1 Main St, Halifax, NS", Valid: true},
				DetailsJson: []byte(`{"hotel_name":"The Inn","address":"elsewhere"}`)}},
			want: []Query{place("1 Main St, Halifax, NS"), place("The Inn, Halifax, NS")},
		},
		{
			name: "an outbound flight, from where it leaves",
			item: Item{Title: "Air Canada to Mexico City", Booking: flight},
			want: []Query{airport("YYZ")},
		},
		{
			name: "the return, from where the return leaves",
			item: Item{Title: "Flight MEX Ciudad de Mexico → YYZ (AC 992)", Booking: flight},
			want: []Query{airport("MEX")},
		},
		{
			name: "the return, titled when titles had the codes",
			item: Item{Title: "Flight Mexico City (MEX) → Toronto (YYZ) (AC 992)", Booking: &dbgen.Booking{Type: "flight", DetailsJson: []byte(`{"legs":[
				{"flight_number":"AC 991","departure_airport":"Toronto (YYZ)","arrival_airport":"Mexico City (MEX)","departure_time":"2027-03-13T08:00"},
				{"flight_number":"AC 992","departure_airport":"Mexico City (MEX)","arrival_airport":"Toronto (YYZ)","departure_time":"2027-03-20T12:00"}]}`)}},
			want: []Query{airport("MEX")},
		},
		{
			name: "a flight with no legs, from the booking's departure",
			item: Item{Booking: &dbgen.Booking{Type: "flight",
				DepartureLocation: pgtype.Text{String: "Charlottetown YYG", Valid: true}}},
			want: []Query{airport("YYG")},
		},
		{
			name: "a flight that says nothing of where",
			item: Item{Booking: &dbgen.Booking{Type: "flight", DetailsJson: []byte(`{}`)}},
		},
		{
			name: "an activity by its location, never by its name",
			item: Item{Booking: &dbgen.Booking{Type: "activity", DetailsJson: []byte(
				`{"activity_name":"Snorkelling","location":"Akumal Bay, Quintana Roo"}`)}},
			want: []Query{place("Akumal Bay, Quintana Roo")},
		},
		{
			name: "a train from its station, a transfer from its pickup",
			item: Item{Booking: &dbgen.Booking{Type: "train", DetailsJson: []byte(
				`{"departure_station":"Gare de Lyon, Paris","pickup_location":"Hotel Lutetia, Paris"}`)}},
			want: []Query{place("Hotel Lutetia, Paris"), place("Gare de Lyon, Paris")},
		},
		{
			name: "details that are not an object",
			item: Item{Booking: &dbgen.Booking{Type: "activity", DetailsJson: []byte(`["x"]`)}},
		},
		{
			name: "the same place twice is asked once",
			item: Item{LocationName: "Akumal Bay", Booking: &dbgen.Booking{Type: "activity",
				DetailsJson: []byte(`{"location":"akumal  bay"}`)}},
			want: []Query{place("Akumal Bay")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Candidates(tt.item); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Candidates = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestAirportCode(t *testing.T) {
	tests := map[string]string{
		"YYG":                   "YYG",
		"MEX Ciudad de Mexico":  "MEX",
		"Charlottetown YYG":     "YYG",
		"Toronto (YYZ)":         "YYZ",
		"TORONTO PEARSON (YYZ)": "YYZ",
		"CUN - Cancun Intl":     "CUN",
		"Toronto Pearson":       "Toronto Pearson",
		"SAN JOSE SJO":          "SAN JOSE SJO",
		"LOS ANGELES":           "LOS ANGELES",
		"NEW YORK":              "NEW YORK",
		"ABU DHABI":             "ABU DHABI",
		"(YYZ) to (MEX)":        "(YYZ) to (MEX)",
		"  LHR ":                "LHR",
	}
	for in, want := range tests {
		if got := airportCode(in); got != want {
			t.Errorf("airportCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocalityOf(t *testing.T) {
	tests := map[string]string{
		"Campos Elíseos Nº 204, Mexico City, MX 11000":         "Mexico City, MX",
		"Carretera 307 Km 282, 77710 Playa del Carmen, México": "Playa del Carmen, México",
		"221B Baker St, London, UK":                            "London, UK",
		"45 Boulevard Raspail":                                 "",
		"Hotel Row, Lisbon":                                    "",
		"Av. Reforma 500, Mexico":                              "",
		"Hotel Row, Lisbon, Portugal,":                         "Lisbon, Portugal",
		"":                                                     "",
		"12 High St, 90210":                                    "",
	}
	for in, want := range tests {
		if got := localityOf(in); got != want {
			t.Errorf("localityOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCacheKey(t *testing.T) {
	if got := cacheKey(place("  Kyoto   Station ")); got != "kyoto station" {
		t.Errorf("place key = %q", got)
	}
	if got := cacheKey(airport("LHR")); got != "airport:lhr airport" {
		t.Errorf("airport key = %q, want one a place query cannot share", got)
	}
}

func TestNeedsLookup(t *testing.T) {
	named := pgtype.Text{String: "Akumal Bay", Valid: true}
	booked := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	point := "0101000020E6100000"
	tests := []struct {
		name string
		item dbgen.ItineraryItem
		want bool
	}{
		{"a title alone", dbgen.ItineraryItem{}, false},
		{"a blank name", dbgen.ItineraryItem{LocationName: pgtype.Text{String: "  ", Valid: true}}, false},
		{"a named place", dbgen.ItineraryItem{LocationName: named}, true},
		{"a booking's item", dbgen.ItineraryItem{BookingID: booked}, true},
		{"already placed", dbgen.ItineraryItem{LocationName: named, Location: &point}, false},
		{"already tried", dbgen.ItineraryItem{BookingID: booked,
			LocationCheckedAt: pgtype.Timestamptz{Valid: true}}, false},
	}
	for _, tt := range tests {
		if got := NeedsLookup(tt.item); got != tt.want {
			t.Errorf("%s: NeedsLookup = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func hotelBooking(details string) *dbgen.Booking {
	return &dbgen.Booking{Type: "hotel", DetailsJson: []byte(details)}
}
