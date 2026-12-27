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
		return regexp.MustCompile(`(?:^|[^\d.:/-])(\d{1,2})(?:st|nd|rd|th|er|º|\.)? (?:of |de |do )?(?:` + any + `)(?:$|[^\pL])(?:,? ?(\d{4}))?`),
			regexp.MustCompile(`(?:^|[^\pL])(?:` + any + `)\.? (?:the )?(\d{1,2})(?:st|nd|rd|th)?(?:$|[^\d:])(?:,? ?(\d{4}))?`)
	}()
	isoDate      = regexp.MustCompile(`(?:^|\D)(\d{4})-(\d{2})-(\d{2})(?:$|\D)`)
	japaneseDate = regexp.MustCompile(`(\d{1,2})月(\d{1,2})日`)
)

type namedDate struct {
	month     time.Month
	day, year int // year 0 where none is said
}

// datesNamed are the calendar dates a message says, in no order.
func datesNamed(said string) (dates []namedDate) {
	said = strings.ToLower(said)
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	add := func(d namedDate) {
		if d.day >= 1 && d.day <= 31 && d.month >= 1 && d.month <= 12 && !slices.Contains(dates, d) {
			dates = append(dates, d)
		}
	}
	monthOf := func(groups []string) time.Month {
		return time.Month(1 + slices.IndexFunc(groups, func(g string) bool { return g != "" }))
	}
	for _, m := range dayThenMonth.FindAllStringSubmatch(said, -1) {
		add(namedDate{monthOf(m[2:14]), number(m[1]), number(m[14])})
	}
	for _, m := range monthThenDay.FindAllStringSubmatch(said, -1) {
		add(namedDate{monthOf(m[1:13]), number(m[13]), number(m[14])})
	}
	for _, m := range isoDate.FindAllStringSubmatch(said, -1) {
		add(namedDate{time.Month(number(m[2])), number(m[3]), number(m[1])})
	}
	for _, m := range japaneseDate.FindAllStringSubmatch(said, -1) {
		add(namedDate{time.Month(number(m[1])), number(m[2]), 0})
	}
	return dates
}

// is reports whether a date is the one named.
func (d namedDate) is(at time.Time) bool {
	return at.Month() == d.month && at.Day() == d.day && (d.year == 0 || at.Year() == d.year)
}

var (
	saysYesterday = regexp.MustCompile(`(?i)\b(?:yesterday|last night|gestern|ayer|anoche|ieri|ontem)\b|(?:^|\s)hier(?:$|[\s,.!?])|昨日|昨夜`)
	saysOtherDay  = regexp.MustCompile(`(?i)\b(?:today|tonight|tomorrow|heute|morgen|aujourd|demain|hoy|mañana|oggi|domani|hoje|this (?:morning|afternoon|evening))\b|amanhã|今日|明日|(?:mon|tues|wednes|thurs|fri|satur|sun)day`)

	// dayByNumber is a day of the plan, as in "day 4".
	dayByNumber = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:days?|tag|jour|día|dia|giorno) ?\d|\d日目`)

	clockTimes = regexp.MustCompile(`(?i)(?:^|[^\d.,:€$£¥])(?:(\d{1,2})[:h](\d{2})(?: ?([ap])\.?m\b)?|(\d{1,2}) ?([ap])\.?m\b|(\d{1,2}) ?(?:uhr|h|heures)\b|(\d{1,2})時(?:(\d{1,2})分)?)`)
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
	return err == nil && day <= 0 && len(nullAsAbsent(i.After)) == 0 && len(nullAsAbsent(i.Before)) == 0
}

// onDay gives the items of a call that have no day the one the traveler named.
// The tool would choose one.
func onDay(args json.RawMessage, day int) json.RawMessage {
	var call map[string]json.RawMessage
	var items []map[string]json.RawMessage
	if json.Unmarshal(args, &call) != nil || json.Unmarshal(call["items"], &items) != nil {
		return args
	}
	for i, item := range newItems(args) {
		if item.hasNoDay() {
			items[i]["day_number"] = json.RawMessage(strconv.Itoa(day))
		}
	}
	call["items"], _ = json.Marshal(items)
	out, err := json.Marshal(call)
	if err != nil {
		return args
	}
	return out
}
