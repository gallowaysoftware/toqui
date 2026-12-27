package booking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

type planItem struct {
	title string
	// mark is what of title says that it is cancelled.
	mark       string
	start, end pgtype.Timestamptz
	zone       pgtype.Text
	// date is the calendar date the item is placed by; not Valid when the
	// booking does not say, which leaves the item in "Unscheduled".
	date pgtype.Date
}

// planItems returns the items that stand for a booking: the booking itself
// and, for a flight, each later journey of its legs, or for a transfer each
// later trip. Each is dated from the times TripDates reads, so an item is never
// outside the dates its own booking gives the trip.
func planItems(tr dbgen.Trip, b dbgen.Booking) []planItem {
	start, zone := bookingStart(b)
	whole := ""
	if Cancelled(b) {
		whole = cancelledMark
	} else if strings.HasPrefix(b.Title, partCancelledMark) {
		whole = partCancelledMark
	}
	first := planItem{
		title: b.Title,
		mark:  whole,
		start: start,
		end:   b.EndTime,
		zone:  itemTimezone(start.Valid, zone),
		date:  startDate(tr, b),
	}
	if trips := TransferTrips(b); trips != nil {
		titled := func(t TransferTrip) string {
			if title := t.Title(); title != "" {
				return whole + title
			}
			return b.Title
		}
		first.title = titled(trips[0])
		items := []planItem{first}
		for _, t := range trips[1:] {
			it := planItem{title: titled(t), mark: whole}
			if hasTime(t.PickupTime) {
				it.start = bookingTimestamptz(t.PickupTime, b.Timezone.String)
				it.zone = itemTimezone(it.start.Valid, b.Timezone.String)
			}
			if leaves, ok := legTime(t.PickupTime); ok {
				it.date = civilDate(leaves)
			}
			items = append(items, it)
		}
		return items
	}
	if len(cancelledFlights(b)) > 0 {
		b.Title = withoutMark(b.Title)
		first.title = b.Title
	}
	later := LaterJourneys(b)
	if b.Type == "flight" {
		// The booking's end may be its final arrival home, which would
		// stretch the outbound item across the whole trip.
		end, ok := flightEndWithin(start.Time, b.EndTime.Time, start.Valid && b.EndTime.Valid && len(later) == 0)
		first.end = pgtype.Timestamptz{Time: end, Valid: ok}
	}
	if len(later) > 0 && b.Title == flightTitle(FlightLegs(b)) {
		first.title = flightTitle(FlightJourneys(FlightLegs(b))[0])
	}
	if b.Type == "flight" && !Cancelled(dbgen.Booking{Title: b.Title}) {
		legs, _, _ := bookedLegs(b, time.UTC)
		if len(later) > 0 {
			legs = FlightJourneys(FlightLegs(b))[0]
		}
		first.mark = cancelMark(b, legs)
		first.title = first.mark + first.title
	}
	items := []planItem{first}
	for _, j := range later {
		// A split needs a readable departure, so departs is always set here.
		departs, _ := legTime(j[0].DepartureTime)
		instant, hasInstant, _, _ := JourneyDeparture(j)
		items = append(items, planItem{
			title: cancelMark(b, j) + JourneyTitle(j),
			mark:  cancelMark(b, j),
			start: pgtype.Timestamptz{Time: instant, Valid: hasInstant},
			zone:  itemTimezone(hasInstant, j[0].DepartureTimezone),
			date:  civilDate(departs),
		})
	}
	return items
}

// planParts is how many plan items a booking has had made for it: one for each
// of planItems, and none for a flight nobody has named.
func planParts(tr dbgen.Trip, b dbgen.Booking) int {
	if unnamedFlight(b) {
		return 0
	}
	return len(planItems(tr, b))
}

// unnamedFlight reports whether a booking is all there is of a flight whose
// itinerary is still to come: its receipt, say. It says neither which flight
// it is nor when.
func unnamedFlight(b dbgen.Booking) bool {
	return b.Type == "flight" && !b.StartTime.Valid && !bookingNamesFlight(b)
}

// bookingStart is when a booking starts and the zone that is read in: its own
// start, unless its legs say that a flight's is a later leg's. A mail about
// the way home alone used to overwrite it, with no leg changed. A flight with
// no zone of its own is in its first leg's.
func bookingStart(b dbgen.Booking) (pgtype.Timestamptz, string) {
	legs := FlightLegs(b)
	if len(legs) == 0 || !b.StartTime.Valid || !inDepartureOrder(legs) {
		return b.StartTime, b.Timezone.String
	}
	instant, hasInstant, local, ok := JourneyDeparture(legs)
	if !hasInstant {
		instant = local
	}
	if !ok || b.StartTime.Time.Sub(instant) <= maxFlight {
		if _, zoned := LoadZone(b.Timezone.String); !zoned {
			return b.StartTime, legs[0].DepartureTimezone
		}
		return b.StartTime, b.Timezone.String
	}
	return pgtype.Timestamptz{Time: instant, Valid: hasInstant}, legs[0].DepartureTimezone
}

// startDate is the date a booking starts on: for a flight whose legs are in
// order, the date on the ticket of its first departure; otherwise, for a
// booking with a start time, the first date TripDates gives it: its start on
// trip.Clock or, for legs that do not say which is first, the earliest date
// any of them names.
func startDate(tr dbgen.Trip, b dbgen.Booking) pgtype.Date {
	if legs := FlightLegs(b); len(legs) > 0 && inDepartureOrder(legs) {
		if departs, ok := legTime(legs[0].DepartureTime); ok {
			return civilDate(departs)
		}
	}
	if trips := TransferTrips(b); trips != nil {
		if leaves, ok := legTime(trips[0].PickupTime); ok {
			return civilDate(leaves)
		}
	}
	if !b.StartTime.Valid {
		return pgtype.Date{}
	}
	first, _, ok := TripDates(tr, []dbgen.Booking{b})
	return pgtype.Date{Time: first, Valid: ok}
}

func civilDate(t time.Time) pgtype.Date {
	y, m, d := t.Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// itemTimezone is the zone an itinerary item's start time is shown in: NULL
// for an item with no time to show, or a zone this server cannot load.
func itemTimezone(hasTime bool, tz string) pgtype.Text {
	if _, ok := LoadZone(tz); !hasTime || !ok {
		return pgtype.Text{}
	}
	return pgtype.Text{String: strings.TrimSpace(tz), Valid: true}
}

// planBefore is what a booking stood for on the plan before a change to it; its
// zero value is a booking that was not there.
type planBefore struct {
	// of is the booking as it was.
	of    *dbgen.Booking
	parts int
	// titles are the parts', where the change can be to another flight or by a
	// person.
	titles []string
	// marks are what the parts' titles had ahead of them.
	marks []string
	// moved is the part each has become, if not the one it was, and replaced
	// is set where every part is another flight.
	moved    []int
	replaced bool
}

func (w planBefore) became(part int) int {
	if part < len(w.moved) {
		return w.moved[part]
	}
	return part
}

// titled reports whether title is the one the part had before, and not one
// the traveler gave it.
func (w planBefore) titled(title string, part int) bool {
	for old, was := range w.titles {
		if w.became(old) == part && (title == was || withoutAirportCodes(title) == was) {
			return true
		}
	}
	return false
}

// marked is what a part's title had ahead of it before.
func (w planBefore) marked(part int) string {
	for old, mark := range w.marks {
		if w.became(old) == part {
			return mark
		}
	}
	return ""
}

// remarked is a title that is not the booking's to give, the traveler's own or
// from before an edit, with mark on it for was, the one its part had. ok is
// false where it stays as it is: a mark the traveler wrote is theirs.
func remarked(title, was, mark string) (string, bool) {
	// Another request may have marked it since the part was read.
	plain := strings.TrimPrefix(strings.TrimPrefix(title, was), partCancelledMark)
	if mark == was || title == mark+plain || Cancelled(dbgen.Booking{Title: plain}) {
		return "", false
	}
	return mark + plain, true
}

// syncPlanItems brings the plan items that stand for a booking of userID's
// into line with it, under the lock on the trip tr. The booking is read
// again here: one written before the lock was taken may have been written
// again since, or taken off the trip, and then it has no item here to keep.
// The parts it had before are updated, never remade, as the traveler may have
// deleted one on purpose; the others are new and get their items; items for
// journeys the booking no longer has go. An item that says no part of the
// booking, from before parts were kept, is matched to one first
// (matchItems); while one is left that could be any of them, none is made.
func syncPlanItems(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip, userID, id uuid.UUID, had planBefore) error {
	b, err := q.GetBookingByID(ctx, dbgen.GetBookingByIDParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read booking: %w", err)
	}
	bookingID := pgtype.UUID{Bytes: b.ID, Valid: true}
	if b.TripID != (pgtype.UUID{Bytes: tr.ID, Valid: true}) {
		return nil
	}
	linked, err := q.ListBookingItems(ctx, dbgen.ListBookingItemsParams{BookingID: bookingID, TripID: tr.ID})
	if err != nil {
		return fmt.Errorf("list plan items: %w", err)
	}
	if had.of != nil {
		if was, now := itemDescription(*had.of), itemDescription(b); was != now {
			if err := q.DescribeBookingItems(ctx, dbgen.DescribeBookingItemsParams{
				BookingID: bookingID, TripID: tr.ID, Was: was.String, Description: now,
			}); err != nil {
				return fmt.Errorf("describe plan items: %w", err)
			}
		}
	}
	items := planItems(tr, b)
	known := make([]bool, len(items))
	for old := range had.parts {
		if part := had.became(old); part < len(items) {
			known[part] = true
		}
	}
	titles := map[uuid.UUID]pgtype.Text{}
	for i, item := range linked {
		if b.Type == "transfer" && had.parts == 1 && len(linked) == 1 && !item.BookingPart.Valid {
			linked[i].BookingPart = pgtype.Int2{Int16: int16(had.became(0)), Valid: true}
		} else if old := int(item.BookingPart.Int16); item.BookingPart.Valid && old < had.parts {
			linked[i].BookingPart.Int16 = int16(had.became(old))
		}
	}
	matched, unsure := matchItems(tr, b, items, linked, had.parts)
	for part, id := range matched {
		for _, item := range linked {
			if item.ID != id {
				continue
			}
			if had.titled(item.Title.String, part) {
				titles[id] = pgtype.Text{String: items[part].title, Valid: true}
			} else if title, ok := remarked(item.Title.String, had.marked(part), items[part].mark); ok {
				titles[id] = pgtype.Text{String: title, Valid: true}
			}
		}
	}
	kept := make([]uuid.UUID, 0, len(matched))
	for _, item := range matched {
		kept = append(kept, item)
	}
	if err := q.ReleaseBookingItems(ctx, dbgen.ReleaseBookingItemsParams{
		BookingID: bookingID,
		TripID:    tr.ID,
		Parts:     int32(len(items)),
		Kept:      kept,
	}); err != nil {
		return fmt.Errorf("release plan items: %w", err)
	}
	if err := q.DropLostBookingItems(ctx, dbgen.DropLostBookingItemsParams{
		BookingID: bookingID,
		TripID:    tr.ID,
		Parts:     int32(len(items)),
		Kept:      kept,
	}); err != nil {
		return fmt.Errorf("remove plan items: %w", err)
	}
	for part, it := range items {
		day := int32(0)
		if it.date.Valid {
			day = trip.DayNumber(tr, it.date.Time)
		}
		if item, ok := matched[part]; ok {
			if err := q.UpdateBookingItem(ctx, dbgen.UpdateBookingItemParams{
				ID:          item,
				Title:       titles[item],
				BookingPart: pgtype.Int2{Int16: int16(part), Valid: true},
				StartTime:   it.start,
				EndTime:     it.end,
				Timezone:    it.zone,
				BookingDate: it.date,
				DayNumber:   day,
			}); err != nil {
				return fmt.Errorf("update plan item: %w", err)
			}
			continue
		}
		if (known[part] && !had.replaced) || unsure || part >= planParts(tr, b) {
			continue
		}
		// Gated on userID again, whatever the caller checked (#361). Someone
		// who can no longer edit the trip adds nothing to its plan; the items
		// their booking already has still follow it.
		_, err := q.CreateItineraryItemFromBookingForOwnerOrEditor(ctx, dbgen.CreateItineraryItemFromBookingForOwnerOrEditorParams{
			TripID:      tr.ID,
			DayNumber:   pgtype.Int4{Int32: day, Valid: true},
			OrderInDay:  pgtype.Int4{Int32: 0, Valid: true},
			Type:        pgtype.Text{String: ItineraryItemType(b.Type), Valid: true},
			Title:       pgtype.Text{String: it.title, Valid: true},
			Description: itemDescription(b),
			StartTime:   it.start,
			EndTime:     it.end,
			BookingID:   bookingID,
			UserID:      userID,
			Timezone:    it.zone,
			BookingPart: pgtype.Int2{Int16: int16(part), Valid: true},
			BookingDate: it.date,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("create plan item: %w", err)
		}
	}
	return nil
}

// ItineraryItemType maps a booking's stored type string (DB form or proto
// enum name) to the type of the plan items that stand for it. Unknown types
// fall back to "booking".
//
// The double-form switch (DB string + enum name) is defence-in-depth: the DB
// stores the short form ("hotel") but tests and older paths occasionally pass
// the enum name ("BOOKING_TYPE_HOTEL").
func ItineraryItemType(bookingType string) string {
	switch bookingType {
	case "BOOKING_TYPE_FLIGHT", "flight":
		return "flight"
	case "BOOKING_TYPE_HOTEL", "hotel":
		return "hotel"
	case "BOOKING_TYPE_VACATION_RENTAL", "vacation_rental":
		return "vacation_rental"
	case "BOOKING_TYPE_CAR_RENTAL", "car_rental":
		return "car_rental"
	case "BOOKING_TYPE_TOUR", "BOOKING_TYPE_ACTIVITY", "tour", "activity":
		return "activity"
	case "BOOKING_TYPE_RESTAURANT", "restaurant":
		return "restaurant"
	case "BOOKING_TYPE_TRAIN", "train":
		return "train"
	case "BOOKING_TYPE_FERRY", "ferry":
		return "ferry"
	case "BOOKING_TYPE_BUS", "bus":
		return "bus"
	case "BOOKING_TYPE_CRUISE", "cruise":
		return "cruise"
	case "BOOKING_TYPE_TRANSFER", "transfer":
		return "transfer"
	}
	return "booking"
}
