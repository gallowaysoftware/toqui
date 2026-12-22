package places

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeStore struct {
	mu       sync.Mutex
	unplaced map[uuid.UUID][]Item
	cache    map[string]*Point // present with nil: asked and not found
	placed   map[uuid.UUID]*Point
	names    map[uuid.UUID]string
	nameErr  error
	forgot   []time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		unplaced: map[uuid.UUID][]Item{},
		cache:    map[string]*Point{},
		placed:   map[uuid.UUID]*Point{},
		names:    map[uuid.UUID]string{},
	}
}

func (s *fakeStore) Unplaced(_ context.Context, tripID uuid.UUID) ([]Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Item
	for _, item := range s.unplaced[tripID] {
		if _, done := s.placed[item.ID]; !done {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *fakeStore) Cached(_ context.Context, service, key string) (Point, bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, hit := s.cache[service+"|"+key]
	if !hit || p == nil {
		return Point{}, false, hit, nil
	}
	return *p, true, true, nil
}

func (s *fakeStore) Remember(_ context.Context, service, key string, p Point, found bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found {
		s.cache[service+"|"+key] = &p
	} else {
		s.cache[service+"|"+key] = nil
	}
	return nil
}

func (s *fakeStore) Place(_ context.Context, itemID uuid.UUID, p *Point) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placed[itemID] = p
	return nil
}

func (s *fakeStore) Name(_ context.Context, _ uuid.UUID, names map[uuid.UUID]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nameErr != nil {
		return s.nameErr
	}
	for id, name := range names {
		s.names[id] = name
	}
	return nil
}

func (s *fakeStore) Forget(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgot = append(s.forgot, before)
	return nil
}

func (s *fakeStore) forgotBefore() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.forgot...)
}

func (s *fakeStore) placedAt(id uuid.UUID) (*Point, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.placed[id]
	return p, ok
}

type fakeGeocoder struct {
	mu    sync.Mutex
	known map[string]Point
	fail  map[string]error
	asked []string
	onAsk func(phrase string)
}

func (g *fakeGeocoder) Name() string { return "fake" }

func (g *fakeGeocoder) Locate(_ context.Context, q Query) (Point, bool, error) {
	phrase := q.phrase()
	g.mu.Lock()
	g.asked = append(g.asked, phrase)
	onAsk := g.onAsk
	err := g.fail[phrase]
	p, found := g.known[phrase]
	g.mu.Unlock()
	if onAsk != nil {
		onAsk(phrase)
	}
	return p, found && err == nil, err
}

func (g *fakeGeocoder) askedFor() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.asked...)
}

func named(name string) Item {
	return Item{ID: uuid.New(), LocationName: name}
}

func TestLocator_PlacesWhatItFindsAndMarksWhatItDoesNot(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	kyoto, nowhere, untitled := named("Kyoto Station"), named("Atlantis"), Item{ID: uuid.New(), Title: "Free afternoon"}
	store.unplaced[trip] = []Item{kyoto, nowhere, untitled}
	geo := &fakeGeocoder{known: map[string]Point{"Kyoto Station": {Lat: 34.98, Lng: 135.75}}}

	if err := NewLocator(store, geo).locate(context.Background(), trip); err != nil {
		t.Fatal(err)
	}

	if p, ok := store.placedAt(kyoto.ID); !ok || p == nil || p.Lat != 34.98 {
		t.Errorf("Kyoto Station placed at %v (recorded %v)", p, ok)
	}
	for _, item := range []Item{nowhere, untitled} {
		if p, ok := store.placedAt(item.ID); !ok || p != nil {
			t.Errorf("%q: recorded %v at %v, want marked as not found", item.LocationName+item.Title, ok, p)
		}
	}
	if got := geo.askedFor(); len(got) != 2 {
		t.Errorf("asked the service %v, want one question per named place", got)
	}
}

func TestLocator_AsksTheServiceOncePerPlace(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	first, second, missing, missingAgain := named("Kyoto Station"), named("kyoto  station"), named("Atlantis"), named("Atlantis")
	store.unplaced[trip] = []Item{first, second, missing, missingAgain}
	geo := &fakeGeocoder{known: map[string]Point{"Kyoto Station": {Lat: 34.98, Lng: 135.75}}}

	if err := NewLocator(store, geo).locate(context.Background(), trip); err != nil {
		t.Fatal(err)
	}

	if got := geo.askedFor(); len(got) != 2 {
		t.Errorf("asked %v, want each place asked once, found or not", got)
	}
	if p, _ := store.placedAt(second.ID); p == nil || p.Lng != 135.75 {
		t.Errorf("the second item took %v, want the remembered answer", p)
	}
}

func TestLocator_TriesTheNextCandidate(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	hotel := Item{ID: uuid.New(), Booking: hotelBooking(`{"hotel_name":"Hotel Lutetia","address":"45 Bd Raspail Nº 4, Paris, FR 75006"}`)}
	store.unplaced[trip] = []Item{hotel}
	geo := &fakeGeocoder{known: map[string]Point{"Hotel Lutetia, Paris, FR": {Lat: 48.85, Lng: 2.32}}}

	if err := NewLocator(store, geo).locate(context.Background(), trip); err != nil {
		t.Fatal(err)
	}
	if p, _ := store.placedAt(hotel.ID); p == nil || p.Lat != 48.85 {
		t.Errorf("hotel placed at %v, want the answer for its name and town", p)
	}
}

func TestLocator_AServiceErrorLeavesTheRestForLater(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	before, broken, after := named("Kyoto Station"), named("Osaka Castle"), named("Nara Park")
	store.unplaced[trip] = []Item{before, broken, after}
	geo := &fakeGeocoder{
		known: map[string]Point{"Kyoto Station": {Lat: 1}, "Nara Park": {Lat: 2}},
		fail:  map[string]error{"Osaka Castle": errors.New("nominatim answered 429")},
	}

	if err := NewLocator(store, geo).locate(context.Background(), trip); err == nil {
		t.Fatal("expected the service's error")
	}
	if _, ok := store.placedAt(before.ID); !ok {
		t.Error("the item looked up before the error was not saved")
	}
	for _, item := range []Item{broken, after} {
		if _, ok := store.placedAt(item.ID); ok {
			t.Errorf("%q was marked as tried; an error says nothing about the place", item.LocationName)
		}
	}
	if _, _, hit, _ := store.Cached(context.Background(), "fake", "osaka castle"); hit {
		t.Error("an error was remembered as an answer")
	}
}

func TestLocator_QueuesATripOnceAndRuns(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	item := named("Kyoto Station")
	store.unplaced[trip] = []Item{item}
	release := make(chan struct{})
	geo := &fakeGeocoder{known: map[string]Point{"Kyoto Station": {Lat: 34.98}}}
	geo.onAsk = func(string) { <-release }
	l := NewLocator(store, geo)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()

	l.LocateTrip(trip)
	waitFor(t, func() bool { return len(geo.askedFor()) == 1 })
	// Views of the trip while its lookup runs.
	l.LocateTrip(trip)
	l.LocateTrip(trip)
	if n := len(l.queue); n != 0 {
		t.Errorf("%d more lookups queued behind the one running", n)
	}
	close(release)
	waitFor(t, func() bool { _, ok := store.placedAt(item.ID); return ok })

	// Once it has finished the trip can be queued again.
	waitFor(t, func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.queued[trip]
	})
	cancel()
	<-done
}

func TestLocator_RestsAfterTheServiceFails(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	item := named("Osaka Castle")
	store.unplaced[trip] = []Item{item}
	geo := &fakeGeocoder{
		known: map[string]Point{"Osaka Castle": {Lat: 34.68}},
		fail:  map[string]error{"Osaka Castle": errors.New("nominatim answered 403")},
	}
	l := NewLocator(store, geo)
	l.rest = time.Hour

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()

	l.LocateTrip(trip)
	waitFor(t, func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.queued[trip] && !l.restUntil.IsZero()
	})
	// With the worker stopped, anything queued stays in the queue to be counted.
	cancel()
	<-done
	for range 5 {
		l.LocateTrip(trip)
	}
	if len(l.queue) != 0 || len(geo.askedFor()) != 1 {
		t.Errorf("asked %d times with %d queued, want the one failed request and then quiet", len(geo.askedFor()), len(l.queue))
	}

	// The rest over and the service back, the next view gets its answer.
	l.mu.Lock()
	l.restUntil = time.Now().Add(-time.Second)
	l.mu.Unlock()
	geo.mu.Lock()
	geo.fail = nil
	geo.mu.Unlock()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go l.Run(ctx)
	l.LocateTrip(trip)
	waitFor(t, func() bool { p, ok := store.placedAt(item.ID); return ok && p != nil })
}

func TestLocator_AFailureAlsoRestsTheTripsAlreadyQueued(t *testing.T) {
	store := newFakeStore()
	geo := &fakeGeocoder{fail: map[string]error{"Osaka Castle": errors.New("nominatim answered 403")}}
	l := NewLocator(store, geo)
	l.rest = time.Hour
	trips := make([]uuid.UUID, 20)
	for i := range trips {
		trips[i] = uuid.New()
		store.unplaced[trips[i]] = []Item{named("Osaka Castle")}
		l.LocateTrip(trips[i])
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.Run(ctx)
	waitFor(t, func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.queued) == 0
	})

	if got := geo.askedFor(); len(got) != 1 {
		t.Errorf("a service that refused was asked %d times, want once", len(got))
	}
}

func TestLocator_ForgetsOldAnswersEvenWithLookupsOff(t *testing.T) {
	for name, geo := range map[string]Geocoder{"on": &fakeGeocoder{}, "off": nil} {
		store := newFakeStore()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { NewLocator(store, geo).Run(ctx); close(done) }()
		waitFor(t, func() bool { return len(store.forgotBefore()) == 1 })
		cancel()
		<-done

		// The privacy page promises this figure.
		const promised = 90 * 24 * time.Hour
		age := time.Since(store.forgotBefore()[0])
		if age < promised || age > promised+time.Minute {
			t.Errorf("%s: forgot answers older than %v, want %v", name, age, promised)
		}
	}
}

func TestLocator_AFullQueueDropsTheRequest(t *testing.T) {
	l := NewLocator(newFakeStore(), &fakeGeocoder{})
	for range cap(l.queue) + 10 {
		l.LocateTrip(uuid.New())
	}
	if len(l.queue) != cap(l.queue) {
		t.Errorf("queue holds %d, want it full at %d", len(l.queue), cap(l.queue))
	}
	late := uuid.New()
	l.LocateTrip(late)
	if l.queued[late] {
		t.Error("a dropped trip is remembered as queued, so it could never be queued again")
	}
}

func TestLocator_OffKeepsNamesAndAsksNothing(t *testing.T) {
	trip, item := uuid.New(), uuid.New()
	store := newFakeStore()
	l := NewLocator(store, nil)

	l.NameItems(context.Background(), trip, map[uuid.UUID]string{item: "Kyoto Station"})
	l.LocateTrip(trip)

	if store.names[item] != "Kyoto Station" {
		t.Error("the place's name was not kept for the day lookups are turned on")
	}
	if len(l.queue) != 0 || l.Enabled() {
		t.Error("a locator with no service queued a lookup")
	}
}

func TestLocator_NamingQueuesTheTrip(t *testing.T) {
	trip := uuid.New()
	store := newFakeStore()
	l := NewLocator(store, &fakeGeocoder{})

	l.NameItems(context.Background(), trip, nil)
	if len(l.queue) != 0 {
		t.Error("queued a trip with nothing named")
	}
	l.NameItems(context.Background(), trip, map[uuid.UUID]string{uuid.New(): "Kyoto Station"})
	if len(l.queue) != 1 {
		t.Errorf("queue holds %d, want the trip", len(l.queue))
	}

	store.nameErr = errors.New("db down")
	other := uuid.New()
	l.NameItems(context.Background(), other, map[uuid.UUID]string{uuid.New(): "Nara Park"})
	if l.queued[other] {
		t.Error("queued a lookup for names that were not saved")
	}
}

func TestLocator_NilIsSafe(t *testing.T) {
	var l *Locator
	l.LocateTrip(uuid.New())
	l.NameItems(context.Background(), uuid.New(), map[uuid.UUID]string{uuid.New(): "x"})
	l.Run(context.Background())
	if l.Enabled() {
		t.Error("a nil locator reports itself enabled")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
