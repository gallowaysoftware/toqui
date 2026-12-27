package booking

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestCompareNames(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want likeness
	}{
		{"Hôtel des Grandes Écoles", "hotel des grandes ecoles", alikeNames},
		{"Canoe", "Canoe Restaurant & Bar", alikeNames},
		{"Lutetia Paris", "Hotel Lutetia", alikeNames},
		{"Le Petit Cler", "Petit Cler Paris", alikeNames},
		{"Trattoria Mario", "Trattoria Sostanza", partly},
		{"Cathédrale", "Hotel Lutetia", unlike},
		{"", "Canoe", unknownName},
		{"Your stay", "Hotel Lutetia", unknownName},
	} {
		if got := compareNames(tc.a, tc.b); got != tc.want {
			t.Errorf("%q and %q: %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestLists(t *testing.T) {
	for _, tc := range []struct {
		all, some string
		want      bool
	}{
		{"IR 27 2465", "2465", true},
		{"IR 2325 / EC 321", "EC 321", true},
		{"EC 321", "IR 2325 / EC 321", false},
		{"FR 9639 Frecciarossa 1000", "FR 9651 Frecciarossa 1000", false},
		{"FR 9639 Frecciarossa 1000", "FR 9639", true},
		{"007", "7", true},
	} {
		numbers := func(s string) [][]string { return rideNumbers(json.RawMessage(fmt.Sprintf(`{"train_number":%q}`, s))) }
		if got := lists(numbers(tc.all), numbers(tc.some)); got != tc.want {
			t.Errorf("%q lists %q: %v", tc.all, tc.some, got)
		}
	}
}
