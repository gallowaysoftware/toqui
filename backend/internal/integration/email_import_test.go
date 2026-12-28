//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
)

// cannedAIProvider returns a fixed parsed-booking JSON blob for any
// ChatStream call — enough to drive the real ingest pipeline end to end
// without a live model.
type cannedAIProvider struct{ json string }

func (p *cannedAIProvider) ChatStream(_ context.Context, _ *ai.ChatRequest) (<-chan ai.Event, error) {
	ch := make(chan ai.Event, 2)
	ch <- ai.Event{Type: ai.EventTextDelta, Text: p.json}
	close(ch)
	return ch, nil
}

func (p *cannedAIProvider) Name() string { return "canned" }

// TestIngestEmail_EndToEnd drives the IngestEmail RPC through the real
// pipeline: MIME parse → trip resolution (subject match) → AI parse (canned)
// → booking insert with source="email" → itinerary auto-link.
func TestIngestEmail_EndToEnd(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_email_import", Valid: true},
		Email:    "traveler@example.com",
		Name:     pgtype.Text{String: "Traveler", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Two trips: the subject names "Barcelona Trip", which must win over
	// the more-recently-created "Lisbon Trip".
	bcn, err := queries.CreateTrip(ctx, dbgen.CreateTripParams{UserID: user.ID, Title: "Barcelona Trip"})
	if err != nil {
		t.Fatalf("create barcelona: %v", err)
	}
	if _, err := queries.CreateTrip(ctx, dbgen.CreateTripParams{UserID: user.ID, Title: "Lisbon Trip"}); err != nil {
		t.Fatalf("create lisbon: %v", err)
	}

	parsedJSON := `{"type":"hotel","confirmation_code":"HTL-9988","provider":"Hotel Arts","title":"Hotel Arts Barcelona","start_time":"2027-05-02T15:00:00Z","address":"Barcelona"}`
	svc := booking.NewService(env.Pool, &cannedAIProvider{json: parsedJSON})
	h := handlers.NewBookingHandler(svc, queries)

	rawEmail := "From: Hotel Arts <res@hotelarts.com>\r\n" +
		"Subject: Your Barcelona Trip reservation is confirmed\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"Confirmation HTL-9988\r\nHotel Arts Barcelona, check-in 2027-05-02.\r\n"

	authCtx := auth.ContextWithUserID(ctx, user.ID)
	resp, err := h.IngestEmail(authCtx, connect.NewRequest(&toquiv1.IngestEmailRequest{RawEmail: rawEmail}))
	if err != nil {
		t.Fatalf("IngestEmail: %v", err)
	}
	if len(resp.Msg.Bookings) != 1 {
		t.Fatalf("expected 1 booking, got %d", len(resp.Msg.Bookings))
	}
	b := resp.Msg.Bookings[0]
	if b.ConfirmationCode != "HTL-9988" {
		t.Errorf("confirmation code = %q", b.ConfirmationCode)
	}
	if b.TripId != bcn.ID.String() {
		t.Errorf("booking attached to trip %q, want Barcelona %q (subject match)", b.TripId, bcn.ID.String())
	}

	// Source must be "email".
	var source string
	if err := env.Pool.QueryRow(ctx, "SELECT source FROM bookings WHERE id = $1", b.Id).Scan(&source); err != nil {
		t.Fatalf("read source: %v", err)
	}
	if source != "email" {
		t.Errorf("booking source = %q, want email", source)
	}

	// An itinerary item was auto-linked to the booking.
	var itemCount int
	if err := env.Pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM itinerary_items WHERE booking_id = $1", b.Id,
	).Scan(&itemCount); err != nil {
		t.Fatalf("count itinerary items: %v", err)
	}
	if itemCount != 1 {
		t.Errorf("expected 1 auto-linked itinerary item, got %d", itemCount)
	}
}

// TestIngestEmail_ReturnJourneyGetsItsOwnDay: a round-trip flight booking
// is one booking, but its return must show on the day it departs.
func TestIngestEmail_ReturnJourneyGetsItsOwnDay(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_round_trip", Valid: true},
		Email:    "roundtrip@example.com",
		Name:     pgtype.Text{String: "Round Trip", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := queries.CreateTrip(ctx, dbgen.CreateTripParams{
		UserID:    user.ID,
		Title:     "Mexico",
		StartDate: pgtype.Date{Time: time.Date(2027, 3, 20, 0, 0, 0, 0, time.UTC), Valid: true},
		EndDate:   pgtype.Date{Time: time.Date(2027, 3, 28, 0, 0, 0, 0, time.UTC), Valid: true},
	}); err != nil {
		t.Fatalf("create trip: %v", err)
	}

	parsedJSON := `{"type":"flight","mail_kind":"itinerary","confirmation_code":"AC1234","provider":"Air Canada",
		"title":"Charlottetown - Mexico City (return from Cancún)",
		"start_time":"2027-03-20T05:00:00","timezone":"America/Halifax",
		"details":{"flight_number":"AC 629","legs":[
			{"flight_number":"AC 629","departure_airport":"YYG","arrival_airport":"YYZ","departure_time":"2027-03-20T05:00:00","arrival_time":"2027-03-20T06:48:00","departure_timezone":"America/Halifax"},
			{"flight_number":"AC 991","departure_airport":"YYZ","arrival_airport":"MEX","departure_time":"2027-03-20T08:35:00","arrival_time":"2027-03-20T11:45:00","departure_timezone":"America/Toronto"},
			{"flight_number":"AC 1373","departure_airport":"CUN","arrival_airport":"YYZ","departure_time":"2027-03-28T14:10:00","arrival_time":"2027-03-28T19:15:00","departure_timezone":"America/Cancun"},
			{"flight_number":"AC 632","departure_airport":"YYZ","arrival_airport":"YYG","departure_time":"2027-03-28T21:55:00","arrival_time":"2027-03-29T01:10:00","departure_timezone":"America/Toronto"}]}}`
	h := handlers.NewBookingHandler(booking.NewService(env.Pool, &cannedAIProvider{json: parsedJSON}), queries)

	rawEmail := "From: Air Canada <confirmation@aircanada.ca>\r\n" +
		"Subject: Booking confirmation AC1234\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"Booking AC1234: Charlottetown to Mexico City, returning from Cancun.\r\n"
	resp, err := h.IngestEmail(auth.ContextWithUserID(ctx, user.ID), connect.NewRequest(&toquiv1.IngestEmailRequest{RawEmail: rawEmail}))
	if err != nil {
		t.Fatalf("IngestEmail: %v", err)
	}

	rows, err := env.Pool.Query(ctx,
		"SELECT day_number, title, start_time, COALESCE(timezone, '') FROM itinerary_items WHERE booking_id = $1 ORDER BY day_number",
		resp.Msg.Bookings[0].Id)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	type item struct {
		day   int32
		title string
		start pgtype.Timestamptz
		zone  string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.day, &it.title, &it.start, &it.zone); err != nil {
			t.Fatalf("scan: %v", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected the outbound and the return as 2 items, got %+v", items)
	}
	if items[0].day != 1 {
		t.Errorf("outbound on day %d, want 1", items[0].day)
	}
	if items[0].zone != "America/Halifax" || items[1].zone != "America/Cancun" {
		t.Errorf("zones = %q and %q, want each journey's departure zone", items[0].zone, items[1].zone)
	}
	ret := items[1]
	if ret.day != 9 || ret.title != "Flight CUN → YYG (AC 1373, AC 632)" {
		t.Errorf("return = day %d %q, want day 9 \"Flight CUN → YYG (AC 1373, AC 632)\"", ret.day, ret.title)
	}
	if want := time.Date(2027, 3, 28, 19, 10, 0, 0, time.UTC); !ret.start.Valid || !ret.start.Time.Equal(want) {
		t.Errorf("return departs %v, want %v", ret.start.Time, want)
	}
}

// TestIngestEmail_Latin1BodyIngests drives the exact path that used to
// crash the Postgres TEXT insert: a non-UTF-8 (latin-1) body. It must now
// decode to valid UTF-8, ingest cleanly, and create an unattached booking
// (the user has no trips).
func TestIngestEmail_Latin1BodyIngests(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_latin1", Valid: true},
		Email:    "latin1@example.com",
		Name:     pgtype.Text{String: "Latin", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	parsedJSON := `{"type":"restaurant","confirmation_code":"CAFE-1","provider":"Café Central","title":"Dinner at Café Central"}`
	svc := booking.NewService(env.Pool, &cannedAIProvider{json: parsedJSON})
	h := handlers.NewBookingHandler(svc, queries)

	// 'é' encoded as the single latin-1 byte 0xE9 in the body.
	rawEmail := "From: Café Central <res@cafe.com>\r\n" +
		"Subject: R\xe9servation\r\n" +
		"Content-Type: text/plain; charset=iso-8859-1\r\n\r\n" +
		"Merci pour votre r\xe9servation au Caf\xe9 Central.\r\n"

	authCtx := auth.ContextWithUserID(ctx, user.ID)
	resp, err := h.IngestEmail(authCtx, connect.NewRequest(&toquiv1.IngestEmailRequest{RawEmail: rawEmail}))
	if err != nil {
		t.Fatalf("IngestEmail on latin-1 body failed (the exact regression): %v", err)
	}
	if len(resp.Msg.Bookings) != 1 {
		t.Fatalf("expected 1 booking, got %d", len(resp.Msg.Bookings))
	}
	// No trips → unattached booking.
	if resp.Msg.Bookings[0].TripId != "" {
		t.Errorf("expected unattached booking, got trip_id %q", resp.Msg.Bookings[0].TripId)
	}
}

// TestIngestEmail_EmptyBodyRejected verifies a message with no readable
// text is rejected with InvalidArgument rather than calling the AI.
func TestIngestEmail_EmptyBodyRejected(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	queries := dbgen.New(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "g_empty_email", Valid: true},
		Email:    "empty@example.com",
		Name:     pgtype.Text{String: "Empty", Valid: true},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Fail-loud AI provider: it must never be called for an empty body.
	svc := booking.NewService(env.Pool, &cannedAIProvider{json: `{"type":"hotel"}`})
	h := handlers.NewBookingHandler(svc, queries)

	rawEmail := "From: a@b.com\r\nSubject: nothing\r\nContent-Type: text/html\r\n\r\n<html><head></head><body></body></html>\r\n"
	authCtx := auth.ContextWithUserID(ctx, user.ID)
	_, err = h.IngestEmail(authCtx, connect.NewRequest(&toquiv1.IngestEmailRequest{RawEmail: rawEmail}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("empty body: got %v, want CodeInvalidArgument", err)
	}
}

func TestIngest_AnAdvertIsNoBooking(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	queries := dbgen.New(env.Pool)
	user := datesTestUser(t, queries, "advert").ID
	tripID := newTrip(t, env, user)
	ctx := auth.ContextWithUserID(context.Background(), user)
	for text, parsed := range map[string]string{
		"30% off":             `{"type":"none","title":"Seat sale"}`,
		"Finish your booking": `{"type":"hotel","mail_kind":"offer","title":"Hotel Sol","start_time":"2027-03-14"}`,
	} {
		h := handlers.NewBookingHandler(booking.NewService(env.Pool, &cannedAIProvider{json: parsed}), queries)
		_, pasted := h.IngestBooking(ctx, connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), RawText: text}))
		_, mailed := h.IngestEmail(ctx, connect.NewRequest(&toquiv1.IngestEmailRequest{RawEmail: "From: a@b.com\r\nSubject: Sale\r\n\r\n" + text + "\r\n"}))
		for how, err := range map[string]error{"pasted": pasted, "mailed": mailed} {
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%q %s: %v, want invalid argument", text, how, err)
			}
		}
	}
	var rows int
	if err := env.Pool.QueryRow(context.Background(), "SELECT (SELECT count(*) FROM bookings) + (SELECT count(*) FROM itinerary_items)").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d bookings and plan items, want none (%v)", rows, err)
	}
}
