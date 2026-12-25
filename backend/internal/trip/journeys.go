package trip

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// IsJourney reports whether an item is stored as one that takes a traveler
// somewhere. A ride across town is too, and a train saved as an "activity" is
// not.
func IsJourney(it dbgen.ItineraryItem) bool {
	return slices.Contains([]string{"transport", "flight", "train", "bus", "ferry", "cruise", "transfer"}, it.Type.String)
}

// DaysMeet reports whether the two runs of days a swap trades stand side by side.
func DaysMeet(from, to, count int) bool {
	early, late := swapRuns(from, to, count)
	return early.last+1 == late.first
}

type dayRun struct{ first, last, shift int }

// swapRuns are the days a swap moves, as they are before it.
func swapRuns(from, to, count int) (early, late dayRun) {
	early = dayRun{from, from + count - 1, to - from}
	late.first, late.last, late.shift = SwappedDays(from, to, count)
	if late.first < early.first {
		early, late = late, early
	}
	return early, late
}

// JourneysBetween is the caller's answer to a JourneyNeededError: the journeys
// that take the traveler from the one part of the trip to the other, or, with
// Said and no IDs, that there are none.
type JourneysBetween struct {
	Said bool
	IDs  []uuid.UUID
}

// JourneyNeededError is returned for a swap when it cannot be told which of
// Journeys, where its two runs of days meet, goes between them. Blocker is set
// when the caller named one further from the other run and left this one out.
type JourneyNeededError struct {
	FromDay, ToDay, Count int
	Journeys, Plan        []dbgen.ItineraryItem
	Blocker               *dbgen.ItineraryItem
}

func (e *JourneyNeededError) Error() string {
	return fmt.Sprintf("%d journeys stand where the days swapped meet", len(e.Journeys))
}

// keptJourney is a journey to keep on day: after what the day then holds, or
// before it, behind the first ahead booked items.
type keptJourney struct {
	it    *draftItem
	day   int
	last  bool
	ahead int
}

// comesOrGoes is said of a journey into or out of the trip.
var comesOrGoes = regexp.MustCompile(`(?i)\b(?:arrive|arriving|arrival|land|landing|departure|home|airport|flight|fly|flying)\b`)

// linksAt is the journeys that a swap keeps where its two runs of days meet.
// Those that close the earlier run or open the later one may be the train
// between two cities, which stays there, or the ride home from a day trip,
// which goes with its day; nothing stored tells them apart. So one alone counts
// as the link between blocks of days, unless its day holds another journey or
// its title speaks of coming or going, and what is left open is asked. guessed
// is true when nobody said so. Asked at every swap, the model lost the rest of
// the call.
func (d *planDraft) linksAt(from, to, count int, between JourneysBetween) (closing, opening []*draftItem, guessed bool, err error) {
	early, late := swapRuns(from, to, count)
	// With nothing else to trade on one side, the journey is what the swap is for.
	if count < 2 || early.last+1 != late.first || !d.holdsMoreThanJourneys(early) || !d.holdsMoreThanJourneys(late) {
		return nil, nil, false, nil
	}
	closing, opening = d.journeysAtEnd(early.last, true), d.journeysAtEnd(late.first, false)
	met := slices.Concat(closing, opening)
	switch {
	case len(met) == 0:
		return nil, nil, false, nil
	case len(met) == 1 && !d.anotherJourneyOnDayOf(met[0]) && !comesOrGoes.MatchString(met[0].row.Title.String):
		return closing, opening, true, nil
	}
	needed := &JourneyNeededError{FromDay: from, ToDay: to, Count: count, Journeys: draftRows(met), Plan: d.plan()}
	known := func(id uuid.UUID) bool {
		return slices.ContainsFunc(met, func(it *draftItem) bool { return it.row.ID == id })
	}
	for _, id := range between.IDs {
		if !known(id) {
			return nil, nil, false, needed
		}
	}
	if !between.Said {
		return nil, nil, false, needed
	}
	// Those kept reach the other run: with one left out in between, the way
	// back would not find them.
	nearest := func(row []*draftItem) (kept []*draftItem) {
		for i, it := range row {
			switch {
			case !slices.Contains(between.IDs, it.row.ID):
			case len(kept) < i:
				needed.Blocker = &row[len(kept)].row
			default:
				kept = append(kept, it)
			}
		}
		return kept
	}
	slices.Reverse(closing)
	closing = nearest(closing)
	slices.Reverse(closing)
	opening = nearest(opening)
	if needed.Blocker != nil {
		return nil, nil, false, needed
	}
	return closing, opening, false, nil
}

func (d *planDraft) anotherJourneyOnDayOf(it *draftItem) bool {
	return slices.ContainsFunc(d.days[it.day], func(other *draftItem) bool { return other != it && !other.row.BookingID.Valid && IsJourney(other.row) })
}

// keepBetween gives the journeys their places where the runs meet after the
// swap. They take each other's in reverse: the way back begins with the last leg.
func (d *planDraft) keepBetween(from, to, count int, closing, opening []*draftItem) []*keptJourney {
	early, late := swapRuns(from, to, count)
	lateFirst := early.first + early.shift
	var kept []*keptJourney
	for range closing {
		kept = append(kept, &keptJourney{day: lateFirst - 1, last: true})
	}
	for _, it := range opening {
		place := &keptJourney{day: lateFirst}
		if lateFirst == late.first {
			place.ahead = d.bookedAhead(it)
		}
		kept = append(kept, place)
	}
	for i, it := range slices.Concat(closing, opening) {
		kept[len(kept)-1-i].it = it
	}
	return kept
}

func (d *planDraft) bookedAhead(it *draftItem) int {
	n := 0
	for _, other := range d.days[it.day] {
		if other == it {
			break
		}
		if other.row.BookingID.Valid {
			n++
		}
	}
	return n
}

// journeysAtTripEnds is the journeys of those given by among that open the
// first day with anything on it, and those that close the last.
func (d *planDraft) journeysAtTripEnds(among func(*draftItem) bool) (opened, closed []*draftItem) {
	first, last := 0, 0
	for _, day := range d.dayNumbers() {
		if day < 1 || len(d.days[day]) == 0 {
			continue
		}
		if first == 0 {
			first = day
		}
		last = day
	}
	drop := func(it *draftItem) bool { return !among(it) }
	return slices.DeleteFunc(d.journeysAtEnd(first, false), drop), slices.DeleteFunc(d.journeysAtEnd(last, true), drop)
}

func (d *planDraft) holdsMoreThanJourneys(run dayRun) bool {
	for day, items := range d.days {
		if day >= run.first && day <= run.last && slices.ContainsFunc(items, func(it *draftItem) bool {
			return !it.row.BookingID.Valid && !IsJourney(it.row)
		}) {
			return true
		}
	}
	return false
}

// journeysAtEnd is the unbooked journeys, one or several that connect, that
// open the day or close it in the order the app shows. A booked item stays on
// its day in any case: one that is no journey is passed over, and one that is
// ends the row.
func (d *planDraft) journeysAtEnd(day int, last bool) []*draftItem {
	rows := slices.DeleteFunc(InClockOrder(draftRows(d.days[day])), func(it dbgen.ItineraryItem) bool {
		return it.BookingID.Valid && !IsJourney(it)
	})
	if last {
		slices.Reverse(rows)
	}
	var found []*draftItem
	for _, row := range rows {
		if row.BookingID.Valid || !IsJourney(row) {
			break
		}
		found = append(found, d.byID[row.ID])
	}
	if last {
		slices.Reverse(found)
	}
	return found
}
