//go:build integration

package integration

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

const (
	thereAndBackTitle = "Flight YOW → CUN and back (M1, M2)"
	wayOut, wayHome   = "Flight YOW → CUN (M1)", "Flight CUN → YOW (M2)"
)

// cancellation is a mail that cancels flights and lists legs. which is what the
// parser says of which are cancelled, as JSON, or "" for nothing.
func cancellation(legs, which string) string {
	mail := `{"type":"flight","confirmation_code":"PNR1","title":"Your booking"}`
	if legs != "" {
		mail = flightNotice("PNR1", "Your booking", readLegs(legs), true)
		mail = strings.Replace(mail, `"mail_kind":"notice",`, "", 1)
	}
	if which != "" {
		mail = strings.Replace(mail, "{", `{"cancelled_flights":`+which+`,`, 1)
	}
	return issued(strings.Replace(mail, "{", `{"mail_kind":"cancellation",`, 1), "2026-12-18T16:30:00Z")
}

// shown is the titles of the bookings the person reads, then of the plan items.
func shown(t *testing.T, env *TestEnv, userID, tripID uuid.UUID) string {
	t.Helper()
	bookings, err := booking.NewService(env.Pool, nil).ListByTrip(context.Background(), userID, tripID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	items, err := dbgen.New(env.Pool).ListItineraryItemsByTrip(context.Background(), tripID)
	if err != nil {
		t.Fatalf("items: %v", err)
	}
	var titles, plan []string
	for _, b := range bookings {
		titles = append(titles, b.Title)
	}
	for _, it := range items {
		plan = append(plan, it.Title.String)
	}
	slices.Sort(titles)
	slices.Sort(plan)
	return strings.Join(titles, "; ") + " / " + strings.Join(plan, "; ")
}

func TestIngestBooking_ACancelledFlightSaysSo(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	itinerary := issued(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), "2026-12-01T09:00:00Z")
	oneWay := issued(flightMail("PNR1", "Trip", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false), "2026-12-01T09:00:00Z")
	connection := issued(flightMail("PNR1", "Trip", readLegs("M1 YOW-YYZ 13T08:00>13T09:00, M3 YYZ-CUN 13T10:00>13T14:00"), true), "2026-12-01T09:00:00Z")
	maple := strings.NewReplacer("M1", "MA1", "M3", "MA3").Replace(connection)
	maple = strings.Replace(maple, `"provider":"MA"`, `"provider":"Maple Air"`, 1)
	sameDay := strings.Replace(itinerary, "2026-12-01T09", "2026-12-18T09", 1)
	unnumbered := strings.ReplaceAll(oneWay, `"flight_number":"M1"`, `"flight_number":""`)
	twice := issued(flightMail("PNR1", "Trip", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M2 CUN-YOW 15T12:00>15T17:00, M1 YOW-CUN 17T08:00>17T12:00"), true), "2026-12-01T09:00:00Z")
	swapped := issued(flightNotice("PNR1", "Schedule change", readLegs("M4 YYZ-CUN 13T11:30>13T15:05"), false), "2026-12-18T16:30:00Z")
	const (
		goes    = thereAndBackTitle + " / " + wayHome + "; " + wayOut
		gone    = "Cancelled: " + thereAndBackTitle + " / Cancelled: " + wayHome + "; Cancelled: " + wayOut
		outGone = "Part cancelled: " + thereAndBackTitle + " / Cancelled: " + wayOut + "; " + wayHome
		conn    = "Flight YOW → CUN (M1, M3)"
	)
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"all of it, by code", []string{itinerary, cancellation("", `["all"]`)}, gone},
		{"all of it, listed", []string{itinerary, cancellation(thereAndBack, `["all"]`)}, gone},
		{"all of it, by number", []string{itinerary, cancellation(thereAndBack, `["M1","M2"]`)}, gone},
		{"the way out, both listed", []string{itinerary, cancellation(thereAndBack, `["M1"]`)}, outGone},
		{"the way out, as one string", []string{itinerary, cancellation(thereAndBack, `"M1"`)}, outGone},
		{"the way out alone, with no list", []string{itinerary, cancellation("M1 YOW-CUN 13T08:00>13T12:00", "")}, outGone},
		{"both listed and no word of which", []string{itinerary, cancellation(thereAndBack, "")}, goes},
		{"by code, and no word of which", []string{itinerary, cancellation("", "")}, goes},
		{"a flight that is not booked", []string{itinerary, cancellation("M8 YOW-HAV 13T15:00>13T19:00", `["M8"]`)}, goes},
		{"all of a booking of other flights", []string{itinerary, cancellation("M8 YOW-HAV 13T15:00>13T19:00", `["all"]`)}, goes},
		{"the same number on another day", []string{itinerary, cancellation("M1 YOW-CUN 14T08:00>14T12:00", `["M1"]`)}, goes},
		{"twice", []string{itinerary, cancellation(thereAndBack, `["M1"]`), cancellation(thereAndBack, `["M1"]`)}, outGone},
		{"then the first mail again", []string{itinerary, cancellation(thereAndBack, `["M1"]`), itinerary}, outGone},
		{"before the itinerary", []string{cancellation(thereAndBack, `["all"]`), itinerary}, gone},
		{"older than what is booked", []string{strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1), cancellation(thereAndBack, `["all"]`)}, goes},
		{"then an itinerary that still has it", []string{itinerary, cancellation(thereAndBack, `["M1"]`), strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1)}, goes},
		{"then another flight in its place", []string{itinerary, cancellation(thereAndBack, `["M1"]`),
			issued(flightMail("PNR1", "Trip", readLegs("M8 YOW-CUN 13T15:00>13T19:00, M2 CUN-YOW 20T12:00>20T17:00"), true), "2026-12-20T09:00:00Z")},
			"Flight YOW → CUN and back (M8, M2) / " + wayHome + "; Flight YOW → CUN (M8)"},
		{"a flight with no legs listed", []string{oneWay, cancellation("", `["all"]`)}, "Cancelled: " + wayOut + " / Cancelled: " + wayOut},
		{"one flight, by code alone", []string{oneWay, cancellation("", "")}, "Cancelled: " + wayOut + " / Cancelled: " + wayOut},
		{"a flight of a connection for another", []string{connection, swapped}, "Flight YOW → CUN (M1, M4) / Flight YOW → CUN (M1, M4)"},
		{"and with no code, the old one named", []string{connection, replacing("M3", strings.Replace(swapped, `"PNR1"`, `""`, 1))}, "Flight YOW → CUN (M1, M4) / Flight YOW → CUN (M1, M4)"},
		{"a boarding pass with no code for another's flight", []string{connection, strings.Replace(swapped, `"PNR1"`, `""`, 1)},
			conn + "; Flight YYZ → CUN (M4) / " + conn + "; Flight YYZ → CUN (M4)"},
		{"and with the airline's code for its name", []string{maple, replacing("MA3", strings.NewReplacer(`"PNR1"`, `""`, "M4", "MA4").Replace(swapped))},
			"Flight YOW → CUN (MA1, MA4) / Flight YOW → CUN (MA1, MA4)"},
		{"another's flight, under another code", []string{connection, strings.Replace(swapped, `"PNR1"`, `"PNR2"`, 1)},
			conn + "; Flight YYZ → CUN (M4) / " + conn + "; Flight YYZ → CUN (M4)"},
		{"half a connection", []string{connection, cancellation("M3 YYZ-CUN 13T10:00>13T14:00", `["M3"]`)}, "Part cancelled: " + conn + " / Part cancelled: " + conn},
		{"by a mail with only its date, then that day's itinerary", []string{sameDay, onlyDay(cancellation(thereAndBack, `["M1"]`)), sameDay}, outGone},
		{"by a mail with only its date, ahead of that day's itinerary", []string{onlyDay(cancellation(thereAndBack, `["M1"]`)), sameDay}, outGone},
		{"with no number, then another flight", []string{unnumbered, cancellation("M1 YOW-CUN 13T08:00>13T12:00", `["M1"]`),
			issued(flightNotice("PNR1", "Schedule change", readLegs("M8 YOW-CUN 13T15:00>13T19:00"), false), "2026-12-20T09:00:00Z")},
			"Flight YOW → CUN (M8) / Flight YOW → CUN (M8)"},
		{"then booked again under a code", []string{undated(oneWay, ""), undated(cancellation("M1 YOW-CUN 13T08:00>13T12:00", `["M1"]`), ""), undated(oneWay, "PNR2")}, wayOut + " / " + wayOut},
		{"before the itinerary, no flight named", []string{cancellation("", `["all"]`), itinerary}, gone},
		{"before the itinerary, by number alone", []string{cancellation("", `["M1"]`), itinerary}, outGone},
		{"before an itinerary issued later, no flight named", []string{cancellation("", `["all"]`), strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1)}, goes},
		{"no flight named, and no itinerary", []string{strings.Replace(cancellation("", `["all"]`), "Your booking", "Cancelled: your booking", 1)}, "Cancelled: your booking / "},
		{"before the itinerary, and no word of which", []string{strings.Replace(cancellation("", ""), "Your booking", "Cancelled: your booking", 1), itinerary}, goes},
		{"all of it with no number, then another flight", []string{unnumbered, cancellation("M1 YOW-CUN 13T08:00>13T12:00", `["all"]`),
			issued(flightNotice("PNR1", "Schedule change", readLegs("M8 YOW-CUN 13T15:00>13T19:00"), false), "2026-12-20T09:00:00Z")},
			"Flight YOW → CUN (M8) / Flight YOW → CUN (M8)"},
		{"one number past midnight", []string{issued(flightMail("PNR1", "Trip", readLegs("M1 YYZ-YOW 13T20:00>13T21:00, M1 YOW-CUN 14T01:00>14T05:00"), true), "2026-12-01T09:00:00Z"), cancellation("", `["M1"]`)},
			"Cancelled: Flight YYZ → CUN (M1, M1) / Cancelled: Flight YYZ → CUN (M1, M1)"},
		{"again after an itinerary that came late", []string{itinerary, cancellation(thereAndBack, `["all"]`),
			strings.Replace(cancellation(thereAndBack, `["all"]`), "2026-12-18", "2026-12-22", 1), strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1)}, gone},
		{"one number both ways", []string{issued(flightMail("PNR1", "Trip", readLegs("M1 YOW-CUN 13T08:00>13T12:00, M1 CUN-YOW 20T12:00>20T17:00"), true), "2026-12-01T09:00:00Z"), cancellation("", `["M1"]`)},
			"Flight YOW → CUN and back (M1, M1) / Flight CUN → YOW (M1); " + wayOut},
		{"twice, no flight named, and an itinerary from between", []string{cancellation("", `["all"]`),
			strings.Replace(cancellation("", `["all"]`), "2026-12-18", "2026-12-22", 1), strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1)}, gone},
		{"a number booked on two dates", []string{twice, cancellation("", `["M1"]`)}, wayOut + " / " + wayHome + "; " + wayOut + "; " + wayOut},
		{"a connection given as one flight", []string{connection, cancellation("M1 YOW-CUN 13T08:00>13T14:00", `["M1"]`)}, "Cancelled: " + conn + " / Cancelled: " + conn},
		{"all of it, under another airline's number", []string{oneWay, cancellation("X9 YOW-CUN 13T08:00>13T12:00", `["all"]`)}, "Cancelled: " + wayOut + " / Cancelled: " + wayOut},
		{"two flights of one airline days apart", []string{strings.Replace(undated(oneWay, ""), `"provider":"MA"`, `"provider":"Expedia"`, 1),
			flightMail("PNR2", "Trip", readLegs("M5 YOW-CUN 17T08:00>17T12:00"), false)}, wayOut + "; Flight YOW → CUN (M5) / " + wayOut + "; Flight YOW → CUN (M5)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range tc.mails {
				pasteBooking(t, env, user, tripID, m)
			}
			if got := shown(t, env, user, tripID); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// replacing is a notice that says which flight no longer goes.
func replacing(number, mail string) string {
	return strings.Replace(mail, "{", `{"cancelled_flights":["`+number+`"],`, 1)
}

func onlyDay(mail string) string {
	return strings.Replace(mail, "2026-12-18T16:30:00Z", "2026-12-18", 1)
}

// undated is a mail of PNR1 with no issue date and another code.
func undated(mail, code string) string {
	mail = regexp.MustCompile(`"issued_at":"[^"]*",?`).ReplaceAllString(mail, "")
	return strings.Replace(mail, `"PNR1"`, `"`+code+`"`, 1)
}

// The mark goes with the news it stands for, and a mark the traveler wrote stays.
func TestIngestBooking_WhatIsNoLongerCancelledLosesItsMark(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	svc := booking.NewService(env.Pool, nil)
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	off := strings.Replace(stay("H1", "Cancelled: Noma", "2027-03-13", "2027-03-15"), "{", `{"mail_kind":"cancellation",`, 1)
	itinerary := flightMail("PNR1", "Trip", readLegs(thereAndBack), true)
	edit := func(title string) func(t *testing.T, tripID uuid.UUID) {
		return func(t *testing.T, tripID uuid.UUID) {
			var id uuid.UUID
			if err := env.Pool.QueryRow(context.Background(), "SELECT id FROM bookings WHERE trip_id = $1", tripID).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Update(context.Background(), user, id, booking.Edit{UpdateBookingParams: dbgen.UpdateBookingParams{Title: title}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	mail := func(m string) func(t *testing.T, tripID uuid.UUID) {
		return func(t *testing.T, tripID uuid.UUID) { pasteBooking(t, env, user, tripID, m) }
	}
	rename := func(t *testing.T, tripID uuid.UUID) {
		if _, err := env.Pool.Exec(context.Background(), `UPDATE itinerary_items SET title = 'Cancelled: we take the train' WHERE trip_id = $1 AND booking_part = 1`, tripID); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		steps []func(*testing.T, uuid.UUID)
		want  string
	}{
		{"a hotel booked again", []func(*testing.T, uuid.UUID){mail(room), mail(off), mail(room + " ")}, "Noma / Noma"},
		{"its first mail sent again", []func(*testing.T, uuid.UUID){mail(room), mail(off), mail(room)}, "Cancelled: Noma / Cancelled: Noma"},
		{"a hotel the traveler says goes", []func(*testing.T, uuid.UUID){mail(room), mail(off), edit("Noma")}, "Noma / Noma"},
		{"the traveler's own mark", []func(*testing.T, uuid.UUID){mail(itinerary), rename, mail(itinerary)}, thereAndBackTitle + " / Cancelled: we take the train; " + wayOut},
		{"a title sent back as it was read", []func(*testing.T, uuid.UUID){mail(itinerary), mail(cancellation(thereAndBack, `["M1"]`)), edit("Part cancelled: " + thereAndBackTitle)},
			"Part cancelled: " + thereAndBackTitle + " / Cancelled: " + wayOut + "; " + wayHome},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, step := range tc.steps {
				step(t, tripID)
			}
			if got := shown(t, env, user, tripID); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// An offset that is not a whole hour is read back in another *time.Location.
func TestIngestBooking_ACancellationSentAgainIsNoNews(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	mail := strings.Replace(cancellation(thereAndBack, `["M1"]`), "16:30:00Z", "16:30:00+05:30", 1)
	pasteBooking(t, env, user, tripID, flightMail("PNR1", "Trip", readLegs(thereAndBack), true))
	pasteBooking(t, env, user, tripID, mail)
	if res := pasteBooking(t, env, user, tripID, mail); res.WasUpdated {
		t.Error("the same cancellation changed the booking again")
	}
}

// An item the traveler named keeps its name behind the mark, and one they
// deleted stays away.
func TestIngestBooking_ACancelledFlightLeavesTheTravelersItems(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, flightMail("PNR1", "Trip", readLegs(thereAndBack), true))
	for _, sql := range []string{
		`UPDATE itinerary_items SET title = 'Fly out!' WHERE trip_id = $1 AND booking_part = 0`,
		`DELETE FROM itinerary_items WHERE trip_id = $1 AND booking_part = 1`,
	} {
		if _, err := env.Pool.Exec(context.Background(), sql, tripID); err != nil {
			t.Fatal(err)
		}
	}
	pasteBooking(t, env, user, tripID, cancellation(thereAndBack, `["all"]`))
	if got, want := shown(t, env, user, tripID), "Cancelled: "+thereAndBackTitle+" / Cancelled: Fly out!"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// What a person wrote on a booking closes it to later mails, but not to the
// news that it is cancelled.
func TestIngestBooking_ACancellationReachesAnEditedBooking(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	for name, tc := range map[string]struct{ first, cancel, want string }{
		"a flight": {flightMail("PNR1", "Trip", readLegs(thereAndBack), true), cancellation(thereAndBack, `["all"]`),
			"Cancelled: Mine / Cancelled: " + wayHome + "; Cancelled: " + wayOut},
		"a hotel": {room, strings.Replace(stay("H1", "Cancelled: Noma", "2027-03-13", "2027-03-15"), "{", `{"mail_kind":"cancellation",`, 1), "Cancelled: Mine / Cancelled: Mine"},
	} {
		t.Run(name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			pasteBooking(t, env, user, tripID, tc.first)
			var id uuid.UUID
			if err := env.Pool.QueryRow(context.Background(), "SELECT id FROM bookings WHERE trip_id = $1", tripID).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := booking.NewService(env.Pool, nil).Update(context.Background(), user, id, booking.Edit{UpdateBookingParams: dbgen.UpdateBookingParams{Title: "Mine"}}); err != nil {
				t.Fatal(err)
			}
			pasteBooking(t, env, user, tripID, tc.cancel)
			if got := shown(t, env, user, tripID); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestTripCost_LeavesOutWhatIsCancelled(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	priced := func(mail string, cents int) string {
		return strings.Replace(mail, "{", fmt.Sprintf(`{"price_cents":%d,"currency":"CAD",`, cents), 1)
	}
	room := stay("H1", "Noma", "2027-03-13", "2027-03-15")
	pasteBooking(t, env, user, tripID, priced(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), 50000))
	pasteBooking(t, env, user, tripID, priced(room, 20000))
	total := func() int64 {
		costs, err := booking.NewService(env.Pool, nil).GetTripCostSummary(context.Background(), user, tripID)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, c := range costs {
			sum += c.TotalCents
		}
		return sum
	}
	for _, step := range []struct {
		mail string
		want int64
	}{
		{cancellation(thereAndBack, `["M1"]`), 70000},
		{cancellation(thereAndBack, `["all"]`), 20000},
		{strings.Replace(stay("H1", "Cancelled: Noma", "2027-03-13", "2027-03-15"), "{", `{"mail_kind":"cancellation",`, 1), 0},
	} {
		pasteBooking(t, env, user, tripID, step.mail)
		if got := total(); got != step.want {
			t.Errorf("costs %d, want %d", got, step.want)
		}
	}
}

func TestSharedReservation_ACancelledFlightReachesEveryone(t *testing.T) {
	s := newSharedTrip(t)
	mail := issued(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), "2026-12-01T09:00:00Z")
	pasteBooking(t, s.env, s.ann, s.id, mail)
	pasteBooking(t, s.env, s.ben, s.id, mail)
	pasteBooking(t, s.env, s.ben, s.id, cancellation(thereAndBack, `["M1"]`))
	if got, want := shown(t, s.env, s.ann, s.id), "Part cancelled: "+thereAndBackTitle+" / Cancelled: "+wayOut+"; "+wayHome; got != want {
		t.Errorf("Ann reads %s, want %s", got, want)
	}
	pasteBooking(t, s.env, s.ann, s.id, cancellation(thereAndBack, `["M1"]`))
	if got := len(s.reads(s.ann)); got != 1 {
		t.Errorf("Ann reads %d bookings after forwarding the same", got)
	}
}

// A member who has only the cancellation has news of a reservation that another
// member's booking shows.
func TestSharedReservation_ACancellationFromSomeoneWithoutACopy(t *testing.T) {
	itinerary := issued(flightMail("PNR1", "Trip", readLegs(thereAndBack), true), "2026-12-01T09:00:00Z")
	gone := "Cancelled: " + thereAndBackTitle + " / Cancelled: " + wayHome + "; Cancelled: " + wayOut
	goes := thereAndBackTitle + " / " + wayHome + "; " + wayOut
	for _, tc := range []struct{ name, itinerary, cancel, want string }{
		{"issued later", itinerary, cancellation(thereAndBack, `["all"]`), gone},
		{"issued that day", strings.Replace(itinerary, "2026-12-01", "2026-12-18", 1), onlyDay(cancellation(thereAndBack, `["all"]`)), gone},
		{"issued before", strings.Replace(itinerary, "2026-12-01", "2026-12-20", 1), cancellation(thereAndBack, `["all"]`), goes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSharedTrip(t)
			pasteBooking(t, s.env, s.ann, s.id, tc.itinerary)
			pasteBooking(t, s.env, s.ben, s.id, tc.cancel)
			for who, id := range map[string]uuid.UUID{"Ann": s.ann, "Ben": s.ben} {
				if got := shown(t, s.env, id, s.id); got != tc.want {
					t.Errorf("%s reads %s\nwant %s", who, got, tc.want)
				}
			}
		})
	}
}

// With no code nothing says that two people's tickets are one, so one of them
// cancelled leaves the other.
func TestSharedReservation_ACancelledTicketWithNoCodeIsOnePersons(t *testing.T) {
	s := newSharedTrip(t)
	mail := strings.Replace(issued(flightMail("PNR1", "Trip", readLegs("M1 YOW-CUN 13T08:00>13T12:00"), false), "2026-12-01T09:00:00Z"), `"PNR1"`, `""`, 1)
	pasteBooking(t, s.env, s.ann, s.id, mail)
	pasteBooking(t, s.env, s.ben, s.id, mail)
	pasteBooking(t, s.env, s.ben, s.id, strings.Replace(cancellation("M1 YOW-CUN 13T08:00>13T12:00", `["M1"]`), `"PNR1"`, `""`, 1))
	want := "Cancelled: " + wayOut + "; " + wayOut + " / Cancelled: " + wayOut + "; " + wayOut
	if got := shown(t, s.env, s.ann, s.id); got != want {
		t.Errorf("Ann reads %s, want %s", got, want)
	}
}

// The same mail in several requests at once: each read the booking before the
// others marked its item.
func TestIngestBooking_ACancellationSentTwiceAtOnceMarksOnce(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	connection := flightMail("PNR1", "Trip", readLegs("M1 YOW-YYZ 13T08:00>13T09:00, M3 YYZ-CUN 13T10:00>13T14:00"), true)
	for range 10 {
		tripID := newTrip(t, env, user)
		pasteBooking(t, env, user, tripID, connection)
		if _, err := env.Pool.Exec(context.Background(), `UPDATE itinerary_items SET title = 'Fly out!' WHERE trip_id = $1`, tripID); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				h := bookingHandler(env, cancellation("M3 YYZ-CUN 13T10:00>13T14:00", `["M3"]`))
				_, _ = h.IngestBooking(auth.ContextWithUserID(context.Background(), user), connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "x"}))
			})
		}
		wg.Wait()
		if got, want := shown(t, env, user, tripID), "Part cancelled: Flight YOW → CUN (M1, M3) / Part cancelled: Fly out!"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
}
