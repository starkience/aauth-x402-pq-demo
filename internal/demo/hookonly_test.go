package demo

import (
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/crypto"
	x402 "github.com/x402-foundation/x402/go/v2"
	x402http "github.com/x402-foundation/x402/go/v2/http"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"
)

var jwtInSigKey = regexp.MustCompile(`jwt="([^"]+)"`)

// exchange is one request the agent's transport sent, with the response.
type exchange struct {
	req    http.Header
	status int
	res    http.Header
}

// recorder records every request and response under aauth-go's Transport.
type recorder struct {
	mu   sync.Mutex
	base http.RoundTripper
	log  []exchange
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := r.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.log = append(r.log, exchange{req.Header.Clone(), res.StatusCode, res.Header.Clone()})
	r.mu.Unlock()
	return res, nil
}

// TestPaymentHookAloneCannotPayX402 runs the purchase with aauth-go's
// payment hook only (Transport.Payment), without this demo's payer under
// the transport, against the same x402 v2 seller. It records what the hook
// receives and what aauth-go sends on the retry.
//
// It documents, against upstream aauth-go ae3796e and x402 Go SDK v2.33.0:
//   - the 402 carries the x402 offer in the PAYMENT-REQUIRED header;
//   - the hook's PaymentRequiredError has no such header, and x402's own
//     parser cannot find an offer in what the hook receives;
//   - the retry aauth-go sends after Settle carries the auth token but no
//     payment header;
//   - the seller answers 402 again, and nothing settles.
func TestPaymentHookAloneCannotPayX402(t *testing.T) {
	f := &StubFacilitator{Network: network, Asset: usdc}
	fs := httptest.NewServer(f)
	t.Cleanup(fs.Close)
	k, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Network: network, FacilitatorURL: fs.URL, PayTo: payTo, Price: "$0.001",
		Payer: signer, Approve: approveAll, Chain: f.Chain,
	}
	ctx := context.Background()
	psSrv, err := startPersonServer(cfg, aauth.AlgEd25519)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(psSrv.Close)
	s, sellerSrv, err := startSeller(cfg, aauth.AlgEd25519, psSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sellerSrv.Close)
	ag, err := newAgent(ctx, cfg, psSrv.URL, sellerSrv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	// Replace the demo's payer with a plain recorder: aauth-go's hook is
	// the only payment path left.
	tr := ag.transport.(*aauth.Transport)
	rec := &recorder{base: http.DefaultTransport}
	tr.Base = rec
	var seen []*aauth.PaymentRequiredError
	tr.Payment = aauth.PaymentHandlerFunc(func(_ context.Context, p *aauth.PaymentRequiredError) error {
		seen = append(seen, p)
		return nil // a real handler would pay here, but has no way to attach the payment
	})

	res, err := (&http.Client{Transport: tr}).Get(s.URL + "/item")
	if err != nil {
		t.Fatalf("GET /item: %v", err)
	}
	_ = res.Body.Close()

	// 1. The seller's 402 carries the x402 offer in PAYMENT-REQUIRED.
	var first402 *exchange
	for i := range rec.log {
		if rec.log[i].status == http.StatusPaymentRequired {
			first402 = &rec.log[i]
			break
		}
	}
	if first402 == nil {
		t.Fatal("seller never answered 402")
	}
	if first402.res.Get("PAYMENT-REQUIRED") == "" {
		t.Fatal("402 has no PAYMENT-REQUIRED header")
	}
	if first402.res.Get(aauth.HeaderRequirement) == "" {
		t.Fatal("402 has no AAuth-Requirement")
	}

	// 2. The hook was called, but what it receives holds no x402 offer.
	if len(seen) == 0 {
		t.Fatal("aauth-go never called the payment hook")
	}
	p := seen[0]
	parser := x402http.Newx402HTTPClient(x402.Newx402Client())
	if _, err := parser.GetPaymentRequiredResponse(map[string]string{"Content-Type": p.ContentType}, p.Body); err == nil {
		t.Fatal("x402 found an offer in what the hook receives; expected none")
	}
	t.Logf("hook received: Server=%q Location=%q Requirement=%v Challenges=%v ContentType=%q Body=%q",
		p.Server, p.Location, p.Requirement != nil, p.Challenges, p.ContentType, p.Body)

	// 3. aauth-go did get the person's approval: the retry presents an
	// auth token. But no request it sent carries a payment.
	var authOnRetry bool
	for _, e := range rec.log {
		if m := jwtInSigKey.FindStringSubmatch(e.req.Get("Signature-Key")); m != nil {
			if typ, err := aauth.TokenType(m[1]); err == nil && typ == aauth.TypAuth {
				authOnRetry = true
			}
		}
	}
	if !authOnRetry {
		t.Fatal("no retry presented an auth token")
	}
	for i, e := range rec.log {
		if e.req.Get("PAYMENT-SIGNATURE") != "" || e.req.Get("X-PAYMENT") != "" {
			t.Fatalf("request %d carries a payment header", i)
		}
	}

	// 4. The seller keeps asking for payment, and nothing settles.
	if res.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("final status = %d, want 402", res.StatusCode)
	}
	if len(f.Settled) != 0 {
		t.Fatalf("%d payments settled, want 0", len(f.Settled))
	}
	statuses := make([]int, len(rec.log))
	for i, e := range rec.log {
		statuses[i] = e.status
	}
	t.Logf("hook calls: %d; statuses the agent saw: %v", len(seen), statuses)
}
