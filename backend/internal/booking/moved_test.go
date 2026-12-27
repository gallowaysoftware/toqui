package booking

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// walkAs is a tour from 15:00 to 17:00 in Reykjavik.
func walkAs(bookingType string) dbgen.Booking {
	at := time.Date(2027, 3, 15, 15, 0, 0, 0, time.UTC)
	return dbgen.Booking{
		Type: bookingType, Title: "Night photography walk", ConfirmationCode: pgtype.Text{String: "ADAH5B2U", Valid: true},
		StartTime: pgtype.Timestamptz{Time: at, Valid: true}, EndTime: pgtype.Timestamptz{Time: at.Add(2 * time.Hour), Valid: true},
		Timezone: pgtype.Text{String: "Atlantic/Reykjavik", Valid: true}, DetailsJson: []byte(`{}`),
	}
}

func TestZoned_NewsThatNamesNoPlaceKeepsTheBookingsClock(t *testing.T) {
	tr := dbgen.Trip{Timezone: pgtype.Text{String: "Atlantic/Reykjavik", Valid: true}}
	for _, tc := range []struct {
		name, text, place, address string
		want                       string
	}{
		{"no place", "Date: 2027-03-15 Time (NEW): 16:00", "", "", "2027-03-15T16:00:00Z"},
		{"a place that is not in the mail", "Time (NEW): 16:00", "Stockholm", "", "2027-03-15T16:00:00Z"},
		{"a place in the mail", "Now in STOCKHOLM, 16:00", "Stockholm", "", "2027-03-15T15:00:00Z"},
		{"with its accents", "Nu i Malmö, 16:00", "Malmo", "", "2027-03-15T15:00:00Z"},
		{"only its name", "Night photography walk, 16:00", "Night photography walk", "Night Photography Walk", "2027-03-15T16:00:00Z"},
		{"in lower case, as a word", "Questions? Contact us. 16:00", "US", "", "2027-03-15T16:00:00Z"},
		{"in capitals", "Now in the UK, 16:00", "UK", "", "2027-03-15T15:00:00Z"},
		{"within another word", "Open from eleven, 16:00", "Rome", "", "2027-03-15T16:00:00Z"},
		{"in a script with no spaces", "集合場所は東京駅です 16:00", "東京", "", "2027-03-15T15:00:00Z"},
		{"its name and a word more", "Night photography walk deluxe, 16:00", "Night photography walk deluxe", "", "2027-03-15T16:00:00Z"},
		{"a spot", "Main entrance, 16:00", "", "Main entrance", "2027-03-15T16:00:00Z"},
		{"in Korean", "서울역에서 만나요 16:00", "서울", "", "2027-03-15T15:00:00Z"},
		{"the same place in French", "Lieu inchangé, 16:00", "", "Lieu inchangé", "2027-03-15T16:00:00Z"},
		{"the same place", "Place: same as before, 16:00", "", "same as before", "2027-03-15T16:00:00Z"},
		{"an address", "Drottninggatan 1, 16:00", "", "Drottninggatan 1", "2027-03-15T15:00:00Z"},
	} {
		p := ParsedBooking{Type: "tour", Title: "Night photography walk", MailKind: mailNotice, StartTime: "2027-03-15T16:00", Timezone: "Europe/Stockholm", ZonePlace: tc.place, Address: tc.address, text: tc.text}
		p.zoned(tr)
		m := p.mergeInto(walkAs("tour"), sameThingNamed, "").mail
		if got := bookingTimestamptz(m.StartTime, m.Timezone); got.Time.UTC().Format(time.RFC3339) != tc.want {
			t.Errorf("%s: starts %s, want %s", tc.name, got.Time.UTC(), tc.want)
		}
	}
	p := ParsedBooking{Type: "tour", MailKind: mailNotice, StartTime: "2027-03-15T16:00", Timezone: "Europe/Stockholm"}
	if p.zoned(dbgen.Trip{}); p.Timezone != "Europe/Stockholm" || !p.guessed {
		t.Errorf("on a trip with no zone: %q, guessed %v", p.Timezone, p.guessed)
	}
}

func TestEndsLater(t *testing.T) {
	start := pgtype.Timestamptz{Time: time.Date(2027, 3, 16, 9, 30, 0, 0, time.UTC), Valid: true}
	for bookingType, want := range map[string]string{"tour": "2027-03-16T11:30:00Z", "activity": "2027-03-16T11:30:00Z", "hotel": "", "train": "", "cruise": ""} {
		got := ""
		if end := endsLater(walkAs(bookingType), start); end.Valid {
			got = end.Time.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("%s ends %q, want %q", bookingType, got, want)
		}
	}
	rome := func(from, to, at string) string {
		stamp := func(s string) pgtype.Timestamptz { return bookingTimestamptz(s, "Europe/Rome") }
		b := dbgen.Booking{Type: "tour", StartTime: stamp(from), EndTime: stamp(to), Timezone: pgtype.Text{String: "Europe/Rome", Valid: true}}
		if end := endsLater(b, stamp(at)); end.Valid {
			loc, _ := LoadZone("Europe/Rome")
			return end.Time.In(loc).Format("2006-01-02T15:04")
		}
		return ""
	}
	for _, tc := range [][4]string{
		{"2027-03-27T09:00", "2027-03-28T17:00", "2027-04-03T09:00", "2027-04-04T17:00"}, // over the change of the clocks
		{"2027-03-15", "2027-03-15T17:00", "2027-03-15T08:30", ""},
		{"2027-03-15T14:30", "2027-03-15", "2027-03-16T09:00", ""},
		{"2027-03-15T09:00", "2027-03-18T17:00", "2027-03-17T08:00", ""},
		{"2027-03-15T14:30", "2027-03-15T18:30", "2027-03-15T16:00", "2027-03-15T20:00"},
	} {
		if got := rome(tc[0], tc[1], tc[2]); got != tc[3] {
			t.Errorf("%s to %s, moved to %s, ends %q, want %q", tc[0], tc[1], tc[2], got, tc[3])
		}
	}
	if b := walkAs("tour"); endsLater(b, b.StartTime).Valid {
		t.Error("one that is not moved has a new end")
	}
}

// The booking's zone was a guess, and the mail has the real one.
func TestOnClockOf_ATourMovedTakesAsLong(t *testing.T) {
	b := walkAs("tour")
	b.ZoneGuessed = true
	p := ParsedBooking{Type: "tour", Title: b.Title, MailKind: mailNotice, StartTime: "2027-03-15T10:00", Timezone: "Asia/Tokyo"}
	if m := p.mergeInto(b, sameThingNamed, "").mail; m.EndTime != "2027-03-15T12:00:00+09:00" {
		t.Errorf("ends %s", m.EndTime)
	}
}

func TestPricedAsIn(t *testing.T) {
	rides := 0
	ride := func(price amount, currency string) ParsedBooking {
		rides++
		p := ParsedBooking{
			Type: "train", Title: "Train", Price: price, Currency: currency, StartTime: time.Date(2027, 3, rides, 9, 0, 0, 0, time.UTC).Format("2006-01-02T15:04"),
			DepartureLocation: "Seoul", ArrivalLocation: "Busan",
		}
		p.tidy()
		return p
	}
	for _, tc := range []struct {
		name, text   string
		first, other ParsedBooking
		want         [2]int64
	}{
		{"added up", "Total: 120,900 KRW ... Total: 120,500 KRW", ride("241400", "KRW"), ride("120500", "KRW"), [2]int64{120900, 120500}},
		{"each its own", "Total 120,900 KRW, 120,500 KRW", ride("120900", "KRW"), ride("120500", "KRW"), [2]int64{120900, 120500}},
		{"a total that is there", "EUR 40.00, EUR 60.00, total EUR 100.00", ride("100", "EUR"), ride("60", "EUR"), [2]int64{10000, 6000}},
		{"one that nothing explains", "EUR 60.00", ride("100", "EUR"), ride("60", "EUR"), [2]int64{10000, 6000}},
		{"another currency", "EUR 40.00, CHF 60.00", ride("100", "EUR"), ride("60", "CHF"), [2]int64{10000, 6000}},
		{"one with none", "EUR 100.00", ride("100", "EUR"), ride("", "EUR"), [2]int64{10000, 0}},
		{"thousands with dots", "₫2.814.400 and ₫3.052.400", ride("2814.4", "VND"), ride("3052.4", "VND"), [2]int64{2814400, 3052400}},
		{"and in hundredths", "Rp 2.854.100 / Rp 2.234.500", ride("2854.1", "IDR"), ride("2234.5", "IDR"), [2]int64{285410000, 223450000}},
		{"points", "Total $45.5. You earned 45,500 points. $12.00", ride("45.5", "USD"), ride("12", "USD"), [2]int64{4550, 1200}},
		{"three digits after a dot", "KWD 12.500", ride("12.5", "KWD"), ride("", "KWD"), [2]int64{1250, 0}},
	} {
		p := tc.first
		p.AlsoBooked, p.text = furtherBookings{tc.other}, tc.text
		all := p.each()
		if len(all) != 2 {
			t.Fatalf("%s: %d bookings", tc.name, len(all))
		}
		if got := [2]int64{all[0].PriceCents, all[1].PriceCents}; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTypedAs(t *testing.T) {
	news := ParsedBooking{Type: "activity", Title: "Night photography walk", MailKind: mailNotice}
	other := walkAs("tour")
	other.Title = "Harbour cruise"
	for _, tc := range []struct {
		name   string
		change func(*ParsedBooking)
		booked []dbgen.Booking
		want   string
	}{
		{"a tour", func(*ParsedBooking) {}, []dbgen.Booking{other, walkAs("tour")}, "tour"},
		{"another tour", func(*ParsedBooking) {}, []dbgen.Booking{other}, "activity"},
		{"under another code", func(p *ParsedBooking) { p.ConfirmationCode = "XX1" }, []dbgen.Booking{walkAs("tour")}, "activity"},
		{"a confirmation", func(p *ParsedBooking) { p.MailKind = mailItinerary }, []dbgen.Booking{walkAs("tour")}, "activity"},
		{"both booked", func(*ParsedBooking) {}, []dbgen.Booking{walkAs("tour"), walkAs("activity")}, "activity"},
		{"a hotel", func(*ParsedBooking) {}, []dbgen.Booking{walkAs("hotel")}, "activity"},
	} {
		p := news
		if tc.change(&p); p.Type != "activity" {
			t.Fatal("changed")
		}
		if p.typedAs(tc.booked); p.Type != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, p.Type, tc.want)
		}
	}
}

func TestZoned_NewsOfARideThatNamesNoPlace(t *testing.T) {
	athens := dbgen.Trip{Timezone: pgtype.Text{String: "Europe/Athens", Valid: true}}
	ferry := ParsedBooking{Type: "ferry", MailKind: mailNotice, StartTime: "2027-06-02T10:00", EndTime: "2027-06-02T14:30", EndTimezone: "Europe/London"}
	if ferry.zoned(athens); ferry.EndTimezone != "" || ferry.Timezone != "Europe/Athens" || !ferry.guessed {
		t.Errorf("a ferry: from %q to %q", ferry.Timezone, ferry.EndTimezone)
	}
	driver := ParsedBooking{Type: "transfer", MailKind: mailNotice, StartTime: "2027-03-15T09:00", Timezone: "Europe/London", Details: []byte(`{"pickup_location":"Hotel lobby"}`)}
	for _, zone := range []string{"Europe/London", ""} {
		driver.Timezone = zone
		if driver.zoned(athens); driver.Timezone != "Europe/Athens" || driver.guessed {
			t.Errorf("a transfer not booked yet: %q", driver.Timezone)
		}
	}
	tour := ParsedBooking{Type: "tour", MailKind: mailNotice, StartTime: "2027-03-15T09:00", Timezone: "Europe/London", Details: []byte(`{"meeting_point":"Terminal 2, hotel pickup"}`)}
	if tour.zoned(athens); tour.Timezone != "Europe/Athens" {
		t.Errorf("a meeting point: %q", tour.Timezone)
	}
	rental := ParsedBooking{Type: "car_rental", MailKind: mailNotice, StartTime: "2027-05-11T09:00", Timezone: "America/New_York", EndTimezone: "America/Chicago", Details: []byte(`{"pickup_location":"JFK Airport"}`)}
	if rental.zoned(athens); rental.Timezone != "America/New_York" || rental.EndTimezone != "America/Chicago" {
		t.Errorf("a rental that names its pickup: from %q to %q", rental.Timezone, rental.EndTimezone)
	}
	returned := ParsedBooking{Type: "car_rental", MailKind: mailNotice, EndTime: "2027-05-20T18:00", EndTimezone: "America/New_York", Details: []byte(`{"dropoff_location":"JFK Airport"}`)}
	if returned.zoned(athens); returned.EndTimezone != "America/New_York" {
		t.Errorf("a rental that names its return alone ends in %q", returned.EndTimezone)
	}
}

func TestMergeTransfer_NewsWithAFurtherTripAndNoPlaceKeepsTheClock(t *testing.T) {
	booked := dbgen.Booking{
		Type: "transfer", Title: "Transfer", Timezone: pgtype.Text{String: "Asia/Tokyo", Valid: true}, StartTime: bookingTimestamptz("2027-05-10T08:00", "Asia/Tokyo"),
		DetailsJson: []byte(`{"pickup_location":"Haneda Airport","dropoff_location":"Hotel Gracery","pickup_time":"2027-05-10T08:00","flight_number":"NH106"}`),
	}
	for _, zone := range []string{"", "Europe/London"} {
		p := ParsedBooking{
			Type: "transfer", Title: "Transfer", MailKind: mailNotice, StartTime: "2027-05-10T09:00", Timezone: zone,
			Details: []byte(`{"trips":[{"pickup_time":"2027-05-10T09:00","flight_number":"NH106"},{"pickup_time":"2027-05-14T11:00","flight_number":"NH107"}]}`),
		}
		p.zoned(dbgen.Trip{Timezone: pgtype.Text{String: "Europe/Rome", Valid: true}})
		m := p.mergeInto(booked, sameThingNamed, "").mail
		if got := bookingTimestamptz(m.StartTime, m.Timezone); m.Timezone != "Asia/Tokyo" || !got.Time.Equal(bookingTimestamptz("2027-05-10T09:00", "Asia/Tokyo").Time) {
			t.Errorf("parsed in %q: %s in %q", zone, m.StartTime, m.Timezone)
		}
	}
}
