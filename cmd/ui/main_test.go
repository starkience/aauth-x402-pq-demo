package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/starkience/aauth-x402-pq-demo/internal/facilitator"
)

func TestLoopbackAddr(t *testing.T) {
	for _, a := range []string{"127.0.0.1:8402", "localhost:1", "[::1]:8402"} {
		if err := loopbackAddr(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for _, a := range []string{"0.0.0.0:8402", ":8402", "192.168.1.2:80"} {
		if loopbackAddr(a) == nil {
			t.Errorf("%s accepted as loopback", a)
		}
	}
}

func TestPublicLiveNeedsPasscodeOrOptIn(t *testing.T) {
	if checkSafety(true, true, "", false) == nil {
		t.Error("public live without passcode or LIVE_OPEN accepted")
	}
	for _, c := range []struct {
		public, live bool
		code         string
		open         bool
	}{{true, true, "x", false}, {true, true, "", true}, {true, false, "", false}, {false, true, "", false}} {
		if err := checkSafety(c.public, c.live, c.code, c.open); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestLiveOpen(t *testing.T) {
	for env, want := range map[string]bool{"": false, "false": false, "0": false, "true": true, "1": true} {
		got, err := liveOpen(env)
		if err != nil || got != want {
			t.Errorf("liveOpen(%q) = %v, %v; want %v", env, got, err, want)
		}
	}
	if _, err := liveOpen("yes please"); err == nil {
		t.Error("liveOpen accepted garbage")
	}
}

func TestLiveBackendsFromEnv(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	const payer = "0x59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d" // well-known test key, no funds
	t.Setenv("RPC_URL", "http://127.0.0.1:1")
	t.Setenv("PAYER_PRIVATE_KEY", payer)
	t.Setenv("SELLER_PAY_TO", simPayTo)
	t.Setenv("FACILITATOR_PRIVATE_KEY", "")

	self, hosted, err := liveBackends(log)
	if err != nil {
		t.Fatal(err)
	}
	if self != nil || hosted == nil {
		t.Fatalf("no facilitator key: self %v, hosted %v; want hosted only", self != nil, hosted != nil)
	}
	cfg, _, err := hosted.Prepare(context.Background())
	if err != nil || cfg.FacilitatorURL != facilitator.Hosted {
		t.Fatalf("hosted facilitator URL %q, err %v", cfg.FacilitatorURL, err)
	}

	t.Setenv("PAYER_PRIVATE_KEY", "")
	if self, hosted, _ = liveBackends(log); self != nil || hosted != nil {
		t.Fatal("no payer key: live must be off")
	}
}

func TestLiveCap(t *testing.T) {
	cases := []struct {
		public, live bool
		env          string
		want         int
		wantErr      bool
	}{
		{public: true, live: true, env: "", want: 20},
		{public: true, live: true, env: "5", want: 5},
		{public: true, live: true, env: "0", wantErr: true}, // 0 would mean no cap online
		{public: true, live: true, env: "-1", wantErr: true},
		{public: true, live: true, env: "x", wantErr: true},
		{public: false, live: true, env: "", want: 0},  // local: no cap by default
		{public: false, live: true, env: "0", want: 0}, // local: 0 means no cap
		{public: true, live: false, env: "", want: 0},
		{public: true, live: true, env: "none", want: 0}, // no cap, said on purpose
		{public: false, live: true, env: "none", want: 0},
	}
	for _, c := range cases {
		got, err := liveCap(c.public, c.live, c.env)
		if (err != nil) != c.wantErr || (err == nil && got != c.want) {
			t.Errorf("liveCap(%v, %v, %q) = %d, %v; want %d, error %v", c.public, c.live, c.env, got, err, c.want, c.wantErr)
		}
	}
}

func TestParseOrigins(t *testing.T) {
	got, err := parseOrigins(" https://a.vercel.app, https://demo.example/ ,")
	if err != nil || len(got) != 2 || got[0] != "https://a.vercel.app" || got[1] != "https://demo.example" {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{"*", "http://plain.example", "https://a.example/path", "a.example"} {
		if _, err := parseOrigins(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if got, err := parseOrigins("http://127.0.0.1:8500"); err != nil || len(got) != 1 {
		t.Fatalf("local http origin: %v, %v", got, err)
	}
	if got, err := parseOrigins(""); err != nil || got != nil {
		t.Fatalf("empty: %v, %v", got, err)
	}
}
