//go:build integration

package integration

import (
	"sync"
	"testing"
	"time"
)

// refreshTogether presents one token n times at once and returns the
// successors issued and the errors of the rest.
func (r *refreshRig) refreshTogether(token string, n int) (successors []string, refused []error) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := make(chan struct{})
	for range n {
		wg.Go(func() {
			<-start
			next, err := r.refresh(token)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				refused = append(refused, err)
				return
			}
			successors = append(successors, next)
		})
	}
	close(start)
	wg.Wait()
	return successors, refused
}

// One request rotates the token; the others are inside the window and get the
// same successor, so it does not matter which tab stores its answer last.
func TestRefreshTokenConcurrentRotation(t *testing.T) {
	r := newRefreshRig(t)
	log := captureAudit(t)
	const n = 8
	successors, refused := r.refreshTogether(r.first.Token, n)
	if len(refused) != 0 {
		t.Fatalf("refused: %v", refused)
	}
	distinct := map[string]bool{}
	for _, token := range successors {
		distinct[r.jti(t, token)] = true
	}
	if len(distinct) != 1 {
		t.Errorf("%d distinct successors, want 1", len(distinct))
	}
	if live, total := r.rows(t); live != 1 || total != 2 {
		t.Errorf("%d live of %d, want 1 of 2", live, total)
	}
	wantAudit(t, log, "auth.token_reuse_in_window", n-1)
}

func TestRefreshTokenConcurrentReuseOutsideWindow(t *testing.T) {
	r := newRefreshRig(t)
	r.mustRefresh(t, r.first.Token)
	r.age(t, 31*time.Second)
	if successors, _ := r.refreshTogether(r.first.Token, 8); len(successors) != 0 {
		t.Fatalf("%d successors issued for a token spent long ago", len(successors))
	}
	r.wantLive(t, 0)
}
