package checker

import (
	"context"
	"crypto"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/golang-jwt/jwt/v5"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
	"github.com/starkience/aauth-x402-pq-demo/internal/pay"
	"github.com/starkience/aauth-x402-pq-demo/internal/receipt"
)

const (
	testSeller = "http://127.0.0.1:9000"
	testPS     = "http://127.0.0.1:9001"
	testNet    = "eip155:84532"
	testTx     = "0x1111111111111111111111111111111111111111111111111111111111111111"
	testPayer  = "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2"
)

// sellerKey is a fresh seller key and its published JWK.
func sellerKey(t *testing.T) (crypto.Signer, aauth.JWK) {
	t.Helper()
	k, err := aauth.GenerateKey(aauth.AlgEd25519)
	if err != nil {
		t.Fatal(err)
	}
	j, err := aauth.NewJWK(k.Public())
	if err != nil {
		t.Fatal(err)
	}
	return k, j
}

// receiptState is a checker state whose package holds only what
// checkReceipt reads: a receipt signed by the seller over pl.
func receiptState(t *testing.T, pl receipt.Payload) *state {
	t.Helper()
	k, j := sellerKey(t)
	art, err := receipt.Sign(k, j, pl)
	if err != nil {
		t.Fatal(err)
	}
	// JSON round trip, as the checker reads PAYMENT-RESPONSE from a file.
	b, _ := json.Marshal(map[string]any{"transaction": testTx,
		"extensions": map[string]any{receipt.ExtensionKey: receipt.Extension(art)}})
	var pr map[string]any
	if err := json.Unmarshal(b, &pr); err != nil {
		t.Fatal(err)
	}
	p := &evidence.Package{
		Resource:        testSeller,
		Offer:           types.PaymentRequirements{Network: testNet},
		PaymentResponse: pr,
		PaidRequest:     pay.WireRequest{Method: "GET", URL: testSeller + "/item?x=1"},
		Chain:           &evidence.ChainReceipt{TxHash: testTx},
		Keys:            []evidence.KeySet{{Issuer: testSeller, DWK: aauth.WellKnownResource, JWKS: aauth.JWKS{Keys: []aauth.JWK{j}}}},
	}
	return &state{p: p, from: common.HexToAddress(testPayer), horizon: map[string]Horizon{}}
}

func goodReceipt() receipt.Payload {
	return receipt.Payload{Version: 1, Network: testNet, ResourceURL: testSeller + "/item", Payer: testPayer,
		IssuedAt: time.Now().Unix(), Transaction: testTx}
}

func only(t *testing.T, s *state) Result {
	t.Helper()
	if len(s.r.Results) != 1 {
		t.Fatalf("results %+v", s.r.Results)
	}
	return s.r.Results[0]
}

// The receipt is signed by the seller's own key, so only the field
// comparison can catch these.
func TestReceiptFields(t *testing.T) {
	cases := []struct {
		name   string
		mut    func(*receipt.Payload)
		want   Outcome
		detail string
	}{
		{"as issued", func(*receipt.Payload) {}, Verified, ""},
		{"payer changed", func(p *receipt.Payload) { p.Payer = "0x000000000000000000000000000000000000dEaD" }, Contradicted, "payer"},
		{"resource changed", func(p *receipt.Payload) { p.ResourceURL = testSeller + "/other" }, Contradicted, "resource"},
		{"transaction changed", func(p *receipt.Payload) { p.Transaction = "0x22" }, Contradicted, "tx"},
		{"network changed", func(p *receipt.Payload) { p.Network = "eip155:8453" }, Contradicted, "network"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pl := goodReceipt()
			c.mut(&pl)
			s := receiptState(t, pl)
			s.checkReceipt()
			r := only(t, s)
			if r.Outcome != c.want || !strings.Contains(r.Detail, c.detail) {
				t.Fatalf("%s: %s, want %s mentioning %q", r.Outcome, r.Detail, c.want, c.detail)
			}
		})
	}
}

// receiptJWS returns the packaged receipt's JWS and a setter for it.
func receiptJWS(s *state) (string, func(string)) {
	info := s.p.PaymentResponse["extensions"].(map[string]any)[receipt.ExtensionKey].(map[string]any)["info"].(map[string]any)
	r := info["receipt"].(map[string]any)
	return r["signature"].(string), func(v string) { r["signature"] = v }
}

// setHeader rewrites one JWS header member, keeping payload and signature.
func setHeader(t *testing.T, tok, k, v string) string {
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

// A header alg that is implemented but is not the key's alg is a
// contradiction, not an indeterminate result.
func TestReceiptAlgMismatchContradicted(t *testing.T) {
	s := receiptState(t, goodReceipt())
	tok, set := receiptJWS(s)
	set(setHeader(t, tok, "alg", aauth.AlgES256))
	s.checkReceipt()
	if r := only(t, s); r.Outcome != Contradicted {
		t.Fatalf("%s: %s", r.Outcome, r.Detail)
	}
}

func TestReceiptForgedContradicted(t *testing.T) {
	s := receiptState(t, goodReceipt())
	other := receiptState(t, goodReceipt()) // same payload, another key
	tok, set := receiptJWS(s)
	forged, _ := receiptJWS(other)
	hdr := strings.Split(tok, ".")[0]
	set(hdr + "." + strings.SplitN(forged, ".", 2)[1])
	s.checkReceipt()
	if r := only(t, s); r.Outcome != Contradicted {
		t.Fatalf("%s: %s", r.Outcome, r.Detail)
	}
}

// resourceTokenState is a checker state whose package holds a resource
// token signed by the seller's key with the given typ and method.
func resourceTokenState(t *testing.T, typ string) *state {
	t.Helper()
	k, j := sellerKey(t)
	rc := aauth.ResourceClaims{DWK: aauth.WellKnownResource, Scope: "x",
		RegisteredClaims: jwt.RegisteredClaims{Issuer: testSeller, Audience: jwt.ClaimStrings{testPS}}}
	tok := jwt.NewWithClaims(aauth.SigningMethodEd25519, rc)
	tok.Header["typ"] = typ
	tok.Header["kid"] = j.Kid
	s, err := tok.SignedString(k)
	if err != nil {
		t.Fatal(err)
	}
	p := &evidence.Package{Resource: testSeller, PersonServer: testPS, ResourceToken: s,
		Keys: []evidence.KeySet{{Issuer: testSeller, DWK: aauth.WellKnownResource, JWKS: aauth.JWKS{Keys: []aauth.JWK{j}}}}}
	return &state{p: p, horizon: map[string]Horizon{}}
}

func TestResourceToken(t *testing.T) {
	s := resourceTokenState(t, aauth.TypResource)
	s.checkResourceToken()
	if r := only(t, s); r.Outcome != Verified {
		t.Fatalf("well-formed: %s: %s", r.Outcome, r.Detail)
	}

	s = resourceTokenState(t, "JWT")
	s.checkResourceToken()
	if r := only(t, s); r.Outcome != Contradicted || !strings.Contains(r.Detail, "typ") {
		t.Fatalf("wrong typ: %s: %s", r.Outcome, r.Detail)
	}

	// An implemented algorithm outside the accepted set (HS256 would let a
	// public key serve as an HMAC secret).
	s = resourceTokenState(t, aauth.TypResource)
	s.p.ResourceToken = setHeader(t, s.p.ResourceToken, "alg", "HS256")
	s.checkResourceToken()
	if r := only(t, s); r.Outcome != Contradicted {
		t.Fatalf("HS256: %s: %s", r.Outcome, r.Detail)
	}
}

func TestSameReceipt(t *testing.T) {
	base := func() *evidence.ChainReceipt {
		return &evidence.ChainReceipt{Network: testNet, TxHash: "0xABCD", BlockNumber: 7, Status: 1, Logs: []evidence.Log{
			{Address: "0xAa", Topics: []string{"0x01", "0x02"}, Data: "0xFF"},
			{Address: "0xBb", Topics: []string{"0x03"}, Data: "0x"},
		}}
	}
	cases := []struct {
		name string
		mut  func(*evidence.ChainReceipt)
		same bool
	}{
		{"identical", func(*evidence.ChainReceipt) {}, true},
		{"hex case differs", func(r *evidence.ChainReceipt) {
			r.TxHash, r.Logs[0].Address, r.Logs[0].Data, r.Logs[0].Topics[1] = "0xabcd", "0xAA", "0xff", "0X02"
		}, true},
		{"block time ignored", func(r *evidence.ChainReceipt) { r.BlockTime = 99 }, true},
		{"tx hash", func(r *evidence.ChainReceipt) { r.TxHash = "0xABCE" }, false},
		{"status", func(r *evidence.ChainReceipt) { r.Status = 0 }, false},
		{"block number", func(r *evidence.ChainReceipt) { r.BlockNumber = 8 }, false},
		{"log dropped", func(r *evidence.ChainReceipt) { r.Logs = r.Logs[:1] }, false},
		{"log address", func(r *evidence.ChainReceipt) { r.Logs[1].Address = "0xCc" }, false},
		{"log data", func(r *evidence.ChainReceipt) { r.Logs[0].Data = "0xFE" }, false},
		{"topic dropped", func(r *evidence.ChainReceipt) { r.Logs[0].Topics = r.Logs[0].Topics[:1] }, false},
		{"topic changed", func(r *evidence.ChainReceipt) { r.Logs[0].Topics[0] = "0x09" }, false},
		{"logs reordered", func(r *evidence.ChainReceipt) { r.Logs[0], r.Logs[1] = r.Logs[1], r.Logs[0] }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := base()
			c.mut(b)
			if got := sameReceipt(base(), b); got != c.same {
				t.Fatalf("sameReceipt = %v, want %v", got, c.same)
			}
			if got := sameReceipt(b, base()); got != c.same {
				t.Fatalf("reversed: sameReceipt = %v, want %v", got, c.same)
			}
		})
	}
}

// A simulated package: chain checks never verify, whatever the packaged
// receipt says, and the report says why.
func TestCheckChainSimulated(t *testing.T) {
	s := &state{p: &evidence.Package{Simulated: true, Chain: &evidence.ChainReceipt{TxHash: testTx}}, horizon: map[string]Horizon{}}
	s.checkChain(context.Background(), Options{RPC: "http://127.0.0.1:1"})
	if len(s.r.Results) == 0 {
		t.Fatal("no chain result")
	}
	for _, r := range s.r.Results {
		if r.Outcome == Verified || !IsChainCheck(r.Check) {
			t.Fatalf("%s %s: %s", r.Outcome, r.Check, r.Detail)
		}
	}
	// No RPC call for a made-up transaction: the re-fetch row says why.
	if r := s.r.Results[0]; r.Outcome != Indeterminate || !strings.HasPrefix(r.Detail, simulatedReason) {
		t.Fatalf("re-fetch: %s: %s", r.Outcome, r.Detail)
	}
	if s.r.ChainSource != ChainSimulated {
		t.Fatalf("chain source %q", s.r.ChainSource)
	}
}

func TestOverall(t *testing.T) {
	cases := []struct {
		name              string
		in                []Outcome // a "chain:" check last
		overall, offChain Outcome
	}{
		{"all verified", []Outcome{Verified, Verified}, Verified, Verified},
		{"chain indeterminate", []Outcome{Verified, Indeterminate}, Indeterminate, Verified},
		{"off-chain contradicted", []Outcome{Contradicted, Indeterminate}, Contradicted, Contradicted},
		{"chain contradicted", []Outcome{Indeterminate, Contradicted}, Contradicted, Indeterminate},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var rs []Result
			for i, o := range c.in {
				name := "signature: x"
				if i == len(c.in)-1 {
					name = "chain: y"
				}
				rs = append(rs, Result{Check: name, Outcome: o})
			}
			if got := overall(rs, nil); got != c.overall {
				t.Errorf("overall %s, want %s", got, c.overall)
			}
			if got := overall(rs, func(r Result) bool { return !IsChainCheck(r.Check) }); got != c.offChain {
				t.Errorf("off-chain %s, want %s", got, c.offChain)
			}
		})
	}
}
