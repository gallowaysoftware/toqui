package booking

import (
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

// cancelledFlight is a booked flight that a mail said is cancelled, and when
// that was issued, if it is known.
type cancelledFlight struct {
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
	if onOtherDate(l.DepartureTime, c.DepartureTime) {
		return false
	}
	if flightNumber(was) != "" && flightNumber(l) != "" {
		return sameNumber(was, l)
	}
	return c.DepartureAirport != "" && c.ArrivalAirport != "" &&
		sameAirport(c.DepartureAirport, l.DepartureAirport) && sameAirport(c.ArrivalAirport, l.ArrivalAirport)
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
	return cancelMark(b, legs) + withoutMark(b.Title)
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

// cancellations is what of a booking is cancelled now that a mail about it was
// read: for a flight, the booked flights that are; for anything else, that it
// is, in its title.
//
// A mail certainly older than the latest one the booking was taken from cancels
// nothing, as what is booked now came after it. An itinerary certainly issued
// after a cancellation, which still has the flight, takes that back.
func (p ParsedBooking) cancellations(b dbgen.Booking) (title string, flights []cancelledFlight) {
	title, flights = b.Title, cancelledFlights(b)
	mailed, _, _ := flightAsLegs(p.Details, p.DepartureLocation, p.ArrivalLocation)
	mailed[0].DepartureTime = strings.TrimSpace(mailed[0].DepartureTime)
	if mailed[0].DepartureTime == "" {
		mailed[0].DepartureTime = p.StartTime
	}
	if p.MailKind != mailCancellation {
		if from, _, ok := p.issued(); ok && p.MailKind == mailItinerary && b.Type == "flight" && p.Type == "flight" {
			flights = slices.DeleteFunc(flights, func(c cancelledFlight) bool {
				return !c.IssuedAt.IsZero() && from.After(c.IssuedAt) &&
					slices.ContainsFunc(mailed, func(l FlightLeg) bool { return hasTime(l.DepartureTime) && c.is(l) })
			})
		}
		return title, flights
	}
	if p.issuedBefore(b) {
		return title, flights
	}
	if b.Type != "flight" {
		// Any other title is the merge's to give, unless the traveler wrote it.
		if b.EditedByPerson && TransferTrips(b) == nil && Cancelled(dbgen.Booking{Title: p.Title}) && !Cancelled(b) {
			title = cancelledMark + b.Title
		}
		return title, flights
	}
	if p.Type != "flight" || !bookingNamesFlight(b) {
		return title, flights
	}
	booked, _, _ := bookedLegs(b, time.UTC)
	issued, _, _ := p.issued()
	for _, l := range booked {
		if p.cancels(l, booked, mailed) && !LegCancelled(b, l) {
			flights = append(flights, cancelledFlight{l.FlightNumber, l.DepartureAirport, l.ArrivalAirport, l.DepartureTime, issued})
		}
	}
	return title, flights
}

// cancels reports whether a cancellation is of a booked flight. mailed are the
// flights it lists, which may be ones that still go: without word of which are
// cancelled it is only certain where there is one.
func (p ParsedBooking) cancels(l FlightLeg, booked, mailed []FlightLeg) bool {
	on := func(m FlightLeg) bool {
		return cancelledFlight{FlightNumber: m.FlightNumber, DepartureAirport: m.DepartureAirport, ArrivalAirport: m.ArrivalAirport, DepartureTime: m.DepartureTime}.is(l)
	}
	numbered := slices.DeleteFunc(slices.Clone(mailed), func(m FlightLeg) bool { return flightNumber(m) == "" })
	for _, said := range p.CancelledFlights {
		if strings.EqualFold(said, allFlights) {
			// Of flights that are booked, not of others under one code.
			return len(numbered) == 0 || slices.ContainsFunc(numbered, func(m FlightLeg) bool {
				return slices.ContainsFunc(booked, func(b FlightLeg) bool { return sameNumber(m, b) && !onOtherDate(m.DepartureTime, b.DepartureTime) })
			})
		}
		m := FlightLeg{FlightNumber: said}
		if i := slices.IndexFunc(numbered, func(leg FlightLeg) bool { return sameNumber(leg, m) }); i >= 0 {
			m = numbered[i]
		}
		if on(m) {
			return true
		}
	}
	return len(p.CancelledFlights) == 0 && len(mailed) == 1 && (on(mailed[0]) || (len(booked) == 1 && !mailed[0].names()))
}

// cancel writes to the booking a mail is about what the mail says is cancelled.
// The merges leave that out: a flight cancelled is no change to what was booked.
func (s *Service) cancel(ctx context.Context, userID uuid.UUID, parsed *ParsedBooking, result *IngestResult) error {
	for try := 1; ; try++ {
		b := *result.Booking
		title, flights := parsed.cancellations(b)
		if title == b.Title && slices.Equal(flights, cancelledFlights(b)) {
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
