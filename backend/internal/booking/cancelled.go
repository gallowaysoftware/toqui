package booking

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// The parser is told to start the title of anything cancelled with cancelledMark.
const (
	cancelledMark     = "Cancelled: "
	partCancelledMark = "Part cancelled: "
)

// allFlights is what the parser says for a booking cancelled as a whole.
const allFlights = "all"

// flightList reads a list the parser may give as one string, or as objects.
type flightList []string

func (n *flightList) UnmarshalJSON(raw []byte) error {
	var said any
	if err := json.Unmarshal(raw, &said); err != nil {
		return err
	}
	if one, ok := said.(string); ok {
		said = []any{one}
	}
	list, _ := said.([]any)
	*n = nil
	for _, v := range list {
		if flight, ok := v.(map[string]any); ok {
			v = flight["flight_number"]
		}
		if s, ok := v.(string); ok {
			for part := range strings.SplitSeq(s, ",") {
				if part = strings.TrimSpace(part); part != "" {
					*n = append(*n, part)
				}
			}
		}
	}
	return nil
}

// cancelledFlight is a booked flight that a mail said is cancelled, and the
// latest that can have been issued, if it is known. With All it is whatever
// flights a booking that names none turns out to have.
type cancelledFlight struct {
	All              bool      `json:"all,omitempty"`
	FlightNumber     string    `json:"flight_number,omitempty"`
	DepartureAirport string    `json:"departure_airport,omitempty"`
	ArrivalAirport   string    `json:"arrival_airport,omitempty"`
	DepartureTime    string    `json:"departure_time,omitempty"`
	IssuedAt         time.Time `json:"issued_at,omitzero"`
}

// is reports whether a leg is the cancelled flight: by number, or by route
// where one of the two has none, on the same date. At another hour it still is.
func (c cancelledFlight) is(l FlightLeg) bool {
	was := FlightLeg{FlightNumber: c.FlightNumber}
	if c.All {
		return true
	}
	if onOtherDate(l.DepartureTime, c.DepartureTime) {
		return false
	}
	if flightNumber(was) != "" && flightNumber(l) != "" {
		return sameNumber(was, l)
	}
	return c.DepartureAirport != "" && c.ArrivalAirport != "" &&
		sameAirport(c.DepartureAirport, l.DepartureAirport) && sameAirport(c.ArrivalAirport, l.ArrivalAirport)
}

// equal is == but for the time zone an instant was written in.
func (c cancelledFlight) equal(d cancelledFlight) bool {
	same := c.IssuedAt.Equal(d.IssuedAt)
	c.IssuedAt, d.IssuedAt = time.Time{}, time.Time{}
	return same && c == d
}

func onOtherDate(a, b string) bool {
	at, ok1 := legTime(a)
	bt, ok2 := legTime(b)
	return ok1 && ok2 && civilDate(at) != civilDate(bt)
}

func cancelledFlights(b dbgen.Booking) []cancelledFlight {
	var flights []cancelledFlight
	if b.Type == "flight" && len(b.CancelledFlights) > 0 {
		_ = json.Unmarshal(b.CancelledFlights, &flights)
	}
	return flights
}

// LegCancelled reports whether a mail said that a flight of a booking is
// cancelled.
func LegCancelled(b dbgen.Booking, l FlightLeg) bool {
	return slices.ContainsFunc(cancelledFlights(b), func(c cancelledFlight) bool { return c.is(l) })
}

// cancelMark is what goes ahead of the title of some of a booking's legs.
func cancelMark(b dbgen.Booking, legs []FlightLeg) string {
	flights, off := cancelledFlights(b), 0
	for _, l := range legs {
		if slices.ContainsFunc(flights, func(c cancelledFlight) bool { return c.is(l) }) {
			off++
		}
	}
	switch off {
	case 0:
		return ""
	case len(legs):
		return cancelledMark
	}
	return partCancelledMark
}

// ShownTitle is a booking's title with whether it is cancelled ahead of it,
// which for a flight its stored title does not say.
func ShownTitle(b dbgen.Booking) string {
	if len(cancelledFlights(b)) == 0 {
		return b.Title
	}
	legs, _, _ := bookedLegs(b, time.UTC)
	mark := cancelMark(b, legs)
	if mark == "" && !bookingNamesFlight(b) {
		return b.Title
	}
	return mark + withoutMark(b.Title)
}

func withoutMark(title string) string {
	return strings.TrimPrefix(strings.TrimPrefix(title, partCancelledMark), cancelledMark)
}

// Cancelled reports whether a booking is cancelled, all of it.
func Cancelled(b dbgen.Booking) bool {
	title := strings.ToLower(strings.TrimSpace(ShownTitle(b)))
	return strings.HasPrefix(title, "cancelled:") || strings.HasPrefix(title, "canceled:")
}

// sameCancelled reports whether the same is cancelled of two bookings of the
// same flights, or of anything else.
func sameCancelled(a, b dbgen.Booking) bool {
	if Cancelled(a) != Cancelled(b) {
		return false
	}
	off := func(b dbgen.Booking) (which []bool) {
		legs, _, _ := bookedLegs(b, time.UTC)
		for _, l := range legs {
			which = append(which, LegCancelled(b, l))
		}
		return which
	}
	return a.Type != "flight" || b.Type != "flight" || slices.Equal(off(a), off(b))
}

func titledByPerson(b dbgen.Booking) bool {
	return b.EditedByPerson || slices.Contains(b.EditedFields, "title")
}

// cancellations is what of a booking is cancelled now that a mail about it was
// read: for a flight, the booked flights that are; for anything else, that it
// is, in its title. coded is set where the mail gave the booking its code.
//
// A mail certainly older than the latest one the booking was taken from cancels
// nothing, as what is booked now came after it. An itinerary certainly issued
// after a cancellation, which still has the flight, takes that back, and so does
// one with a new code, a ticket bought since, unless it is certainly older.
func (p ParsedBooking) cancellations(b dbgen.Booking, coded bool) (title string, flights []cancelledFlight) {
	title, flights = b.Title, cancelledFlights(b)
	if b.Type != "flight" {
		// Any other title is the merge's to give, unless the traveler wrote it.
		if p.MailKind == mailCancellation && !p.issuedBefore(b) && titledByPerson(b) && TransferTrips(b) == nil &&
			Cancelled(dbgen.Booking{Title: p.Title}) && !Cancelled(b) {
			title = cancelledMark + withoutMark(b.Title)
			if rides[p.Type] && p.inHoursOf(b).relationTo(b) == partOf {
				title = partCancelledMark + withoutMark(b.Title)
			}
		}
		return title, flights
	}
	from, to, dated := p.issued()
	mailed, _, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	mailed[0].DepartureTime = strings.TrimSpace(mailed[0].DepartureTime)
	if mailed[0].DepartureTime == "" {
		mailed[0].DepartureTime = p.StartTime
	}
	if p.MailKind == mailItinerary && p.Type == "flight" {
		flights = slices.DeleteFunc(flights, func(c cancelledFlight) bool {
			later := dated && !c.IssuedAt.IsZero() && from.After(c.IssuedAt)
			rebooked := coded && (!dated || c.IssuedAt.IsZero() || !to.Before(c.IssuedAt))
			return (later || rebooked) && slices.ContainsFunc(mailed, func(l FlightLeg) bool { return hasTime(l.DepartureTime) && c.is(l) })
		})
	}
	named := bookingNamesFlight(b)
	stored, _, _ := bookedLegs(b, time.UTC)
	if i := slices.IndexFunc(flights, func(c cancelledFlight) bool { return c.All }); i >= 0 && named {
		all := flights[i]
		flights = nil
		for _, l := range stored {
			flights = append(flights, cancelledFlight{FlightNumber: l.FlightNumber, DepartureAirport: l.DepartureAirport, ArrivalAirport: l.ArrivalAirport, DepartureTime: l.DepartureTime, IssuedAt: all.IssuedAt})
		}
	}
	if p.MailKind != mailCancellation || p.Type != "flight" || p.issuedBefore(b) {
		return title, flights
	}
	issued := time.Time{}
	if dated {
		issued = to.UTC()
	}
	if !named {
		return title, p.cancelsUnnamed(flights, issued)
	}
	start, _ := parseBookingTime(p.StartTime, p.Timezone)
	booked, _, _ := bookedLegs(b, start.Location())
	for i, number := range p.cancelledOf(booked, mailed) {
		l := stored[i]
		if number == nil {
			continue
		}
		if had := slices.IndexFunc(flights, func(c cancelledFlight) bool { return c.is(l) }); had >= 0 {
			flights[had].again(issued)
		} else {
			flights = append(flights, cancelledFlight{FlightNumber: cmp.Or(l.FlightNumber, *number), DepartureAirport: l.DepartureAirport, ArrivalAirport: l.ArrivalAirport, DepartureTime: l.DepartureTime, IssuedAt: issued})
		}
	}
	return title, flights
}

// reinstates reports whether a confirmation merged into b, which was cancelled,
// says that it is on again: one issued since, or for another time. Any other
// title goes with the merge, which had merged for it, if any; one a person wrote
// stays, and only loses the mark.
func (p ParsedBooking) reinstates(was, b dbgen.Booking, merged string) bool {
	if b.Type == "flight" || p.MailKind != mailItinerary || b.EditedByPerson || !slices.Contains(b.EditedFields, "title") ||
		merged == "" || withoutMark(merged) != merged {
		return false
	}
	from, _, dated := p.issued()
	later := dated && was.MailIssuedAt.Valid && from.After(was.MailIssuedAt.Time)
	return later || !was.StartTime.Time.Equal(b.StartTime.Time)
}

// cancelsUnnamed is flights with those a mail cancels of a booking whose own
// are still to come.
func (p ParsedBooking) cancelsUnnamed(flights []cancelledFlight, issued time.Time) []cancelledFlight {
	for _, n := range p.CancelledFlights {
		c := cancelledFlight{FlightNumber: n, IssuedAt: issued}
		if strings.EqualFold(n, allFlights) {
			c = cancelledFlight{All: true, IssuedAt: issued}
		}
		if had := slices.IndexFunc(flights, func(had cancelledFlight) bool { return had.All || had.FlightNumber == c.FlightNumber }); had >= 0 {
			flights[had].again(issued)
		} else {
			flights = append(flights, c)
		}
	}
	return flights
}

// again is for a second cancellation of a flight: an itinerary from between the
// two does not take it back.
func (c *cancelledFlight) again(issued time.Time) {
	if !c.IssuedAt.IsZero() && issued.After(c.IssuedAt) {
		c.IssuedAt = issued
	}
}

// cancelledOf says for each booked flight whether a cancellation is of it: nil,
// or the number the mail has for it, "" if none. mailed are the flights it
// lists, which may be ones that still go: without word of which are cancelled
// it is only certain where there is one.
func (p ParsedBooking) cancelledOf(booked, mailed []FlightLeg) []*string {
	off := make([]*string, len(booked))
	add := func(at []int, number string) {
		if len(at) > 1 {
			number = ""
		}
		for _, i := range at {
			off[i] = &number
		}
	}
	everything := make([]int, len(booked))
	for i := range everything {
		everything[i] = i
	}
	numbered := slices.DeleteFunc(slices.Clone(mailed), func(m FlightLeg) bool { return flightNumber(m) == "" })
	for _, said := range p.CancelledFlights {
		if strings.EqualFold(said, allFlights) {
			// Of flights that are booked, not of others under one code.
			if len(numbered) == 0 || slices.ContainsFunc(numbered, func(m FlightLeg) bool { return len(flightsAt(m, booked)) > 0 || soldAsAnother(m, booked) }) {
				add(everything, "")
				for _, m := range numbered {
					if at := flightsAt(m, booked); len(at) == 1 {
						add(at, m.FlightNumber)
					}
				}
			}
			continue
		}
		m := FlightLeg{FlightNumber: said}
		var listed []FlightLeg
		for _, leg := range numbered {
			if sameNumber(leg, m) {
				listed = append(listed, leg)
			}
		}
		if len(listed) == 1 {
			m = listed[0]
		}
		add(flightsAt(m, booked), m.FlightNumber)
	}
	if len(p.CancelledFlights) == 0 && len(mailed) == 1 {
		if len(booked) == 1 && !mailed[0].names() {
			add(everything, "")
		} else {
			add(flightsAt(mailed[0], booked), mailed[0].FlightNumber)
		}
	}
	return off
}

// flightsAt finds the booked flights that one of a mail is: one, or those of a
// connection it sums up; none where a number without a date is on two dates, but
// for a flight that goes on past midnight.
func flightsAt(m FlightLeg, booked []FlightLeg) (at []int) {
	first, journey := 0, make([]int, 0, len(booked))
	for n, j := range FlightJourneys(booked) {
		journey = append(journey, slices.Repeat([]int{n}, len(j))...)
		if len(j) > 1 && sumsUp(m, j) && !onOtherDate(m.DepartureTime, j[0].DepartureTime) &&
			sameAirport(m.DepartureAirport, j[0].DepartureAirport) && sameAirport(m.ArrivalAirport, j[len(j)-1].ArrivalAirport) {
			for i := range j {
				at = append(at, first+i)
			}
		}
		first += len(j)
	}
	if len(at) > 0 {
		return at
	}
	c := cancelledFlight{FlightNumber: m.FlightNumber, DepartureAirport: m.DepartureAirport, ArrivalAirport: m.ArrivalAirport, DepartureTime: m.DepartureTime}
	for i, l := range booked {
		if c.is(l) {
			at = append(at, i)
		}
	}
	for k, i := range at {
		if k == 0 || !onOtherDate(booked[at[k-1]].DepartureTime, booked[i].DepartureTime) {
			continue
		}
		if i != at[k-1]+1 || journey[at[k-1]] != journey[i] || !sameAirport(booked[at[k-1]].ArrivalAirport, booked[i].DepartureAirport) {
			return nil
		}
	}
	return at
}

// soldAsAnother reports whether a flight is a booked one under another
// airline's number: the same way, to the minute.
func soldAsAnother(m FlightLeg, booked []FlightLeg) bool {
	return slices.ContainsFunc(booked, func(l FlightLeg) bool {
		return hasTime(m.DepartureTime) && sameDeparture(m, l) && sameAirport(m.DepartureAirport, l.DepartureAirport) && sameAirport(m.ArrivalAirport, l.ArrivalAirport)
	})
}

// cancel writes to the booking a mail is about what the mail says is cancelled.
// The merges leave that out: a flight cancelled is no change to what was booked.
func (s *Service) cancel(ctx context.Context, userID uuid.UUID, parsed *ParsedBooking, result *IngestResult) error {
	for try := 1; ; try++ {
		b := *result.Booking
		coded := result.previous != nil && codeOf(*result.previous) == "" && codeOf(b) != ""
		title, flights := parsed.cancellations(b, coded)
		if result.previous != nil && parsed.reinstates(*result.previous, b, result.merge.mail.Title) {
			title = withoutMark(b.Title)
		}
		if title == b.Title && slices.EqualFunc(flights, cancelledFlights(b), cancelledFlight.equal) {
			return nil
		}
		if flights == nil {
			flights = []cancelledFlight{}
		}
		raw, err := json.Marshal(flights)
		if err != nil {
			return fmt.Errorf("cancel booking: %w", err)
		}
		written, err := s.queries.SetBookingCancelled(ctx, dbgen.SetBookingCancelledParams{
			ID: b.ID, UserID: userID, Seen: b.UpdatedAt, Title: title, CancelledFlights: raw,
		})
		if err == nil {
			slog.InfoContext(ctx, "booking cancelled", "user_id", userID, "booking_id", b.ID, "type", b.Type, "flights", len(flights))
			result.Booking, result.WasUpdated = &written, result.previous != nil
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) || try == storeTries {
			return fmt.Errorf("cancel booking: %w", err)
		}
		// Changed since it was read, or deleted.
		if written, err = s.queries.GetBookingByID(ctx, dbgen.GetBookingByIDParams{ID: b.ID, UserID: userID}); err != nil {
			return fmt.Errorf("cancel booking: %w", err)
		}
		result.Booking = &written
	}
}
