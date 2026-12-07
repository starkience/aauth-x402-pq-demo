package binding

import (
	"strings"
	"testing"

	"github.com/x402-foundation/x402/go/v2/types"
)

func offer() types.PaymentRequirements {
	return types.PaymentRequirements{
		Scheme: "exact", Network: "eip155:84532", Asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		Amount: "1000", PayTo: "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2", MaxTimeoutSeconds: 300,
		Extra: map[string]any{"name": "USDC", "version": "2"},
	}
}

func TestOfferDigestStableAndSensitive(t *testing.T) {
	a, err := OfferDigest(offer())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := OfferDigest(offer())
	if a != b {
		t.Fatal("digest not deterministic")
	}
	for name, mut := range map[string]func(*types.PaymentRequirements){
		"amount": func(o *types.PaymentRequirements) { o.Amount = "1001" },
		"payTo":  func(o *types.PaymentRequirements) { o.PayTo = "0x0000000000000000000000000000000000000001" },
		"asset":  func(o *types.PaymentRequirements) { o.Asset = "0x0000000000000000000000000000000000000002" },
		"extra":  func(o *types.PaymentRequirements) { o.Extra["version"] = "1" },
	} {
		o := offer()
		o.Extra = map[string]any{"name": "USDC", "version": "2"}
		mut(&o)
		if d, _ := OfferDigest(o); d == a {
			t.Errorf("%s change did not change the digest", name)
		}
	}
}

func TestScopeCarriesOffer(t *testing.T) {
	d, _ := OfferDigest(offer())
	terms, err := ParseScope(Scope(offer(), d))
	if err != nil {
		t.Fatal(err)
	}
	if terms.OfferDigest != d {
		t.Fatal("scope does not name its offer")
	}
}

func TestNonceBindsApprovalAndOffer(t *testing.T) {
	d, _ := OfferDigest(offer())
	n := Nonce("token-a", d)
	if len(n) != 66 {
		t.Fatalf("nonce length %d, want 0x + 64 hex", len(n))
	}
	if Nonce("token-a", d) != n {
		t.Fatal("not deterministic")
	}
	if Nonce("token-b", d) == n || Nonce("token-a", d+"x") == n {
		t.Fatal("nonce does not depend on both inputs")
	}
	if !EqualNonce(n, "0X"+n[2:]) {
		t.Fatal("case-insensitive compare")
	}
}

func TestParseScopeAndMatch(t *testing.T) {
	o := offer()
	d, _ := OfferDigest(o)
	terms, err := ParseScope("openid " + Scope(o, d))
	if err != nil {
		t.Fatal(err)
	}
	if err := terms.Matches(o); err != nil {
		t.Fatal(err)
	}
	// Readable amount differs from the offer behind the digest.
	lying := strings.Replace(Scope(o, d), "x402:amount:1000", "x402:amount:1", 1)
	terms, _ = ParseScope(lying)
	if terms.Matches(o) == nil {
		t.Fatal("readable amount mismatch accepted")
	}
	if _, err := ParseScope(Scope(o, d) + " x402:offer:other"); err == nil {
		t.Fatal("two offers accepted")
	}
	if _, err := ParseScope("x402:offer:" + d); err == nil {
		t.Fatal("incomplete terms accepted")
	}
}
