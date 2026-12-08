// Package ui serves the demo's web page: it runs a purchase, streams each
// step with a plain-language explanation, and lets the viewer approve it.
package ui

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	aauth "github.com/aauth-dev/aauth-go"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
	"github.com/starkience/aauth-x402-pq-demo/internal/receipt"
)

// Artifact is a token, header or value behind a step, decoded for display.
type Artifact struct {
	Name   string         `json:"name"`
	Value  string         `json:"value"`
	Header map[string]any `json:"header,omitempty"`
	Claims map[string]any `json:"claims,omitempty"`
	Alg    string         `json:"alg,omitempty"`
	Class  string         `json:"class,omitempty"`
	Bytes  int            `json:"bytes"`
}

// Step is one numbered step of the purchase as the page shows it.
type Step struct {
	N         int            `json:"n"`
	State     string         `json:"state"` // pending | waiting | done | refused | failed
	From      string         `json:"from"`
	To        string         `json:"to"`
	Title     string         `json:"title"`
	Explain   string         `json:"explain"`
	Tag       string         `json:"tag"` // standard | our design
	Spec      string         `json:"spec"`
	Status    int            `json:"status,omitempty"`
	ReqBytes  int            `json:"req_bytes,omitempty"`
	ResBytes  int            `json:"res_bytes,omitempty"`
	Largest   map[string]int `json:"largest,omitempty"`
	Artifacts []Artifact     `json:"artifacts,omitempty"`
	Purchase  *demo.Purchase `json:"purchase,omitempty"`
	Tx        string         `json:"tx,omitempty"`
	Message   *Message       `json:"message,omitempty"`
	// DurMS is the time from the agent's request to the server's response.
	// For step 8 it includes the seller's call to the facilitator, which
	// verifies and settles the payment before the seller answers.
	DurMS int64 `json:"dur_ms,omitempty"`
}

// Message is the HTTP exchange behind a step, as it went over the wire.
type Message struct {
	Request  *HTTPPart `json:"request,omitempty"`
	Response *HTTPPart `json:"response,omitempty"`
}

// HTTPPart is one HTTP message: its first line, headers and (for token
// responses) body.
type HTTPPart struct {
	Line    string       `json:"line"`
	Headers []HeaderLine `json:"headers"`
	Body    string       `json:"body,omitempty"`
}

// HeaderLine is one header field.
type HeaderLine struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

const maxShownBody = 64 << 10

// Parties, as the page names them.
const (
	pAgent       = "agent"
	pProvider    = "agent-provider"
	pPersonSrv   = "person-server"
	pPerson      = "person"
	pSeller      = "seller"
	pFacilitator = "facilitator"
	pChain       = "chain"
	pChecker     = "checker"
)

type meta struct{ title, from, to, tag, spec, explain string }

var steps = map[int]meta{
	1: {"Agent gets its agent token", pAgent, pProvider, "standard", "AAuth Protocol: agent token",
		"The agent provider signs a token naming the agent and its public key. Here it shares a server with the person server."},
	2: {"Agent asks for the item", pAgent, pSeller, "standard", "AAuth Protocol; RFC 9421 HTTP Message Signatures; Signature-Key",
		"Signed with the agent's key. The seller answers 401: acting for whom?"},
	3: {"Agent gets a person token", pAgent, pPersonSrv, "standard", "AAuth Protocol: person token",
		"The person server vouches that the agent acts for a person (pseudonymous id)."},
	4: {"Seller sends its offer", pSeller, pAgent, "standard", "x402 v2 (402, PAYMENT-REQUIRED); AAuth Protocol: resource token",
		"402 with the x402 offer, plus a resource token signing the same terms. Terms in AAuth scope: our design."},
	5: {"Person approves the purchase", pPersonSrv, pPerson, "standard", "AAuth Protocol: person server decision",
		"You see the exact terms. Without your yes, nothing is paid."},
	6: {"Person server issues the approval", pPersonSrv, pAgent, "standard", "AAuth Protocol: auth token",
		"The auth token: a signed approval of this offer, bound to the agent's key."},
	7: {"Payer signs the payment", pAgent, pSeller, "our design", "x402 v2 exact scheme (EVM, EIP-3009); nonce derivation: this demo",
		"A USDC transfer authorization (EIP-3009, secp256k1) whose nonce is derived from the approval."},
	8: {"Agent pays and shows the approval", pAgent, pSeller, "standard", "AAuth Protocol; x402 v2 (PAYMENT-SIGNATURE); RFC 9421",
		"One signed request carries approval and payment. The seller checks they match."},
	9: {"Facilitator settles on Base Sepolia", pFacilitator, pChain, "standard", "x402 v2 facilitator /settle; EIP-3009 transferWithAuthorization",
		"The facilitator submits the transfer; the approval-derived nonce lands on chain."},
	10: {"Seller returns the item and a receipt", pSeller, pAgent, "standard", "x402 offer-receipt extension (JWS)",
		"Signed with the seller's AAuth key. Key id instead of a DID: our deviation."},
	11: {"Checker verifies the evidence", pChecker, pChain, "our design", "This demo's checker (verified / contradicted / indeterminate)",
		"Signatures against the keys recorded in this run, nonce, payment and chain logs. Live runs re-fetch the receipt from Base Sepolia."},
}

func newStep(n int, state string) Step {
	m := steps[n]
	return Step{N: n, State: state, From: m.from, To: m.to, Title: m.title, Explain: m.explain, Tag: m.tag, Spec: m.spec}
}

// Tracker turns demo events into steps. It is not safe for concurrent use.
type Tracker struct {
	sellerReq   http.Header           // headers of the last request to the seller
	lastReq     map[string]demo.Event // last request event, by party
	paidPending bool                  // the last seller request carried a payment
	seen        map[int]bool
	agentKeyAlg string
	reqAt       map[string]time.Time // when the last request to each party left
	now         func() time.Time

	// Requests counts the agent's HTTP requests, by server party.
	Requests map[string]int
	// DecisionMS is the time the person server waited for the decision,
	// inside the token request of step 6; step 6's duration leaves it out.
	DecisionMS int64

	PaymentSent bool   // the payer attached a payment to a request
	SettleError string // the seller's or facilitator's reason when a paid request failed
	// SellerRefused: the seller answered 403 to the paid request. Its
	// handler runs before settlement, so nothing was settled.
	SellerRefused bool

	// Scenario texts for step 5 (scenario.go). Empty: the person decides
	// on the page.
	ApproveNote string
	RefuseNote  string
}

// NewTracker returns a Tracker for one run.
func NewTracker() *Tracker {
	return &Tracker{seen: map[int]bool{}, lastReq: map[string]demo.Event{}, reqAt: map[string]time.Time{},
		Requests: map[string]int{}, now: time.Now}
}

var jwtRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)

// Feed returns the step updates an event causes.
func (t *Tracker) Feed(e demo.Event) []Step {
	switch e.Kind {
	case "approval":
		if t.ApproveNote != "" {
			s := newStep(5, "pending")
			s.Explain = t.ApproveNote
			return []Step{s}
		}
		s := newStep(5, "waiting")
		s.Explain = "Waiting for the person: approve or decline the exact terms below."
		s.Purchase = e.Purchase
		return []Step{s}
	case "payment":
		t.PaymentSent = true
		s := newStep(7, "done")
		if p := e.Paid; p != nil {
			s.Artifacts = append(s.Artifacts,
				Artifact{Name: "Nonce (from the approval)", Value: p.Nonce, Bytes: len(p.Nonce),
					Claims: map[string]any{"construction": `SHA-256("x402-aauth-approval-v1" ‖ 0 ‖ SHA-256(auth token) ‖ 0 ‖ offer_s256)`, "offer_s256": p.OfferDigest}},
				Artifact{Name: "EIP-3009 authorization", Value: compactJSON(p.Payload.Payload), Claims: p.Payload.Payload,
					Alg: "secp256k1 (EIP-712)", Class: "classical", Bytes: len(compactJSON(p.Payload.Payload))})
		}
		return []Step{s}
	case "request":
		return t.request(e)
	case "response":
		return t.response(e)
	}
	return nil
}

func (t *Tracker) request(e demo.Event) []Step {
	t.lastReq[e.Party] = e
	t.reqAt[e.Party] = t.now()
	t.Requests[e.Party]++
	switch e.Party {
	case pProvider:
		return t.pending(1)
	case pPersonSrv:
		switch path := urlPath(e.URL); {
		case strings.HasSuffix(path, "/ps/person"):
			return t.pending(3)
		case strings.HasSuffix(path, "/ps/token"):
			return t.pending(6)
		}
	case pSeller:
		t.sellerReq = e.Header
		t.paidPending = e.Header.Get("PAYMENT-SIGNATURE") != ""
		switch {
		case t.paidPending:
			return t.pending(8)
		case !t.seen[2]:
			return t.pending(2)
		case !t.seen[4]:
			return t.pending(4)
		}
	}
	return nil
}

func (t *Tracker) pending(n int) []Step {
	if t.seen[n] {
		return nil
	}
	return []Step{newStep(n, "pending")}
}

func (t *Tracker) finish(s Step) Step {
	t.seen[s.N] = true
	return s
}

func (t *Tracker) response(e demo.Event) []Step {
	if e.Party == pSeller {
		return t.sellerResponse(e)
	}
	toks := jwtsIn(string(e.Body))
	var out []Step
	for _, tok := range toks {
		h, _, _ := DecodeJOSE(tok)
		switch h["typ"] {
		case aauth.TypAgent:
			if !t.seen[1] {
				s := t.exchange(newStep(1, "done"), e)
				s.Artifacts = []Artifact{t.jwt("Agent token", tok)}
				out = append(out, t.finish(s))
			}
		case aauth.TypPerson:
			if !t.seen[3] {
				s := t.exchange(newStep(3, "done"), e)
				s.Artifacts = []Artifact{t.jwt("Person token", tok)}
				out = append(out, t.finish(s))
			}
		case aauth.TypAuth:
			if !t.seen[6] {
				s5 := newStep(5, "done")
				if t.ApproveNote != "" {
					s5.Explain = t.ApproveNote
				}
				out = append(out, t.finish(s5))
				s := t.exchange(newStep(6, "done"), e)
				s.Artifacts = []Artifact{t.jwt("Auth token", tok)}
				out = append(out, t.finish(s))
			}
		}
	}
	if e.Status >= 400 && strings.HasPrefix(urlPath(e.URL), "/ps/") && !t.seen[6] && len(out) == 0 {
		s := newStep(5, "refused")
		s.Explain = "The person declined (or did not answer). No auth token was issued, so nothing can be paid."
		if t.RefuseNote != "" {
			s.Explain = t.RefuseNote
		}
		s.Status = e.Status
		out = append(out, t.finish(s))
	}
	return out
}

func (t *Tracker) sellerResponse(e demo.Event) []Step {
	req := t.sellerReq
	switch {
	case t.paidPending:
		t.paidPending = false
		s := t.exchange(newStep(8, "done"), e)
		s.Artifacts = t.requestArtifacts(req, "Auth token")
		if pv := req.Get("PAYMENT-SIGNATURE"); pv != "" {
			s.Artifacts = append(s.Artifacts, Artifact{Name: "PAYMENT-SIGNATURE", Value: pv, Claims: b64JSON(pv), Bytes: len(pv),
				Alg: "secp256k1 (EIP-3009)", Class: "classical"})
		}
		if e.Status == http.StatusForbidden {
			t.SellerRefused = true
			t.SettleError = failureCause(e)
			s.State = "refused"
			s.Explain = "The seller refused before settlement"
			if t.SettleError != "" {
				s.Explain += ": " + t.SettleError
			}
			s.Explain += ". Nothing was settled, and no USDC moved."
			return []Step{t.finish(s)}
		}
		if e.Status != http.StatusOK {
			t.SettleError = failureCause(e)
			s.State = "failed"
			s.Explain = settleFailure(e.Status, t.SettleError) + "."
			return []Step{t.finish(s)}
		}
		out := []Step{t.finish(s)}
		pr := e.Header.Get("PAYMENT-RESPONSE")
		resp := b64JSON(pr)
		s9 := newStep(9, "done")
		s9.Tx, _ = resp["transaction"].(string)
		s9.Artifacts = []Artifact{{Name: "PAYMENT-RESPONSE", Value: pr, Claims: resp, Bytes: len(pr)}}
		out = append(out, t.finish(s9))
		s10 := newStep(10, "done")
		s10.ResBytes = e.ResBytes
		s10.Message = &Message{Response: responsePart(e)}
		if ext, ok := resp["extensions"].(map[string]any); ok {
			if rc, ok := receipt.FromExtensions(ext); ok {
				s10.Artifacts = []Artifact{t.jwt("Receipt", rc.Signature)}
			}
		}
		return append(out, t.finish(s10))
	case e.Status == http.StatusUnauthorized && !t.seen[2]:
		s := t.exchange(newStep(2, "done"), e)
		s.Artifacts = t.requestArtifacts(req, "Agent token")
		return []Step{t.finish(s)}
	case e.Status == http.StatusPaymentRequired && !t.seen[4]:
		s := t.exchange(newStep(4, "done"), e)
		if tok := jwtsIn(e.Header.Get("AAuth-Requirement")); len(tok) > 0 {
			s.Artifacts = append(s.Artifacts, t.jwt("Resource token", tok[0]))
		}
		if v := e.Header.Get("PAYMENT-REQUIRED"); v != "" {
			s.Artifacts = append(s.Artifacts, Artifact{Name: "PAYMENT-REQUIRED", Value: v, Claims: b64JSON(v), Bytes: len(v)})
		}
		s.Artifacts = append(s.Artifacts, t.requestArtifacts(req, "Person token")...)
		return []Step{t.finish(s)}
	}
	return nil
}

// exchange copies the sizes of an exchange onto s.
func (t *Tracker) exchange(s Step, e demo.Event) Step {
	s.Status, s.ReqBytes, s.ResBytes = e.Status, e.ReqBytes, e.ResBytes
	if at, ok := t.reqAt[e.Party]; ok {
		s.DurMS = max(1, t.now().Sub(at).Milliseconds())
		if s.N == 6 {
			s.DurMS = max(1, s.DurMS-t.DecisionMS)
		}
	}
	s.Message = &Message{Response: responsePart(e)}
	if r, ok := t.lastReq[e.Party]; ok {
		s.Message.Request = requestPart(r)
	}
	s.Largest = map[string]int{}
	var req http.Header
	if e.Party == pSeller {
		req = t.sellerReq
	}
	for _, h := range []string{"Signature-Key", "Signature", "PAYMENT-SIGNATURE"} {
		if v := req.Get(h); v != "" {
			s.Largest["req "+h] = len(h) + 2 + len(v)
		}
	}
	for _, h := range []string{"AAuth-Requirement", "PAYMENT-REQUIRED", "PAYMENT-RESPONSE"} {
		if v := e.Header.Get(h); v != "" {
			s.Largest["res "+h] = len(h) + 2 + len(v)
		}
	}
	return s
}

// requestPart renders a request event as its request line and headers;
// Host comes first, as on the wire, the rest in name order.
func requestPart(e demo.Event) *HTTPPart {
	target, host := "/", ""
	if u, err := url.Parse(e.URL); err == nil {
		target, host = u.RequestURI(), u.Host
	}
	p := &HTTPPart{Line: e.Method + " " + target + " HTTP/1.1"}
	if host != "" {
		p.Headers = append(p.Headers, HeaderLine{"Host", host})
	}
	p.Headers = append(p.Headers, headerLines(e.Header)...)
	return p
}

// responsePart renders a response event as its status line, headers and,
// for token endpoints, body.
func responsePart(e demo.Event) *HTTPPart {
	p := &HTTPPart{Line: fmt.Sprintf("HTTP/1.1 %d %s", e.Status, http.StatusText(e.Status)), Headers: headerLines(e.Header)}
	if len(e.Body) > 0 {
		b := e.Body
		if len(b) > maxShownBody {
			b = b[:maxShownBody]
		}
		p.Body = string(b)
	}
	return p
}

func headerLines(h http.Header) []HeaderLine {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	var out []HeaderLine
	for _, k := range names {
		for _, v := range h[k] {
			out = append(out, HeaderLine{k, v})
		}
	}
	return out
}

// requestArtifacts: the token presented in Signature-Key and the request signature.
func (t *Tracker) requestArtifacts(req http.Header, tokenName string) []Artifact {
	var out []Artifact
	if tok := jwtsIn(req.Get("Signature-Key")); len(tok) > 0 {
		out = append(out, t.jwt(tokenName, tok[0]))
	}
	if sig := req.Get("Signature"); sig != "" {
		out = append(out, Artifact{Name: "Request signature (RFC 9421)", Value: sig, Alg: t.agentKeyAlg,
			Class: checker.Class(t.agentKeyAlg), Bytes: len(sig),
			Claims: map[string]any{"Signature-Input": req.Get("Signature-Input")}})
	}
	return out
}

// jwt decodes tok into an artifact and remembers the agent's key algorithm.
func (t *Tracker) jwt(name, tok string) Artifact {
	h, c, _ := DecodeJOSE(tok)
	alg, _ := h["alg"].(string)
	if cnf, ok := c["cnf"].(map[string]any); ok && t.agentKeyAlg == "" {
		if jwk, ok := cnf["jwk"].(map[string]any); ok {
			t.agentKeyAlg, _ = jwk["alg"].(string)
		}
	}
	return Artifact{Name: name, Value: tok, Header: h, Claims: c, Alg: alg, Class: checker.Class(alg), Bytes: len(tok)}
}

// DecodeJOSE decodes the header and payload of a compact JWS/JWT.
func DecodeJOSE(s string) (header, claims map[string]any, ok bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return nil, nil, false
	}
	if json.Unmarshal(b64url(parts[0]), &header) != nil || json.Unmarshal(b64url(parts[1]), &claims) != nil {
		return nil, nil, false
	}
	return header, claims, true
}

func b64url(s string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return nil
	}
	return b
}

// b64JSON decodes an x402 header (standard base64 of JSON).
func b64JSON(v string) map[string]any {
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func jwtsIn(s string) []string { return jwtRe.FindAllString(s, -1) }

func compactJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func urlPath(u string) string {
	r, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return u
	}
	return r.URL.Path
}

// failureCause reads the reason x402 gives for a failed paid request: the
// error in PAYMENT-REQUIRED or PAYMENT-RESPONSE, else the response body.
func failureCause(e demo.Event) string {
	for _, h := range []string{"PAYMENT-RESPONSE", "PAYMENT-REQUIRED"} {
		m := b64JSON(e.Header.Get(h))
		for _, k := range []string{"errorReason", "error", "errorMessage"} {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
	}
	if b := strings.TrimSpace(string(e.Body)); b != "" && len(b) < 300 {
		return b
	}
	return ""
}
