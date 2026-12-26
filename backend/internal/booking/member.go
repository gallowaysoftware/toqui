package booking

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type memberQueries interface {
	ListBookingsForMember(ctx context.Context, arg dbgen.ListBookingsForMemberParams) ([]dbgen.Booking, error)
}

// ForMember lists every booking on a trip for someone on it, and none for
// anyone else. What a mail said stays with the person whose mail it was: it can
// hold card digits and links into their account.
func ForMember(ctx context.Context, q memberQueries, readerID, tripID uuid.UUID) ([]dbgen.Booking, error) {
	bookings, err := q.ListBookingsForMember(ctx, dbgen.ListBookingsForMemberParams{
		TripID:   pgtype.UUID{Bytes: tripID, Valid: true},
		ReaderID: readerID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the trip's bookings: %w", err)
	}
	for i := range bookings {
		if bookings[i].UserID != readerID {
			bookings[i].RawSource = pgtype.Text{}
		}
	}
	return bookings, nil
}
