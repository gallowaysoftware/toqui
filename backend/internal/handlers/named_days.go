package handlers

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// monthNames in the languages travelers write in, by the letters they start
// with: "march", "mars", "märz", "marzo" and "março" are the third.
var monthNames = []struct {
	month time.Month
	names string
}{
	{time.January, `jan(?:uary?|uar|vier|eiro)?|gennaio|enero`},
	{time.February, `feb(?:ruary?|ruar|braio|rero)?|février|fevrier|fevereiro`},
	{time.March, `mar(?:ch|s|zo)?|märz|maerz|março`},
	{time.April, `apr(?:il|ile)?|avril|abril`},
	{time.May, `may|mai|maggio|mayo|maio`},
	{time.June, `june?|juni|juin|giugno|junio|junho`},
	{time.July, `july?|juli|juillet|luglio|julio|julho`},
	{time.August, `aug(?:ust)?|août|aout|agosto`},
	{time.September, `sept?(?:ember|embre|tembre|tiembre)?|settembre|setembro`},
	{time.October, `oct(?:ober|obre|ubre)?|okt(?:ober)?|ottobre|outubro`},
	{time.November, `nov(?:ember|embre|iembre|embro)?`},
	{time.December, `dec(?:ember)?|déc(?:embre)?|dez(?:ember|embro)?|dicembre|diciembre`},
}

var (
	dayThenMonth, monthThenDay = func() (*regexp.Regexp, *regexp.Regexp) {
		var groups []string
		for _, m := range monthNames {
			groups = append(groups, "("+m.names+")")
		}
		any := strings.Join(groups, "|")
		return regexp.MustCompile(`(?:^|[^\d.:/-])(\d{1,2})(?:st|nd|rd|th|er|º|\.)? (?:of |de |do )?(?:` + any + `)(?:$|[^\pL])(?:,? ?(20\d{2}))?`),
			regexp.MustCompile(`(?:^|[^\pL])(?:` + any + `)\.? (?:the )?(\d{1,2})(?:st|nd|rd|th)?(?:$|[^\d:])(?:,? ?(20\d{2}))?`)
	}()
	isoDate      = regexp.MustCompile(`(?:^|\D)(\d{4})-(\d{2})-(\d{2})(?:$|\D)`)
	japaneseDate = regexp.MustCompile(`(\d{1,2})月(\d{1,2})日`)
)

type namedDate struct {
	month     time.Month
	day, year int // year 0 where none is said
}

// notTheTarget is what stands before a date that is not where a thing is to go:
// "move the hike from 29 December to day 4".
var notTheTarget = regexp.MustCompile(`(?:^|[^\pL])(?:from|since|before|after|until|till|starting|starting on|vom|von|seit|vor|nach|bis|ab|du|depuis|avant|après|del|desde|antes del?|después del?|hasta|dal|dopo|prima del) (?:the |el |le |il )?$`)

// aRange is several days, as in "3-5 May" and "May 3 to 5".
var aRange = regexp.MustCompile(`(?:^|[^\d:./-])(\d{1,2}(?:st|nd|rd|th|er|º|\.)? ?(?:-|–|—|to|through|until|till|and|bis|und|au|et|al|a|y|e|&) ?(?:the )?\d{1,2}(?:st|nd|rd|th|er|º|\.)?)(?:$|[^\d:])`)

var (
	// "2-3 hours" is no range of days.
	aLength = regexp.MustCompile(`^ ?(?:h\b|uhr|hours?|hrs?|min|stunden|heures|horas|ore\b|people|persons?|pm|am|€|eur)`)
	// joinsDates stands between the two ends of "26 December to 29 December".
	joinsDates = regexp.MustCompile(`^(?:,? ?20\d{2})?,? ?(?:-|–|—|to|through|bis(?: zum)?|au|al|a|ao|から|~|〜) ?(?:the |el |le |il )?$`)
)

func saysARange(said string) bool {
	return slices.ContainsFunc(aRange.FindAllStringSubmatchIndex(said, -1), func(m []int) bool { return !aLength.MatchString(said[m[3]:]) })
}

// "7 may be late" and "may 1 person skip it" have no month.
var (
	mayBefore = regexp.MustCompile(`(?:^|[^\pL])(?:day|at|or) $`)
	mayAfter  = regexp.MustCompile(`^ +(?:be|not|have|work|need|also|just|still|get|take|want|suit|fit|feel|seem|cost|make|go|person|people|of us|more)(?:$|[^\pL])`)
)

// monthIn is the month of a match whose groups for the twelve begin at first, and
// where in the text it stands.
func monthIn(m []int, first int) (month time.Month, at, end int) {
	for i := range monthNames {
		if at := m[2*(first+i)]; at >= 0 {
			return time.Month(i + 1), at, m[2*(first+i)+1]
		}
	}
	return 0, 0, 0
}

// isTheVerb reports whether the month of "7 may be late" is none, the number and
// the word being where they are given.
func isTheVerb(said string, number, at, end int) bool {
	return said[at:end] == "may" && (mayBefore.MatchString(said[:number]) || mayAfter.MatchString(said[end:]))
}

// datesNamed are the calendar dates that a message says something is to be on, in
// no order. "From 26 to 29 December" is where a thing goes for a move, and for
// anything else a range of days, of which it names none.
func datesNamed(said string, forAMove bool) (dates []namedDate) {
	said = strings.ToLower(said)
	if !forAMove && saysARange(said) {
		return nil
	}
	type span struct {
		at, end int
		date    namedDate
	}
	var spans []span
	dropped := false
	add := func(at, end int, year, month, day string, m time.Month) {
		number := func(s string) int { n, _ := strconv.Atoi(s); return n }
		if month != "" {
			m = time.Month(number(month))
		}
		d := namedDate{m, number(day), number(year)}
		switch {
		case d.day < 1 || d.day > 31 || d.month < 1 || d.month > 12:
		case notTheTarget.MatchString(said[:at]):
			dropped = true
		default:
			spans = append(spans, span{at, end, d})
		}
	}
	// Of a match, the text of a group, "" if it has none.
	group := func(m []int, n int) string {
		if m[2*n] < 0 {
			return ""
		}
		return said[m[2*n]:m[2*n+1]]
	}
	for _, m := range dayThenMonth.FindAllStringSubmatchIndex(said, -1) {
		month, at, end := monthIn(m, 2)
		if isTheVerb(said, m[2], at, end) {
			continue
		}
		add(m[2], end, group(m, 14), "", group(m, 1), month)
	}
	for _, m := range monthThenDay.FindAllStringSubmatchIndex(said, -1) {
		month, at, end := monthIn(m, 1)
		if said[at:end] == "may" && mayAfter.MatchString(said[m[2*13+1]:]) {
			continue
		}
		add(at, m[2*13+1], group(m, 14), "", group(m, 13), month)
	}
	for _, m := range isoDate.FindAllStringSubmatchIndex(said, -1) {
		add(m[2], m[7], group(m, 1), group(m, 2), group(m, 3), 0)
	}
	for _, m := range japaneseDate.FindAllStringSubmatchIndex(said, -1) {
		add(m[2], m[1], "", group(m, 1), group(m, 2), 0)
	}
	for _, a := range spans {
		joined := slices.ContainsFunc(spans, func(b span) bool { return a.end <= b.at && joinsDates.MatchString(said[a.end:b.at]) })
		if !forAMove && (joined || dropped) {
			return nil
		}
		if !joined && !slices.Contains(dates, a.date) {
			dates = append(dates, a.date)
		}
	}
	return dates
}

// is reports whether a date is the one named.
func (d namedDate) is(at time.Time) bool {
	return at.Month() == d.month && at.Day() == d.day && (d.year == 0 || at.Year() == d.year)
}

var (
	yesterdayWord = regexp.MustCompile(`(?i)\b(?:yesterday|gestern|ayer|ieri|ontem)\b|昨日`)
	// "hier" is here in German.
	hierWord     = regexp.MustCompile(`(?i)(?:^|\s)hier(?:$|[\s,.!?])`)
	inFrench     = regexp.MustCompile(`(?i)(?:^|[\s'’])(?:on|nous|avons|était|au|une|le|la|les)(?:$|[\s,.!?])`)
	saysToday    = regexp.MustCompile(`(?i)\b(?:today|tonight|tomorrow|heute|morgen|aujourd|demain|hoy|mañana|oggi|domani|hoje|this (?:morning|afternoon|evening))\b|amanhã|今日|明日`)
	saysOtherDay = regexp.MustCompile(saysToday.String() + `|(?i:(?:mon|tues|wednes|thurs|fri|satur|sun)day|rest of|the days? (?:after|ahead))`)

	// dayByNumber is a day of the plan, as in "day 4".
	dayByNumber = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:days?|tag|jour|día|dia|giorno) ?(\d{1,3})|(\d{1,3})日目`)

	clockTimes = regexp.MustCompile(`(?i)(?:^|[^\d.,:€$£¥])(?:(\d{1,2})[:h](\d{2})(?: ?([ap])\.?m\b)?|(\d{1,2}) ?([ap])\.?m\b|(\d{1,2}) ?(?:uhr|heures?|h)\b|(\d{1,2})時(?:(\d{1,2})分)?)`)
	// Without a word such as "at" before it, "2h" is how long a thing takes.
	atTheHour = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:à|vers|dès|at|um|gegen|às|alle|las?) *$`)
	// notItsStart are the words before a time that is not when a thing starts.
	notItsStart = regexp.MustCompile(`(?i)\b(?:before|after|until|till|by|from|lands?|arrives?|leaves?|vor|nach|bis|ab|avant|après|jusqu'à|antes|después|hasta|prima|dopo|depois|até)(?: de(?: las?)?| delle| das?| the)? *$`)
)

// timeNamed is the one time of day a message says for something, as "18:45", or
// "" where it says none or several.
func timeNamed(said string) string {
	all := clockTimes.FindAllStringSubmatchIndex(said, -1)
	if len(all) != 1 {
		return ""
	}
	group := func(n int) string {
		if all[0][2*n] < 0 {
			return ""
		}
		return said[all[0][2*n]:all[0][2*n+1]]
	}
	first := all[0][0]
	for _, n := range []int{1, 4, 6, 7} {
		if group(n) != "" {
			first = all[0][2*n]
		}
	}
	if notItsStart.MatchString(said[:first]) {
		return ""
	}
	if strings.HasPrefix(said[all[0][1]:], "間") {
		return "" // 3時間 is three hours
	}
	matched := strings.ToLower(said[first:all[0][1]])
	if strings.Contains(matched, "h") && !strings.Contains(matched, "uhr") && !atTheHour.MatchString(said[:first]) {
		if h, _ := strconv.Atoi(group(1) + group(6)); h < 13 {
			return ""
		}
	}
	hour, _ := strconv.Atoi(group(1) + group(4) + group(6) + group(7))
	minute, _ := strconv.Atoi(group(2) + group(8))
	switch strings.ToLower(group(3) + group(5)) {
	case "p":
		if hour < 12 {
			hour += 12
		}
	case "a":
		if hour == 12 {
			hour = 0
		}
	}
	if hour > 23 || minute > 59 {
		return ""
	}
	return time.Date(2000, 1, 1, hour, minute, 0, 0, time.UTC).Format("15:04")
}

// newItem is what the gate reads of an item that a call adds.
type newItem struct {
	Day    json.RawMessage `json:"day_number"`
	Start  json.RawMessage `json:"start_time"`
	After  json.RawMessage `json:"after"`
	Before json.RawMessage `json:"before"`
}

func newItems(args json.RawMessage) []newItem {
	var call struct {
		Items []newItem `json:"items"`
	}
	_ = json.Unmarshal(args, &call)
	return call.Items
}

func (i newItem) hasNoDay() bool {
	day, err := wholeArg("day", nullAsAbsent(i.Day))
	return err == nil && day <= 0 && !i.isBeside()
}

// isBeside is set for an item that goes on the day of another.
func (i newItem) isBeside() bool {
	return len(nullAsAbsent(i.After))+len(nullAsAbsent(i.Before)) > 0
}

// onDay gives the one item of a call the day that the traveler named, where the
// model gives none. The tool would choose one.
func onDay(args json.RawMessage, day int) json.RawMessage {
	var call map[string]json.RawMessage
	var items []map[string]json.RawMessage
	if json.Unmarshal(args, &call) != nil || json.Unmarshal(call["items"], &items) != nil || len(items) != 1 || items[0] == nil || !newItems(args)[0].hasNoDay() {
		return args
	}
	items[0]["day_number"] = json.RawMessage(strconv.Itoa(day))
	call["items"], _ = json.Marshal(items)
	out, err := json.Marshal(call)
	if err != nil {
		return args
	}
	return out
}

// speaksOfYesterday reports whether a message says yesterday and no other day.
func speaksOfYesterday(said string) bool {
	return saysYesterday(said) && !saysOtherDay.MatchString(inTheMorning.ReplaceAllString(said, " ")) && len(daysByNumber(said)) == 0 && len(datesNamed(said, false)) == 0
}

func saysYesterday(said string) bool {
	return yesterdayWord.MatchString(said) || (hierWord.MatchString(said) && inFrench.MatchString(said))
}

// daysByNumber are the days of the plan that a message names by their number:
// not that of "el día 22 de noviembre".
func daysByNumber(said string) (days []int) {
	said = strings.ToLower(said)
	var ofMonths []int
	for _, m := range dayThenMonth.FindAllStringSubmatchIndex(said, -1) {
		if _, at, end := monthIn(m, 2); !isTheVerb(said, m[2], at, end) {
			ofMonths = append(ofMonths, m[2])
		}
	}
	for _, m := range dayByNumber.FindAllStringSubmatchIndex(said, -1) {
		at, end := max(m[2], m[4]), max(m[3], m[5])
		if !slices.Contains(ofMonths, at) {
			n, _ := strconv.Atoi(said[at:end])
			days = append(days, n)
		}
	}
	return days
}

// inTheMorning has the word for tomorrow in Spanish and German.
var inTheMorning = regexp.MustCompile(`(?i)\b(?:la mañana|am morgen)\b`)

func namesToday(said string) bool {
	return saysToday.MatchString(inTheMorning.ReplaceAllString(said, " "))
}
