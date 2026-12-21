package booking

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// localTimeLayouts are the offset-less ISO 8601 forms a model returns when it
// reports the zone separately, in ParsedBooking.Timezone.
var localTimeLayouts = []string{
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
}

// parseBookingTime reads s as RFC 3339, or else as a local time in the IANA
// zone tz. A local time with no usable zone is left unparsed: guessing UTC can
// put a booking on the wrong itinerary day.
func parseBookingTime(s, tz string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	loc, ok := LoadZone(tz)
	if !ok {
		return time.Time{}, false
	}
	for _, layout := range localTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func bookingTimestamptz(s, tz string) pgtype.Timestamptz {
	t, ok := parseBookingTime(s, tz)
	return pgtype.Timestamptz{Time: t, Valid: ok}
}

// LoadZone loads the IANA zone tz. "Local" is refused: it loads as the
// server's own zone, which says nothing about a booking.
func LoadZone(tz string) (*time.Location, bool) {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return nil, false
	}
	loc, err := time.LoadLocation(tz)
	return loc, err == nil
}

// EndsInAnotherZone reports whether bookings of this type can end in a zone
// other than the one they start in.
func EndsInAnotherZone(bookingType string) bool {
	return crossZoneTypes[bookingType]
}

// crossZoneTypes end somewhere else, so ParsedBooking.Timezone (where they
// start) says nothing about their end_time.
var crossZoneTypes = map[string]bool{
	"flight": true, "train": true, "ferry": true, "bus": true, "cruise": true, "car_rental": true,
}

// endTimezone is the zone an offset-less end_time is read in: none for
// transport that can cross zones, which keeps such an end_time unset.
func endTimezone(parsed *ParsedBooking) string {
	if crossZoneTypes[parsed.Type] {
		return ""
	}
	return parsed.Timezone
}
