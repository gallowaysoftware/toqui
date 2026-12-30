//go:build integration

package integration

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"connectrpc.com/connect"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/ai"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/booking"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
)

// picturesProvider reads pictures as said, and a text as the first of parses
// whose key it has.
type picturesProvider struct {
	said   string
	parses map[string]string
}

func (p *picturesProvider) Name() string { return "pictures" }

func (p *picturesProvider) ChatStream(ctx context.Context, req *ai.ChatRequest) (<-chan ai.Event, error) {
	if len(req.Messages[0].ContentBlocks) > 0 {
		return (&cannedAIProvider{json: p.said}).ChatStream(ctx, req)
	}
	for key, parsed := range p.parses {
		if strings.Contains(req.Messages[0].Content, key) {
			return (&cannedAIProvider{json: parsed}).ChatStream(ctx, req)
		}
	}
	return (&cannedAIProvider{json: `{"type":"none"}`}).ChatStream(ctx, req)
}

// Tickets of different bookings are each on the trip, and the same pictures
// again add nothing.
func TestIngestBooking_Pictures(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	tripID := newTrip(t, env, user)
	provider := &picturesProvider{
		said: "Hacienda\nPNR1\n=====\nSale 5%\n=====\nHyatt\nPNR2",
		parses: map[string]string{
			"PNR1": stay("PNR1", "Hacienda", "2027-03-13", "2027-03-16"),
			"PNR2": stay("PNR2", "Hyatt", "2027-03-16", "2027-03-20"),
		},
	}
	h := handlers.NewBookingHandler(booking.NewService(env.Pool, provider), dbgen.New(env.Pool))
	ingest := func(pictures ...[]byte) (*connect.Response[toquiv1.IngestBookingResponse], error) {
		return h.IngestBooking(auth.ContextWithUserID(context.Background(), user),
			connect.NewRequest(&toquiv1.IngestBookingRequest{TripId: tripID.String(), Pictures: pictures}))
	}
	var ticket bytes.Buffer
	if err := png.Encode(&ticket, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	for _, again := range []bool{false, true} {
		res, err := ingest(ticket.Bytes(), ticket.Bytes(), ticket.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Msg.AlsoIngested) != 1 || !res.Msg.LeftOut || (res.Msg.PreviousBookingId != "") != again {
			t.Errorf("again %t: %d more, left out %t, previous %q", again, len(res.Msg.AlsoIngested), res.Msg.LeftOut, res.Msg.PreviousBookingId)
		}
	}
	var got string
	if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(confirmation_code||': '||replace(raw_source, E'\n', ' '), '; ' ORDER BY confirmation_code) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "PNR1: Hacienda PNR1; PNR2: Hyatt PNR2"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	if _, err := ingest([]byte("%PDF-1.7")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a PDF: %v", err)
	}
	provider.said = "NO TEXT"
	if _, err := ingest(ticket.Bytes()); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a landscape: %v", err)
	}
}
