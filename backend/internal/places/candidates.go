package places

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// Item is an itinerary item with no position yet, and what is known about
// where it is.
type Item struct {
	ID           uuid.UUID
	Title        string
	LocationName string
	// Part is which part of its booking the item stands for.
	Part int
	// Booking is the booking the item was made from, or nil.
	Booking *dbgen.Booking
}

// NeedsLookup reports whether a lookup could place the item and has not been
// tried. The store's query for a trip's unplaced items applies the same rule.
func NeedsLookup(item dbgen.ItineraryItem) bool {
	if item.Location != nil || item.LocationCheckedAt.Valid {
		return false
	}
	return item.BookingID.Valid || strings.TrimSpace(item.LocationName.String) != ""
}

// Candidates returns the queries worth trying for an item, best first. An
// item that only has a title gets none: "Dinner near the hotel" names no
// place, and a wrong dot on the map is worse than a missing one.
func Candidates(item Item) []Query {
	var out []Query
	seen := map[string]bool{}
	add := func(text string, kind Kind) {
		q := Query{Text: strings.Join(strings.Fields(text), " "), Kind: kind}
		key := cacheKey(q)
		if q.Text == "" || len(q.Text) > maxQueryLength || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, q)
	}

	add(item.LocationName, KindPlace)
	b := item.Booking
	if b == nil {
		return out
	}
	if b.Type == "flight" {
		if airport := departureAirport(item, *b); airport != "" {
			add(airportCode(airport), KindAirport)
		}
		return out
	}

	if trips := booking.TransferTrips(*b); item.Part < len(trips) {
		add(trips[item.Part].PickupLocation, KindPlace)
		return out
	}

	details := map[string]any{}
	_ = json.Unmarshal(b.DetailsJson, &details)
	text := func(key string) string {
		s, _ := details[key].(string)
		return strings.TrimSpace(s)
	}

	address := strings.TrimSpace(b.Address.String)
	if address == "" {
		address = text("address")
	}
	add(address, KindPlace)
	if b.Type == "hotel" {
		// Booking emails write addresses in ways a lookup often cannot read
		// ("Nº 204", "MX 11000"); the hotel's name with its town can be. A
		// name alone is not tried: the first "Holiday Inn" anywhere is a
		// wrong dot.
		if name, town := text("hotel_name"), localityOf(address); name != "" && town != "" {
			add(name+", "+town, KindPlace)
		}
		return out
	}
	for _, key := range []string{"location", "pickup_location", "departure_station", "departure_port"} {
		add(text(key), KindPlace)
	}
	return out
}

// departureAirport is where the item's flight leaves from. A booking with a
// return has one item for each journey, and the later ones carry the title
// JourneyTitle gave them.
func departureAirport(item Item, b dbgen.Booking) string {
	legs := booking.FlightLegs(b)
	for _, journey := range booking.FlightJourneys(legs) {
		if booking.IsJourneyTitle(item.Title, journey) {
			return journey[0].DepartureAirport
		}
	}
	if len(legs) > 0 && strings.TrimSpace(legs[0].DepartureAirport) != "" {
		return legs[0].DepartureAirport
	}
	var d struct {
		DepartureAirport string `json:"departure_airport"`
	}
	_ = json.Unmarshal(b.DetailsJson, &d)
	if strings.TrimSpace(d.DepartureAirport) != "" {
		return d.DepartureAirport
	}
	return b.DepartureLocation.String
}

var (
	bracketedCode = regexp.MustCompile(`\(([A-Z]{3})\)`)
	capitalWord   = regexp.MustCompile(`^[A-Z]{2,}$`)
)

// airportCode reduces "MEX Ciudad de Mexico" and "Toronto (YYZ)" to the
// code. Anything it cannot be sure of is kept whole: in "LOS ANGELES" or
// "SAN JOSE SJO" a three-letter word in capitals is not evidence of a code.
func airportCode(airport string) string {
	airport = strings.TrimSpace(airport)
	if m := bracketedCode.FindAllStringSubmatch(airport, -1); len(m) == 1 {
		return m[0][1]
	}
	words := strings.FieldsFunc(airport, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	code, capitals := "", 0
	for _, w := range words {
		if capitalWord.MatchString(w) {
			capitals++
			if len(w) == 3 {
				code = w
			}
		}
	}
	if capitals == 1 && code != "" {
		return code
	}
	return airport
}

// localityOf is an address without its street and its numbers: "Av. Masaryk
// 390, Polanco, 11560 Ciudad de México, Mexico" gives "Polanco, Ciudad de
// México, Mexico". Empty unless two parts are left: one could be only a
// country, and a hotel's name with a country finds the wrong hotel.
func localityOf(address string) string {
	parts := strings.Split(address, ",")
	var kept []string
	for _, part := range parts[1:] {
		var words []string
		for _, w := range strings.Fields(part) {
			if !strings.ContainsAny(w, "0123456789") {
				words = append(words, w)
			}
		}
		if len(words) > 0 {
			kept = append(kept, strings.Join(words, " "))
		}
	}
	if len(kept) < 2 {
		return ""
	}
	return strings.Join(kept, ", ")
}

// Longer than any real place name or address; also keeps a key well inside
// what the place_lookups index can hold.
const maxQueryLength = 300

// cacheKey is a query as stored in place_lookups. The kind is part of it:
// an airport query takes only airports from the answer.
func cacheKey(q Query) string {
	key := strings.ToLower(q.phrase())
	if q.Kind == KindAirport {
		return "airport:" + key
	}
	return key
}
