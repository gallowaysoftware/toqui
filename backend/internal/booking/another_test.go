package booking

import "testing"

func TestNamesAlike(t *testing.T) {
	for _, tc := range []struct {
		a, b        string
		same, known bool
	}{
		{"Hôtel des Grandes Écoles", "hotel des grandes ecoles", true, true},
		{"Canoe", "Canoe Restaurant & Bar", true, true},
		{"Trattoria Mario", "Trattoria Sostanza", false, true},
		{"The Grand Hotel Paris", "Grand Hotel Lyon", false, true},
		{"", "Canoe", false, false},
	} {
		if same, known := namesAlike(tc.a, tc.b); same != tc.same || known != tc.known {
			t.Errorf("%q and %q: %v, %v", tc.a, tc.b, same, known)
		}
	}
}

func TestLastNumbers(t *testing.T) {
	for in, want := range map[string]string{"IR 27 2465": "2465", "FR 9639": "9639", "IR 2325 / EC 321": "2325 321", "TGV INOUI": "", "007": "7"} {
		got := ""
		for i, n := range lastNumbers(in) {
			if i > 0 {
				got += " "
			}
			got += n
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
