// Package demo wires one purchase end to end, all parties in-process on
// localhost: agent provider and person server (one origin, as in aauth-go's
// e2e tests), seller (AAuth + x402 on GET /item), agent (aauth-go transport
// with the x402 payer underneath), and a facilitator given by URL.
package demo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/aauth-dev/aauth-go/agentprovider"
	"github.com/aauth-dev/aauth-go/personserver"
	"github.com/ethereum/go-ethereum"
	x402 "github.com/x402-foundation/x402/go/v2"
	x402http "github.com/x402-foundation/x402/go/v2/http"
	nethttpmw "github.com/x402-foundation/x402/go/v2/http/nethttp"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"
	evmserver "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/server"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
	"github.com/starkience/aauth-x402-pq-demo/internal/pay"
	"github.com/starkience/aauth-x402-pq-demo/internal/seller"
)

// Purchase is what the person is asked to approve.
type Purchase struct {
	Person   string // the person's subject at the PS
	Agent    string // agent identifier
	Resource string
	Terms    binding.Terms
}

// Approver is the person's decision. A false answer carries the reason.
type Approver func(ctx context.Context, p Purchase) (approved bool, reason string)

// Config of one run.
type Config struct {
	Log            *slog.Logger
	Network        x402.Network
	FacilitatorURL string
	PayTo          string
	Price          string // e.g. "$0.001"
	Payer          evm.ClientEvmSigner
	Approve        Approver
	// TokenAlg is the algorithm of the issuing keys: agent provider, person
	// server and seller (agent token, person token, auth token, resource
	// token, receipt). Empty means Ed25519.
	TokenAlg string
	// RequestAlg is the algorithm of the agent's per-request key (RFC 9421
	// signatures; its public key is cnf.jwk in the agent, person and auth
	// tokens). Empty means Ed25519. The key is fresh for each run.
	RequestAlg  string
	TamperNonce bool // negative test: payer uses a nonce not bound to the approval
	// Events, if set, receives each exchange of the agent with the agent
	// provider, person server and seller, the approval request and the
	// payment, as they happen (see Event). Nil changes nothing.
	Events func(Event)
	// Chain returns the chain receipt of tx (live: RPC; tests: synthesized).
	Chain func(ctx context.Context, tx string) (*evidence.ChainReceipt, error)
	// RequestTimeout bounds the agent's purchase request, approval wait
	// included. 0 means 3 minutes.
	RequestTimeout time.Duration
	// Simulated says FacilitatorURL is a StubFacilitator: the transaction
	// and its chain receipt are made up. The evidence package is marked
	// Simulated, and the checker then never reports it verified. Set it
	// whenever the stub is used.
	Simulated bool
}

// Result of one run.
type Result struct {
	Status  int
	Body    string
	Elapsed time.Duration     // the purchase request, from first GET to final response
	Package *evidence.Package // nil unless the purchase was paid
	Records []pay.Record
}

// Run performs one purchase.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	alg := cfg.TokenAlg
	if alg == "" {
		alg = aauth.AlgEd25519
	}

	psSrv, err := startPersonServer(cfg, alg)
	if err != nil {
		return nil, err
	}
	defer psSrv.Close()
	psURL := psSrv.URL

	s, sellerSrv, err := startSeller(cfg, alg, psURL)
	if err != nil {
		return nil, err
	}
	defer sellerSrv.Close()

	ag, err := newAgent(ctx, cfg, psURL, sellerSrv.Listener.Addr().String())
	if err != nil {
		return nil, err
	}
	cfg.Log.Info("parties up", "seller", s.URL, "person_server", psURL, "agent", ag.id, "payer", cfg.Payer.Address())

	start := time.Now()
	timeout := cfg.RequestTimeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	res, err := (&http.Client{Transport: ag.transport, Timeout: timeout}).Get(s.URL + "/item")
	elapsed := time.Since(start)
	if err != nil {
		return &Result{Records: ag.payer.Records}, fmt.Errorf("GET /item: %w", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	out := &Result{Status: res.StatusCode, Body: strings.TrimSpace(string(body)), Records: ag.payer.Records, Elapsed: elapsed}
	if res.StatusCode != http.StatusOK {
		return out, nil
	}

	pkg, err := assembleEvidence(ctx, cfg, ag.payer.Trace, s.URL, psURL)
	if err != nil {
		return out, err
	}
	out.Package = pkg
	return out, nil
}

// startPersonServer starts the agent provider and the person server on one
// origin. The caller closes the server.
func startPersonServer(cfg Config, alg string) (*httptest.Server, error) {
	log := cfg.Log
	psMux := http.NewServeMux()
	psSrv := httptest.NewServer(psMux)
	psURL := psSrv.URL
	fail := func(err error) (*httptest.Server, error) {
		psSrv.Close()
		return nil, err
	}

	apKey, err := aauth.GenerateKey(alg)
	if err != nil {
		return fail(err)
	}
	ap, err := agentprovider.New(agentprovider.Config{HTTPClient: http.DefaultClient, Issuer: psURL, Key: apKey, Registrar: workSessions{}})
	if err != nil {
		return fail(fmt.Errorf("agent provider: %w", err))
	}
	psKey, err := aauth.GenerateKey(alg)
	if err != nil {
		return fail(err)
	}
	var ps *personserver.Server
	ps, err = personserver.New(personserver.Config{
		HTTPClient: http.DefaultClient,
		Issuer:     psURL, Key: psKey, SubjectKey: bytes.Repeat([]byte{42}, 32), Store: personserver.NewMemoryStore(),
		Decider: personserver.DeciderFunc(func(ctx context.Context, r *personserver.TokenRequest) (personserver.Decision, error) {
			if r.Person == "" {
				return personserver.DeferApproval(), nil // new agent: the person binds it first
			}
			if r.Kind != personserver.KindAuthToken {
				return personserver.Allow(personserver.Grant{}), nil
			}
			terms, err := binding.ParseScope(r.Scope)
			if err != nil {
				return personserver.Deny("not a purchase this person server can show: " + err.Error()), nil
			}
			agent := ""
			if r.Agent != nil {
				agent = r.Agent.Subject
			}
			p := Purchase{Person: r.Person, Agent: agent, Resource: r.Resource, Terms: terms}
			if cfg.Events != nil {
				cfg.Events(Event{Kind: "approval", Party: "person-server", Purchase: &p})
			}
			ok, reason := cfg.Approve(ctx, p)
			if !ok {
				log.Info("PERSON SERVER: purchase declined", "reason", reason)
				return personserver.Deny(reason), nil
			}
			log.Info("PERSON SERVER: purchase approved", "person", r.Person, "scope", r.Scope)
			return personserver.Allow(personserver.Grant{}), nil
		}),
		Notify: func(_ context.Context, p *personserver.Pending) {
			if !p.Open() || p.Federation != nil {
				return
			}
			go func() {
				if err := ps.Approve(context.Background(), p.ID, personserver.Grant{Person: "alice"}); err != nil {
					log.Error("ps approve", "err", err)
				}
			}()
		},
		InsecureSkipIdentifierCheck: true,
	})
	if err != nil {
		return fail(fmt.Errorf("person server: %w", err))
	}
	ap.Register(psMux)
	ps.Register(psMux)
	return psSrv, nil
}

// startSeller starts the seller: AAuth + x402 on GET /item. The caller
// closes the server.
func startSeller(cfg Config, alg, psURL string) (*seller.Seller, *httptest.Server, error) {
	sk, err := aauth.GenerateKey(alg)
	if err != nil {
		return nil, nil, err
	}
	sellerKey, err := aauth.NewAgent(aauth.AgentIdentifier{Name: "shop", Domain: "resources.example"}, aauth.WithKey(sk))
	if err != nil {
		return nil, nil, err
	}
	s := &seller.Seller{PSURL: psURL, Key: sellerKey, Log: cfg.Log,
		Verify: aauth.TokenVerifyOptions{Resolver: aauth.NewJWKSResolver(http.DefaultClient), InsecureSkipIdentifierCheck: true}}
	sellerSrv := httptest.NewServer(s)
	s.URL = sellerSrv.URL
	s.Init(nethttpmw.X402Payment(nethttpmw.Config{
		Routes: x402http.RoutesConfig{
			"GET /item": {
				Accepts:     x402http.PaymentOptions{{Scheme: "exact", Price: cfg.Price, Network: cfg.Network, PayTo: cfg.PayTo}},
				Description: "demo item", MimeType: "application/json",
			},
		},
		Facilitator:            x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{URL: cfg.FacilitatorURL}),
		Schemes:                []nethttpmw.SchemeConfig{{Network: cfg.Network, Server: evmserver.NewExactEvmScheme()}},
		SyncFacilitatorOnStart: true,
		Timeout:                90 * time.Second,
		SettlementHandler:      s.Settled,
	}))
	return s, sellerSrv, nil
}

// buyer is the agent side: its identifier, its HTTP transport (aauth-go
// with the x402 payer underneath) and the payer, which keeps the trace.
type buyer struct {
	id        string
	transport http.RoundTripper
	payer     *pay.Payer
}

// newAgent gets an agent token from the agent provider, discovers the
// person server and builds the agent's transport.
func newAgent(ctx context.Context, cfg Config, psURL, sellerHost string) (*buyer, error) {
	reqAlg := cfg.RequestAlg
	if reqAlg == "" {
		reqAlg = aauth.AlgEd25519
	}
	agentKey, err := aauth.GenerateKey(reqAlg)
	if err != nil {
		return nil, err
	}
	observe := func(base http.RoundTripper) http.RoundTripper {
		return &observer{base: base, emit: cfg.Events, seller: sellerHost}
	}
	apc := &agentprovider.Client{BaseURL: psURL, HTTPClient: &http.Client{Transport: observe(withSession{id: "1"})}}
	first, err := apc.Issue(ctx, agentKey, nil)
	if err != nil {
		return nil, fmt.Errorf("agent token: %w", err)
	}
	ac, err := aauth.VerifyAgentToken(ctx, first.AgentToken, aauth.VerifyAgentTokenOptions{Resolver: aauth.NewJWKSResolver(http.DefaultClient)})
	if err != nil {
		return nil, fmt.Errorf("verify agent token: %w", err)
	}
	id, err := aauth.ParseAgentIdentifier(ac.Subject)
	if err != nil {
		return nil, err
	}
	agent, err := aauth.NewAgent(id, aauth.WithKey(agentKey), aauth.WithTokenSource(apc.TokenSource(func(context.Context) (*agentprovider.TokenResponse, error) { return first, nil })))
	if err != nil {
		return nil, err
	}
	psc := aauth.NewPSClient(psURL, agent)
	psc.HTTPClient = &http.Client{Transport: observe(http.DefaultTransport)} // localhost http: aauth-go's guarded default refuses non-https discovery
	psc.PreferWaitSeconds = 5
	if _, err := psc.Discover(ctx); err != nil {
		return nil, fmt.Errorf("ps discover: %w", err)
	}

	xc := x402.Newx402Client().Register(cfg.Network, &pay.NoncedExactScheme{Signer: cfg.Payer})
	payer := &pay.Payer{Base: observe(http.DefaultTransport), Client: xc, Log: cfg.Log, TamperNonce: cfg.TamperNonce}
	if cfg.Events != nil {
		payer.OnPaid = func(p pay.Paid) { cfg.Events(Event{Kind: "payment", Party: "seller", Paid: &p}) }
	}
	verify := aauth.TokenVerifyOptions{Resolver: aauth.NewJWKSResolver(http.DefaultClient), InsecureSkipIdentifierCheck: true}
	tr := aauth.NewTransport(agent, psc)
	tr.ResourceVerify, tr.AuthVerify = verify, verify
	tr.Base = payer
	tr.Payment = aauth.PaymentHandlerFunc(func(context.Context, *aauth.PaymentRequiredError) error {
		return nil // the payer attaches the payment to the retry; see pay.Payer
	})
	return &buyer{id: agent.ID.String(), transport: tr, payer: payer}, nil
}

// assembleEvidence builds the evidence package from the payer's trace: key
// snapshots of the three issuers and the chain receipt of the settlement.
func assembleEvidence(ctx context.Context, cfg Config, trace pay.Trace, sellerURL, psURL string) (*evidence.Package, error) {
	pkg, err := evidence.Build(trace, sellerURL, psURL, psURL)
	if err != nil {
		return nil, err
	}
	pkg.Simulated = cfg.Simulated
	for _, k := range []struct{ iss, dwk string }{
		{sellerURL, aauth.WellKnownResource}, {psURL, aauth.WellKnownPerson}, {psURL, aauth.WellKnownAgent},
	} {
		ks, err := evidence.Snapshot(ctx, http.DefaultClient, k.iss, k.dwk)
		if err != nil {
			return nil, fmt.Errorf("snapshot %s %s: %w", k.iss, k.dwk, err)
		}
		pkg.Keys = append(pkg.Keys, ks)
	}
	tx, _ := pkg.PaymentResponse["transaction"].(string)
	if tx == "" {
		return nil, errors.New("no transaction in PAYMENT-RESPONSE")
	}
	if pkg.Chain, err = fetchChain(ctx, cfg.Chain, tx); err != nil {
		return nil, err
	}
	return pkg, nil
}

// ChainReceiptError means the payment settled (the facilitator named Tx)
// but its chain receipt could not be read, even after retries: the RPC may
// lag the facilitator. Tx is worth showing; the transfer may well be on
// chain.
type ChainReceiptError struct {
	Tx  string
	Err error
}

func (e *ChainReceiptError) Error() string {
	return fmt.Sprintf("chain receipt for settled tx %s: %v", e.Tx, e.Err)
}

func (e *ChainReceiptError) Unwrap() error { return e.Err }

type retryPolicy struct{ first, max, total time.Duration }

// chainRetry bounds the receipt fetch: about 20 s in all, doubling waits.
var chainRetry = retryPolicy{first: 500 * time.Millisecond, max: 4 * time.Second, total: 20 * time.Second}

// fetchChain reads the chain receipt of tx, retrying while the RPC has not
// caught up with the facilitator (it answers ethereum.NotFound). Other
// errors are returned at once. It stops when ctx ends.
func fetchChain(ctx context.Context, chain func(context.Context, string) (*evidence.ChainReceipt, error), tx string) (*evidence.ChainReceipt, error) {
	p := chainRetry
	deadline := time.Now().Add(p.total)
	wait := p.first
	for {
		r, err := chain(ctx, tx)
		if err == nil {
			return r, nil
		}
		left := time.Until(deadline)
		if !errors.Is(err, ethereum.NotFound) || left <= 0 || ctx.Err() != nil {
			return nil, &ChainReceiptError{Tx: tx, Err: err}
		}
		t := time.NewTimer(min(wait, left))
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, &ChainReceiptError{Tx: tx, Err: errors.Join(err, ctx.Err())}
		case <-t.C:
		}
		wait = min(2*wait, p.max)
	}
}

type workSessions struct{}

func (workSessions) AuthorizeIssue(_ context.Context, r *http.Request, _ *agentprovider.IssueRequest) (*agentprovider.Registration, error) {
	s := r.Header.Get("X-Work-Session")
	if s == "" {
		return nil, errors.New("no work session")
	}
	return &agentprovider.Registration{Name: "buyer-" + s, PS: "http://" + r.Host}, nil
}

func (workSessions) AuthorizeRefresh(context.Context, *agentprovider.RefreshRequest) (*agentprovider.Registration, error) {
	return nil, errors.New("refresh not used")
}

func (workSessions) AuthorizeSubagent(context.Context, *agentprovider.SubagentRequest) (*agentprovider.SubagentGrant, error) {
	return &agentprovider.SubagentGrant{}, nil
}

type withSession struct{ id string }

func (s withSession) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Work-Session", s.id)
	return http.DefaultTransport.RoundTrip(r)
}
