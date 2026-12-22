package places

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testGoogle(t *testing.T, body string) (*Google, *string) {
	t.Helper()
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("address")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	g := NewGoogle("secret-key")
	g.baseURL = srv.URL
	return g, &asked
}

func TestGoogle_Locate(t *testing.T) {
	g, asked := testGoogle(t, `{"status":"OK","results":[{"geometry":{"location":{"lat":48.8584,"lng":2.2945}}}]}`)
	p, found, err := g.Locate(context.Background(), Query{Text: "CDG", Kind: KindAirport})
	if err != nil || !found || p.Lat != 48.8584 || p.Lng != 2.2945 {
		t.Fatalf("Locate = %+v, found %v, err %v", p, found, err)
	}
	if *asked != "CDG airport" {
		t.Errorf("asked for %q, want %q", *asked, "CDG airport")
	}
}

func TestGoogle_Statuses(t *testing.T) {
	tests := []struct {
		status  string
		wantErr bool
	}{
		{"ZERO_RESULTS", false},
		{"INVALID_REQUEST", false},
		{"OVER_QUERY_LIMIT", true},
		{"REQUEST_DENIED", true},
		{"UNKNOWN_ERROR", true},
	}
	for _, tt := range tests {
		g, _ := testGoogle(t, `{"status":"`+tt.status+`","results":[]}`)
		_, found, err := g.Locate(context.Background(), Query{Text: "somewhere"})
		if found || (err != nil) != tt.wantErr {
			t.Errorf("%s: found %v, err %v, wantErr %v", tt.status, found, err, tt.wantErr)
		}
	}
}

func TestGoogle_AFailedRequestDoesNotQuoteTheKey(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	g := NewGoogle("secret-key")
	g.baseURL = srv.URL
	srv.Close()

	_, _, err := g.Locate(context.Background(), Query{Text: "somewhere"})
	if err == nil {
		t.Fatal("expected an error from a closed server")
	}
	if strings.Contains(err.Error(), "secret-key") {
		t.Errorf("error quotes the key: %v", err)
	}
}
