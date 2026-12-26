package booking

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// sameReservation reports whether the bookings of two people are of one
// reservation and say the same of it.
func sameReservation(a, b dbgen.Booking) bool {
	return a.UserID != b.UserID && sameThing(a, b) && sameCancelled(a, b) && sameWhen(a, b)
}

// sameThing is oneReservation that compares the names too where the code and
// the times do not tell: an agency's code is on every tour of a day.
func sameThing(a, b dbgen.Booking) bool {
	if !oneReservation(a, b) {
		return false
	}
	if a.Type == "flight" || (isStay(a) && a.StartTime.Valid) {
		return true
	}
	return (a.Type != "other" && hasHour(a) && hasHour(b)) || sameTitle(a, b)
}

// sameWhen reports whether two bookings are for the same times and, if
// flights, for the same flights.
func sameWhen(a, b dbgen.Booking) bool {
	if a.StartTime.Valid != b.StartTime.Valid {
		return false
	}
	if a.Type == "flight" {
		x, y, ok := flightsOf(a, b)
		return ok && slices.EqualFunc(x, y, func(l, m FlightLeg) bool {
			if l.ArrivalTime == "" || m.ArrivalTime == "" {
				l.ArrivalTime, m.ArrivalTime = "", ""
			}
			return sameTimes(l, m)
		}) && a.StartTime.Time.Equal(b.StartTime.Time)
	}
	if !slices.EqualFunc(TransferTrips(a), TransferTrips(b), func(x, y TransferTrip) bool {
		return sameTimes(FlightLeg{DepartureTime: x.PickupTime}, FlightLeg{DepartureTime: y.PickupTime})
	}) {
		return false
	}
	same := time.Time.Equal
	if isStay(a) {
		// Two mails about a stay may give the check-in hour, or only the date.
		same = func(x, y time.Time) bool {
			return civilDate(inZone(x, a)) == civilDate(inZone(y, b))
		}
	}
	return same(a.StartTime.Time, b.StartTime.Time) &&
		(!a.EndTime.Valid || !b.EndTime.Valid || same(a.EndTime.Time, b.EndTime.Time))
}

func hasHour(b dbgen.Booking) bool {
	at := inZone(b.StartTime.Time, b)
	return b.StartTime.Valid && at.Hour()+at.Minute() > 0
}

// reissues reports whether a booking just made from one mail is a later issue
// of all the flights of another, so that no part of it can be the older.
func reissues(made, was dbgen.Booking) bool {
	if made.UserID == was.UserID || made.Type != "flight" || !oneReservation(made, was) || codeOf(made) == "" || was.EditedByPerson ||
		!made.MailIssuedAt.Valid || !was.MailIssuedAt.Valid || !made.MailIssuedAt.Time.After(was.MailIssuedAt.Time) ||
		!made.StartTime.Valid || (was.EndTime.Valid && !made.EndTime.Valid) {
		return false
	}
	x, y, ok := flightsOf(made, was)
	return ok && allNumbered(x) && allNumbered(y) && !slices.ContainsFunc(x, func(l FlightLeg) bool { return !hasTime(l.DepartureTime) })
}

// cancelsCopy reports whether a booking just made from one mail is another
// person's, but for more of its flights being cancelled.
func cancelsCopy(made, was dbgen.Booking) bool {
	if made.UserID == was.UserID || made.Type != "flight" || codeOf(made) == "" || was.EditedByPerson ||
		!oneReservation(made, was) || !sameWhen(made, was) || sameCancelled(made, was) {
		return false
	}
	legs, _, _ := bookedLegs(was, time.UTC)
	return !slices.ContainsFunc(legs, func(l FlightLeg) bool { return LegCancelled(was, l) && !LegCancelled(made, l) })
}

// takesBack reports whether a booking an itinerary was merged into still has the
// flights that another person's says are cancelled. issued is when it was.
func takesBack(now, shown dbgen.Booking, issued time.Time) bool {
	off := cancelledFlights(shown)
	return now.Type == "flight" && len(off) > 0 && len(cancelledFlights(now)) == 0 && !shown.EditedByPerson &&
		sameThing(now, shown) && sameWhen(now, shown) &&
		!slices.ContainsFunc(off, func(c cancelledFlight) bool {
			return c.IssuedAt.IsZero() || !issued.After(c.IssuedAt)
		})
}

// cancelledBefore reports whether the cancellation a booking was made from is
// certainly older than another's latest mail.
func cancelledBefore(made, was dbgen.Booking) bool {
	return was.MailIssuedAt.Valid && !slices.ContainsFunc(cancelledFlights(made), func(c cancelledFlight) bool {
		return c.IssuedAt.IsZero() || !c.IssuedAt.Before(was.MailIssuedAt.Time)
	})
}

// oneReservation reports whether nothing about two bookings but their times
// and flights says that they are of two reservations. Where neither has a code,
// two people may each have booked, so name and price must agree too.
func oneReservation(a, b dbgen.Booking) bool {
	if codeOf(a) != codeOf(b) || likeType(a.Type) != likeType(b.Type) {
		return false
	}
	return codeOf(a) != "" || (a.StartTime.Valid && sameTitle(a, b) &&
		(!a.PriceCents.Valid || !b.PriceCents.Valid || a.PriceCents == b.PriceCents))
}

func codeOf(b dbgen.Booking) string {
	return strings.ToUpper(strings.Join(strings.Fields(b.ConfirmationCode.String), ""))
}

func likeType(t string) string {
	if like, ok := likeTypes[t]; ok {
		return like
	}
	return t
}

func isStay(b dbgen.Booking) bool { return likeType(b.Type) == "hotel" }

func sameTitle(a, b dbgen.Booking) bool {
	return sameName(ParsedBooking{Title: withoutCode(a.Title, a.ConfirmationCode.String)}, b)
}

func inZone(t time.Time, b dbgen.Booking) time.Time {
	if loc, ok := LoadZone(b.Timezone.String); ok {
		return t.In(loc)
	}
	return t.UTC()
}

// flightsOf is the flights of two bookings, if both name theirs and they are
// the same ones, on whatever dates.
func flightsOf(a, b dbgen.Booking) (x, y []FlightLeg, ok bool) {
	if !bookingNamesFlight(a) || !bookingNamesFlight(b) {
		return nil, nil, false
	}
	x, _, okX := bookedLegs(a, time.UTC)
	y, _, okY := bookedLegs(b, time.UTC)
	return x, y, okX && okY && sameFlights(x, y)
}

// bookingChange is the write a trip's bookings are settled after.
type bookingChange struct {
	// booking is the one written, if one was, and was what it said before, nil
	// if it was not on the trip. Both are also of an import, which is written
	// before the lock on the trip is taken.
	booking uuid.UUID
	was     *dbgen.Booking
	// imported is set for a booking just made from a mail.
	imported bool
	// itinerary is when the itinerary that was merged into it was issued, at the
	// earliest: one that changed nothing leaves the booking's own date.
	itinerary time.Time
	// moved and replaced are planBefore's, of a mail merged into it.
	moved    []int
	replaced bool
}

// copyOf is what a booking is a copy of: nothing, for one that is shown.
type copyOf struct {
	shown    uuid.UUID
	outdated bool
}

// copiesOf says which bookings on a trip are copies of a reservation that
// another one shows. A booking becomes one by saying the same, and stays one
// when the booking shown is then changed by a mail: it is outdated. The date of
// a booking's last mail alone never makes another outdated, as that mail may
// have been about another part of it. A copy that a mail changes takes the
// place of the one shown if it said the same until then. Whatever else is told
// apart is shown apart, and a person's own bookings are never copies of each
// other. before is the bookings by id as they were before the change.
func copiesOf(bookings []dbgen.Booking, before map[uuid.UUID]dbgen.Booking, c bookingChange) map[uuid.UUID]copyOf {
	byID := make(map[uuid.UUID]dbgen.Booking, len(bookings))
	for _, b := range bookings {
		byID[b.ID] = b
	}
	copies := map[uuid.UUID]copyOf{}
	// Of copies whose shown booking is gone, the first that is up to date is
	// shown for the rest.
	heir := map[uuid.UUID]uuid.UUID{}
	for _, b := range bookings {
		gone := uuid.UUID(b.SameAs.Bytes)
		if _, there := byID[gone]; b.SameAs.Valid && !there && !b.Outdated && heir[gone] == uuid.Nil {
			heir[gone] = b.ID
		}
	}
	for _, b := range bookings {
		as := uuid.UUID(b.SameAs.Bytes)
		if _, there := byID[as]; !there {
			as = heir[as]
		}
		if b.SameAs.Valid && as != uuid.Nil && as != b.ID {
			copies[b.ID] = copyOf{as, b.Outdated}
		}
	}
	group := func(shown uuid.UUID) (all []dbgen.Booking) {
		for _, b := range bookings {
			if b.ID == shown || copies[b.ID].shown == shown {
				all = append(all, b)
			}
		}
		return all
	}

	now, there := byID[c.booking]
	if of, isCopy := copies[now.ID]; there && isCopy && takesBack(now, byID[of.shown], c.itinerary) {
		for _, b := range group(of.shown) {
			copies[b.ID] = copyOf{now.ID, true}
		}
		delete(copies, now.ID)
	} else if was, had := before[c.booking]; there && had && says(was, now) {
		// A person's edit, or a code given to one, may tell two apart, and so may
		// a cancellation where no code says that they are one ticket.
		byMail := !now.EditedByPerson && codeOf(was) == codeOf(now) && (codeOf(now) != "" || now.Type != "flight" || sameCancelled(was, now))
		if of, isCopy := copies[now.ID]; isCopy {
			shown := byID[of.shown]
			switch {
			case byMail && !of.outdated && !shown.EditedByPerson && sameReservation(was, shown) &&
				(!now.MailIssuedAt.Valid || !shown.MailIssuedAt.Valid || !now.MailIssuedAt.Time.Before(shown.MailIssuedAt.Time)):
				for _, b := range group(shown.ID) {
					copies[b.ID] = copyOf{now.ID, true}
				}
				delete(copies, now.ID)
			case sameReservation(now, shown):
				copies[now.ID] = copyOf{shown.ID, false}
			default:
				delete(copies, now.ID)
			}
		} else {
			for _, b := range group(now.ID) {
				agrees := sameReservation(b, now)
				if b.ID != now.ID && (byMail || agrees) {
					copies[b.ID] = copyOf{now.ID, !agrees}
				} else {
					delete(copies, b.ID)
				}
			}
		}
	}

	// The one just written comes last, so that the other stays shown.
	order := slices.Clone(bookings)
	slices.SortStableFunc(order, func(a, b dbgen.Booking) int {
		if (a.ID == c.booking) == (b.ID == c.booking) {
			return 0
		}
		if a.ID == c.booking {
			return 1
		}
		return -1
	})
	apart := func(a, b uuid.UUID) bool {
		others := group(b)
		return !slices.ContainsFunc(group(a), func(x dbgen.Booking) bool {
			return slices.ContainsFunc(others, func(y dbgen.Booking) bool { return x.UserID == y.UserID })
		})
	}
	join := func(from, to uuid.UUID, outdated bool) {
		for _, x := range group(from) {
			copies[x.ID] = copyOf{to, outdated || copies[x.ID].outdated}
		}
	}
	for i, b := range order {
		if _, isCopy := copies[b.ID]; isCopy {
			continue
		}
		for _, shown := range order[:i] {
			if _, isCopy := copies[shown.ID]; isCopy || !apart(shown.ID, b.ID) {
				continue
			}
			if sameReservation(shown, b) {
				join(b.ID, shown.ID, false)
				break
			}
			if !c.imported || b.ID != c.booking {
				continue
			}
			cancels := cancelsCopy(b, shown)
			if cancels && cancelledBefore(b, shown) {
				join(b.ID, shown.ID, true)
				break
			}
			if cancels || reissues(b, shown) {
				join(shown.ID, b.ID, true)
			}
		}
	}
	return copies
}

// says reports whether a booking says anything else than it did that every
// copy has to: its code, its flights and times, and what of it is cancelled.
// The rest is worded anew by each mail, but a person may make it another thing.
func says(was, now dbgen.Booking) bool {
	return (now.EditedByPerson && !sameThing(was, now)) || codeOf(was) != codeOf(now) || !sameCancelled(was, now) || !sameWhen(was, now)
}

// settleCopies marks the copies among a trip's bookings after a change to
// them, under the lock on the trip. A reservation has one booking's items on
// the plan: those that were there first, with what the traveler did to them,
// go to whichever booking is shown now. One shown again gets its own.
func settleCopies(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip, before map[uuid.UUID]dbgen.Booking, c bookingChange) error {
	tripID := pgtype.UUID{Bytes: tr.ID, Valid: true}
	bookings, err := q.ListBookingsOfMembers(ctx, tripID)
	if err != nil {
		return fmt.Errorf("list the trip's bookings: %w", err)
	}
	copies := copiesOf(bookings, before, c)
	groups := map[uuid.UUID][]dbgen.Booking{}
	for _, b := range bookings {
		of, isCopy := copies[b.ID]
		if isCopy {
			groups[of.shown] = append(groups[of.shown], b)
		}
		if as := (pgtype.UUID{Bytes: of.shown, Valid: isCopy}); as != b.SameAs || of.outdated != b.Outdated {
			if err := q.SetBookingCopy(ctx, dbgen.SetBookingCopyParams{ID: b.ID, TripID: tripID, SameAs: as, Outdated: of.outdated}); err != nil {
				return fmt.Errorf("mark a copy: %w", err)
			}
		}
	}
	for _, b := range bookings {
		if _, isCopy := copies[b.ID]; isCopy {
			continue
		}
		if err := settleItems(ctx, q, tr, b, groups[b.ID], c); err != nil {
			return err
		}
	}
	return nil
}

func settleItems(ctx context.Context, q *dbgen.Queries, tr dbgen.Trip, shown dbgen.Booking, copies []dbgen.Booking, c bookingChange) error {
	var owner *dbgen.Booking
	tookOver := false
	if len(copies) > 0 {
		for _, b := range append([]dbgen.Booking{shown}, copies...) {
			tookOver = tookOver || (b.ID != shown.ID && !b.SameAs.Valid)
			items, err := q.ListBookingItems(ctx, dbgen.ListBookingItemsParams{BookingID: pgtype.UUID{Bytes: b.ID, Valid: true}, TripID: tr.ID})
			if err != nil {
				return fmt.Errorf("list plan items: %w", err)
			}
			if len(items) > 0 && (owner == nil || owner.ID == c.booking) {
				owner = &b
			}
		}
	}
	for _, b := range append([]dbgen.Booking{shown}, copies...) {
		if owner == nil || b.ID == owner.ID {
			continue
		}
		if err := q.DeleteBookingItems(ctx, dbgen.DeleteBookingItemsParams{BookingID: pgtype.UUID{Bytes: b.ID, Valid: true}, TripID: tr.ID}); err != nil {
			return fmt.Errorf("remove a copy's plan items: %w", err)
		}
	}
	if owner != nil && owner.ID != shown.ID {
		if err := q.MoveBookingItems(ctx, dbgen.MoveBookingItemsParams{FromBooking: owner.ID, ToBooking: shown.ID, TripID: tr.ID}); err != nil {
			return fmt.Errorf("move plan items: %w", err)
		}
		had := planBefore{parts: planParts(tr, *owner)}
		for _, it := range planItems(tr, *owner) {
			had.titles, had.marks = append(had.titles, it.title), append(had.marks, it.mark)
		}
		if shown.ID == c.booking {
			// The two said the same until the mail, so what it did to the one
			// shown it did to these items.
			had.moved, had.replaced = c.moved, c.replaced
		}
		return syncPlanItems(ctx, q, tr, shown.UserID, shown.ID, had)
	}
	if shown.SameAs.Valid && !tookOver {
		return syncPlanItems(ctx, q, tr, shown.UserID, shown.ID, planBefore{})
	}
	return nil
}

// oncePerReservation leaves of each reservation one booking for a reader:
// their own, which has their mail and their seat and which they can change,
// unless it is outdated, or else the one shown. A price only another copy
// of it has is given to it.
func oncePerReservation(bookings []dbgen.Booking, readerID uuid.UUID) []dbgen.Booking {
	of := func(b dbgen.Booking) uuid.UUID {
		if b.SameAs.Valid {
			return b.SameAs.Bytes
		}
		return b.ID
	}
	pick := map[uuid.UUID]dbgen.Booking{}
	for _, b := range bookings {
		// The one shown may be gone with an account.
		if p, ok := pick[of(b)]; !ok || !b.SameAs.Valid || (p.Outdated && !b.Outdated) {
			pick[of(b)] = b
		}
	}
	for _, b := range bookings {
		if b.UserID == readerID && !b.Outdated {
			pick[of(b)] = b
		}
	}
	for _, b := range bookings {
		if p := pick[of(b)]; !p.PriceCents.Valid && b.PriceCents.Valid {
			p.PriceCents, p.Currency = b.PriceCents, b.Currency
			pick[of(b)] = p
		}
	}
	out := make([]dbgen.Booking, 0, len(pick))
	for _, b := range bookings {
		if p := pick[of(b)]; p.ID == b.ID {
			out = append(out, p)
		}
	}
	return out
}
