package trip

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// LoadZone loads the IANA zone tz. "Local" is refused: it loads as the
// server's own zone, which says nothing about a trip.
func LoadZone(tz string) (*time.Location, bool) {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return nil, false
	}
	loc, err := time.LoadLocation(tz)
	return loc, err == nil
}

// Clock returns the zone a time on the trip is read in: zone when it loads,
// then the trip's own, then UTC.
func Clock(tr dbgen.Trip, zone string) *time.Location {
	for _, tz := range []string{zone, tr.Timezone.String} {
		if loc, ok := LoadZone(tz); ok {
			return loc
		}
	}
	return time.UTC
}

// DayNumber maps the calendar date of local, as read on its own wall clock,
// to a 1-based day of the trip. A trip with no start date, and a date before
// it, give day 1.
func DayNumber(tr dbgen.Trip, local time.Time) int32 {
	if !tr.StartDate.Valid {
		return 1
	}
	return max(1, daysBetween(tr.StartDate.Time, local)+1)
}

// daysBetween counts the calendar days from one date to another, each read
// on its own wall clock.
func daysBetween(from, to time.Time) int32 {
	fy, fm, fd := from.Date()
	ty, tm, td := to.Date()
	// Both dates re-anchored in one location, so the subtraction counts
	// whole days across a DST change.
	fromDay := time.Date(fy, fm, fd, 0, 0, 0, 0, time.UTC)
	toDay := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
	return int32(toDay.Sub(fromDay) / (24 * time.Hour))
}

// MaxFollowedDays is the longest a trip's dates may run and still be taken
// from its bookings. A judgement: a longer span is likelier two trips in one,
// or a year read wrong, than one trip.
const MaxFollowedDays = 60

// DatesFollowBookings reports whether the trip's dates are its bookings' to
// set: it is being planned or is under way, and it has no date, or has only
// ever had theirs. One date alone, or any a person has changed, are that
// person's; a trip that is over keeps the dates it had.
func DatesFollowBookings(tr dbgen.Trip) bool {
	if tr.Status != "planning" && tr.Status != "active" {
		return false
	}
	return tr.DatesFromBookings || (!tr.StartDate.Valid && !tr.EndDate.Valid)
}

// FollowBookings is what follows on a trip from one of its bookings being
// added, changed or removed, or from a change in who can edit it, in one
// transaction under the trip's lock: change makes that write, where it is
// not made already, and puts a booking's items on the plan, then, where
// DatesFollowBookings, the trip takes its dates from the bookings of those
// who can edit it, as datesOf reads them (followDates).
//
// It checks no access and neither does LockTrip: change must, or the caller
// before it, and a change that fails rolls everything back.
func (s *Service) FollowBookings(
	ctx context.Context, tripID uuid.UUID,
	change func(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error,
	datesOf func(tr dbgen.Trip, bookings []dbgen.ListBookingTimesOfTripRow) (first, last time.Time, ok bool),
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := s.queries.WithTx(tx)

	tr, err := qtx.LockTrip(ctx, tripID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTripNotFound
	}
	if err != nil {
		return fmt.Errorf("lock trip: %w", err)
	}
	if err := change(ctx, qtx, tr); err != nil {
		return err
	}
	if DatesFollowBookings(tr) {
		bookings, err := qtx.ListBookingTimesOfTrip(ctx, pgtype.UUID{Bytes: tripID, Valid: true})
		if err != nil {
			return fmt.Errorf("list booking times: %w", err)
		}
		first, last, counted := datesOf(tr, bookings)
		if !counted {
			err = clearDates(ctx, qtx, tr)
		} else {
			err = followDates(ctx, qtx, tr, first, last)
		}
		if err != nil {
			return err
		}
	}
	if err := numberDays(ctx, qtx, tr); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// numberDays numbers the items of each day 1..n, as a plan edit leaves them,
// in the order they are shown in. A booked item at position 0, the mark of one
// new to its day, goes after the last item that starts no later than it does,
// or first.
func numberDays(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
	items, err := q.ListItineraryItemsByTrip(ctx, tr.ID)
	if err != nil {
		return fmt.Errorf("list itinerary: %w", err)
	}
	days := make(map[int32][]dbgen.ItineraryItem)
	var arrived []dbgen.ItineraryItem
	for _, it := range items {
		switch {
		case it.DayNumber.Int32 < 1:
		case it.BookingID.Valid && it.OrderInDay.Int32 == 0:
			arrived = append(arrived, it)
		default:
			days[it.DayNumber.Int32] = append(days[it.DayNumber.Int32], it)
		}
	}
	for _, it := range arrived {
		day, at := days[it.DayNumber.Int32], 0
		for i, other := range day {
			if startsBy(tr, other, it) {
				at = i + 1
			}
		}
		days[it.DayNumber.Int32] = slices.Insert(day, at, it)
	}
	params := dbgen.PlaceItineraryItemsParams{TripID: tr.ID}
	for number, day := range days {
		for i, it := range day {
			if it.OrderInDay.Int32 == int32(i+1) {
				continue
			}
			params.Ids = append(params.Ids, it.ID)
			params.DayNumbers = append(params.DayNumbers, number)
			params.Orders = append(params.Orders, int32(i+1))
		}
	}
	if len(params.Ids) == 0 {
		return nil
	}
	if _, err := q.PlaceItineraryItems(ctx, params); err != nil {
		return fmt.Errorf("number plan days: %w", err)
	}
	return nil
}

// startsBy reports whether other is known to start no later than it: by the
// instant where both have one, else by the clock at the place.
func startsBy(tr dbgen.Trip, other, it dbgen.ItineraryItem) bool {
	if other.StartTime.Valid && it.StartTime.Valid {
		return !other.StartTime.Time.After(it.StartTime.Time)
	}
	theirs, own := ItemTimes(tr, other).Start, ItemTimes(tr, it).Start
	return theirs.Valid() && own.Valid() && theirs.Minute() <= own.Minute()
}

// clearDates takes back the dates of a trip none of whose bookings count any
// longer: they were the bookings' and nothing gives them now. The plan keeps
// the day numbers it has, and a booked item is on day 1 as on any trip with
// no start.
func clearDates(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip) error {
	if !tr.StartDate.Valid && !tr.EndDate.Valid {
		return nil
	}
	if err := q.ClearTripDatesFromBookings(ctx, tr.ID); err != nil {
		return fmt.Errorf("clear trip dates: %w", err)
	}
	if err := q.RedayBookedItems(ctx, dbgen.RedayBookedItemsParams{TripID: tr.ID}); err != nil {
		return fmt.Errorf("move booked items: %w", err)
	}
	return nil
}

// followDates gives the trip the dates its bookings span, first to last,
// fitted to its plan (datesWithPlan), and puts every item on its day under
// them. Bookings that span more than MaxFollowedDays move nothing.
func followDates(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip, first, last time.Time) error {
	if daysBetween(first, last) > MaxFollowedDays {
		return nil
	}
	plan, err := q.PlanDayBounds(ctx, tr.ID)
	if err != nil {
		return fmt.Errorf("read plan days: %w", err)
	}
	start, end, shift := datesWithPlan(tr, first, last, plan.FirstDay, plan.LastDay)
	if sameDate(tr.StartDate, start) && sameDate(tr.EndDate, end) {
		return nil
	}
	if _, err := q.SetTripDatesFromBookings(ctx, dbgen.SetTripDatesFromBookingsParams{
		ID:        tr.ID,
		StartDate: pgtype.Date{Time: start, Valid: true},
		EndDate:   pgtype.Date{Time: end, Valid: true},
	}); err != nil {
		return fmt.Errorf("set trip dates: %w", err)
	}
	if sameDate(tr.StartDate, start) {
		return nil
	}
	if shift != 0 {
		lowest, err := q.ShiftPlanDays(ctx, dbgen.ShiftPlanDaysParams{TripID: tr.ID, Days: shift})
		if err != nil {
			return fmt.Errorf("shift plan days: %w", err)
		}
		if lowest < 1 {
			// An item put on an earlier day since the plan was read.
			return fmt.Errorf("shift plan days: an item would land on day %d", lowest)
		}
	}
	return redayBookedItems(ctx, q, tr, start, shift)
}

// datesWithPlan fits a trip's plan, the items no booking places, on days
// firstDay to lastDay (0 for none), to the dates first to last its bookings
// span. The bookings are the facts and the plan gives way to them.
//
// On a trip that has a start the plan has calendar dates. It keeps them, the
// trip's dates widening to cover them, where that still runs no longer than
// MaxFollowedDays: shift is how far its day numbers then move, and since the
// start goes no later than its first day, none goes below day 1. A plan that
// would not fit that way keeps its day numbers instead and is counted from
// the new start, as is the plan of a trip that had no start. Either way the
// end reaches its last day where that fits.
func datesWithPlan(tr dbgen.Trip, first, last time.Time, firstDay, lastDay int32) (start, end time.Time, shift int32) {
	if lastDay < 1 {
		return first, last, 0
	}
	if tr.StartDate.Valid {
		start, end = first, last
		if d := tr.StartDate.Time.AddDate(0, 0, int(firstDay)-1); d.Before(start) {
			start = d
		}
		if d := tr.StartDate.Time.AddDate(0, 0, int(lastDay)-1); d.After(end) {
			end = d
		}
		if daysBetween(start, end) <= MaxFollowedDays {
			return start, end, daysBetween(start, tr.StartDate.Time)
		}
	}
	end = last
	if d := first.AddDate(0, 0, int(lastDay)-1); d.After(end) && daysBetween(first, d) <= MaxFollowedDays {
		end = d
	}
	return first, end, 0
}

// redayBookedItems puts the items that stand for bookings on their days under
// the trip's new start: by its date each one that has it, and on the calendar
// date it is shown on each one from before those were kept. A trip that had no
// start showed it on none, and a start that moves further than any trip runs
// was a wrong one: either leaves that item the day number it has. planShift is
// how far the plan's day numbers have moved.
func redayBookedItems(ctx context.Context, q *dbgen.Queries, before dbgen.Trip, start time.Time, planShift int32) error {
	if err := q.RedayBookedItems(ctx, dbgen.RedayBookedItemsParams{TripID: before.ID, StartDate: &start, PlanShift: planShift}); err != nil {
		return fmt.Errorf("move booked items: %w", err)
	}
	if !before.StartDate.Valid {
		return nil
	}
	earlier := daysBetween(start, before.StartDate.Time)
	if max(earlier, -earlier) > MaxFollowedDays {
		return nil
	}
	if err := q.KeepUnplacedItems(ctx, dbgen.KeepUnplacedItemsParams{TripID: before.ID, Days: earlier, PlanShift: planShift}); err != nil {
		return fmt.Errorf("move items of bookings with no date kept: %w", err)
	}
	return nil
}

func sameDate(d pgtype.Date, t time.Time) bool {
	return d.Valid && daysBetween(d.Time, t) == 0
}

// updateStartDate saves a person's update that names a start date and, when
// that changes the trip's, puts each booked item on the day its own date now
// gives. The plan keeps its day numbers: the person is moving the trip, and
// their plan moves with it. The row lock keeps the comparison true against a
// concurrent update.
func (s *Service) updateStartDate(ctx context.Context, params dbgen.UpdateTripParams) (*dbgen.Trip, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := s.queries.WithTx(tx)

	before, err := qtx.LockTrip(ctx, params.ID)
	if err != nil {
		return nil, fmt.Errorf("update trip: %w", err)
	}
	updated, err := qtx.UpdateTrip(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("update trip: %w", err)
	}
	if !sameDate(before.StartDate, updated.StartDate.Time) {
		if err := redayBookedItems(ctx, qtx, before, updated.StartDate.Time, 0); err != nil {
			return nil, err
		}
		if err := numberDays(ctx, qtx, updated); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return &updated, nil
}
