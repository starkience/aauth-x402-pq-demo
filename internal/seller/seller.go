// Package seller is a resource that needs both AAuth (person-approved auth
// token) and x402 (payment) on one route, with the payment's EIP-3009 nonce
// bound to the approval.
package seller

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	x402 "github.com/x402-foundation/x402/go/v2"
	nethttpmw "github.com/x402-foundation/x402/go/v2/http/nethttp"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
	"github.com/starkience/aauth-x402-pq-demo/internal/receipt"
)

// Seller serves GET /item.
type Seller struct {
	URL    string       // resource identifier (origin)
	PSURL  string       // the person server it trusts (three-party aud)
	Key    *aauth.Agent // resource signing key (aauth-go uses Agent as a key holder)
	Verify aauth.TokenVerifyOptions
	Log    *slog.Logger

	paid http.Handler // x402 middleware around serve, built once by Init
}

type authCtxKey struct{}

type authCtx struct {
	claims *aauth.AuthClaims
	token  string
}

// Init wraps the inner handler with the x402 payment middleware.
func (s *Seller) Init(x402mw func(http.Handler) http.Handler) {
	s.paid = x402mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := r.Context().Value(authCtxKey{}).(authCtx)
		if !ok {
			http.Error(w, "auth token required", http.StatusUnauthorized)
			return
		}
		s.serve(w, r, a.claims, a.token)
	}))
}

func (s *Seller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/" + aauth.WellKnownResource:
		writeJSON(w, aauth.ResourceMetadata{
			ServerMetadata: aauth.ServerMetadata{Issuer: s.URL, JWKSURI: s.URL + "/jwks"},
			AccessMode:     aauth.AccessModeAuthToken,
		})
	case "/jwks":
		writeJSON(w, s.Key.JWKS())
	case "/item":
		s.item(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Seller) item(w http.ResponseWriter, r *http.Request) {
	tok, err := aauth.ParseSignatureKey(r)
	if err != nil {
		aauth.WriteSignatureFailure(w, err)
		return
	}
	typ, _ := aauth.TokenType(tok)
	switch typ {
	case aauth.TypPerson:
		pc, err := aauth.VerifyAndExtractPerson(r.Context(), r, s.URL, s.Verify)
		if err != nil {
			aauth.WriteSignatureFailure(w, err)
			return
		}
		// Let x402 produce its 402 (no payment yet); add the AAuth
		// requirement with a resource token whose scope is the offer.
		iw := &interceptor{ResponseWriter: w, onPaymentRequired: func(h http.Header) {
			pr, err := binding.DecodeRequired(h.Get("PAYMENT-REQUIRED"))
			if err != nil || len(pr.Accepts) == 0 {
				s.Log.Error("seller: no x402 offer to bind", "err", err)
				return
			}
			offer := pr.Accepts[0]
			digest, err := binding.OfferDigest(offer)
			if err != nil {
				s.Log.Error("seller: digest", "err", err)
				return
			}
			rt, err := aauth.IssueResourceToken(aauth.ResourceTokenParams{
				Resource: s.URL, Audience: s.PSURL, Scope: binding.Scope(offer, digest),
			}, pc, s.Key.Key, s.Key.JWK().Kid)
			if err != nil {
				s.Log.Error("seller: resource token", "err", err)
				return
			}
			h.Set(aauth.HeaderRequirement, aauth.Requirement{Requirement: aauth.RequirementAuthToken, ResourceToken: rt}.String())
			s.Log.Info("seller: 402 with x402 offer and AAuth resource token", "offer_s256", digest)
		}}
		s.paid.ServeHTTP(iw, r) // no payment yet: x402 answers 402
	case aauth.TypAuth:
		ac, err := aauth.VerifyAndExtractAuth(r.Context(), r, s.URL, aauth.AuthTokenVerifyOptions{TokenVerifyOptions: s.Verify})
		if err != nil {
			aauth.WriteSignatureFailure(w, err)
			return
		}
		s.paid.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authCtxKey{}, authCtx{claims: ac, token: tok})))
	default:
		aauth.ChallengePersonToken(w)
	}
}

var (
	errUntrustedIssuer = errors.New("approval not issued by the trusted person server")
	errNotApproved     = errors.New("approval does not cover this offer")
	errNonceNotBound   = errors.New("payment nonce not bound to approval")
)

// checkApproval is the binding rule: the approval comes from the person
// server this seller trusts, its scope names exactly this offer, and the
// payment's EIP-3009 nonce is derived from this approval and this offer.
func (s *Seller) checkApproval(ac *aauth.AuthClaims, authToken string, offer types.PaymentRequirements, payload *types.PaymentPayload) error {
	if ac.Issuer != s.PSURL {
		return fmt.Errorf("%w: iss %q", errUntrustedIssuer, ac.Issuer)
	}
	digest, err := binding.OfferDigest(offer)
	if err != nil {
		return err
	}
	terms, err := binding.ParseScope(ac.Scope)
	if err == nil {
		err = terms.Matches(offer)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", errNotApproved, err)
	}
	got, err := binding.NonceFromPayload(payload)
	if err != nil || !binding.EqualNonce(got, binding.Nonce(authToken, digest)) {
		return errNonceNotBound
	}
	return nil
}

// serve runs after x402 verified the payment and before it settles: a
// non-2xx answer here cancels settlement.
func (s *Seller) serve(w http.ResponseWriter, r *http.Request, ac *aauth.AuthClaims, authToken string) {
	reqs, ok1 := nethttpmw.RequirementsFromContext(r.Context())
	payload, ok2 := nethttpmw.PayloadFromContext(r.Context())
	if !ok1 || !ok2 {
		http.Error(w, "no verified payment", http.StatusPaymentRequired)
		return
	}
	digest, err := binding.OfferDigest(*reqs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.checkApproval(ac, authToken, *reqs, payload); err != nil {
		s.Log.Warn("seller: refused before settlement", "offer_s256", digest, "scope", ac.Scope, "iss", ac.Issuer, "err", err)
		switch {
		case errors.Is(err, errUntrustedIssuer):
			http.Error(w, errUntrustedIssuer.Error(), http.StatusForbidden)
		case errors.Is(err, errNotApproved):
			http.Error(w, errNotApproved.Error(), http.StatusForbidden)
		case errors.Is(err, errNonceNotBound):
			http.Error(w, errNonceNotBound.Error(), http.StatusForbidden)
		default:
			http.Error(w, "cannot check the approval", http.StatusInternalServerError)
		}
		return
	}
	nonce, _ := binding.NonceFromPayload(payload)
	s.Log.Info("seller: approval and payment bound", "offer_s256", digest, "nonce", nonce, "auth_jti", ac.ID, "ps", ac.PS, "sub", ac.Subject)
	writeJSON(w, map[string]any{
		"item": "demo-item", "offer_s256": digest, "nonce": nonce,
		"auth_token_jti": ac.ID, "ps": ac.PS, "person": ac.Subject,
	})
}

// Settled is the x402 middleware's SettlementHandler: it adds the seller's
// signed receipt (x402 offer-receipt extension, JWS) to PAYMENT-RESPONSE.
// It runs after settlement succeeded and before the response is written.
func (s *Seller) Settled(w http.ResponseWriter, r *http.Request, resp *x402.SettleResponse) {
	h := w.Header().Get("PAYMENT-RESPONSE")
	b, err := base64.StdEncoding.DecodeString(h)
	if err != nil {
		s.Log.Error("seller: PAYMENT-RESPONSE not base64", "err", err)
		return
	}
	var full map[string]any
	if err := json.Unmarshal(b, &full); err != nil {
		s.Log.Error("seller: PAYMENT-RESPONSE not JSON", "err", err)
		return
	}
	art, err := receipt.Sign(s.Key.Key, s.Key.JWK(), receipt.Payload{
		Version: 1, Network: string(resp.Network), ResourceURL: s.URL + r.URL.Path,
		Payer: resp.Payer, IssuedAt: time.Now().Unix(), Transaction: resp.Transaction,
	})
	if err != nil {
		s.Log.Error("seller: sign receipt", "err", err)
		return
	}
	ext, _ := full["extensions"].(map[string]any)
	if ext == nil {
		ext = map[string]any{}
	}
	ext[receipt.ExtensionKey] = receipt.Extension(art)
	full["extensions"] = ext
	out, err := json.Marshal(full)
	if err != nil {
		s.Log.Error("seller: encode PAYMENT-RESPONSE", "err", err)
		return
	}
	w.Header().Set("PAYMENT-RESPONSE", base64.StdEncoding.EncodeToString(out))
	s.Log.Info("seller: receipt signed", "tx", resp.Transaction, "alg", s.Key.JWK().Alg)
}

type interceptor struct {
	http.ResponseWriter
	onPaymentRequired func(http.Header)
	done              bool
}

func (i *interceptor) WriteHeader(code int) {
	if i.done {
		return
	}
	i.done = true
	if code == http.StatusPaymentRequired {
		i.onPaymentRequired(i.Header())
	}
	i.ResponseWriter.WriteHeader(code)
}

func (i *interceptor) Write(b []byte) (int, error) {
	if !i.done {
		i.WriteHeader(http.StatusOK)
	}
	return i.ResponseWriter.Write(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
