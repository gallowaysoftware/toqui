package booking

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestReinstates(t *testing.T) {
	at := func(day int) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: time.Date(2027, 3, day, 9, 0, 0, 0, time.UTC), Valid: true}
	}
	was := dbgen.Booking{Type: "train", Title: "Part cancelled: My trains", EditedFields: []string{"title"}, StartTime: at(14), MailIssuedAt: at(2)}
	moved, closed, unnamed := was, was, was
	moved.StartTime, closed.EditedByPerson, unnamed.EditedFields = at(15), true, nil
	for _, tc := range []struct {
		name, kind, issued, title string
		now                       dbgen.Booking
		want                      bool
	}{
		{"issued since", mailItinerary, "2027-03-03", "Trains", was, true},
		{"for another day", mailItinerary, "", "Trains", moved, true},
		{"the same again", mailItinerary, "", "Trains", was, false},
		{"issued before", mailItinerary, "2027-03-01", "Trains", was, false},
		{"one that gives no title", mailItinerary, "2027-03-03", "", was, false},
		{"cancelled still", mailItinerary, "2027-03-03", "Cancelled: Trains", was, false},
		{"a notice", mailNotice, "2027-03-03", "Trains", was, false},
		{"closed by hand", mailItinerary, "2027-03-03", "Trains", closed, false},
		{"titled by its mails", mailItinerary, "2027-03-03", "Trains", unnamed, false},
	} {
		if got := (ParsedBooking{MailKind: tc.kind, IssuedAt: tc.issued}).reinstates(was, tc.now, tc.title); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
