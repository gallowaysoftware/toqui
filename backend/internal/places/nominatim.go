package places

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultNominatimURL is the OpenStreetMap Foundation's public service.
const DefaultNominatimURL = "https://nominatim.openstreetmap.org"

// The public service allows "an absolute maximum of 1 request per second"
// (https://operations.osmfoundation.org/policies/nominatim/).
const nominatimInterval = 1100 * time.Millisecond

type Nominatim struct {
	baseURL   string
	userAgent string
	client    *http.Client
	interval  time.Duration

	mu   sync.Mutex
	next time.Time
}

func NewNominatim(baseURL, userAgent string) *Nominatim {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultNominatimURL
	}
	return &Nominatim{
		baseURL:   baseURL,
		userAgent: strings.TrimSpace(userAgent),
		client:    &http.Client{Timeout: 10 * time.Second},
		interval:  nominatimInterval,
	}
}

func (n *Nominatim) Name() string { return "nominatim" }

// pace blocks until this caller's turn, one request per interval.
func (n *Nominatim) pace(ctx context.Context) error {
	n.mu.Lock()
	now := time.Now()
	turn := n.next
	if turn.Before(now) {
		turn = now
	}
	n.next = turn.Add(n.interval)
	n.mu.Unlock()

	timer := time.NewTimer(turn.Sub(now))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (n *Nominatim) Locate(ctx context.Context, q Query) (Point, bool, error) {
	phrase := q.phrase()
	if phrase == "" {
		return Point{}, false, nil
	}
	if err := n.pace(ctx); err != nil {
		return Point{}, false, err
	}

	params := url.Values{"q": {phrase}, "format": {"jsonv2"}, "limit": {"5"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.baseURL+"/search?"+params.Encode(), nil)
	if err != nil {
		// Not wrapped: the error quotes the URL, and the URL carries the place.
		return Point{}, false, errors.New("build nominatim request: bad service address")
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Accept-Language", "en")

	resp, err := n.client.Do(req)
	if err != nil {
		return Point{}, false, fmt.Errorf("nominatim request: %w", requestError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return Point{}, false, fmt.Errorf("read nominatim response: %w", err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusRequestURITooLong:
		// A query the service will not take is one it will never find.
		return Point{}, false, nil
	default:
		// Refused, broken or misaddressed, which says nothing about the
		// place: a "not found" here would be remembered for good.
		return Point{}, false, fmt.Errorf("nominatim answered %d", resp.StatusCode)
	}

	var results []struct {
		Lat      string `json:"lat"`
		Lon      string `json:"lon"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal(body, &results); err != nil {
		return Point{}, false, fmt.Errorf("parse nominatim response: %w", err)
	}
	for _, r := range results {
		if q.Kind == KindAirport && r.Category != "aeroway" {
			continue
		}
		lat, latErr := strconv.ParseFloat(r.Lat, 64)
		lng, lngErr := strconv.ParseFloat(r.Lon, 64)
		if latErr != nil || lngErr != nil {
			continue
		}
		return Point{Lat: lat, Lng: lng}, true, nil
	}
	return Point{}, false, nil
}
