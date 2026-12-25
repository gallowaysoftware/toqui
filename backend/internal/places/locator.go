package places

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Store is the database as the Locator uses it.
type Store interface {
	// Unplaced returns some of a trip's items for which NeedsLookup holds.
	Unplaced(ctx context.Context, tripID uuid.UUID) ([]Item, error)
	// Cached returns the answer a service gave before; hit is false when it
	// was never asked.
	Cached(ctx context.Context, service, key string) (p Point, found, hit bool, err error)
	Remember(ctx context.Context, service, key string, p Point, found bool) error
	// Place records a lookup's outcome on an item; a nil point is "not found".
	// It does nothing to an item whose place was renamed meanwhile.
	Place(ctx context.Context, item Item, p *Point) error
	// Name records where the creator of each item said it is.
	Name(ctx context.Context, tripID uuid.UUID, names map[uuid.UUID]string) error
	// Forget drops the answers remembered before a time.
	Forget(ctx context.Context, before time.Time) error
}

// Remembered answers hold place names and addresses with no owner to delete
// them with, so they are not kept for good.
const (
	cacheLife  = 90 * 24 * time.Hour
	forgetEach = 24 * time.Hour
)

// Locator gives a trip's items their map positions in the background, one
// trip at a time, so a slow or rate-limited service never holds up a request.
type Locator struct {
	store    Store
	geocoder Geocoder

	queue  chan uuid.UUID
	mu     sync.Mutex
	queued map[uuid.UUID]bool
	// restUntil is when lookups resume after one failed. A service that is
	// down, or has blocked this caller, is not asked again by every view.
	restUntil time.Time
	rest      time.Duration
}

// NewLocator returns a locator; a nil geocoder makes one that only records
// names, for a later day when lookups are turned on.
func NewLocator(store Store, geocoder Geocoder) *Locator {
	return &Locator{
		store:    store,
		geocoder: geocoder,
		queue:    make(chan uuid.UUID, 256),
		queued:   map[uuid.UUID]bool{},
		rest:     10 * time.Minute,
	}
}

// Enabled reports whether items will be looked up at all.
func (l *Locator) Enabled() bool {
	return l != nil && l.geocoder != nil
}

// NameItems records where newly created items are and queues their trip.
func (l *Locator) NameItems(ctx context.Context, tripID uuid.UUID, names map[uuid.UUID]string) {
	if l == nil || len(names) == 0 {
		return
	}
	if err := l.store.Name(ctx, tripID, names); err != nil {
		slog.Warn("record item places failed", "trip_id", tripID, "error", err)
		return
	}
	l.LocateTrip(tripID)
}

// LocateTrip queues a trip's unplaced items for lookup and returns at once.
// A trip already waiting is not queued twice. A full queue, or a service
// that has just failed, drops the request: a later view of the trip asks again.
func (l *Locator) LocateTrip(tripID uuid.UUID) {
	if !l.Enabled() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.queued[tripID] || time.Now().Before(l.restUntil) {
		return
	}
	select {
	case l.queue <- tripID:
		l.queued[tripID] = true
	default:
	}
}

// Run looks up queued trips until ctx ends. It runs with lookups off too,
// so that answers remembered while they were on still expire.
func (l *Locator) Run(ctx context.Context) {
	if l == nil {
		return
	}
	forget := time.NewTicker(forgetEach)
	defer forget.Stop()
	l.forget(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-forget.C:
			l.forget(ctx)
		case tripID := <-l.queue:
			l.mu.Lock()
			resting := time.Now().Before(l.restUntil)
			l.mu.Unlock()
			var err error
			// Trips queued before the service failed wait for a later view
			// like any other: a service that blocked us is not asked again
			// once for each of them.
			if !resting {
				err = l.locate(ctx, tripID)
			}
			if err != nil && ctx.Err() == nil {
				slog.Warn("place lookup stopped early", "trip_id", tripID, "error", err, "resting", l.rest)
			}
			// Cleared only now, so views of the trip during the lookup do
			// not queue it again behind itself.
			l.mu.Lock()
			delete(l.queued, tripID)
			if err != nil {
				l.restUntil = time.Now().Add(l.rest)
			}
			l.mu.Unlock()
		}
	}
}

func (l *Locator) forget(ctx context.Context) {
	if err := l.store.Forget(ctx, time.Now().Add(-cacheLife)); err != nil && ctx.Err() == nil {
		slog.Warn("expire remembered place lookups failed", "error", err)
	}
}

// locate places a trip's items. An error from the service leaves the rest
// untouched, to be tried when the trip is next viewed.
func (l *Locator) locate(ctx context.Context, tripID uuid.UUID) error {
	for {
		items, err := l.store.Unplaced(ctx, tripID)
		if err != nil || len(items) == 0 {
			return err
		}
		for _, item := range items {
			p, err := l.find(ctx, item)
			if err != nil {
				return err
			}
			if err := l.store.Place(ctx, item, p); err != nil {
				return err
			}
		}
	}
}

func (l *Locator) find(ctx context.Context, item Item) (*Point, error) {
	service := l.geocoder.Name()
	for _, q := range Candidates(item) {
		key := cacheKey(q)
		p, found, hit, err := l.store.Cached(ctx, service, key)
		if err != nil {
			return nil, err
		}
		if !hit {
			reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			p, found, err = l.geocoder.Locate(reqCtx, q)
			cancel()
			if err != nil {
				return nil, err
			}
			if err := l.store.Remember(ctx, service, key, p, found); err != nil {
				return nil, err
			}
		}
		if found {
			return &p, nil
		}
	}
	return nil, nil
}
