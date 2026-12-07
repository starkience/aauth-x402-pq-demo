// Package checker checks an evidence package offline: that a person's
// AAuth approval names an x402 offer, that the payment's EIP-3009 nonce is
// bound to that approval, that the payment settled on chain for that offer,
// and that the seller's receipt names the same transaction.
//
// Each check ends verified, contradicted or indeterminate. A missing key or an algorithm the checker does
// not implement is indeterminate, not contradicted.
package checker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
	"github.com/golang-jwt/jwt/v5"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
	"github.com/starkience/aauth-x402-pq-demo/internal/receipt"
)

// Outcome of one check.
type Outcome string

const (
	Verified      Outcome = "verified"
	Contradicted  Outcome = "contradicted"
	Indeterminate Outcome = "indeterminate"
)

// Result is one check.
type Result struct {
	Check   string  `json:"check"`
	Outcome Outcome `json:"outcome"`
	Detail  string  `json:"detail"`
}

// Horizon says, per signed artifact, what its verification rests on.
type Horizon struct {
	Artifact string `json:"artifact"`
	Alg      string `json:"alg"`
	KeyFrom  string `json:"key_from"`
	Class    string `json:"class"` // "classical" or "post-quantum"
}

// Report is the checker's output.
type Report struct {
	Overall Outcome `json:"overall"`
	// OffChain is the outcome of every check that does not depend on the
	// chain (signatures, binding, payment authorization, seller receipt):
	// what a simulated run can show.
	OffChain Outcome `json:"off_chain"`
	// Simulated repeats the package's flag: a stub facilitator made up the
	// transaction, so the chain checks are indeterminate and Overall is
	// never verified.
	Simulated bool `json:"simulated,omitempty"`
	// ChainSource says where the chain receipt the chain check read came
	// from: ChainFromRPC, ChainFromPackage, ChainSimulated, or empty when
	// the package has none.
	ChainSource string    `json:"chain_source,omitempty"`
	Results     []Result  `json:"results"`
	Horizon     []Horizon `json:"horizon"`
	Notes       []string  `json:"notes"`
}

// Report.ChainSource values.
const (
	ChainFromRPC     = "rpc"       // re-fetched over RPC and equal to the packaged one
	ChainFromPackage = "package"   // taken from the package, not re-fetched (or re-fetch failed)
	ChainSimulated   = "simulated" // made up by a stub facilitator
)

// simulatedReason opens the detail of every chain check of a simulated
// package.
const simulatedReason = "simulated run: transaction made up by the stub facilitator"

// IsChainCheck reports whether a check depends on the chain (its name
// starts with "chain:").
func IsChainCheck(check string) bool { return strings.HasPrefix(check, "chain:") }

// Options tune the checker.
type Options struct {
	// RPC, when set, re-fetches the chain receipt and compares it with the
	// packaged one. Empty: the packaged receipt is used as given.
	RPC     string
	Timeout time.Duration
}

var (
	topicAuthorizationUsed = crypto.Keccak256Hash([]byte("AuthorizationUsed(address,bytes32)"))
	topicTransfer          = crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)"))
)

type state struct {
	p       *evidence.Package
	now     time.Time
	agent   *aauth.AgentClaims
	auth    *aauth.AuthClaims
	res     *aauth.ResourceClaims
	from    common.Address
	r       Report
	horizon map[string]Horizon
}

// Check runs every check on p.
func Check(ctx context.Context, p *evidence.Package, o Options) Report {
	s := &state{p: p, now: p.PaidRequest.SentAt, horizon: map[string]Horizon{}}
	if p.LocalIdentifiers {
		s.note("Local run: AAuth's https server-identifier rule is relaxed for http://127.0.0.1 parties.")
	}
	s.note("Tokens and signatures are evaluated as of the paid request (" + s.now.Format(time.RFC3339) + "), not today.")
	s.note(evidence.BindingNote)
	if p.Simulated {
		s.r.Simulated = true
		s.note("Simulated run: a stub facilitator made up the transaction and its chain receipt, so the chain checks " +
			"are indeterminate. Signatures, binding, payment authorization and the seller's receipt are still checked.")
	}

	s.checkAgentToken(ctx)
	s.checkResourceToken()
	s.checkAuthToken(ctx)
	s.checkRequestSignature()
	s.checkOffer()
	s.checkPayment()
	s.checkChain(ctx, o)
	s.checkReceipt()

	s.r.Overall = overall(s.r.Results, nil)
	s.r.OffChain = overall(s.r.Results, func(x Result) bool { return !IsChainCheck(x.Check) })
	for _, k := range []string{"agent token", "resource token", "auth token (approval)", "request signature", "receipt", "payment"} {
		if h, ok := s.horizon[k]; ok {
			s.r.Horizon = append(s.r.Horizon, h)
		}
	}
	return s.r
}

// overall combines the outcomes of the results keep selects (nil: all):
// any contradiction wins, then any indeterminate.
func overall(rs []Result, keep func(Result) bool) Outcome {
	o := Verified
	for _, x := range rs {
		if keep != nil && !keep(x) {
			continue
		}
		if x.Outcome == Contradicted {
			return Contradicted
		}
		if x.Outcome == Indeterminate {
			o = Indeterminate
		}
	}
	return o
}

func (s *state) add(check string, o Outcome, format string, a ...any) {
	s.r.Results = append(s.r.Results, Result{Check: check, Outcome: o, Detail: fmt.Sprintf(format, a...)})
}

func (s *state) note(n string) { s.r.Notes = append(s.r.Notes, n) }

func (s *state) resolver() *evidence.Resolver { return &evidence.Resolver{Keys: s.p.Keys} }

func (s *state) tokenOpts(r *evidence.Resolver) aauth.TokenVerifyOptions {
	return aauth.TokenVerifyOptions{Resolver: r, InsecureSkipIdentifierCheck: s.p.LocalIdentifiers,
		Signature: aauth.RequestVerifyOptions{Now: func() time.Time { return s.now }}}
}

// errWrongHeader marks a JWS whose protected header contradicts what the
// artifact must be (its typ). golang-jwt wraps errors returned from the key
// function as ErrTokenUnverifiable; this one must still read as
// contradicted.
var errWrongHeader = errors.New("checker: JWS header contradicts the artifact")

// sigOutcome classifies a verification error.
func sigOutcome(r *evidence.Resolver, err error) Outcome {
	switch {
	case err == nil:
		return Verified
	case errors.Is(err, errWrongHeader), errors.Is(err, receipt.ErrAlgMismatch):
		return Contradicted
	case r.Missing, errors.Is(err, evidence.ErrNoKey), errors.Is(err, receipt.ErrUnknownKey),
		errors.Is(err, aauth.ErrUnsupportedAlgorithm), errors.Is(err, jwt.ErrTokenUnverifiable):
		return Indeterminate
	}
	return Contradicted
}

// headerOf reads alg and kid from a JWS protected header without looking
// the algorithm up (golang-jwt refuses to parse an unknown alg at all).
func headerOf(tok string) (alg, kid string) {
	h, _, _ := strings.Cut(tok, ".")
	raw, err := base64.RawURLEncoding.DecodeString(h)
	if err != nil {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	alg, _ = m["alg"].(string)
	kid, _ = m["kid"].(string)
	return alg, kid
}

// unimplemented reports, as an indeterminate detail, a JWS whose header
// alg this checker has no implementation for: that is not evidence of
// forgery.
func unimplemented(tok string) (string, bool) {
	alg, _ := headerOf(tok)
	if alg != "" && jwt.GetSigningMethod(alg) == nil {
		return fmt.Sprintf("algorithm %q is not implemented by this checker; signature not evaluated", alg), true
	}
	return "", false
}

// Class says whether alg is "post-quantum" (ML-DSA) or "classical".
func Class(alg string) string {
	if strings.HasPrefix(alg, "ML-DSA") {
		return "post-quantum"
	}
	return "classical"
}

func (s *state) horizonFor(artifact, tok, keyFrom string) {
	alg, _ := headerOf(tok)
	s.horizon[artifact] = Horizon{Artifact: artifact, Alg: alg, KeyFrom: keyFrom, Class: Class(alg)}
}

// 1. Agent token, signed by the agent provider.
func (s *state) checkAgentToken(ctx context.Context) {
	const c = "signature: agent token (agent provider)"
	if d, ok := unimplemented(s.p.AgentToken); ok {
		s.add(c, Indeterminate, "%s", d)
		return
	}
	r := s.resolver()
	ac, err := aauth.VerifyAgentToken(ctx, s.p.AgentToken, aauth.VerifyAgentTokenOptions{
		Resolver: r, Signature: aauth.RequestVerifyOptions{Now: func() time.Time { return s.now }}})
	s.horizonFor("agent token", s.p.AgentToken, s.p.AgentProvider+" /.well-known/"+aauth.WellKnownAgent+" (snapshot)")
	if err != nil {
		s.add(c, sigOutcome(r, err), "%v", err)
		return
	}
	if ac.Issuer != s.p.AgentProvider {
		s.add(c, Contradicted, "iss %s, package names agent provider %s", ac.Issuer, s.p.AgentProvider)
		return
	}
	s.agent = ac
	s.add(c, Verified, "agent %s, iss %s", ac.Subject, ac.Issuer)
}

// 2. Resource token, signed by the seller: the seller's offer to the PS.
func (s *state) checkResourceToken() {
	const c = "signature: resource token (seller)"
	s.horizonFor("resource token", s.p.ResourceToken, s.p.Resource+" /.well-known/"+aauth.WellKnownResource+" (snapshot)")
	if d, ok := unimplemented(s.p.ResourceToken); ok {
		s.add(c, Indeterminate, "%s", d)
		return
	}
	r := s.resolver()
	var rc aauth.ResourceClaims
	parser := jwt.NewParser(jwt.WithValidMethods(aauth.AcceptedSignatureAlgs()), jwt.WithoutClaimsValidation())
	tok, err := parser.ParseWithClaims(s.p.ResourceToken, &rc, func(t *jwt.Token) (any, error) {
		if typ, _ := t.Header["typ"].(string); typ != aauth.TypResource {
			return nil, fmt.Errorf("%w: typ %q, want %s", errWrongHeader, typ, aauth.TypResource)
		}
		kid, _ := t.Header["kid"].(string)
		var unverified aauth.ResourceClaims
		if _, _, err := jwt.NewParser().ParseUnverified(s.p.ResourceToken, &unverified); err != nil {
			return nil, err
		}
		return r.ResolveKey(context.Background(), unverified.Issuer, unverified.DWK, kid, nil)
	})
	if err != nil || !tok.Valid {
		s.add(c, sigOutcome(r, err), "%v", err)
		return
	}
	switch {
	case rc.Issuer != s.p.Resource:
		s.add(c, Contradicted, "iss %s, package names resource %s", rc.Issuer, s.p.Resource)
	case len(rc.Audience) != 1 || rc.Audience[0] != s.p.PersonServer:
		s.add(c, Contradicted, "aud %v, want the person server %s", rc.Audience, s.p.PersonServer)
	default:
		s.res = &rc
		s.add(c, Verified, "iss %s, aud %s, scope %q", rc.Issuer, s.p.PersonServer, rc.Scope)
	}
}

// 3. Auth token, signed by the person server: the approval.
func (s *state) checkAuthToken(ctx context.Context) {
	const c = "signature: auth token = approval (person server)"
	s.horizonFor("auth token (approval)", s.p.AuthToken, s.p.PersonServer+" /.well-known/"+aauth.WellKnownPerson+" (snapshot)")
	if d, ok := unimplemented(s.p.AuthToken); ok {
		s.add(c, Indeterminate, "%s", d)
		return
	}
	r := s.resolver()
	ac, err := aauth.VerifyAuthToken(ctx, s.p.AuthToken, s.p.Resource, aauth.AuthTokenVerifyOptions{TokenVerifyOptions: s.tokenOpts(r)})
	if err != nil {
		s.add(c, sigOutcome(r, err), "%v", err)
		return
	}
	if ac.Issuer != s.p.PersonServer {
		s.add(c, Contradicted, "iss %s, package names person server %s", ac.Issuer, s.p.PersonServer)
		return
	}
	s.auth = ac
	s.add(c, Verified, "iss %s, aud %s, sub %s, jti %s", ac.Issuer, s.p.Resource, ac.Subject, ac.ID)
}

// 4. The paid request was signed by the agent key the approval names, and
// presented that approval.
func (s *state) checkRequestSignature() {
	const c = "signature: paid request (agent key in the approval's cnf)"
	if s.auth == nil || s.auth.Cnf.JWK == nil {
		s.add(c, Indeterminate, "no verified approval with cnf.jwk")
		return
	}
	alg := s.auth.Cnf.JWK.Alg
	s.horizon["request signature"] = Horizon{Artifact: "request signature", Alg: alg, KeyFrom: "auth token cnf.jwk", Class: Class(alg)}
	req, err := http.NewRequest(s.p.PaidRequest.Method, s.p.PaidRequest.URL, nil)
	if err != nil {
		s.add(c, Contradicted, "bad request record: %v", err)
		return
	}
	req.Header = http.Header(s.p.PaidRequest.Header).Clone()
	tok, err := aauth.ParseSignatureKey(req)
	if err != nil || tok != s.p.AuthToken {
		s.add(c, Contradicted, "the paid request does not present the packaged auth token")
		return
	}
	pub, err := s.auth.Cnf.JWK.PublicKey()
	if err != nil {
		s.add(c, Indeterminate, "cnf key: %v", err)
		return
	}
	authority, _ := aauth.AuthorityOf(s.p.Resource)
	err = aauth.VerifyRequestWithOptions(req, pub, aauth.RequestVerifyOptions{Now: func() time.Time { return s.now }, Authority: authority})
	if err != nil {
		if errors.Is(err, aauth.ErrUnsupportedAlgorithm) {
			s.add(c, Indeterminate, "%v", err)
		} else {
			s.add(c, Contradicted, "%v", err)
		}
		return
	}
	if s.agent != nil && (s.agent.Cnf.JWK == nil || s.agent.Cnf.JWK.Thumbprint() != s.auth.Cnf.JWK.Thumbprint()) {
		s.add(c, Contradicted, "approval cnf key is not the agent token's key")
		return
	}
	s.add(c, Verified, "covers @method @authority @path signature-key; PAYMENT-SIGNATURE is not covered (bound through the nonce instead)")
}

// 5. Offer, resource token and approval name the same purchase.
func (s *state) checkOffer() {
	const c = "binding: offer, seller's terms, person's approval"
	d, err := binding.OfferDigest(s.p.Offer)
	if err != nil {
		s.add(c, Indeterminate, "offer digest: %v", err)
		return
	}
	if d != s.p.OfferDigest {
		s.add(c, Contradicted, "offer digest %s, package says %s", d, s.p.OfferDigest)
		return
	}
	inAccepts := false
	for _, a := range s.p.PaymentRequired.Accepts {
		if ad, _ := binding.OfferDigest(a); ad == d {
			inAccepts = true
		}
	}
	if !inAccepts {
		s.add(c, Contradicted, "the offer is not one of the 402's accepts")
		return
	}
	for _, x := range []struct {
		who   string
		scope *string
	}{{"resource token", scopeOfRes(s.res)}, {"approval", scopeOfAuth(s.auth)}} {
		if x.scope == nil {
			s.add(c, Indeterminate, "%s not verified", x.who)
			return
		}
		t, err := binding.ParseScope(*x.scope)
		if err == nil {
			err = t.Matches(s.p.Offer)
		}
		if err != nil {
			s.add(c, Contradicted, "%s: %v", x.who, err)
			return
		}
	}
	s.add(c, Verified, "offer_s256 %s; amount %s of %s/%s to %s, named by the seller's resource token and approved in the auth token",
		d, s.p.Offer.Amount, s.p.Offer.Network, s.p.Offer.Asset, s.p.Offer.PayTo)
}

func scopeOfRes(r *aauth.ResourceClaims) *string {
	if r == nil {
		return nil
	}
	return &r.Scope
}

func scopeOfAuth(a *aauth.AuthClaims) *string {
	if a == nil {
		return nil
	}
	return &a.Scope
}

// 6. The EIP-3009 authorization pays the offer, carries the bound nonce,
// and is signed by its from address.
func (s *state) checkPayment() {
	const c = "payment: EIP-3009 authorization matches offer and approval"
	alg := "secp256k1 (EIP-3009, EIP-712)"
	s.horizon["payment"] = Horizon{Artifact: "payment", Alg: alg, KeyFrom: "payer address (recovered)", Class: "classical"}
	pl, err := evm.PayloadFromMap(s.p.Payment.Payload)
	if err != nil || pl.Authorization.From == "" {
		s.add(c, Contradicted, "not an exact EIP-3009 payload: %v", err)
		return
	}
	a := pl.Authorization
	o := s.p.Offer
	want := binding.Nonce(s.p.AuthToken, s.p.OfferDigest)
	switch {
	case !strings.EqualFold(a.To, o.PayTo):
		s.add(c, Contradicted, "to %s, offer payTo %s", a.To, o.PayTo)
		return
	case a.Value != o.Amount:
		s.add(c, Contradicted, "value %s, offer amount %s", a.Value, o.Amount)
		return
	case !binding.EqualNonce(a.Nonce, want):
		s.add(c, Contradicted, "nonce %s is not derived from this approval and offer (want %s)", a.Nonce, want)
		return
	}
	signer, err := recoverEIP3009(o.Network, o.Asset, o.Extra, a.From, a.To, a.Value, a.ValidAfter, a.ValidBefore, a.Nonce, pl.Signature)
	if err != nil {
		s.add(c, Indeterminate, "cannot recover signer: %v", err)
		return
	}
	if signer != common.HexToAddress(a.From) {
		s.add(c, Contradicted, "signature recovers %s, from is %s", signer.Hex(), a.From)
		return
	}
	s.from = signer
	s.add(c, Verified, "from %s to %s value %s, nonce = derivation(auth token, offer_s256), signature by from", a.From, a.To, a.Value)
}

func recoverEIP3009(network, asset string, extra map[string]any, from, to, value, after, before, nonce, sig string) (common.Address, error) {
	chainID, ok := strings.CutPrefix(network, "eip155:")
	if !ok {
		return common.Address{}, fmt.Errorf("network %s is not eip155", network)
	}
	name, _ := extra["name"].(string)
	version, _ := extra["version"].(string)
	cid, ok := new(big.Int).SetString(chainID, 10)
	if !ok {
		return common.Address{}, fmt.Errorf("chain id %q", chainID)
	}
	td := apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {{Name: "name", Type: "string"}, {Name: "version", Type: "string"}, {Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"}},
			"TransferWithAuthorization": {{Name: "from", Type: "address"}, {Name: "to", Type: "address"}, {Name: "value", Type: "uint256"},
				{Name: "validAfter", Type: "uint256"}, {Name: "validBefore", Type: "uint256"}, {Name: "nonce", Type: "bytes32"}},
		},
		PrimaryType: "TransferWithAuthorization",
		Domain:      apitypes.TypedDataDomain{Name: name, Version: version, ChainId: (*math.HexOrDecimal256)(cid), VerifyingContract: asset},
		Message: apitypes.TypedDataMessage{"from": from, "to": to, "value": value, "validAfter": after, "validBefore": before,
			"nonce": nonce},
	}
	hash, _, err := apitypes.TypedDataAndHash(td)
	if err != nil {
		return common.Address{}, err
	}
	b, err := hexutil.Decode(sig)
	if err != nil || len(b) != 65 {
		return common.Address{}, fmt.Errorf("signature is not 65 bytes (smart-account signatures are not handled)")
	}
	if b[64] >= 27 {
		b[64] -= 27
	}
	pub, err := crypto.SigToPub(hash, b)
	if err != nil {
		return common.Address{}, err
	}
	return crypto.PubkeyToAddress(*pub), nil
}

// 7. The transaction settled the authorization on chain.
func (s *state) checkChain(ctx context.Context, o Options) {
	const c = "chain: transfer settled with the bound nonce"
	tx, _ := s.p.PaymentResponse["transaction"].(string)
	ch := s.p.Chain
	if ch == nil {
		s.add(c, Indeterminate, "no chain receipt in the package")
		return
	}
	const refetch = "chain: receipt re-fetched over RPC"
	switch {
	case s.p.Simulated:
		s.r.ChainSource = ChainSimulated
		if o.RPC != "" {
			s.add(refetch, Indeterminate, "%s; there is no transaction on chain to re-fetch", simulatedReason)
		}
	case o.RPC != "":
		tctx, cancel := context.WithTimeout(ctx, max(o.Timeout, 10*time.Second))
		defer cancel()
		fresh, err := evidence.FetchChain(tctx, o.RPC, ch.Network, ch.TxHash)
		switch {
		case err != nil:
			s.r.ChainSource = ChainFromPackage
			s.add(refetch, Indeterminate, "%v", err)
			s.note("RPC re-fetch failed: chain receipt taken from the package, not re-fetched.")
		case !sameReceipt(fresh, ch):
			s.r.ChainSource = ChainFromRPC
			s.add(refetch, Contradicted, "the chain's receipt differs from the packaged one")
			return
		default:
			s.r.ChainSource = ChainFromRPC
			s.add(refetch, Verified, "block %d, same status and logs as packaged", fresh.BlockNumber)
		}
	default:
		s.r.ChainSource = ChainFromPackage
		s.note("Offline: chain receipt taken from the package, not re-fetched. The chain check shows the package " +
			"agrees with its own receipt; re-run with an RPC (cmd/checker -rpc) to confirm it against the chain.")
	}
	if !strings.EqualFold(tx, ch.TxHash) {
		s.add(c, Contradicted, "settlement names tx %s, chain receipt is %s", tx, ch.TxHash)
		return
	}
	if ch.Network != s.p.Offer.Network {
		s.add(c, Contradicted, "receipt network %s, offer network %s", ch.Network, s.p.Offer.Network)
		return
	}
	if ch.Status != 1 {
		s.add(c, Contradicted, "tx status %d", ch.Status)
		return
	}
	pl, _ := evm.PayloadFromMap(s.p.Payment.Payload)
	if pl == nil {
		s.add(c, Indeterminate, "no payment payload")
		return
	}
	from := common.HexToAddress(pl.Authorization.From)
	asset := common.HexToAddress(s.p.Offer.Asset)
	nonce := common.HexToHash(pl.Authorization.Nonce)
	var used, moved bool
	for _, l := range ch.Logs {
		if common.HexToAddress(l.Address) != asset || len(l.Topics) == 0 {
			continue
		}
		t0 := common.HexToHash(l.Topics[0])
		switch {
		case t0 == topicAuthorizationUsed && len(l.Topics) == 3:
			used = used || (common.HexToAddress(l.Topics[1]) == from && common.HexToHash(l.Topics[2]) == nonce)
		case t0 == topicTransfer && len(l.Topics) == 3:
			v := new(big.Int).SetBytes(common.FromHex(l.Data))
			moved = moved || (common.HexToAddress(l.Topics[1]) == from &&
				common.HexToAddress(l.Topics[2]) == common.HexToAddress(s.p.Offer.PayTo) &&
				v.String() == s.p.Offer.Amount)
		}
	}
	switch {
	case !used:
		s.add(c, Contradicted, "no AuthorizationUsed(%s, %s) from %s", from.Hex(), nonce.Hex(), asset.Hex())
	case !moved:
		s.add(c, Contradicted, "no Transfer(%s, %s, %s) from %s", from.Hex(), s.p.Offer.PayTo, s.p.Offer.Amount, asset.Hex())
	case s.p.Simulated:
		// Consistent with the payment, but the receipt is the stub's own
		// invention: nothing here was settled.
		s.add(c, Indeterminate, "%s; its made-up receipt (tx %s) agrees with the payment, but no chain was checked",
			simulatedReason, ch.TxHash)
	default:
		src := "packaged receipt"
		if s.r.ChainSource != ChainFromRPC {
			src += "; not re-fetched (run with -rpc to confirm against the chain)"
		}
		s.add(c, Verified, "tx %s block %d on %s: AuthorizationUsed with the bound nonce and Transfer of %s to payTo (%s)",
			ch.TxHash, ch.BlockNumber, ch.Network, s.p.Offer.Amount, src)
	}
}

func sameReceipt(a, b *evidence.ChainReceipt) bool {
	if !strings.EqualFold(a.TxHash, b.TxHash) || a.Status != b.Status || a.BlockNumber != b.BlockNumber || len(a.Logs) != len(b.Logs) {
		return false
	}
	for i := range a.Logs {
		x, y := a.Logs[i], b.Logs[i]
		if !strings.EqualFold(x.Address, y.Address) || !strings.EqualFold(x.Data, y.Data) || len(x.Topics) != len(y.Topics) {
			return false
		}
		for j := range x.Topics {
			if !strings.EqualFold(x.Topics[j], y.Topics[j]) {
				return false
			}
		}
	}
	return true
}

// 8. The seller's receipt names the same transaction, payer and resource.
func (s *state) checkReceipt() {
	const c = "receipt: seller's signed receipt (x402 offer-receipt, JWS)"
	ext, _ := s.p.PaymentResponse["extensions"].(map[string]any)
	art, ok := receipt.FromExtensions(ext)
	if !ok {
		s.add(c, Indeterminate, "no receipt in PAYMENT-RESPONSE")
		return
	}
	s.horizonFor("receipt", art.Signature, s.p.Resource+" /.well-known/"+aauth.WellKnownResource+" (snapshot)")
	if d, ok := unimplemented(art.Signature); ok {
		s.add(c, Indeterminate, "%s", d)
		return
	}
	r := s.resolver()
	keys, ok := r.Set(s.p.Resource, aauth.WellKnownResource)
	if !ok {
		s.add(c, Indeterminate, "no key snapshot for the seller")
		return
	}
	pl, _, err := receipt.Verify(art, keys)
	if err != nil {
		s.add(c, sigOutcome(r, err), "%v", err)
		return
	}
	tx, _ := s.p.PaymentResponse["transaction"].(string)
	u, _ := url.Parse(s.p.PaidRequest.URL)
	resURL := ""
	if u != nil {
		resURL = u.Scheme + "://" + u.Host + u.Path
	}
	switch {
	case !strings.EqualFold(pl.Transaction, tx) || (s.p.Chain != nil && !strings.EqualFold(pl.Transaction, s.p.Chain.TxHash)):
		s.add(c, Contradicted, "receipt names tx %s, settlement %s", pl.Transaction, tx)
	case s.from != (common.Address{}) && common.HexToAddress(pl.Payer) != s.from:
		s.add(c, Contradicted, "receipt payer %s, payment from %s", pl.Payer, s.from.Hex())
	case pl.Network != s.p.Offer.Network:
		s.add(c, Contradicted, "receipt network %s, offer %s", pl.Network, s.p.Offer.Network)
	case pl.ResourceURL != resURL:
		s.add(c, Contradicted, "receipt resource %s, paid request %s", pl.ResourceURL, resURL)
	default:
		s.add(c, Verified, "tx %s, payer %s, resource %s, issued %s", pl.Transaction, pl.Payer, pl.ResourceURL,
			time.Unix(pl.IssuedAt, 0).UTC().Format(time.RFC3339))
	}
}
