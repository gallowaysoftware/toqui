package trip

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func mkTrip(startDate string, timezone string) dbgen.Trip {
	var t dbgen.Trip
	if startDate != "" {
		d, err := time.Parse("2006-01-02", startDate)
		if err != nil {
			panic(err)
		}
		t.StartDate = pgtype.Date{Time: d, Valid: true}
	}
	if timezone != "" {
		t.Timezone = pgtype.Text{String: timezone, Valid: true}
	}
	return t
}

func TestDayNumber(t *testing.T) {
	trip := mkTrip("2027-03-20", "")
	for _, c := range []struct {
		local time.Time
		want  int32
	}{
		{time.Date(2027, 3, 28, 14, 10, 0, 0, time.UTC), 9},
		{time.Date(2027, 3, 28, 23, 59, 0, 0, time.FixedZone("", -5*3600)), 9},
		{time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC), 1},
	} {
		if got := DayNumber(trip, c.local); got != c.want {
			t.Errorf("DayNumber(%v) = %d, want %d", c.local, got, c.want)
		}
	}
	if got := DayNumber(mkTrip("", ""), time.Date(2027, 3, 28, 0, 0, 0, 0, time.UTC)); got != 1 {
		t.Errorf("no trip start: day %d, want 1", got)
	}
}

func TestDatesFollowBookings(t *testing.T) {
	date := pgtype.Date{Time: time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), Valid: true}
	for name, tc := range map[string]struct {
		tr   dbgen.Trip
		want bool
	}{
		"no dates":                      {dbgen.Trip{Status: "planning"}, true},
		"dates from its bookings":       {dbgen.Trip{Status: "planning", StartDate: date, EndDate: date, DatesFromBookings: true}, true},
		"under way":                     {dbgen.Trip{Status: "active", StartDate: date, EndDate: date, DatesFromBookings: true}, true},
		"under way with no dates":       {dbgen.Trip{Status: "active"}, true},
		"dates from a person":           {dbgen.Trip{Status: "planning", StartDate: date, EndDate: date}, false},
		"a start date and nothing else": {dbgen.Trip{Status: "planning", StartDate: date}, false},
		"an end date and nothing else":  {dbgen.Trip{Status: "planning", EndDate: date}, false},
		"completed":                     {dbgen.Trip{Status: "completed", StartDate: date, EndDate: date, DatesFromBookings: true}, false},
		"completed with no dates":       {dbgen.Trip{Status: "completed"}, false},
		"archived":                      {dbgen.Trip{Status: "archived", StartDate: date, EndDate: date, DatesFromBookings: true}, false},
		"a status this code never set":  {dbgen.Trip{Status: "draft"}, false},
	} {
		if got := DatesFollowBookings(tc.tr); got != tc.want {
			t.Errorf("%s: DatesFollowBookings = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSameDate(t *testing.T) {
	day := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	if !sameDate(pgtype.Date{Time: day, Valid: true}, day.Add(23*time.Hour)) {
		t.Error("a date and a time on it: want the same date")
	}
	if sameDate(pgtype.Date{Time: day, Valid: true}, day.AddDate(0, 0, 1)) {
		t.Error("a date and the next day: want different dates")
	}
	if sameDate(pgtype.Date{}, time.Time{}) {
		t.Error("no date is not the same as any date")
	}
}

func TestDatesWithPlan(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for name, tc := range map[string]struct {
		tripStart         string
		first, last       string
		firstDay, lastDay int32
		start, end        string
		shift             int32
	}{
		"nothing planned, no dates yet":    {"", "2027-03-13", "2027-03-21", 0, 0, "2027-03-13", "2027-03-21", 0},
		"nothing planned, dates elsewhere": {"2026-03-13", "2027-03-13", "2027-03-21", 0, 0, "2027-03-13", "2027-03-21", 0},

		"no dates yet: the plan is counted from the first booking":    {"", "2027-03-13", "2027-03-21", 1, 3, "2027-03-13", "2027-03-21", 0},
		"no dates yet: the end reaches the last planned day":          {"", "2027-03-13", "2027-03-21", 1, 12, "2027-03-13", "2027-03-24", 0},
		"no dates yet: a last planned day 60 days out is reached":     {"", "2027-03-13", "2027-03-21", 1, 61, "2027-03-13", "2027-05-12", 0},
		"no dates yet: one 61 days out is not, and the bookings stay": {"", "2027-03-13", "2027-03-21", 1, 62, "2027-03-13", "2027-03-21", 0},

		"an earlier booking moves the start and the plan keeps its dates": {"2027-03-13", "2027-03-10", "2027-03-21", 1, 3, "2027-03-10", "2027-03-21", 3},
		"the start goes no later than the first planned day":              {"2027-03-10", "2027-03-14", "2027-03-20", 4, 6, "2027-03-13", "2027-03-20", -3},
		"one item on day 1 holds the start":                               {"2027-03-13", "2027-03-20", "2027-03-21", 1, 1, "2027-03-13", "2027-03-21", 0},
		"a plan past the last booking holds the end":                      {"2027-03-13", "2027-03-13", "2027-03-21", 2, 12, "2027-03-13", "2027-03-24", 0},
		"the plan's dates fit at 60 days exactly":                         {"2027-08-08", "2027-06-12", "2027-08-08", 1, 4, "2027-06-12", "2027-08-11", 57},

		"at 61 the plan gives way and is counted from the new start": {"2027-08-08", "2027-06-12", "2027-08-08", 1, 5, "2027-06-12", "2027-08-08", 0},
		"a plan dated a year off gives way":                          {"2026-03-13", "2027-03-13", "2027-03-21", 1, 3, "2027-03-13", "2027-03-21", 0},
		"giving way, the end still reaches the last planned day":     {"2027-09-01", "2027-06-12", "2027-06-15", 1, 10, "2027-06-12", "2027-06-21", 0},
		"giving way, a last planned day past 60 days leaves the end": {"2027-09-01", "2027-06-12", "2027-06-15", 1, 70, "2027-06-12", "2027-06-15", 0},
		"giving way before the trip as it was, as well as after it":  {"2027-01-01", "2027-06-12", "2027-06-15", 2, 3, "2027-06-12", "2027-06-15", 0},
		"a later start counts the plan's days down, its dates kept":  {"2027-06-01", "2027-06-12", "2027-06-15", 50, 61, "2027-06-12", "2027-07-31", -11},
	} {
		start, end, shift := datesWithPlan(mkTrip(tc.tripStart, ""), day(tc.first), day(tc.last), tc.firstDay, tc.lastDay)
		if got, want := start.Format(time.DateOnly)+" to "+end.Format(time.DateOnly), tc.start+" to "+tc.end; got != want || shift != tc.shift {
			t.Errorf("%s: %s shifting the plan %d, want %s shifting it %d", name, got, shift, want, tc.shift)
		}
	}
}

// Each layout is a plan as it is read, "Tour*=15:00" a booked item that starts
// then. The items of after are those of before by name.
func TestSameStart(t *testing.T) {
	nine := pgtype.Timestamptz{Time: time.Date(2027, 10, 18, 9, 0, 0, 0, time.UTC), Valid: true}
	a := dbgen.ItineraryItem{StartTime: nine, Timezone: *pgText("UTC")}
	b := dbgen.ItineraryItem{StartTime: nine, Timezone: *pgText("Asia/Tokyo")}
	if !sameStart(a, a) || sameStart(a, b) || sameStart(a, dbgen.ItineraryItem{}) {
		t.Error("a start is the same only at one instant in one zone")
	}
}

func TestArrange(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		planShift           int32
		want                string
	}{
		{"a new booked item goes after the last that starts no later", "3: Walk Lunch=12:00 Nap Dinner=19:00", "3: Tour*=15:00 Walk Lunch=12:00 Nap Dinner=19:00", 0,
			"3: Walk Lunch Tour Nap Dinner"},
		{"two new ones at one time go in the order they are read", "3: A*=09:00", "3: B*=10:00 C*=10:00 A*=09:00", 0, "3: A B C"},
		{"new ones with no time go first, in the order they are read", "3: Walk", "3: Stay* Pass* Walk", 0, "3: Stay Pass Walk"},
		{"a day nothing joins stays as it is read", "3: D=14:00 Tour* B=12:00 | 4: Walk", "3: D=14:00 Tour* B=12:00 | 4: New* Walk", 0, "3: D Tour B | 4: New Walk"},
		{"a booked item that joins from another day", "3: Walk Tour*=15:00 | 4: Lunch=12:00 Shop", "3: Walk | 4: Tour*=15:00 Lunch=12:00 Shop", 0, "3: Walk | 4: Lunch Tour Shop"},
		// The app shows the day it leaves as Lunch Walk Tour.
		{"what is left of a day stays as it was shown", "3: Tour*=15:00 Walk Lunch=12:00", "3: Walk Lunch=12:00", 0, "3: Lunch Walk"},
		{"another start moves only its item", "3: Tour*=09:00 Walk Nap Lunch=12:00", "3: Tour*=15:00 Walk Nap Lunch=12:00", 0, "3: Walk Nap Lunch Tour"},
		{"a day kept whole but for one start is moved from the order shown", "3: Late*=14:00 Nap* Early*=12:00", "3: Late*=15:00 Nap* Early*=12:00", 0, "3: Early Nap Late"},
		{"a start that leaves it between the same items moves nothing", "3: Lunch=12:00 Walk Tour*=15:00 Nap", "3: Lunch=12:00 Walk Tour*=16:00 Nap", 0, "3: Lunch Walk Tour Nap"},
		{"booked items that move to an empty day together keep their order", "3: Stay* Pass* Tour*=15:00", "4: Stay* Pass* Tour*=15:00", 0, "4: Stay Pass Tour"},
		{"a day that moves with the plan keeps its order", "3: Walk Tour* Shop", "5: Walk Tour* Shop", 2, "5: Walk Tour Shop"},
		{"a booked item that does not move with the plan", "1: Stay* | 3: Walk Shop", "1: Walk Shop Stay*", -2, "1: Stay Walk Shop"},
		{"a planned item added meanwhile is no booking's to place", "3: Walk Shop", "3: Walk Shop New", 0, "3: Walk Shop New"},
		{"a planned item at the same time is shown after it", "3: Lunch=12:00 Walk Snack=12:00", "3: Tour*=12:00 Lunch=12:00 Walk Snack=12:00", 0, "3: Tour Lunch Walk Snack"},
		{"one that had no day", "0: Pass* | 3: Walk", "3: Walk Pass*", 0, "3: Pass Walk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := make(map[string]uuid.UUID)
			read := func(text string) (rows []dbgen.ItineraryItem) {
				for _, part := range strings.Split(text, " | ") {
					dayText, items, _ := strings.Cut(part, ": ")
					day, err := strconv.Atoi(dayText)
					if err != nil {
						t.Fatal(err)
					}
					for _, item := range strings.Fields(items) {
						name, start, _ := strings.Cut(item, "=")
						name, booked := strings.CutSuffix(name, "*")
						if ids[name] == uuid.Nil {
							ids[name] = uuid.New()
						}
						row := dbgen.ItineraryItem{ID: ids[name], Title: *pgText(name), DayNumber: pgtype.Int4{Int32: int32(day), Valid: true}, BookingID: pgtype.UUID{Valid: booked}}
						if clock := at(t, start); !booked {
							row.LocalStartTime = clock
						} else if clock.Valid() {
							row.StartTime = pgtype.Timestamptz{Time: time.Date(2027, 10, 18, 0, clock.Minute(), 0, 0, time.UTC), Valid: true}
							row.Timezone = *pgText("UTC")
						}
						rows = append(rows, row)
					}
				}
				return rows
			}
			days := arrange(read(tc.before), read(tc.after), tc.planShift)
			var got []string
			for _, day := range slices.Sorted(maps.Keys(days)) {
				got = append(got, fmt.Sprintf("%d: %s", day, titles(days[day])))
			}
			if got := strings.Join(got, " | "); got != tc.want {
				t.Errorf("arranged as %q, want %q", got, tc.want)
			}
		})
	}
}
