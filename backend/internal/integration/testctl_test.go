//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/gallowaysoftware/toqui/backend/internal/auth"
)

// testctl writes straight to the users table and signs its own token, so it
// breaks silently when the schema or the token's required claims move on.
func TestTestctl_CreateUserMakesAnAccountItsTokenOpens(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const secret = "testctl-integration-secret"

	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, "go", append([]string{"run", "./cmd/testctl"}, args...)...)
		cmd.Dir = "../.."
		cmd.Env = append(os.Environ(), "JWT_SECRET="+secret, "TARGET_ENV=local")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("testctl %v: %v\n%s", args, err, stderr.String())
		}
		return stdout.Bytes()
	}

	t.Cleanup(func() {
		_, _ = env.Pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", "persona@toqui-test.local")
	})
	var created struct {
		UserID string `json:"user_id"`
		Token  string `json:"token"`
	}
	out := run("create-user", "--name", "Persona", "--email", "persona@toqui-test.local", "--ttl", "5m")
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("create-user output is not JSON: %v\n%s", err, out)
	}

	subject, err := auth.NewService("", "", "", secret).ValidateToken(created.Token)
	if err != nil {
		t.Fatalf("the server would refuse testctl's token: %v", err)
	}
	if subject.String() != created.UserID {
		t.Errorf("token is for %s, account is %s", subject, created.UserID)
	}
	var email string
	if err := env.Pool.QueryRow(ctx, "SELECT email FROM users WHERE id = $1", created.UserID).Scan(&email); err != nil {
		t.Fatalf("account not stored: %v", err)
	}
	if email != "persona@toqui-test.local" {
		t.Errorf("stored email = %q", email)
	}

	run("cleanup-user", "--user-id", created.UserID)
	var left int
	if err := env.Pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE id = $1", created.UserID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("cleanup-user left the account behind")
	}
}
