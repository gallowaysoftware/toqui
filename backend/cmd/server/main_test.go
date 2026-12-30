package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/net/http2"

	"github.com/gallowaysoftware/toqui/backend/internal/chat"
	"github.com/gallowaysoftware/toqui/backend/internal/ratelimit"
	"github.com/gallowaysoftware/toqui/backend/internal/telemetry"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/gen/toqui/v1/toquiv1connect"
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

// slowChat answers after wait, later than the test server's WriteTimeout, or
// as soon as the request has been given up on.
type slowChat struct {
	toquiv1connect.UnimplementedChatServiceHandler
	wait time.Duration
}

func (s slowChat) pause(ctx context.Context) {
	select {
	case <-time.After(s.wait):
	case <-ctx.Done():
	}
}

func (s slowChat) SendMessage(ctx context.Context, _ *connect.Request[toquiv1.SendMessageRequest], stream *connect.ServerStream[toquiv1.SendMessageResponse]) error {
	s.pause(ctx)
	return stream.Send(&toquiv1.SendMessageResponse{
		Event: &toquiv1.SendMessageResponse_TextDelta{TextDelta: &toquiv1.TextDelta{Text: "late"}},
	})
}

func (s slowChat) GetChatHistory(ctx context.Context, _ *connect.Request[toquiv1.GetChatHistoryRequest]) (*connect.Response[toquiv1.GetChatHistoryResponse], error) {
	s.pause(ctx)
	return connect.NewResponse(&toquiv1.GetChatHistoryResponse{}), nil
}

// inFlight counts the requests still inside next, middleware included. Closing
// an h2c server does not wait for them, and one that outlives its test logs
// into whatever the next test has made the default logger.
func inFlight(next http.Handler) (http.Handler, *sync.WaitGroup) {
	var running sync.WaitGroup
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		running.Add(1)
		defer running.Done()
		next.ServeHTTP(w, r)
	}), &running
}

// A chat reply is written for as long as its turn lasts. It must outlive the
// server's WriteTimeout through every middleware the server has, on both
// protocols it speaks, while every other route keeps that timeout.
func TestChatStream_OutlivesTheServersWriteTimeout(t *testing.T) {
	const writeTimeout = 200 * time.Millisecond

	h2cClient := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	clients := map[string]*http.Client{"HTTP/1.1": {}, "h2c": h2cClient}

	for _, traced := range []bool{false, true} {
		for protocol, httpClient := range clients {
			t.Run(fmt.Sprintf("%s traced=%t", protocol, traced), func(t *testing.T) {
				t.Parallel()
				metrics, err := telemetry.NewMetrics()
				if err != nil {
					t.Fatal(err)
				}
				limiter := ratelimit.NewIPRateLimiter(120, 20)
				t.Cleanup(limiter.Stop)

				mux := http.NewServeMux()
				handleChat(mux, slowChat{wait: 3 * writeTimeout})
				handler, running := inFlight(withMiddleware(mux, nil, limiter, metrics, traced))
				srv := httptest.NewUnstartedServer(nil)
				srv.Config = newServer("", handler)
				srv.Config.WriteTimeout = writeTimeout
				srv.Start()
				t.Cleanup(srv.Close)
				t.Cleanup(running.Wait)
				chatClient := toquiv1connect.NewChatServiceClient(httpClient, srv.URL)

				stream, err := chatClient.SendMessage(t.Context(), connect.NewRequest(&toquiv1.SendMessageRequest{Content: "hello"}))
				if err != nil {
					t.Fatalf("SendMessage: %v", err)
				}
				if !stream.Receive() || stream.Msg().GetTextDelta().GetText() != "late" {
					t.Errorf("the chat stream was cut off at the server's WriteTimeout: %v", stream.Err())
				}
				_ = stream.Close()

				if _, err := chatClient.GetChatHistory(t.Context(), connect.NewRequest(&toquiv1.GetChatHistoryRequest{})); err == nil {
					t.Error("another route answered after the server's WriteTimeout, want it to keep that timeout")
				}
			})
		}
	}
}

// A turn that ends at its ceiling is closed with a note, written after it: the
// stream has to be writable for longer than the turn. Every other route keeps
// the server's own, shorter limit.
func TestChatWriteTimeout_OutlastsTheTurnAndTheServersOwn(t *testing.T) {
	if chatWriteTimeout <= chat.TurnCeiling {
		t.Errorf("chatWriteTimeout = %s, want more than the turn ceiling %s", chatWriteTimeout, chat.TurnCeiling)
	}
	if server := newServer("", nil).WriteTimeout; server <= 0 || server >= chatWriteTimeout {
		t.Errorf("the server's WriteTimeout = %s, want one, and shorter than the chat stream's %s", server, chatWriteTimeout)
	}
}

type readsBookings struct {
	toquiv1connect.UnimplementedBookingServiceHandler
}

func (readsBookings) IngestBooking(context.Context, *connect.Request[toquiv1.IngestBookingRequest]) (*connect.Response[toquiv1.IngestBookingResponse], error) {
	return connect.NewResponse(&toquiv1.IngestBookingResponse{}), nil
}

func (readsBookings) DeleteBooking(context.Context, *connect.Request[toquiv1.DeleteBookingRequest]) (*connect.Response[toquiv1.DeleteBookingResponse], error) {
	return connect.NewResponse(&toquiv1.DeleteBookingResponse{}), nil
}

// slowBody sends its text, but not before wait is over.
type slowBody struct {
	io.Reader
	wait time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	time.Sleep(b.wait)
	b.wait = 0
	return b.Reader.Read(p)
}

// Pictures may take longer to arrive than the server's ReadTimeout, through
// every middleware. Every other request keeps to it.
func TestIngestBooking_OutlivesTheServersReadTimeout(t *testing.T) {
	const readTimeout = 200 * time.Millisecond
	limiter := ratelimit.NewIPRateLimiter(120, 20)
	t.Cleanup(limiter.Stop)
	mux := http.NewServeMux()
	handleBookings(mux, readsBookings{})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = newServer("", withMiddleware(mux, nil, limiter, nil, true))
	srv.Config.ReadTimeout = readTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	for procedure, want := range map[string]bool{
		toquiv1connect.BookingServiceIngestBookingProcedure: true,
		toquiv1connect.BookingServiceDeleteBookingProcedure: false,
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+procedure, &slowBody{strings.NewReader("{}"), 3 * readTimeout})
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		ok := err == nil && resp.StatusCode == http.StatusOK
		if err == nil {
			_ = resp.Body.Close()
		}
		if ok != want {
			t.Errorf("%s: answered %t, want %t (%v)", procedure, ok, want, err)
		}
	}
}
