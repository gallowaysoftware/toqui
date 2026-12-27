package handlers

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

const (
	dateFormatISO = "2006-01-02"
	// dateFormatToday carries the weekday so that "next Friday" can be read
	// against it.
	dateFormatToday = "Monday, " + dateFormatLong
	// dateFormatDay is the layout bookingWhen gives a booking's date, so a
	// booking can be matched to its row of the day table as text.
	dateFormatDay = "Mon Jan 2 2006"

	// maxListedTripDays bounds the day table: a month covers nearly every
	// trip, and a year-long one must not cost a line of prompt per day.
	maxListedTripDays = 31
	// openEndedTripDays is how many days are listed when the trip has no end
	// date to stop at: one of each weekday.
	openEndedTripDays = 7

	// maxTripYears is the longest trip a chat tool will save. Nothing else in
	// the codebase bounds a trip's length; this keeps a mistyped year out.
	maxTripYears = 10
)

const clockLayout = "15:04 on " + dateFormatToday

// localDateUnknown follows today's date whenever it is not known to be the
// traveler's own.
const localDateUnknown = "the traveler's local date may differ by a day"

// todayLine states today's date for the prompt. deviceZone is what the
// traveler's device reported and tripZone what the trip row holds; neither is
// trusted to be a zone, and only a name that loaded is ever written out.
func todayLine(now time.Time, deviceZone, tripZone string) string {
	if loc, ok := booking.LoadZone(deviceZone); ok {
		return fmt.Sprintf("Today's date is %s.", now.In(loc).Format(dateFormatToday))
	}
	if loc, ok := booking.LoadZone(tripZone); ok {
		return fmt.Sprintf("Today's date in the trip's time zone (%s) is %s; %s.", loc, now.In(loc).Format(dateFormatToday), localDateUnknown)
	}
	return fmt.Sprintf("Today's date in UTC is %s; %s.", now.UTC().Format(dateFormatToday), localDateUnknown)
}

// clockLine is the time for the note beside a message, or "" where no zone
// tells it: a wrong hour is worse than none. Where the device is in another zone
// than the trip it gives both.
func clockLine(now time.Time, deviceZone, tripZone string) string {
	here, known := booking.LoadZone(deviceZone)
	there, planned := booking.LoadZone(tripZone)
	line := ""
	switch {
	case !known && !planned:
		return ""
	case !known:
		line = fmt.Sprintf("It is now %s on the trip (%s).", now.In(there).Format(clockLayout), there)
	default:
		line = fmt.Sprintf("It is now %s where the traveler is (%s).", now.In(here).Format(clockLayout), here)
		if planned && now.In(here).Format(clockLayout) != now.In(there).Format(clockLayout) {
			line += fmt.Sprintf(" On the trip (%s) it is %s.", there, now.In(there).Format(clockLayout))
		}
	}
	return line + " What the plan has before now is over, and what comes next is the first thing after it. Go by this time for what is open, and for whether a deadline has passed. A booking and its deadlines go by the time zone named with it."
}

// overLine tells of a trip that has ended, once it has where the traveler is and on the trip:
// asked what is next, the model listed the whole plan as coming up.
func overLine(now time.Time, deviceZone, tripZone string, end *time.Time) string {
	if end == nil {
		return ""
	}
	zones := []*time.Location{}
	for _, zone := range []string{tripZone, deviceZone} {
		if loc, ok := booking.LoadZone(zone); ok {
			zones = append(zones, loc)
		}
	}
	if len(zones) == 0 {
		zones = append(zones, time.FixedZone("", -12*60*60)) // where a day ends last
	}
	var today time.Time
	for _, loc := range zones {
		y, m, d := now.In(loc).Date()
		if there := time.Date(y, m, d, 0, 0, 0, 0, time.UTC); today.IsZero() || there.Before(today) {
			today = there
		}
	}
	ago := tripDays(end, &today) - 1
	if ago < 1 {
		return ""
	}
	return fmt.Sprintf(" THIS TRIP IS OVER: its last day was %s, %s. Everything on its plan is in the past: call none of it next, coming up or still to do, and speak of it as something they did. Asked what is next, say that the trip is over.", end.Format(dateFormatToday), daysAgo(ago))
}

// zoneOfTrip is the zone the trip is in now: its own, else that of a booking
// that is on now, or within a day of it. Not of a flight, which may start from
// home.
func zoneOfTrip(now time.Time, tripZone string, bookings []dbgen.Booking) string {
	if _, ok := booking.LoadZone(tripZone); ok {
		return tripZone
	}
	zone, nearest, began := "", 24*time.Hour, time.Time{}
	for _, b := range bookings {
		if _, ok := booking.LoadZone(b.Timezone.String); !ok || b.Type == "flight" || !b.StartTime.Valid {
			continue
		}
		away := b.StartTime.Time.Sub(now)
		if away < 0 {
			away = -away
			if b.EndTime.Valid {
				away = max(0, now.Sub(b.EndTime.Time))
			}
		}
		// Of two that are on, the later: parking at the airport at home goes on too.
		if away < nearest || (away == nearest && b.StartTime.Time.After(began)) {
			zone, nearest, began = b.Timezone.String, away, b.StartTime.Time
		}
	}
	return zone
}

// dayUnderWay is the number of the trip's day that it is, or 0 when the trip is
// not under way, has no end or no zone tells the date. Between two zones it is
// the earlier day: one is not over while it goes on in either.
func dayUnderWay(now time.Time, deviceZone, tripZone string, start, end *time.Time) int {
	day := 0
	for _, zone := range []string{deviceZone, tripZone} {
		loc, ok := booking.LoadZone(zone)
		if !ok {
			continue
		}
		y, m, d := now.In(loc).Date()
		today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		n := tripDays(start, &today)
		if n < 1 {
			return 0
		}
		if day == 0 || n < day {
			day = n
		}
	}
	if day <= tripDays(start, end) {
		return day
	}
	return 0
}

// itineraryDayNamespace is fixed for good: day ids are derived from it, and
// changing it changes every id a client has seen.
var itineraryDayNamespace = uuid.MustParse("6f0c1a52-8f1e-4d0b-9a57-3f6f2f1f4c9e")

// itineraryDayID is the same for the same trip day on every read. Days are
// not rows, so there is no stored id to return.
func itineraryDayID(tripID uuid.UUID, dayNumber int32) string {
	return uuid.NewSHA1(itineraryDayNamespace, fmt.Appendf(nil, "%s/%d", tripID, dayNumber)).String()
}

// tripDayDate is the ISO date of a trip day, or "" when the trip has no start
// date, the day is not a numbered one, or the date cannot be written as ISO.
func tripDayDate(start pgtype.Date, dayNumber int32) string {
	if !start.Valid || dayNumber < 1 {
		return ""
	}
	day := start.Time.AddDate(0, 0, int(dayNumber)-1)
	if day.Year() > 9999 {
		return ""
	}
	return day.Format(dateFormatISO)
}

func dateOrNil(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	return &d.Time
}

// A non-nil problem is the tool result to return in place of doing the work.
func parseTripDateArgs(startDate, endDate string) (start, end *time.Time, problem map[string]string) {
	if startDate != "" {
		parsed, err := time.Parse(dateFormatISO, startDate)
		if err != nil {
			return nil, nil, map[string]string{
				"error":   "invalid_start_date",
				"message": fmt.Sprintf("start_date must be in YYYY-MM-DD format, got: %s", startDate),
			}
		}
		start = &parsed
	}
	if endDate != "" {
		parsed, err := time.Parse(dateFormatISO, endDate)
		if err != nil {
			return nil, nil, map[string]string{
				"error":   "invalid_end_date",
				"message": fmt.Sprintf("end_date must be in YYYY-MM-DD format, got: %s", endDate),
			}
		}
		end = &parsed
	}
	if start != nil && end != nil && end.Before(*start) {
		return nil, nil, map[string]string{
			"error":   "end_before_start",
			"message": fmt.Sprintf("end_date (%s) cannot be before start_date (%s). Nothing was saved.", endDate, startDate),
		}
	}
	if start != nil && end != nil && end.After(start.AddDate(maxTripYears, 0, 0)) {
		return nil, nil, map[string]string{
			"error":   "trip_too_long",
			"message": fmt.Sprintf("A trip cannot run longer than %d years: check the year of start_date (%s) and end_date (%s). Nothing was saved.", maxTripYears, startDate, endDate),
		}
	}
	return start, end, nil
}

// tripDays counts the days of a trip, both ends included. Zero when either
// date is missing or the end is before the start.
func tripDays(start, end *time.Time) int {
	if start == nil || end == nil || end.Before(*start) {
		return 0
	}
	// Not end.Sub: a time.Duration overflows past about 292 years, and a trip
	// saved through the API can span more.
	return int((end.Unix()-start.Unix())/86400) + 1
}

func tripDayLabel(start time.Time, dayNumber int) string {
	return start.AddDate(0, 0, dayNumber-1).Format(dateFormatDay)
}

// tripCalendar says which calendar date each day number is, as a table the
// model can read a date or a weekday off instead of counting. It is built from
// the trip's own dates alone: the server's clock and zone say nothing about
// where the traveler is.
func tripCalendar(start, end *time.Time) string {
	if start == nil {
		if end == nil {
			return "Travel dates: none yet. Day numbers are provisional: Day 1 is the first day of the trip, whenever that turns out to be."
		}
		return "The trip has an end date but no start date, so day numbers are provisional: Day 1 is the first day of the trip, whenever that turns out to be."
	}

	total := tripDays(start, end)
	listed := min(total, maxListedTripDays)
	if total == 0 {
		listed = openEndedTripDays
	}

	var sb strings.Builder
	sb.WriteString("Trip days (to turn a date or a weekday into a day_number, read it off this list; do not count it out yourself):\n")
	for day := 1; day <= listed; day++ {
		fmt.Fprintf(&sb, "  Day %d: %s\n", day, tripDayLabel(*start, day))
	}
	switch {
	case total == listed+1:
		fmt.Fprintf(&sb, "  Day %d, the last day, is not listed: it is %s.", total, tripDayLabel(*start, total))
	case total > listed:
		fmt.Fprintf(&sb, "  Days %d to %d are not listed: each is one day after the day before it, and the last, Day %d, is %s.", listed+1, total, total, tripDayLabel(*start, total))
	case total == 0 && end != nil:
		fmt.Fprintf(&sb, "  The end date on record (%s) is before the start date, so only the first week is listed: each later day is one day after the day before it.", end.Format(dateFormatDay))
	case total == 0:
		sb.WriteString("  The trip has no end date yet, so only the first week is listed: each later day is one day after the day before it.")
	}
	return strings.TrimRight(sb.String(), "\n")
}
