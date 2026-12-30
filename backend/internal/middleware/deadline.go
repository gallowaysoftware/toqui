package middleware

import (
	"log/slog"
	"net/http"
	"time"
)

// WriteDeadline gives next's response d to be written, in place of the
// server's WriteTimeout. It reaches the connection through
// http.ResponseController, so every http.ResponseWriter wrapped around it
// must have an Unwrap method; one that has none leaves the server's timeout
// standing, which is logged.
func WriteDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d)); err != nil {
			slog.ErrorContext(r.Context(), "write deadline not set, the server's WriteTimeout still applies",
				"path", r.URL.Path,
				"error", err,
			)
		}
		next.ServeHTTP(w, r)
	})
}

// ReadDeadline gives a request to next d to arrive, in place of the server's
// ReadTimeout. It needs of a wrapped http.ResponseWriter what WriteDeadline does.
func ReadDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(d)); err != nil {
			slog.ErrorContext(r.Context(), "read deadline not set, the server's ReadTimeout still applies",
				"path", r.URL.Path,
				"error", err,
			)
		}
		next.ServeHTTP(w, r)
	})
}
