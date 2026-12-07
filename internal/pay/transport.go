package pay

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/golang-jwt/jwt/v5"
	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
)

// Payer sits under aauth-go's Transport (as Transport.Base), so it sees
// every request after AAuth has signed it and every response before AAuth
// parses it.
//
//   - A 402 carrying PAYMENT-REQUIRED is remembered for its URL.
//   - The next request to that URL that presents an AAuth auth token gets a
//     PAYMENT-SIGNATURE whose EIP-3009 nonce is binding.Nonce(auth token,
//     offer digest).
//
// This is the "wrapper" option for the seam: aauth-go's PaymentHandler
// cannot add headers to the retry and never sees the auth token.
type Payer struct {
	Base   http.RoundTripper
	Client *x402.X402Client
	Log    *slog.Logger
	// TamperNonce makes the payer use a nonce not bound to the approval (negative test).
	TamperNonce bool
	// OnPaid, if set, is called once a payment has been built and attached.
	OnPaid func(Paid)

	mu      sync.Mutex
	pending map[string]types.PaymentRequired
	Records []Record
	// Trace holds what the evidence package needs, as seen on the wire.
	Trace Trace
}

// Trace is the agent-side record of one purchase.
type Trace struct {
	AgentToken      string                 // first agent token presented
	ResourceToken   string                 // from AAuth-Requirement on the 402
	PaymentRequired *types.PaymentRequired // the 402's PAYMENT-REQUIRED
	PaidRequest     *WireRequest           // the signed retry that carried the payment
	PaymentResponse map[string]any         // decoded PAYMENT-RESPONSE of the paid response
	Paid            *Paid
}

// WireRequest is a request as sent: enough to re-verify its HTTP message
// signature offline.
type WireRequest struct {
	Method string              `json:"method"`
	URL    string              `json:"url"`
	Header map[string][]string `json:"header"`
	SentAt time.Time           `json:"sent_at"`
}

// Record is what the payer observed for one exchange.
type Record struct {
	Method, URL   string
	Status        int
	ReqHeaderSize int            // bytes of all request header lines
	ResHeaderSize int            // bytes of all response header lines
	Largest       map[string]int // per-header sizes of interest
	Paid          *Paid
}

// Paid describes a payment the payer attached.
type Paid struct {
	Offer       types.PaymentRequirements
	OfferDigest string
	AuthToken   string
	Nonce       string
	Payload     types.PaymentPayload
}

func key(r *http.Request) string { return r.URL.Scheme + "://" + r.URL.Host + r.URL.Path }

func (p *Payer) RoundTrip(req *http.Request) (*http.Response, error) {
	base := p.Base
	if base == nil {
		base = http.DefaultTransport
	}
	var paid *Paid
	p.mu.Lock()
	pr, ok := p.pending[key(req)]
	p.mu.Unlock()
	if ok {
		if tok, err := aauth.ParseSignatureKey(req); err == nil {
			if typ, _ := aauth.TokenType(tok); typ == aauth.TypAuth {
				var err error
				if req, paid, err = p.attach(req, pr, tok); err != nil {
					return nil, err
				}
				if p.OnPaid != nil {
					p.OnPaid(*paid)
				}
				p.mu.Lock()
				delete(p.pending, key(req))
				p.mu.Unlock()
			}
		}
	}
	if tok, err := aauth.ParseSignatureKey(req); err == nil {
		if typ, _ := aauth.TokenType(tok); typ == aauth.TypAgent {
			p.mu.Lock()
			if p.Trace.AgentToken == "" {
				p.Trace.AgentToken = tok
			}
			p.mu.Unlock()
		}
	}
	if paid != nil {
		p.mu.Lock()
		p.Trace.PaidRequest = &WireRequest{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone(), SentAt: time.Now().UTC()}
		p.Trace.Paid = paid
		p.mu.Unlock()
	}
	res, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if paid != nil {
		if v := res.Header.Get("PAYMENT-RESPONSE"); v != "" {
			if b, err := base64.StdEncoding.DecodeString(v); err == nil {
				var m map[string]any
				if json.Unmarshal(b, &m) == nil {
					p.mu.Lock()
					p.Trace.PaymentResponse = m
					p.mu.Unlock()
				}
			}
		}
	}
	rec := Record{Method: req.Method, URL: req.URL.String(), Status: res.StatusCode,
		ReqHeaderSize: HeaderSize(req.Header), ResHeaderSize: HeaderSize(res.Header),
		Largest: map[string]int{}, Paid: paid}
	for _, h := range []string{"Signature", "Signature-Key", "Signature-Input", "PAYMENT-SIGNATURE"} {
		if v := req.Header.Get(h); v != "" {
			rec.Largest["req "+h] = len(h) + 2 + len(v)
		}
	}
	for _, h := range []string{"PAYMENT-REQUIRED", "PAYMENT-RESPONSE", aauth.HeaderRequirement} {
		if v := res.Header.Get(h); v != "" {
			rec.Largest["res "+h] = len(h) + 2 + len(v)
		}
	}
	if res.StatusCode == http.StatusPaymentRequired {
		if v := res.Header.Get("PAYMENT-REQUIRED"); v != "" {
			if pr, err := binding.DecodeRequired(v); err == nil {
				p.mu.Lock()
				prc := pr
				p.Trace.PaymentRequired = &prc
				if rq, err := aauth.ParseRequirement(res.Header.Get(aauth.HeaderRequirement)); err == nil && rq.ResourceToken != "" {
					p.Trace.ResourceToken = rq.ResourceToken
				}
				if p.pending == nil {
					p.pending = map[string]types.PaymentRequired{}
				}
				p.pending[key(req)] = pr
				p.mu.Unlock()
			} else {
				p.Log.Warn("payer: bad PAYMENT-REQUIRED", "err", err)
			}
		}
	}
	p.mu.Lock()
	p.Records = append(p.Records, rec)
	p.mu.Unlock()
	p.Log.Info("http", "method", req.Method, "url", req.URL.Path, "status", res.StatusCode,
		"req_header_bytes", rec.ReqHeaderSize, "res_header_bytes", rec.ResHeaderSize, "paid", paid != nil)
	return res, nil
}

func (p *Payer) attach(req *http.Request, pr types.PaymentRequired, authToken string) (*http.Request, *Paid, error) {
	if len(pr.Accepts) == 0 {
		return nil, nil, fmt.Errorf("pay: 402 offered nothing")
	}
	offer := pr.Accepts[0]
	digest, err := binding.OfferDigest(offer)
	if err != nil {
		return nil, nil, err
	}
	// Pay only for what the person approved: the auth token's scope must
	// name this offer, and its readable terms must be this offer's.
	var ac aauth.AuthClaims
	if _, _, err := jwt.NewParser().ParseUnverified(authToken, &ac); err != nil {
		return nil, nil, fmt.Errorf("pay: read auth token: %w", err)
	}
	terms, err := binding.ParseScope(ac.Scope)
	if err == nil {
		err = terms.Matches(offer)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("pay: approval does not match the offer: %w", err)
	}
	nonce := binding.Nonce(authToken, digest)
	if p.TamperNonce { // negative test: a nonce not derived from this approval
		nonce = binding.Nonce("not-the-approval", digest)
	}
	ctx := WithNonce(req.Context(), nonce)
	payload, err := p.Client.CreatePaymentPayload(ctx, offer, pr.Resource, pr.Extensions)
	if err != nil {
		return nil, nil, fmt.Errorf("pay: create payload: %w", err)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	out := req.Clone(req.Context())
	out.Header.Set("PAYMENT-SIGNATURE", base64.StdEncoding.EncodeToString(b))
	p.Log.Info("payer: attached payment", "offer_s256", digest, "nonce", nonce, "amount", offer.Amount, "payTo", offer.PayTo)
	return out, &Paid{Offer: offer, OfferDigest: digest, AuthToken: authToken, Nonce: nonce, Payload: payload}, nil
}

// HeaderSize is the size in bytes of all header lines (name: value CRLF).
func HeaderSize(h http.Header) int {
	n := 0
	for k, vs := range h {
		for _, v := range vs {
			n += len(k) + 2 + len(v) + 2
		}
	}
	return n
}
