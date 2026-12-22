// Package places turns the places a trip names into map positions.
package places

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

type Point struct {
	Lat float64
	Lng float64
}

// Kind says what sort of thing a query names, where a lookup service needs
// telling: a bare "LHR" is a city in Pakistan to OpenStreetMap.
type Kind int

const (
	KindPlace Kind = iota
	KindAirport
)

type Query struct {
	Text string
	Kind Kind
}

// phrase is the query as sent to a service that takes free text.
func (q Query) phrase() string {
	text := strings.Join(strings.Fields(q.Text), " ")
	if text != "" && q.Kind == KindAirport && !strings.Contains(strings.ToLower(text), "airport") {
		return text + " airport"
	}
	return text
}

// Geocoder looks places up with one outside service.
type Geocoder interface {
	// Name identifies the service in the cache of its answers.
	Name() string
	// Locate reports found=false for a place the service does not know, and
	// an error only when asking again later could give a different answer.
	Locate(ctx context.Context, q Query) (p Point, found bool, err error)
}

// Config selects the lookup service.
type Config struct {
	// Service is "google", "nominatim", "off", or empty: Google when a key is
	// set and nothing otherwise, which is what the server did before it knew
	// any other service.
	Service            string
	GoogleAPIKey       string
	NominatimURL       string
	NominatimUserAgent string
}

// NewGeocoder returns the configured service, or nil when lookups are off.
func NewGeocoder(cfg Config) (Geocoder, error) {
	service := strings.ToLower(strings.TrimSpace(cfg.Service))
	if service == "" {
		service = "off"
		if cfg.GoogleAPIKey != "" {
			service = "google"
		}
	}
	switch service {
	case "off":
		return nil, nil
	case "google":
		if cfg.GoogleAPIKey == "" {
			return nil, fmt.Errorf("GEOCODER=google needs GOOGLE_PLACES_API_KEY")
		}
		return NewGoogle(cfg.GoogleAPIKey), nil
	case "nominatim":
		// The public service refuses callers that do not say who they are.
		if strings.TrimSpace(cfg.NominatimUserAgent) == "" {
			return nil, fmt.Errorf("GEOCODER=nominatim needs NOMINATIM_USER_AGENT, a name for this deployment that the service's operators can recognise")
		}
		if base := strings.TrimSpace(cfg.NominatimURL); base != "" {
			u, err := url.Parse(base)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" {
				return nil, fmt.Errorf("NOMINATIM_URL must be an http or https address with no query")
			}
		}
		return NewNominatim(cfg.NominatimURL, cfg.NominatimUserAgent), nil
	default:
		return nil, fmt.Errorf("GEOCODER=%q is not one of google, nominatim, off", cfg.Service)
	}
}

// requestError is a failed request's error with nothing of its URL in it:
// the URL carries the place, and Google's the key, and neither may reach a
// log. Network and deadline errors say nothing of the URL and are kept;
// anything else (a redirect the client could not read, say) can quote it.
func requestError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New("failed")
}
