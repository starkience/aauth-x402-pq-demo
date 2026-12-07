// Command demo runs one purchase on Base Sepolia: an agent buys GET /item,
// the person approves the exact purchase at the person server (console
// prompt, or a policy with -approve auto), the payment settles through a
// facilitator with the EIP-3009 nonce bound to the approval, and the evidence
// package is written and checked offline.
//
//	demo [-alg ML-DSA-65|Ed25519] [-request-alg ML-DSA-65|Ed25519] [-approve console|auto] [-max 1000] [-out runs/<time>] [-tamper-nonce] [-facilitator self|hosted|<https URL>]
//
// -facilitator self (default) runs our own facilitator in-process (its key
// pays gas); hosted uses the public x402.org facilitator, an operator we do
// not control, unchanged. Reads .env. All other servers run in-process on
// localhost; the payment is real (testnet).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"math/big"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
	"github.com/starkience/aauth-x402-pq-demo/internal/envfile"
	"github.com/starkience/aauth-x402-pq-demo/internal/facilitator"
	"github.com/starkience/aauth-x402-pq-demo/internal/live"
)

func main() {
	approve := flag.String("approve", "console", "console: ask on this terminal; auto: approve up to -max")
	maxAmount := flag.Int64("max", 1000, "auto policy: highest amount approved, in the asset's smallest unit")
	out := flag.String("out", filepath.Join("runs", time.Now().UTC().Format("20060102T150405Z")), "output folder")
	tamper := flag.Bool("tamper-nonce", false, "negative run: the payer uses a nonce not bound to the approval")
	alg := flag.String("alg", "ML-DSA-65", "issuing keys (agent provider, person server, seller): Ed25519, ML-DSA-44, ML-DSA-65 or ML-DSA-87")
	facFlag := flag.String("facilitator", "self", "self: our facilitator in-process; hosted: "+facilitator.Hosted+"; or any https URL")
	reqAlg := flag.String("request-alg", "ML-DSA-65", "agent's per-request key (RFC 9421 signatures, cnf.jwk): Ed25519, ML-DSA-44, ML-DSA-65 or ML-DSA-87")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := envfile.Load(".env"); err != nil {
		fail(log, "load .env", err)
	}
	ctx := context.Background()
	rpc := must(log, "RPC_URL")

	facURL, self, err := facilitatorChoice(*facFlag)
	if err != nil {
		fail(log, "-facilitator", err)
	}
	if self {
		facH, facAddr, err := facilitator.New(must(log, "FACILITATOR_PRIVATE_KEY"), rpc, live.Network, log)
		if err != nil {
			fail(log, "facilitator", err)
		}
		facSrv := httptest.NewServer(facH)
		defer facSrv.Close()
		facURL = facSrv.URL
		log.Info("facilitator up (self-hosted)", "gas_payer", facAddr)
	} else {
		log.Info("facilitator (external)", "url", facURL)
	}

	signer, err := evmsigners.NewClientSignerFromPrivateKey(must(log, "PAYER_PRIVATE_KEY"))
	if err != nil {
		fail(log, "payer signer", err)
	}

	var approver demo.Approver
	switch *approve {
	case "console":
		approver = consoleApprover()
	case "auto":
		approver = policyApprover(*maxAmount)
	default:
		fail(log, "-approve must be console or auto", nil)
	}

	cfg := live.Config(log, rpc, facURL, must(log, "SELLER_PAY_TO"), signer)
	cfg.Approve, cfg.TamperNonce, cfg.TokenAlg, cfg.RequestAlg = approver, *tamper, *alg, *reqAlg
	res, err := demo.Run(ctx, cfg)
	if res != nil {
		printSizes(res)
		log.Info("RESULT", "status", res.Status, "body", res.Body)
	}
	if err != nil {
		fail(log, "run", err)
	}
	if res.Package == nil {
		fmt.Println("\nNo payment was made, so there is no evidence package.")
		os.Exit(1)
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(log, "mkdir", err)
	}
	path := filepath.Join(*out, "evidence.json")
	if err := res.Package.Save(path); err != nil {
		fail(log, "save evidence", err)
	}
	rep := checker.Check(ctx, res.Package, checker.Options{})
	b, _ := json.MarshalIndent(rep, "", "  ")
	_ = os.WriteFile(filepath.Join(*out, "checker.json"), b, 0o644)
	checker.Print(os.Stdout, rep)
	fmt.Printf("\nEvidence package: %s\nRe-check later: go run ./cmd/checker -rpc env %s\n", path, path)
	if rep.Overall != checker.Verified {
		os.Exit(1)
	}
}

// facilitatorChoice reads -facilitator: "self" (or empty) means our own
// facilitator in-process; "hosted" the public x402.org one; otherwise an
// https URL. Plain http is refused for anything not in-process.
func facilitatorChoice(v string) (u string, self bool, err error) {
	switch v {
	case "", "self":
		return "", true, nil
	case "hosted":
		return facilitator.Hosted, false, nil
	}
	p, err := url.Parse(v)
	if err != nil || p.Scheme != "https" || p.Host == "" {
		return "", false, fmt.Errorf("want self, hosted or an https URL, got %q", v)
	}
	return strings.TrimRight(v, "/"), false, nil
}

// consoleApprover asks the person on this terminal.
func consoleApprover() demo.Approver {
	in := bufio.NewReader(os.Stdin)
	return func(_ context.Context, p demo.Purchase) (bool, string) {
		fmt.Printf("\n----- Person server: approval request for %s -----\n", p.Person)
		fmt.Printf("  Agent    %s\n", p.Agent)
		fmt.Printf("  Seller   %s\n", p.Resource)
		fmt.Printf("  Amount   %s\n", human(p.Terms.Asset, p.Terms.Amount))
		fmt.Printf("  Asset    %s\n", p.Terms.Asset)
		fmt.Printf("  Pay to   %s\n", p.Terms.PayTo)
		fmt.Printf("  Offer    sha-256 %s\n", p.Terms.OfferDigest)
		fmt.Print("Approve this purchase? [y/N] ")
		line, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
			return true, ""
		}
		return false, "declined by the person"
	}
}

// policyApprover approves any purchase up to max (smallest units).
func policyApprover(max int64) demo.Approver {
	return func(_ context.Context, p demo.Purchase) (bool, string) {
		v, ok := new(big.Int).SetString(p.Terms.Amount, 10)
		if !ok || v.Cmp(big.NewInt(max)) > 0 {
			return false, fmt.Sprintf("policy: amount %s above %d", p.Terms.Amount, max)
		}
		fmt.Printf("\n[policy] approved %s to %s (limit %d)\n", human(p.Terms.Asset, p.Terms.Amount), p.Terms.PayTo, max)
		return true, ""
	}
}

// human renders amounts of known assets (Base Sepolia USDC, 6 decimals).
func human(asset, amount string) string {
	if strings.EqualFold(asset, "eip155:84532/0x036CbD53842c5426634e7929541eC2318f3dCF7e") {
		v, ok := new(big.Float).SetString(amount)
		if ok {
			v.Quo(v, big.NewFloat(1e6))
			return fmt.Sprintf("%s USDC (%s smallest units)", v.Text('f', 6), amount)
		}
	}
	return amount + " (smallest units)"
}

func printSizes(res *demo.Result) {
	fmt.Println("\n--- header sizes (bytes, approx. on the wire) ---")
	for _, r := range res.Records {
		path := r.URL
		if i := strings.Index(path, "/item"); i >= 0 {
			path = path[i:]
		}
		fmt.Printf("%s %s -> %d | request headers %d | response headers %d\n", r.Method, path, r.Status, r.ReqHeaderSize, r.ResHeaderSize)
		keys := make([]string, 0, len(r.Largest))
		for k := range r.Largest {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("    %-26s %d\n", k, r.Largest[k])
		}
	}
}

func must(log *slog.Logger, k string) string {
	v := os.Getenv(k)
	if v == "" {
		fail(log, "missing env "+k, nil)
	}
	return v
}

func fail(log *slog.Logger, msg string, err error) {
	log.Error(msg, "err", err)
	os.Exit(1)
}
