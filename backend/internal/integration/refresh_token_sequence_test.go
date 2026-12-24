//go:build integration

package integration

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
)

// TestRefreshSequences presents a family's tokens in random order, singly and
// together, with time passing and sign-outs between, against a model of what
// each may do. At most one token of the family is ever live.
func TestRefreshSequences(t *testing.T) {
	for seed := range uint64(25) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			r := newRefreshRig(t)
			rng := rand.New(rand.NewPCG(seed, 0))

			tokens := map[string]string{r.first.JTI: r.first.Token}
			order := []string{r.first.JTI}
			spent := map[string]time.Duration{}
			live := r.first.JTI // "" once the family is revoked

			for step := range 60 {
				what := ""
				switch p := rng.IntN(100); {
				case p < 35:
					// Steps that never add up to near 30s, which the test's own running time could tip over.
					by := time.Duration(1+rng.IntN(5)) * 4 * time.Second
					what = fmt.Sprintf("%v pass", by)
					r.age(t, by)
					for jti := range spent {
						spent[jti] += by
					}
				case p < 37:
					jti := order[rng.IntN(len(order))]
					what = "sign out with " + jti
					r.signOut(t, tokens[jti])
					live = ""
				default:
					// Mostly recent tokens, as only those are near their window.
					back := min(rng.IntN(4)*rng.IntN(3), len(order)-1)
					jti := order[len(order)-1-back]
					n := 1 + rng.IntN(3)
					what = fmt.Sprintf("%d present token %d of %d", n, len(order)-back, len(order))
					age, rotated := spent[jti]
					allowed := live != "" && (!rotated || age < 30*time.Second)
					successors, refused := r.refreshTogether(tokens[jti], n)
					if allowed != (len(refused) == 0) || allowed != (len(successors) == n) {
						t.Fatalf("step %d, %s: %d answered, %d refused, want allowed=%v", step, what, len(successors), len(refused), allowed)
					}
					if !allowed {
						live = ""
						break
					}
					if !rotated {
						spent[jti] = 0
						live = r.jti(t, successors[0])
						tokens[live] = successors[0]
						order = append(order, live)
					}
					for _, token := range successors {
						if got := r.jti(t, token); got != live {
							t.Fatalf("step %d, %s: got %s, want the live token %s", step, what, got, live)
						}
					}
				}
				want := 1
				if live == "" {
					want = 0
				}
				if got, _ := r.rows(t); got != want {
					t.Fatalf("step %d, %s: %d live tokens, want %d", step, what, got, want)
				}
			}
		})
	}
}
