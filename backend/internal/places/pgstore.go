package places

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

type PGStore struct {
	pool *pgxpool.Pool
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Bounds one read; locate asks again until a trip has none left.
const unplacedBatch = 25

func (s *PGStore) Unplaced(ctx context.Context, tripID uuid.UUID) ([]Item, error) {
	const q = `
		SELECT i.id, COALESCE(i.title, ''), COALESCE(i.location_name, ''), COALESCE(i.booking_part, 0),
		       b.id, COALESCE(b.type, ''), b.address, b.departure_location, b.details_json
		  FROM itinerary_items i
		  LEFT JOIN bookings b ON b.id = i.booking_id
		 WHERE i.trip_id = $1
		   AND i.location IS NULL
		   AND i.location_checked_at IS NULL
		   AND (i.booking_id IS NOT NULL OR btrim(COALESCE(i.location_name, '')) <> '')
		 ORDER BY i.day_number, i.order_in_day, i.id
		 LIMIT $2`
	rows, err := s.pool.Query(ctx, q, tripID, unplacedBatch)
	if err != nil {
		return nil, fmt.Errorf("list unplaced items: %w", err)
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var (
			item      Item
			bookingID pgtype.UUID
			b         dbgen.Booking
		)
		if err := rows.Scan(&item.ID, &item.Title, &item.LocationName, &item.Part,
			&bookingID, &b.Type, &b.Address, &b.DepartureLocation, &b.DetailsJson); err != nil {
			return nil, fmt.Errorf("scan unplaced item: %w", err)
		}
		if bookingID.Valid {
			b.ID = bookingID.Bytes
			item.Booking = &b
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PGStore) Cached(ctx context.Context, service, key string) (Point, bool, bool, error) {
	const q = `
		SELECT ST_Y(location::geometry), ST_X(location::geometry)
		  FROM place_lookups
		 WHERE provider = $1 AND query = $2`
	var lat, lng pgtype.Float8
	err := s.pool.QueryRow(ctx, q, service, key).Scan(&lat, &lng)
	if errors.Is(err, pgx.ErrNoRows) {
		return Point{}, false, false, nil
	}
	if err != nil {
		return Point{}, false, false, fmt.Errorf("read place lookup: %w", err)
	}
	if !lat.Valid || !lng.Valid {
		return Point{}, false, true, nil
	}
	return Point{Lat: lat.Float64, Lng: lng.Float64}, true, true, nil
}

func (s *PGStore) Remember(ctx context.Context, service, key string, p Point, found bool) error {
	const q = `
		INSERT INTO place_lookups (provider, query, location)
		VALUES ($1, $2, CASE WHEN $3::boolean THEN ST_SetSRID(ST_MakePoint($4::float8, $5::float8), 4326)::geography END)
		ON CONFLICT (provider, query)
		DO UPDATE SET location = EXCLUDED.location, looked_up_at = now()`
	if _, err := s.pool.Exec(ctx, q, service, key, found, p.Lng, p.Lat); err != nil {
		return fmt.Errorf("save place lookup: %w", err)
	}
	return nil
}

func (s *PGStore) Place(ctx context.Context, item Item, p *Point) error {
	var lat, lng float64
	if p != nil {
		lat, lng = p.Lat, p.Lng
	}
	const q = `
		UPDATE itinerary_items
		   SET location = CASE WHEN $2::boolean THEN ST_SetSRID(ST_MakePoint($3::float8, $4::float8), 4326)::geography END,
		       location_checked_at = now()
		 WHERE id = $1 AND location IS NULL AND COALESCE(location_name, '') = $5`
	if _, err := s.pool.Exec(ctx, q, item.ID, p != nil, lng, lat, item.LocationName); err != nil {
		return fmt.Errorf("save item position: %w", err)
	}
	return nil
}

func (s *PGStore) Name(ctx context.Context, tripID uuid.UUID, names map[uuid.UUID]string) error {
	ids := make([]uuid.UUID, 0, len(names))
	texts := make([]string, 0, len(names))
	for id, name := range names {
		ids = append(ids, id)
		texts = append(texts, name)
	}
	const q = `
		UPDATE itinerary_items i
		   SET location_name = v.name
		  FROM unnest($2::uuid[], $3::text[]) AS v(id, name)
		 WHERE i.id = v.id AND i.trip_id = $1`
	if _, err := s.pool.Exec(ctx, q, tripID, ids, texts); err != nil {
		return fmt.Errorf("save item places: %w", err)
	}
	return nil
}

func (s *PGStore) Forget(ctx context.Context, before time.Time) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM place_lookups WHERE looked_up_at < $1`, before); err != nil {
		return fmt.Errorf("expire place lookups: %w", err)
	}
	return nil
}
