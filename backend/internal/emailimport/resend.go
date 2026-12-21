package emailimport

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ResendConfig configures the Resend inbound-email webhook.
type ResendConfig struct {
	// APIKey reads received emails (GET /emails/receiving/{id}).
	APIKey string
	// WebhookSecret is the webhook's whsec_… signing secret.
	WebhookSecret string
	// RequireDMARCPass imports only mail whose DMARC verdict is "pass", the
	// one verdict that ties the From header to the sending domain. Off, only
	// an outright failure is rejected, so a forged From on a domain that
	// publishes no DMARC record gets through.
	RequireDMARCPass bool
	// APIBaseURL defaults to https://api.resend.com.
	APIBaseURL string
}

const (
	resendDefaultAPIBaseURL = "https://api.resend.com"

	// Resend publishes no tolerance; five minutes is the Svix libraries'
	// default replay window.
	webhookTolerance = 5 * time.Minute

	// The event carries metadata only, so a few KB is normal.
	maxWebhookBodyBytes = 64 << 10

	// The retrieve response embeds the HTML body.
	maxResendAPIResponseBytes = 8 << 20

	resendQueueSize = 64

	// Resend retries a failed delivery for about a day and keeps its
	// svix-id, so an accepted id is remembered that long.
	seenTTL = 24 * time.Hour
)

var errMessageTooLarge = errors.New("raw message exceeds size cap")

// errPermanent marks a fetch failure that retrying won't fix.
var errPermanent = errors.New("permanent")

// ResendWebhook receives Resend's email.received events. It verifies the
// signature, acknowledges at once, and imports the message on a background
// worker: the AI parse can take longer than a webhook delivery may wait.
type ResendWebhook struct {
	cfg        ResendConfig
	key        []byte
	importer   *Importer
	client     *http.Client
	now        func() time.Time
	retryDelay func(attempt int) time.Duration
	queue      chan resendJob

	mu   sync.Mutex
	seen map[string]time.Time // svix-id → when it was accepted
}

type resendJob struct {
	svixID  string
	emailID string
	attempt int
}

// NewResendWebhook builds the webhook. Start must run for accepted events
// to be imported.
func NewResendWebhook(cfg ResendConfig, importer *Importer) (*ResendWebhook, error) {
	secret, ok := strings.CutPrefix(cfg.WebhookSecret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(secret)
	if !ok || err != nil || len(key) == 0 {
		return nil, errors.New("RESEND_WEBHOOK_SECRET must be the webhook's whsec_… signing secret")
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = resendDefaultAPIBaseURL
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	return &ResendWebhook{
		cfg:        cfg,
		key:        key,
		importer:   importer,
		client:     &http.Client{Timeout: 30 * time.Second, CheckRedirect: httpsOnlyRedirects},
		now:        time.Now,
		retryDelay: func(attempt int) time.Duration { return time.Duration(attempt*attempt) * time.Minute },
		queue:      make(chan resendJob, resendQueueSize),
		seen:       map[string]time.Time{},
	}, nil
}

func (h *ResendWebhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}

	id := r.Header.Get("svix-id")
	if err := h.verify(id, r.Header.Get("svix-timestamp"), r.Header.Get("svix-signature"), body); err != nil {
		slog.Warn("resend webhook: rejected unsigned or mis-signed request", "error", err)
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	var event struct {
		Type string `json:"type"`
		Data struct {
			EmailID string `json:"email_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if event.Type != "email.received" || event.Data.EmailID == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if !h.claim(id) {
		w.WriteHeader(http.StatusNoContent) // a redelivery of an accepted event
		return
	}
	select {
	case h.queue <- resendJob{svixID: id, emailID: event.Data.EmailID}:
		slog.Info("resend webhook: accepted received email", "email_id", event.Data.EmailID)
		w.WriteHeader(http.StatusAccepted)
	default:
		h.unclaim(id)
		slog.Warn("resend webhook: import queue full, asking Resend to retry")
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}
}

// verify checks a Svix signature: HMAC-SHA256 over "id.timestamp.body",
// base64-encoded, matched against any "v1,<sig>" entry in the header.
func (h *ResendWebhook) verify(id, timestamp, signatures string, body []byte) error {
	if id == "" || timestamp == "" || signatures == "" {
		return errors.New("missing svix headers")
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("bad svix-timestamp")
	}
	if age := h.now().Sub(time.Unix(ts, 0)); age > webhookTolerance || age < -webhookTolerance {
		return errors.New("svix-timestamp outside tolerance")
	}

	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)

	for _, entry := range strings.Fields(signatures) {
		version, sig, ok := strings.Cut(entry, ",")
		if !ok || version != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errors.New("no matching signature")
}

// claim records an svix-id and reports whether it was new.
func (h *ResendWebhook) claim(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if at, ok := h.seen[id]; ok && now.Sub(at) < seenTTL {
		return false
	}
	for k, at := range h.seen {
		if now.Sub(at) >= seenTTL {
			delete(h.seen, k)
		}
	}
	h.seen[id] = now
	return true
}

func (h *ResendWebhook) unclaim(id string) {
	h.mu.Lock()
	delete(h.seen, id)
	h.mu.Unlock()
}

// Start imports accepted emails one at a time until ctx is cancelled. Jobs
// still queued at shutdown are lost; Resend's dashboard can replay them.
func (h *ResendWebhook) Start(ctx context.Context) {
	slog.Info("resend inbound webhook worker starting", "require_dmarc_pass", h.cfg.RequireDMARCPass)
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-h.queue:
			h.process(ctx, job)
		}
	}
}

// process handles one job. A job that ends without an import releases its
// svix-id, so replaying the event from Resend's dashboard is not taken for
// a duplicate.
func (h *ResendWebhook) process(ctx context.Context, job resendJob) {
	switch h.handle(ctx, job.emailID) {
	case Imported:
		return
	case Rejected:
		h.unclaim(job.svixID)
		return
	}
	job.attempt++
	if job.attempt >= maxIngestAttempts {
		slog.Error("resend webhook: email failed repeatedly, giving up", "email_id", job.emailID, "attempts", job.attempt)
		h.unclaim(job.svixID)
		return
	}
	time.AfterFunc(h.retryDelay(job.attempt), func() {
		select {
		case h.queue <- job:
		default:
			slog.Error("resend webhook: queue full, dropping retry", "email_id", job.emailID)
			h.unclaim(job.svixID)
		}
	})
}

type resendAuthentication struct {
	SPF   string `json:"spf"`
	DKIM  string `json:"dkim"`
	DMARC string `json:"dmarc"`
}

type receivedEmail struct {
	Authentication resendAuthentication `json:"authentication"`
	Raw            struct {
		DownloadURL string `json:"download_url"`
	} `json:"raw"`
}

// handle fetches one received email, checks its sender authentication, and
// imports it.
func (h *ResendWebhook) handle(ctx context.Context, emailID string) Outcome {
	msg, err := h.fetchReceived(ctx, emailID)
	if errors.Is(err, errPermanent) {
		slog.Error("resend webhook: cannot fetch email", "email_id", emailID, "error", err)
		return Rejected
	}
	if err != nil {
		slog.Error("resend webhook: fetch email failed, will retry", "email_id", emailID, "error", err)
		return Retry
	}

	if reason := authFailure(msg.Authentication, h.cfg.RequireDMARCPass); reason != "" {
		slog.Warn("resend webhook: sender failed authentication, skipping", "email_id", emailID, "reason", reason)
		return Rejected
	}

	raw, err := h.download(ctx, msg.Raw.DownloadURL)
	switch {
	case errors.Is(err, errMessageTooLarge), errors.Is(err, errPermanent):
		slog.Warn("resend webhook: raw email unusable, skipping", "email_id", emailID, "error", err)
		return Rejected
	case err != nil:
		slog.Error("resend webhook: raw email download failed, will retry", "email_id", emailID, "error", err)
		return Retry
	}
	return h.importer.Import(ctx, raw)
}

// authFailure returns why a message's sender authentication disqualifies
// it, or "" when it may be imported. The From address picks the account the
// booking lands in. SPF and DKIM vouch for the envelope sender and the
// signing domain, not for From; only DMARC checks From against them.
func authFailure(a resendAuthentication, requireDMARCPass bool) string {
	switch {
	case a.DMARC == "fail":
		return "dmarc=fail"
	case a.SPF == "fail" && a.DKIM != "pass":
		return "spf=fail without a dkim pass"
	case requireDMARCPass && a.DMARC != "pass":
		return "dmarc=" + a.DMARC + " (a pass is required)"
	}
	return ""
}

func (h *ResendWebhook) fetchReceived(ctx context.Context, emailID string) (*receivedEmail, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		h.cfg.APIBaseURL+"/emails/receiving/"+url.PathEscape(emailID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.cfg.APIKey)
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, fmt.Errorf("%w: resend has no email %s", errPermanent, emailID)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("%w: RESEND_API_KEY was refused (status %d); receiving needs a full-access key", errPermanent, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("resend API returned status %d", resp.StatusCode)
	}
	var msg receivedEmail
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResendAPIResponseBytes)).Decode(&msg); err != nil {
		return nil, fmt.Errorf("decode resend response: %w", err)
	}
	return &msg, nil
}

func (h *ResendWebhook) download(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%w: raw download URL is not https", errPermanent)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		// The URL is a bearer credential for the user's email until it
		// expires; keep it out of the error, which gets logged.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("raw download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("raw download returned status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRawMessageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRawMessageBytes {
		return nil, errMessageTooLarge
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty raw email", errPermanent)
	}
	return raw, nil
}

func httpsOnlyRedirects(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("refusing a redirect off https")
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}
