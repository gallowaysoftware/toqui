// Package clock holds a time of day as a clock at some place shows it, with
// no date and no zone.
package clock

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

const dayMinutes = 24 * 60

// Time is a clock time to the minute. The zero value is no time at all, which
// is NULL in the database.
type Time struct {
	minute int
	valid  bool
}

// Of is the time that is minute minutes after midnight, wrapped round the clock.
func Of(minute int) Time {
	return Time{minute: ((minute % dayMinutes) + dayMinutes) % dayMinutes, valid: true}
}

// On is what the wall clock t is read on shows.
func On(t time.Time) Time { return Of(t.Hour()*60 + t.Minute()) }

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

// Parse reads the one form String writes, "15:00".
func Parse(text string) (Time, bool) {
	parts := hhmm.FindStringSubmatch(text)
	if parts == nil {
		return Time{}, false
	}
	hour, _ := strconv.Atoi(parts[1])
	minute, _ := strconv.Atoi(parts[2])
	return Of(hour*60 + minute), true
}

func (t Time) Valid() bool { return t.valid }

// Minute is how many minutes after midnight t is.
func (t Time) Minute() int { return t.minute }

// String is "15:00", or "" for no time.
func (t Time) String() string {
	if !t.valid {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", t.minute/60, t.minute%60)
}

func (t Time) MarshalJSON() ([]byte, error) {
	if !t.valid {
		return []byte("null"), nil
	}
	return json.Marshal(t.String())
}

func (t *Time) ScanTime(v pgtype.Time) error {
	*t = Time{}
	if v.Valid {
		*t = Of(int(v.Microseconds / time.Minute.Microseconds()))
	}
	return nil
}

func (t Time) TimeValue() (pgtype.Time, error) {
	return pgtype.Time{Microseconds: int64(t.minute) * time.Minute.Microseconds(), Valid: t.valid}, nil
}
