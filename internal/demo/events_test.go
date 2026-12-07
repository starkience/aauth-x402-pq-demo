package demo

import (
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/crypto"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"
)

// runEvents runs a stub purchase with an Events collector.
func runEvents(t *testing.T, approve Approver) (*Result, []Event) {
	t.Helper()
	f := &StubFacilitator{Network: network, Asset: usdc}
	fs := httptest.NewServer(f)
	t.Cleanup(fs.Close)
	k, _ := crypto.GenerateKey()
	signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var evs []Event
	res, err := Run(context.Background(), Config{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Network: network, FacilitatorURL: fs.URL, PayTo: payTo, Price: "$0.001",
		Payer: signer, Approve: approve, Chain: f.Chain,
		Events: func(e Event) { mu.Lock(); evs = append(evs, e); mu.Unlock() },
	})
	if err != nil && res == nil {
		t.Fatal(err)
	}
	return res, evs
}

func TestEventsCoverPurchase(t *testing.T) {
	res, evs := runEvents(t, approveAll)
	if res == nil || res.Package == nil {
		t.Fatal("no package")
	}
	type want struct {
		name string
		ok   func(Event) bool
	}
	wants := []want{
		{"agent provider issues agent token", func(e Event) bool {
			return e.Kind == "response" && e.Party == "agent-provider" && e.Status == 200 && strings.Contains(string(e.Body), `"agent_token"`)
		}},
		{"seller 401", func(e Event) bool { return e.Kind == "response" && e.Party == "seller" && e.Status == 401 }},
		{"person token", func(e Event) bool {
			return e.Kind == "response" && e.Party == "person-server" && strings.HasSuffix(urlPath(e.URL), "/ps/person")
		}},
		{"seller 402", func(e Event) bool {
			return e.Kind == "response" && e.Party == "seller" && e.Status == 402 &&
				e.Header.Get("AAuth-Requirement") != "" && e.Header.Get("PAYMENT-REQUIRED") != ""
		}},
		{"approval", func(e Event) bool {
			return e.Kind == "approval" && e.Purchase != nil && e.Purchase.Terms.Amount == "1000"
		}},
		{"auth token", func(e Event) bool {
			return e.Kind == "response" && e.Party == "person-server" && strings.HasSuffix(urlPath(e.URL), "/ps/token")
		}},
		{"payment", func(e Event) bool {
			return e.Kind == "payment" && e.Paid != nil && strings.EqualFold(e.Paid.Nonce, res.Package.Nonce.Nonce)
		}},
		{"paid request", func(e Event) bool {
			return e.Kind == "request" && e.Party == "seller" && e.Header.Get("PAYMENT-SIGNATURE") != ""
		}},
		{"seller 200", func(e Event) bool {
			return e.Kind == "response" && e.Party == "seller" && e.Status == 200 && e.Header.Get("PAYMENT-RESPONSE") != "" &&
				e.ReqBytes > 0 && e.ResBytes > 0
		}},
	}
	i := 0
	for _, e := range evs {
		if i < len(wants) && wants[i].ok(e) {
			i++
		}
	}
	if i < len(wants) {
		for _, e := range evs {
			t.Logf("%s %s %s %d", e.Kind, e.Party, e.URL, e.Status)
		}
		t.Fatalf("missing in order: %s", wants[i].name)
	}
	for _, e := range evs {
		if strings.Contains(e.URL, "/.well-known/") || strings.HasSuffix(urlPath(e.URL), "jwks.json") {
			t.Errorf("metadata fetch emitted: %s", e.URL)
		}
	}
}

func TestNoEventsUnchanged(t *testing.T) {
	purchaseVerifies(t, aauth.AlgEd25519)
}

func urlPath(u string) string {
	r, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return u
	}
	return r.URL.Path
}
