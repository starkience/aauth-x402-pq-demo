package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

// countingBackend is a stub backend that counts the runs it prepares.
func countingBackend(t *testing.T, n *atomic.Int32) *Backend {
	b := stubBackend(t)
	b.Prepare = func(context.Context) (demo.Config, func(), error) {
		n.Add(1)
		return stubConfig(t), func() {}, nil
	}
	return b
}

func liveRun(fac string) map[string]any {
	return map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519", "facilitator": fac}
}

func TestLiveFacilitatorChoice(t *testing.T) {
	var self, hosted atomic.Int32
	srv := newTestServer(t, Options{Live: countingBackend(t, &self), LiveHosted: countingBackend(t, &hosted)})

	var cfg struct {
		Live         bool     `json:"live"`
		Facilitators []string `json:"live_facilitators"`
	}
	res, _ := http.Get(srv.URL + "/api/config")
	_ = json.NewDecoder(res.Body).Decode(&cfg)
	res.Body.Close()
	if !cfg.Live || len(cfg.Facilitators) != 2 || cfg.Facilitators[0] != "self" || cfg.Facilitators[1] != "hosted" {
		t.Fatalf("config: %+v", cfg)
	}

	for _, fac := range []string{"hosted", "self", ""} {
		id := startRun(t, srv.URL, liveRun(fac))
		next := stream(t, srv.URL, id)
		untilStep(t, next, 5, "waiting")
		approve(t, srv.URL, id, true)
		if d, _ := untilDone(t, next); !d.Paid {
			t.Fatalf("%q: %+v", fac, d)
		}
	}
	if hosted.Load() != 1 || self.Load() != 2 {
		t.Fatalf("prepared: hosted %d, self %d; want 1, 2 (empty means self)", hosted.Load(), self.Load())
	}

	r := post(t, srv.URL+"/api/run", liveRun("elsewhere"))
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown facilitator: %d", r.StatusCode)
	}
}

func TestLiveHostedOnly(t *testing.T) {
	var hosted atomic.Int32
	srv := newTestServer(t, Options{LiveHosted: countingBackend(t, &hosted)})
	var cfg struct {
		Live         bool     `json:"live"`
		Facilitators []string `json:"live_facilitators"`
	}
	res, _ := http.Get(srv.URL + "/api/config")
	_ = json.NewDecoder(res.Body).Decode(&cfg)
	res.Body.Close()
	if !cfg.Live || len(cfg.Facilitators) != 1 || cfg.Facilitators[0] != "hosted" {
		t.Fatalf("config: %+v", cfg)
	}
	r := post(t, srv.URL+"/api/run", liveRun("self"))
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("self without a self-hosted backend: %d", r.StatusCode)
	}
	id := startRun(t, srv.URL, liveRun("")) // empty: the only one there is
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	untilDone(t, next)
	if hosted.Load() != 1 {
		t.Fatalf("hosted prepared %d times", hosted.Load())
	}
}

// x402.org settles each payment on its own (each has its own EIP-3009
// nonce), so hosted live runs may overlap; our own facilitator sends from
// one key, so its runs stay one at a time.
func TestHostedLiveRunsOverlap(t *testing.T) {
	srv := newTestServer(t, Options{Live: stubBackend(t), LiveHosted: stubBackend(t)})
	first := startRun(t, srv.URL, liveRun("hosted"))
	untilStep(t, stream(t, srv.URL, first), 5, "waiting")
	second := startRun(t, srv.URL, liveRun("hosted")) // 201 while the first waits
	untilStep(t, stream(t, srv.URL, second), 5, "waiting")

	res := post(t, srv.URL+"/api/run", liveRun("self"))
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("self run beside hosted runs: %d", res.StatusCode)
	}
	res = post(t, srv.URL+"/api/run", liveRun("self"))
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("second self run: %d, want 409", res.StatusCode)
	}
}
