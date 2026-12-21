//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/chatstore"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
	"github.com/gallowaysoftware/toqui/backend/internal/handlers"
	"github.com/gallowaysoftware/toqui/backend/internal/lifecycle"
	"github.com/gallowaysoftware/toqui/backend/internal/ratelimit"
)

var passkeyRP = virtualwebauthn.RelyingParty{Name: "Toqui", ID: "toqui.test", Origin: "https://toqui.test"}

type passkeyFixture struct {
	h       *handlers.AuthHandler
	authSvc *auth.Service
	env     *TestEnv
}

func newPasskeyFixture(t *testing.T, allowedDomains []string) passkeyFixture {
	t.Helper()
	return newPasskeyFixtureWithLimiter(t, allowedDomains, nil)
}

func newPasskeyFixtureWithLimiter(t *testing.T, allowedDomains []string, limiter *ratelimit.AuthLimiter) passkeyFixture {
	t.Helper()
	env := NewTestEnv(t)
	env.CleanDB(t)
	passkeys, err := auth.NewPasskeys(passkeyRP.ID, []string{passkeyRP.Origin})
	if err != nil {
		t.Fatalf("NewPasskeys: %v", err)
	}
	authSvc := auth.NewService("test-client-id", "test-secret", "http://localhost/callback", "test-jwt-secret-passkeys-32chars!!")
	lifecycleSvc := lifecycle.NewService(env.Pool, chatstore.New(env.Pool))
	h := handlers.NewAuthHandler(authSvc, env.Pool, lifecycleSvc, allowedDomains, limiter).WithPasskeys(passkeys)
	return passkeyFixture{h: h, authSvc: authSvc, env: env}
}

// device is one authenticator holding one passkey.
type device struct {
	authn virtualwebauthn.Authenticator
	cred  virtualwebauthn.Credential
}

func newDevice() *device {
	return &device{authn: virtualwebauthn.NewAuthenticator(), cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
}

func (d *device) attest(t *testing.T, rp virtualwebauthn.RelyingParty, optionsJSON string) string {
	t.Helper()
	opts, err := virtualwebauthn.ParseAttestationOptions(optionsJSON)
	if err != nil {
		t.Fatalf("parse creation options: %v\n%s", err, optionsJSON)
	}
	d.authn.Options.UserHandle = []byte(opts.UserID)
	return virtualwebauthn.CreateAttestationResponse(rp, d.authn, d.cred, *opts)
}

func (d *device) assert(t *testing.T, rp virtualwebauthn.RelyingParty, optionsJSON string) string {
	t.Helper()
	opts, err := virtualwebauthn.ParseAssertionOptions(optionsJSON)
	if err != nil {
		t.Fatalf("parse request options: %v\n%s", err, optionsJSON)
	}
	return virtualwebauthn.CreateAssertionResponse(rp, d.authn, d.cred, *opts)
}

func (f passkeyFixture) signup(t *testing.T, d *device, email, name string) *toquiv1.FinishPasskeySignupResponse {
	t.Helper()
	ctx := context.Background()
	begin, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: email, Name: name}))
	if err != nil {
		t.Fatalf("BeginPasskeySignup: %v", err)
	}
	finish, err := f.h.FinishPasskeySignup(ctx, connect.NewRequest(&toquiv1.FinishPasskeySignupRequest{
		CeremonyId:     begin.Msg.CeremonyId,
		CredentialJson: d.attest(t, passkeyRP, begin.Msg.OptionsJson),
		PasskeyName:    "Test device",
	}))
	if err != nil {
		t.Fatalf("FinishPasskeySignup: %v", err)
	}
	return finish.Msg
}

func (f passkeyFixture) login(d *device, t *testing.T, rp virtualwebauthn.RelyingParty) (*toquiv1.FinishPasskeyLoginResponse, error) {
	t.Helper()
	ctx := context.Background()
	begin, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
	if err != nil {
		t.Fatalf("BeginPasskeyLogin: %v", err)
	}
	finish, err := f.h.FinishPasskeyLogin(ctx, connect.NewRequest(&toquiv1.FinishPasskeyLoginRequest{
		CeremonyId:     begin.Msg.CeremonyId,
		CredentialJson: d.assert(t, rp, begin.Msg.OptionsJson),
	}))
	if err != nil {
		return nil, err
	}
	return finish.Msg, nil
}

func asUser(id string) context.Context {
	return auth.ContextWithUserID(context.Background(), uuid.MustParse(id))
}

func TestPasskeySignupThenLogin(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()
	d := newDevice()

	signed := f.signup(t, d, "Passkey-Only@toqui-test.local", "Passkey Only")
	if signed.User.GetEmail() != "passkey-only@toqui-test.local" {
		t.Errorf("email = %q, want it lower-cased", signed.User.GetEmail())
	}
	if _, err := f.authSvc.ValidateToken(signed.AccessToken); err != nil {
		t.Fatalf("signup access token: %v", err)
	}

	// The account has no password, so the password path must not open it.
	if _, err := f.h.EmailLogin(ctx, connect.NewRequest(&toquiv1.EmailLoginRequest{
		Email: "passkey-only@toqui-test.local", Password: "",
	})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("EmailLogin on a passkey-only account: got %v, want Unauthenticated", err)
	}

	begin, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
	if err != nil {
		t.Fatalf("BeginPasskeyLogin: %v", err)
	}
	finishReq := &toquiv1.FinishPasskeyLoginRequest{
		CeremonyId:     begin.Msg.CeremonyId,
		CredentialJson: d.assert(t, passkeyRP, begin.Msg.OptionsJson),
	}
	login, err := f.h.FinishPasskeyLogin(ctx, connect.NewRequest(finishReq))
	if err != nil {
		t.Fatalf("FinishPasskeyLogin: %v", err)
	}
	userID, err := f.authSvc.ValidateToken(login.Msg.AccessToken)
	if err != nil {
		t.Fatalf("login access token: %v", err)
	}
	if userID.String() != signed.User.GetId() {
		t.Errorf("login signed in %s, want %s", userID, signed.User.GetId())
	}

	// A captured answer is worthless: the ceremony was spent by the first call.
	if _, err := f.h.FinishPasskeyLogin(ctx, connect.NewRequest(finishReq)); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("replayed login: got %v, want Unauthenticated", err)
	}

	// The first login rewrote the stored credential record; it must still verify.
	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Fatalf("second login with the same passkey: %v", err)
	}

	list, err := f.h.ListPasskeys(asUser(signed.User.GetId()), connect.NewRequest(&toquiv1.ListPasskeysRequest{}))
	if err != nil {
		t.Fatalf("ListPasskeys: %v", err)
	}
	if len(list.Msg.Passkeys) != 1 {
		t.Fatalf("passkeys = %d, want 1", len(list.Msg.Passkeys))
	}
	if got := list.Msg.Passkeys[0]; got.Name != "Test device" || got.LastUsedAt == nil {
		t.Errorf("passkey = %+v, want the given name and a last-used time", got)
	}
}

func TestPasskeyLoginRejections(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()
	d := newDevice()
	f.signup(t, d, "rejections@toqui-test.local", "Rejections")

	t.Run("answer from another origin", func(t *testing.T) {
		phish := virtualwebauthn.RelyingParty{Name: "Toqui", ID: passkeyRP.ID, Origin: "https://toqui.test.evil.example"}
		if _, err := f.login(d, t, phish); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("got %v, want Unauthenticated", err)
		}
	})

	t.Run("answer to a different challenge", func(t *testing.T) {
		first, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		second, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.h.FinishPasskeyLogin(ctx, connect.NewRequest(&toquiv1.FinishPasskeyLoginRequest{
			CeremonyId:     second.Msg.CeremonyId,
			CredentialJson: d.assert(t, passkeyRP, first.Msg.OptionsJson),
		}))
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("got %v, want Unauthenticated", err)
		}
	})

	t.Run("without user verification", func(t *testing.T) {
		unverified := *d
		unverified.authn.Options.UserNotVerified = true
		if _, err := f.login(&unverified, t, passkeyRP); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("got %v, want Unauthenticated", err)
		}
	})

	t.Run("a key the server never saw", func(t *testing.T) {
		stranger := newDevice()
		stranger.authn.Options.UserHandle = d.authn.Options.UserHandle
		if _, err := f.login(stranger, t, passkeyRP); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("got %v, want Unauthenticated", err)
		}
	})

	t.Run("a signup ceremony cannot be finished as a login", func(t *testing.T) {
		begin, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: "other@toqui-test.local", Name: "Other"}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.h.FinishPasskeyLogin(ctx, connect.NewRequest(&toquiv1.FinishPasskeyLoginRequest{
			CeremonyId:     begin.Msg.CeremonyId,
			CredentialJson: d.assert(t, passkeyRP, begin.Msg.OptionsJson),
		}))
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("got %v, want Unauthenticated", err)
		}
	})

	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Errorf("the genuine passkey must still sign in after the rejections: %v", err)
	}
}

func TestPasskeySignupRejections(t *testing.T) {
	f := newPasskeyFixture(t, []string{"toqui-test.local"})
	ctx := context.Background()

	if _, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{
		Email: "outsider@elsewhere.example", Name: "Outsider",
	})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("signup outside the allowed domains: got %v, want PermissionDenied", err)
	}

	f.signup(t, newDevice(), "taken@toqui-test.local", "Taken")
	if _, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{
		Email: "TAKEN@toqui-test.local", Name: "Again",
	})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("signup with a registered email: got %v, want AlreadyExists", err)
	}

	// Two people start signing up with one email; only the first to finish gets the account.
	first, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: "race@toqui-test.local", Name: "First"}))
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: "race@toqui-test.local", Name: "Second"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.FinishPasskeySignup(ctx, connect.NewRequest(&toquiv1.FinishPasskeySignupRequest{
		CeremonyId: first.Msg.CeremonyId, CredentialJson: newDevice().attest(t, passkeyRP, first.Msg.OptionsJson),
	})); err != nil {
		t.Fatalf("first finish: %v", err)
	}
	if _, err := f.h.FinishPasskeySignup(ctx, connect.NewRequest(&toquiv1.FinishPasskeySignupRequest{
		CeremonyId: second.Msg.CeremonyId, CredentialJson: newDevice().attest(t, passkeyRP, second.Msg.OptionsJson),
	})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("second finish: got %v, want AlreadyExists", err)
	}

	// An authenticator that did not verify its user cannot create an account.
	begin, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: "nouv@toqui-test.local", Name: "No UV"}))
	if err != nil {
		t.Fatal(err)
	}
	weak := newDevice()
	weak.authn.Options.UserNotVerified = true
	if _, err := f.h.FinishPasskeySignup(ctx, connect.NewRequest(&toquiv1.FinishPasskeySignupRequest{
		CeremonyId: begin.Msg.CeremonyId, CredentialJson: weak.attest(t, passkeyRP, begin.Msg.OptionsJson),
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("signup without user verification: got %v, want InvalidArgument", err)
	}
	if _, err := f.h.BeginPasskeySignup(ctx, connect.NewRequest(&toquiv1.BeginPasskeySignupRequest{Email: "nouv@toqui-test.local", Name: "No UV"})); err != nil {
		t.Errorf("the rejected signup must not have created the account: %v", err)
	}
}

func TestPasskeyAddListDelete(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()

	reg, err := f.h.EmailRegister(ctx, connect.NewRequest(&toquiv1.EmailRegisterRequest{
		Email: "has-password@toqui-test.local", Password: "a-long-enough-password", Name: "Has Password",
	}))
	if err != nil {
		t.Fatalf("EmailRegister: %v", err)
	}
	owner := asUser(reg.Msg.User.GetId())
	other := asUser(f.signup(t, newDevice(), "other@toqui-test.local", "Other").User.GetId())

	d := newDevice()
	begin, err := f.h.BeginPasskeyRegistration(owner, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{}))
	if err != nil {
		t.Fatalf("BeginPasskeyRegistration: %v", err)
	}
	finishReq := &toquiv1.FinishPasskeyRegistrationRequest{
		CeremonyId:     begin.Msg.CeremonyId,
		CredentialJson: d.attest(t, passkeyRP, begin.Msg.OptionsJson),
		PasskeyName:    "  Laptop\n",
	}

	// Another signed-in user cannot finish this ceremony, and trying does not spend it.
	if _, err := f.h.FinishPasskeyRegistration(other, connect.NewRequest(finishReq)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("finish by another user: got %v, want FailedPrecondition", err)
	}
	added, err := f.h.FinishPasskeyRegistration(owner, connect.NewRequest(finishReq))
	if err != nil {
		t.Fatalf("FinishPasskeyRegistration: %v", err)
	}
	if added.Msg.Passkey.GetName() != "Laptop" {
		t.Errorf("name = %q, want it trimmed to %q", added.Msg.Passkey.GetName(), "Laptop")
	}
	if _, err := f.h.FinishPasskeyRegistration(owner, connect.NewRequest(finishReq)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("finishing twice: got %v, want FailedPrecondition", err)
	}

	login, err := f.login(d, t, passkeyRP)
	if err != nil {
		t.Fatalf("login with the added passkey: %v", err)
	}
	if login.User.GetId() != reg.Msg.User.GetId() {
		t.Errorf("signed in %s, want %s", login.User.GetId(), reg.Msg.User.GetId())
	}

	// The same authenticator is excluded from a second registration.
	again, err := f.h.BeginPasskeyRegistration(owner, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(again.Msg.OptionsJson)
	if err != nil {
		t.Fatal(err)
	}
	if !d.cred.IsExcludedForAttestation(*opts) {
		t.Error("the existing passkey is not in excludeCredentials")
	}

	if _, err := f.h.DeletePasskey(other, connect.NewRequest(&toquiv1.DeletePasskeyRequest{Id: added.Msg.Passkey.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("delete by another user: got %v, want NotFound", err)
	}
	if _, err := f.h.DeletePasskey(owner, connect.NewRequest(&toquiv1.DeletePasskeyRequest{Id: added.Msg.Passkey.GetId()})); err != nil {
		t.Fatalf("DeletePasskey: %v", err)
	}
	if _, err := f.login(d, t, passkeyRP); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("login with a deleted passkey: got %v, want Unauthenticated", err)
	}
}

func TestPasskeyDeleteLastSignInMethod(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	d := newDevice()
	signed := f.signup(t, d, "only-passkey@toqui-test.local", "Only Passkey")
	owner := asUser(signed.User.GetId())

	list, err := f.h.ListPasskeys(owner, connect.NewRequest(&toquiv1.ListPasskeysRequest{}))
	if err != nil || len(list.Msg.Passkeys) != 1 {
		t.Fatalf("ListPasskeys: %v, %d passkeys", err, len(list.Msg.GetPasskeys()))
	}
	firstID := list.Msg.Passkeys[0].GetId()

	if _, err := f.h.DeletePasskey(owner, connect.NewRequest(&toquiv1.DeletePasskeyRequest{Id: firstID})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("deleting the only sign-in method: got %v, want FailedPrecondition", err)
	}
	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Fatalf("the refused delete must leave the passkey working: %v", err)
	}

	// With a second passkey the first can go.
	second := newDevice()
	begin, err := f.h.BeginPasskeyRegistration(owner, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.FinishPasskeyRegistration(owner, connect.NewRequest(&toquiv1.FinishPasskeyRegistrationRequest{
		CeremonyId: begin.Msg.CeremonyId, CredentialJson: second.attest(t, passkeyRP, begin.Msg.OptionsJson),
	})); err != nil {
		t.Fatalf("add second passkey: %v", err)
	}
	if _, err := f.h.DeletePasskey(owner, connect.NewRequest(&toquiv1.DeletePasskeyRequest{Id: firstID})); err != nil {
		t.Fatalf("delete first of two: %v", err)
	}
}

// Password managers that stand in for navigator.credentials return extension
// outputs nobody asked for; the library's default is to fail the ceremony.
func TestPasskeyAcceptsUnsolicitedExtensionOutputs(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	d := newDevice()
	d.authn.Options.ClientExtensionResults = map[string]any{"credProps": map[string]any{"rk": true}, "appid": false}

	f.signup(t, d, "extensions@toqui-test.local", "Extensions")
	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Fatalf("login with unsolicited extension outputs: %v", err)
	}
}

func TestPasskeyLoginFailuresLockOutTheAddress(t *testing.T) {
	f := newPasskeyFixtureWithLimiter(t, nil, ratelimit.NewAuthLimiter(2, time.Minute, time.Minute))
	ctx := context.Background()
	d := newDevice()
	f.signup(t, d, "lockout@toqui-test.local", "Lockout")

	stranger := newDevice()
	stranger.authn.Options.UserHandle = d.authn.Options.UserHandle
	for i := 0; i < 2; i++ {
		if _, err := f.login(stranger, t, passkeyRP); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("failed attempt %d: got %v, want Unauthenticated", i+1, err)
		}
	}
	if _, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{})); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("after two failures: got %v, want ResourceExhausted", err)
	}
}

func TestPasskeyLoginRefusesARewoundSignCount(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	d := newDevice()
	f.signup(t, d, "counter@toqui-test.local", "Counter")

	d.cred.Counter = 5
	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Fatalf("login at count 5: %v", err)
	}
	d.cred.Counter = 3
	if _, err := f.login(d, t, passkeyRP); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("login at count 3 after 5: got %v, want Unauthenticated", err)
	}
	// The refused attempt must not have stored the lower count or a clone flag.
	d.cred.Counter = 6
	if _, err := f.login(d, t, passkeyRP); err != nil {
		t.Errorf("login at count 6: %v", err)
	}
}

func TestPasskeyChallengeExpires(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()
	d := newDevice()
	f.signup(t, d, "expiry@toqui-test.local", "Expiry")

	begin, err := f.h.BeginPasskeyLogin(ctx, connect.NewRequest(&toquiv1.BeginPasskeyLoginRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.env.Pool.Exec(ctx, `UPDATE webauthn_challenges SET expires_at = NOW() - INTERVAL '1 second' WHERE id = $1`, begin.Msg.CeremonyId); err != nil {
		t.Fatal(err)
	}
	_, err = f.h.FinishPasskeyLogin(ctx, connect.NewRequest(&toquiv1.FinishPasskeyLoginRequest{
		CeremonyId:     begin.Msg.CeremonyId,
		CredentialJson: d.assert(t, passkeyRP, begin.Msg.OptionsJson),
	}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("answer to an expired challenge: got %v, want Unauthenticated", err)
	}

	if err := dbgen.New(f.env.Pool).DeleteExpiredWebauthnChallenges(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.env.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM webauthn_challenges`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d challenges left after the sweep, want 0", left)
	}
}

func TestPasskeyCap(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()
	signed := f.signup(t, newDevice(), "cap@toqui-test.local", "Cap")
	owner := asUser(signed.User.GetId())

	// One short of the cap: a ceremony may begin.
	if _, err := f.env.Pool.Exec(ctx, `
		INSERT INTO webauthn_credentials (user_id, credential_id, credential, name)
		SELECT $1, decode(md5(n::text), 'hex'), jsonb_build_object('id', encode(decode(md5(n::text), 'hex'), 'base64')), 'filler ' || n
		FROM generate_series(1, 8) AS n`,
		signed.User.GetId()); err != nil {
		t.Fatal(err)
	}
	begin, err := f.h.BeginPasskeyRegistration(owner, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{}))
	if err != nil {
		t.Fatalf("begin at 9 passkeys: %v", err)
	}
	// A tenth lands while that ceremony is open; finishing it would make eleven.
	if _, err := f.env.Pool.Exec(ctx, `
		INSERT INTO webauthn_credentials (user_id, credential_id, credential, name)
		VALUES ($1, decode(md5('tenth'), 'hex'), jsonb_build_object('id', encode(decode(md5('tenth'), 'hex'), 'base64')), 'tenth')`,
		signed.User.GetId()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.FinishPasskeyRegistration(owner, connect.NewRequest(&toquiv1.FinishPasskeyRegistrationRequest{
		CeremonyId: begin.Msg.CeremonyId, CredentialJson: newDevice().attest(t, passkeyRP, begin.Msg.OptionsJson),
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("finish past the cap: got %v, want FailedPrecondition", err)
	}
	if _, err := f.h.BeginPasskeyRegistration(owner, connect.NewRequest(&toquiv1.BeginPasskeyRegistrationRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("begin at the cap: got %v, want FailedPrecondition", err)
	}
}

func TestPasskeyDeleteLast_GoogleIdentityCountsOnlyWhenGoogleIsOn(t *testing.T) {
	f := newPasskeyFixture(t, nil)
	ctx := context.Background()
	signed := f.signup(t, newDevice(), "google@toqui-test.local", "Google")
	owner := asUser(signed.User.GetId())
	if _, err := f.env.Pool.Exec(ctx, `UPDATE users SET google_id = 'g-123' WHERE id = $1`, signed.User.GetId()); err != nil {
		t.Fatal(err)
	}
	list, err := f.h.ListPasskeys(owner, connect.NewRequest(&toquiv1.ListPasskeysRequest{}))
	if err != nil || len(list.Msg.GetPasskeys()) != 1 {
		t.Fatalf("ListPasskeys: %v", err)
	}
	del := connect.NewRequest(&toquiv1.DeletePasskeyRequest{Id: list.Msg.Passkeys[0].GetId()})

	if _, err := f.h.DeletePasskey(owner, del); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Google off: got %v, want FailedPrecondition", err)
	}
	f.h.WithGoogleOAuthEnabled(true)
	if _, err := f.h.DeletePasskey(owner, del); err != nil {
		t.Fatalf("Google on: %v", err)
	}
}
