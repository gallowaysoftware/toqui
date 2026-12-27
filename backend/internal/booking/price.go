package booking

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// wholeCurrencies have no smaller unit, so an amount of them in price_cents is
// whole.
var wholeCurrencies = map[string]bool{
	"JPY": true, "KRW": true, "VND": true, "CLP": true, "ISK": true, "PYG": true, "UGX": true, "XAF": true, "XOF": true, "XPF": true,
}

// UnitsOf is how many of what price_cents counts make one of a currency.
func UnitsOf(currency string) int64 {
	if wholeCurrencies[strings.ToUpper(strings.TrimSpace(currency))] {
		return 1
	}
	return 100
}

// amount is a price as the parser gave it, a number or a text.
type amount string

func (a *amount) UnmarshalJSON(raw []byte) error {
	*a = amount(strings.Trim(string(raw), `"`))
	return nil
}

// Told not to, a parser may still leave in what is between the thousands.
var thousands = regexp.MustCompile(`^\d{1,3}(,\d{3})+(\.\d+)?$`)

func (a amount) number() (float64, bool) {
	s := strings.TrimSpace(string(a))
	if thousands.MatchString(s) {
		s = strings.ReplaceAll(s, ",", "")
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil && n > 0 && n < 1e12
}

// priced sets PriceCents from the price in the mail's own words. The parser is
// not asked for cents: it made 1,200,000 yen of 12,000.
func (p *ParsedBooking) priced() {
	if n, ok := p.Price.number(); ok {
		p.PriceCents = int64(math.Round(n * float64(UnitsOf(p.Currency))))
	}
}

// pricesAll is false of a later mail's price that is of a seat, a bag or a
// refund and not of all that b books. A lower one is believed only of a mail
// that says it is the total and shows why it fell: other dates or guests, or
// the price there was. A receipt for a bag has a total too.
func (p *ParsedBooking) pricesAll(b dbgen.Booking) bool {
	if p.MailKind != mailNotice && p.MailKind != mailCancellation {
		return true
	}
	if p.PriceIs == pricePart {
		return false
	}
	if !b.PriceCents.Valid {
		return true
	}
	if p.Currency != b.Currency.String {
		return false
	}
	return p.PriceCents >= b.PriceCents.Int64 ||
		p.MailKind == mailNotice && p.PriceIs == priceTotal && (p.changesStay(b) || namesPrice(p.text, b.PriceCents.Int64, b.Currency.String))
}

const (
	priceTotal = "total"
	pricePart  = "part"
)

// changesStay reports whether p gives other days or another number of guests.
func (p *ParsedBooking) changesStay(b dbgen.Booking) bool {
	if p.NumGuests > 0 && b.NumGuests.Valid && p.NumGuests != b.NumGuests.Int32 {
		return true
	}
	other := func(text, zone string, was pgtype.Timestamptz) bool {
		at, ok := parseBookingTime(text, zone)
		if !ok || !was.Valid {
			return false
		}
		return at.Format(time.DateOnly) != was.Time.In(at.Location()).Format(time.DateOnly)
	}
	return other(p.StartTime, p.Timezone, b.StartTime) || other(p.EndTime, endTimezone(p), b.EndTime)
}

var figure = regexp.MustCompile(`\d[\d.,'’\x{a0}\x{202f} ]*`)

// namesPrice reports whether text has an amount, however it is written.
func namesPrice(text string, cents int64, currency string) bool {
	want := []string{strconv.FormatInt(cents, 10)}
	if u := UnitsOf(currency); u > 1 && cents%u == 0 {
		want = append(want, strconv.FormatInt(cents/u, 10))
	}
	for _, f := range figure.FindAllString(text, -1) {
		if digits := notDigits.ReplaceAllString(f, ""); slices.Contains(want, digits) {
			return true
		}
	}
	return false
}

var notDigits = regexp.MustCompile(`\D`)
