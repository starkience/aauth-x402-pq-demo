package demo

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/golang-jwt/jwt/v5"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

const (
	network = "eip155:84532"
	usdc    = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	payTo   = "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2"
)

func run(t *testing.T, approve Approver, tamper bool) (*Result, *StubFacilitator) {
	return runAlg(t, approve, tamper, "")
}

func runAlg(t *testing.T, approve Approver, tamper bool, alg string) (*Result, *StubFacilitator) {
	t.Helper()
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
	res, err := Run(context.Background(), Config{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Network: network, FacilitatorURL: fs.URL, PayTo: payTo, Price: "$0.001",
		Payer: signer, Approve: approve, TamperNonce: tamper, Chain: f.Chain, TokenAlg: alg,
	})
	if err != nil && res == nil {
		t.Fatal(err)
	}
	return res, f
}

func approveAll(context.Context, Purchase) (bool, string) { return true, "" }

// pkgCopy deep-copies a package through JSON, as a reader of the file would.
func pkgCopy(t *testing.T, p *evidence.Package) *evidence.Package {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var q evidence.Package
	if err := json.Unmarshal(b, &q); err != nil {
		t.Fatal(err)
	}
	return &q
}

func TestPurchaseVerifies(t *testing.T) {
	for _, alg := range []string{aauth.AlgEd25519, aauth.AlgMLDSA65} {
		t.Run(alg, func(t *testing.T) { purchaseVerifies(t, alg) })
	}
}

// Everything AAuth signs is ML-DSA-65, including each request.
func TestPurchaseAllMLDSA(t *testing.T) {
	f := &StubFacilitator{Network: network, Asset: usdc}
	fs := httptest.NewServer(f)
	t.Cleanup(fs.Close)
	k, _ := crypto.GenerateKey()
	signer, _ := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
	res, err := Run(context.Background(), Config{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Network: network, FacilitatorURL: fs.URL,
		PayTo: payTo, Price: "$0.001", Payer: signer, Approve: approveAll, Chain: f.Chain,
		TokenAlg: aauth.AlgMLDSA65, RequestAlg: aauth.AlgMLDSA65,
	})
	if err != nil || res.Package == nil {
		t.Fatalf("run: %v", err)
	}
	rep := checker.Check(context.Background(), pkgCopy(t, res.Package), checker.Options{})
	if rep.Overall != checker.Verified {
		for _, r := range rep.Results {
			t.Logf("%-13s %s: %s", r.Outcome, r.Check, r.Detail)
		}
		t.Fatalf("overall %s", rep.Overall)
	}
	for _, h := range rep.Horizon {
		if h.Artifact != "payment" && h.Class != "post-quantum" {
			t.Errorf("%s is %s (%s)", h.Artifact, h.Class, h.Alg)
		}
	}
}

func purchaseVerifies(t *testing.T, alg string) {
	res, f := runAlg(t, approveAll, false, alg)
	if res.Status != http.StatusOK || res.Package == nil {
		t.Fatalf("status %d body %s", res.Status, res.Body)
	}
	if len(f.Settled) != 1 {
		t.Fatalf("settled %d payments", len(f.Settled))
	}
	rep := checker.Check(context.Background(), pkgCopy(t, res.Package), checker.Options{})
	for _, r := range rep.Results {
		t.Logf("%-13s %s: %s", r.Outcome, r.Check, r.Detail)
	}
	if rep.Overall != checker.Verified {
		t.Fatalf("overall %s", rep.Overall)
	}
	if len(rep.Horizon) != 6 {
		t.Errorf("horizon lines %d, want 6", len(rep.Horizon))
	}
	for _, h := range rep.Horizon {
		wantPQ := alg != aauth.AlgEd25519 && h.Artifact != "payment" && h.Artifact != "request signature"
		if (h.Class == "post-quantum") != wantPQ || (wantPQ && h.Alg != alg) {
			t.Errorf("%s: alg %s class %s", h.Artifact, h.Alg, h.Class)
		}
	}
}

func TestPersonDeclines(t *testing.T) {
	res, f := run(t, func(context.Context, Purchase) (bool, string) { return false, "too expensive" }, false)
	if res != nil && res.Status == http.StatusOK {
		t.Fatal("purchase went through without approval")
	}
	if len(f.Settled) != 0 {
		t.Fatal("payment settled without approval")
	}
}

func TestPolicyApprover(t *testing.T) {
	saw := Purchase{}
	res, _ := run(t, func(_ context.Context, p Purchase) (bool, string) {
		saw = p
		return p.Terms.Amount == "1000" && strings.EqualFold(p.Terms.PayTo, payTo), "policy"
	}, false)
	if res.Status != http.StatusOK {
		t.Fatalf("status %d", res.Status)
	}
	if saw.Terms.Asset != network+"/"+usdc || saw.Person == "" {
		t.Fatalf("person server showed %+v", saw)
	}
}

func TestUnboundNonceRefusedBeforeSettlement(t *testing.T) {
	res, f := run(t, approveAll, true)
	if res.Status != http.StatusForbidden {
		t.Fatalf("status %d, want 403", res.Status)
	}
	if len(f.Settled) != 0 {
		t.Fatal("unbound payment settled")
	}
}

// resign replaces a JWS signature with one by a fresh key, keeping the
// header (and so the kid): a forgery.
func resign(t *testing.T, tok string) string {
	t.Helper()
	parsed, _, err := jwt.NewParser().ParseUnverified(tok, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	nt := jwt.NewWithClaims(aauth.SigningMethodEd25519, parsed.Claims)
	nt.Header = parsed.Header
	s, err := nt.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func setOffer(p *evidence.Package, f func(o *types.PaymentRequirements)) {
	f(&p.Offer)
	f(&p.PaymentRequired.Accepts[0])
	p.OfferDigest, _ = binding.OfferDigest(p.Offer)
}

func TestCheckerNegativeCases(t *testing.T) {
	for _, alg := range []string{aauth.AlgEd25519, aauth.AlgMLDSA65} {
		t.Run(alg, func(t *testing.T) { negativeCases(t, alg) })
	}
}

// withHeaderAlg rewrites a JWS header's alg, keeping payload and signature.
func withHeaderAlg(t *testing.T, tok, alg string) string { return withHeader(t, tok, "alg", alg) }

// withHeader rewrites one JWS header member, keeping payload and signature.
func withHeader(t *testing.T, tok, k, v string) string {
	t.Helper()
	parts := strings.Split(tok, ".")
	h, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(h, &m)
	m[k] = v
	nh, _ := json.Marshal(m)
	return base64.RawURLEncoding.EncodeToString(nh) + "." + parts[1] + "." + parts[2]
}

// withClaim rewrites one JWS payload member, keeping header and signature.
func withClaim(t *testing.T, tok, k, v string) string {
	t.Helper()
	parts := strings.Split(tok, ".")
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m[k] = v
	nb, _ := json.Marshal(m)
	return parts[0] + "." + base64.RawURLEncoding.EncodeToString(nb) + "." + parts[2]
}

// receiptOf returns the seller's receipt artifact inside PAYMENT-RESPONSE.
func receiptOf(p *evidence.Package) map[string]any {
	info := p.PaymentResponse["extensions"].(map[string]any)["offer-receipt"].(map[string]any)["info"].(map[string]any)
	return info["receipt"].(map[string]any)
}

var createdRE = regexp.MustCompile(`created=\d+`)

func negativeCases(t *testing.T, alg string) {
	res, _ := runAlg(t, approveAll, false, alg)
	if res.Package == nil {
		t.Fatalf("no package: status %d %s", res.Status, res.Body)
	}
	other := "0x000000000000000000000000000000000000dEaD"
	cases := []struct {
		name string
		want checker.Outcome
		mut  func(p *evidence.Package)
		opts checker.Options
	}{
		{"amount changed after approval", checker.Contradicted, func(p *evidence.Package) {
			setOffer(p, func(o *types.PaymentRequirements) { o.Amount = "2000" })
		}, checker.Options{}},
		{"payTo swapped", checker.Contradicted, func(p *evidence.Package) {
			setOffer(p, func(o *types.PaymentRequirements) { o.PayTo = other })
		}, checker.Options{}},
		{"asset swapped", checker.Contradicted, func(p *evidence.Package) {
			setOffer(p, func(o *types.PaymentRequirements) { o.Asset = other })
		}, checker.Options{}},
		{"network swapped", checker.Contradicted, func(p *evidence.Package) {
			setOffer(p, func(o *types.PaymentRequirements) { o.Network = "eip155:8453" })
		}, checker.Options{}},
		{"nonce not from the approval", checker.Contradicted, func(p *evidence.Package) {
			p.Payment.Payload["authorization"].(map[string]any)["nonce"] = binding.Nonce("another approval", p.OfferDigest)
		}, checker.Options{}},
		{"payment value differs from offer", checker.Contradicted, func(p *evidence.Package) {
			p.Payment.Payload["authorization"].(map[string]any)["value"] = "1"
		}, checker.Options{}},
		{"transfer went elsewhere on chain", checker.Contradicted, func(p *evidence.Package) {
			l := &p.Chain.Logs[1]
			l.Topics[2] = common.BytesToHash(common.HexToAddress(other).Bytes()).Hex()
		}, checker.Options{}},
		{"receipt names another tx", checker.Contradicted, func(p *evidence.Package) {
			tx := crypto.Keccak256Hash([]byte("other")).Hex()
			p.PaymentResponse["transaction"] = tx
			p.Chain.TxHash = tx
		}, checker.Options{}},
		{"approval forged with an unknown key (same kid)", checker.Contradicted, func(p *evidence.Package) {
			p.AuthToken = resign(t, p.AuthToken)
		}, checker.Options{}},
		{"resource token forged", checker.Contradicted, func(p *evidence.Package) {
			p.ResourceToken = resign(t, p.ResourceToken)
		}, checker.Options{}},
		{"person server keys missing", checker.Indeterminate, func(p *evidence.Package) {
			var keep []evidence.KeySet
			for _, k := range p.Keys {
				if k.DWK != aauth.WellKnownPerson {
					keep = append(keep, k)
				}
			}
			p.Keys = keep
		}, checker.Options{}},
		// The receipt, because nothing else is bound to its bytes (rewriting
		// the approval's header would also break the nonce and the request
		// signature, which rightly read as contradicted).
		{"receipt in an algorithm the checker does not implement", checker.Indeterminate, func(p *evidence.Package) {
			info := p.PaymentResponse["extensions"].(map[string]any)["offer-receipt"].(map[string]any)["info"].(map[string]any)
			r := info["receipt"].(map[string]any)
			r["signature"] = withHeaderAlg(t, r["signature"].(string), "SLH-DSA-SHA2-128s")
		}, checker.Options{}},
		{"receipt signature forged (same kid)", checker.Contradicted, func(p *evidence.Package) {
			r := receiptOf(p)
			r["signature"] = resign(t, r["signature"].(string))
		}, checker.Options{}},
		{"receipt payer edited after signing", checker.Contradicted, func(p *evidence.Package) {
			r := receiptOf(p)
			r["signature"] = withClaim(t, r["signature"].(string), "payer", other)
		}, checker.Options{}},
		{"receipt resource edited after signing", checker.Contradicted, func(p *evidence.Package) {
			r := receiptOf(p)
			r["signature"] = withClaim(t, r["signature"].(string), "resourceUrl", p.Resource+"/other")
		}, checker.Options{}},
		{"receipt alg is not the seller key's alg", checker.Contradicted, func(p *evidence.Package) {
			r := receiptOf(p)
			r["signature"] = withHeader(t, r["signature"].(string), "alg", aauth.AlgES256)
		}, checker.Options{}},
		{"agent token forged with an unknown key (same kid)", checker.Contradicted, func(p *evidence.Package) {
			p.AgentToken = resign(t, p.AgentToken)
		}, checker.Options{}},
		{"resource token typ changed", checker.Contradicted, func(p *evidence.Package) {
			p.ResourceToken = withHeader(t, p.ResourceToken, "typ", "JWT")
		}, checker.Options{}},
		{"paid request Signature-Input edited after signing", checker.Contradicted, func(p *evidence.Package) {
			h := http.Header(p.PaidRequest.Header)
			in := h.Get("Signature-Input")
			edited := createdRE.ReplaceAllStringFunc(in, func(m string) string { return m + "0" })
			if edited == in {
				t.Fatalf("no created parameter in %q", in)
			}
			h.Set("Signature-Input", edited)
		}, checker.Options{}},
		{"paid request path changed after signing", checker.Contradicted, func(p *evidence.Package) {
			p.PaidRequest.URL = strings.Replace(p.PaidRequest.URL, "/item", "/other", 1)
		}, checker.Options{}},
		{"no chain receipt", checker.Indeterminate, func(p *evidence.Package) { p.Chain = nil }, checker.Options{}},
		{"RPC unreachable", checker.Indeterminate, func(*evidence.Package) {}, checker.Options{RPC: "http://127.0.0.1:1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := pkgCopy(t, res.Package)
			c.mut(p)
			rep := checker.Check(context.Background(), p, c.opts)
			for _, r := range rep.Results {
				if r.Outcome != checker.Verified {
					t.Logf("first non-verified: %s %s: %s", r.Outcome, r.Check, r.Detail)
					break
				}
			}
			if rep.Overall != c.want {
				for _, r := range rep.Results {
					t.Logf("%-13s %s: %s", r.Outcome, r.Check, r.Detail)
				}
				t.Fatalf("overall %s, want %s", rep.Overall, c.want)
			}
		})
	}
}
