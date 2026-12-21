package emailimport

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	toquiv1 "github.com/gallowaysoftware/toqui/backend/gen/toqui/v1"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/email"
)

// Outcome is what became of one imported message.
type Outcome int

const (
	// Imported means the booking was ingested.
	Imported Outcome = iota
	// Rejected means the message can never be imported (no sender, unknown
	// sender, nothing parseable); retrying would only re-spend AI calls.
	Rejected
	// Retry means a transient failure (DB, AI provider); try again later.
	Retry
)

// Importer routes one raw message to its sender's Toqui account and ingests
// it through the IngestEmail pipeline. The IMAP poller and the Resend
// webhook share it.
type Importer struct {
	users    userLookup
	ingester emailIngester
}

// NewImporter builds an Importer.
func NewImporter(users userLookup, ingester emailIngester) *Importer {
	return &Importer{users: users, ingester: ingester}
}

// Import matches raw's From address to an account and ingests it as that
// user.
func (im *Importer) Import(ctx context.Context, raw []byte) Outcome {
	parsed := email.Parse(string(raw))
	if parsed.FromAddress == "" {
		slog.Warn("email import: message has no From address, skipping")
		return Rejected
	}

	user, err := im.users.GetUserByEmail(ctx, parsed.FromAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Info("email import: sender is not a Toqui user, skipping", "from", pseudonymize(parsed.FromAddress))
		return Rejected
	}
	if err != nil {
		slog.Error("email import: user lookup failed", "error", err)
		return Retry
	}

	authCtx := auth.ContextWithUserID(ctx, user.ID)
	_, err = im.ingester.IngestEmail(authCtx, connect.NewRequest(&toquiv1.IngestEmailRequest{
		RawEmail: string(raw),
	}))
	if err == nil {
		slog.Info("email import: imported booking from forwarded email", "user_id", user.ID)
		return Imported
	}

	switch connect.CodeOf(err) {
	case connect.CodeInvalidArgument, connect.CodePermissionDenied:
		slog.Warn("email import: message rejected", "user_id", user.ID, "code", connect.CodeOf(err).String())
		return Rejected
	default:
		slog.Error("email import: ingest failed (transient), will retry", "user_id", user.ID, "error", err)
		return Retry
	}
}
