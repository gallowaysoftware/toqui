package clock

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestParse_ReadsOnlyWhatStringWrites(t *testing.T) {
	for _, text := range []string{"00:00", "09:05", "15:00", "23:59"} {
		at, ok := Parse(text)
		if !ok || at.String() != text {
			t.Errorf("Parse(%q) = %q, %v", text, at, ok)
		}
	}
	for _, text := range []string{"", "9:05", "24:00", "15:60", "15:00:00", " 15:00", "3pm", "15:00\n"} {
		if at, ok := Parse(text); ok || at.Valid() {
			t.Errorf("Parse(%q) = %q, want it refused", text, at)
		}
	}
}

func TestOf_WrapsRoundTheClock(t *testing.T) {
	for minute, want := range map[int]string{0: "00:00", 1440: "00:00", 1500: "01:00", -30: "23:30"} {
		if got := Of(minute).String(); got != want {
			t.Errorf("Of(%d) = %q, want %q", minute, got, want)
		}
	}
}

func TestTime_StoresAndPrintsNoTimeAsNull(t *testing.T) {
	var at Time
	if v, _ := at.TimeValue(); v.Valid || at.String() != "" {
		t.Errorf("no time is stored as %+v and written %q", v, at)
	}
	if raw, _ := json.Marshal(map[string]Time{"none": {}, "tea": Of(15 * 60)}); string(raw) != `{"none":null,"tea":"15:00"}` {
		t.Errorf("JSON = %s", raw)
	}
	if err := at.ScanTime(pgtype.Time{Microseconds: (15*time.Hour + 30*time.Minute).Microseconds(), Valid: true}); err != nil || at.String() != "15:30" {
		t.Errorf("scanned %q, %v", at, err)
	}
	if err := at.ScanTime(pgtype.Time{}); err != nil || at.Valid() {
		t.Errorf("scanning NULL left %q", at)
	}
}
