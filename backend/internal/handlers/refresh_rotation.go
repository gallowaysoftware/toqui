package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gallowaysoftware/toqui/backend/internal/audit"
	"github.com/gallowaysoftware/toqui/backend/internal/auth"
	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

// refreshReuseWindow is how long after its rotation a refresh token is still
// answered. A page reloaded mid-refresh loses the answer and presents the old
// token again; so does a second tab refreshing at the same moment.
const refreshReuseWindow = 30 * time.Second

// errRefreshRefused means the token no longer opens a session. Any other
// error says nothing about the token, and must not sign its holder out.
var errRefreshRefused = errors.New("refresh token refused")

// rotateRefreshToken exchanges a validated refresh token for a new one in the
// same family, or revokes the family when the token was spent too long ago.
//
// In the window it answers with the family's live token again, not with
// another: two holders of one live token are found out when the second spends
// it, while two live tokens would let a thief and the owner each renew their
// own for ever. Ending the live token in favour of a new one would sign out
// tabs that store their answers in the other order.
func rotateRefreshToken(ctx context.Context, pool *pgxpool.Pool, authSvc *auth.Service, claims *auth.RefreshTokenClaims, ip string) (*dbgen.User, *auth.RefreshTokenResult, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := dbgen.New(tx)

	family := claims.Family
	var live *dbgen.RefreshToken
	// Tokens from before rotation have no JTI and no row: accepted, not rotated.
	if claims.JTI != "" {
		if err := qtx.LockRefreshTokenFamily(ctx, claims.Family); err != nil {
			return nil, nil, fmt.Errorf("lock family: %w", err)
		}
		row, err := qtx.GetRefreshTokenByJTIForUpdate(ctx, dbgen.GetRefreshTokenByJTIForUpdateParams{
			Jti:           claims.JTI,
			WindowSeconds: refreshReuseWindow.Seconds(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("refresh token JTI not found in database", "jti", claims.JTI)
			return nil, nil, errRefreshRefused
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get token: %w", err)
		}
		family = row.RefreshToken.Family

		switch {
		case !row.RefreshToken.Revoked:
			if err := qtx.RotateRefreshToken(ctx, claims.JTI); err != nil {
				return nil, nil, fmt.Errorf("rotate token: %w", err)
			}
		case row.RecentlyRotated:
			token, err := qtx.GetLiveRefreshTokenInFamily(ctx, family)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil, errRefreshRefused
			}
			if err != nil {
				return nil, nil, fmt.Errorf("get live token: %w", err)
			}
			live = &token
		default:
			audit.Log(audit.EventTokenReuse,
				"user_id", claims.UserID.String(),
				"jti", claims.JTI,
				"family", family.String(),
				"ip", ip,
			)
			err := qtx.RevokeRefreshTokenFamily(ctx, family)
			if err == nil {
				err = tx.Commit(ctx)
			}
			if err != nil {
				slog.Error("failed to revoke token family on reuse detection",
					"error", err,
					"family", family.String(),
					"jti", claims.JTI,
				)
			}
			return nil, nil, errRefreshRefused
		}
	}

	user, err := qtx.GetUserByID(ctx, claims.UserID)
	if err != nil {
		return nil, nil, fmt.Errorf("get user: %w", err)
	}
	if live != nil {
		result, err := authSvc.SignRefreshToken(user.ID, family, live.Jti, live.ExpiresAt)
		if err != nil {
			return nil, nil, fmt.Errorf("sign live token: %w", err)
		}
		audit.Log(audit.EventTokenReuseInWindow,
			"user_id", claims.UserID.String(),
			"jti", claims.JTI,
			"family", family.String(),
			"ip", ip,
		)
		return &user, result, nil
	}

	result, err := authSvc.GenerateRefreshToken(user.ID, family)
	if err != nil {
		return nil, nil, fmt.Errorf("generate token: %w", err)
	}
	if _, err := qtx.CreateRefreshToken(ctx, dbgen.CreateRefreshTokenParams{
		UserID:    user.ID,
		Jti:       result.JTI,
		Family:    result.Family,
		ExpiresAt: result.ExpiresAt,
	}); err != nil {
		return nil, nil, fmt.Errorf("store token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("commit: %w", err)
	}
	return &user, result, nil
}

func revokeRefreshTokenFamily(ctx context.Context, pool *pgxpool.Pool, family uuid.UUID) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := dbgen.New(tx)
	if err := qtx.LockRefreshTokenFamily(ctx, family); err != nil {
		return fmt.Errorf("lock family: %w", err)
	}
	if err := qtx.RevokeRefreshTokenFamily(ctx, family); err != nil {
		return fmt.Errorf("revoke family: %w", err)
	}
	return tx.Commit(ctx)
}
