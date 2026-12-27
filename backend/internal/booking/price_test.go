package booking

import (
	"encoding/json"
	"testing"
)

func TestParsedBooking_Priced(t *testing.T) {
	for _, tc := range []struct {
		answer string
		want   int64
	}{
		{`{"price":45.50,"currency":"EUR"}`, 4550},
		{`{"price":12000,"currency":"JPY"}`, 12000},
		{`{"price":"12,000","currency":"jpy"}`, 12000},
		{`{"price":"1,234.50","currency":"USD"}`, 123450},
		{`{"price":19.99,"currency":""}`, 1999},
		{`{"price":0,"currency":"EUR"}`, 0},
		{`{"price":null}`, 0},
		{`{"price":"free"}`, 0},
		{`{"price":-5,"currency":"EUR"}`, 0},
		{`{"price":{"total":5}}`, 0},
		{`{"price_cents":4550,"currency":"EUR"}`, 4550},
	} {
		var p ParsedBooking
		if err := json.Unmarshal([]byte(tc.answer), &p); err != nil {
			t.Errorf("%s: %v", tc.answer, err)
			continue
		}
		if p.priced(); p.PriceCents != tc.want {
			t.Errorf("%s: %d, want %d", tc.answer, p.PriceCents, tc.want)
		}
	}
}
