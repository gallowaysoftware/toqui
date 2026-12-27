package handlers

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

const (
	// maxDeadlineStarts bounds the note that goes with every message.
	maxDeadlineStarts = 8
	// Within deadlinesNear of its start a booking or plan item gets the usual
	// notices worked out even where no mail names one: the traveler may.
	deadlinesNear = 72 * time.Hour
)

// noticePattern finds "24 hours before", "24h notice", "3 days prior" and the
// like: the lead is told from a tour's length by the word after it.
var noticePattern = regexp.MustCompile(`(?i)(\d{1,3})[\s-]*(hours?|hrs?|h|stunden|std\.?|heures?|horas?|ore|時間|days?|tagen?|jours?|d[ií]as?|giorni|日)(?:'|’)?\s*(?:or more |full )?(?:before|prior|in advance|ahead|notice|vor|avant|antes|de antelaci[oó]n|prima|de ant[ei]ced[eê]ncia|前)`)

type notice struct {
	n    int
	days bool
}

func (n notice) String() string {
	if n.days {
		return fmt.Sprintf("%d days", n.n)
	}
	return fmt.Sprintf("%d hours", n.n)
}

// noticesIn lists the notices that a text asks for, longest first.
func noticesIn(text string) []notice {
	var found []notice
	for _, m := range noticePattern.FindAllStringSubmatch(text, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n == 0 {
			continue
		}
		unit := strings.ToLower(m[2])
		days := unit == "日" || slices.ContainsFunc([]string{"da", "ta", "jo", "di", "dí", "gi"}, func(p string) bool { return strings.HasPrefix(unit, p) })
		if one := (notice{n, days}); !slices.Contains(found, one) {
			found = append(found, one)
		}
	}
	slices.SortFunc(found, func(a, b notice) int { return cmp.Compare(b.hours(), a.hours()) })
	return found
}

func (n notice) hours() int {
	if n.days {
		return n.n * 24
	}
	return n.n
}

// deadlineLines works out, for what starts next, when a notice of so many hours
// or days before it runs out, and whether it has: a model that does the sum
// tells travelers that they can still cancel for free when they cannot.
func deadlineLines(now time.Time, tripZone string, start pgtype.Date, bookings []dbgen.Booking, items []dbgen.ItineraryItem) string {
	type upcoming struct {
		title   string
		at      time.Time
		notices []notice
	}
	var next []upcoming
	add := func(title string, at time.Time, notices []notice) {
		if !at.After(now) {
			return
		}
		if at.Sub(now) <= deadlinesNear {
			for _, usual := range []notice{{24, false}, {48, false}} {
				if !slices.ContainsFunc(notices, func(n notice) bool { return n.hours() == usual.hours() }) {
					notices = append(notices, usual)
				}
			}
		}
		if len(notices) > 0 {
			next = append(next, upcoming{title, at, notices})
		}
	}
	for _, b := range bookings {
		loc, ok := booking.LoadZone(b.Timezone.String)
		if !ok || !b.StartTime.Valid || booking.Cancelled(b) {
			continue
		}
		add(b.Title, b.StartTime.Time.In(loc), noticesIn(b.RawSource.String))
	}
	for _, it := range items {
		zone, ok := booking.LoadZone(cmp.Or(it.Timezone.String, tripZone))
		if !ok || !start.Valid || it.BookingID.Valid || !it.LocalStartTime.Valid() || !it.DayNumber.Valid || it.DayNumber.Int32 < 1 {
			continue
		}
		day := start.Time.AddDate(0, 0, int(it.DayNumber.Int32)-1)
		add(it.Title.String, time.Date(day.Year(), day.Month(), day.Day(), 0, it.LocalStartTime.Minute(), 0, 0, zone), nil)
	}
	if len(next) == 0 {
		return ""
	}
	slices.SortStableFunc(next, func(a, b upcoming) int { return a.at.Compare(b.at) })
	var sb strings.Builder
	sb.WriteString(" Deadlines worked out for you, go by these and do not work them out again:")
	for _, u := range next[:min(len(next), maxDeadlineStarts)] {
		fmt.Fprintf(&sb, "\n- %s starts %s (%s).", sanitizeForPrompt(u.title, 150), u.at.Format(clockLayout), u.at.Location())
		for _, n := range u.notices {
			var by time.Time
			if n.days {
				by = u.at.AddDate(0, 0, -n.n)
			} else {
				by = u.at.Add(-time.Duration(n.n) * time.Hour)
			}
			if by.After(now) {
				fmt.Fprintf(&sb, " %s before is %s: STILL OPEN, %s left.", n, by.Format(clockLayout), howLong(by.Sub(now)))
			} else {
				fmt.Fprintf(&sb, " %s before was %s: PASSED %s ago.", n, by.Format(clockLayout), howLong(now.Sub(by)))
			}
		}
	}
	sb.WriteString("\nWhether a booking can be cancelled or changed for free, and until when, is only what its mail or the traveler says; these lines only say when that time is.")
	return sb.String()
}

func howLong(d time.Duration) string {
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h >= 48:
		return fmt.Sprintf("%d days", h/24)
	case h == 0:
		return fmt.Sprintf("%d min", m)
	case m == 0:
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}
