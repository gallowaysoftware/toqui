package places

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const googleGeocodeURL = "https://maps.googleapis.com/maps/api/geocode/json"

type Google struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewGoogle(apiKey string) *Google {
	return &Google{apiKey: apiKey, baseURL: googleGeocodeURL, client: &http.Client{Timeout: 5 * time.Second}}
}

func (g *Google) Name() string { return "google" }

func (g *Google) Locate(ctx context.Context, q Query) (Point, bool, error) {
	phrase := q.phrase()
	if phrase == "" {
		return Point{}, false, nil
	}
	params := url.Values{"address": {phrase}, "key": {g.apiKey}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+"?"+params.Encode(), nil)
	if err != nil {
		// Not wrapped: the error quotes the URL, and the URL carries the key.
		return Point{}, false, errors.New("build geocode request: bad service address")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return Point{}, false, fmt.Errorf("geocode request: %w", requestError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return Point{}, false, fmt.Errorf("read geocode response: %w", err)
	}

	var result struct {
		Status  string `json:"status"`
		Results []struct {
			Geometry struct {
				Location struct {
					Lat float64 `json:"lat"`
					Lng float64 `json:"lng"`
				} `json:"location"`
			} `json:"geometry"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return Point{}, false, fmt.Errorf("parse geocode response: %w", err)
	}
	switch result.Status {
	case "OK":
		if len(result.Results) == 0 {
			return Point{}, false, nil
		}
		loc := result.Results[0].Geometry.Location
		return Point{Lat: loc.Lat, Lng: loc.Lng}, true, nil
	case "ZERO_RESULTS", "INVALID_REQUEST":
		return Point{}, false, nil
	default:
		return Point{}, false, fmt.Errorf("geocode returned status %q", result.Status)
	}
}
