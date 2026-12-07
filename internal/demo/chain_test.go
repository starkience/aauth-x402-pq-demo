package demo

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/crypto"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

// runWith runs a stub purchase after edit has adjusted the config.
func runWith(t *testing.T, ctx context.Context, edit func(*Config, *StubFacilitator)) (*Result, error) {
	t.Helper()
	f := &StubFacilitator{Network: network, Asset: usdc}
	fs := httptest.NewServer(f)
	t.Cleanup(fs.Close)
	k, _ := crypto.GenerateKey()
	signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Network: network, FacilitatorURL: fs.URL, PayTo: payTo, Price: "$0.001",
		Payer: signer, Approve: approveAll, Chain: f.Chain,
	}
	edit(&cfg, f)
	return Run(ctx, cfg)
}

// A simulated run's package says so, and the checker does not call it
// verified: the signatures and the binding still verify, the chain part is
// indeterminate.
func TestSimulatedRunNotVerified(t *testing.T) {
	res, err := runWith(t, context.Background(), func(c *Config, _ *StubFacilitator) { c.Simulated = true })
	if err != nil || res.Package == nil {
		t.Fatalf("run: %v", err)
	}
	p := pkgCopy(t, res.Package)
	if !p.Simulated {
		t.Fatal("package not marked simulated")
	}
	rep := checker.Check(context.Background(), p, checker.Options{})
	for _, r := range rep.Results {
		t.Logf("%-13s %s: %s", r.Outcome, r.Check, r.Detail)
	}
	if rep.Overall != checker.Indeterminate || rep.OffChain != checker.Verified || !rep.Simulated || rep.ChainSource != checker.ChainSimulated {
		t.Fatalf("overall %s, off-chain %s, simulated %v, chain source %q", rep.Overall, rep.OffChain, rep.Simulated, rep.ChainSource)
	}
	chain := 0
	for _, r := range rep.Results {
		if checker.IsChainCheck(r.Check) {
			chain++
			if r.Outcome != checker.Indeterminate || !strings.Contains(r.Detail, "simulated run: transaction made up") {
				t.Errorf("%s %s: %s", r.Outcome, r.Check, r.Detail)
			}
		} else if r.Outcome != checker.Verified {
			t.Errorf("%s %s: %s", r.Outcome, r.Check, r.Detail)
		}
	}
	if chain == 0 {
		t.Fatal("no chain check")
	}
}

// Offline, a live package still verifies, and the report says the chain
// receipt was taken from the package.
func TestOfflineSaysReceiptNotRefetched(t *testing.T) {
	res, err := runWith(t, context.Background(), func(*Config, *StubFacilitator) {})
	if err != nil || res.Package == nil {
		t.Fatalf("run: %v", err)
	}
	rep := checker.Check(context.Background(), pkgCopy(t, res.Package), checker.Options{})
	if rep.Overall != checker.Verified || rep.ChainSource != checker.ChainFromPackage || rep.Simulated {
		t.Fatalf("overall %s, chain source %q, simulated %v", rep.Overall, rep.ChainSource, rep.Simulated)
	}
	found := false
	for _, n := range rep.Notes {
		found = found || strings.Contains(n, "chain receipt taken from the package, not re-fetched")
	}
	if !found {
		t.Fatalf("notes %q", rep.Notes)
	}
}

func fastRetry(t *testing.T, total time.Duration) {
	old := chainRetry
	chainRetry = retryPolicy{first: time.Millisecond, max: 5 * time.Millisecond, total: total}
	t.Cleanup(func() { chainRetry = old })
}

// The RPC may lag the facilitator: the receipt is fetched again.
func TestChainReceiptRetried(t *testing.T) {
	fastRetry(t, 5*time.Second)
	var calls atomic.Int32
	res, err := runWith(t, context.Background(), func(c *Config, f *StubFacilitator) {
		c.Chain = func(ctx context.Context, tx string) (*evidence.ChainReceipt, error) {
			if calls.Add(1) < 3 {
				return nil, ethereum.NotFound
			}
			return f.Chain(ctx, tx)
		}
	})
	if err != nil || res.Package == nil || res.Package.Chain == nil {
		t.Fatalf("run: %v", err)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("%d fetches, want 3", n)
	}
}

// Still no receipt: the error names the transaction, which did settle.
func TestChainReceiptGivesUpWithTx(t *testing.T) {
	fastRetry(t, 50*time.Millisecond)
	var calls atomic.Int32
	res, err := runWith(t, context.Background(), func(c *Config, _ *StubFacilitator) {
		c.Chain = func(context.Context, string) (*evidence.ChainReceipt, error) {
			calls.Add(1)
			return nil, ethereum.NotFound
		}
	})
	var ce *ChainReceiptError
	if !errors.As(err, &ce) || ce.Tx == "" || !strings.Contains(err.Error(), ce.Tx) {
		t.Fatalf("err %v", err)
	}
	if res == nil || res.Status != 200 {
		t.Fatalf("result %+v", res)
	}
	if calls.Load() < 2 {
		t.Fatalf("%d fetches, want retries", calls.Load())
	}
}

// Retrying stops when the run's context ends.
func TestFetchChainHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	start := time.Now()
	_, err := fetchChain(ctx, func(context.Context, string) (*evidence.ChainReceipt, error) {
		if calls.Add(1) == 1 {
			cancel()
		}
		return nil, ethereum.NotFound
	}, "0xabc")
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err %v after %s", err, time.Since(start))
	}
	if !strings.Contains(err.Error(), "0xabc") {
		t.Fatalf("err %v does not name the tx", err)
	}
}

// Any other error is not the RPC lagging: no retry, but the error still
// names the transaction.
func TestFetchChainOtherErrorNotRetried(t *testing.T) {
	var calls atomic.Int32
	_, err := fetchChain(context.Background(), func(context.Context, string) (*evidence.ChainReceipt, error) {
		calls.Add(1)
		return nil, errors.New("connection refused")
	}, "0xabc")
	var ce *ChainReceiptError
	if !errors.As(err, &ce) || ce.Tx != "0xabc" || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}
