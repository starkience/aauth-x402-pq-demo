// Scenarios: the same purchase, decided or paid in different ways, so the
// page can show where AAuth and x402 stop a purchase and where they let it
// through.

package ui

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

// Scenario names, as the page sends them.
const (
	scApprove   = "approve"    // the person approves on the page (default)
	scPolicy    = "policy"     // the person server approves by the person's rule, no prompt
	scOverLimit = "over-limit" // the rule refuses: the price is above the limit
	scDecline   = "decline"    // the person declines
	scCheat     = "cheat"      // the person approves; the payer's nonce is not bound to the approval
)

var scenarios = map[string]bool{"": true, scApprove: true, scPolicy: true, scOverLimit: true, scDecline: true, scCheat: true}

// Rule limits in USDC base units (6 decimals). The demo's price is 1000
// (0.001 USDC): the policy limit admits it, the over-limit one does not.
const (
	policyLimit    = 10000 // 0.01 USDC
	overLimitLimit = 500   // 0.0005 USDC
)

// manual says the scenario waits for the person on the page.
func manual(sc string) bool { return sc == "" || sc == scApprove || sc == scCheat }

// ruleApprover is the person server deciding by the person's rule: approve
// when the amount is at most limit and the payee is the one the rule names.
func ruleApprover(r *run, limit int64, payTo string) demo.Approver {
	return func(_ context.Context, p demo.Purchase) (bool, string) {
		amt, ok := new(big.Int).SetString(p.Terms.Amount, 10)
		reason := ""
		switch {
		case !ok:
			reason = "the rule could not read the amount"
		case amt.Cmp(big.NewInt(limit)) > 0:
			reason = fmt.Sprintf("over your spending limit: your rule allows up to %s USDC", usdc(limit))
		case payTo != "" && !strings.EqualFold(p.Terms.PayTo, payTo):
			reason = "your rule does not cover this seller"
		}
		if reason != "" {
			r.mu.Lock()
			r.declined = reason
			r.mu.Unlock()
			return false, reason
		}
		return true, ""
	}
}

// autoDecline declines after a pause, so the page shows the approval step
// before the refusal.
func autoDecline(r *run, pause time.Duration) demo.Approver {
	return func(ctx context.Context, _ demo.Purchase) (bool, string) {
		select {
		case <-time.After(pause):
		case <-ctx.Done():
		}
		reason := "declined by the person"
		r.mu.Lock()
		r.declined = reason
		r.mu.Unlock()
		return false, reason
	}
}

// usdc formats base units (6 decimals) as a decimal string.
func usdc(units int64) string {
	s := fmt.Sprintf("%07d", units)
	s = s[:len(s)-6] + "." + s[len(s)-6:]
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

// applyScenario sets the run's approver, payer behaviour and step texts.
func (s *Server) applyScenario(r *run, cfg *demo.Config, sc string) {
	cfg.Approve = s.approver(r)
	switch sc {
	case scPolicy:
		cfg.Approve = ruleApprover(r, policyLimit, cfg.PayTo)
		r.tracker.ApproveNote = fmt.Sprintf("Your person server approved by your spending rule (up to %s USDC at this seller), without asking you.", usdc(policyLimit))
	case scOverLimit:
		cfg.Approve = ruleApprover(r, overLimitLimit, cfg.PayTo)
		r.tracker.ApproveNote = fmt.Sprintf("Your person server checks your spending rule: up to %s USDC at this seller.", usdc(overLimitLimit))
		r.tracker.RefuseNote = fmt.Sprintf("Over your spending limit: your rule allows up to %s USDC. No auth token was issued, so nothing can be paid.", usdc(overLimitLimit))
	case scDecline:
		cfg.Approve = autoDecline(r, 2*time.Second)
		r.tracker.ApproveNote = "You see the exact terms and say no."
		r.tracker.RefuseNote = "You said no. No auth token was issued, so nothing can be paid."
	case scCheat:
		cfg.TamperNonce = true
	}
}
