package places

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testNominatim(t *testing.T, handler http.HandlerFunc) *Nominatim {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	n := NewNominatim(srv.URL+"/", "Toqui at example.test")
	n.interval = 0
	return n
}

func TestNominatim_AsksTheWayTheServiceRequires(t *testing.T) {
	var got *http.Request
	n := testNominatim(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = w.Write([]byte(`[{"lat":"34.9671","lon":"135.7727","category":"amenity"}]`))
	})

	p, found, err := n.Locate(context.Background(), Query{Text: "Fushimi Inari Shrine, Kyoto"})
	if err != nil || !found {
		t.Fatalf("Locate = found %v, err %v", found, err)
	}
	if p.Lat != 34.9671 || p.Lng != 135.7727 {
		t.Errorf("point = %+v, want lat 34.9671 lng 135.7727", p)
	}
	if got.URL.Path != "/search" {
		t.Errorf("path = %q, want /search", got.URL.Path)
	}
	q := got.URL.Query()
	if q.Get("q") != "Fushimi Inari Shrine, Kyoto" || q.Get("format") != "jsonv2" {
		t.Errorf("query = %q", got.URL.RawQuery)
	}
	if ua := got.Header.Get("User-Agent"); ua != "Toqui at example.test" {
		t.Errorf("User-Agent = %q, want the configured one", ua)
	}
}

func TestNominatim_AnAirportIsNotACity(t *testing.T) {
	var asked string
	n := testNominatim(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("q")
		_, _ = w.Write([]byte(`[
			{"lat":"31.5656","lon":"74.3141","category":"place"},
			{"lat":"51.4677","lon":"-0.4587","category":"aeroway"}]`))
	})

	p, found, err := n.Locate(context.Background(), Query{Text: "LHR", Kind: KindAirport})
	if err != nil || !found {
		t.Fatalf("Locate = found %v, err %v", found, err)
	}
	if asked != "LHR airport" {
		t.Errorf("asked for %q, want %q", asked, "LHR airport")
	}
	if p.Lat != 51.4677 {
		t.Errorf("took %+v, want the aerodrome", p)
	}

	onlyCity := testNominatim(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"lat":"31.5656","lon":"74.3141","category":"place"}]`))
	})
	if _, found, err := onlyCity.Locate(context.Background(), Query{Text: "LHR", Kind: KindAirport}); found || err != nil {
		t.Errorf("a city answered an airport query: found %v, err %v", found, err)
	}
}

func TestNominatim_AnswersThatAreNotPlaces(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"nothing known", http.StatusOK, `[]`, false},
		{"unreadable coordinates", http.StatusOK, `[{"lat":"north","lon":"1","category":"place"}]`, false},
		{"a query it will not take", http.StatusBadRequest, `{"error":"bad"}`, false},
		{"a query too long for it", http.StatusRequestURITooLong, ``, false},
		{"rate limited", http.StatusTooManyRequests, ``, true},
		{"blocked", http.StatusForbidden, ``, true},
		{"broken", http.StatusBadGateway, ``, true},
		// A wrong NOMINATIM_URL or a proxy in front: not an answer about the place.
		{"no such path", http.StatusNotFound, ``, true},
		{"not let in", http.StatusUnauthorized, ``, true},
		{"not json", http.StatusOK, `<html>`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := testNominatim(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, found, err := n.Locate(context.Background(), Query{Text: "somewhere"})
			if found {
				t.Error("found a place in an answer that has none")
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestNominatim_AnEmptyQueryAsksNothing(t *testing.T) {
	n := testNominatim(t, func(http.ResponseWriter, *http.Request) {
		t.Error("asked the service about nothing")
	})
	if _, found, err := n.Locate(context.Background(), Query{Text: "  "}); found || err != nil {
		t.Errorf("found %v, err %v", found, err)
	}
}

func TestNominatim_KeepsItsRequestsApart(t *testing.T) {
	var times []time.Time
	n := testNominatim(t, func(w http.ResponseWriter, _ *http.Request) {
		times = append(times, time.Now())
		_, _ = w.Write([]byte(`[]`))
	})
	n.interval = 80 * time.Millisecond

	for range 3 {
		if _, _, err := n.Locate(context.Background(), Query{Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i < len(times); i++ {
		// A little under the interval: the server stamps arrival, not send.
		if gap := times[i].Sub(times[i-1]); gap < 70*time.Millisecond {
			t.Errorf("requests %d and %d were %v apart, want at least 80ms", i-1, i, gap)
		}
	}
}

func TestNominatim_StopsWaitingWhenCancelled(t *testing.T) {
	n := testNominatim(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	n.interval = time.Hour
	if _, _, err := n.Locate(context.Background(), Query{Text: "first"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := n.Locate(ctx, Query{Text: "second"}); err == nil {
		t.Error("waited out an hour's pause instead of stopping")
	}
}

func TestNewNominatim_DefaultsToThePublicService(t *testing.T) {
	if got := NewNominatim("  ", "ua").baseURL; got != DefaultNominatimURL {
		t.Errorf("baseURL = %q, want %q", got, DefaultNominatimURL)
	}
	if got := NewNominatim("http://geo.internal:8080/", "ua").baseURL; got != "http://geo.internal:8080" {
		t.Errorf("baseURL = %q", got)
	}
}

func TestNominatim_AFailedRequestDoesNotQuoteThePlace(t *testing.T) {
	down := testNominatim(t, func(http.ResponseWriter, *http.Request) {})
	down.baseURL = "http://127.0.0.1:1"
	slow := testNominatim(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	slow.client.Timeout = 20 * time.Millisecond

	for name, n := range map[string]*Nominatim{"refused": down, "timed out": slow} {
		_, _, err := n.Locate(context.Background(), Query{Text: "Hotel Lutetia, 45 Boulevard Raspail"})
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		for _, leaked := range []string{"Lutetia", "Raspail", "search?"} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("%s: the error carries the query: %v", name, err)
			}
		}
	}
}

func TestRequestError_KeepsOnlyWhatCannotQuoteTheURL(t *testing.T) {
	redirect := testNominatim(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://bad host/"+r.URL.RawQuery)
		w.WriteHeader(http.StatusFound)
	})
	_, _, err := redirect.Locate(context.Background(), Query{Text: "Hotel Lutetia"})
	if err == nil || strings.Contains(err.Error(), "Lutetia") {
		t.Errorf("an unreadable redirect gave %v, want an error without the query", err)
	}
	if got := requestError(context.DeadlineExceeded); !errors.Is(got, context.DeadlineExceeded) {
		t.Errorf("a deadline became %v; the worker needs to see it for what it is", got)
	}
}
