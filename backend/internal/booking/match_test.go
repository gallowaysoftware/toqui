package booking

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestMatchItems(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2027, 3, day, 15, 0, 0, 0, time.UTC) }
	leg := func(from, to string, day int) string {
		return fmt.Sprintf(`{"departure_airport":%q,"arrival_airport":%q,"departure_time":"2027-03-%02dT15:00:00Z","arrival_time":"2027-03-%02dT17:00:00Z"}`, from, to, day, day)
	}
	flight := func(day int, legs string) dbgen.Booking {
		return dbgen.Booking{Type: "flight", Title: "Beach flights", DetailsJson: []byte(`{"legs":[` + legs + `]}`),
			StartTime: pgtype.Timestamptz{Time: at(day), Valid: true}}
	}
	round := flight(13, leg("YOW", "CUN", 13)+","+leg("CUN", "YOW", 20))
	twice := flight(13, leg("YOW", "CUN", 13)+","+leg("CUN", "YOW", 15)+","+leg("YOW", "CUN", 17)+","+leg("CUN", "YOW", 20))
	const none = -1
	item := func(title string, part, day int) dbgen.ItineraryItem {
		i := dbgen.ItineraryItem{ID: uuid.New(), Title: pgtype.Text{String: title, Valid: true}}
		if part != none {
			i.BookingPart = pgtype.Int2{Int16: int16(part), Valid: true}
		}
		if day != 0 {
			i.StartTime = pgtype.Timestamptz{Time: at(day), Valid: true}
		}
		return i
	}
	later := func(i dbgen.ItineraryItem, hours int) dbgen.ItineraryItem {
		i.StartTime.Time = i.StartTime.Time.Add(time.Duration(hours) * time.Hour)
		return i
	}
	inHawaii := round
	inHawaii.Timezone = pgtype.Text{String: "Pacific/Honolulu", Valid: true}
	for _, tc := range []struct {
		name   string
		b      dbgen.Booking
		had    int
		items  []dbgen.ItineraryItem
		want   map[int]int // part to index of its item
		unsure bool
	}{
		{"by their parts where all have one, whatever else they say", round, 2,
			[]dbgen.ItineraryItem{item("Flight YOW → CUN", 1, 13), item("Flight CUN → YOW", 0, 20)}, map[int]int{0: 1, 1: 0}, false},
		{"one that has its part, the other deleted", round, 2, []dbgen.ItineraryItem{item("Beach flights", 0, 13)}, map[int]int{0: 0}, false},
		{"a route before a start", round, 2, []dbgen.ItineraryItem{item("Flight CUN → YOW (MA 2)", none, 13), item("x", none, 20)}, map[int]int{0: 1, 1: 0}, false},
		{"a route with a code in brackets and no numbers", round, 1, []dbgen.ItineraryItem{item("Flight Cancun (CUN) → Ottawa (YOW)", none, 0)}, map[int]int{1: 0}, false},
		{"a route by its cities", flight(13, leg("Ottawa (YOW)", "Cancun (CUN)", 13)+","+leg("Cancun (CUN)", "Ottawa (YOW)", 20)), 1, []dbgen.ItineraryItem{item("Flight Cancun → Ottawa (MA 2)", none, 13)}, map[int]int{1: 0}, false},
		{"a start", round, 2, []dbgen.ItineraryItem{item("Home", none, 20)}, map[int]int{1: 0}, false},
		// The way home was given part 0 when the booking had nothing else.
		{"a route over a part", round, 1, []dbgen.ItineraryItem{item("Flight CUN → YOW", 0, 20), item("Old name", none, 11)}, map[int]int{0: 1, 1: 0}, false},
		{"a part over a title", round, 2, []dbgen.ItineraryItem{item("Old name", 0, 11), item("Another", none, 12)}, map[int]int{0: 0, 1: 1}, false},
		{"a title no later journey is given", round, 2, []dbgen.ItineraryItem{item("Old name", none, 11), item("Flight Cancun → Ottawa", none, 19)}, map[int]int{0: 0, 1: 1}, false},
		{"the date, where a route is flown twice", twice, 4, []dbgen.ItineraryItem{item("Flight CUN → YOW", none, 0), item("Flight CUN → YOW", none, 20)}, map[int]int{1: 0, 3: 1}, false},
		{"the date, whatever the hour", round, 2, []dbgen.ItineraryItem{later(item("a", none, 20), 3), later(item("b", none, 13), 3)}, map[int]int{0: 1, 1: 0}, false},
		{"the date in the booking's zone", inHawaii, 2, []dbgen.ItineraryItem{later(item("a", none, 20), 15), later(item("b", none, 13), 15)}, map[int]int{0: 1, 1: 0}, false},
		{"none, where all of it is alike", round, 1, []dbgen.ItineraryItem{item("a", none, 11), item("b", none, 11)}, map[int]int{}, true},
		{"none for one of two, where one part is left for them", round, 2,
			[]dbgen.ItineraryItem{item("Flight YOW → CUN", none, 13), item("a", none, 11), item("Flight MEX → YOW", none, 12)}, map[int]int{0: 0}, true},
		{"none on its date, if it leaves from elsewhere", round, 2, []dbgen.ItineraryItem{later(item("Flight MEX → YOW", none, 20), 2)}, map[int]int{}, false},
		{"none for one that leaves from elsewhere", round, 1, []dbgen.ItineraryItem{item("Flight MEX → CUN", none, 11)}, map[int]int{}, false},
		{"the one part it had, not the one it gained", flight(13, leg("YOW", "CUN", 13)+","+leg("YYZ", "MIA", 20)), 1,
			[]dbgen.ItineraryItem{item("Flight Ottawa → Cancún", none, 11)}, map[int]int{0: 0}, false},
		{"any part, where the booking is new to the trip", flight(13, leg("YOW", "CUN", 13)), 0,
			[]dbgen.ItineraryItem{item("Flight YOW → Cancún", none, 11)}, map[int]int{0: 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matched, unsure := matchItems(dbgen.Trip{}, tc.b, planItems(dbgen.Trip{}, tc.b), tc.items, tc.had)
			got := map[int]int{}
			for part, id := range matched {
				for i := range tc.items {
					if tc.items[i].ID == id {
						got[part] = i
					}
				}
			}
			if !maps.Equal(got, tc.want) || unsure != tc.unsure {
				t.Errorf("matched %v, unsure %v; want %v, %v", got, unsure, tc.want, tc.unsure)
			}
		})
	}
}
