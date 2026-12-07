package ui

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

// A panic inside one run must not take the server down.
func TestPanicInRunIsContained(t *testing.T) {
	boom := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) { panic("boom") }}
	srv := newTestServer(t, Options{Simulated: boom, MaxRuns: 1})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	next := stream(t, srv.URL, id)
	for {
		ev := next()
		if ev.name == "error" {
			if strings.Contains(ev.data, "boom") {
				t.Fatalf("panic value leaked to the page: %s", ev.data)
			}
			break
		}
		if ev.name == "done" {
			t.Fatal("done after a panic")
		}
	}
	startRun(t, srv.URL, mlDSAEverywhere) // slot freed, server alive
}

func TestSecurityHeaders(t *testing.T) {
	srv := newTestServer(t, Options{})
	for _, p := range []string{"/", "/static/app.js", "/api/config"} {
		res, _ := get(t, srv.URL+p)
		h := res.Header
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", p)
		}
		csp := h.Get("Content-Security-Policy")
		for _, d := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, d) {
				t.Errorf("%s: CSP %q lacks %q", p, csp, d)
			}
		}
		if h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: Referrer-Policy %q", p, h.Get("Referrer-Policy"))
		}
	}
}

// Wrong passcodes are throttled for everyone: brute force stays infeasible.
func TestWrongPasscodeThrottled(t *testing.T) {
	srv := newTestServer(t, Options{Live: stubBackend(t), LivePasscode: "s3cret"})
	try := func(code string) int {
		r := post(t, srv.URL+"/api/run", map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519", "passcode": code})
		r.Body.Close()
		return r.StatusCode
	}
	for i := 0; i < wrongPasscodeLimit; i++ {
		if c := try("wrong"); c != http.StatusForbidden {
			t.Fatalf("attempt %d: %d, want 403", i+1, c)
		}
	}
	if c := try("wrong"); c != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d, want 429", c)
	}
	if c := try("s3cret"); c != http.StatusTooManyRequests {
		t.Fatalf("right passcode during lockout: %d, want 429", c)
	}
}

// A live run that fails before anything is sent does not use up the cap.
func TestPrepareFailureRefundsCap(t *testing.T) {
	var n atomic.Int32
	flaky := stubBackend(t)
	flaky.Prepare = func(context.Context) (demo.Config, func(), error) {
		if n.Add(1) == 1 {
			return demo.Config{}, nil, context.DeadlineExceeded
		}
		return stubConfig(t), func() {}, nil
	}
	srv := newTestServer(t, Options{Live: flaky, LiveDailyCap: 1})
	body := map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519"}
	id := startRun(t, srv.URL, body)
	next := stream(t, srv.URL, id)
	for ev := next(); ev.name != "error"; ev = next() {
	}
	id = startRun(t, srv.URL, body) // still within the cap of 1
	next = stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	untilDone(t, next)
}

// A live run that ends without sending a payment (declined, abandoned)
// gives its slot back: the daily cap counts payments, not clicks.
func TestUnpaidLiveRunRefundsCap(t *testing.T) {
	srv := newTestServer(t, Options{Live: stubBackend(t), LiveDailyCap: 1})
	body := map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519"}
	id := startRun(t, srv.URL, body)
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, false)
	untilDone(t, next)

	id = startRun(t, srv.URL, body) // still within the cap of 1
	next = stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	if d, _ := untilDone(t, next); !d.Paid {
		t.Fatalf("second run: %+v", d)
	}
	res := post(t, srv.URL+"/api/run", body) // a paid run counts
	res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after a paid run: %d, want 429", res.StatusCode)
	}
}
