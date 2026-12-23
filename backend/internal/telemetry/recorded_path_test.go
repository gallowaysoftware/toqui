package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestRecordedPath_LeavesOutAShareLinksToken(t *testing.T) {
	for path, want := range map[string]string{
		"/shared/9OeSAcFqarTMHvPMtlEZNI": "/shared/:token",
		"/shared/a/b":                    "/shared/:token",
		"/shared/":                       "/shared/:token",
		// The mux answers these with a redirect to the link itself.
		"//shared/9OeSAcFqarTMHvPMtlEZNI":     "/shared/:token",
		"/./shared/9OeSAcFqarTMHvPMtlEZNI":    "/shared/:token",
		"/x/../shared/9OeSAcFqarTMHvPMtlEZNI": "/shared/:token",
		"/shared//9OeSAcFqarTMHvPMtlEZNI":     "/shared/:token",
		"/api/trips/share":                    "/api/trips/share",
		"/toqui.v1.TripService/ListTrips":     "/toqui.v1.TripService/ListTrips",
		"/sharedness":                         "/sharedness",
	} {
		if got := RecordedPath(path); got != want {
			t.Errorf("RecordedPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestTraced_LeavesOutShareLinks(t *testing.T) {
	for target, want := range map[string]bool{
		"/shared/9OeSAcFqarTMHvPMtlEZNI":  false,
		"//shared/9OeSAcFqarTMHvPMtlEZNI": false,
		"/api/trips/share":                true,
		"/toqui.v1.TripService/ListTrips": true,
	} {
		r := &http.Request{URL: &url.URL{Path: target}}
		if got := Traced(r); got != want {
			t.Errorf("Traced(%q) = %v, want %v", target, got, want)
		}
	}
}

func TestMiddleware_LabelsNoMetricWithAShareLinksToken(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	meter := provider.Meter(meterName)
	duration, _ := meter.Float64Histogram("http.server.request.duration")
	count, _ := meter.Int64Counter("http.server.request.count")
	handler := Middleware(&Metrics{RequestDuration: duration, RequestCount: count},
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	for _, token := range []string{"firstSecretToken", "secondSecretToken"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/shared/"+token, nil))
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	seen := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.count" {
				continue
			}
			points := m.Data.(metricdata.Sum[int64]).DataPoints
			// Two links, one series: a series a link would also grow without bound.
			if len(points) != 1 || points[0].Value != 2 {
				t.Fatalf("data points = %+v, want one counting both requests", points)
			}
			if route, _ := attrValue(points[0].Attributes, "http.route"); route != "/shared/:token" {
				t.Errorf("http.route = %q, want /shared/:token", route)
			}
			seen = true
		}
	}
	if !seen {
		t.Error("no request count was recorded")
	}
}
