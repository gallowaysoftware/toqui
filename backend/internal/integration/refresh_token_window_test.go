//go:build integration

package integration

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/lifecycle"
)

// refreshRig is one signed-in person and the two ways a refresh token is spent.
type refreshRig struct {
	env       *TestEnv
	authSvc   *auth.Service
	queries   *dbgen.Queries
	lifecycle *lifecycle.Service
	rpc       *handlers.AuthHandler
	cookie    *handlers.OAuthHandler
	userID    uuid.UUID
	first     *auth.RefreshTokenResult
}

func newRefreshRig(t *testing.T) *refreshRig {
	t.Helper()
	env := NewTestEnv(t)
	env.CleanDB(t)
	queries := dbgen.New(env.Pool)
	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-concurrency-32chars!!")
	lifecycleSvc := lifecycle.NewService(env.Pool, chatstore.New(env.Pool))

	user, err := queries.UpsertUserByGoogleID(context.Background(), dbgen.UpsertUserByGoogleIDParams{
		GoogleID: pgtype.Text{String: "refresh-window", Valid: true},
		Email:    "refresh-window@example.com",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	first, err := authSvc.GenerateRefreshToken(user.ID, uuid.Nil)
	if err != nil {
		t.Fatalf("generate refresh token: %v", err)
	}
	if _, err := queries.CreateRefreshToken(context.Background(), dbgen.CreateRefreshTokenParams{
		UserID: user.ID, Jti: first.JTI, Family: first.Family, ExpiresAt: first.ExpiresAt,
	}); err != nil {
		t.Fatalf("store refresh token: %v", err)
	}
	return &refreshRig{
		env:       env,
		authSvc:   authSvc,
		queries:   queries,
		lifecycle: lifecycleSvc,
		rpc:       handlers.NewAuthHandler(authSvc, env.Pool, lifecycleSvc, nil, nil),
		cookie:    handlers.NewOAuthHandler(authSvc, env.Pool, "http://localhost", false, nil, nil, nil),
		userID:    user.ID,
		first:     first,
	}
}

func (r *refreshRig) refresh(token string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := r.rpc.RefreshToken(ctx, connect.NewRequest(&toquiv1.RefreshTokenRequest{RefreshToken: token}))
	if err != nil {
		return "", err
	}
	return resp.Msg.RefreshToken, nil
}

func (r *refreshRig) mustRefresh(t *testing.T, token string) string {
	t.Helper()
	next, err := r.refresh(token)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if next == "" || next == token {
		t.Fatal("refresh did not return a fresh token")
	}
	return next
}

func (r *refreshRig) jti(t *testing.T, token string) string {
	t.Helper()
	claims, err := r.authSvc.ValidateRefreshToken(token)
	if err != nil {
		t.Fatalf("read token: %v", err)
	}
	return claims.JTI
}

func (r *refreshRig) mustRefuse(t *testing.T, token string) {
	t.Helper()
	if _, err := r.refresh(token); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("refresh: got %v, want Unauthenticated", err)
	}
}

func (r *refreshRig) byCookie(handler http.HandlerFunc, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/auth/x", nil)
	req.AddCookie(&http.Cookie{Name: "toqui_refresh", Value: token})
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func (r *refreshRig) signOut(t *testing.T, token string) {
	t.Helper()
	if rec := r.byCookie(r.cookie.HandleLogout, token); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: status %d", rec.Code)
	}
}

// age moves every rotation in the family into the past.
func (r *refreshRig) age(t *testing.T, by time.Duration) {
	t.Helper()
	if _, err := r.env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET rotated_at = rotated_at - make_interval(secs => $1) WHERE family = $2`,
		by.Seconds(), r.first.Family); err != nil {
		t.Fatalf("age rotations: %v", err)
	}
}

func (r *refreshRig) rows(t *testing.T) (live, total int) {
	t.Helper()
	if err := r.env.Pool.QueryRow(context.Background(),
		`SELECT count(*) FILTER (WHERE NOT revoked), count(*) FROM refresh_tokens WHERE family = $1`,
		r.first.Family).Scan(&live, &total); err != nil {
		t.Fatalf("count tokens: %v", err)
	}
	return live, total
}

func (r *refreshRig) wantLive(t *testing.T, want int) {
	t.Helper()
	if live, _ := r.rows(t); live != want {
		t.Fatalf("live tokens in family: got %d, want %d", live, want)
	}
}

func captureAudit(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &buf
}

func wantAudit(t *testing.T, log *bytes.Buffer, event string, want int) {
	t.Helper()
	if got := strings.Count(log.String(), `"audit_event":"`+event+`"`); got != want {
		t.Errorf("%s audited %d times, want %d", event, got, want)
	}
}

func TestRefreshReuseInsideWindow(t *testing.T) {
	r := newRefreshRig(t)
	log := captureAudit(t)

	lost := r.mustRefresh(t, r.first.Token)
	r.age(t, 25*time.Second)
	again := r.mustRefresh(t, r.first.Token)
	if r.jti(t, lost) != r.jti(t, again) {
		t.Fatal("a second successor was issued beside the live one")
	}
	r.wantLive(t, 1)
	wantAudit(t, log, "auth.token_reuse_in_window", 1)
	wantAudit(t, log, "auth.token_reuse_detected", 0)

	// The use at 25s must not have started a new window.
	r.age(t, 10*time.Second)
	r.mustRefuse(t, r.first.Token)
	r.wantLive(t, 0)
}

// A tab's request can be overtaken by two renewals of another's.
func TestRefreshReuseTwoGenerationsOldInsideWindow(t *testing.T) {
	r := newRefreshRig(t)
	third := r.mustRefresh(t, r.mustRefresh(t, r.first.Token))
	if again := r.mustRefresh(t, r.first.Token); r.jti(t, again) != r.jti(t, third) {
		t.Fatal("the family's live token was not the answer")
	}
	r.wantLive(t, 1)
}

// A copy that got through in the window is found out at the next renewal,
// whichever of the two makes it.
func TestRefreshThiefInsideWindowIsFoundOut(t *testing.T) {
	r := newRefreshRig(t)
	owner := r.mustRefresh(t, r.first.Token)
	thief := r.mustRefresh(t, r.first.Token)
	r.age(t, time.Hour)
	next := r.mustRefresh(t, thief)
	r.age(t, 31*time.Second)
	r.mustRefuse(t, owner)
	r.mustRefuse(t, next)
	r.wantLive(t, 0)
}

func TestRefreshReuseOutsideWindowRevokesFamily(t *testing.T) {
	r := newRefreshRig(t)
	log := captureAudit(t)

	second := r.mustRefresh(t, r.first.Token)
	third := r.mustRefresh(t, second)
	// second stays inside its own window: the revocation has to close it.
	if _, err := r.env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET rotated_at = now() - interval '31 seconds' WHERE jti = $1`, r.first.JTI); err != nil {
		t.Fatalf("age first rotation: %v", err)
	}
	r.mustRefuse(t, r.first.Token)
	wantAudit(t, log, "auth.token_reuse_detected", 1)
	wantAudit(t, log, "auth.token_reuse_in_window", 0)

	for _, token := range []string{r.first.Token, second, third} {
		r.mustRefuse(t, token)
	}
	wantAudit(t, log, "auth.token_reuse_detected", 4)
	if live, total := r.rows(t); live != 0 || total != 3 {
		t.Fatalf("family came back: %d live of %d, want 0 of 3", live, total)
	}
}

func TestRefreshReuseAfterSignOut(t *testing.T) {
	r := newRefreshRig(t)
	second := r.mustRefresh(t, r.first.Token)
	// The cookie of a page that had not heard of the rotation.
	r.signOut(t, r.first.Token)
	for _, token := range []string{r.first.Token, second} {
		r.mustRefuse(t, token)
	}
	r.wantLive(t, 0)
}

func TestRefreshReuseAfterAccountDeletion(t *testing.T) {
	r := newRefreshRig(t)
	second := r.mustRefresh(t, r.first.Token)
	if err := r.lifecycle.DeleteUser(context.Background(), r.userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	r.mustRefuse(t, r.first.Token)
	r.mustRefuse(t, second)
	if _, total := r.rows(t); total != 0 {
		t.Fatalf("%d tokens after account deletion", total)
	}
}

// As a token spent before rotated_at existed, its successor still live.
func TestRefreshRevokedWithoutRotationHasNoWindow(t *testing.T) {
	r := newRefreshRig(t)
	r.mustRefresh(t, r.first.Token)
	if _, err := r.env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET rotated_at = NULL WHERE jti = $1`, r.first.JTI); err != nil {
		t.Fatalf("forget rotation: %v", err)
	}
	r.mustRefuse(t, r.first.Token)
	r.wantLive(t, 0)
}

func TestCookieRefreshReuseWindow(t *testing.T) {
	r := newRefreshRig(t)
	for i := range 2 {
		if rec := r.byCookie(r.cookie.HandleRefresh, r.first.Token); rec.Code != http.StatusOK {
			t.Fatalf("cookie refresh %d inside the window: status %d", i+1, rec.Code)
		}
	}
	r.wantLive(t, 1)
	r.age(t, 31*time.Second)
	if rec := r.byCookie(r.cookie.HandleRefresh, r.first.Token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie refresh outside the window: status %d", rec.Code)
	}
	r.wantLive(t, 0)
}

// Unauthenticated signs the app out and a 401 drops the cookies, so neither
// may be the answer to a fault of the server's own.
func TestRefreshLookupFailureIsNotARefusal(t *testing.T) {
	r := newRefreshRig(t)
	ctx := context.Background()
	if _, err := r.env.Pool.Exec(ctx, `ALTER TABLE refresh_tokens RENAME COLUMN jti TO jti_gone`); err != nil {
		t.Fatalf("break lookup: %v", err)
	}
	t.Cleanup(func() {
		if _, err := r.env.Pool.Exec(ctx, `ALTER TABLE refresh_tokens RENAME COLUMN jti_gone TO jti`); err != nil {
			t.Errorf("mend lookup: %v", err)
		}
	})
	if _, err := r.refresh(r.first.Token); connect.CodeOf(err) != connect.CodeInternal {
		t.Errorf("refresh: got %v, want Internal", err)
	}
	rec := r.byCookie(r.cookie.HandleRefresh, r.first.Token)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("cookie refresh: status %d, want 500", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Errorf("cookie refresh changed %d cookies", len(cookies))
	}
}

func TestRefreshReuseKeepsLiveTokensExpiry(t *testing.T) {
	r := newRefreshRig(t)
	r.mustRefresh(t, r.first.Token)
	want := time.Now().Add(5 * 24 * time.Hour).Truncate(time.Second)
	if _, err := r.env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET expires_at = $1 WHERE family = $2 AND NOT revoked`, want, r.first.Family); err != nil {
		t.Fatalf("set expiry: %v", err)
	}
	var claims jwt.RegisteredClaims
	if _, _, err := jwt.NewParser().ParseUnverified(r.mustRefresh(t, r.first.Token), &claims); err != nil {
		t.Fatalf("read token: %v", err)
	}
	if !claims.ExpiresAt.Equal(want) {
		t.Errorf("signed again to expire at %v, want %v", claims.ExpiresAt, want)
	}
}

func TestRefreshReuseWithNoLiveTokenIsRefused(t *testing.T) {
	r := newRefreshRig(t)
	r.mustRefresh(t, r.first.Token)
	if _, err := r.env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET revoked = true WHERE family = $1`, r.first.Family); err != nil {
		t.Fatalf("revoke successor: %v", err)
	}
	r.mustRefuse(t, r.first.Token)
	r.wantLive(t, 0)
}

// waitBlocked returns once some session waits for the family's lock.
func (r *refreshRig) waitBlocked(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := r.env.Pool.QueryRow(context.Background(),
			`SELECT EXISTS (SELECT 1 FROM pg_locks l JOIN pg_database d ON d.oid = l.database
			 WHERE l.locktype = 'advisory' AND NOT l.granted AND d.datname = current_database())`).Scan(&waiting); err != nil {
			t.Fatalf("read pg_locks: %v", err)
		}
		if waiting {
			return
		}
	}
	t.Error("nothing waited for the family lock")
}

func TestRefreshWaitsForFamilyRevocation(t *testing.T) {
	r := newRefreshRig(t)
	second := r.mustRefresh(t, r.first.Token)

	ctx := context.Background()
	tx, err := r.env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.queries.WithTx(tx)
	if err := qtx.LockRefreshTokenFamily(ctx, r.first.Family); err != nil {
		t.Fatalf("lock family: %v", err)
	}
	done := make(chan error, 2)
	for _, token := range []string{r.first.Token, second} {
		go func() {
			_, err := r.refresh(token)
			done <- err
		}()
	}
	r.waitBlocked(t)
	if err := qtx.RevokeRefreshTokenFamily(ctx, r.first.Family); err != nil {
		t.Fatalf("revoke family: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	for range 2 {
		if err := <-done; connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("refresh during revocation: got %v, want Unauthenticated", err)
		}
	}
	r.wantLive(t, 0)
}

func TestSignOutWaitsForSuccessorBeingIssued(t *testing.T) {
	r := newRefreshRig(t)
	ctx := context.Background()
	tx, err := r.env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.queries.WithTx(tx)
	if err := qtx.LockRefreshTokenFamily(ctx, r.first.Family); err != nil {
		t.Fatalf("lock family: %v", err)
	}
	if _, err := qtx.CreateRefreshToken(ctx, dbgen.CreateRefreshTokenParams{
		UserID: r.userID, Jti: "successor", Family: r.first.Family, ExpiresAt: r.first.ExpiresAt,
	}); err != nil {
		t.Fatalf("store successor: %v", err)
	}
	done := make(chan int, 1)
	go func() { done <- r.byCookie(r.cookie.HandleLogout, r.first.Token).Code }()
	r.waitBlocked(t)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if code := <-done; code != http.StatusNoContent {
		t.Fatalf("logout: status %d", code)
	}
	r.wantLive(t, 0)
}
