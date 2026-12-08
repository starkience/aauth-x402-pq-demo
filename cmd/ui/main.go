// Command ui serves the demo's web page: a viewer runs one AAuth + x402
// purchase step by step, approves it as the person, and sees each token,
// signature and check explained.
//
//	ui [-addr 127.0.0.1:8402] [-env .env] [-public]
//
// Simulated mode (stub facilitator, no chain, no keys) is always available.
// Live mode (Base Sepolia, 0.001 test USDC per run) is enabled when the env
// holds RPC_URL, PAYER_PRIVATE_KEY and SELLER_PAY_TO. It then offers the
// public x402.org facilitator, and also our own facilitator when
// FACILITATOR_PRIVATE_KEY is set (its key pays gas); the viewer picks one.
// Keys stay in this process; the page only sees public addresses.
//
// By default it listens on loopback only. -public (for hosting) allows any
// address; ALLOWED_ORIGINS (comma-separated https origins) lets a separately
// hosted copy of the page, e.g. on Vercel, call the API. With -public and
// Live enabled, LIVE_PASSCODE is required, or LIVE_OPEN=true to let anyone
// pay, and LIVE_DAILY_CAP (default 20) limits paid live runs per UTC day. On a host that
// sets PORT, -public with no -addr listens on :$PORT.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
	"github.com/starkience/aauth-x402-pq-demo/internal/envfile"
	"github.com/starkience/aauth-x402-pq-demo/internal/facilitator"
	"github.com/starkience/aauth-x402-pq-demo/internal/live"
	"github.com/starkience/aauth-x402-pq-demo/internal/ui"
)

const simPayTo = "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2"

func main() {
	addr := flag.String("addr", "", "listen address (default 127.0.0.1:8402; with -public and PORT set, :$PORT)")
	envPath := flag.String("env", ".env", "env file for live mode (optional)")
	public := flag.Bool("public", false, "allow a non-loopback listener (hosting)")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *addr == "" {
		*addr = "127.0.0.1:8402"
		if p := os.Getenv("PORT"); p != "" && *public {
			*addr = ":" + p
		}
	}
	if !*public {
		if err := loopbackAddr(*addr); err != nil {
			fail(log, "listen address", err)
		}
	}
	if err := envfile.Load(*envPath); err != nil { // a missing file is not an error
		fail(log, "load env", err)
	}

	opts := ui.Options{Simulated: simulated(log), Log: log}
	self, hosted, err := liveBackends(log)
	if err != nil {
		fail(log, "live backend", err)
	}
	opts.Live, opts.LiveHosted = self, hosted
	live := self != nil || hosted != nil
	opts.LivePasscode = os.Getenv("LIVE_PASSCODE")
	opts.HistoryFile = os.Getenv("HISTORY_FILE")
	open, err := liveOpen(os.Getenv("LIVE_OPEN"))
	if err != nil {
		fail(log, "LIVE_OPEN", err)
	}
	if err := checkSafety(*public, live, opts.LivePasscode, open); err != nil {
		fail(log, "safety", err)
	}
	if opts.AllowedOrigins, err = parseOrigins(os.Getenv("ALLOWED_ORIGINS")); err != nil {
		fail(log, "ALLOWED_ORIGINS", err)
	}
	if opts.LiveDailyCap, err = liveCap(*public, live, os.Getenv("LIVE_DAILY_CAP")); err != nil {
		fail(log, "LIVE_DAILY_CAP", err)
	}

	srv := &http.Server{Addr: *addr, Handler: ui.New(opts).Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Info("demo UI", "open", "http://"+displayAddr(*addr), "live", live, "self_facilitator", self != nil, "public", *public)
	if err := srv.ListenAndServe(); err != nil {
		fail(log, "serve", err)
	}
}

// loopbackAddr accepts only listen addresses on a loopback interface.
func loopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%q is not a loopback address; use -public to serve beyond this machine", addr)
}

// checkSafety refuses a public server that can spend without a passcode,
// unless LIVE_OPEN says so on purpose. Either way the daily cap holds.
func checkSafety(public, live bool, passcode string, open bool) error {
	if public && live && passcode == "" && !open {
		return errors.New("a public server with live mode needs LIVE_PASSCODE, or LIVE_OPEN=true to let anyone pay within LIVE_DAILY_CAP")
	}
	return nil
}

// liveOpen reads LIVE_OPEN: true lets a public server offer live runs to
// anyone, without a passcode, within the daily cap.
func liveOpen(env string) (bool, error) {
	if env == "" {
		return false, nil
	}
	return strconv.ParseBool(env)
}

// parseOrigins reads ALLOWED_ORIGINS: comma-separated https origins whose
// pages may call the API (the static site, e.g. https://x.vercel.app); plain
// http only for localhost, for testing the split on one machine.
func parseOrigins(env string) ([]string, error) {
	var out []string
	for _, o := range strings.Split(env, ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "" {
			continue
		}
		u, err := url.Parse(o)
		local := u != nil && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
		if err != nil || (u.Scheme != "https" && !local) || u.Host == "" || u.Path != "" || u.RawQuery != "" {
			return nil, fmt.Errorf("want https origins like https://site.example (http only for localhost), got %q", o)
		}
		out = append(out, o)
	}
	return out, nil
}

// liveCap is the paid live runs allowed per UTC day; 0 means no cap.
// Public: LIVE_DAILY_CAP, a positive number, default 20; removing the cap
// takes LIVE_DAILY_CAP=none, so a stray 0 cannot do it. Local:
// LIVE_DAILY_CAP if set, no cap otherwise.
func liveCap(public, live bool, env string) (int, error) {
	if !live || env == "none" {
		return 0, nil
	}
	n := 0
	if public {
		n = 20
	}
	if env != "" {
		v, err := strconv.Atoi(env)
		if err != nil {
			return 0, fmt.Errorf("not a number: %q", env)
		}
		n = v
	}
	if n < 0 || (public && n == 0) {
		return 0, fmt.Errorf("must be positive on a public server, or none for no cap, got %d", n)
	}
	return n, nil
}

func displayAddr(addr string) string {
	if len(addr) > 0 && addr[0] == ':' {
		return "localhost" + addr
	}
	return addr
}

// simulated: stub facilitator and a fresh payer key per run; no chain.
func simulated(log *slog.Logger) *ui.Backend {
	return &ui.Backend{
		Payer: "fresh key per run", PayTo: simPayTo,
		Prepare: func(context.Context) (demo.Config, func(), error) {
			f := &demo.StubFacilitator{Network: string(live.Network), Asset: live.USDC}
			fs := httptest.NewServer(f)
			k, err := crypto.GenerateKey()
			if err != nil {
				fs.Close()
				return demo.Config{}, nil, err
			}
			signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(k)))
			if err != nil {
				fs.Close()
				return demo.Config{}, nil, err
			}
			return demo.Config{Log: log, Network: live.Network, FacilitatorURL: fs.URL, PayTo: simPayTo, Price: live.Price,
				Payer: signer, Chain: f.Chain, Simulated: true}, fs.Close, nil
		},
	}
}

// liveBackends builds the live backends from the env: hosted (public
// x402.org facilitator) when RPC_URL, PAYER_PRIVATE_KEY and SELLER_PAY_TO are
// set; self (our facilitator, in-process) when FACILITATOR_PRIVATE_KEY is set
// too. Nil for one that is not configured.
func liveBackends(log *slog.Logger) (self, hosted *ui.Backend, err error) {
	rpc, facKey, payerKey, payTo := os.Getenv("RPC_URL"), os.Getenv("FACILITATOR_PRIVATE_KEY"), os.Getenv("PAYER_PRIVATE_KEY"), os.Getenv("SELLER_PAY_TO")
	if rpc == "" || payerKey == "" || payTo == "" {
		return nil, nil, nil
	}
	signer, err := evmsigners.NewClientSignerFromPrivateKey(payerKey)
	if err != nil {
		return nil, nil, err
	}
	backend := func(facURL string) *ui.Backend {
		return &ui.Backend{
			Payer: signer.Address(), PayTo: payTo, Explorer: live.Explorer, CheckRPC: rpc,
			Prepare: func(context.Context) (demo.Config, func(), error) {
				return live.Config(log, rpc, facURL, payTo, signer), func() {}, nil
			},
		}
	}
	hosted = backend(facilitator.Hosted)
	if facKey != "" {
		facH, _, err := facilitator.New(facKey, rpc, live.Network, log)
		if err != nil {
			return nil, nil, err
		}
		facSrv := httptest.NewServer(facH) // in-process, lives as long as the server
		self = backend(facSrv.URL)
	}
	return self, hosted, nil
}

func fail(log *slog.Logger, msg string, err error) {
	log.Error(msg, "err", err)
	os.Exit(1)
}
