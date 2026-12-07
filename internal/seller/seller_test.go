package seller

import (
	"errors"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/golang-jwt/jwt/v5"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
)

const ps = "https://ps.example"

func offer() types.PaymentRequirements {
	return types.PaymentRequirements{
		Scheme: "exact", Network: "eip155:84532", Asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		Amount: "1000", PayTo: "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2", MaxTimeoutSeconds: 300,
		Extra: map[string]any{"name": "USDC", "version": "2"},
	}
}

// approved returns an approval of o issued by iss, its token, and a payment
// whose nonce is derived from that approval.
func approved(t *testing.T, o types.PaymentRequirements, iss string) (*aauth.AuthClaims, string, *types.PaymentPayload) {
	t.Helper()
	d, err := binding.OfferDigest(o)
	if err != nil {
		t.Fatal(err)
	}
	ac := &aauth.AuthClaims{PS: iss, Scope: binding.Scope(o, d), RegisteredClaims: jwt.RegisteredClaims{Issuer: iss}}
	tok := "header.payload.signature"
	p := &types.PaymentPayload{Payload: map[string]any{"authorization": map[string]any{"nonce": binding.Nonce(tok, d)}}}
	return ac, tok, p
}

func TestCheckApproval(t *testing.T) {
	s := &Seller{PSURL: ps}
	o := offer()

	ac, tok, p := approved(t, o, ps)
	if err := s.checkApproval(ac, tok, o, p); err != nil {
		t.Fatalf("bound approval and payment refused: %v", err)
	}

	// The person approved another offer: the seller refuses, whatever the payer did.
	other := offer()
	other.Amount = "2000"
	ac, tok, p = approved(t, other, ps)
	if err := s.checkApproval(ac, tok, o, p); !errors.Is(err, errNotApproved) {
		t.Fatalf("approval of another offer: got %v, want errNotApproved", err)
	}

	// An approval from a person server the seller does not trust.
	ac, tok, p = approved(t, o, "https://other-ps.example")
	if err := s.checkApproval(ac, tok, o, p); !errors.Is(err, errUntrustedIssuer) {
		t.Fatalf("approval from another person server: got %v, want errUntrustedIssuer", err)
	}

	// A payment whose nonce is not derived from this approval.
	ac, _, p = approved(t, o, ps)
	if err := s.checkApproval(ac, "another.auth.token", o, p); !errors.Is(err, errNonceNotBound) {
		t.Fatalf("nonce from another approval: got %v, want errNonceNotBound", err)
	}
}
