package trip

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func TestAuthorize(t *testing.T) {
	owner, tripID := uuid.New(), uuid.New()

	for _, tc := range []struct {
		name     string
		who      string // owner, editor, viewer, or stranger
		need     Role
		wantRole Role
		wantErr  error
	}{
		{"owner may do the owner's things", "owner", RoleOwner, RoleOwner, nil},
		{"editor may edit", "editor", RoleEditor, RoleEditor, nil},
		{"editor may read", "editor", RoleViewer, RoleEditor, nil},
		{"viewer may read", "viewer", RoleViewer, RoleViewer, nil},
		{"editor is not the owner", "editor", RoleOwner, RoleEditor, ErrNotOwner},
		{"viewer is not the owner", "viewer", RoleOwner, RoleViewer, ErrNotOwner},
		{"viewer is not an editor", "viewer", RoleEditor, RoleViewer, ErrNotOwnerOrEditor},
		{"stranger asking to read", "stranger", RoleViewer, 0, ErrTripNotFound},
		{"stranger asking to edit", "stranger", RoleEditor, 0, ErrTripNotFound},
		{"stranger asking as owner", "stranger", RoleOwner, 0, ErrTripNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := uuid.New()
			if tc.who == "owner" {
				caller = owner
			}
			q := &stubQueries{tb: t,
				getTripByIDOrCollaboratorFn: func(_ context.Context, arg dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
					if arg.ID != tripID || arg.UserID != caller {
						t.Errorf("looked up trip %s for %s, want %s for %s", arg.ID, arg.UserID, tripID, caller)
					}
					if tc.who == "stranger" {
						return dbgen.Trip{}, pgx.ErrNoRows
					}
					return dbgen.Trip{ID: tripID, UserID: owner}, nil
				},
				isAcceptedCollaboratorFn: func(_ context.Context, arg dbgen.IsAcceptedCollaboratorWithRoleParams) (bool, error) {
					if tc.who == "owner" {
						t.Error("the owner's role was looked up among collaborators")
					}
					return tc.who == "editor" && arg.Role == "editor", nil
				},
			}
			got, role, err := newTestService(t, q).Authorize(context.Background(), caller, tripID, tc.need)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if role != tc.wantRole {
				t.Errorf("role = %d, want %d", role, tc.wantRole)
			}
			if (got != nil) != (tc.wantErr == nil) {
				t.Errorf("trip returned = %v, want it only when allowed", got != nil)
			}
		})
	}
}

// A database failure must not read as "no such trip": that would turn an
// outage into a confident 404.
func TestAuthorize_DatabaseFailureIsNotADenial(t *testing.T) {
	boom := errors.New("connection reset")
	owner := uuid.New()

	lookupFails := &stubQueries{tb: t,
		getTripByIDOrCollaboratorFn: func(context.Context, dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
			return dbgen.Trip{}, boom
		},
	}
	roleFails := &stubQueries{tb: t,
		getTripByIDOrCollaboratorFn: func(context.Context, dbgen.GetTripByIDOrCollaboratorParams) (dbgen.Trip, error) {
			return dbgen.Trip{UserID: owner}, nil
		},
		isAcceptedCollaboratorFn: func(context.Context, dbgen.IsAcceptedCollaboratorWithRoleParams) (bool, error) {
			return false, boom
		},
	}
	for name, q := range map[string]*stubQueries{"trip lookup": lookupFails, "role lookup": roleFails} {
		_, _, err := newTestService(t, q).Authorize(context.Background(), uuid.New(), uuid.New(), RoleViewer)
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want the database error", name, err)
		}
		for _, denial := range []error{ErrTripNotFound, ErrNotOwner, ErrNotOwnerOrEditor} {
			if errors.Is(err, denial) {
				t.Errorf("%s: a database failure was reported as %v", name, denial)
			}
		}
	}
}
