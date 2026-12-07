package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

// Review finding 1: one run stuck at approval must not keep every newer
// finished run in memory.
func TestPruneSkipsUnfinished(t *testing.T) {
	s := New(Options{Simulated: &Backend{}})
	add := func(fin bool) {
		r := &run{id: newID(), subs: map[chan event]struct{}{}, finished: fin}
		s.runs[r.id] = r
		s.order = append(s.order, r.id)
	}
	add(false) // oldest run, waiting for approval
	for i := 0; i < 40; i++ {
		add(true)
	}
	s.prune()
	if len(s.runs) > keepRuns {
		t.Fatalf("%d runs kept, want at most %d", len(s.runs), keepRuns)
	}
	if _, ok := s.runs[s.order[0]]; !ok || len(s.order) != len(s.runs) {
		t.Fatal("order and runs out of step")
	}
	if s.runs[s.order[0]].finished {
		t.Fatal("the unfinished run was pruned")
	}
}

// Review finding 2: errors must not carry URLs (an RPC URL holds its API key).
func TestErrorsHideURLs(t *testing.T) {
	const leak = `Post "https://rpc.example/v2/SECRETKEY": dial tcp: connection refused`
	prep := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) {
		return demo.Config{}, nil, errors.New(leak)
	}}
	chain := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) {
		cfg := stubConfig(t)
		cfg.Chain = func(context.Context, string) (*evidence.ChainReceipt, error) { return nil, errors.New(leak) }
		return cfg, func() {}, nil
	}}
	for name, b := range map[string]*Backend{"prepare": prep, "chain": chain} {
		t.Run(name, func(t *testing.T) {
			srv := newTestServer(t, Options{Simulated: b})
			id := startRun(t, srv.URL, mlDSAEverywhere)
			next := stream(t, srv.URL, id)
			for {
				ev := next()
				if ev.name == "step" && strings.Contains(ev.data, `"state":"waiting"`) {
					approve(t, srv.URL, id, true)
					continue
				}
				if ev.name == "done" {
					t.Fatalf("done instead of error: %s", ev.data)
				}
				if ev.name == "error" {
					if strings.Contains(ev.data, "SECRETKEY") || strings.Contains(ev.data, "rpc.example") {
						t.Fatalf("error event leaks the URL: %s", ev.data)
					}
					if !strings.Contains(ev.data, "connection refused") {
						t.Fatalf("error event lost the cause: %s", ev.data)
					}
					return
				}
			}
		})
	}
}

// Review findings 3 and 4: a run nobody watches gives its slot back once
// it reaches the approval step, instead of holding it for the whole
// approval timeout; a reload inside the grace period keeps it.
func TestAbandonedRunFreesSlot(t *testing.T) {
	srv := newTestServer(t, Options{MaxRuns: 1, AbandonAfter: 200 * time.Millisecond})
	startRun(t, srv.URL, mlDSAEverywhere) // never watched
	id := waitFree(t, srv.URL)            // the slot comes back; this run takes it

	ctx, cancel := context.WithCancel(context.Background())
	next := streamCtx(t, ctx, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	cancel() // the viewer closes the tab
	waitFree(t, srv.URL)
}

func TestReloadKeepsRun(t *testing.T) {
	srv := newTestServer(t, Options{AbandonAfter: 2 * time.Second})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	ctx, cancel := context.WithCancel(context.Background())
	untilStep(t, streamCtx(t, ctx, srv.URL, id), 5, "waiting")
	cancel()
	time.Sleep(300 * time.Millisecond) // reload
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	if c := approve(t, srv.URL, id, true); c != http.StatusNoContent {
		t.Fatalf("approval after reload: %d", c)
	}
	if d, _ := untilDone(t, next); !d.Paid {
		t.Fatalf("not paid after reload: %+v", d)
	}
}

func waitFree(t *testing.T, base string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res := post(t, base+"/api/run", map[string]any{"mode": "simulated", "token_alg": "Ed25519", "request_alg": "Ed25519"})
		var out struct{ ID string }
		_ = json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		if res.StatusCode == http.StatusCreated {
			return out.ID
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("slot never freed")
	return ""
}

func streamCtx(t *testing.T, ctx context.Context, base, id string) func() sse {
	t.Helper()
	sub, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	return streamWith(t, sub, base, id)
}

// Review finding 5: settlement failing after the payment was sent must say
// so, with the cause, and never "nothing was paid".
func TestSettlementFailure(t *testing.T) {
	b := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) {
		cfg := stubConfig(t)
		f := &demo.StubFacilitator{Network: testNetwork, Asset: testUSDC, FailSettle: "insufficient funds for gas"}
		fs := httptest.NewServer(f)
		cfg.FacilitatorURL, cfg.Chain = fs.URL, f.Chain
		return cfg, fs.Close, nil
	}}
	srv := newTestServer(t, Options{Simulated: b})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	d, steps := untilDone(t, next)
	if d.Paid {
		t.Fatal("reported paid")
	}
	low := strings.ToLower(d.Reason)
	if strings.Contains(low, "nothing was paid") || !strings.Contains(low, "settlement") {
		t.Fatalf("reason %q", d.Reason)
	}
	for _, s := range steps {
		if s.N == 8 && strings.Contains(s.Explain, "Nothing was settled") {
			t.Fatalf("step 8 claims nothing was settled: %s", s.Explain)
		}
	}
}

// Review finding 6: the approval window is ApprovalTimeout, not cut short by
// the agent's request timeout.
func TestApprovalOutlivesRequestTimeout(t *testing.T) {
	b := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) {
		cfg := stubConfig(t)
		cfg.RequestTimeout = 150 * time.Millisecond // shorter than the approval window
		return cfg, func() {}, nil
	}}
	srv := newTestServer(t, Options{Simulated: b, ApprovalTimeout: 600 * time.Millisecond})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	d, _ := untilDone(t, stream(t, srv.URL, id))
	want := fmt.Sprintf("no decision within %s", 600*time.Millisecond)
	if !strings.Contains(d.Reason, want) || !strings.Contains(d.Reason, "Nothing was paid") {
		t.Fatalf("reason %q, want %q and Nothing was paid", d.Reason, want)
	}
}
