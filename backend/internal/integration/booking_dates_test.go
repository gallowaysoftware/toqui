//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/gen/toqui/v1/toquiv1connect"
	"github.com/gallowaysoftware/toqui/backend/internal/ai/tools"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/location"
	"github.com/gallowaysoftware/toqui/backend/internal/persona"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// A round trip as one parser returned it: no top-level start time or zone,
// only the legs carry them.
const (
	cancunFlight = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"QX7RTM","provider":"Maple Air",
		"title":"Ottawa to Cancun round-trip flight",
		"departure_location":"Ottawa (YOW)","arrival_location":"Cancun (CUN)",
		"details":{"flight_number":"MA 451","legs":[
			{"flight_number":"MA 451","departure_airport":"Ottawa (YOW)","arrival_airport":"Toronto (YYZ)","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T07:15:00","departure_timezone":"America/Toronto"},
			{"flight_number":"MA 1812","departure_airport":"Toronto (YYZ)","arrival_airport":"Cancun (CUN)","departure_time":"2027-03-13T09:05:00","arrival_time":"2027-03-13T12:40:00","departure_timezone":"America/Toronto"},
			{"flight_number":"MA 1813","departure_airport":"Cancun (CUN)","arrival_airport":"Toronto (YYZ)","departure_time":"2027-03-21T13:55:00","arrival_time":"2027-03-21T19:20:00","departure_timezone":"America/Cancun"},
			{"flight_number":"MA 468","departure_airport":"Toronto (YYZ)","arrival_airport":"Ottawa (YOW)","departure_time":"2027-03-21T21:10:00","arrival_time":"2027-03-21T22:14:00","departure_timezone":"America/Toronto"}]}}`
	cancunOutbound = "Flight Ottawa → Cancun (MA 451, MA 1812)"
	cancunReturn   = "Flight Cancun → Ottawa (MA 1813, MA 468)"

	cancunResort = `{"type":"hotel","confirmation_code":"HTC-88204417","provider":"Hacienda Tres Ceibas",
		"title":"Hacienda Tres Ceibas","start_time":"2027-03-13T15:00:00","end_time":"2027-03-21T11:00:00","timezone":"America/Cancun"}`
	cancunShortStay = `{"type":"hotel","confirmation_code":"HTC-88204417","provider":"Hacienda Tres Ceibas",
		"title":"Hacienda Tres Ceibas","start_time":"2027-03-14T15:00:00","end_time":"2027-03-20T11:00:00","timezone":"America/Cancun"}`
	cancunTransfer = `{"type":"transfer","confirmation_code":"RS-553901","provider":"Riviera Shuttle Co.",
		"title":"Private transfer voucher","timezone":"America/Cancun"}`
	lateActivity = `{"type":"activity","confirmation_code":"XC-1","provider":"Xcaret",
		"title":"Xcaret Park","start_time":"2027-03-25T09:00:00","timezone":"America/Cancun"}`
	// 22:00 on the 15th in Cancun is already the 16th in UTC.
	eveningCruise = `{"type":"activity","confirmation_code":"DC-7","provider":"Marina Azul",
		"title":"Dinner cruise","start_time":"2027-03-15T22:00:00","timezone":"America/Cancun"}`

	hotel   = "Hacienda Tres Ceibas"
	voucher = "Private transfer voucher"
)

// today is the date every import in this file is made on.
var today = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// stay is a hotel confirmation for the nights from..to, on Cancun time.
func stay(code, title, from, to string) string {
	return fmt.Sprintf(`{"type":"hotel","confirmation_code":%q,"provider":%q,"title":%q,
		"start_time":"%sT15:00:00","end_time":"%sT11:00:00","timezone":"America/Cancun"}`, code, title, title, from, to)
}

func datesTestUser(t *testing.T, queries *dbgen.Queries, name string) dbgen.User {
	t.Helper()
	user, err := queries.UpsertUserByGoogleID(context.Background(), dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_dates_" + name, Valid: true},
		Email:    name + "@example.com",
		Name:     pgtype.Text{String: name, Valid: true},
	})
	if err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
	return user
}

func addEditor(t *testing.T, queries *dbgen.Queries, tripID uuid.UUID, owner, editor dbgen.User) {
	t.Helper()
	token := pgtype.Text{String: "dates-" + tripID.String() + editor.ID.String(), Valid: true}
	if _, err := queries.AddCollaborator(context.Background(), dbgen.AddCollaboratorParams{
		TripID: tripID, Email: editor.Email, Role: "editor", InviteToken: token, InvitedBy: owner.ID,
	}); err != nil {
		t.Fatalf("invite editor: %v", err)
	}
	if _, err := queries.AcceptInvite(context.Background(), dbgen.AcceptInviteParams{
		InviteToken: token, UserID: pgtype.UUID{Bytes: editor.ID, Valid: true},
	}); err != nil {
		t.Fatalf("accept invite: %v", err)
	}
}

func bookingHandler(env *TestEnv, parsedJSON string) *handlers.BookingHandler {
	return bookingHandlerOn(env, today, parsedJSON)
}

func bookingHandlerOn(env *TestEnv, now time.Time, parsedJSON string) *handlers.BookingHandler {
	svc := booking.NewService(env.Pool, &cannedAIProvider{json: parsedJSON}).WithClock(func() time.Time { return now })
	return handlers.NewBookingHandler(svc, dbgen.New(env.Pool))
}

// pasteBooking imports a confirmation whose parse is parsedJSON.
func pasteBooking(t *testing.T, env *TestEnv, userID, tripID uuid.UUID, parsedJSON string) *toquiv1.IngestBookingResponse {
	t.Helper()
	return pasteBookingOn(t, env, today, userID, tripID, parsedJSON)
}

// textOf is a mail's text, its own for each answer of the parser. It has no
// digits, which could be a year.
func textOf(parsedJSON string) string {
	sum := sha256.Sum256([]byte(parsedJSON))
	return "confirmation " + strings.Map(func(r rune) rune {
		if r <= '9' {
			return r + 'g' - '0'
		}
		return r
	}, hex.EncodeToString(sum[:6]))
}

func pasteBookingOn(t *testing.T, env *TestEnv, now time.Time, userID, tripID uuid.UUID, parsedJSON string) *toquiv1.IngestBookingResponse {
	t.Helper()
	resp, err := bookingHandlerOn(env, now, parsedJSON).IngestBooking(auth.ContextWithUserID(context.Background(), userID),
		connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: textOf(parsedJSON)}))
	if err != nil {
		t.Fatalf("IngestBooking: %v", err)
	}
	return resp.Msg
}

func bookingID(t *testing.T, env *TestEnv, tripID uuid.UUID, code string) string {
	t.Helper()
	var id string
	if err := env.Pool.QueryRow(context.Background(),
		"SELECT id::text FROM bookings WHERE trip_id = $1 AND confirmation_code = $2", tripID, code).Scan(&id); err != nil {
		t.Fatalf("find booking %s: %v", code, err)
	}
	return id
}

func deleteBooking(t *testing.T, env *TestEnv, userID uuid.UUID, bookingID string) {
	t.Helper()
	if _, err := bookingHandler(env, "").DeleteBooking(auth.ContextWithUserID(context.Background(), userID),
		connect.NewRequest(&toquiv1.DeleteBookingRequest{Id: bookingID})); err != nil {
		t.Fatalf("DeleteBooking: %v", err)
	}
}

// repaste sends a confirmation again for the booking it merges into.
func repaste(t *testing.T, env *TestEnv, userID, tripID uuid.UUID, parsedJSON string) {
	t.Helper()
	if pasteBooking(t, env, userID, tripID, parsedJSON).PreviousBookingId == "" {
		t.Fatalf("the confirmation was not merged into the booking")
	}
}

// tripState is a trip's dates and the day of every item on its plan, for
// setting one trip beside another.
func tripState(t *testing.T, env *TestEnv, tripID uuid.UUID) string {
	t.Helper()
	var state string
	if err := env.Pool.QueryRow(context.Background(), `
		SELECT COALESCE(t.start_date::text, 'no start') || ' to ' || COALESCE(t.end_date::text, 'no end') || ': ' ||
			COALESCE((SELECT string_agg(i.title || ' on day ' || i.day_number, ', ' ORDER BY i.title)
				FROM itinerary_items i WHERE i.trip_id = t.id), 'nothing planned')
		FROM trips t WHERE t.id = $1`, tripID).Scan(&state); err != nil {
		t.Fatalf("read trip state: %v", err)
	}
	return state
}

// newTrip makes a trip with no dates, as the app does from a title alone.
func newTrip(t *testing.T, env *TestEnv, userID uuid.UUID) uuid.UUID {
	t.Helper()
	tr, err := trip.NewService(env.Pool).Create(context.Background(), userID, "March break", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	return tr.ID
}

// plan puts an item that stands for no booking on each given day.
func plan(t *testing.T, env *TestEnv, tripID uuid.UUID, days map[string]int) {
	t.Helper()
	for title, day := range days {
		var held int
		if err := env.Pool.QueryRow(context.Background(), "SELECT count(*) FROM itinerary_items WHERE trip_id = $1 AND day_number = $2", tripID, day).Scan(&held); err != nil {
			t.Fatalf("count day %d: %v", day, err)
		}
		if _, err := trip.NewService(env.Pool).CreateItineraryItem(context.Background(), tripID, day, held+1, "activity", title, ""); err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
	}
}

func wantTripDates(t *testing.T, env *TestEnv, tripID uuid.UUID, start, end string) {
	t.Helper()
	var gotStart, gotEnd string
	if err := env.Pool.QueryRow(context.Background(),
		"SELECT COALESCE(start_date::text, ''), COALESCE(end_date::text, '') FROM trips WHERE id = $1", tripID,
	).Scan(&gotStart, &gotEnd); err != nil {
		t.Fatalf("read trip dates: %v", err)
	}
	if gotStart != start || gotEnd != end {
		t.Errorf("trip runs %q to %q, want %q to %q", gotStart, gotEnd, start, end)
	}
}

// wantDays checks the day of every item on the plan, 0 for "Unscheduled".
func wantDays(t *testing.T, env *TestEnv, tripID uuid.UUID, want map[string]int32) {
	t.Helper()
	rows, err := env.Pool.Query(context.Background(),
		"SELECT title, COALESCE(day_number, 0) FROM itinerary_items WHERE trip_id = $1", tripID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	defer rows.Close()
	got := map[string]int32{}
	for rows.Next() {
		var title string
		var day int32
		if err := rows.Scan(&title, &day); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if _, twice := got[title]; twice {
			t.Errorf("%q is on the plan twice", title)
		}
		got[title] = day
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(got) != len(want) {
		t.Errorf("plan items = %v, want %v", got, want)
		return
	}
	for title, day := range want {
		if got[title] != day {
			t.Errorf("%q on day %d, want %d (all: %v)", title, got[title], day, got)
		}
	}
	var untidy string
	if err := env.Pool.QueryRow(context.Background(), `SELECT COALESCE(string_agg(format('%s@%s.%s', title, day_number, order_in_day), ', '), '')
		FROM (SELECT *, row_number() OVER (PARTITION BY day_number ORDER BY order_in_day, id) AS place
		      FROM itinerary_items WHERE trip_id = $1 AND day_number >= 1) i WHERE order_in_day IS DISTINCT FROM place`, tripID).Scan(&untidy); err != nil {
		t.Fatalf("read positions: %v", err)
	}
	if untidy != "" {
		t.Errorf("a day is not numbered 1..n: %s", untidy)
	}
}

func TestIngestBooking_UndatedTripTakesItsDatesFromItsBookings(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripID := newTrip(t, env, user.ID)
	plan(t, env, tripID, map[string]int{"Second day, whenever that is": 2})

	flight := pasteBooking(t, env, user.ID, tripID, cancunFlight).Booking
	if want := time.Date(2027, 3, 13, 11, 10, 0, 0, time.UTC); flight.StartTime == nil || !flight.StartTime.AsTime().Equal(want) {
		t.Errorf("flight starts %v, want %v from its first leg", flight.StartTime.AsTime(), want)
	}
	if flight.Timezone != "America/Toronto" {
		t.Errorf("flight zone = %q, want its first leg's", flight.Timezone)
	}
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 9, "Second day, whenever that is": 2})

	resort := pasteBooking(t, env, user.ID, tripID, cancunResort)
	if gap := resort.CoverageGap; gap != nil && gap.Type == booking.GapNoReturnTransport {
		t.Errorf("a round-trip booking was reported as having no return: %+v", gap)
	}

	// Only the end moves from here, so an item the traveler moved stays put.
	if _, err := env.Pool.Exec(ctx,
		"UPDATE itinerary_items SET day_number = 2 WHERE trip_id = $1 AND title = $2", tripID, hotel); err != nil {
		t.Fatalf("move hotel item: %v", err)
	}
	pasteBooking(t, env, user.ID, tripID, lateActivity)
	pasteBooking(t, env, user.ID, tripID, cancunTransfer)
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-25")
	wantDays(t, env, tripID, map[string]int32{
		cancunOutbound:                 1,
		cancunReturn:                   9,
		hotel:                          2,
		"Xcaret Park":                  13,
		voucher:                        0,
		"Second day, whenever that is": 2,
	})

	t.Run("a plan made before there were dates is counted from the first", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		plan(t, env, tripID, map[string]int{"Arrive": 1, "Fifth day": 5})
		pasteBooking(t, env, user.ID, tripID, eveningCruise)
		wantTripDates(t, env, tripID, "2027-03-15", "2027-03-19")
		wantDays(t, env, tripID, map[string]int32{"Dinner cruise": 1, "Arrive": 1, "Fifth day": 5})
	})
}

func TestIngestBooking_LeavesAlone(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripSvc := trip.NewService(env.Pool)

	t.Run("a trip with only a start date", func(t *testing.T) {
		start := time.Date(2027, 3, 10, 0, 0, 0, 0, time.UTC)
		tr, err := tripSvc.Create(ctx, user.ID, "Start only", "", &start, nil)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, cancunResort)
		wantTripDates(t, env, tr.ID, "2027-03-10", "")
		wantDays(t, env, tr.ID, map[string]int32{hotel: 4})
	})

	t.Run("an undated trip whose bookings have no dates", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunTransfer)
		wantTripDates(t, env, tripID, "", "")
		wantDays(t, env, tripID, map[string]int32{voucher: 0})
	})
}

// A trip from before imports dated trips: undated, its timed bookings piled
// on day 1. The next import, here by an editor, dates it from every
// member's bookings and puts what was already there on its day.
func TestIngestBooking_DatesATripThatAlreadyHasBookings(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	owner := datesTestUser(t, queries, "owner")
	editor := datesTestUser(t, queries, "editor")
	tripID := newTrip(t, env, owner.ID)
	addEditor(t, queries, tripID, owner, editor)

	pasteBooking(t, env, owner.ID, tripID, cancunFlight)
	if _, err := env.Pool.Exec(ctx,
		"UPDATE trips SET start_date = NULL, end_date = NULL, dates_from_bookings = FALSE WHERE id = $1", tripID); err != nil {
		t.Fatalf("undate trip: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET day_number = 1 WHERE trip_id = $1", tripID); err != nil {
		t.Fatalf("pile items on day 1: %v", err)
	}

	pasteBooking(t, env, editor.ID, tripID, cancunShortStay)
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2})
}

// Confirmations are forwarded as they are found, so whichever comes first
// must not fix the trip's dates: every order ends the same.
func TestIngestBooking_AnyOrderGivesTheSameDatesAndDays(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")

	type step struct {
		paste      string
		start, end string
		days       map[string]int32
	}
	const cruise = "Dinner cruise"
	final := map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2, cruise: 3}
	for name, steps := range map[string][]step{
		"the hotel, then the flights": {
			{cancunShortStay, "2027-03-14", "2027-03-20", map[string]int32{hotel: 1}},
			{cancunFlight, "2027-03-13", "2027-03-21", map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2}},
			{eveningCruise, "2027-03-13", "2027-03-21", final},
		},
		"an activity mid-trip, then the flights, then the hotel": {
			{eveningCruise, "2027-03-15", "2027-03-15", map[string]int32{cruise: 1}},
			{cancunFlight, "2027-03-13", "2027-03-21", map[string]int32{cancunOutbound: 1, cancunReturn: 9, cruise: 3}},
			{cancunShortStay, "2027-03-13", "2027-03-21", final},
		},
		"the flights first": {
			{cancunFlight, "2027-03-13", "2027-03-21", map[string]int32{cancunOutbound: 1, cancunReturn: 9}},
			{eveningCruise, "2027-03-13", "2027-03-21", map[string]int32{cancunOutbound: 1, cancunReturn: 9, cruise: 3}},
			{cancunShortStay, "2027-03-13", "2027-03-21", final},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			for _, st := range steps {
				pasteBooking(t, env, user.ID, tripID, st.paste)
				wantTripDates(t, env, tripID, st.start, st.end)
				wantDays(t, env, tripID, st.days)
			}
		})
	}
}

func TestIngestBooking_DatesAPersonSetStopFollowingBookings(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripSvc := trip.NewService(env.Pool)
	authCtx := auth.ContextWithUserID(ctx, user.ID)
	tripHandler := handlers.NewTripHandler(tripSvc, nil, nil, queries)

	datedByItsHotel := func(t *testing.T) uuid.UUID {
		t.Helper()
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunShortStay)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		return tripID
	}

	t.Run("an end date changed in UpdateTrip", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tripID.String(), EndDate: "2027-03-22",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-22")
		wantDays(t, env, tripID, map[string]int32{hotel: 1, cancunOutbound: 1, cancunReturn: 8})
	})

	t.Run("a start date changed by the chat's update_trip tool", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		tool := handlers.NewUpdateTripTool(tripSvc, tripID, user.ID, nil)
		if _, err := tool.Execute(ctx, []byte(`{"start_date":"2027-03-12"}`)); err != nil {
			t.Fatalf("update_trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-12", "2027-03-20")
		wantDays(t, env, tripID, map[string]int32{hotel: 3, cancunOutbound: 2, cancunReturn: 10})
	})

	t.Run("a save that repeats the dates changes nothing", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tripID.String(), Title: "March break in Cancun", StartDate: "2027-03-14", EndDate: "2027-03-20",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{hotel: 2, cancunOutbound: 1, cancunReturn: 9})
	})

	t.Run("a save that names no date changes nothing", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tripID.String(), Title: "March break in Cancun",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	})

	t.Run("a trip created with its dates", func(t *testing.T) {
		start := time.Date(2027, 3, 14, 0, 0, 0, 0, time.UTC)
		end := time.Date(2027, 3, 20, 0, 0, 0, 0, time.UTC)
		tr, err := tripSvc.Create(ctx, user.ID, "March break", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, cancunFlight)
		wantTripDates(t, env, tr.ID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tr.ID, map[string]int32{cancunOutbound: 1, cancunReturn: 8})
	})

	createInChat := func(t *testing.T, args string) uuid.UUID {
		t.Helper()
		raw, err := handlers.NewCreateTripTool(tripSvc, user.ID, nil).Execute(ctx, []byte(args))
		if err != nil {
			t.Fatalf("create_trip: %v", err)
		}
		var result struct {
			TripID string `json:"trip_id"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		return uuid.MustParse(result.TripID)
	}

	t.Run("a trip created in chat with the dates the traveler gave", func(t *testing.T) {
		tripID := createInChat(t, `{"title":"March break","start_date":"2027-03-14","end_date":"2027-03-20"}`)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 8})
	})

	t.Run("a trip created in chat with a start and no end", func(t *testing.T) {
		tripID := createInChat(t, `{"title":"March break","start_date":"2027-03-14"}`)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-14", "")
	})

	t.Run("a trip created in chat with no dates follows", func(t *testing.T) {
		tripID := createInChat(t, `{"title":"March break"}`)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	})

	t.Run("an end date changed by the chat's update_trip tool", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		tool := handlers.NewUpdateTripTool(tripSvc, tripID, user.ID, nil)
		if _, err := tool.Execute(ctx, []byte(`{"end_date":"2027-03-22"}`)); err != nil {
			t.Fatalf("update_trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-22")
	})

	t.Run("update_trip with the dates it already has changes nothing", func(t *testing.T) {
		tripID := datedByItsHotel(t)
		tool := handlers.NewUpdateTripTool(tripSvc, tripID, user.ID, nil)
		if _, err := tool.Execute(ctx, []byte(`{"title":"Cancun","start_date":"2027-03-14","end_date":"2027-03-20"}`)); err != nil {
			t.Fatalf("update_trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	})
}

// Only a trip being planned or under way follows its bookings: an email
// filed under one marked completed or archived must not re-date it.
func TestIngestBooking_OnlyAPlanningOrActiveTripFollowsItsBookings(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	stray := stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-12")

	for status, follows := range map[string]bool{"planning": true, "active": true, "completed": false, "archived": false} {
		t.Run(status, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			pasteBooking(t, env, user.ID, tripID, cancunResort)
			wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
			if _, err := env.Pool.Exec(ctx, "UPDATE trips SET status = $2 WHERE id = $1", tripID, status); err != nil {
				t.Fatalf("set status: %v", err)
			}

			pasteBooking(t, env, user.ID, tripID, lateActivity)
			if follows {
				wantTripDates(t, env, tripID, "2027-03-13", "2027-03-25")
			} else {
				wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
			}
			// Three months on: too far for one trip, whatever its status.
			pasteBooking(t, env, user.ID, tripID, stray)
			if follows {
				wantTripDates(t, env, tripID, "2027-03-13", "2027-03-25")
			} else {
				wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
			}
		})
	}

	t.Run("a completed trip with no dates stays without", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		if _, err := env.Pool.Exec(ctx, "UPDATE trips SET status = 'completed' WHERE id = $1", tripID); err != nil {
			t.Fatalf("set status: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		wantTripDates(t, env, tripID, "", "")
		wantDays(t, env, tripID, map[string]int32{hotel: 1})
	})
}

// Whether a booking is behind today or ahead of it makes no difference to
// the dates it gives.
func TestIngestBooking_PastOrToComeIsAllOne(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	authCtx := auth.ContextWithUserID(context.Background(), user.ID)

	// Today is the 23rd: the way out is five days behind, the way home five
	// ahead.
	out := stay("OUT-1", "Night train out", "2026-12-18", "2026-12-18")
	home := stay("HOME-1", "Night train home", "2026-12-28", "2026-12-28")
	underWay := map[string]int32{"Night train out": 1, "Night train home": 11}
	for name, order := range map[string][]string{"out first": {out, home}, "home first": {home, out}} {
		t.Run("a trip under way, "+name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			for _, b := range order {
				pasteBooking(t, env, user.ID, tripID, b)
			}
			wantTripDates(t, env, tripID, "2026-12-18", "2026-12-28")
			wantDays(t, env, tripID, underWay)

			deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "OUT-1"))
			wantTripDates(t, env, tripID, "2026-12-28", "2026-12-28")
			pasteBooking(t, env, user.ID, tripID, out)
			wantTripDates(t, env, tripID, "2026-12-18", "2026-12-28")
			wantDays(t, env, tripID, underWay)

			for _, start := range []time.Time{
				time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC),
				time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC),
			} {
				if _, err := bookingHandler(env, "").UpdateBooking(authCtx, connect.NewRequest(&toquiv1.UpdateBookingRequest{
					Id: bookingID(t, env, tripID, "OUT-1"), StartTime: timestamppb.New(start),
				})); err != nil {
					t.Fatalf("UpdateBooking: %v", err)
				}
			}
			wantTripDates(t, env, tripID, "2026-12-18", "2026-12-28")
			wantDays(t, env, tripID, underWay)
		})
	}

	t.Run("a trip that ended and was left open", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2026-11-01", "2026-11-10"))
		wantTripDates(t, env, tripID, "2026-11-01", "2026-11-10")

		pasteBooking(t, env, user.ID, tripID, stay("PAR-1", "Hôtel du Nord", "2027-04-01", "2027-04-05"))
		wantTripDates(t, env, tripID, "2026-11-01", "2026-11-10")
		stray := pasteBooking(t, env, user.ID, tripID, stay("LYO-1", "Le Tilleul", "2026-12-25", "2026-12-27")).Booking
		wantTripDates(t, env, tripID, "2026-11-01", "2026-11-10")

		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "PAR-1"))
		wantTripDates(t, env, tripID, "2026-11-01", "2026-12-27")
		deleteBooking(t, env, user.ID, stray.Id)
		wantTripDates(t, env, tripID, "2026-11-01", "2026-11-10")
		wantDays(t, env, tripID, map[string]int32{"Casa do Alto": 1})
	})
}

func permutations(n int) [][]int {
	if n == 0 {
		return [][]int{nil}
	}
	var out [][]int
	for _, p := range permutations(n - 1) {
		for at := 0; at <= len(p); at++ {
			q := append(append(append([]int{}, p[:at]...), n-1), p[at:]...)
			out = append(out, q)
		}
	}
	return out
}

// A trip's dates and the day of every booked item are a function of its
// bookings: the same in every order they arrive in, after any one is deleted
// and sent again, after a stray is sent and deleted at any point, and
// whatever today is beside them. A plan made before there were dates leaves
// one trace of the order: it is counted from the first booking that has a
// date, so that booking's date is where its day 1 stays.
func TestTripDates_AreTheSameWhateverHappenedFirst(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")

	// starts is the date the booking starts on, where it has one.
	bookings := []struct{ code, parsed, starts string }{
		{"QX7RTM", cancunFlight, "2027-03-13"},
		{"HTC-88204417", cancunShortStay, "2027-03-14"},
		{"DC-7", eveningCruise, "2027-03-15"},
		{"RS-553901", cancunTransfer, ""},
	}
	booked := map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2, "Dinner cruise": 3, voucher: 0}
	first, last := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
	// want is where the bookings sent in this order leave a trip with this plan.
	want := func(order []int, planned map[string]int) string {
		var dayOne time.Time
		for _, i := range order {
			if bookings[i].starts != "" {
				dayOne, _ = time.Parse(time.DateOnly, bookings[i].starts)
				break
			}
		}
		end := last
		items := []string{}
		for title, day := range booked {
			items = append(items, fmt.Sprintf("%s on day %d", title, day))
		}
		for title, day := range planned {
			on := dayOne.AddDate(0, 0, day-1)
			if on.After(end) {
				end = on
			}
			items = append(items, fmt.Sprintf("%s on day %d", title, int(on.Sub(first).Hours()/24)+1))
		}
		slices.Sort(items)
		return first.Format(time.DateOnly) + " to " + end.Format(time.DateOnly) + ": " + strings.Join(items, ", ")
	}
	strays := map[string]string{
		"three days before the trip": stay("S-1", "Elsewhere", "2027-03-10", "2027-03-11"),
		"half a year after it":       stay("S-1", "Elsewhere", "2027-09-01", "2027-09-03"),
	}

	for _, now := range []struct {
		name string
		at   time.Time
	}{
		{"before the trip", today},
		{"during it", time.Date(2027, 3, 16, 12, 0, 0, 0, time.UTC)},
		{"after it", time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)},
	} {
		for planned, days := range map[string]map[string]int{
			"nothing planned":                    nil,
			"two days planned":                   {"Tacos": 1, "Cenote": 2},
			"a plan that runs past the bookings": {"Tacos": 1, "Fly on": 12},
		} {
			t.Run(now.name+", "+planned, func(t *testing.T) {
				for _, order := range permutations(len(bookings)) {
					want := want(order, days)
					check := func(tripID uuid.UUID, when string) {
						t.Helper()
						if got := tripState(t, env, tripID); got != want {
							t.Fatalf("sent in order %v%s, the trip is at\n  %s\nwant\n  %s", order, when, got, want)
						}
					}
					tripID := newTrip(t, env, user.ID)
					plan(t, env, tripID, days)
					for _, i := range order {
						pasteBookingOn(t, env, now.at, user.ID, tripID, bookings[i].parsed)
					}
					check(tripID, "")
					for _, b := range bookings {
						deleteBooking(t, env, user.ID, bookingID(t, env, tripID, b.code))
						pasteBookingOn(t, env, now.at, user.ID, tripID, b.parsed)
						check(tripID, ", then "+b.code+" deleted and sent again")
					}

					// Strays under one clock: today enters only through the two-year bound.
					if now.at != today {
						continue
					}
					for where, stray := range strays {
						for at := 0; at <= len(order); at++ {
							tripID := newTrip(t, env, user.ID)
							plan(t, env, tripID, days)
							for n := 0; n <= len(order); n++ {
								if n == at {
									pasteBookingOn(t, env, now.at, user.ID, tripID, stray)
									deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "S-1"))
								}
								if n < len(order) {
									pasteBookingOn(t, env, now.at, user.ID, tripID, bookings[order[n]].parsed)
								}
							}
							check(tripID, fmt.Sprintf(", with a stray %s sent and deleted before booking %d", where, at+1))
						}
					}
				}
			})
		}
	}
}

// The bookings are the facts and the plan gives way to them: however a trip
// came by its bookings, it ends where the same bookings and plan end when
// each is sent once and read right.
func TestTripDates_ThePlanGivesWayToTheBookings(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	threeDays := map[string]int{"Arrive": 1, "Beach": 2, "Ruins": 3}
	planned := func(t *testing.T, days map[string]int) uuid.UUID {
		t.Helper()
		tripID := newTrip(t, env, user.ID)
		plan(t, env, tripID, days)
		return tripID
	}
	same := func(t *testing.T, tripID, easy uuid.UUID) {
		t.Helper()
		if got, want := tripState(t, env, tripID), tripState(t, env, easy); got != want {
			t.Errorf("the trip ends at\n  %s\nwant, as the same bookings sent once and read right,\n  %s", got, want)
		}
	}

	t.Run("a first confirmation read into a wrong year", func(t *testing.T) {
		wrongYear := stay("HTC-88204417", hotel, "2025-03-13", "2025-03-21")
		easy := planned(t, threeDays)
		pasteBooking(t, env, user.ID, easy, cancunResort)
		wantTripDates(t, env, easy, "2027-03-13", "2027-03-21")
		wantDays(t, env, easy, map[string]int32{hotel: 1, "Arrive": 1, "Beach": 2, "Ruins": 3})

		t.Run("then sent again and read right", func(t *testing.T) {
			tripID := planned(t, threeDays)
			pasteBooking(t, env, user.ID, tripID, wrongYear)
			wantTripDates(t, env, tripID, "2025-03-13", "2025-03-21")
			repaste(t, env, user.ID, tripID, cancunResort)
			same(t, tripID, easy)
		})
		t.Run("then deleted and sent afresh", func(t *testing.T) {
			tripID := planned(t, threeDays)
			pasteBooking(t, env, user.ID, tripID, wrongYear)
			deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "HTC-88204417"))
			wantTripDates(t, env, tripID, "", "")
			pasteBooking(t, env, user.ID, tripID, cancunResort)
			same(t, tripID, easy)
		})
	})

	t.Run("a stray sent first and deleted", func(t *testing.T) {
		first, second := stay("A-1", "Casa Uno", "2027-06-12", "2027-06-15"), stay("B-1", "Casa Dos", "2027-06-10", "2027-06-11")
		easy := planned(t, threeDays)
		pasteBooking(t, env, user.ID, easy, first)
		pasteBooking(t, env, user.ID, easy, second)
		wantTripDates(t, env, easy, "2027-06-10", "2027-06-15")
		wantDays(t, env, easy, map[string]int32{"Casa Dos": 1, "Casa Uno": 3, "Arrive": 3, "Beach": 4, "Ruins": 5})

		tripID := planned(t, threeDays)
		pasteBooking(t, env, user.ID, tripID, stay("S-1", "Elsewhere", "2027-09-01", "2027-09-03"))
		wantTripDates(t, env, tripID, "2027-09-01", "2027-09-03")
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "S-1"))
		pasteBooking(t, env, user.ID, tripID, first)
		pasteBooking(t, env, user.ID, tripID, second)
		same(t, tripID, easy)

		// Deleted last, the plan has September's dates to give up, and is
		// counted from the start the bookings give, not from the first sent.
		tripID = planned(t, threeDays)
		pasteBooking(t, env, user.ID, tripID, stay("S-1", "Elsewhere", "2027-09-01", "2027-09-03"))
		pasteBooking(t, env, user.ID, tripID, first)
		pasteBooking(t, env, user.ID, tripID, second)
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "S-1"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-15")
		wantDays(t, env, tripID, map[string]int32{"Casa Dos": 1, "Casa Uno": 3, "Arrive": 1, "Beach": 2, "Ruins": 3})
	})

	// 12 June to 8 August is 57 days; to the 12 August the plan reaches
	// counted from the 8th, 61.
	t.Run("two bookings 57 days apart, in either order", func(t *testing.T) {
		june, august := stay("A-1", "Casa Uno", "2027-06-12", "2027-06-12"), stay("L-1", "Casa Dos", "2027-08-08", "2027-08-08")
		days := map[string]int{"Arrive": 1, "Ruins": 5}
		easy := planned(t, days)
		pasteBooking(t, env, user.ID, easy, june)
		pasteBooking(t, env, user.ID, easy, august)
		wantTripDates(t, env, easy, "2027-06-12", "2027-08-08")
		wantDays(t, env, easy, map[string]int32{"Casa Uno": 1, "Casa Dos": 58, "Arrive": 1, "Ruins": 5})

		tripID := planned(t, days)
		pasteBooking(t, env, user.ID, tripID, august)
		wantTripDates(t, env, tripID, "2027-08-08", "2027-08-12")
		pasteBooking(t, env, user.ID, tripID, june)
		same(t, tripID, easy)
	})

	// What is left of the order things came in: a plan made before the trip
	// had dates is counted from the first booking that dates it, and keeps
	// those dates while they sit within 60 days of the bookings.
	t.Run("a plan keeps the dates its first booking gave it, after that booking is gone", func(t *testing.T) {
		early, late := stay("E-1", "Casa Uno", "2027-06-05", "2027-06-06"), stay("A-1", "Casa Dos", "2027-06-12", "2027-06-15")
		tripID := planned(t, threeDays)
		pasteBooking(t, env, user.ID, tripID, early)
		pasteBooking(t, env, user.ID, tripID, late)
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "E-1"))
		wantTripDates(t, env, tripID, "2027-06-05", "2027-06-15")
		wantDays(t, env, tripID, map[string]int32{"Casa Dos": 8, "Arrive": 1, "Beach": 2, "Ruins": 3})

		tripID = planned(t, threeDays)
		pasteBooking(t, env, user.ID, tripID, late)
		pasteBooking(t, env, user.ID, tripID, early)
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "E-1"))
		wantTripDates(t, env, tripID, "2027-06-12", "2027-06-15")
		wantDays(t, env, tripID, map[string]int32{"Casa Dos": 1, "Arrive": 1, "Beach": 2, "Ruins": 3})
	})

	// The same of a plan that gave way: it is counted from the booking it
	// gave way to, here one sent by mistake, 81 days before the plan ends.
	t.Run("a plan that gave way keeps the dates that gave it, after that booking is gone", func(t *testing.T) {
		tripID := planned(t, map[string]int{"Arrive": 1, "Fly on": 41})
		pasteBooking(t, env, user.ID, tripID, stay("A-1", "Casa Uno", "2027-06-10", "2027-06-15"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-07-20")
		pasteBooking(t, env, user.ID, tripID, stay("S-1", "Elsewhere", "2027-05-01", "2027-05-01"))
		wantTripDates(t, env, tripID, "2027-05-01", "2027-06-15")
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "S-1"))
		wantTripDates(t, env, tripID, "2027-05-01", "2027-06-15")
		wantDays(t, env, tripID, map[string]int32{"Casa Uno": 41, "Arrive": 1, "Fly on": 41})
	})
}

// Only the bookings of people who can edit the trip now count toward its
// dates: its owner's and each accepted editor's. Every booked item still
// sits on its own day.
func TestTripDates_CountOnlyTheBookingsOfThoseWhoCanEditNow(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	owner, friend := datesTestUser(t, queries, "parent"), datesTestUser(t, queries, "friend")
	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-trip-dates-32ch!!")
	collab := handlers.NewCollaborateHandler(authSvc, env.Pool, nil, "https://app.example.test")
	answer := func(t *testing.T, handler http.HandlerFunc, userID uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		token, err := authSvc.GenerateAccessToken(userID)
		if err != nil {
			t.Fatalf("access token: %v", err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}
	rest := func(t *testing.T, handler http.HandlerFunc, userID uuid.UUID, method, path, body string) {
		t.Helper()
		if rec := answer(t, handler, userID, method, path, body); rec.Code >= 300 {
			t.Fatalf("%s %s: status %d, body %q", method, path, rec.Code, rec.Body.String())
		}
	}
	setRole := func(t *testing.T, tripID uuid.UUID, role string) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, "UPDATE trip_collaborators SET role = $2 WHERE trip_id = $1 AND user_id = $3", tripID, role, friend.ID); err != nil {
			t.Fatalf("set role: %v", err)
		}
	}
	// The owner's stay runs the 14th to the 20th; the friend's flights, the
	// 13th to the 21st.
	shared := func(t *testing.T) uuid.UUID {
		t.Helper()
		tripID := newTrip(t, env, owner.ID)
		pasteBooking(t, env, owner.ID, tripID, cancunShortStay)
		addEditor(t, queries, tripID, owner, friend)
		pasteBooking(t, env, friend.ID, tripID, cancunFlight)
		return tripID
	}
	all := map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2}
	ownersOnly := map[string]int32{cancunOutbound: 1, cancunReturn: 8, hotel: 1}

	t.Run("an editor's booking counts", func(t *testing.T) {
		tripID := shared(t)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, all)
	})

	t.Run("a viewer's does not, whatever they do with it", func(t *testing.T) {
		tripID := shared(t)
		// Someone else on the trip can edit it, which says nothing for the viewer.
		addEditor(t, queries, tripID, owner, datesTestUser(t, queries, "aunt"))
		pasteBooking(t, env, friend.ID, tripID, lateActivity)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-25")
		setRole(t, tripID, "viewer")
		// The role changed with no booking written: the dates wait for one.
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-25")

		later := time.Date(2027, 3, 30, 14, 0, 0, 0, time.UTC)
		if _, err := bookingHandler(env, "").UpdateBooking(auth.ContextWithUserID(ctx, friend.ID), connect.NewRequest(&toquiv1.UpdateBookingRequest{
			Id: bookingID(t, env, tripID, "XC-1"), StartTime: timestamppb.New(later),
		})); err != nil {
			t.Fatalf("UpdateBooking: %v", err)
		}
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 8, hotel: 1, "Xcaret Park": 17})

		if !pasteBooking(t, env, friend.ID, tripID, cancunFlight).WasUpdated {
			t.Fatal("the viewer's confirmation was not merged into the booking they have")
		}
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")

		deleteBooking(t, env, friend.ID, bookingID(t, env, tripID, "XC-1"))
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tripID, ownersOnly)
	})

	// Rows as a removal left them before it took the leaver's bookings along.
	t.Run("nor does an editor's whose invitation is not accepted, until they accept it", func(t *testing.T) {
		tripID := shared(t)
		if _, err := env.Pool.Exec(ctx, "UPDATE trip_collaborators SET accepted_at = NULL WHERE trip_id = $1", tripID); err != nil {
			t.Fatalf("unaccept: %v", err)
		}
		pasteBooking(t, env, owner.ID, tripID, cancunShortStay)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")

		var token string
		if err := env.Pool.QueryRow(ctx, "SELECT invite_token FROM trip_collaborators WHERE trip_id = $1", tripID).Scan(&token); err != nil {
			t.Fatalf("read invite token: %v", err)
		}
		rest(t, collab.HandleAcceptInvite, friend.ID, http.MethodPost, "/api/trips/accept-invite", `{"token":"`+token+`"}`)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, all)
	})

	t.Run("a viewer made an editor counts from the next booking written", func(t *testing.T) {
		tripID := shared(t)
		setRole(t, tripID, "viewer")
		pasteBooking(t, env, owner.ID, tripID, cancunShortStay)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		setRole(t, tripID, "editor")
		pasteBooking(t, env, owner.ID, tripID, cancunShortStay)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, all)
	})

	t.Run("a collaborator removed takes their bookings off the trip, and coming back attaches none of them", func(t *testing.T) {
		tripID := shared(t)
		// Neither what they have on another trip nor what another editor has
		// on this one is any part of it.
		other := newTrip(t, env, owner.ID)
		addEditor(t, queries, other, owner, friend)
		pasteBooking(t, env, friend.ID, other, cancunFlight)
		aunt := datesTestUser(t, queries, "aunt")
		addEditor(t, queries, tripID, owner, aunt)
		pasteBooking(t, env, aunt.ID, tripID, eveningCruise)
		path := "/api/trips/" + tripID.String()
		rest(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, path+"/collaborators/"+friend.Email, "")
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		left := map[string]int32{hotel: 1, "Dinner cruise": 2}
		wantDays(t, env, tripID, left)
		wantTripDates(t, env, other, "2027-03-13", "2027-03-21")
		wantDays(t, env, other, map[string]int32{cancunOutbound: 1, cancunReturn: 9})

		var theirs string
		var onNoTrip, elsewhere int
		if err := env.Pool.QueryRow(ctx, `SELECT COALESCE(MIN(id::text) FILTER (WHERE trip_id IS NULL), ''),
				COUNT(*) FILTER (WHERE trip_id IS NULL), COUNT(*) FILTER (WHERE trip_id = $2)
			FROM bookings WHERE user_id = $1`, friend.ID, other).Scan(&theirs, &onNoTrip, &elsewhere); err != nil {
			t.Fatalf("their bookings: %v", err)
		}
		if onNoTrip != 1 || elsewhere != 1 {
			t.Fatalf("they have %d bookings on no trip and %d on their other trip, want one of each", onNoTrip, elsewhere)
		}

		// It is theirs to edit or delete, and nothing of the trip's any more.
		_, err := bookingHandler(env, cancunFlight).IngestBooking(auth.ContextWithUserID(ctx, friend.ID),
			connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"}))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("a removed collaborator sending a confirmation to the trip: %v, want permission denied", err)
		}
		if _, err := bookingHandler(env, "").UpdateBooking(auth.ContextWithUserID(ctx, friend.ID), connect.NewRequest(&toquiv1.UpdateBookingRequest{
			Id: theirs, StartTime: timestamppb.New(time.Date(2027, 3, 10, 14, 0, 0, 0, time.UTC)),
		})); err != nil {
			t.Fatalf("UpdateBooking: %v", err)
		}
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tripID, left)

		rest(t, collab.HandleInvite, owner.ID, http.MethodPost, path+"/invite", `{"email":"`+friend.Email+`","role":"editor"}`)
		var token string
		if err := env.Pool.QueryRow(ctx, "SELECT invite_token FROM trip_collaborators WHERE trip_id = $1 AND email = $2", tripID, friend.Email).Scan(&token); err != nil {
			t.Fatalf("read invite token: %v", err)
		}
		rest(t, collab.HandleAcceptInvite, friend.ID, http.MethodPost, "/api/trips/accept-invite", `{"token":"`+token+`"}`)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
		wantDays(t, env, tripID, left)

		pasteBooking(t, env, friend.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2, "Dinner cruise": 3})
	})

	t.Run("a removal that cannot get the trip's lock says to try again, and removes nobody", func(t *testing.T) {
		tripID := shared(t)
		tx, err := env.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "SELECT 1 FROM trips WHERE id = $1 FOR NO KEY UPDATE", tripID); err != nil {
			t.Fatalf("lock trip: %v", err)
		}
		path := "/api/trips/" + tripID.String() + "/collaborators/" + friend.Email
		began := time.Now()
		rec := answer(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, path, "")
		if took := time.Since(began); took > 10*time.Second {
			t.Errorf("it took %v to say so", took)
		}
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("a removal on a held trip: status %d, body %q, want 503 and to try again", rec.Code, rec.Body.String())
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("free the trip: %v", err)
		}
		wantDays(t, env, tripID, all)
		rest(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, path, "")
		wantDays(t, env, tripID, map[string]int32{hotel: 1})
	})

	t.Run("nor does an acceptance, which can then be made again", func(t *testing.T) {
		tripID := newTrip(t, env, owner.ID)
		if rec := answer(t, collab.HandleInvite, owner.ID, http.MethodPost, "/api/trips/"+tripID.String()+"/invite", `{"email":"`+friend.Email+`","role":"editor"}`); rec.Code != http.StatusCreated {
			t.Fatalf("invite: status %d, body %q", rec.Code, rec.Body.String())
		}
		var token string
		if err := env.Pool.QueryRow(ctx, "SELECT invite_token FROM trip_collaborators WHERE trip_id = $1", tripID).Scan(&token); err != nil {
			t.Fatalf("read token: %v", err)
		}
		tx, err := env.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "SELECT 1 FROM trips WHERE id = $1 FOR NO KEY UPDATE", tripID); err != nil {
			t.Fatalf("lock trip: %v", err)
		}
		body := `{"token":"` + token + `"}`
		rec := answer(t, collab.HandleAcceptInvite, friend.ID, http.MethodPost, "/api/trips/accept-invite", body)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "try again") {
			t.Fatalf("an acceptance on a held trip: status %d, body %q, want 503 and to try again", rec.Code, rec.Body.String())
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("free the trip: %v", err)
		}
		rest(t, collab.HandleAcceptInvite, friend.ID, http.MethodPost, "/api/trips/accept-invite", body)
	})

	// As a link left things before it moved a booking's items: the booking is
	// on another trip, and what it left here is the trip's.
	t.Run("a removal leaves an item whose booking is on another trip", func(t *testing.T) {
		tripID, other := shared(t), newTrip(t, env, owner.ID)
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET trip_id = $2 WHERE trip_id = $1 AND user_id = $3", tripID, other, friend.ID); err != nil {
			t.Fatalf("move booking: %v", err)
		}
		rest(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, "/api/trips/"+tripID.String()+"/collaborators/"+friend.Email, "")
		wantDays(t, env, tripID, ownersOnly)
	})

	t.Run("the owner's bookings stay, should the owner have been a collaborator too", func(t *testing.T) {
		tripID := shared(t)
		addEditor(t, queries, tripID, owner, owner)
		rest(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, "/api/trips/"+tripID.String()+"/collaborators/"+owner.Email, "")
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, all)
		var theirs int
		if err := env.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM bookings WHERE user_id = $1 AND trip_id = $2", owner.ID, tripID).Scan(&theirs); err != nil {
			t.Fatalf("count bookings: %v", err)
		}
		if theirs != 1 {
			t.Errorf("the owner has %d bookings on the trip, want the one they had", theirs)
		}
	})

	t.Run("someone invited as a viewer never counts", func(t *testing.T) {
		tripID := shared(t)
		path := "/api/trips/" + tripID.String()
		rest(t, collab.HandleRemoveCollaborator, owner.ID, http.MethodDelete, path+"/collaborators/"+friend.Email, "")
		rest(t, collab.HandleInvite, owner.ID, http.MethodPost, path+"/invite", `{"email":"`+friend.Email+`","role":"viewer"}`)
		var token string
		if err := env.Pool.QueryRow(ctx, "SELECT invite_token FROM trip_collaborators WHERE trip_id = $1", tripID).Scan(&token); err != nil {
			t.Fatalf("read invite token: %v", err)
		}
		rest(t, collab.HandleAcceptInvite, friend.ID, http.MethodPost, "/api/trips/accept-invite", `{"token":"`+token+`"}`)
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-20")
	})
}

// Dates that would run past 60 days are likelier two trips, or a year read
// wrong, than one: the trip keeps exactly what it had.
func TestIngestBooking_DatesPastSixtyDaysAreNotTaken(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	june := func(t *testing.T) uuid.UUID {
		t.Helper()
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-15"))
		plan(t, env, tripID, map[string]int{"Louvre": 1, "Versailles": 5})
		return tripID
	}

	t.Run("a booking 99 days before the trip, sent to it by mistake", func(t *testing.T) {
		tripID := june(t)
		pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2027-03-03", "2027-03-03"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-15")
		wantDays(t, env, tripID, map[string]int32{"Hôtel du Nord": 1, "Louvre": 1, "Versailles": 5, "Casa do Alto": 1})
	})

	t.Run("61 days from first to last", func(t *testing.T) {
		tripID := june(t)
		pasteBooking(t, env, user.ID, tripID, stay("LYO-1", "Le Tilleul", "2027-08-10", "2027-08-10"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-15")
	})

	t.Run("60 days from first to last", func(t *testing.T) {
		tripID := june(t)
		pasteBooking(t, env, user.ID, tripID, stay("LYO-1", "Le Tilleul", "2027-08-09", "2027-08-09"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-08-09")
		wantDays(t, env, tripID, map[string]int32{"Hôtel du Nord": 1, "Louvre": 1, "Versailles": 5, "Le Tilleul": 61})
	})

	// Imported on 23 December 2026: two years out is 23 December 2028.
	t.Run("a booking more than two years out counts for nothing", func(t *testing.T) {
		tripID := june(t)
		pasteBooking(t, env, user.ID, tripID, stay("FAR-1", "A year read wrong", "2028-12-24", "2028-12-26"))
		pasteBooking(t, env, user.ID, tripID, stay("LYO-1", "Le Tilleul", "2027-06-16", "2027-06-18"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-18")

		undated := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, undated, stay("FAR-1", "A year read wrong", "2028-12-24", "2028-12-26"))
		wantTripDates(t, env, undated, "", "")
		pasteBooking(t, env, user.ID, undated, stay("NEAR-1", "Two years to the day", "2028-12-23", "2028-12-23"))
		wantTripDates(t, env, undated, "2028-12-23", "2028-12-23")
	})

	t.Run("an undated trip stays undated", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, stay("SAB-1", "A term abroad", "2027-06-10", "2027-08-10"))
		wantTripDates(t, env, tripID, "", "")
	})

	// Day 40 is 19 July: 60 days after 20 May, 61 after 19 May.
	t.Run("a plan keeps its dates up to 60 days, and past that gives way to the bookings", func(t *testing.T) {
		tripID := june(t)
		plan(t, env, tripID, map[string]int{"Fly home, eventually": 40})
		pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2027-05-20", "2027-05-20"))
		wantTripDates(t, env, tripID, "2027-05-20", "2027-07-19")
		wantDays(t, env, tripID, map[string]int32{"Casa do Alto": 1, "Hôtel du Nord": 22, "Louvre": 22, "Versailles": 26, "Fly home, eventually": 61})

		// Counted from the new start, day 40 is 27 June.
		tripID = june(t)
		plan(t, env, tripID, map[string]int{"Fly home, eventually": 40})
		pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2027-05-19", "2027-05-19"))
		wantTripDates(t, env, tripID, "2027-05-19", "2027-06-27")
		wantDays(t, env, tripID, map[string]int32{"Casa do Alto": 1, "Hôtel du Nord": 23, "Louvre": 1, "Versailles": 5, "Fly home, eventually": 40})
	})
}

// When bookings move the start, nothing on the plan changes calendar date:
// what was planned for the 15th is still on the 15th, whatever day number
// that now is. So no shift loses a day, and each can be undone.
func TestIngestBooking_AMovedStartKeepsThePlanOnItsDates(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")

	t.Run("earlier, as a booking before the others arrives", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunShortStay)
		pasteBooking(t, env, user.ID, tripID, cancunTransfer)
		plan(t, env, tripID, map[string]int{"Tacos on the 15th": 2, "Buy sunscreen": 0})
		wantDays(t, env, tripID, map[string]int32{hotel: 1, voucher: 0, "Tacos on the 15th": 2, "Buy sunscreen": 0})

		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{
			cancunOutbound: 1, cancunReturn: 9, hotel: 2,
			"Tacos on the 15th": 3,
			voucher:             0,
			"Buy sunscreen":     0,
		})
	})

	t.Run("a booked item with no time that the traveler put on a day", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunShortStay)
		pasteBooking(t, env, user.ID, tripID, cancunTransfer)
		if _, err := env.Pool.Exec(ctx,
			"UPDATE itinerary_items SET day_number = 1 WHERE trip_id = $1 AND title = $2", tripID, voucher); err != nil {
			t.Fatalf("place voucher: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 9, hotel: 2, voucher: 2})
	})

	t.Run("never later than a planned day: a postponed stay", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		flight := pasteBooking(t, env, user.ID, tripID, cancunFlight).Booking
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		days := map[string]int{}
		want := map[string]int32{}
		for day := 1; day <= 8; day++ {
			days[fmt.Sprintf("Day %d", day)] = day
			want[fmt.Sprintf("Day %d", day)] = int32(day)
		}
		plan(t, env, tripID, days)

		deleteBooking(t, env, user.ID, flight.Id)
		repaste(t, env, user.ID, tripID, stay("HTC-88204417", hotel, "2027-03-20", "2027-03-28"))
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-28")
		want[hotel] = 8
		wantDays(t, env, tripID, want)
	})

	t.Run("one planned item on the first day holds the start", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		early := pasteBooking(t, env, user.ID, tripID, stay("A-1", "Casa Uno", "2027-03-13", "2027-03-14")).Booking
		pasteBooking(t, env, user.ID, tripID, stay("B-1", "Casa Dos", "2027-03-20", "2027-03-21"))
		plan(t, env, tripID, map[string]int{"Land": 1})
		deleteBooking(t, env, user.ID, early.Id)
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{"Land": 1, "Casa Dos": 8})
	})

	t.Run("a confirmation corrected and corrected back", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		plan(t, env, tripID, map[string]int{"Pack": 1, "Beach": 2})
		remerge := func(parsedJSON string) {
			t.Helper()
			repaste(t, env, user.ID, tripID, parsedJSON)
		}

		remerge(stay("HTC-88204417", hotel, "2027-03-14", "2027-03-22"))
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-22")
		wantDays(t, env, tripID, map[string]int32{hotel: 2, "Pack": 1, "Beach": 2})

		remerge(cancunResort + " ") // in a mail of its own
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{hotel: 1, "Pack": 1, "Beach": 2})
	})

	t.Run("later, when nothing is planned before the new start", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		pasteBooking(t, env, user.ID, tripID, cancunTransfer)
		plan(t, env, tripID, map[string]int{"Tacos on the 15th": 3, "Buy sunscreen": 0})
		if _, err := env.Pool.Exec(ctx,
			"UPDATE itinerary_items SET day_number = 9 WHERE trip_id = $1 AND title = $2", tripID, voucher); err != nil {
			t.Fatalf("place voucher: %v", err)
		}

		if !pasteBooking(t, env, user.ID, tripID, cancunShortStay).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		// The stay now ends on the 20th; the transfer put on the 21st holds the end.
		wantTripDates(t, env, tripID, "2027-03-14", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{hotel: 1, "Tacos on the 15th": 2, voucher: 8, "Buy sunscreen": 0})
	})
}

// A booking sent to the wrong trip moves its dates like any other, within
// the bounds. Deleting it is the remedy: the booking's items go, the dates
// come back, and the plan is where it was.
func TestDeleteBooking_PutsTheDatesAndThePlanBack(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-15"))
	plan(t, env, tripID, map[string]int{"Louvre": 1, "Orsay": 2, "Versailles": 5})
	before := map[string]int32{"Hôtel du Nord": 1, "Louvre": 1, "Orsay": 2, "Versailles": 5}
	wantDays(t, env, tripID, before)

	stray := pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2027-05-25", "2027-05-27")).Booking
	wantTripDates(t, env, tripID, "2027-05-25", "2027-06-15")
	wantDays(t, env, tripID, map[string]int32{"Casa do Alto": 1, "Hôtel du Nord": 17, "Louvre": 17, "Orsay": 18, "Versailles": 21})

	deleteBooking(t, env, user.ID, stray.Id)
	wantTripDates(t, env, tripID, "2027-06-10", "2027-06-15")
	wantDays(t, env, tripID, before)

	t.Run("someone else's booking is not theirs to delete", func(t *testing.T) {
		other := datesTestUser(t, queries, "stranger")
		var hotelID string
		if err := env.Pool.QueryRow(context.Background(), "SELECT id::text FROM bookings WHERE trip_id = $1", tripID).Scan(&hotelID); err != nil {
			t.Fatalf("find booking: %v", err)
		}
		deleteBooking(t, env, other.ID, hotelID)
		wantDays(t, env, tripID, before)
	})

	t.Run("the last booking takes the dates with it, and the trip is dated afresh by the next", func(t *testing.T) {
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "PAR-1"))
		wantTripDates(t, env, tripID, "", "")
		wantDays(t, env, tripID, map[string]int32{"Louvre": 1, "Orsay": 2, "Versailles": 5})

		pasteBooking(t, env, user.ID, tripID, stay("ROM-1", "Albergo Sole", "2027-09-02", "2027-09-04"))
		wantTripDates(t, env, tripID, "2027-09-02", "2027-09-06")
		wantDays(t, env, tripID, map[string]int32{"Albergo Sole": 1, "Louvre": 1, "Orsay": 2, "Versailles": 5})
	})

	// The plan has no dates of its own once the trip has none: it keeps the
	// day numbers it had, shifted or not, and the next booking counts them
	// from its own start.
	t.Run("a plan that had been shifted keeps the day numbers it has", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-15"))
		plan(t, env, tripID, map[string]int{"Louvre": 1, "Orsay": 2, "Versailles": 5})
		pasteBooking(t, env, user.ID, tripID, stay("LIS-1", "Casa do Alto", "2027-05-25", "2027-05-27"))
		shifted := map[string]int32{"Louvre": 17, "Orsay": 18, "Versailles": 21}

		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "PAR-1"))
		wantTripDates(t, env, tripID, "2027-05-25", "2027-06-14")
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "LIS-1"))
		wantTripDates(t, env, tripID, "", "")
		wantDays(t, env, tripID, shifted)

		pasteBooking(t, env, user.ID, tripID, stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-15"))
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-30")
		shifted["Hôtel du Nord"] = 1
		wantDays(t, env, tripID, shifted)
	})
}

// A booked item sits on the day its booking's own local date gives, at
// import, after a merge or an edit, and through any change of the start.
func TestBookedItem_IsPlacedByItsBookingsOwnDate(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	authCtx := auth.ContextWithUserID(ctx, user.ID)
	itemStart := func(t *testing.T, tripID uuid.UUID, title string) time.Time {
		t.Helper()
		var start time.Time
		if err := env.Pool.QueryRow(ctx,
			"SELECT start_time FROM itinerary_items WHERE trip_id = $1 AND title = $2", tripID, title).Scan(&start); err != nil {
			t.Fatalf("read item start: %v", err)
		}
		return start
	}

	t.Run("a corrected confirmation moves the item and its times", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		if !pasteBooking(t, env, user.ID, tripID, stay("HTC-88204417", hotel, "2027-03-06", "2027-03-14")).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		wantTripDates(t, env, tripID, "2027-03-06", "2027-03-14")
		wantDays(t, env, tripID, map[string]int32{hotel: 1})
		if got, want := itemStart(t, tripID, hotel), time.Date(2027, 3, 6, 20, 0, 0, 0, time.UTC); !got.Equal(want) {
			t.Errorf("hotel item starts %v, want its booking's new start %v", got, want)
		}
	})

	t.Run("an edit moves the item, the dates and the plan", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		b := pasteBooking(t, env, user.ID, tripID, cancunResort).Booking
		plan(t, env, tripID, map[string]int{"Tacos on the 15th": 3})
		newStart := time.Date(2027, 3, 11, 20, 0, 0, 0, time.UTC)
		if _, err := bookingHandler(env, "").UpdateBooking(authCtx, connect.NewRequest(&toquiv1.UpdateBookingRequest{
			Id: b.Id, StartTime: timestamppb.New(newStart),
		})); err != nil {
			t.Fatalf("UpdateBooking: %v", err)
		}
		wantTripDates(t, env, tripID, "2027-03-11", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{hotel: 1, "Tacos on the 15th": 5})
		if got := itemStart(t, tripID, hotel); !got.Equal(newStart) {
			t.Errorf("hotel item starts %v, want its booking's new start %v", got, newStart)
		}
	})

	// 23:30 at -04:00 on 10 June is already the 11th in UTC, and nothing
	// names a zone to read it in.
	const lateDeparture = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"OFF-1","provider":"Maple Air","title":"Toronto to Paris",
		"details":{"legs":[{"flight_number":"MA 880","departure_airport":"YYZ","arrival_airport":"CDG",
			"departure_time":"2027-06-10T23:30:00-04:00","arrival_time":"2027-06-11T12:30:00+02:00"}]}}`
	t.Run("a flight with an offset and no zone is on the day its ticket says", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, lateDeparture)
		wantTripDates(t, env, tripID, "2027-06-10", "2027-06-11")
		wantDays(t, env, tripID, map[string]int32{"Flight YYZ → CDG (MA 880)": 1})
	})

	// The return leaves Cancun at 23:30 on the 21st, the 22nd in UTC.
	const lateReturn = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"OFF-2","provider":"Maple Air","title":"Ottawa to Cancun and back",
		"details":{"legs":[
			{"flight_number":"MA 451","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T12:40:00","departure_timezone":"America/Toronto"},
			{"flight_number":"MA 1813","departure_airport":"CUN","arrival_airport":"YOW","departure_time":"2027-03-21T23:30:00-05:00","arrival_time":"2027-03-22T05:14:00-04:00"}]}}`
	t.Run("a return with an offset and no zone keeps its day through a start change", func(t *testing.T) {
		start := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
		end := time.Date(2027, 3, 22, 0, 0, 0, 0, time.UTC)
		tripSvc := trip.NewService(env.Pool)
		tr, err := tripSvc.Create(ctx, user.ID, "March break", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, lateReturn)
		const out, back = "Flight YOW → CUN (MA 451)", "Flight CUN → YOW (MA 1813)"
		wantDays(t, env, tr.ID, map[string]int32{out: 1, back: 9})

		if _, err := handlers.NewTripHandler(tripSvc, nil, nil, queries).UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tr.ID.String(), StartDate: "2027-03-12",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		wantDays(t, env, tr.ID, map[string]int32{out: 2, back: 10})
	})

	const oneWay = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"QX7RTM","provider":"Maple Air",
		"title":"Ottawa to Cancun round-trip flight",
		"details":{"legs":[
			{"flight_number":"MA 451","departure_airport":"Ottawa (YOW)","arrival_airport":"Toronto (YYZ)","departure_time":"2027-03-13T06:10:00","arrival_time":"2027-03-13T07:15:00","departure_timezone":"America/Toronto"},
			{"flight_number":"MA 1812","departure_airport":"Toronto (YYZ)","arrival_airport":"Cancun (CUN)","departure_time":"2027-03-13T09:05:00","arrival_time":"2027-03-13T12:40:00","departure_timezone":"America/Toronto"}]}}`
	t.Run("a journey the booking no longer has leaves the plan", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		// As a mail for the way out alone left it before journeys were kept.
		if _, err := env.Pool.Exec(ctx, `UPDATE bookings SET details_json =
			jsonb_build_object('legs', jsonb_build_array(details_json->'legs'->0, details_json->'legs'->1)) WHERE trip_id = $1`, tripID); err != nil {
			t.Fatalf("overwrite booking: %v", err)
		}
		if !pasteBooking(t, env, user.ID, tripID, oneWay).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-13")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1})
	})

	t.Run("a journey the booking gains joins the plan", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, oneWay)
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1})
		if !pasteBooking(t, env, user.ID, tripID, cancunFlight).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1, cancunReturn: 9})
	})

	t.Run("but not when its owner may no longer edit the trip, though the item it has takes its new times", func(t *testing.T) {
		editor := datesTestUser(t, queries, "editor")
		tripID := newTrip(t, env, user.ID)
		addEditor(t, queries, tripID, user, editor)
		pasteBooking(t, env, editor.ID, tripID, oneWay)
		if _, err := env.Pool.Exec(ctx, "UPDATE trip_collaborators SET role = 'viewer' WHERE trip_id = $1", tripID); err != nil {
			t.Fatalf("demote editor: %v", err)
		}
		late := strings.ReplaceAll(cancunFlight, "2027-03-13", "2027-03-14")
		if !pasteBooking(t, env, editor.ID, tripID, late).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		// Theirs was the only booking and no longer counts, so the trip has no
		// dates and no day but the first to put the item on.
		wantTripDates(t, env, tripID, "", "")
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1})
		if got, want := itemStart(t, tripID, cancunOutbound), time.Date(2027, 3, 14, 10, 10, 0, 0, time.UTC); !got.Equal(want) {
			t.Errorf("outbound item starts %v, want its booking's new start %v", got, want)
		}
	})

	// The trip has its dates, so a confirmation that names no year and is
	// read into the one just gone is moved on a year, legs and all.
	t.Run("a flight read into last year is on the days its ticket means", func(t *testing.T) {
		start := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
		end := time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
		tr, err := trip.NewService(env.Pool).Create(ctx, user.ID, "March break", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, strings.ReplaceAll(cancunFlight, "2027-03-", "2026-03-"))
		wantDays(t, env, tr.ID, map[string]int32{cancunOutbound: 1, cancunReturn: 9})
	})

	t.Run("a re-import that changes nothing leaves what the traveler did to the items", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		if _, err := env.Pool.Exec(ctx, "DELETE FROM itinerary_items WHERE trip_id = $1 AND title = $2", tripID, cancunOutbound); err != nil {
			t.Fatalf("delete item: %v", err)
		}
		if _, err := env.Pool.Exec(ctx,
			"UPDATE itinerary_items SET day_number = 8 WHERE trip_id = $1 AND title = $2", tripID, cancunReturn); err != nil {
			t.Fatalf("move item: %v", err)
		}
		if !pasteBooking(t, env, user.ID, tripID, cancunFlight).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		wantDays(t, env, tripID, map[string]int32{cancunReturn: 8})
	})

	t.Run("an item the traveler deleted is made again by neither a re-import nor an edit", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		b := pasteBooking(t, env, user.ID, tripID, cancunFlight).Booking
		if _, err := env.Pool.Exec(ctx, "DELETE FROM itinerary_items WHERE trip_id = $1 AND title = $2", tripID, cancunReturn); err != nil {
			t.Fatalf("delete item: %v", err)
		}
		if !pasteBooking(t, env, user.ID, tripID, cancunFlight).WasUpdated {
			t.Fatalf("the second confirmation was not merged into the first")
		}
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1})
		if _, err := bookingHandler(env, "").UpdateBooking(authCtx, connect.NewRequest(&toquiv1.UpdateBookingRequest{
			Id: b.Id, Title: "Flights",
		})); err != nil {
			t.Fatalf("UpdateBooking: %v", err)
		}
		wantDays(t, env, tripID, map[string]int32{cancunOutbound: 1})
	})

	t.Run("nor does one refused because the person has edited the booking", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunFlight)
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET edited_by_person = TRUE WHERE trip_id = $1", tripID); err != nil {
			t.Fatalf("edit booking: %v", err)
		}
		if _, err := env.Pool.Exec(ctx, "DELETE FROM itinerary_items WHERE trip_id = $1 AND title = $2", tripID, cancunOutbound); err != nil {
			t.Fatalf("delete item: %v", err)
		}
		if pasteBooking(t, env, user.ID, tripID, cancunFlight).WasUpdated {
			t.Fatalf("the edited booking was overwritten")
		}
		wantDays(t, env, tripID, map[string]int32{cancunReturn: 9})
		var items int
		if err := env.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM itinerary_items WHERE trip_id = $1", tripID).Scan(&items); err != nil {
			t.Fatalf("count items: %v", err)
		}
		if items != 1 {
			t.Errorf("%d items, want the one that was there", items)
		}
	})
}

// roundTrip is a flight from Ottawa to Cancun and home by the dates of its
// two directions; its item for the way home is homeward.
func roundTrip(title, out, back string) string {
	return fmt.Sprintf(`{"type":"flight","mail_kind":"itinerary","confirmation_code":"RT-1","provider":"Maple Air","title":%q,
		"start_time":"%[2]sT08:00:00","timezone":"America/Toronto","details":{"flight_number":"MA 1","legs":[
		{"flight_number":"MA 1","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"%[2]sT08:00:00","arrival_time":"%[2]sT12:00:00","departure_timezone":"America/Toronto"},
		{"flight_number":"MA 2","departure_airport":"CUN","arrival_airport":"YOW","departure_time":"%[3]sT12:00:00","arrival_time":"%[3]sT17:00:00","departure_timezone":"America/Cancun"}]}}`, title, out, back)
}

const (
	outbound = "Flight YOW → CUN (MA 1)"
	homeward = "Flight CUN → YOW (MA 2)"
	// Mails about the way home alone, sent under the round trip's code.
	homeWithLegs = `{"type":"flight","mail_kind":"notice","confirmation_code":"RT-1","provider":"Maple Air","title":"Check in for your flight home",
		"start_time":"2027-03-21T13:00:00","timezone":"America/Cancun","departure_location":"Cancun","details":{"flight_number":"MA 2","legs":[
		{"flight_number":"MA 2","departure_airport":"Cancun (CUN)","arrival_airport":"YOW - Ottawa","departure_time":"2027-03-21T13:00:00","arrival_time":"2027-03-21T18:00:00","departure_timezone":"America/Cancun"}]}}`
	homeNoLegs = `{"type":"flight","mail_kind":"notice","confirmation_code":"RT-1","provider":"Maple Air","title":"Check in for your flight home",
		"start_time":"2027-03-21T13:00:00","timezone":"America/Cancun","details":{"flight_number":"MA 2","departure_airport":"CUN","arrival_airport":"YOW"}}`
	homeBare = `{"type":"flight","mail_kind":"notice","confirmation_code":"RT-1","provider":"Maple Air","title":"Check in for your flight home",
		"start_time":"2027-03-21T13:00:00","timezone":"America/Cancun"}`
	outNoLegs = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"RT-1","provider":"Maple Air","title":"Spring break flights",
		"start_time":"2027-03-13T08:00:00","end_time":"2027-03-13T12:00:00-05:00","timezone":"America/Toronto",
		"details":{"flight_number":"MA 1","departure_airport":"YOW","arrival_airport":"CUN"}}`
)

// planLines is every item of a trip, in order, as "title | part | date | day |
// start | end | zone", times in UTC.
func planLines(t *testing.T, env *TestEnv, tripID uuid.UUID) []string {
	t.Helper()
	var lines []string
	if err := env.Pool.QueryRow(context.Background(), `SELECT COALESCE(array_agg(concat_ws(' | ', title, COALESCE(booking_part::text, '-'),
			COALESCE(booking_date::text, '-'), day_number, COALESCE(to_char(start_time AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), '-'),
			COALESCE(to_char(end_time AT TIME ZONE 'UTC', 'MM-DD HH24:MI'), '-'), COALESCE(timezone, '-')) ORDER BY title COLLATE "C", id), '{}')
		FROM itinerary_items WHERE trip_id = $1`, tripID).Scan(&lines); err != nil {
		t.Fatalf("list items: %v", err)
	}
	return lines
}

func wantPlanLines(t *testing.T, env *TestEnv, tripID uuid.UUID, want ...string) {
	t.Helper()
	if got := planLines(t, env, tripID); !slices.Equal(got, want) {
		t.Errorf("plan:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// A mail about the flight home, such as its check-in reminder, comes under
// the round trip's code and is merged into it.
func TestIngestBooking_AMailForALaterFlightLeavesTheOutbound(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	const (
		out  = outbound + " | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto"
		home = homeward + " | 1 | 2027-03-21 | 9 | 03-21 18:00 | - | America/Cancun"
	)
	for _, tc := range []struct {
		name          string
		first, second string
		want          []string
	}{
		{"with legs", roundTrip(outbound, "2027-03-13", "2027-03-20"), homeWithLegs, []string{home, out}},
		{"without legs", roundTrip(outbound, "2027-03-13", "2027-03-20"), homeNoLegs, []string{home, out}},
		{"with a date and no more", roundTrip(outbound, "2027-03-13", "2027-03-21"), strings.Replace(homeBare, "T13:00", "T12:00", 1), []string{strings.Replace(home, "18:00", "17:00", 1), out}},
		{"a mail for the way out, without legs", strings.ReplaceAll(roundTrip(outbound, "2027-03-13", "2027-03-21"), "T12:00:00\",\"arrival_time\":\"2027-03-21", "T13:00:00\",\"arrival_time\":\"2027-03-21"), outNoLegs, []string{home, out}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user.ID)
			pasteBooking(t, env, user.ID, tripID, tc.first)
			for range 2 {
				repaste(t, env, user.ID, tripID, tc.second)
				wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
				wantPlanLines(t, env, tripID, tc.want...)
			}
		})
	}
}

// A flight's end is believed as FlightEnd believes it. A round trip whose
// return is only its end would otherwise stretch over the whole trip.
func TestBookedItem_AFlightEndsWithinTwoDays(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripID := newTrip(t, env, user.ID)
	mail := strings.Replace(outNoLegs, "2027-03-13T12:00:00-05:00", "2027-03-21T12:00:00-05:00", 1)
	pasteBooking(t, env, user.ID, tripID, mail)
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	wantPlanLines(t, env, tripID, outbound+" | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto")
	repaste(t, env, user.ID, tripID, outNoLegs)
	wantPlanLines(t, env, tripID, outbound+" | 0 | 2027-03-13 | 1 | 03-13 13:00 | 03-13 17:00 | America/Toronto")
}

// An item of a booking from before its part and date were kept stays on the
// calendar date it is shown on when the start moves, is no part of the plan
// the dates are fitted to, and goes with its booking.
func TestBookedItem_WithNoPartKeepsTheDateItIsShownOn(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	forget := func(tripID uuid.UUID, title string) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET booking_part = NULL, booking_date = NULL WHERE trip_id = $1 AND title = $2", tripID, title); err != nil {
			t.Fatalf("forget part: %v", err)
		}
	}

	t.Run("when a person moves the start", func(t *testing.T) {
		start, end := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
		tripSvc := trip.NewService(env.Pool)
		tr, err := tripSvc.Create(ctx, user.ID, "Dated", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, eveningCruise)
		pasteBooking(t, env, user.ID, tr.ID, cancunTransfer)
		forget(tr.ID, "Dinner cruise")
		forget(tr.ID, voucher)
		plan(t, env, tr.ID, map[string]int{"Beach": 2})
		for _, step := range []struct {
			start  time.Time
			cruise int32
		}{
			{start.AddDate(0, 0, -2), 5},
			{start.AddDate(0, 0, 1), 2},
			{start.AddDate(-1, 0, 0), 2},
			{start.AddDate(0, 0, 1), 2},
			{start.AddDate(0, 0, 5), 1},
		} {
			if _, err := tripSvc.Update(ctx, user.ID, tr.ID, "", "", "", &step.start, nil, nil, "", "", "", ""); err != nil {
				t.Fatalf("move start: %v", err)
			}
			wantDays(t, env, tr.ID, map[string]int32{"Dinner cruise": step.cruise, voucher: 0, "Beach": 2})
		}
		deleteBooking(t, env, user.ID, bookingID(t, env, tr.ID, "DC-7"))
		wantDays(t, env, tr.ID, map[string]int32{voucher: 0, "Beach": 2})
	})

	// The migration made the outbound's item part 0, and only then does the
	// booking, overwritten before it by a mail for the way home, have its
	// items matched: the way home is its one part.
	t.Run("and one that had a part another item is found to be keeps its date", func(t *testing.T) {
		start, end := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
		tripSvc := trip.NewService(env.Pool)
		tr, err := tripSvc.Create(ctx, user.ID, "Dated", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		pasteBooking(t, env, user.ID, tr.ID, roundTrip(outbound, "2027-03-13", "2027-03-21"))
		forget(tr.ID, homeward)
		if _, err := env.Pool.Exec(ctx, `UPDATE bookings SET start_time = '2027-03-21T17:00:00Z', timezone = 'America/Cancun',
			details_json = jsonb_build_object('legs', jsonb_build_array(details_json->'legs'->1)) WHERE trip_id = $1`, tr.ID); err != nil {
			t.Fatalf("overwrite booking: %v", err)
		}
		repaste(t, env, user.ID, tr.ID, homeWithLegs)
		wantPlanLines(t, env, tr.ID, homeward+" | 0 | 2027-03-21 | 9 | 03-21 18:00 | - | America/Cancun",
			outbound+" | - | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto")
		earlier := start.AddDate(0, 0, -2)
		if _, err := tripSvc.Update(ctx, user.ID, tr.ID, "", "", "", &earlier, nil, nil, "", "", "", ""); err != nil {
			t.Fatalf("move start: %v", err)
		}
		wantDays(t, env, tr.ID, map[string]int32{homeward: 11, outbound: 3})
	})

	t.Run("beside a plan that keeps its dates", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		pasteBooking(t, env, user.ID, tripID, eveningCruise)
		forget(tripID, "Dinner cruise")
		plan(t, env, tripID, map[string]int{"Beach": 2})
		pasteBooking(t, env, user.ID, tripID, stay("EARLY", "Airport inn", "2027-03-11", "2027-03-12"))
		wantDays(t, env, tripID, map[string]int32{"Airport inn": 1, hotel: 3, "Beach": 4, "Dinner cruise": 5})
	})

	t.Run("when bookings move it, and never holds them", func(t *testing.T) {
		tripID := newTrip(t, env, user.ID)
		pasteBooking(t, env, user.ID, tripID, cancunResort)
		pasteBooking(t, env, user.ID, tripID, eveningCruise)
		forget(tripID, hotel)
		forget(tripID, "Dinner cruise")
		pasteBooking(t, env, user.ID, tripID, stay("EARLY", "Airport inn", "2027-03-11", "2027-03-12"))
		wantTripDates(t, env, tripID, "2027-03-11", "2027-03-21")
		wantDays(t, env, tripID, map[string]int32{"Airport inn": 1, hotel: 3, "Dinner cruise": 5})
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "EARLY"))
		wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 3})
		// The stay's item is on the 13th; were it plan, the trip would start there.
		repaste(t, env, user.ID, tripID, eveningCruise)
		forget(tripID, "Dinner cruise")
		deleteBooking(t, env, user.ID, bookingID(t, env, tripID, "HTC-88204417"))
		wantTripDates(t, env, tripID, "2027-03-15", "2027-03-15")
		wantDays(t, env, tripID, map[string]int32{"Dinner cruise": 1})
		if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET day_number = 6 WHERE trip_id = $1", tripID); err != nil {
			t.Fatalf("move item: %v", err)
		}
		pasteBooking(t, env, user.ID, tripID, stay("NEXT", "City inn", "2027-03-16", "2027-03-17"))
		wantTripDates(t, env, tripID, "2027-03-15", "2027-03-17")
	})
}

// The shift of the plan's days must not hide a day it cannot keep: it
// reports the lowest it reached, for its caller to refuse.
func TestShiftPlanDays_DoesNotClamp(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripID := newTrip(t, env, user.ID)
	plan(t, env, tripID, map[string]int{"Louvre": 2, "Versailles": 5, "Someday": 0})

	lowest, err := queries.ShiftPlanDays(ctx, dbgen.ShiftPlanDaysParams{TripID: tripID, Days: -3})
	if err != nil {
		t.Fatalf("ShiftPlanDays: %v", err)
	}
	if lowest != -1 {
		t.Errorf("lowest day = %d, want -1 for day 2 moved back 3", lowest)
	}
	wantDays(t, env, tripID, map[string]int32{"Louvre": -1, "Versailles": 2, "Someday": 0})
}

func TestTripStartDateChange_MovesBookedItemsToTheirDays(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripSvc := trip.NewService(env.Pool)
	march := func(day int) *time.Time {
		d := time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC)
		return &d
	}
	tr, err := tripSvc.Create(ctx, user.ID, "March break", "", march(13), march(21))
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	pasteBooking(t, env, user.ID, tr.ID, cancunFlight)
	pasteBooking(t, env, user.ID, tr.ID, eveningCruise)
	pasteBooking(t, env, user.ID, tr.ID, cancunTransfer)
	if _, err := tripSvc.CreateItineraryItem(ctx, tr.ID, 3, 2, "activity", "Beach day", ""); err != nil {
		t.Fatalf("create plain item: %v", err)
	}
	// Timed booked items by their day; the two that never move with the dates.
	days := func(outbound, cruise, ret int32) map[string]int32 {
		return map[string]int32{
			cancunOutbound:             outbound,
			"Dinner cruise":            cruise,
			cancunReturn:               ret,
			"Private transfer voucher": 0,
			"Beach day":                3,
		}
	}
	wantDays(t, env, tr.ID, days(1, 3, 9))
	authCtx := auth.ContextWithUserID(ctx, user.ID)
	tripHandler := handlers.NewTripHandler(tripSvc, nil, nil, queries)

	t.Run("UpdateTrip", func(t *testing.T) {
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tr.ID.String(), StartDate: "2027-03-11",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		wantTripDates(t, env, tr.ID, "2027-03-11", "2027-03-21")
		wantDays(t, env, tr.ID, days(3, 5, 11))
	})

	t.Run("the chat's update_trip tool", func(t *testing.T) {
		tool := handlers.NewUpdateTripTool(tripSvc, tr.ID, user.ID, nil)
		if _, err := tool.Execute(ctx, []byte(`{"start_date":"2027-03-13"}`)); err != nil {
			t.Fatalf("update_trip: %v", err)
		}
		wantDays(t, env, tr.ID, days(1, 3, 9))
	})

	t.Run("a start after a booking leaves its item on day 1", func(t *testing.T) {
		for _, st := range []struct {
			start string
			want  map[string]int32
		}{{"2027-03-15", days(1, 1, 7)}, {"2027-03-13", days(1, 3, 9)}} {
			if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
				Id: tr.ID.String(), StartDate: st.start,
			})); err != nil {
				t.Fatalf("UpdateTrip: %v", err)
			}
			wantDays(t, env, tr.ID, st.want)
		}
	})

	t.Run("a save that repeats the start date keeps an item the traveler moved", func(t *testing.T) {
		var outboundID uuid.UUID
		if err := env.Pool.QueryRow(ctx,
			"SELECT id FROM itinerary_items WHERE trip_id = $1 AND title = $2", tr.ID, cancunOutbound,
		).Scan(&outboundID); err != nil {
			t.Fatalf("find outbound item: %v", err)
		}
		if _, err := tripSvc.MoveItineraryItem(ctx, user.ID, tr.ID, outboundID, 2, 1); err != nil {
			t.Fatalf("move item: %v", err)
		}
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tr.ID.String(), Title: "March break in Cancun", StartDate: "2027-03-13", EndDate: "2027-03-21",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		wantDays(t, env, tr.ID, days(2, 3, 9))
	})

	t.Run("dates set for the first time", func(t *testing.T) {
		if _, err := env.Pool.Exec(ctx, "UPDATE trips SET start_date = NULL, end_date = NULL WHERE id = $1", tr.ID); err != nil {
			t.Fatalf("undate trip: %v", err)
		}
		if _, err := env.Pool.Exec(ctx,
			"UPDATE itinerary_items SET day_number = 1 WHERE trip_id = $1 AND start_time IS NOT NULL", tr.ID); err != nil {
			t.Fatalf("pile items on day 1: %v", err)
		}
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tr.ID.String(), StartDate: "2027-03-13", EndDate: "2027-03-21",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		wantDays(t, env, tr.ID, days(1, 3, 9))
	})

	// As the deletion of an account leaves the items of its bookings.
	t.Run("an item whose booking is gone is planned like any other", func(t *testing.T) {
		if _, err := env.Pool.Exec(ctx, "DELETE FROM bookings WHERE trip_id = $1 AND confirmation_code = 'DC-7'", tr.ID); err != nil {
			t.Fatalf("delete booking: %v", err)
		}
		if _, err := tripHandler.UpdateTrip(authCtx, connect.NewRequest(&toquiv1.UpdateTripRequest{
			Id: tr.ID.String(), StartDate: "2027-03-11",
		})); err != nil {
			t.Fatalf("UpdateTrip: %v", err)
		}
		wantDays(t, env, tr.ID, days(3, 3, 11))
	})
}

// LinkBookingToTrip moves a booking as an import onto the one trip and a
// delete from the other would: its items and both trips' dates go with it.
func TestLinkBookingToTrip_MovesItsItemsAndBothTripsDates(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	link := func(userID uuid.UUID, bookingID string, tripID uuid.UUID) error {
		_, err := bookingHandler(env, "").LinkBookingToTrip(auth.ContextWithUserID(ctx, userID),
			connect.NewRequest(&toquiv1.LinkBookingToTripRequest{BookingId: bookingID, TripId: tripID.String()}))
		return err
	}
	from, to := newTrip(t, env, user.ID), newTrip(t, env, user.ID)
	resort := pasteBooking(t, env, user.ID, from, cancunResort).Booking
	cruise := pasteBooking(t, env, user.ID, from, eveningCruise).Booking
	plan(t, env, to, map[string]int{"Tacos": 2})

	if err := link(user.ID, resort.Id, to); err != nil {
		t.Fatalf("LinkBookingToTrip: %v", err)
	}
	wantTripDates(t, env, to, "2027-03-13", "2027-03-21")
	wantDays(t, env, to, map[string]int32{hotel: 1, "Tacos": 2})
	wantTripDates(t, env, from, "2027-03-15", "2027-03-15")
	wantDays(t, env, from, map[string]int32{"Dinner cruise": 1})

	t.Run("onto the trip it is on already changes nothing, an item moved by hand included", func(t *testing.T) {
		if _, err := env.Pool.Exec(ctx, "UPDATE itinerary_items SET day_number = 4 WHERE trip_id = $1 AND title = $2", to, hotel); err != nil {
			t.Fatalf("move item: %v", err)
		}
		if err := link(user.ID, resort.Id, to); err != nil {
			t.Fatalf("LinkBookingToTrip: %v", err)
		}
		wantDays(t, env, to, map[string]int32{hotel: 4, "Tacos": 2})
	})

	t.Run("not onto a trip they cannot edit, and it stays where it was", func(t *testing.T) {
		theirs := newTrip(t, env, datesTestUser(t, queries, "stranger").ID)
		if err := link(user.ID, cruise.Id, theirs); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("link onto another's trip: %v, want permission denied", err)
		}
		wantTripDates(t, env, theirs, "", "")
		wantDays(t, env, theirs, map[string]int32{})
		wantDays(t, env, from, map[string]int32{"Dinner cruise": 1})
	})

	t.Run("the last booking to leave takes the trip's dates with it", func(t *testing.T) {
		if err := link(user.ID, cruise.Id, to); err != nil {
			t.Fatalf("LinkBookingToTrip: %v", err)
		}
		wantTripDates(t, env, from, "", "")
		wantDays(t, env, from, map[string]int32{})
		wantDays(t, env, to, map[string]int32{hotel: 4, "Tacos": 2, "Dinner cruise": 3})
	})

	t.Run("a booking on no trip", func(t *testing.T) {
		resp, err := bookingHandler(env, stay("PAR-1", "Hôtel du Nord", "2027-06-10", "2027-06-15")).IngestBooking(
			auth.ContextWithUserID(ctx, user.ID), connect.NewRequest(&toquiv1.IngestBookingRequest{RawText: "confirmation"}))
		if err != nil {
			t.Fatalf("IngestBooking: %v", err)
		}
		if err := link(user.ID, resp.Msg.Booking.Id, from); err != nil {
			t.Fatalf("LinkBookingToTrip: %v", err)
		}
		wantTripDates(t, env, from, "2027-06-10", "2027-06-15")
		wantDays(t, env, from, map[string]int32{"Hôtel du Nord": 1})
	})
}

// A booking's writes touch only the items on the booking's own trip. Rows
// as LinkBookingToTrip left them before it moved a booking's items: the
// booking on one trip and an item of it still on the trip it left.
func TestBookedItems_OnAnotherTripAreNotTheBookingsToChange(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	left, joined := newTrip(t, env, user.ID), newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, left, cancunResort)
	if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET trip_id = $2 WHERE trip_id = $1", left, joined); err != nil {
		t.Fatalf("move booking: %v", err)
	}
	leftBehind := func() (start time.Time) {
		t.Helper()
		if err := env.Pool.QueryRow(ctx, "SELECT start_time FROM itinerary_items WHERE trip_id = $1 AND title = $2", left, hotel).Scan(&start); err != nil {
			t.Fatalf("the item left behind: %v", err)
		}
		return start
	}
	was := leftBehind()

	repaste(t, env, user.ID, joined, stay("HTC-88204417", hotel, "2027-03-06", "2027-03-14"))
	if now := leftBehind(); !now.Equal(was) {
		t.Errorf("a merge on one trip moved an item on another from %v to %v", was, now)
	}
	deleteBooking(t, env, user.ID, bookingID(t, env, joined, "HTC-88204417"))
	leftBehind()
}

// whileHeld runs act against a trip another transaction holds, checks that it
// waits, and lets it finish once that transaction, having made its own change,
// commits. meanwhile runs while act waits.
func whileHeld(t *testing.T, env *TestEnv, tripID uuid.UUID, change string, act func() error, meanwhile func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, change, tripID); err != nil {
		t.Fatalf("hold trip: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- act() }()
	select {
	case err := <-done:
		t.Fatalf("it finished (%v) while another transaction held the trip", err)
	case <-time.After(300 * time.Millisecond):
	}
	meanwhile()
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it did not finish once the trip was free")
	}
}

// What a booking does to its trip is done under the trip's lock, so two
// imports at once cannot each set the dates from a plan the other is moving.
func TestIngestBooking_WaitsForTheTripsLock(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, cancunResort)
	const lock = "SELECT 1 FROM trips WHERE id = $1 FOR NO KEY UPDATE"
	paste := func(parsedJSON string) func() error {
		return func() error {
			_, err := bookingHandler(env, parsedJSON).IngestBooking(auth.ContextWithUserID(ctx, user.ID),
				connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: "confirmation"}))
			return err
		}
	}

	// Inside the trip's dates, so the import has no row of the trip's to
	// write and nothing but the lock to wait for.
	whileHeld(t, env, tripID, lock, paste(eveningCruise), func() {})
	wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 3})

	// Of two corrections of one booking the later written is the booking's,
	// and so its item's, whichever gets to the trip last.
	whileHeld(t, env, tripID, lock, paste(strings.Replace(eveningCruise, "03-15", "03-16", 1)), func() {
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET start_time = '2027-03-19T00:00:00Z' WHERE trip_id = $1 AND confirmation_code = 'DC-7'", tripID); err != nil {
			t.Fatalf("correct booking: %v", err)
		}
	})
	wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 6})

	// One taken off the trip meanwhile gets no item there.
	whileHeld(t, env, tripID, lock, paste(lateActivity), func() {
		if _, err := env.Pool.Exec(ctx, "UPDATE bookings SET trip_id = NULL WHERE trip_id = $1 AND confirmation_code = 'XC-1'", tripID); err != nil {
			t.Fatalf("unlink booking: %v", err)
		}
	})
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 6})

	// Nor does one deleted meanwhile, which is no failure: the dates still follow.
	whileHeld(t, env, tripID, lock, paste(stay("GONE", "Beach hut", "2027-03-14", "2027-03-15")), func() {
		if _, err := env.Pool.Exec(ctx, "DELETE FROM bookings WHERE trip_id = $1 AND confirmation_code IN ('GONE', 'HTC-88204417')", tripID); err != nil {
			t.Fatalf("delete booking: %v", err)
		}
	})
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-18")
	wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 6})
}

// A start sent back as it was read is a change if another save got in
// between: the booked items go by the start the trip had, not the one read.
func TestUpdateTrip_ComparesTheStartUnderTheLock(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "parent")
	tripSvc := trip.NewService(env.Pool)
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, cancunResort)
	pasteBooking(t, env, user.ID, tripID, eveningCruise)

	start := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	whileHeld(t, env, tripID, `WITH moved AS (UPDATE trips SET start_date = '2027-03-11' WHERE id = $1 RETURNING id)
		UPDATE itinerary_items i SET day_number = day_number + 2 FROM moved WHERE i.trip_id = moved.id`, func() error {
		_, err := tripSvc.Update(ctx, user.ID, tripID, "", "", "", &start, nil, nil, "", "", "", "")
		return err
	}, func() {})
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")
	wantDays(t, env, tripID, map[string]int32{hotel: 1, "Dinner cruise": 3})
}

// After bookings date a trip and then move its start, every answer that
// carries the trip's days puts each booked item on the date of its booking:
// GetItinerary, the chat stream's itinerary update, the offline bundle, the
// calendar export and the day list in the chat's instructions.
func TestBookedItems_EveryAnswerShowsThemOnTheirBookingsDate(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)
	user := datesTestUser(t, queries, "parent")
	authCtx := auth.ContextWithUserID(ctx, user.ID)

	// No zone and no offset: its item has a day and no time.
	const hop = `{"type":"flight","mail_kind":"itinerary","confirmation_code":"NZ-1","provider":"Aero Maya","title":"Cancun to Merida",
		"details":{"legs":[{"flight_number":"AM 12","departure_airport":"CUN","arrival_airport":"MID",
			"departure_time":"2027-03-17T08:00:00","arrival_time":"2027-03-17T09:00:00"}]}}`
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, cancunShortStay)
	pasteBooking(t, env, user.ID, tripID, eveningCruise)
	pasteBooking(t, env, user.ID, tripID, hop)
	pasteBooking(t, env, user.ID, tripID, cancunFlight)
	wantTripDates(t, env, tripID, "2027-03-13", "2027-03-21")

	want := map[string]string{
		cancunOutbound:             "2027-03-13",
		hotel:                      "2027-03-14",
		"Dinner cruise":            "2027-03-15",
		"Flight CUN → MID (AM 12)": "2027-03-17",
		cancunReturn:               "2027-03-21",
	}
	stored := map[string]string{}
	zones := map[string]string{}
	rows, err := env.Pool.Query(ctx, `SELECT title, booking_date::text, COALESCE(timezone, '')
		FROM itinerary_items WHERE trip_id = $1 AND booking_id IS NOT NULL`, tripID)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	for rows.Next() {
		var title, date, zone string
		if err := rows.Scan(&title, &date, &zone); err != nil {
			t.Fatalf("scan: %v", err)
		}
		stored[title], zones[title] = date, zone
	}
	rows.Close()
	if !maps.Equal(stored, want) {
		t.Fatalf("booking_date of the booked items = %v, want %v", stored, want)
	}
	check := func(answer string, got map[string]string) {
		t.Helper()
		if !maps.Equal(got, want) {
			t.Errorf("%s shows the booked items on %v, want %v", answer, got, want)
		}
	}
	fromDays := func(days []*toquiv1.ItineraryDay) map[string]string {
		out := map[string]string{}
		for _, d := range days {
			for _, item := range d.Items {
				out[item.Title] = d.Date
			}
		}
		return out
	}

	tripHandler := handlers.NewTripHandler(tripSvc, nil, nil, queries)
	itinerary, err := tripHandler.GetItinerary(authCtx, connect.NewRequest(&toquiv1.GetItineraryRequest{TripId: tripID.String()}))
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	check("GetItinerary", fromDays(itinerary.Msg.Itinerary.Days))

	recorder := &promptRecorder{}
	chatSvc := chat.NewService(recorder, chatstore.New(env.Pool), tools.NewRegistry(), persona.NewRegistry(persona.NewComposer(nil)))
	chatHandler := handlers.NewChatHandler(chatSvc, tripSvc, nil, location.NewCache(time.Minute), nil, env.Pool)
	streamed, err := chatHandler.ItineraryUpdate(ctx, user.ID, tripID)
	if err != nil {
		t.Fatalf("ItineraryUpdate: %v", err)
	}
	check("the chat stream's itinerary update", fromDays(streamed.Itinerary.Days))

	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-booked-days-32c!!")
	get := func(path string, handler http.HandlerFunc) []byte {
		t.Helper()
		token, err := authSvc.GenerateAccessToken(user.ID)
		if err != nil {
			t.Fatalf("access token: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, body %q", path, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	var bundle struct {
		Itinerary []struct {
			Date  string `json:"date"`
			Items []struct {
				Title string `json:"title"`
			} `json:"items"`
		} `json:"itinerary"`
	}
	raw := get("/api/trips/"+tripID.String()+"/bundle",
		handlers.NewBundleHandler(tripSvc, booking.NewService(env.Pool, nil), authSvc, nil, nil, env.Pool, nil).HandleBundle)
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("decode bundle: %v", err)
	}
	bundled := map[string]string{}
	for _, d := range bundle.Itinerary {
		for _, item := range d.Items {
			bundled[item.Title] = d.Date
		}
	}
	check("the offline bundle", bundled)

	// An event with a time is on the date that instant has where the item
	// happens; one without is an all-day event on its day of the trip.
	ics := string(get("/api/trips/"+tripID.String()+"/export/ical", handlers.NewICalExportHandler(tripSvc, authSvc, env.Pool).HandleExportICal))
	exported := map[string]string{}
	for _, event := range strings.Split(strings.ReplaceAll(ics, "\r\n ", ""), "BEGIN:VEVENT")[1:] {
		var title, date, instant string
		for _, line := range strings.Split(event, "\r\n") {
			if v, ok := strings.CutPrefix(line, "SUMMARY:"); ok {
				title = strings.ReplaceAll(v, `\,`, ",")
			}
			if v, ok := strings.CutPrefix(line, "DTSTART;VALUE=DATE:"); ok {
				date = v
			}
			if v, ok := strings.CutPrefix(line, "DTSTART:"); ok {
				instant = v
			}
		}
		if instant != "" {
			at, err := time.Parse("20060102T150405Z", instant)
			if err != nil {
				t.Fatalf("calendar start %q: %v", instant, err)
			}
			loc, err := time.LoadLocation(zones[title])
			if err != nil || zones[title] == "" {
				t.Fatalf("%q has a time and no zone to read it in (%q)", title, zones[title])
			}
			date = at.In(loc).Format("20060102")
		}
		day, err := time.Parse("20060102", date)
		if err != nil {
			t.Fatalf("calendar date of %q: %v", title, err)
		}
		exported[title] = day.Format(time.DateOnly)
	}
	check("the calendar export", exported)

	path, handler := toquiv1connect.NewChatServiceHandler(chatHandler)
	mux := http.NewServeMux()
	mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(auth.ContextWithUserID(r.Context(), user.ID)))
	}))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	stream, err := toquiv1connect.NewChatServiceClient(srv.Client(), srv.URL).SendMessage(ctx, connect.NewRequest(&toquiv1.SendMessageRequest{
		TripId: tripID.String(), Mode: toquiv1.ChatMode_CHAT_MODE_PLANNING, Content: "hello",
	}))
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	for stream.Receive() {
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("SendMessage stream: %v", err)
	}
	recorder.mu.Lock()
	prompt := recorder.prompt
	recorder.mu.Unlock()
	said := map[string]string{}
	var shownOn time.Time
	for _, line := range strings.Split(prompt, "\n") {
		if label, ok := strings.CutPrefix(line, "  Day "); ok && strings.HasSuffix(line, "):") {
			_, dayLabel, _ := strings.Cut(strings.TrimSuffix(label, "):"), "(")
			if shownOn, err = time.Parse("Mon Jan 2 2006", dayLabel); err != nil {
				t.Fatalf("prompt line %q: %v", line, err)
			}
			continue
		}
		for title := range want {
			if strings.HasPrefix(line, "    ") && strings.Contains(line, "] "+title) {
				said[title] = shownOn.Format(time.DateOnly)
			}
		}
	}
	check("the chat's instructions", said)
}

// The down migration drops what the up one adds, and the up one places the
// booked items already there: rows shaped as the server left them before it
// kept a booking's date on its items.
func TestMigration_TripDatesFromBookings_DownDropsWhatUpAdds(t *testing.T) {
	env := NewTestEnv(t)
	added := func() (n int) {
		t.Helper()
		if err := env.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM information_schema.columns
			WHERE (table_name, column_name) IN (('trips', 'dates_from_bookings'),
				('itinerary_items', 'booking_part'), ('itinerary_items', 'booking_date'), ('bookings', 'apart_key'))`).Scan(&n); err != nil {
			t.Fatalf("look for columns: %v", err)
		}
		return n
	}
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	tripID := newTrip(t, env, user.ID)
	pasteBooking(t, env, user.ID, tripID, homeNoLegs)
	if pasteBooking(t, env, user.ID, tripID, outNoLegs).WasUpdated {
		t.Fatal("the way out was merged into the way home")
	}
	// Two bookings under one code are what the index of before cannot hold.
	codes := func() (all []string) {
		t.Helper()
		if err := env.Pool.QueryRow(context.Background(), "SELECT array_agg(confirmation_code ORDER BY created_at) FROM bookings WHERE trip_id = $1", tripID).Scan(&all); err != nil {
			t.Fatalf("read codes: %v", err)
		}
		return all
	}
	again := "INSERT INTO bookings (user_id, trip_id, type, title, confirmation_code) SELECT user_id, trip_id, type, title, confirmation_code FROM bookings WHERE confirmation_code = 'RT-1' LIMIT 1"
	down, up := migratorTo(t, 20261222000001)
	down()
	if n := added(); n != 0 {
		t.Errorf("the down migration left %d of the columns it should drop", n)
	}
	if all := codes(); len(all) != 2 || all[0] != "RT-1" || !strings.HasPrefix(all[1], "RT-1 #") {
		t.Errorf("codes after the down migration = %q, want the second told apart", all)
	}
	if _, err := env.Pool.Exec(context.Background(), again); err == nil {
		t.Error("the down migration left no index to keep a code to one booking")
	}
	up()
	if n := added(); n != 4 {
		t.Errorf("the up migration added %d columns, want 4", n)
	}
	if _, err := env.Pool.Exec(context.Background(), again); err == nil {
		t.Error("the up migration left no index to keep a mail from being stored twice")
	}
}

// migratorTo steps the database down to a migration and up again, and leaves it
// up whatever the test does.
func migratorTo(t *testing.T, before uint) (down, up func()) {
	t.Helper()
	m, err := migrate.New("file://../../db/migrations", os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("create migrator: %v", err)
	}
	t.Cleanup(func() {
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			t.Errorf("migrate back up: %v", err)
		}
		m.Close()
	})
	down = func() {
		t.Helper()
		if err := m.Migrate(before); err != nil {
			t.Fatalf("migrate down to %d: %v", before, err)
		}
	}
	up = func() {
		t.Helper()
		if err := m.Up(); err != nil {
			t.Fatalf("migrate up: %v", err)
		}
	}
	return down, up
}

// Before booking_part and booking_date, a mail merged into a booking changed
// the booking and never its items. The migration must leave every row it finds
// as it is and fill the two in only where item and booking agree; the next
// mail for the booking then puts its items right, and makes none twice.
func TestMigration_TripDatesFromBookings_LeavesWhatItFinds(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	user := datesTestUser(t, dbgen.New(env.Pool), "parent")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	start, end := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 21, 0, 0, 0, 0, time.UTC)
	dated := func() uuid.UUID {
		t.Helper()
		tr, err := trip.NewService(env.Pool).Create(ctx, user.ID, "Dated", "", &start, &end)
		if err != nil {
			t.Fatalf("create trip: %v", err)
		}
		return tr.ID
	}
	paste := func(tripID uuid.UUID, mail string) {
		t.Helper()
		pasteBooking(t, env, user.ID, tripID, mail)
	}
	const stored = "Spring break flights"
	// called gives a flight and its first item the title of its mail, as they had
	// before a flight was called what it is.
	called := func(tripID uuid.UUID, mail string) {
		t.Helper()
		var m struct{ Type, Title string }
		if err := json.Unmarshal([]byte(mail), &m); err != nil {
			t.Fatal(err)
		}
		if m.Type == "flight" {
			exec("UPDATE bookings SET title = $2 WHERE trip_id = $1", tripID, m.Title)
			exec("UPDATE itinerary_items SET title = $2 WHERE trip_id = $1 AND booking_part = 0", tripID, m.Title)
		}
	}
	// oldMerge merges a mail as it used to be: every field it has over the
	// booking's, and no item touched.
	oldMerge := func(tripID uuid.UUID, mail string) {
		t.Helper()
		alone := dated()
		paste(alone, mail)
		called(alone, mail)
		exec(`UPDATE bookings b SET title = n.title, start_time = COALESCE(n.start_time, b.start_time), end_time = COALESCE(n.end_time, b.end_time),
				timezone = COALESCE(n.timezone, b.timezone), details_json = COALESCE(n.details_json, b.details_json), updated_at = NOW() + INTERVAL '1 minute'
			FROM bookings n WHERE b.trip_id = $1 AND n.trip_id = $2 AND n.confirmation_code = b.confirmation_code`, tripID, alone)
		exec("DELETE FROM trips WHERE id = $1", alone)
	}
	sql := func(statement string) func(uuid.UUID) {
		return func(tripID uuid.UUID) { exec(statement, tripID) }
	}
	merged := func(mail string) func(uuid.UUID) {
		return func(tripID uuid.UUID) { oldMerge(tripID, mail) }
	}

	tour := func(starts, zone string) string {
		return fmt.Sprintf(`{"type":"activity","confirmation_code":"T-1","provider":"Ruins Co","title":"Ruins tour","start_time":%q,"timezone":%q}`, starts, zone)
	}
	trip20, trip21 := roundTrip(stored, "2027-03-13", "2027-03-20"), roundTrip(stored, "2027-03-13", "2027-03-21")
	// The start of the mail for the way home is then its item's to the minute.
	homeOnTime := strings.ReplaceAll(homeWithLegs, "T13:00:00", "T12:00:00")
	homeOnTimeNoLegs := strings.ReplaceAll(homeNoLegs, "T13:00:00", "T12:00:00")
	evening := strings.NewReplacer(`"start_time":"2027-03-13T08:00:00","timezone":"America/Toronto"`, `"start_time":"2027-03-13T21:10:00-05:00"`,
		"T08:00:00", "T21:10:00", `"2027-03-13T12:00:00"`, `"2027-03-14T02:00:00"`).Replace(trip20)
	noZones := strings.NewReplacer(`,"departure_timezone":"America/Toronto"`, "", `,"departure_timezone":"America/Cancun"`, "").Replace(trip20)
	threeCities := strings.Replace(trip20, `{"flight_number":"MA 2"`, `{"flight_number":"MA 7","departure_airport":"CUN","arrival_airport":"MEX","departure_time":"2027-03-16T12:00:00","arrival_time":"2027-03-16T14:00:00","departure_timezone":"America/Cancun"},{"flight_number":"MA 2"`, 1)
	threeCities = strings.Replace(threeCities, `"MA 2","departure_airport":"CUN"`, `"MA 2","departure_airport":"MEX"`, 1)
	otherNames := strings.NewReplacer(`"YOW"`, `"YOW - Ottawa"`, `"CUN"`, `"Cancun (CUN)"`).Replace(roundTrip(stored, "2027-03-14", "2027-03-21"))
	train := `{"type":"train","confirmation_code":"TR-1","provider":"Rail","title":"Night train","start_time":"2027-03-13T21:10:00-05:00"}`

	const (
		out    = outbound + " | 0 | 2027-03-13 | 1 | 03-13 13:00 | - | America/Toronto"
		home20 = homeward + " | 1 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun"
		home21 = homeward + " | 1 | 2027-03-21 | 9 | 03-21 17:00 | - | America/Cancun"
		outOld = stored + " | - | - | 1 | 03-13 13:00 | - | America/Toronto"
	)
	onlyOut := []string{stored + " 2027-03-13"}
	cases := []struct {
		name string
		// mail made the booking and its items; then is what happened since.
		mail   string
		then   []func(uuid.UUID)
		filled []string
		// again is sent after the migration, and once more.
		again string
		want  []string
	}{
		{"a round trip once", trip20, nil, onlyOut, trip20, []string{home20, out}},
		{"an evening flight with an offset and no zone, moved to its day", evening, []func(uuid.UUID){
			sql("UPDATE bookings SET timezone = NULL WHERE trip_id = $1"),
			sql("UPDATE itinerary_items SET day_number = 1, timezone = NULL WHERE trip_id = $1 AND title = 'Spring break flights'"),
		}, nil, evening, []string{home20, outbound + " | 0 | 2027-03-13 | 1 | 03-14 02:10 | - | America/Toronto"}},
		{"the same with its item's zone known", evening, []func(uuid.UUID){
			sql("UPDATE itinerary_items SET day_number = 1, timezone = 'America/Toronto' WHERE trip_id = $1 AND title = 'Spring break flights'"),
		}, onlyOut, evening, []string{home20, outbound + " | 0 | 2027-03-13 | 1 | 03-14 02:10 | - | America/Toronto"}},
		// The booking says nothing of the way out any more, so its item stays
		// as it is until a mail that has it.
		{"then a mail for the way home, sent again", trip21, []func(uuid.UUID){merged(homeOnTime)}, nil, homeOnTime,
			[]string{homeward + " | 0 | 2027-03-21 | 9 | 03-21 17:00 | - | America/Cancun", outOld}},
		{"then a mail for the way home, then the round trip again", trip21, []func(uuid.UUID){merged(homeOnTime),
			sql("UPDATE bookings SET updated_at = created_at WHERE trip_id = $1")}, nil, trip21, []string{home21, out}},
		{"then a mail for the way home without legs", trip21, []func(uuid.UUID){merged(homeOnTimeNoLegs),
			sql(`UPDATE bookings SET details_json = (SELECT details_json || '{"legs":[
				{"flight_number":"MA 1","departure_airport":"YOW","arrival_airport":"CUN","departure_time":"2027-03-13T08:00:00","arrival_time":"2027-03-13T12:00:00","departure_timezone":"America/Toronto"},
				{"flight_number":"MA 2","departure_airport":"CUN","arrival_airport":"YOW","departure_time":"2027-03-21T12:00:00","arrival_time":"2027-03-21T17:00:00","departure_timezone":"America/Cancun"}]}') WHERE trip_id = $1`)},
			nil, homeOnTimeNoLegs, []string{home21, out}},
		{"then a mail for the way home that took the legs away", trip21, []func(uuid.UUID){merged(homeOnTimeNoLegs)}, nil, homeOnTimeNoLegs,
			[]string{homeward + " | 0 | 2027-03-21 | 9 | 03-21 17:00 | - | America/Cancun", outOld}},
		{"both flights a day later", trip20, []func(uuid.UUID){merged(roundTrip(stored, "2027-03-14", "2027-03-21"))}, nil, roundTrip(stored, "2027-03-14", "2027-03-21"),
			[]string{home21, outbound + " | 0 | 2027-03-14 | 2 | 03-14 12:00 | - | America/Toronto"}},
		{"flight numbers as numbers", strings.NewReplacer(`"MA 1"`, "1", `"MA 2"`, "2").Replace(trip20), nil, onlyOut,
			strings.NewReplacer(`"MA 1"`, "1", `"MA 2"`, "2").Replace(trip20), []string{out}},
		{"a stay", cancunResort, nil, []string{hotel + " 2027-03-13"}, cancunResort,
			[]string{hotel + " | 0 | 2027-03-13 | 1 | 03-13 20:00 | 03-21 16:00 | America/Cancun"}},
		{"legs with no zones", noZones, nil, onlyOut, noZones, []string{homeward + " | 1 | 2027-03-20 | 8 | - | - | -", out}},
		{"a booking titled as a journey is", roundTrip("Flight YOW → CUN (MA 1)", "2027-03-13", "2027-03-20"), nil, nil, trip20,
			[]string{home20, out}},
		{"three cities", threeCities, nil, onlyOut, threeCities, []string{"Flight CUN → MEX (MA 7) | 1 | 2027-03-16 | 4 | 03-16 17:00 | - | America/Cancun",
			"Flight MEX → YOW (MA 2) | 2 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun", out}},
		{"airports named another way, a day later", trip20, []func(uuid.UUID){merged(otherNames)}, nil, otherNames,
			[]string{home21, outbound + " | 0 | 2027-03-14 | 2 | 03-14 12:00 | - | America/Toronto"}},
		{"a start only its legs have", trip20, []func(uuid.UUID){
			sql("UPDATE bookings SET start_time = NULL, timezone = NULL WHERE trip_id = $1"),
			sql("UPDATE itinerary_items SET start_time = NULL, timezone = NULL, day_number = 0 WHERE trip_id = $1 AND title = 'Spring break flights'"),
		}, nil, trip20, []string{home20, out}},
		{"the same, since sent with a start", trip20, []func(uuid.UUID){
			sql("UPDATE itinerary_items SET start_time = NULL, timezone = NULL, day_number = 0 WHERE trip_id = $1 AND title = 'Spring break flights'"),
		}, nil, trip20, []string{home20, out}},
		// No zone anywhere: read in UTC, as a new import is.
		{"an evening train with an offset and no zone, moved to its day", train, []func(uuid.UUID){sql("UPDATE itinerary_items SET day_number = 1 WHERE trip_id = $1")}, nil, train,
			[]string{"Night train | 0 | 2027-03-14 | 2 | 03-14 02:10 | - | -"}},
		{"a leg with an offset that is none", trip20, []func(uuid.UUID){
			sql(`UPDATE bookings SET details_json = jsonb_set(details_json, '{legs,1,departure_time}', '"2027-03-20T12:00:00+05:75"') WHERE trip_id = $1`),
		}, onlyOut, trip20, []string{home20, out}},
		{"legs that are no list", trip20, []func(uuid.UUID){sql(`UPDATE bookings SET details_json = '{"legs":{"0":"x"}}' WHERE trip_id = $1`)}, onlyOut, trip20, []string{home20, out}},
		{"a return given another title", trip20, []func(uuid.UUID){sql("UPDATE itinerary_items SET title = 'Home!' WHERE trip_id = $1 AND title LIKE 'Flight %'")}, onlyOut, trip20,
			[]string{"Home! | 1 | 2027-03-20 | 8 | 03-20 17:00 | - | America/Cancun", out}},
		// The booking has lost the way home, and its item stays.
		{"then a mail for the way out without legs", trip20, []func(uuid.UUID){merged(outNoLegs)}, onlyOut, outNoLegs,
			[]string{homeward + " | - | - | 8 | 03-20 17:00 | - | America/Cancun", outbound + " | 0 | 2027-03-13 | 1 | 03-13 13:00 | 03-13 17:00 | America/Toronto"}},
		{"a deleted outbound, both flights a day later", trip20, []func(uuid.UUID){
			sql("DELETE FROM itinerary_items WHERE trip_id = $1 AND title = 'Spring break flights'"),
			merged(roundTrip(stored, "2027-03-14", "2027-03-21"))}, nil, roundTrip(stored, "2027-03-14", "2027-03-21"), []string{home21}},
		{"a tour corrected, and put on its day by hand", tour("2027-03-14T09:00:00", "America/Cancun"), []func(uuid.UUID){
			merged(tour("2027-03-17T09:00:00", "America/Cancun")), sql("UPDATE itinerary_items SET day_number = 5 WHERE trip_id = $1"),
		}, nil, tour("2027-03-17T09:00:00", "America/Cancun"), []string{"Ruins tour | 0 | 2027-03-17 | 5 | 03-17 14:00 | - | America/Cancun"}},
		{"a tour first read into the wrong year", tour("2025-03-18T09:00:00", "America/Cancun"), []func(uuid.UUID){
			merged(tour("2027-03-18T09:00:00", "America/Cancun")), sql("UPDATE itinerary_items SET day_number = 6 WHERE trip_id = $1"),
		}, nil, tour("2027-03-18T09:00:00", "America/Cancun"), []string{"Ruins tour | 0 | 2027-03-18 | 6 | 03-18 14:00 | - | America/Cancun"}},
		// 20:00 on the 16th in Honolulu is the 17th in UTC.
		{"a zone only on the booking", tour("2027-03-16T20:00:00", "Pacific/Honolulu"), []func(uuid.UUID){sql("UPDATE itinerary_items SET timezone = NULL WHERE trip_id = $1")},
			[]string{"Ruins tour 2027-03-16"}, tour("2027-03-16T20:00:00", "Pacific/Honolulu"), []string{"Ruins tour | 0 | 2027-03-16 | 4 | 03-17 06:00 | - | Pacific/Honolulu"}},
		{"a zone on the item that is not the booking's", tour("2027-03-16T20:00:00", "Pacific/Honolulu"), []func(uuid.UUID){
			sql("UPDATE itinerary_items SET timezone = 'America/Cancun', day_number = 5 WHERE trip_id = $1")},
			[]string{"Ruins tour 2027-03-17"}, tour("2027-03-16T20:00:00", "Pacific/Honolulu"), []string{"Ruins tour | 0 | 2027-03-16 | 4 | 03-17 06:00 | - | Pacific/Honolulu"}},
		{"moved off its booking's day by hand", tour("2027-03-16T09:00:00", "America/Cancun"), []func(uuid.UUID){sql("UPDATE itinerary_items SET day_number = 2 WHERE trip_id = $1")},
			nil, tour("2027-03-16T09:00:00", "America/Cancun"), []string{"Ruins tour | 0 | 2027-03-16 | 4 | 03-16 14:00 | - | America/Cancun"}},
		{"before the trip starts", tour("2027-03-10T09:00:00", "America/Cancun"), nil, nil, tour("2027-03-10T09:00:00", "America/Cancun"),
			[]string{"Ruins tour | 0 | 2027-03-10 | 1 | 03-10 14:00 | - | America/Cancun"}},
		// Nothing tells two alike apart, so neither is the booking's.
		{"two items alike", tour("2027-03-16T09:00:00", "America/Cancun"), []func(uuid.UUID){sql(`INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, start_time, timezone, booking_id)
			SELECT trip_id, day_number, 1, type, title, start_time, timezone, booking_id FROM itinerary_items WHERE trip_id = $1`)}, nil, tour("2027-03-16T09:00:00", "America/Cancun"),
			[]string{"Ruins tour | - | - | 4 | 03-16 14:00 | - | America/Cancun", "Ruins tour | - | - | 4 | 03-16 14:00 | - | America/Cancun"}},
		// The booking gains the way home, and either item may be it.
		{"two items that match nothing, and legs read only now", trip20, []func(uuid.UUID){sql(`UPDATE itinerary_items SET start_time = start_time + INTERVAL '3 days',
				title = CASE title WHEN 'Spring break flights' THEN 'Away!' ELSE 'Home!' END WHERE trip_id = $1`),
			sql(`UPDATE bookings SET details_json = '{"legs":{"0":"x"}}' WHERE trip_id = $1`)}, nil, trip20,
			[]string{"Away! | - | - | 1 | 03-16 13:00 | - | America/Toronto", "Home! | - | - | 8 | 03-23 17:00 | - | America/Cancun"}},
		{"on a trip with no dates", tour("2027-03-16T09:00:00", "America/Cancun"), []func(uuid.UUID){sql("UPDATE trips SET start_date = NULL, end_date = NULL WHERE id = $1"),
			sql("UPDATE itinerary_items SET day_number = 1 WHERE trip_id = $1")}, nil, tour("2027-03-16T09:00:00", "America/Cancun"),
			[]string{"Ruins tour | 0 | 2027-03-16 | 1 | 03-16 14:00 | - | America/Cancun"}},
	}

	trips := make([]uuid.UUID, len(cases))
	for i, tc := range cases {
		trips[i] = dated()
		paste(trips[i], tc.mail)
		called(trips[i], tc.mail)
		for _, then := range tc.then {
			then(trips[i])
		}
	}
	// What an item left behind says of a booking since moved is not the booking's.
	left, away := dated(), dated()
	paste(left, cancunResort)
	exec("UPDATE bookings SET trip_id = $2 WHERE trip_id = $1", left, away)

	rows := func() []string {
		t.Helper()
		var all []string
		for _, table := range []string{"trips", "bookings", "itinerary_items"} {
			var some []string
			if err := env.Pool.QueryRow(ctx, `SELECT array_agg((to_jsonb(x) - 'dates_from_bookings' - 'booking_part' - 'booking_date' - 'edited_by_person')::text ORDER BY x.id) FROM `+table+` x`).Scan(&some); err != nil {
				t.Fatalf("read %s: %v", table, err)
			}
			all = append(all, some...)
		}
		return all
	}
	filled := func(tripID uuid.UUID) []string {
		t.Helper()
		var got []string
		if err := env.Pool.QueryRow(ctx, `SELECT array_agg(title || ' ' || booking_date ORDER BY title) FROM itinerary_items
			WHERE trip_id = $1 AND booking_part = 0 AND booking_date IS NOT NULL`, tripID).Scan(&got); err != nil {
			t.Fatalf("read parts: %v", err)
		}
		return got
	}
	// One step down and up for them all: Postgres never gives back the slot of
	// a dropped column, and a table has 1600.
	before := rows()
	down, up := migratorTo(t, 20261222000001)
	down()
	up()
	if after := rows(); !slices.Equal(before, after) {
		for i := range before {
			if i >= len(after) || before[i] != after[i] {
				t.Errorf("the migration changed a row that was there:\n%s", before[i])
			}
		}
	}
	var odd int
	if err := env.Pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM trips WHERE dates_from_bookings)
		+ (SELECT COUNT(*) FROM itinerary_items WHERE (booking_part IS NULL) <> (booking_date IS NULL) OR booking_part <> 0)`).Scan(&odd); err != nil {
		t.Fatalf("read what was added: %v", err)
	}
	if odd != 0 {
		t.Errorf("%d rows marked as following, half filled in or given a later part", odd)
	}
	if got := filled(left); got != nil {
		t.Errorf("an item of a booking on another trip was given %v", got)
	}
	// The way out has the title it was stored with until a mail changes it.
	alike := func(lines []string) []string {
		out := slices.Clone(lines)
		for i := range out {
			out[i] = strings.NewReplacer(stored, outbound, "Flight YOW - Ottawa → Cancun (MA 1)", outbound).Replace(out[i])
		}
		slices.Sort(out)
		return out
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := filled(trips[i]); !slices.Equal(got, tc.filled) {
				t.Errorf("filled in %q, want %q", got, tc.filled)
			}
			check := func() {
				t.Helper()
				if got := alike(planLines(t, env, trips[i])); !slices.Equal(got, alike(tc.want)) {
					t.Errorf("plan:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
				}
			}
			pasteBooking(t, env, user.ID, trips[i], tc.again)
			check()
			exec("UPDATE bookings SET edited_by_person = FALSE WHERE trip_id = $1", trips[i])
			repaste(t, env, user.ID, trips[i], tc.again)
			check()
		})
	}
}

// A mail's address is on the booking it makes, not only on one it changes.
func TestIngestBooking_KeepsTheAddress(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "address")
	got := pasteBooking(t, env, user.ID, newTrip(t, env, user.ID), `{"type":"restaurant","title":"Dinner at Izuju Sushi","confirmation_code":"IZ1",
		"start_time":"2027-06-06T18:30:00","timezone":"Asia/Tokyo","address":"292-1 Gionmachi Kitagawa, Kyoto","details":{"restaurant_name":"Izuju Sushi"}}`)
	if a := got.Booking.GetAddress(); a != "292-1 Gionmachi Kitagawa, Kyoto" {
		t.Errorf("address %q", a)
	}
}
