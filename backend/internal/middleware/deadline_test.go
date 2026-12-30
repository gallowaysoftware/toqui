package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// deadlineWriter is a connection's response writer as far as
// http.ResponseController is concerned.
type deadlineWriter struct {
	http.ResponseWriter
	deadline time.Time
}

func (w *deadlineWriter) SetWriteDeadline(t time.Time) error {
	w.deadline = t
	return nil
}

// opaqueWriter wraps a writer the way a middleware does when it forgets Unwrap.
type opaqueWriter struct{ http.ResponseWriter }

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logged
}

func TestWriteDeadline_GivesTheResponseItsOwnDeadline(t *testing.T) {
	logged := captureLog(t)
	served := false
	handler := WriteDeadline(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }), 16*time.Minute)

	conn := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	before := time.Now()
	handler.ServeHTTP(conn, httptest.NewRequest(http.MethodPost, "/toqui.v1.ChatService/SendMessage", nil))

	if got := conn.deadline.Sub(before); got < 16*time.Minute || got > 16*time.Minute+time.Second {
		t.Errorf("write deadline set %s ahead, want 16m", got)
	}
	if !served {
		t.Error("the wrapped handler was not called")
	}
	if logged.Len() != 0 {
		t.Errorf("logged %s, want nothing", logged)
	}
}

// A wrapper without Unwrap hides the connection from http.ResponseController.
// The request is still served, under the server's own timeout, and the log
// says so: a reply cut off at five minutes would otherwise have no cause.
func TestWriteDeadline_SaysSoWhenTheConnectionIsOutOfReach(t *testing.T) {
	logged := captureLog(t)
	served := false
	handler := WriteDeadline(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }), 16*time.Minute)

	conn := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	handler.ServeHTTP(opaqueWriter{conn}, httptest.NewRequest(http.MethodPost, "/toqui.v1.ChatService/SendMessage", nil))

	if !conn.deadline.IsZero() {
		t.Fatal("the deadline was set through a wrapper that has no Unwrap")
	}
	if !served {
		t.Error("the wrapped handler was not called")
	}
	if !strings.Contains(logged.String(), "write deadline not set") {
		t.Errorf("log = %q, want it to say the write deadline was not set", logged)
	}
}
