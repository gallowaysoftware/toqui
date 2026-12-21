package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/gallowaysoftware/toqui/backend/internal/audit"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
)

const (
	passkeyPurposeLogin    = "login"
	passkeyPurposeRegister = "register"
	passkeyPurposeSignup   = "signup"

	maxPasskeysPerUser = 10
	defaultPasskeyName = "Passkey"
)

var (
	errPasskeysDisabled   = errors.New("passkeys are not available on this server")
	errPasskeyLoginFailed = errors.New("passkey sign-in failed")
	errPasskeyCeremony    = errors.New("passkey setup expired or was already used — start again")
	errPasskeyRejected    = errors.New("the passkey could not be verified")
)

// WithPasskeys enables the passkey RPCs. A nil value leaves them returning
// Unimplemented and GetAuthProviders reporting passkeys=false.
func (h *AuthHandler) WithPasskeys(p *auth.Passkeys) *AuthHandler {
	h.passkeys = p
	return h
}

func (h *AuthHandler) passkeyGate(header http.Header) (string, error) {
	if h.passkeys == nil {
		return "", connect.NewError(connect.CodeUnimplemented, errPasskeysDisabled)
	}
	ip := clientIPFromHeaders(header)
	if h.authLimiter != nil && h.authLimiter.IsBlocked(ip) {
		return "", connect.NewError(connect.CodeResourceExhausted, errors.New("too many failed attempts — please try again later"))
	}
	return ip, nil
}

func (h *AuthHandler) storeChallenge(ctx context.Context, purpose string, userID pgtype.UUID, session []byte, email, name string) (uuid.UUID, error) {
	return h.queries.CreateWebauthnChallenge(ctx, dbgen.CreateWebauthnChallengeParams{
		Purpose:      purpose,
		UserID:       userID,
		Session:      session,
		PendingEmail: pgtype.Text{String: email, Valid: email != ""},
		PendingName:  pgtype.Text{String: name, Valid: name != ""},
		ExpiresAt:    time.Now().Add(auth.PasskeyCeremonyTTL),
	})
}

func (h *AuthHandler) loadPasskeyUser(ctx context.Context, q *dbgen.Queries, id uuid.UUID) (*auth.PasskeyUser, error) {
	user, err := q.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListPasskeysByUser(ctx, id)
	if err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, row := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(row.Credential, &c); err != nil {
			return nil, err
		}
		creds = append(creds, c)
	}
	return &auth.PasskeyUser{ID: user.ID, Name: user.Email, DisplayName: displayNameFor(user), Credentials: creds}, nil
}

func displayNameFor(u dbgen.User) string {
	if u.Name.Valid && u.Name.String != "" {
		return u.Name.String
	}
	return u.Email
}

func passkeyName(raw string) string {
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw))
	if name == "" {
		return defaultPasskeyName
	}
	return name
}

func passkeyToProto(row dbgen.WebauthnCredential) *toquiv1.Passkey {
	p := &toquiv1.Passkey{
		Id:        row.ID.String(),
		Name:      row.Name,
		CreatedAt: timestamppb.New(row.CreatedAt),
	}
	if row.LastUsedAt.Valid {
		p.LastUsedAt = timestamppb.New(row.LastUsedAt.Time)
	}
	return p
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, constraint)
}

func (h *AuthHandler) BeginPasskeyLogin(ctx context.Context, req *connect.Request[toquiv1.BeginPasskeyLoginRequest]) (*connect.Response[toquiv1.BeginPasskeyLoginResponse], error) {
	if _, err := h.passkeyGate(req.Header()); err != nil {
		return nil, err
	}
	options, session, err := h.passkeys.BeginLogin()
	if err != nil {
		return nil, internalError(ctx, "begin passkey login", err)
	}
	id, err := h.storeChallenge(ctx, passkeyPurposeLogin, pgtype.UUID{}, session, "", "")
	if err != nil {
		return nil, internalError(ctx, "store passkey challenge", err)
	}
	return connect.NewResponse(&toquiv1.BeginPasskeyLoginResponse{CeremonyId: id.String(), OptionsJson: options}), nil
}

// FinishPasskeyLogin collapses every failure (unknown or spent ceremony,
// unknown passkey, bad signature) into one Unauthenticated error, as
// EmailLogin does, and counts it against the per-IP lockout.
func (h *AuthHandler) FinishPasskeyLogin(ctx context.Context, req *connect.Request[toquiv1.FinishPasskeyLoginRequest]) (*connect.Response[toquiv1.FinishPasskeyLoginResponse], error) {
	ip, err := h.passkeyGate(req.Header())
	if err != nil {
		return nil, err
	}
	denied := func(reason string) error {
		if h.authLimiter != nil {
			h.authLimiter.RecordFailure(ip)
		}
		audit.Log(audit.EventPasskeyLoginDenied, "ip", ip, "reason", reason)
		return connect.NewError(connect.CodeUnauthenticated, errPasskeyLoginFailed)
	}

	ceremonyID, err := uuid.Parse(req.Msg.CeremonyId)
	if err != nil {
		return nil, denied("bad_ceremony_id")
	}
	challenge, err := h.queries.ConsumeWebauthnChallenge(ctx, dbgen.ConsumeWebauthnChallengeParams{ID: ceremonyID, Purpose: passkeyPurposeLogin})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, denied("unknown_or_expired_ceremony")
	} else if err != nil {
		return nil, internalError(ctx, "consume passkey challenge", err)
	}

	var lookupErr error
	pkUser, cred, err := h.passkeys.FinishLogin(challenge.Session, req.Msg.CredentialJson, func(id uuid.UUID) (*auth.PasskeyUser, error) {
		u, err := h.loadPasskeyUser(ctx, h.queries, id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			lookupErr = err
		}
		return u, err
	})
	if lookupErr != nil {
		return nil, internalError(ctx, "load passkey user", lookupErr)
	}
	if err != nil {
		slog.InfoContext(ctx, "passkey login rejected", "detail", auth.PasskeyErrorDetail(err))
		return nil, denied("assertion_rejected")
	}
	// A sign count that went backwards means two authenticators hold this key.
	if cred.Authenticator.CloneWarning {
		return nil, denied("clone_warning")
	}

	record, err := json.Marshal(cred)
	if err != nil {
		return nil, internalError(ctx, "encode passkey", err)
	}
	if err := h.queries.UpdatePasskeyAfterLogin(ctx, dbgen.UpdatePasskeyAfterLoginParams{
		UserID:       pkUser.ID,
		CredentialID: cred.ID,
		Credential:   record,
	}); err != nil {
		return nil, internalError(ctx, "update passkey after login", err)
	}

	user, err := h.queries.GetUserByID(ctx, pkUser.ID)
	if err != nil {
		return nil, internalError(ctx, "load user after passkey login", err)
	}
	accessToken, refreshResult, terr := h.issueTokens(ctx, user.ID)
	if terr != nil {
		return nil, terr
	}
	if h.authLimiter != nil {
		h.authLimiter.ClearFailures(ip)
	}
	audit.Log(audit.EventLogin, "user_id", user.ID.String(), "email", maskEmail(user.Email), "method", "passkey")

	return connect.NewResponse(&toquiv1.FinishPasskeyLoginResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshResult.Token,
		User:         userToProto(&user),
	}), nil
}

// BeginPasskeySignup reserves nothing: the account is created by
// FinishPasskeySignup, once the browser has proved it holds the new passkey.
// Like EmailRegister it says when an email is already registered.
func (h *AuthHandler) BeginPasskeySignup(ctx context.Context, req *connect.Request[toquiv1.BeginPasskeySignupRequest]) (*connect.Response[toquiv1.BeginPasskeySignupResponse], error) {
	if _, err := h.passkeyGate(req.Header()); err != nil {
		return nil, err
	}
	email := strings.ToLower(strings.TrimSpace(req.Msg.Email))
	name := strings.TrimSpace(req.Msg.Name)
	if name == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
	}
	if !isEmailDomainAllowed(email, h.allowedDomains) {
		audit.Log(audit.EventLoginDeniedDomain, "email", maskEmail(email))
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("email domain not allowed"))
	}
	if _, err := h.queries.GetUserByEmail(ctx, email); err == nil {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("email already registered"))
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, internalError(ctx, "lookup existing email", err)
	}

	options, session, err := h.passkeys.BeginRegistration(&auth.PasskeyUser{ID: uuid.New(), Name: email, DisplayName: name})
	if err != nil {
		return nil, internalError(ctx, "begin passkey signup", err)
	}
	id, err := h.storeChallenge(ctx, passkeyPurposeSignup, pgtype.UUID{}, session, email, name)
	if err != nil {
		return nil, internalError(ctx, "store passkey challenge", err)
	}
	return connect.NewResponse(&toquiv1.BeginPasskeySignupResponse{CeremonyId: id.String(), OptionsJson: options}), nil
}

func (h *AuthHandler) FinishPasskeySignup(ctx context.Context, req *connect.Request[toquiv1.FinishPasskeySignupRequest]) (*connect.Response[toquiv1.FinishPasskeySignupResponse], error) {
	if _, err := h.passkeyGate(req.Header()); err != nil {
		return nil, err
	}
	ceremonyID, err := uuid.Parse(req.Msg.CeremonyId)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errPasskeyCeremony)
	}
	challenge, err := h.queries.ConsumeWebauthnChallenge(ctx, dbgen.ConsumeWebauthnChallengeParams{ID: ceremonyID, Purpose: passkeyPurposeSignup})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errPasskeyCeremony)
	} else if err != nil {
		return nil, internalError(ctx, "consume passkey challenge", err)
	}
	userID, err := auth.SessionUserID(challenge.Session)
	if err != nil {
		return nil, internalError(ctx, "read passkey signup session", err)
	}
	email, name := challenge.PendingEmail.String, challenge.PendingName.String

	cred, err := h.passkeys.FinishRegistration(&auth.PasskeyUser{ID: userID, Name: email, DisplayName: name}, challenge.Session, req.Msg.CredentialJson)
	if err != nil {
		slog.InfoContext(ctx, "passkey signup rejected", "detail", auth.PasskeyErrorDetail(err))
		return nil, connect.NewError(connect.CodeInvalidArgument, errPasskeyRejected)
	}
	record, err := json.Marshal(cred)
	if err != nil {
		return nil, internalError(ctx, "encode passkey", err)
	}

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(ctx, "begin passkey signup tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := h.queries.WithTx(tx)

	user, err := qtx.CreateUserWithID(ctx, dbgen.CreateUserWithIDParams{
		ID:    userID,
		Email: email,
		Name:  pgtype.Text{String: name, Valid: true},
	})
	if isUniqueViolation(err, "email") {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("email already registered"))
	} else if err != nil {
		return nil, internalError(ctx, "create user for passkey", err)
	}
	if _, err := qtx.CreatePasskey(ctx, dbgen.CreatePasskeyParams{
		UserID:       user.ID,
		CredentialID: cred.ID,
		Credential:   record,
		Name:         passkeyName(req.Msg.PasskeyName),
	}); isUniqueViolation(err, "credential_id") {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("this passkey is already registered"))
	} else if err != nil {
		return nil, internalError(ctx, "store passkey", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(ctx, "commit passkey signup", err)
	}

	accessToken, refreshResult, terr := h.issueTokens(ctx, user.ID)
	if terr != nil {
		return nil, terr
	}
	audit.Log(audit.EventLogin, "user_id", user.ID.String(), "email", maskEmail(user.Email), "method", "passkey_signup")

	return connect.NewResponse(&toquiv1.FinishPasskeySignupResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshResult.Token,
		User:         userToProto(&user),
	}), nil
}

func (h *AuthHandler) BeginPasskeyRegistration(ctx context.Context, _ *connect.Request[toquiv1.BeginPasskeyRegistrationRequest]) (*connect.Response[toquiv1.BeginPasskeyRegistrationResponse], error) {
	if h.passkeys == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errPasskeysDisabled)
	}
	userID, ok := auth.UserIDFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}
	pkUser, err := h.loadPasskeyUser(ctx, h.queries, userID)
	if err != nil {
		return nil, internalError(ctx, "load passkey user", err)
	}
	if len(pkUser.Credentials) >= maxPasskeysPerUser {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("passkey limit reached — remove one first"))
	}
	options, session, err := h.passkeys.BeginRegistration(pkUser)
	if err != nil {
		return nil, internalError(ctx, "begin passkey registration", err)
	}
	id, err := h.storeChallenge(ctx, passkeyPurposeRegister, pgtype.UUID{Bytes: userID, Valid: true}, session, "", "")
	if err != nil {
		return nil, internalError(ctx, "store passkey challenge", err)
	}
	return connect.NewResponse(&toquiv1.BeginPasskeyRegistrationResponse{CeremonyId: id.String(), OptionsJson: options}), nil
}

func (h *AuthHandler) FinishPasskeyRegistration(ctx context.Context, req *connect.Request[toquiv1.FinishPasskeyRegistrationRequest]) (*connect.Response[toquiv1.FinishPasskeyRegistrationResponse], error) {
	if h.passkeys == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errPasskeysDisabled)
	}
	userID, ok := auth.UserIDFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}
	ceremonyID, err := uuid.Parse(req.Msg.CeremonyId)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errPasskeyCeremony)
	}
	challenge, err := h.queries.ConsumeWebauthnChallengeForUser(ctx, dbgen.ConsumeWebauthnChallengeForUserParams{
		ID:      ceremonyID,
		Purpose: passkeyPurposeRegister,
		UserID:  pgtype.UUID{Bytes: userID, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errPasskeyCeremony)
	} else if err != nil {
		return nil, internalError(ctx, "consume passkey challenge", err)
	}

	pkUser, err := h.loadPasskeyUser(ctx, h.queries, userID)
	if err != nil {
		return nil, internalError(ctx, "load passkey user", err)
	}
	cred, err := h.passkeys.FinishRegistration(pkUser, challenge.Session, req.Msg.CredentialJson)
	if err != nil {
		slog.InfoContext(ctx, "passkey registration rejected", "detail", auth.PasskeyErrorDetail(err))
		return nil, connect.NewError(connect.CodeInvalidArgument, errPasskeyRejected)
	}
	record, err := json.Marshal(cred)
	if err != nil {
		return nil, internalError(ctx, "encode passkey", err)
	}

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(ctx, "begin passkey registration tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := h.queries.WithTx(tx)

	// The row lock serialises concurrent registrations so the cap holds.
	if _, err := qtx.LockUserForPasskeys(ctx, userID); err != nil {
		return nil, internalError(ctx, "lock user for passkey", err)
	}
	count, err := qtx.CountPasskeysByUser(ctx, userID)
	if err != nil {
		return nil, internalError(ctx, "count passkeys", err)
	}
	if count >= maxPasskeysPerUser {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("passkey limit reached — remove one first"))
	}
	row, err := qtx.CreatePasskey(ctx, dbgen.CreatePasskeyParams{
		UserID:       userID,
		CredentialID: cred.ID,
		Credential:   record,
		Name:         passkeyName(req.Msg.PasskeyName),
	})
	if isUniqueViolation(err, "credential_id") {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("this passkey is already registered"))
	} else if err != nil {
		return nil, internalError(ctx, "store passkey", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(ctx, "commit passkey registration", err)
	}
	audit.Log(audit.EventPasskeyAdd, "user_id", userID.String(), "passkey_id", row.ID.String())

	return connect.NewResponse(&toquiv1.FinishPasskeyRegistrationResponse{Passkey: passkeyToProto(row)}), nil
}

func (h *AuthHandler) ListPasskeys(ctx context.Context, _ *connect.Request[toquiv1.ListPasskeysRequest]) (*connect.Response[toquiv1.ListPasskeysResponse], error) {
	userID, ok := auth.UserIDFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}
	rows, err := h.queries.ListPasskeysByUser(ctx, userID)
	if err != nil {
		return nil, internalError(ctx, "list passkeys", err)
	}
	out := make([]*toquiv1.Passkey, 0, len(rows))
	for _, row := range rows {
		out = append(out, passkeyToProto(row))
	}
	return connect.NewResponse(&toquiv1.ListPasskeysResponse{Passkeys: out}), nil
}

// DeletePasskey refuses to remove the last passkey of an account that has no
// password or Google identity, since there is no email recovery to fall back
// on. A configured OIDC provider does not count: nothing records whether it
// would ever assert this account's email.
func (h *AuthHandler) DeletePasskey(ctx context.Context, req *connect.Request[toquiv1.DeletePasskeyRequest]) (*connect.Response[toquiv1.DeletePasskeyResponse], error) {
	userID, ok := auth.UserIDFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}
	passkeyID, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid passkey id"))
	}

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(ctx, "begin passkey delete tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := h.queries.WithTx(tx)

	account, err := qtx.LockUserForPasskeys(ctx, userID)
	if err != nil {
		return nil, internalError(ctx, "lock user for passkey", err)
	}
	deleted, err := qtx.DeletePasskey(ctx, dbgen.DeletePasskeyParams{ID: passkeyID, UserID: userID})
	if err != nil {
		return nil, internalError(ctx, "delete passkey", err)
	}
	if deleted == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("passkey not found"))
	}
	remaining, err := qtx.CountPasskeysByUser(ctx, userID)
	if err != nil {
		return nil, internalError(ctx, "count passkeys", err)
	}
	otherSignIn := account.HasPassword || (account.HasGoogle && h.googleOAuthEnabled)
	if remaining == 0 && !otherSignIn {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the last passkey cannot be removed from an account that has no password"))
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(ctx, "commit passkey delete", err)
	}
	audit.Log(audit.EventPasskeyRemove, "user_id", userID.String(), "passkey_id", passkeyID.String())

	return connect.NewResponse(&toquiv1.DeletePasskeyResponse{}), nil
}
