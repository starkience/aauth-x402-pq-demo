package demo

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/starkience/aauth-x402-pq-demo/internal/pay"
)

// Event is one observable moment of a run, reported through Config.Events.
// It carries raw facts only; internal/ui turns them into explained steps.
type Event struct {
	Kind     string // "request" | "response" | "approval" | "payment"
	Party    string // server side of an exchange: "agent-provider" | "person-server" | "seller"
	Method   string
	URL      string
	Status   int         // on "response"
	Header   http.Header // request headers on "request", response headers on "response"
	Body     []byte      // on "response" from agent-provider / person-server, capped at maxBody
	ReqBytes int         // on "response": all request header lines
	ResBytes int         // on "response": all response header lines
	Purchase *Purchase   // on "approval"
	Paid     *pay.Paid   // on "payment"
}

const maxBody = 256 << 10

// observer reports the exchanges an agent-side client makes. Metadata and
// JWKS fetches are not reported.
type observer struct {
	base   http.RoundTripper
	emit   func(Event)
	seller string // host of the seller
}

func (o *observer) party(r *http.Request) string {
	if r.URL.Host == o.seller {
		return "seller"
	}
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, "/ap/") && !strings.HasSuffix(p, "jwks.json"):
		return "agent-provider"
	case strings.HasPrefix(p, "/ps/") && !strings.HasSuffix(p, "jwks.json"):
		return "person-server"
	}
	return ""
}

func (o *observer) RoundTrip(req *http.Request) (*http.Response, error) {
	party := o.party(req)
	if party == "" || o.emit == nil {
		return o.base.RoundTrip(req)
	}
	o.emit(Event{Kind: "request", Party: party, Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone()})
	res, err := o.base.RoundTrip(req)
	if err != nil {
		return res, err
	}
	e := Event{Kind: "response", Party: party, Method: req.Method, URL: req.URL.String(), Status: res.StatusCode,
		Header: res.Header.Clone(), ReqBytes: pay.HeaderSize(req.Header), ResBytes: pay.HeaderSize(res.Header)}
	// Seller bodies are read only for a 403: its text says why the seller refused.
	if (party != "seller" || res.StatusCode == http.StatusForbidden) && res.Body != nil {
		b, rerr := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if rerr != nil {
			return nil, rerr
		}
		res.Body = io.NopCloser(bytes.NewReader(b))
		e.Body = b[:min(len(b), maxBody)]
	}
	o.emit(e)
	return res, nil
}
