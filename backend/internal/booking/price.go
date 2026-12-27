package booking

import (
	"math"
	"regexp"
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

// inThousandths have three digits after the dot: "KWD 12.500" is twelve and a
// half.
var inThousandths = map[string]bool{"BHD": true, "IQD": true, "JOD": true, "KWD": true, "LYD": true, "OMR": true, "TND": true}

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

// pricedAsIn puts right the prices of a mail's bookings by what the mail itself
// says: thousands taken for a decimal, "2.814.400" for 2814.4, and the prices of
// several rides added up as that of the first.
func (p *ParsedBooking) pricedAsIn(text string) {
	rest, allPriced := int64(0), true
	for i := -1; i < len(p.AlsoBooked); i++ {
		b := p
		if i >= 0 {
			b = &p.AlsoBooked[i]
		}
		if n, ok := b.Price.number(); ok && !inThousandths[strings.ToUpper(strings.TrimSpace(b.Currency))] && !namesPrice(text, b.PriceCents, b.Currency) {
			if whole := int64(math.Round(n * 1000 * float64(UnitsOf(b.Currency)))); namesMoney(text, whole, b.Currency) {
				b.PriceCents = whole
			}
		}
		if i >= 0 {
			allPriced = allPriced && b.PriceCents > 0 && strings.EqualFold(b.Currency, p.Currency)
			rest += b.PriceCents
		}
	}
	if allPriced && rest > 0 && rest < p.PriceCents && !namesPrice(text, p.PriceCents, p.Currency) && namesPrice(text, p.PriceCents-rest, p.Currency) {
		p.PriceCents -= rest
	}
}

// pricesAll is false of a later mail's price that is of a seat, a bag or a
// refund and not of all that b books. A lower one in a notice is believed only
// if it is said to be the total and the mail shows why it fell: other dates, or
// the price there was. A receipt for a bag has a total too.
func (p *ParsedBooking) pricesAll(b dbgen.Booking) bool {
	if p.PriceIs == pricePart && (b.PriceCents.Valid || p.MailKind != mailItinerary) {
		return false
	}
	if p.MailKind != mailNotice && p.MailKind != mailCancellation || !b.PriceCents.Valid {
		return true
	}
	if p.Currency != b.Currency.String {
		return false
	}
	return p.PriceCents >= b.PriceCents.Int64 ||
		p.MailKind == mailNotice && p.PriceIs == priceTotal && (p.otherDates(b) || namesPrice(p.text, b.PriceCents.Int64, b.Currency.String))
}

const (
	priceTotal = "total"
	pricePart  = "part"
)

// otherDates compares dates as they are written, each on its own clock: two
// mails about one stay may be read in neighboring zones.
func (p *ParsedBooking) otherDates(b dbgen.Booking) bool {
	loc, ok := LoadZone(b.Timezone.String)
	if !ok {
		return false
	}
	other := func(text string, was pgtype.Timestamptz) bool {
		if len(text) < len(time.DateOnly) || !was.Valid {
			return false
		}
		if at, err := parseInstant(text); err == nil {
			text = at.In(loc).Format(time.DateOnly)
		}
		_, err := time.Parse(time.DateOnly, text[:len(time.DateOnly)])
		return err == nil && text[:len(time.DateOnly)] != was.Time.In(loc).Format(time.DateOnly)
	}
	// A journey can end on another date there than it is where it starts.
	return other(p.StartTime, b.StartTime) || b.Type != "flight" && !rides[b.Type] && other(p.EndTime, b.EndTime)
}

var (
	money = regexp.MustCompile(`((?:\b[A-Z]{3}|Fr\.|Rp\.?|[€£$¥₩₫₹₺₱฿])[\s\x{a0}\x{202f}]?)?(\d{1,3}(?:[ .,'’\x{a0}\x{202f}]\d{3}\b)+|\d+)([.,]\d{2}\b)?([\s\x{a0}\x{202f}]?(?:[A-Z]{3}\b|VNĐ|Ft\b|[€£$¥₩₫đ円원]))?`)

	notDigits = regexp.MustCompile(`\D`)
)

// namesPrice reports whether text has an amount, however it is written. One
// with no hundredths, thousands or currency is a flight or a room.
func namesPrice(text string, cents int64, currency string) bool {
	return hasAmount(text, cents, currency, false)
}

// namesMoney is namesPrice of an amount with a currency on it: "45,500 points"
// is none.
func namesMoney(text string, cents int64, currency string) bool {
	return hasAmount(text, cents, currency, true)
}

func hasAmount(text string, cents int64, currency string, marked bool) bool {
	units := UnitsOf(currency)
	for _, m := range money.FindAllStringSubmatch(text, -1) {
		if m[1]+m[3]+m[4] == "" && !strings.ContainsAny(m[2], ".,'’") || marked && m[1]+m[4] == "" {
			continue
		}
		whole := []string{m[2]}
		if _, after, found := strings.Cut(m[2], " "); found {
			whole = append(whole, after) // "Room 12 450.00"
		}
		for _, w := range whole {
			n, err := strconv.ParseInt(notDigits.ReplaceAllString(w, ""), 10, 64)
			if err != nil {
				continue
			}
			n *= units
			if m[3] != "" && units > 1 {
				part, _ := strconv.ParseInt(m[3][1:], 10, 64)
				n += part
			}
			if n == cents {
				return true
			}
		}
	}
	return false
}
