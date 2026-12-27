package booking

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestPricesAll(t *testing.T) {
	at := func(day, hour int) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: time.Date(2027, 5, day, hour, 0, 0, 0, time.UTC), Valid: true}
	}
	stay := dbgen.Booking{Type: "hotel", Timezone: pgtype.Text{String: "Europe/Zurich", Valid: true}, StartTime: at(26, 13), EndTime: at(30, 10), PriceCents: pgtype.Int8{Int64: 113445, Valid: true},
		Currency: pgtype.Text{String: "CHF", Valid: true}, NumGuests: pgtype.Int4{Int32: 2, Valid: true}}
	whole := stay
	whole.PriceCents.Int64 = 113400
	free := stay
	free.PriceCents.Valid = false
	mail := func(kind, is string, cents int64, end, text string) ParsedBooking {
		return ParsedBooking{MailKind: kind, PriceIs: is, PriceCents: cents, Currency: "CHF", Timezone: "Europe/Zurich",
			StartTime: "2027-05-26T15:00", EndTime: end, NumGuests: 2, text: text}
	}
	const same, shorter = "2027-05-30T12:00", "2027-05-29T12:00"
	guest := mail(mailNotice, priceTotal, 90000, same, "")
	guest.NumGuests = 1
	euros := mail(mailNotice, priceTotal, 75630, shorter, "")
	euros.Currency = "EUR"
	for name, tc := range map[string]struct {
		mail ParsedBooking
		on   dbgen.Booking
		want bool
	}{
		"a night fewer":                   {mail(mailNotice, priceTotal, 75630, shorter, ""), stay, true},
		"one guest's bag":                 {guest, stay, false},
		"names the price there was":       {mail(mailNotice, priceTotal, 75630, "", "Neues Total: CHF 756.30 (bisher CHF 1'134.45)"), stay, true},
		"a bag's receipt with a total":    {mail(mailNotice, priceTotal, 3500, same, "Total CHF 35.00"), stay, false},
		"a refund":                        {mail(mailNotice, pricePart, 37815, shorter, "1'134.45"), stay, false},
		"a dear upgrade":                  {mail(mailNotice, pricePart, 200000, same, ""), stay, false},
		"a deposit where no price is":     {mail(mailNotice, pricePart, 20000, same, ""), free, false},
		"a price where there is none":     {mail(mailNotice, "", 20000, same, ""), free, true},
		"a higher one, not said of what":  {mail(mailNotice, "", 200000, same, ""), stay, true},
		"a lower one, not said of what":   {mail(mailNotice, "", 75630, shorter, ""), stay, false},
		"in another currency":             {euros, stay, false},
		"what a cancellation costs":       {mail(mailCancellation, priceTotal, 10000, shorter, ""), stay, false},
		"a new confirmation":              {mail(mailItinerary, "", 75630, same, ""), stay, true},
		"a new confirmation of a deposit": {mail(mailItinerary, pricePart, 1000, same, ""), stay, false},
		"an upgrade on a new e-ticket":    {mail(mailItinerary, pricePart, 200000, same, ""), stay, false},
		"a first price, of a deposit":     {mail(mailItinerary, pricePart, 1000, same, ""), free, true},
		"a flight number like the price":  {mail(mailNotice, priceTotal, 3500, same, "Flight AC 1134, seat 27F"), whole, false},
	} {
		if got := tc.mail.pricesAll(tc.on); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestOtherDates(t *testing.T) {
	stay := dbgen.Booking{Type: "hotel", Timezone: pgtype.Text{String: "America/Cancun", Valid: true},
		StartTime: pgtype.Timestamptz{Time: time.Date(2027, 3, 13, 5, 0, 0, 0, time.UTC), Valid: true},
		EndTime:   pgtype.Timestamptz{Time: time.Date(2027, 3, 20, 5, 0, 0, 0, time.UTC), Valid: true}}
	for end, want := range map[string]bool{"2027-03-20": false, "2027-03-19T12:00": true, "": false, "soon, I think": false, "2027-03-21T03:00:00Z": false} {
		stay.Type = "car_rental"
		p := ParsedBooking{StartTime: "2027-03-13", EndTime: end, Timezone: "America/Mexico_City"}
		if got := p.otherDates(stay); got != want {
			t.Errorf("ending %q: %v", end, got)
		}
	}
}

func TestNamesPrice(t *testing.T) {
	for text, want := range map[string]bool{
		"statt 1.134,45 €": true, "was 1134.45": true, "1 134,45": true, "1,134.45.": true, "11134.45": false, "no figures": false,
		"Old / new: 1134.45 756.30": true, "26.05.2027 1'134.45": true, "Room 12 1134.45": true, "1134.45 2 nights": true, "AC 1134": false, "FLIGHT 1134": false,
	} {
		if got := namesPrice(text, 113445, "CHF"); got != want {
			t.Errorf("namesPrice(%q) = %v", text, got)
		}
	}
	for text, want := range map[string]bool{"statt 450\u00a0€ jetzt 315\u00a0€": true, "Room 12 450.00": true, "ROOM 450": false, "FLIGHT 450": false} {
		if got := namesPrice(text, 45000, "EUR"); got != want {
			t.Errorf("namesPrice(%q) = %v", text, got)
		}
	}
	if !namesPrice("was 12,000, now 9,000", 12000, "JPY") || !namesPrice("was ¥12,000", 12000, "JPY") || !namesPrice("was $450", 45000, "USD") || namesPrice("was ¥120", 12000, "JPY") {
		t.Error("whole amounts are misread")
	}
}
