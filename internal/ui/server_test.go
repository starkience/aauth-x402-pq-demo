package ui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

type sse struct {
	name string
	data string
}

func stubBackend(t *testing.T) *Backend {
	return &Backend{
		Prepare: func(context.Context) (demo.Config, func(), error) { return stubConfig(t), func() {}, nil },
		Payer:   "0xpayer", PayTo: testPayTo,
	}
}

func newTestServer(t *testing.T, o Options) *httptest.Server {
	t.Helper()
	if o.Simulated == nil {
		o.Simulated = stubBackend(t)
	}
	srv := httptest.NewServer(New(o).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	res, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func startRun(t *testing.T, base string, body map[string]any) string {
	t.Helper()
	res := post(t, base+"/api/run", body)
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("POST /api/run: %d %s", res.StatusCode, b)
	}
	var out struct{ ID string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.ID) < 16 {
		t.Fatalf("run id %q too short to be unguessable", out.ID)
	}
	return out.ID
}

// stream opens the run's event stream; next() returns the next event.
func stream(t *testing.T, base, id string) func() sse {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return streamWith(t, ctx, base, id)
}

func streamWith(t *testing.T, ctx context.Context, base, id string) func() sse {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/runs/"+id+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type %q", ct)
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	ch := make(chan sse, 64)
	go func() {
		defer close(ch)
		var ev sse
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data += strings.TrimPrefix(line, "data: ")
			case line == "" && ev.name != "":
				ch <- ev
				ev = sse{}
			}
		}
	}()
	return func() sse {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("stream closed")
			}
			return ev
		case <-time.After(20 * time.Second):
			t.Fatal("timeout waiting for an event")
		}
		return sse{}
	}
}

func untilStep(t *testing.T, next func() sse, n int, state string) []Step {
	t.Helper()
	var seen []Step
	for {
		ev := next()
		if ev.name == "error" || ev.name == "done" {
			t.Fatalf("got %s before step %d %s: %s", ev.name, n, state, ev.data)
		}
		var s Step
		_ = json.Unmarshal([]byte(ev.data), &s)
		seen = append(seen, s)
		if s.N == n && s.State == state {
			return seen
		}
	}
}

func untilDone(t *testing.T, next func() sse) (Done, []Step) {
	t.Helper()
	var steps []Step
	for {
		ev := next()
		switch ev.name {
		case "error":
			t.Fatalf("error event: %s", ev.data)
		case "done":
			var d Done
			if err := json.Unmarshal([]byte(ev.data), &d); err != nil {
				t.Fatal(err)
			}
			return d, steps
		case "step":
			var s Step
			_ = json.Unmarshal([]byte(ev.data), &s)
			steps = append(steps, s)
		}
	}
}

func approve(t *testing.T, base, id string, yes bool) int {
	t.Helper()
	res := post(t, base+"/api/runs/"+id+"/approval", map[string]bool{"approve": yes})
	res.Body.Close()
	return res.StatusCode
}

var mlDSAEverywhere = map[string]any{"mode": "simulated", "token_alg": "ML-DSA-65", "request_alg": "ML-DSA-65"}

func TestRunApproveVerified(t *testing.T) {
	srv := newTestServer(t, Options{})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	if c := approve(t, srv.URL, id, true); c != http.StatusNoContent {
		t.Fatalf("approval: %d", c)
	}
	d, steps := untilDone(t, next)
	// A simulated run never reaches the chain: its overall result cannot be
	// "verified"; what it can show is that every off-chain check passed.
	if !d.Paid || d.Report == nil || d.Report.Overall != "indeterminate" || d.Report.OffChain != "verified" || !d.Report.Simulated {
		t.Fatalf("done: overall %q, off-chain %q, simulated %v", d.Report.Overall, d.Report.OffChain, d.Report.Simulated)
	}
	if len(steps) == 0 || steps[len(steps)-1].N != 11 {
		t.Fatalf("step 11 not sent before done")
	}
	res, err := http.Get(srv.URL + "/api/runs/" + id + "/evidence.json")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var pkg struct{ Format string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&pkg) != nil || pkg.Format != "aauth-x402-evidence/v1" {
		t.Fatalf("evidence.json: %d %q", res.StatusCode, pkg.Format)
	}
}

func TestRunDecline(t *testing.T) {
	srv := newTestServer(t, Options{})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, false)
	d, _ := untilDone(t, next)
	if d.Paid || d.Reason == "" {
		t.Fatalf("done: %+v", d)
	}
	res, _ := http.Get(srv.URL + "/api/runs/" + id + "/evidence.json")
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("evidence after decline: %d", res.StatusCode)
	}
}

func TestApprovalTimeout(t *testing.T) {
	srv := newTestServer(t, Options{ApprovalTimeout: 100 * time.Millisecond})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	d, _ := untilDone(t, stream(t, srv.URL, id))
	if d.Paid {
		t.Fatal("paid without a decision")
	}
}

func TestBusy(t *testing.T) {
	srv := newTestServer(t, Options{MaxRuns: 1})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	untilStep(t, stream(t, srv.URL, id), 5, "waiting")
	res := post(t, srv.URL+"/api/run", mlDSAEverywhere)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("second run: %d, want 409", res.StatusCode)
	}
	if c := approve(t, srv.URL, "nonexistent00000000000000000000", true); c != http.StatusNotFound {
		t.Fatalf("approval for unknown run: %d", c)
	}
}

func TestReplay(t *testing.T) {
	srv := newTestServer(t, Options{})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	untilStep(t, stream(t, srv.URL, id), 5, "waiting")
	seen := untilStep(t, stream(t, srv.URL, id), 5, "waiting")
	got := map[int]bool{}
	for _, s := range seen {
		got[s.N] = true
	}
	for n := 1; n <= 5; n++ {
		if !got[n] {
			t.Errorf("replay lacks step %d", n)
		}
	}
	approve(t, srv.URL, id, true)
}

func TestLiveUnavailable(t *testing.T) {
	srv := newTestServer(t, Options{})
	res, _ := http.Get(srv.URL + "/api/config")
	var cfg map[string]any
	_ = json.NewDecoder(res.Body).Decode(&cfg)
	res.Body.Close()
	if cfg["live"] != false {
		t.Fatalf("config live = %v", cfg["live"])
	}
	r := post(t, srv.URL+"/api/run", map[string]any{"mode": "live", "token_alg": "ML-DSA-65", "request_alg": "ML-DSA-65"})
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("live without backend: %d", r.StatusCode)
	}
	r = post(t, srv.URL+"/api/run", map[string]any{"mode": "simulated", "token_alg": "RS256", "request_alg": "Ed25519"})
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown alg: %d", r.StatusCode)
	}
}

func TestBackendError(t *testing.T) {
	fail := &Backend{Prepare: func(context.Context) (demo.Config, func(), error) {
		return demo.Config{}, nil, errors.New("rpc unreachable")
	}}
	srv := newTestServer(t, Options{Simulated: fail, MaxRuns: 1})
	id := startRun(t, srv.URL, mlDSAEverywhere)
	next := stream(t, srv.URL, id)
	for {
		ev := next()
		if ev.name == "error" {
			if !strings.Contains(ev.data, "rpc unreachable") {
				t.Fatalf("error event %s", ev.data)
			}
			break
		}
		if ev.name == "done" {
			t.Fatal("done instead of error")
		}
	}
	startRun(t, srv.URL, mlDSAEverywhere) // the failed run no longer counts as active
}

func TestLivePasscodeAndCap(t *testing.T) {
	srv := newTestServer(t, Options{Live: stubBackend(t), LivePasscode: "s3cret", LiveDailyCap: 1})
	live := func(code string) int {
		r := post(t, srv.URL+"/api/run", map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519", "passcode": code})
		r.Body.Close()
		return r.StatusCode
	}
	if c := live("wrong"); c != http.StatusForbidden {
		t.Fatalf("wrong passcode: %d", c)
	}
	id := startRun(t, srv.URL, map[string]any{"mode": "live", "token_alg": "Ed25519", "request_alg": "Ed25519", "passcode": "s3cret"})
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	if d, _ := untilDone(t, next); !d.Paid {
		t.Fatalf("live run: %+v", d)
	}
	if c := live("s3cret"); c != http.StatusTooManyRequests {
		t.Fatalf("over daily cap: %d", c)
	}
	res, _ := http.Get(srv.URL + "/api/config")
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(b), "s3cret") {
		t.Fatal("config leaks the passcode")
	}
}
