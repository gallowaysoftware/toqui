//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/places"
	"github.com/gallowaysoftware/toqui/backend/internal/trip"
)

// TestPlaceStore runs the locator's SQL against Postgres: which items it
// offers for lookup, what it remembers of a service's answers, and that a
// position it saves is the one the itinerary reads back.
func TestPlaceStore(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx := context.Background()
	if _, err := env.Pool.Exec(ctx, "TRUNCATE TABLE place_lookups"); err != nil {
		t.Fatalf("truncate place_lookups: %v", err)
	}
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)
	store := places.NewPGStore(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "place-lookup-user", Valid: true},
		Email:    "places@example.com",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Paris", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}
	other, err := tripSvc.Create(ctx, user.ID, "Elsewhere", "", nil, nil)
	if err != nil {
		t.Fatalf("create second trip: %v", err)
	}

	newItem := func(tripID uuid.UUID, day int, title string) uuid.UUID {
		t.Helper()
		item, err := tripSvc.CreateItineraryItemForOwnerOrEditor(ctx, user.ID, tripID, day, 0, "activity", title, "", nil, "", trip.Times{})
		if err != nil {
			t.Fatalf("create item %q: %v", title, err)
		}
		return item.ID
	}
	untitled := newItem(tr.ID, 1, "Free afternoon")
	louvre := newItem(tr.ID, 2, "Morning at the Louvre")
	elsewhere := newItem(other.ID, 1, "Another trip's item")

	hotel, err := queries.CreateBooking(ctx, dbgen.CreateBookingParams{
		UserID:      user.ID,
		TripID:      pgtype.UUID{Bytes: tr.ID, Valid: true},
		Type:        "hotel",
		Title:       "Hotel Lutetia",
		Source:      "manual",
		Address:     pgtype.Text{String: "45 Boulevard Raspail, Paris", Valid: true},
		DetailsJson: []byte(`{"hotel_name":"Hotel Lutetia"}`),
	})
	if err != nil {
		t.Fatalf("create booking: %v", err)
	}
	stay, err := queries.CreateItineraryItemFromBooking(ctx, dbgen.CreateItineraryItemFromBookingParams{
		TripID:     tr.ID,
		DayNumber:  pgtype.Int4{Int32: 1, Valid: true},
		OrderInDay: pgtype.Int4{Int32: 0, Valid: true},
		Type:       pgtype.Text{String: "hotel", Valid: true},
		Title:      pgtype.Text{String: "Stay at Hotel Lutetia", Valid: true},
		BookingID:  pgtype.UUID{Bytes: hotel.ID, Valid: true},
	})
	if err != nil {
		t.Fatalf("create booking item: %v", err)
	}

	// A name given for another trip's item must not land on it.
	if err := store.Name(ctx, tr.ID, map[uuid.UUID]string{
		louvre:    "Louvre Museum, Paris, France",
		elsewhere: "Somewhere",
	}); err != nil {
		t.Fatalf("Name: %v", err)
	}

	unplaced, err := store.Unplaced(ctx, tr.ID)
	if err != nil {
		t.Fatalf("Unplaced: %v", err)
	}
	if len(unplaced) != 2 || unplaced[0].ID != stay.ID || unplaced[1].ID != louvre {
		t.Fatalf("Unplaced = %+v, want the booking's item then the named one, and not %v", unplaced, untitled)
	}
	if b := unplaced[0].Booking; b == nil || b.Type != "hotel" || b.Address.String != "45 Boulevard Raspail, Paris" || string(b.DetailsJson) == "" {
		t.Errorf("booking's item came back with booking %+v", unplaced[0].Booking)
	}
	if unplaced[1].Booking != nil || unplaced[1].LocationName != "Louvre Museum, Paris, France" || unplaced[1].Title != "Morning at the Louvre" {
		t.Errorf("named item = %+v", unplaced[1])
	}
	if got, err := store.Unplaced(ctx, other.ID); err != nil || len(got) != 0 {
		t.Errorf("the other trip offers %+v (err %v), want nothing: its item was never named", got, err)
	}

	// The same rule, as the handler applies it to the rows it has loaded.
	items, err := tripSvc.GetItinerary(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	needing := map[uuid.UUID]bool{}
	for _, item := range items {
		needing[item.ID] = places.NeedsLookup(item)
	}
	if !needing[stay.ID] || !needing[louvre] || needing[untitled] {
		t.Errorf("NeedsLookup = %v, want it to agree with Unplaced", needing)
	}

	// What a service answered, found or not, is read back as given.
	if _, _, hit, err := store.Cached(ctx, "nominatim", "louvre museum, paris, france"); err != nil || hit {
		t.Fatalf("Cached before any answer: hit %v, err %v", hit, err)
	}
	if err := store.Remember(ctx, "nominatim", "louvre museum, paris, france", places.Point{Lat: 48.8606, Lng: 2.3376}, true); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if err := store.Remember(ctx, "nominatim", "atlantis", places.Point{}, false); err != nil {
		t.Fatalf("Remember a miss: %v", err)
	}
	p, found, hit, err := store.Cached(ctx, "nominatim", "louvre museum, paris, france")
	if err != nil || !hit || !found || !near(p.Lat, 48.8606) || !near(p.Lng, 2.3376) {
		t.Errorf("Cached = %+v, found %v, hit %v, err %v", p, found, hit, err)
	}
	if _, found, hit, err := store.Cached(ctx, "nominatim", "atlantis"); err != nil || !hit || found {
		t.Errorf("a remembered miss: found %v, hit %v, err %v", found, hit, err)
	}
	if _, _, hit, _ := store.Cached(ctx, "google", "atlantis"); hit {
		t.Error("one service's answer was read back as another's")
	}

	// A saved position is the one the itinerary reads, and both outcomes
	// take the item off the list.
	renamed := unplaced[1]
	renamed.LocationName = "Louvre-Lens"
	if err := store.Place(ctx, renamed, &places.Point{Lat: 50.43, Lng: 2.8}); err != nil {
		t.Fatalf("Place an answer for another name: %v", err)
	}
	if got, err := store.Unplaced(ctx, tr.ID); err != nil || len(got) != 2 {
		t.Errorf("an answer for a name the item no longer has placed it: unplaced = %+v, err %v", got, err)
	}
	if err := store.Place(ctx, unplaced[1], &places.Point{Lat: 48.8606, Lng: 2.3376}); err != nil {
		t.Fatalf("Place: %v", err)
	}
	if err := store.Place(ctx, unplaced[0], nil); err != nil {
		t.Fatalf("Place not found: %v", err)
	}
	coords, err := tripSvc.GetItineraryCoords(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetItineraryCoords: %v", err)
	}
	if len(coords) != 1 || coords[0].ID != louvre || !near(coords[0].Latitude, 48.8606) || !near(coords[0].Longitude, 2.3376) {
		t.Errorf("coords = %+v, want the Louvre at 48.8606, 2.3376", coords)
	}
	if left, err := store.Unplaced(ctx, tr.ID); err != nil || len(left) != 0 {
		t.Errorf("still offered after lookup: %+v (err %v)", left, err)
	}
	items, err = tripSvc.GetItinerary(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	for _, item := range items {
		if places.NeedsLookup(item) {
			t.Errorf("%q still needs a lookup after one ran", item.Title.String)
		}
	}

	// A copy of the trip keeps its places.
	copied, err := tripSvc.CloneTrip(ctx, user.ID, tr.ID, "")
	if err != nil {
		t.Fatalf("CloneTrip: %v", err)
	}
	coords, err = tripSvc.GetItineraryCoords(ctx, copied.ID)
	if err != nil {
		t.Fatalf("GetItineraryCoords of the copy: %v", err)
	}
	if len(coords) != 1 || !near(coords[0].Latitude, 48.8606) || !near(coords[0].Longitude, 2.3376) {
		t.Errorf("the copy's coords = %+v, want the Louvre's", coords)
	}
	copiedItems, err := tripSvc.GetItinerary(ctx, copied.ID)
	if err != nil {
		t.Fatalf("GetItinerary of the copy: %v", err)
	}
	var names []string
	for _, item := range copiedItems {
		if item.LocationName.Valid {
			names = append(names, item.LocationName.String)
		}
	}
	if len(names) != 1 || names[0] != "Louvre Museum, Paris, France" {
		t.Errorf("the copy's place names = %v, want the Louvre's", names)
	}

	// Old answers expire; recent ones stay.
	if _, err := env.Pool.Exec(ctx,
		"UPDATE place_lookups SET looked_up_at = now() - interval '100 days' WHERE query = 'atlantis'"); err != nil {
		t.Fatalf("age a lookup: %v", err)
	}
	if err := store.Forget(ctx, time.Now().Add(-90*24*time.Hour)); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if _, _, hit, _ := store.Cached(ctx, "nominatim", "atlantis"); hit {
		t.Error("an answer 100 days old outlived a 90-day limit")
	}
	if _, _, hit, _ := store.Cached(ctx, "nominatim", "louvre museum, paris, france"); !hit {
		t.Error("a fresh answer was forgotten")
	}
}

func near(got, want float64) bool {
	d := got - want
	return d < 1e-6 && d > -1e-6
}

type stubGeocoder map[string]places.Point

func (stubGeocoder) Name() string { return "stub" }

func (g stubGeocoder) Locate(_ context.Context, q places.Query) (places.Point, bool, error) {
	p, ok := g[q.Text]
	return p, ok, nil
}

// TestPlaceLookupEndToEnd follows a place from the chat tool that names it to
// the itinerary a client reads, and a booking's item from the first view of
// its trip.
func TestPlaceLookupEndToEnd(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := env.Pool.Exec(ctx, "TRUNCATE TABLE place_lookups"); err != nil {
		t.Fatalf("truncate place_lookups: %v", err)
	}
	queries := dbgen.New(env.Pool)
	tripSvc := trip.NewService(env.Pool)

	user, err := queries.UpsertUserByGoogleID(ctx, dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "place-e2e-user", Valid: true},
		Email:    "places-e2e@example.com",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	tr, err := tripSvc.Create(ctx, user.ID, "Paris", "", nil, nil)
	if err != nil {
		t.Fatalf("create trip: %v", err)
	}

	locator := places.NewLocator(places.NewPGStore(env.Pool), stubGeocoder{
		"Louvre Museum, Paris, France": {Lat: 48.8606, Lng: 2.3376},
		"CDG":                          {Lat: 49.0097, Lng: 2.5479},
		"Musée d'Orsay, Paris, France": {Lat: 48.86, Lng: 2.3266},
	})
	go locator.Run(ctx)

	tool := handlers.NewCreateItineraryTool(tripSvc, tr.ID, user.ID, nil).WithLocator(locator)
	if _, err := tool.Execute(ctx, json.RawMessage(`{"items":[
		{"day_number":1,"title":"Morning at the Louvre","type":"sightseeing","location_name":"Louvre Museum, Paris, France"},
		{"day_number":1,"title":"Free afternoon","type":"activity"}]}`)); err != nil {
		t.Fatalf("tool.Execute: %v", err)
	}
	waitForCoords(t, tripSvc, tr.ID, 1)

	// A booking's item is created with no place of its own; opening the trip
	// is what sends it to be looked up.
	flight, err := queries.CreateBooking(ctx, dbgen.CreateBookingParams{
		UserID:      user.ID,
		TripID:      pgtype.UUID{Bytes: tr.ID, Valid: true},
		Type:        "flight",
		Title:       "Flight home",
		Source:      "manual",
		DetailsJson: []byte(`{"departure_airport":"CDG Paris"}`),
	})
	if err != nil {
		t.Fatalf("create booking: %v", err)
	}
	if _, err := queries.CreateItineraryItemFromBooking(ctx, dbgen.CreateItineraryItemFromBookingParams{
		TripID:     tr.ID,
		DayNumber:  pgtype.Int4{Int32: 2, Valid: true},
		OrderInDay: pgtype.Int4{Int32: 0, Valid: true},
		Type:       pgtype.Text{String: "flight", Valid: true},
		Title:      pgtype.Text{String: "Flight home", Valid: true},
		BookingID:  pgtype.UUID{Bytes: flight.ID, Valid: true},
	}); err != nil {
		t.Fatalf("create booking item: %v", err)
	}

	handler := handlers.NewTripHandler(tripSvc, nil, nil, queries).WithLocator(locator)
	view := func() *toquiv1.Itinerary {
		t.Helper()
		resp, err := handler.GetItinerary(auth.ContextWithUserID(ctx, user.ID),
			connect.NewRequest(&toquiv1.GetItineraryRequest{TripId: tr.ID.String()}))
		if err != nil {
			t.Fatalf("GetItinerary: %v", err)
		}
		return resp.Msg.Itinerary
	}
	view()
	waitForCoords(t, tripSvc, tr.ID, 2)

	located := map[string][2]float64{}
	for _, day := range view().Days {
		for _, item := range day.Items {
			if item.Location != nil {
				located[item.Title] = [2]float64{item.Location.Latitude, item.Location.Longitude}
			}
		}
	}
	if len(located) != 2 || !near(located["Morning at the Louvre"][0], 48.8606) || !near(located["Flight home"][1], 2.5479) {
		t.Errorf("the itinerary places %v, want the Louvre and the airport and nothing else", located)
	}

	items, err := tripSvc.GetItinerary(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetItinerary: %v", err)
	}
	editTool := handlers.NewEditItineraryTool(tripSvc, tr.ID, user.ID).WithLocator(locator)
	edit := func(fields string) {
		t.Helper()
		for _, item := range items {
			if item.Title.String == "Morning at the Louvre" {
				if out, err := editTool.Execute(ctx, json.RawMessage(`{"items":[{"ref":"`+item.ID.String()+`",`+fields+`}]}`)); err != nil || !strings.Contains(string(out), `"changed_count":1`) {
					t.Fatalf("edit: %s, %v", out, err)
				}
			}
		}
	}
	at := func() (lat float64) {
		t.Helper()
		if err := env.Pool.QueryRow(ctx, `SELECT COALESCE(ST_Y(location::geometry), 0) FROM itinerary_items WHERE trip_id = $1 AND title = 'Morning at the Louvre'`, tr.ID).Scan(&lat); err != nil {
			t.Fatalf("read the position: %v", err)
		}
		return lat
	}
	edit(`"description":"Go early"`)
	if !near(at(), 48.8606) {
		t.Error("an edit of the description lost the map position")
	}
	edit(`"location_name":"Musée d'Orsay, Paris, France"`)
	if near(at(), 48.8606) {
		t.Error("a new place kept the old one's position")
	}
	waitForCoords(t, tripSvc, tr.ID, 2)
	if !near(at(), 48.86) {
		t.Errorf("the item is at %v, want the Musée d'Orsay", at())
	}
}

func waitForCoords(t *testing.T, tripSvc *trip.Service, tripID uuid.UUID, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		coords, err := tripSvc.GetItineraryCoords(context.Background(), tripID)
		if err != nil {
			t.Fatalf("GetItineraryCoords: %v", err)
		}
		if len(coords) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d items placed, want %d", len(coords), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
