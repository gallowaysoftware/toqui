package booking

import (
	"math"
	"regexp"
	"strconv"
	"strings"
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
