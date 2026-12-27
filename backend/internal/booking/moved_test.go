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
	ride := func(price amount, currency string) ParsedBooking {
		p := ParsedBooking{Type: "train", Price: price, Currency: currency}
		p.priced()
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
		{"three digits after a dot", "KWD 12.500", ride("12.5", "KWD"), ride("", "KWD"), [2]int64{1250, 0}},
	} {
		p := tc.first
		p.AlsoBooked = furtherBookings{tc.other}
		p.pricedAsIn(tc.text)
		if got := [2]int64{p.PriceCents, p.AlsoBooked[0].PriceCents}; got != tc.want {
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
