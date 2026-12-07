package ui

import (
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/crypto"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

const (
	testNetwork = "eip155:84532"
	testUSDC    = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	testPayTo   = "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2"
)

// stubConfig is a demo.Config wired to an in-process stub facilitator.
func stubConfig(t *testing.T) demo.Config {
	t.Helper()
	f := &demo.StubFacilitator{Network: testNetwork, Asset: testUSDC}
	fs := httptest.NewServer(f)
	t.Cleanup(fs.Close)
	k, _ := crypto.GenerateKey()
	signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
	if err != nil {
		t.Fatal(err)
	}
	return demo.Config{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Network: testNetwork, FacilitatorURL: fs.URL, PayTo: testPayTo, Price: "$0.001",
		Payer: signer, Chain: f.Chain, Simulated: true,
	}
}

// trackRun runs a purchase and feeds every event to a Tracker.
func trackRun(t *testing.T, approve demo.Approver, tokenAlg, requestAlg string) []Step {
	t.Helper()
	cfg := stubConfig(t)
	cfg.Approve, cfg.TokenAlg, cfg.RequestAlg = approve, tokenAlg, requestAlg
	tr := NewTracker()
	var mu sync.Mutex
	var steps []Step
	cfg.Events = func(e demo.Event) {
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, tr.Feed(e)...)
	}
	_, _ = demo.Run(context.Background(), cfg)
	return steps
}

func final(s string) bool { return s == "done" || s == "refused" || s == "failed" }

func lastOf(steps []Step, n int) (Step, bool) {
	var out Step
	found := false
	for _, s := range steps {
		if s.N == n {
			out, found = s, true
		}
	}
	return out, found
}

func TestStepsFromRealRun(t *testing.T) {
	steps := trackRun(t, func(context.Context, demo.Purchase) (bool, string) { return true, "" }, aauth.AlgMLDSA65, aauth.AlgMLDSA65)
	finals := map[int]int{}
	var order []int
	for _, s := range steps {
		if final(s.State) {
			finals[s.N]++
			if finals[s.N] == 1 {
				order = append(order, s.N)
			}
		}
	}
	for n := 1; n <= 10; n++ {
		if finals[n] != 1 {
			t.Errorf("step %d reached a final state %d times", n, finals[n])
		}
		if s, _ := lastOf(steps, n); s.State != "done" {
			t.Errorf("step %d ends %q", n, s.State)
		}
	}
	for i := 1; i < len(order); i++ {
		if order[i] < order[i-1] {
			t.Errorf("steps finished out of order: %v", order)
			break
		}
	}
	if s, _ := lastOf(steps, 7); s.Tag != "our design" {
		t.Errorf("step 7 tag %q", s.Tag)
	}
	for _, n := range []int{1, 3, 6, 10} {
		if s, _ := lastOf(steps, n); s.Tag != "standard" {
			t.Errorf("step %d tag %q", n, s.Tag)
		}
	}
	s6, _ := lastOf(steps, 6)
	a, ok := artifact(s6, "Auth token")
	if !ok || a.Alg != "ML-DSA-65" || a.Class != "post-quantum" {
		t.Errorf("step 6 auth token artifact: %+v", a)
	}
	if sc, _ := a.Claims["scope"].(string); !strings.Contains(sc, "x402:offer:") {
		t.Errorf("auth token scope %q", sc)
	}
	s4, _ := lastOf(steps, 4)
	for _, name := range []string{"Resource token", "PAYMENT-REQUIRED"} {
		if _, ok := artifact(s4, name); !ok {
			t.Errorf("step 4 lacks %s", name)
		}
	}
	s10, _ := lastOf(steps, 10)
	if r, ok := artifact(s10, "Receipt"); !ok || r.Alg != "ML-DSA-65" {
		t.Errorf("step 10 receipt: %+v", r)
	}
	if s8, _ := lastOf(steps, 8); s8.ReqBytes <= 10000 {
		t.Errorf("step 8 request bytes %d, want > 10000", s8.ReqBytes)
	}
	if s9, _ := lastOf(steps, 9); !strings.HasPrefix(s9.Tx, "0x") {
		t.Errorf("step 9 tx %q", s9.Tx)
	}
	for _, s := range steps {
		if s.Title == "" || s.Explain == "" || s.From == "" || s.To == "" {
			t.Errorf("step %d (%s) missing copy or parties: %+v", s.N, s.State, s)
		}
	}
}

func TestStepsDecline(t *testing.T) {
	steps := trackRun(t, func(context.Context, demo.Purchase) (bool, string) { return false, "too expensive" }, aauth.AlgEd25519, aauth.AlgEd25519)
	if s, _ := lastOf(steps, 5); s.State != "refused" {
		t.Errorf("step 5 ends %q, want refused", s.State)
	}
	if _, ok := lastOf(steps, 7); ok {
		t.Error("a payment step appeared after a decline")
	}
}

func TestDecodeJOSE(t *testing.T) {
	if _, _, ok := DecodeJOSE("not.a.jwt"); ok {
		t.Error("decoded a non-JWT")
	}
	if _, _, ok := DecodeJOSE("plain"); ok {
		t.Error("decoded a plain string")
	}
	h, c, ok := DecodeJOSE("eyJhbGciOiJFZERTQSJ9.eyJpc3MiOiJ4In0.c2ln")
	if !ok || h["alg"] != "EdDSA" || c["iss"] != "x" {
		t.Errorf("got %v %v %v", h, c, ok)
	}
}

func artifact(s Step, name string) (Artifact, bool) {
	for _, a := range s.Artifacts {
		if a.Name == name {
			return a, true
		}
	}
	return Artifact{}, false
}
