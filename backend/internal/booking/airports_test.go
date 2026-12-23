package booking

import "testing"

func TestSameAirport(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"YOW", "YOW", true},
		{"yow", " YOW ", true},
		{"Ottawa (YOW)", "YOW", true},
		{"ottawa (yow)", "Ottawa (yow)", true},
		{"(YYZ) Toronto Pearson", "Toronto (YYZ)", true},
		{"YOW - Ottawa", "yow", true},
		{"Ottawa – YOW", "YOW", true},
		{"Ottawa — YOW", "YOW - Ottawa Macdonald-Cartier", true},
		{"YOW – Ottawa", "YOW — Ottawa", true},
		{"YOW – Ottawa", "YOW", true},
		{"Toronto Pearson", "toronto pearson", true},
		{"San José", "SAN JOSÉ", true},

		{"YOW", "YYZ", false},
		{"Ottawa (YOW)", "Ottawa (YND)", false},
		{"San Jose (SJC)", "San Jose (SJO)", false},
		{"Ottawa (YOW)", "Ottawa", false},
		{"", "", false},
		{"  ", "", false},

		{"Orlando, USA", "Miami, USA", false},
		{"Toronto, CAN", "Vancouver, CAN", false},
		{"Cancun, MEX", "Mexico City, MEX", false},
		{"Mexico City, MEX", "MEX", false},
		{"KLM Amsterdam", "KLM Paris", false},
		{"KLM Amsterdam", "KLM", false},
		{"SAN JOSE SJO", "SJO", false},
		{"San Diego SAN", "SAN", false},
		{"Portland PDX", "Portland PWM", false},
		{"Toronto ON YYZ", "YYZ", false},

		{"ottawa (yow)", "YOW - Ottawa", false},
		{"Ottawa (YOW)", "ottawa (yow)", false},
		{"Sydney (Int)", "Melbourne (Int)", false},
		{"Lima (new)", "Quito (new)", false},
		// Not caught: three capitals in brackets or beside a dash that are a
		// country, not an airport.
		{"Toronto (CAN)", "Vancouver (CAN)", true},
		{"USA - Orlando", "USA - Miami", true},
		{"JFK - New York (NYC)", "NYC", true},

		{"New York (JFK/LGA)", "JFK", false},
		{"Toronto (YYZ) to Cancun (CUN)", "YYZ", false},
		{"Toronto (YYZ) to Cancun (CUN)", "CUN", false},
		{"YOW - YYZ", "YOW", false},
		{"YOW - YYZ", "YYZ", false},
		{"YOW-Ottawa", "YOW", false},
		{"YOW- Ottawa", "YOW", false},
		{"YOW -Ottawa", "YOW", false},
		{"Ottawa-YOW", "YOW", false},
		{"Ottawa- YOW", "YOW", false},
		{"Ottawa -YOW", "YOW", false},
		{"Las - Vegas", "Las - Palmas", false},
		{"Tampa - Bay", "Green - Bay", false},
		{"AYOW - Ottawa", "YOW", false},
		{"SAN-ANTONIO", "SAN", false},
		{"the - end", "THE", false},
		{"YOWL - Ottawa", "YOW", false},
		{"Ottawa - AYOW", "YOW", false},
		{"Ottawa - YOWL", "YOW", false},
		{"YOW -", "YOW", false},
		{"- YOW", "YOW", false},
		{"Ottawa (YOWL)", "YOW", false},
		{"Ottawa (YO)", "Ottawa (YOW)", false},
	}
	for _, tt := range tests {
		if got := sameAirport(tt.a, tt.b); got != tt.want {
			t.Errorf("sameAirport(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := sameAirport(tt.b, tt.a); got != tt.want {
			t.Errorf("sameAirport(%q, %q) = %v, want %v", tt.b, tt.a, got, tt.want)
		}
	}
}
