package emailimport

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// The worked example from Svix's manual-verification docs.
const (
	svixSecret    = "whsec_plJ3nmyCDGBKInavdOK15jsl"
	svixID        = "msg_loFOjxBNrRLzqYUf"
	svixTimestamp = "1731705121"
	svixBody      = `{"event_type":"ping","data":{"success":true}}`
	svixSignature = "v1,rAvfW3dJ/X/qxhsaXPOyyCGmRKsaKWcsNccKXlIktD0="
)

func newTestWebhook(t *testing.T, cfg ResendConfig, importer *Importer) *ResendWebhook {
	t.Helper()
	if cfg.WebhookSecret == "" {
		cfg.WebhookSecret = svixSecret
	}
	h, err := NewResendWebhook(cfg, importer)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func atTime(unix string) func() time.Time {
	s, _ := strconv.ParseInt(unix, 10, 64)
	return func() time.Time { return time.Unix(s, 0) }
}

func sign(t *testing.T, id, ts, body string) string {
	t.Helper()
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(svixSecret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func TestNewResendWebhook_RejectsBadSecret(t *testing.T) {
	for _, s := range []string{"", "plJ3nmyCDGBKInavdOK15jsl", "whsec_", "whsec_!!notbase64"} {
		if _, err := NewResendWebhook(ResendConfig{WebhookSecret: s}, nil); err == nil {
			t.Errorf("secret %q: expected an error", s)
		}
	}
}

func TestVerify_SvixWorkedExample(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	h.now = atTime(svixTimestamp)
	if err := h.verify(svixID, svixTimestamp, svixSignature, []byte(svixBody)); err != nil {
		t.Fatalf("Svix's own example failed: %v", err)
	}
	// A rotated-out signature alongside the valid one still verifies.
	if err := h.verify(svixID, svixTimestamp, "v1,AAAA "+svixSignature, []byte(svixBody)); err != nil {
		t.Errorf("multi-signature header failed: %v", err)
	}
}

func TestVerify_Rejects(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	h.now = atTime(svixTimestamp)
	cases := map[string]struct{ id, ts, sig, body string }{
		"tampered body":   {svixID, svixTimestamp, svixSignature, svixBody + " "},
		"other id":        {"msg_other", svixTimestamp, svixSignature, svixBody},
		"missing headers": {"", "", "", svixBody},
		"bad timestamp":   {svixID, "soon", svixSignature, svixBody},
		"wrong version":   {svixID, svixTimestamp, strings.Replace(svixSignature, "v1,", "v2,", 1), svixBody},
	}
	for name, c := range cases {
		if err := h.verify(c.id, c.ts, c.sig, []byte(c.body)); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}

	h.now = func() time.Time { return atTime(svixTimestamp)().Add(webhookTolerance + time.Second) }
	if err := h.verify(svixID, svixTimestamp, svixSignature, []byte(svixBody)); err == nil {
		t.Error("stale timestamp: expected rejection")
	}
}

func postEvent(t *testing.T, h *ResendWebhook, id, body string) int {
	t.Helper()
	ts := strconv.FormatInt(h.now().Unix(), 10)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/resend/inbound", strings.NewReader(body))
	req.Header.Set("svix-id", id)
	req.Header.Set("svix-timestamp", ts)
	req.Header.Set("svix-signature", sign(t, id, ts, body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

const receivedEvent = `{"type":"email.received","created_at":"2026-12-21T18:00:00.000Z","data":{"email_id":"4ef9a417-02e9-4d39-ad75-9611e0fcc33c","from":"kyle@example.com","to":["toqui@in.example.com"],"subject":"Fwd: Your booking"}}`

func TestServeHTTP_AcceptsOnceAndQueues(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	if code := postEvent(t, h, "msg_1", receivedEvent); code != http.StatusAccepted {
		t.Fatalf("first delivery: status %d, want 202", code)
	}
	if code := postEvent(t, h, "msg_1", receivedEvent); code != http.StatusNoContent {
		t.Errorf("redelivery: status %d, want 204", code)
	}
	if n := len(h.queue); n != 1 {
		t.Fatalf("queued %d jobs, want 1", n)
	}
	if job := <-h.queue; job.emailID != "4ef9a417-02e9-4d39-ad75-9611e0fcc33c" {
		t.Errorf("queued email id %q", job.emailID)
	}
}

func TestServeHTTP_RejectsAndIgnores(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)

	req := httptest.NewRequest(http.MethodPost, "/webhooks/resend/inbound", strings.NewReader(receivedEvent))
	req.Header.Set("svix-id", "msg_x")
	req.Header.Set("svix-timestamp", strconv.FormatInt(h.now().Unix(), 10))
	req.Header.Set("svix-signature", "v1,AAAA")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("bad signature: status %d, want 401", rec.Code)
	}

	if code := postEvent(t, h, "msg_2", `{"type":"email.sent","data":{"email_id":"x"}}`); code != http.StatusNoContent {
		t.Errorf("other event type: status %d, want 204", code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/webhooks/resend/inbound", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d, want 405", rec.Code)
	}
	if len(h.queue) != 0 {
		t.Errorf("queued %d jobs, want 0", len(h.queue))
	}
}

func TestServeHTTP_QueueFullAsksForRetry(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	h.queue = make(chan resendJob) // no buffer, no worker
	if code := postEvent(t, h, "msg_3", receivedEvent); code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", code)
	}
	h.queue = make(chan resendJob, 1)
	if code := postEvent(t, h, "msg_3", receivedEvent); code != http.StatusAccepted {
		t.Errorf("retry after a full queue: status %d, want 202", code)
	}
}

// fakeResend serves GET /emails/receiving/{id} and the raw download from
// one TLS server, so download's https rule holds.
type fakeResend struct {
	auth       resendAuthentication
	apiStatus  int
	raw        string
	gotBearer  string
	rawFetches int
}

func (f *fakeResend) start(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/emails/receiving/"):
			f.gotBearer = r.Header.Get("Authorization")
			if f.apiStatus != 0 {
				w.WriteHeader(f.apiStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object":         "email",
				"authentication": f.auth,
				"raw":            map[string]string{"download_url": srv.URL + "/raw", "expires_at": "2026-12-21T19:00:00Z"},
			})
		case r.URL.Path == "/raw":
			f.rawFetches++
			_, _ = w.Write([]byte(f.raw))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newHandleWebhook(t *testing.T, f *fakeResend, cfg ResendConfig, ing *fakeIngester) *ResendWebhook {
	t.Helper()
	srv := f.start(t)
	cfg.APIKey = "re_test"
	cfg.APIBaseURL = srv.URL
	users := &fakeUserLookup{user: dbgen.User{ID: uuid.New(), Email: "traveler@example.com"}}
	h := newTestWebhook(t, cfg, NewImporter(users, ing))
	h.client = srv.Client()
	return h
}

var passing = resendAuthentication{SPF: "pass", DKIM: "pass", DMARC: "pass"}

func TestHandle_ImportsAuthenticatedEmail(t *testing.T) {
	f := &fakeResend{auth: passing, raw: sampleEmail}
	ing := &fakeIngester{}
	h := newHandleWebhook(t, f, ResendConfig{}, ing)

	if got := h.handle(context.Background(), "email-1"); got != Imported {
		t.Fatalf("outcome %v, want Imported", got)
	}
	if f.gotBearer != "Bearer re_test" {
		t.Errorf("Authorization = %q", f.gotBearer)
	}
	if ing.callCount != 1 || ing.gotRawEmail != sampleEmail {
		t.Errorf("ingester got %d calls, raw %q", ing.callCount, ing.gotRawEmail)
	}
}

func TestHandle_SenderAuthentication(t *testing.T) {
	cases := []struct {
		name        string
		auth        resendAuthentication
		requireDMAR bool
		want        Outcome
	}{
		{"dmarc fail", resendAuthentication{SPF: "pass", DKIM: "pass", DMARC: "fail"}, false, Rejected},
		{"spf fail, no dkim", resendAuthentication{SPF: "fail", DKIM: "unknown", DMARC: "unknown"}, false, Rejected},
		{"spf fail, dkim pass", resendAuthentication{SPF: "fail", DKIM: "pass", DMARC: "unknown"}, false, Imported},
		{"no policy published", resendAuthentication{SPF: "unknown", DKIM: "unknown", DMARC: "unknown"}, false, Imported},
		{"no policy, pass required", resendAuthentication{SPF: "unknown", DKIM: "unknown", DMARC: "unknown"}, true, Rejected},
		{"dmarc pass, pass required", passing, true, Imported},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeResend{auth: c.auth, raw: sampleEmail}
			ing := &fakeIngester{}
			h := newHandleWebhook(t, f, ResendConfig{RequireDMARCPass: c.requireDMAR}, ing)
			if got := h.handle(context.Background(), "email-1"); got != c.want {
				t.Errorf("outcome %v, want %v", got, c.want)
			}
			if c.want == Rejected && (ing.callCount != 0 || f.rawFetches != 0) {
				t.Errorf("rejected email was still fetched (%d) or ingested (%d)", f.rawFetches, ing.callCount)
			}
		})
	}
}

func TestHandle_FailureOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		f      *fakeResend
		ingErr error
		want   Outcome
	}{
		{"unknown email id", &fakeResend{apiStatus: http.StatusNotFound}, nil, Rejected},
		{"resend outage", &fakeResend{apiStatus: http.StatusBadGateway}, nil, Retry},
		{"sending-only key", &fakeResend{apiStatus: http.StatusUnauthorized}, nil, Rejected},
		{"oversized raw", &fakeResend{auth: passing, raw: strings.Repeat("x", maxRawMessageBytes+1)}, nil, Rejected},
		{"empty raw", &fakeResend{auth: passing, raw: ""}, nil, Rejected},
		{"AI outage", &fakeResend{auth: passing, raw: sampleEmail}, connect.NewError(connect.CodeUnavailable, errors.New("down")), Retry},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHandleWebhook(t, c.f, ResendConfig{}, &fakeIngester{err: c.ingErr})
			if got := h.handle(context.Background(), "email-1"); got != c.want {
				t.Errorf("outcome %v, want %v", got, c.want)
			}
		})
	}
}

func TestDownload_RefusesNonHTTPS(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	if _, err := h.download(context.Background(), "http://example.com/raw"); !errors.Is(err, errPermanent) {
		t.Errorf("http URL: err %v, want errPermanent", err)
	}
}

func TestProcess_RetriesThenGivesUp(t *testing.T) {
	f := &fakeResend{apiStatus: http.StatusBadGateway}
	h := newHandleWebhook(t, f, ResendConfig{}, &fakeIngester{})
	h.retryDelay = func(int) time.Duration { return 0 }

	job := resendJob{emailID: "email-1"}
	for i := 1; i < maxIngestAttempts; i++ {
		h.process(context.Background(), job)
		select {
		case job = <-h.queue:
		case <-time.After(2 * time.Second):
			t.Fatalf("attempt %d: no retry was queued", i)
		}
		if job.attempt != i {
			t.Fatalf("retry carries attempt %d, want %d", job.attempt, i)
		}
	}
	h.process(context.Background(), job)
	select {
	case <-h.queue:
		t.Error("queued a retry past maxIngestAttempts")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestDownload_KeepsSignedURLOutOfErrors(t *testing.T) {
	h := newTestWebhook(t, ResendConfig{}, nil)
	_, err := h.download(context.Background(), "https://127.0.0.1:1/raw?Signature=s3cr3t")
	if err == nil || strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "127.0.0.1:1/raw") {
		t.Errorf("err = %v; want a failure that does not name the URL", err)
	}
}

func TestHTTPSOnlyRedirects(t *testing.T) {
	plain, _ := http.NewRequest(http.MethodGet, "http://169.254.169.254/", nil)
	if httpsOnlyRedirects(plain, nil) == nil {
		t.Error("followed a redirect to plain http")
	}
	secure, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if err := httpsOnlyRedirects(secure, nil); err != nil {
		t.Errorf("refused an https redirect: %v", err)
	}
}

func TestProcess_RejectionReleasesSvixID(t *testing.T) {
	f := &fakeResend{auth: resendAuthentication{DMARC: "fail"}, raw: sampleEmail}
	h := newHandleWebhook(t, f, ResendConfig{}, &fakeIngester{})
	if !h.claim("msg_r") {
		t.Fatal("fresh id not claimed")
	}
	h.process(context.Background(), resendJob{svixID: "msg_r", emailID: "email-1"})
	if !h.claim("msg_r") {
		t.Error("a rejected event's id is still held, so a dashboard replay would be ignored")
	}
}
