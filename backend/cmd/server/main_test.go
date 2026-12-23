package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The token in a share link is the link's whole secret and lasts until the
// owner stops sharing; whoever reads the request log must not find it there.
func TestRequestLogging_LeavesOutAShareLinksToken(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	handler := requestLoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/shared/9OeSAcFqarTMHvPMtlEZNI", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/guides", nil))

	out := logged.String()
	if strings.Contains(out, "9OeSAcFqarTMHvPMtlEZNI") {
		t.Errorf("the request log holds the share token:\n%s", out)
	}
	for _, want := range []string{`"path":"/shared/:token"`, `"path":"/api/guides"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the request log lacks %s:\n%s", want, out)
		}
	}
}

func TestRecovery_LeavesOutAShareLinksToken(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	handler := recoveryMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shared/9OeSAcFqarTMHvPMtlEZNI", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	out := logged.String()
	if strings.Contains(out, "9OeSAcFqarTMHvPMtlEZNI") || !strings.Contains(out, `"path":"/shared/:token"`) {
		t.Errorf("the panic log should name /shared/:token and no token:\n%s", out)
	}
}
