package booking

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// An item is dated by the same reading of its booking that dates the trip.
func TestPlanItems(t *testing.T) {
	type want struct {
		title, date, start, zone string
		hasEnd                   bool
	}
	lateReturn := []FlightLeg{
		{FlightNumber: "MA 451", DepartureAirport: "YOW", ArrivalAirport: "CUN", DepartureTime: "2027-03-13T06:10:00", ArrivalTime: "2027-03-13T12:40:00", DepartureTimezone: "America/Toronto"},
		{FlightNumber: "MA 1813", DepartureAirport: "CUN", ArrivalAirport: "YOW", DepartureTime: "2027-03-21T23:30:00-05:00", ArrivalTime: "2027-03-22T05:14:00-04:00"},
	}
	roundTrip := flightOf(t, cancunLegs)
	roundTrip.Title = "Ottawa to Cancun"
	roundTrip.StartTime, roundTrip.EndTime, roundTrip.Timezone = at(t, "2027-03-13T11:10:00Z"), at(t, "2027-03-13T17:40:00Z"), zone("America/Toronto")
	offsetReturn := flightOf(t, lateReturn)
	offsetReturn.Title = "Ottawa to Cancun"
	offsetReturn.StartTime, offsetReturn.Timezone = at(t, "2027-03-13T11:10:00Z"), zone("America/Toronto")
	// 23:30 at -04:00 on 10 June is the 11th in UTC, and no zone is named.
	offsetOnly := flightOf(t, []FlightLeg{{DepartureAirport: "YYZ", ArrivalAirport: "CDG", DepartureTime: "2027-06-10T23:30:00-04:00", ArrivalTime: "2027-06-11T12:30:00+02:00"}})
	offsetOnly.Title = "Toronto to Paris"
	offsetOnly.StartTime, offsetOnly.EndTime = at(t, "2027-06-11T03:30:00Z"), at(t, "2027-06-11T10:30:00Z")
	// The stored start disagrees with the ticket: the ticket dates the item, as it dates the trip.
	disagrees := flightOf(t, cancunLegs[:2])
	disagrees.Title = "Ottawa to Cancun"
	disagrees.StartTime, disagrees.EndTime, disagrees.Timezone = at(t, "2027-03-15T11:10:00Z"), at(t, "2027-03-15T17:40:00Z"), zone("America/Toronto")
	// The return is listed first, so the legs do not say which the booking starts with.
	backToFront := flightOf(t, []FlightLeg{cancunLegs[2], cancunLegs[3], cancunLegs[0], cancunLegs[1]})
	backToFront.Title = "Ottawa to Cancun"
	backToFront.StartTime, backToFront.Timezone = at(t, "2027-03-13T11:10:00Z"), zone("America/Toronto")
	noFirstTime := flightOf(t, []FlightLeg{
		{DepartureAirport: "YOW", ArrivalAirport: "YYZ", DepartureTime: "early on the 13th"},
		{DepartureAirport: "YYZ", ArrivalAirport: "CUN", DepartureTime: "2027-03-14T00:30:00", ArrivalTime: "2027-03-14T04:05:00"},
	})
	noFirstTime.Title = "Ottawa to Cancun"
	noFirstTime.StartTime, noFirstTime.Timezone = at(t, "2027-03-13T11:10:00Z"), zone("America/Toronto")
	// No zone anywhere, so no instant: the ticket still says which day.
	noZone := flightOf(t, []FlightLeg{{DepartureAirport: "YOW", ArrivalAirport: "CUN", DepartureTime: "2027-03-13T23:10:00", ArrivalTime: "2027-03-14T04:40:00"}})
	noZone.Title = "Ottawa to Cancun"
	inHalifax := dbgen.Trip{Timezone: pgtype.Text{String: "America/Halifax", Valid: true}}

	for _, tc := range []struct {
		name string
		tr   dbgen.Trip
		b    dbgen.Booking
		want []want
	}{
		{
			name: "an evening start is on its own zone's date, not UTC's",
			b:    dbgen.Booking{Type: "activity", Title: "Dinner cruise", StartTime: at(t, "2027-03-16T03:00:00Z"), EndTime: at(t, "2027-03-16T05:00:00Z"), Timezone: zone("America/Cancun")},
			want: []want{{"Dinner cruise", "2027-03-15", "2027-03-16T03:00:00Z", "America/Cancun", true}},
		},
		{
			name: "its own zone before the trip's",
			tr:   inHalifax,
			b:    dbgen.Booking{Type: "activity", Title: "Night market", StartTime: at(t, "2027-03-16T05:00:00Z"), Timezone: zone("America/Vancouver")},
			want: []want{{"Night market", "2027-03-15", "2027-03-16T05:00:00Z", "America/Vancouver", false}},
		},
		{
			name: "no zone of its own: the trip's",
			tr:   inHalifax,
			b:    dbgen.Booking{Type: "activity", Title: "Dinner cruise", StartTime: at(t, "2027-03-16T02:00:00Z")},
			want: []want{{"Dinner cruise", "2027-03-15", "2027-03-16T02:00:00Z", "", false}},
		},
		{
			name: "no zone anywhere: UTC",
			b:    dbgen.Booking{Type: "activity", Title: "Dinner cruise", StartTime: at(t, "2027-03-16T02:00:00Z")},
			want: []want{{"Dinner cruise", "2027-03-16", "2027-03-16T02:00:00Z", "", false}},
		},
		{
			name: "no start: no date to place it by",
			b:    dbgen.Booking{Type: "transfer", Title: "Private transfer voucher", Timezone: zone("America/Cancun")},
			want: []want{{"Private transfer voucher", "", "", "", false}},
		},
		{
			name: "a round trip: the outbound without the booking's end, and the return",
			b:    roundTrip,
			want: []want{
				{"Ottawa to Cancun", "2027-03-13", "2027-03-13T11:10:00Z", "America/Toronto", false},
				{"Flight Cancun (CUN) → Ottawa (YOW) (MA 1813, MA 468)", "2027-03-21", "2027-03-21T18:55:00Z", "America/Cancun", false},
			},
		},
		{
			name: "a return with an offset and no zone: the date on the ticket",
			b:    offsetReturn,
			want: []want{
				{"Ottawa to Cancun", "2027-03-13", "2027-03-13T11:10:00Z", "America/Toronto", false},
				{"Flight CUN → YOW (MA 1813)", "2027-03-21", "2027-03-22T04:30:00Z", "", false},
			},
		},
		{
			name: "an offset and no zone anywhere: the date on the ticket",
			b:    offsetOnly,
			want: []want{{"Toronto to Paris", "2027-06-10", "2027-06-11T03:30:00Z", "", true}},
		},
		{
			name: "a flight with no zone anywhere has its day and no time",
			b:    noZone,
			want: []want{{"Ottawa to Cancun", "2027-03-13", "", "", false}},
		},
		{
			name: "an end with no start is no date to place it by",
			b:    dbgen.Booking{Type: "hotel", Title: "Hacienda Tres Ceibas", EndTime: at(t, "2027-03-21T16:00:00Z"), Timezone: zone("America/Cancun")},
			want: []want{{"Hacienda Tres Ceibas", "", "", "", true}},
		},
		{
			name: "legs out of order: one item, on the earliest date any leg names",
			b:    backToFront,
			want: []want{{"Ottawa to Cancun", "2027-03-13", "2027-03-13T11:10:00Z", "America/Toronto", false}},
		},
		{
			name: "a first departure that cannot be read: the earliest date any leg names",
			b:    noFirstTime,
			want: []want{{"Ottawa to Cancun", "2027-03-14", "2027-03-13T11:10:00Z", "America/Toronto", false}},
		},
		{
			name: "one way with a connection keeps its end",
			b:    disagrees,
			want: []want{{"Ottawa to Cancun", "2027-03-13", "2027-03-15T11:10:00Z", "America/Toronto", true}},
		},
	} {
		got := planItems(tc.tr, tc.b)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d items, want %d", tc.name, len(got), len(tc.want))
			continue
		}
		for i, w := range tc.want {
			it := got[i]
			date, start := "", ""
			if it.date.Valid {
				date = it.date.Time.Format(time.DateOnly)
			}
			if it.start.Valid {
				start = it.start.Time.UTC().Format(time.RFC3339)
			}
			if it.title != w.title || date != w.date || start != w.start || it.zone.String != w.zone || it.end.Valid != w.hasEnd {
				t.Errorf("%s: item %d = {%q %s start %s zone %q end %v}, want %+v", tc.name, i, it.title, date, start, it.zone.String, it.end.Valid, w)
			}
			if first, last, ok := TripDates(tc.tr, []dbgen.Booking{tc.b}); it.date.Valid && (!ok || it.date.Time.Before(first) || it.date.Time.After(last)) {
				t.Errorf("%s: item %d is on %s, outside the dates its booking gives a trip", tc.name, i, date)
			}
		}
	}
}

func TestItineraryItemType(t *testing.T) {
	tests := []struct {
		bookingType string
		want        string
	}{
		// DB-form strings (the canonical case — booking rows store this form).
		{"flight", "flight"},
		{"hotel", "hotel"},
		{"vacation_rental", "vacation_rental"},
		{"car_rental", "car_rental"},
		{"tour", "activity"},
		{"activity", "activity"},
		{"restaurant", "restaurant"},
		{"train", "train"},
		{"ferry", "ferry"},
		{"bus", "bus"},
		{"cruise", "cruise"},
		{"transfer", "transfer"},
		// Proto enum names (defence-in-depth).
		{"BOOKING_TYPE_FLIGHT", "flight"},
		{"BOOKING_TYPE_HOTEL", "hotel"},
		{"BOOKING_TYPE_VACATION_RENTAL", "vacation_rental"},
		{"BOOKING_TYPE_CAR_RENTAL", "car_rental"},
		{"BOOKING_TYPE_TOUR", "activity"},
		{"BOOKING_TYPE_ACTIVITY", "activity"},
		{"BOOKING_TYPE_RESTAURANT", "restaurant"},
		{"BOOKING_TYPE_TRAIN", "train"},
		{"BOOKING_TYPE_FERRY", "ferry"},
		{"BOOKING_TYPE_BUS", "bus"},
		{"BOOKING_TYPE_CRUISE", "cruise"},
		{"BOOKING_TYPE_TRANSFER", "transfer"},
		// Unknowns fall back to generic "booking".
		{"other", "booking"},
		{"", "booking"},
		{"made_up_type", "booking"},
	}

	for _, tt := range tests {
		t.Run(tt.bookingType, func(t *testing.T) {
			got := ItineraryItemType(tt.bookingType)
			if got != tt.want {
				t.Errorf("ItineraryItemType(%q) = %q, want %q", tt.bookingType, got, tt.want)
			}
		})
	}
}

func TestItemTimezone(t *testing.T) {
	tests := []struct {
		name    string
		hasTime bool
		tz      string
		want    pgtype.Text
	}{
		{"zone of a timed item", true, "America/Cancun", pgtype.Text{String: "America/Cancun", Valid: true}},
		{"no time to show", false, "America/Cancun", pgtype.Text{}},
		{"no zone", true, "", pgtype.Text{}},
		{"server zone", true, "Local", pgtype.Text{}},
		{"not a zone", true, "Cancun time", pgtype.Text{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := itemTimezone(tt.hasTime, tt.tz); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
