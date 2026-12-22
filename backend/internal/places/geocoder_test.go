package places

import (
	"strings"
	"testing"
)

func TestNewGeocoder(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		want    string // service name, "" for off
		wantErr string
	}{
		{name: "nothing set is off", cfg: Config{}},
		{name: "a Google key alone keeps Google", cfg: Config{GoogleAPIKey: "k"}, want: "google"},
		{name: "off wins over a Google key", cfg: Config{Service: "off", GoogleAPIKey: "k"}},
		{name: "google without a key", cfg: Config{Service: "google"}, wantErr: "GOOGLE_PLACES_API_KEY"},
		{name: "nominatim", cfg: Config{Service: " Nominatim ", NominatimUserAgent: "Toqui at example.test"}, want: "nominatim"},
		{name: "nominatim without a name for itself", cfg: Config{Service: "nominatim", NominatimUserAgent: "  "}, wantErr: "NOMINATIM_USER_AGENT"},
		{name: "nominatim at an address of its own", cfg: Config{Service: "nominatim", NominatimUserAgent: "x", NominatimURL: "http://nominatim.internal:8080"}, want: "nominatim"},
		{name: "nominatim at an address with no host", cfg: Config{Service: "nominatim", NominatimUserAgent: "x", NominatimURL: "http://"}, wantErr: "NOMINATIM_URL"},
		{name: "nominatim at an address with a query", cfg: Config{Service: "nominatim", NominatimUserAgent: "x", NominatimURL: "https://nominatim.internal/?x=1"}, wantErr: "NOMINATIM_URL"},
		{name: "nominatim at an address with no scheme", cfg: Config{Service: "nominatim", NominatimUserAgent: "x", NominatimURL: "nominatim.internal:8080"}, wantErr: "NOMINATIM_URL"},
		{name: "a service nobody knows", cfg: Config{Service: "mapbox"}, wantErr: "mapbox"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := NewGeocoder(tt.cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := ""
			if g != nil {
				got = g.Name()
			}
			if got != tt.want {
				t.Errorf("service = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestQueryPhrase(t *testing.T) {
	tests := []struct {
		q    Query
		want string
	}{
		{Query{Text: "  Fushimi   Inari Shrine, Kyoto "}, "Fushimi Inari Shrine, Kyoto"},
		{Query{Text: "LHR", Kind: KindAirport}, "LHR airport"},
		{Query{Text: "Narita International Airport", Kind: KindAirport}, "Narita International Airport"},
		{Query{Text: "   ", Kind: KindAirport}, ""},
	}
	for _, tt := range tests {
		if got := tt.q.phrase(); got != tt.want {
			t.Errorf("phrase(%+v) = %q, want %q", tt.q, got, tt.want)
		}
	}
}
