package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type memberQueries interface {
	ListBookingsForMember(ctx context.Context, arg dbgen.ListBookingsForMemberParams) ([]dbgen.Booking, error)
}

// ForMember lists every booking on a trip for someone on it, and none for
// anyone else. A reservation that several of them imported is there once
// (oncePerReservation). What a mail said stays with the person whose mail it
// was, the free text taken from it included: it can hold card digits and links
// into their account.
func ForMember(ctx context.Context, q memberQueries, readerID, tripID uuid.UUID) ([]dbgen.Booking, error) {
	bookings, err := q.ListBookingsForMember(ctx, dbgen.ListBookingsForMemberParams{
		TripID:   pgtype.UUID{Bytes: tripID, Valid: true},
		ReaderID: readerID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the trip's bookings: %w", err)
	}
	bookings = oncePerReservation(bookings, readerID)
	for i := range bookings {
		bookings[i].Title = ShownTitle(bookings[i])
		if bookings[i].UserID != readerID {
			bookings[i].RawSource = pgtype.Text{}
			bookings[i].DetailsJson = sharedDetails(bookings[i].DetailsJson)
		}
	}
	return bookings, nil
}

// sharedKeys are the fields of the details types but their notes. The parser's
// answer is stored as it came, so it can have keys that none of them has.
var sharedKeys = func() map[string]bool {
	keys := map[string]bool{"trips": true, "properties": true, "nights": true, "check_in_time": true, "check_out_time": true}
	for _, d := range []any{
		FlightDetails{}, FlightLeg{}, HotelDetails{}, CarRentalDetails{}, TrainDetails{}, TourDetails{}, TourStop{},
		ActivityDetails{}, RestaurantDetails{}, FerryDetails{}, BusDetails{}, CruiseDetails{}, TransferDetails{}, TransferTrip{},
	} {
		for f := range reflect.TypeOf(d).NumField() {
			name, _, _ := strings.Cut(reflect.TypeOf(d).Field(f).Tag.Get("json"), ",")
			keys[name] = true
		}
	}
	delete(keys, "notes")
	return keys
}()

func sharedDetails(raw json.RawMessage) json.RawMessage {
	var d map[string]any
	if json.Unmarshal(raw, &d) != nil || d == nil {
		return json.RawMessage("{}")
	}
	keepShared(d)
	out, err := json.Marshal(d)
	if err != nil {
		return json.RawMessage("{}")
	}
	return out
}

func keepShared(v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, inner := range v {
			if !sharedKeys[k] {
				delete(v, k)
				continue
			}
			keepShared(inner)
		}
	case []any:
		for _, inner := range v {
			keepShared(inner)
		}
	}
}
