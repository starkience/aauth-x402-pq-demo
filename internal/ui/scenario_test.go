package ui

import (
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
)

func scenario(name string) map[string]any {
	m := maps.Clone(mlDSAEverywhere)
	m["scenario"] = name
	return m
}

// lastState is the final state the run sent for step n.
func lastState(steps []Step, n int) (Step, bool) {
	var out Step
	found := false
	for _, s := range steps {
		if s.N == n {
			out, found = s, true
		}
	}
	return out, found
}

func TestScenarioPolicyPaysWithoutPrompt(t *testing.T) {
	srv := newTestServer(t, Options{})
	next := stream(t, srv.URL, startRun(t, srv.URL, scenario(scPolicy)))
	d, steps := untilDone(t, next)
	if !d.Paid {
		t.Fatalf("policy run not paid: %+v", d)
	}
	for _, s := range steps {
		if s.N == 5 && s.State == "waiting" {
			t.Fatal("policy run asked the person")
		}
	}
	if s, ok := lastState(steps, 5); !ok || s.State != "done" || !strings.Contains(s.Explain, "rule") {
		t.Fatalf("step 5: %+v", s)
	}
}

func TestScenarioOverLimitRefusedAtStep5(t *testing.T) {
	srv := newTestServer(t, Options{})
	d, steps := untilDone(t, stream(t, srv.URL, startRun(t, srv.URL, scenario(scOverLimit))))
	if d.Paid || !strings.Contains(d.Reason, "over your spending limit") {
		t.Fatalf("done: %+v", d)
	}
	if s, ok := lastState(steps, 5); !ok || s.State != "refused" || !strings.Contains(s.Explain, "0.0005 USDC") {
		t.Fatalf("step 5: %+v", s)
	}
	if _, ok := lastState(steps, 7); ok {
		t.Fatal("a payment was signed after the refusal")
	}
}

func TestScenarioDeclineWithoutClick(t *testing.T) {
	srv := newTestServer(t, Options{})
	d, steps := untilDone(t, stream(t, srv.URL, startRun(t, srv.URL, scenario(scDecline))))
	if d.Paid || !strings.Contains(d.Reason, "declined") {
		t.Fatalf("done: %+v", d)
	}
	if s, ok := lastState(steps, 5); !ok || s.State != "refused" {
		t.Fatalf("step 5: %+v", s)
	}
}

func TestScenarioCheatRefusedBeforeSettlement(t *testing.T) {
	srv := newTestServer(t, Options{})
	id := startRun(t, srv.URL, scenario(scCheat))
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	if c := approve(t, srv.URL, id, true); c != http.StatusNoContent {
		t.Fatalf("approval: %d", c)
	}
	d, steps := untilDone(t, next)
	if d.Paid || d.Status != http.StatusForbidden || !strings.Contains(d.Reason, "before settlement") || !strings.Contains(d.Reason, "nonce not bound") {
		t.Fatalf("done: %+v", d)
	}
	s8, ok := lastState(steps, 8)
	if !ok || s8.State != "refused" || !strings.Contains(s8.Explain, "Nothing was settled") {
		t.Fatalf("step 8: %+v", s8)
	}
	if _, ok := lastState(steps, 9); ok {
		t.Fatal("settlement step sent after a refusal")
	}
}

func TestUnknownScenarioRejected(t *testing.T) {
	srv := newTestServer(t, Options{})
	res := post(t, srv.URL+"/api/run", scenario("steal"))
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "unknown scenario") {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}

func TestUSDC(t *testing.T) {
	for units, want := range map[int64]string{500: "0.0005", 10000: "0.01", 1000: "0.001", 1000000: "1", 1500000: "1.5"} {
		if got := usdc(units); got != want {
			t.Errorf("usdc(%d) = %q, want %q", units, got, want)
		}
	}
}
