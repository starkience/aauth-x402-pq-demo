package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	aauth "github.com/aauth-dev/aauth-go"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

// Backend prepares the payment side of one run: simulated (stub
// facilitator) or live (Base Sepolia).
type Backend struct {
	// Prepare returns a Config with Network, FacilitatorURL, PayTo, Price,
	// Payer and Chain set, and a cleanup func. Called once per run.
	Prepare  func(ctx context.Context) (demo.Config, func(), error)
	Payer    string // public address, shown in the page
	PayTo    string
	Explorer string // tx URL prefix, e.g. https://sepolia.basescan.org/tx/; "" if not on chain
	// CheckRPC, when set, lets the checker re-fetch the chain receipt
	// instead of trusting the one in the evidence package.
	CheckRPC string
}

// Options configure the server.
type Options struct {
	Simulated       *Backend      // required
	Live            *Backend      // live through our own facilitator; nil: not offered
	LiveHosted      *Backend      // live through the public x402.org facilitator; nil: not offered
	ApprovalTimeout time.Duration // 0: 5 minutes
	MaxRuns         int           // concurrent runs; 0: 8. Live runs on our own facilitator are one at a time.
	LivePasscode    string        // non-empty: live runs need it
	LiveDailyCap    int           // >0: live runs per UTC day
	AbandonAfter    time.Duration // no viewer this long: the run stops waiting for approval; 0: 30s
	AllowedOrigins  []string      // origins (e.g. https://site.vercel.app) whose pages may call /api/; none: same origin only
	Log             *slog.Logger
	// HistoryFile keeps the recent live runs across restarts; "": memory only.
	HistoryFile string
}

// Done ends a run's event stream.
type Done struct {
	Paid      bool            `json:"paid"`
	Status    int             `json:"status"`
	Reason    string          `json:"reason,omitempty"`
	Report    *checker.Report `json:"report,omitempty"`
	ElapsedMS int64           `json:"elapsed_ms"`
	// WaitMS is the time the run waited for the person's decision (or the
	// rule's), part of ElapsedMS.
	WaitMS int64 `json:"wait_ms"`
	// Requests counts the agent's HTTP requests, by server party.
	Requests map[string]int `json:"requests,omitempty"`
	Tx       string         `json:"tx,omitempty"`
	Explorer string         `json:"explorer,omitempty"`
}

// Server runs purchases for the page.
type Server struct {
	o Options

	mu         sync.Mutex
	runs       map[string]*run
	order      []string
	active     int
	selfActive bool // a live run on our own facilitator is in progress
	liveDay    string
	liveCount  int

	wrongSince time.Time // start of the current wrong-passcode window
	wrongCount int
	lockUntil  time.Time // live refused for everyone until then

	history []historyEntry // recent live runs, newest first
}

const keepRuns = 32

// New returns a Server.
func New(o Options) *Server {
	if o.ApprovalTimeout == 0 {
		o.ApprovalTimeout = 5 * time.Minute
	}
	if o.MaxRuns == 0 {
		o.MaxRuns = 8
	}
	if o.AbandonAfter == 0 {
		o.AbandonAfter = 30 * time.Second
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Server{o: o, runs: map[string]*run{}, history: loadHistory(o.HistoryFile)}
}

// Handler serves the API and the page.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("POST /api/run", s.start)
	mux.HandleFunc("GET /api/runs/{id}/events", s.events)
	mux.HandleFunc("POST /api/runs/{id}/approval", s.approval)
	mux.HandleFunc("GET /api/runs/{id}/evidence.json", s.export(func(r *run) []byte { return r.pkgJSON }))
	mux.HandleFunc("GET /api/runs/{id}/checker.json", s.export(func(r *run) []byte { return r.reportJSON }))
	mux.HandleFunc("GET /api/history", s.historyList)
	mux.HandleFunc("GET /api/history/{id}", s.historyRun)
	mux.HandleFunc("OPTIONS /api/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	registerPage(mux)
	return securityHeaders(s.cors(mux))
}

// cors lets pages on AllowedOrigins call the API (no cookies are used, so no
// credentials are allowed). Other origins get no grant.
func (s *Server) cors(h http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, o := range s.o.AllowedOrigins {
		allowed[strings.TrimRight(o, "/")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Add("Vary", "Origin")
			if o := r.Header.Get("Origin"); o != "" && allowed[o] {
				w.Header().Set("Access-Control-Allow-Origin", o)
				if r.Method == http.MethodOptions {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
					w.Header().Set("Access-Control-Max-Age", "600")
				}
			}
		}
		h.ServeHTTP(w, r)
	})
}

// csp: scripts and styles from this server only (inline style attributes
// are used for bar widths), no framing, no external connections.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", csp)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

type startReq struct {
	Mode       string `json:"mode"`
	TokenAlg   string `json:"token_alg"`
	RequestAlg string `json:"request_alg"`
	Passcode   string `json:"passcode"`
	// Facilitator picks the live backend: "self", "hosted", or "" for the
	// first one offered (self before hosted).
	Facilitator string `json:"facilitator"`
	// Scenario picks how the purchase is decided and paid (scenario.go);
	// "" is the person approving on the page.
	Scenario string `json:"scenario"`
}

// liveBackends lists the live backends offered, self before hosted.
func (s *Server) liveBackends() (names []string, byName map[string]*Backend) {
	byName = map[string]*Backend{}
	for _, c := range []struct {
		name string
		b    *Backend
	}{{"self", s.o.Live}, {"hosted", s.o.LiveHosted}} {
		if c.b != nil {
			names = append(names, c.name)
			byName[c.name] = c.b
		}
	}
	return names, byName
}

var allowedAlgs = map[string]bool{aauth.AlgEd25519: true, aauth.AlgMLDSA44: true, aauth.AlgMLDSA65: true, aauth.AlgMLDSA87: true}

func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	today := s.liveCount
	if s.liveDay != utcDay() {
		today = 0
	}
	s.mu.Unlock()
	names, _ := s.liveBackends()
	writeJSON(w, http.StatusOK, map[string]any{
		"live": len(names) > 0, "live_facilitators": names,
		"live_passcode_required": s.o.LivePasscode != "", "live_daily_cap": s.o.LiveDailyCap, "live_runs_today": today,
		"approval_timeout_s": int(s.o.ApprovalTimeout.Seconds()),
		"steps":              stepList(),
	})
}

func (s *Server) start(w http.ResponseWriter, req *http.Request) {
	var sr startReq
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&sr); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body")
		return
	}
	if !allowedAlgs[sr.TokenAlg] || !allowedAlgs[sr.RequestAlg] {
		writeErr(w, http.StatusBadRequest, "unknown algorithm")
		return
	}
	if !scenarios[sr.Scenario] {
		writeErr(w, http.StatusBadRequest, "unknown scenario")
		return
	}
	var b *Backend
	live, self := false, false
	switch sr.Mode {
	case "simulated":
		b = s.o.Simulated
	case "live":
		names, byName := s.liveBackends()
		if len(names) == 0 {
			writeErr(w, http.StatusBadRequest, "live mode is not available on this server")
			return
		}
		fac := sr.Facilitator
		if fac == "" {
			fac = names[0]
		}
		if byName[fac] == nil {
			writeErr(w, http.StatusBadRequest, "that facilitator is not offered on this server")
			return
		}
		if s.o.LivePasscode != "" {
			switch s.checkPasscode(sr.Passcode) {
			case passLocked:
				writeErr(w, http.StatusTooManyRequests, "too many wrong passcodes; live mode is locked for a minute")
				return
			case passWrong:
				writeErr(w, http.StatusForbidden, "wrong passcode for live mode")
				return
			}
		}
		b, live, self = byName[fac], true, fac == "self"
	default:
		writeErr(w, http.StatusBadRequest, "mode must be simulated or live")
		return
	}

	s.mu.Lock()
	switch {
	case s.active >= s.o.MaxRuns:
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, "too many runs in progress; try again shortly")
		return
	case self && s.selfActive:
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, "a live run is in progress; try again shortly")
		return
	}
	if live {
		if s.liveDay != utcDay() {
			s.liveDay, s.liveCount = utcDay(), 0
		}
		if s.o.LiveDailyCap > 0 && s.liveCount >= s.o.LiveDailyCap {
			s.mu.Unlock()
			writeErr(w, http.StatusTooManyRequests, "the daily limit of live runs is reached")
			return
		}
		s.liveCount++
		s.selfActive = s.selfActive || self
	}
	s.active++
	r := &run{id: newID(), live: live, self: self, subs: map[chan event]struct{}{}, tracker: NewTracker(), decide: make(chan bool, 1),
		abandonAfter: s.o.AbandonAfter, abandoned: make(chan struct{}),
		started: time.Now(), scenario: sr.Scenario, tokenAlg: sr.TokenAlg, requestAlg: sr.RequestAlg}
	if live {
		r.fac = sr.Facilitator
		if r.fac == "" {
			r.fac = map[bool]string{true: "self", false: "hosted"}[self]
		}
	}
	r.mu.Lock()
	r.watchers() // nobody watches yet
	r.mu.Unlock()
	s.runs[r.id] = r
	s.order = append(s.order, r.id)
	s.prune()
	s.mu.Unlock()

	go s.execute(r, b, sr)
	writeJSON(w, http.StatusCreated, map[string]string{"id": r.id})
}

// prune drops the oldest finished runs until at most keepRuns remain;
// unfinished runs are kept (at most MaxRuns of them). Caller holds s.mu.
func (s *Server) prune() {
	excess := len(s.order) - keepRuns
	if excess <= 0 {
		return
	}
	kept := s.order[:0]
	for _, id := range s.order {
		r := s.runs[id]
		r.mu.Lock()
		fin := r.finished
		r.mu.Unlock()
		if fin && excess > 0 {
			delete(s.runs, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var urlRE = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// redact hides URLs in messages for the page: an RPC URL carries its API key.
func redact(s string) string { return urlRE.ReplaceAllString(s, "<url hidden>") }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
