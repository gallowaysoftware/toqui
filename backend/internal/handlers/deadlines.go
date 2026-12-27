package handlers

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

const (
	// maxDeadlineStarts bounds the note that goes with every message.
	maxDeadlineStarts = 8
	maxNotices        = 4
	// How much of the mail is quoted about a notice.
	quoteBefore, quoteAfter = 70, 40
	// Within deadlinesNear of its start a booking or plan item gets the usual
	// notices worked out even where no mail names one: the traveler may.
	deadlinesNear = 72 * time.Hour
)

// noticePattern finds "24 hours before", "24h notice", "3 days prior" and the
// like: what tells the notice from a tour's length is the word after it. Not of
// "2.5 hours before", nor of a day of a month in Japanese.
var noticePattern = regexp.MustCompile(`(?i)(?:^|[^\d.,月])(\d{1,3})[ -]*` +
	`(hours?|hrs?\.?|h|stunden?|std\.?|heures?|horas?|or[ae]|時間|days?|tag(?:en?)?|jours?|d[ií]as?|giorn[io]|日|weeks?|wochen?|semaines?|semanas?|settiman[ae])` +
	`['’]?(?: ?\([^()]{1,20}\))? *(?:(?:or more|or less|以上|full|of|im|zum|à l['’]|d['’]|de|di)? *)` +
	`(?:before|prior|in advance|ahead|notice|vor|avant|avance|antes|antelaci[oó]n|anticipaci[oó]n|anticip[oe]|anteced[eê]ncia|prima|前)`)

// dayBefore is Japanese for "until the day before".
const dayBefore = "前日"

type notice struct {
	n     int
	days  bool
	quote string // the mail's own words, "" if no mail names it
}

func (n notice) String() string {
	unit := "hour"
	if n.days {
		unit = "day"
	}
	if n.n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n.n, unit)
}

func (n notice) from(at time.Time) time.Time {
	if n.days {
		return at.AddDate(0, 0, -n.n)
	}
	return at.Add(-time.Duration(n.n) * time.Hour)
}

// ofCancelling is what the words about a notice have if it is one for cancelling
// or changing, and not for checking in.
var ofCancelling = regexp.MustCompile(`(?i)cancel|refund|chang|free|storn|kostenlos|kostenfrei|änder|annul|rembours|gratui|modif|gratis|anula|reembols|disdett|rimbors|キャンセル|無料|変更|取消`)

// noticesOf lists the notices that the mails of a booking name, those for
// cancelling first: a reminder that names four others comes before the
// confirmation.
func noticesOf(b dbgen.Booking) []notice {
	var all []notice
	for _, mail := range booking.Mails(b.RawSource.String) {
		for _, n := range noticesIn(mail) {
			if !slices.ContainsFunc(all, n.like) {
				all = append(all, n)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b notice) int { return cmp.Compare(b.cancelling(), a.cancelling()) })
	return all[:min(len(all), maxNotices)]
}

func (n notice) cancelling() int {
	if ofCancelling.MatchString(n.quote) {
		return 1
	}
	return 0
}

func (n notice) like(o notice) bool {
	return n.n == o.n && n.days == o.days && n.cancelling() == o.cancelling()
}

// noticesIn lists the notices that a text names, in its order.
func noticesIn(text string) []notice {
	text = strings.Join(strings.Fields(text), " ") // no-break spaces too
	var found []notice
	add := func(n notice, from, to int) {
		n.quote = around(text, from, to)
		if n.n > 0 && !slices.ContainsFunc(found, n.like) {
			found = append(found, n)
		}
	}
	for _, at := range noticePattern.FindAllStringSubmatchIndex(text, -1) {
		n, _ := strconv.Atoi(text[at[2]:at[3]])
		unit := strings.ToLower(text[at[4]:at[5]])
		is := func(starts ...string) bool {
			return slices.ContainsFunc(starts, func(s string) bool { return strings.HasPrefix(unit, s) })
		}
		switch {
		case is("week", "woche", "sema", "setti"):
			add(notice{n: 7 * n, days: true}, at[2], at[1])
		default:
			add(notice{n: n, days: is("day", "tag", "jour", "dia", "día", "giorn", "日")}, at[2], at[1])
		}
	}
	if at := strings.Index(text, dayBefore); at >= 0 {
		add(notice{n: 1, days: true}, at, at+len(dayBefore))
	}
	return found
}

// around is text[from:to] with some of what stands about it, in whole words.
func around(text string, from, to int) string {
	before, after := []rune(text[:from]), []rune(text[to:])
	if len(before) > quoteBefore {
		before = before[len(before)-quoteBefore:]
		if i := slices.Index(before, ' '); i >= 0 {
			before = before[i+1:]
		}
	}
	if len(after) > quoteAfter {
		after = after[:quoteAfter]
		for i := len(after) - 1; i >= 0; i-- {
			if after[i] == ' ' {
				after = after[:i]
				break
			}
		}
	}
	return string(before) + text[from:to] + string(after)
}

// upcoming is something with a start, and the notices before it.
type upcoming struct {
	title   string
	at      time.Time
	dated   bool // its date is known and its hour is not
	guessed bool // at is on the clock there, whose zone is not known
	notices []notice
}

// line says of each notice when it runs out and, where that is known, whether
// it has.
func (u upcoming) line(now time.Time) string {
	var sb strings.Builder
	layout, place := clockLayout, u.at.Location().String()
	if u.dated {
		layout, place = dateFormatToday, place+", hour not known"
	}
	if u.guessed {
		place = "on the clock there, in a time zone that is not known"
	}
	fmt.Fprintf(&sb, "\n- %s starts %s (%s).", sanitizeForPrompt(u.title, 150), u.at.Format(layout), place)
	if u.notices[0].quote == "" {
		sb.WriteString(" No mail names a notice; if one of these applies:")
	}
	for _, n := range u.notices {
		if n.quote != "" {
			fmt.Fprintf(&sb, " Its mail: %q:", sanitizeForPrompt(n.quote, 200))
		}
		by := n.from(u.at)
		if u.dated && !n.days {
			// The earliest it can be: which hour of the day it starts is not known.
			by = u.at.AddDate(0, 0, -n.n/24).Add(-time.Duration(n.n%24) * time.Hour)
		}
		fmt.Fprintf(&sb, " %s before is %s", n, by.Format(layout))
		twoDays := u.dated && !n.days && n.n%24 != 0
		if twoDays {
			sb.WriteString(" or the day after, by the hour it starts")
		}
		last := by
		if u.dated {
			last = by.AddDate(0, 0, 1)
		}
		switch {
		case u.guessed:
			sb.WriteString(" on that clock.")
		case !last.After(now):
			fmt.Fprintf(&sb, ": PASSED %s ago.", howLong(now.Sub(last)))
		case by.After(now):
			fmt.Fprintf(&sb, ": STILL OPEN, %s left.", howLong(by.Sub(now)))
		case twoDays:
			sb.WriteString(": it may have passed already.")
		default:
			sb.WriteString(": that is TODAY, so it may have passed already.")
		}
	}
	return sb.String()
}

// deadlineLines works out, for what starts next, when a notice of so many hours
// or days before it runs out, and whether it has: a model that does the sum
// tells travelers that they can still cancel for free when they cannot.
func deadlineLines(now time.Time, tripZone string, start pgtype.Date, bookings []dbgen.Booking, items []dbgen.ItineraryItem) string {
	var next []upcoming
	add := func(u upcoming) {
		over := u.at
		if u.dated || u.guessed {
			over = over.AddDate(0, 0, 1)
		}
		if !over.After(now) {
			return
		}
		if len(u.notices) == 0 && u.at.Sub(now) <= deadlinesNear {
			u.notices = []notice{{n: 24}, {n: 48}}
		}
		if len(u.notices) > 0 {
			next = append(next, u)
		}
	}
	booked := make(map[uuid.UUID]upcoming)
	for _, b := range bookings {
		if booking.Cancelled(b) {
			continue
		}
		zone, ok := booking.LoadZone(b.Timezone.String)
		if !ok {
			zone = time.UTC
		}
		u := upcoming{title: b.Title, at: b.StartTime.Time.In(zone), guessed: b.ZoneGuessed, notices: noticesOf(b)}
		// As bookingWhen reads it: a date alone is stored as midnight.
		u.dated = ok && u.at.Hour() == 0 && u.at.Minute() == 0
		if b.Type == "flight" || b.Type == "transfer" {
			booked[b.ID] = u
		}
		if b.StartTime.Valid {
			add(u)
		}
	}
	for _, it := range items {
		if it.BookingID.Valid {
			// The way back of a flight, and a transfer's later trips.
			u, ok := booked[it.BookingID.Bytes]
			if !ok || u.guessed || !it.StartTime.Valid || !it.StartTime.Time.After(u.at) || strings.HasPrefix(it.Title.String, "Cancelled") {
				continue
			}
			zone, ok := booking.LoadZone(it.Timezone.String)
			if !ok {
				continue
			}
			add(upcoming{title: it.Title.String, at: it.StartTime.Time.In(zone), notices: u.notices})
			continue
		}
		zone, ok := booking.LoadZone(cmp.Or(it.Timezone.String, tripZone))
		if !ok || !start.Valid || !it.LocalStartTime.Valid() || !it.DayNumber.Valid || it.DayNumber.Int32 < 1 {
			continue
		}
		day := start.Time.AddDate(0, 0, int(it.DayNumber.Int32)-1)
		add(upcoming{title: it.Title.String, at: time.Date(day.Year(), day.Month(), day.Day(), 0, it.LocalStartTime.Minute(), 0, 0, zone)})
	}
	if len(next) == 0 {
		return ""
	}
	slices.SortStableFunc(next, func(a, b upcoming) int { return a.at.Compare(b.at) })
	var sb strings.Builder
	sb.WriteString(" Notices before what starts next, worked out for you. Go by these times and do not work them out again:")
	for _, u := range next[:min(len(next), maxDeadlineStarts)] {
		sb.WriteString(u.line(now))
	}
	sb.WriteString("\nWhat a notice is for, and whether it is about this booking, is what the mail or the traveler says. One of 24 hours may be for checking in and not for cancelling.")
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
