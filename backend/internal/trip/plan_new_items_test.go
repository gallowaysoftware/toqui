package trip

import "testing"

// Storing the day in the clock's order puts a timed item in its place as well,
// but by trading places with others, which then stand elsewhere.
func TestSeat_ATimedItemMovesNothingElse(t *testing.T) {
	f := planOf(t, 0, "1: Tea Walk Dinner New").timed(map[string]string{"Tea": "15:00", "Dinner": "19:00", "New": "09:00"})
	f.draft.seat(f.id("New"))
	edit, _ := finished(f.draft)
	if got, want := layout(t, edit.Plan), "1: New Tea Walk Dinner"; got != want {
		t.Errorf("plan = %q, want %q", got, want)
	}
}
