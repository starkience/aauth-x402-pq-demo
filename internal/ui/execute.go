// Running one purchase and turning its result into the final event.

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

func (s *Server) execute(r *run, b *Backend, sr startReq) {
	var last event // the run's final event, sent after the run's slot is released
	defer func() { s.finish(r, last) }()
	end := func(name string, v any) { last = event{name, mustJSON(v)} }
	// A panic ends this run only, never the server; its value stays in the log.
	defer func() {
		if p := recover(); p != nil {
			s.o.Log.Error("run panicked", "run", r.id, "panic", p)
			end("error", map[string]string{"message": "internal error; the run stopped"})
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), s.o.ApprovalTimeout+10*time.Minute)
	defer cancel()
	cfg, cleanup, err := b.Prepare(ctx)
	if err != nil {
		s.o.Log.Error("prepare run", "run", r.id, "err", redact(err.Error()))
		if r.live { // nothing was sent: the run does not count against the cap
			s.refundLive()
		}
		end("error", map[string]string{"message": "preparing the run: " + redact(err.Error())})
		return
	}
	if cleanup != nil {
		defer cleanup()
	}
	if cfg.Log == nil {
		cfg.Log = s.o.Log
	}
	cfg.TokenAlg, cfg.RequestAlg = sr.TokenAlg, sr.RequestAlg
	// The approval waits inside the agent's request: that request must
	// outlive the approval window.
	if floor := s.o.ApprovalTimeout + 2*time.Minute; cfg.RequestTimeout < floor {
		cfg.RequestTimeout = floor
	}
	s.applyScenario(r, &cfg, sr.Scenario)
	// Time spent on the decision: a person's click or the rule.
	var waitMS int64
	decide := cfg.Approve
	cfg.Approve = func(ctx context.Context, p demo.Purchase) (bool, string) {
		t0 := time.Now()
		ok, reason := decide(ctx, p)
		r.mu.Lock()
		waitMS = time.Since(t0).Milliseconds()
		r.tracker.DecisionMS = waitMS
		r.mu.Unlock()
		return ok, reason
	}
	waitForPerson := manual(sr.Scenario)
	cfg.Events = func(e demo.Event) {
		r.mu.Lock()
		if e.Kind == "approval" && waitForPerson {
			r.waiting = true
		}
		steps := r.tracker.Feed(e)
		r.mu.Unlock()
		for _, st := range steps {
			r.emit("step", st)
		}
	}
	start := time.Now()
	res, err := demo.Run(ctx, cfg)
	elapsed := time.Since(start).Milliseconds()

	r.mu.Lock()
	declined, paymentSent, refusedBySeller := r.declined, r.tracker.PaymentSent, r.tracker.SellerRefused
	wait, requests := waitMS, maps.Clone(r.tracker.Requests)
	r.mu.Unlock()
	// Every "done" event carries the run's timing and request counts.
	end = func(name string, v any) {
		if d, ok := v.(Done); ok {
			d.WaitMS, d.Requests = wait, requests
			v = d
		}
		last = event{name, mustJSON(v)}
	}
	// The daily cap counts payments: a live run that never sent one
	// (declined, abandoned, failed before paying) gives its slot back.
	if r.live && !paymentSent {
		s.refundLive()
	}
	switch {
	case res != nil && res.Package != nil:
		pkgJSON, _ := json.MarshalIndent(res.Package, "", "  ")
		rep := checker.Check(ctx, res.Package, checker.Options{RPC: b.CheckRPC, Timeout: 20 * time.Second})
		repJSON, _ := json.MarshalIndent(rep, "", "  ")
		r.mu.Lock()
		r.pkgJSON, r.reportJSON = pkgJSON, repJSON
		r.mu.Unlock()
		st := newStep(11, "done")
		// A simulated run can only show its off-chain checks: the chain part
		// is made up, so its overall result is indeterminate by design.
		shown := rep.Overall
		if rep.Simulated {
			shown = rep.OffChain
		}
		if shown != checker.Verified {
			st.State = "failed"
		}
		if rep.Simulated {
			st.Explain = fmt.Sprintf("Off-chain checks: %s. Overall: %s, the transaction is made up. %s", rep.OffChain, rep.Overall, st.Explain)
		} else {
			st.Explain = fmt.Sprintf("Overall: %s. %s", rep.Overall, st.Explain)
		}
		r.emit("step", st)
		d := Done{Paid: true, Status: res.Status, Report: &rep, ElapsedMS: elapsed}
		d.Tx, _ = res.Package.PaymentResponse["transaction"].(string)
		if b.Explorer != "" && d.Tx != "" {
			d.Explorer = b.Explorer + d.Tx
		}
		end("done", d)
	case refusedBySeller:
		r.mu.Lock()
		cause := r.tracker.SettleError
		r.mu.Unlock()
		reason := "the seller refused the payment before settlement"
		if cause != "" {
			reason += " (" + redact(cause) + ")"
		}
		d := Done{Reason: reason + ". Nothing was settled", ElapsedMS: elapsed}
		if res != nil {
			d.Status = res.Status
		}
		end("done", d)
	case declined != "":
		d := Done{Reason: declined + ". Nothing was paid.", ElapsedMS: elapsed}
		if res != nil {
			d.Status = res.Status
		}
		end("done", d)
	case err != nil:
		s.o.Log.Error("run", "run", r.id, "err", redact(err.Error()))
		msg := map[string]string{"message": redact(err.Error())}
		// Settled, but the chain receipt could not be read: the payment
		// went through, so point at the transaction.
		var cre *demo.ChainReceiptError
		if errors.As(err, &cre) && cre.Tx != "" {
			msg["tx"] = cre.Tx
			if b.Explorer != "" {
				msg["explorer"] = b.Explorer + cre.Tx
			}
		}
		end("error", msg)
	default:
		r.mu.Lock()
		sent, cause := r.tracker.PaymentSent, r.tracker.SettleError
		r.mu.Unlock()
		reason := "the seller answered " + http.StatusText(res.Status) + "; nothing was paid"
		if sent {
			reason = settleFailure(res.Status, cause)
		}
		end("done", Done{Status: res.Status, Reason: reason, ElapsedMS: elapsed})
	}
}

func (s *Server) finish(r *run, last event) {
	s.mu.Lock()
	s.active--
	if r.self {
		s.selfActive = false
	}
	s.mu.Unlock()
	if last.name != "" {
		r.emit(last.name, json.RawMessage(last.data))
	}
	r.mu.Lock()
	r.finished = true
	r.watchers()
	for ch := range r.subs {
		delete(r.subs, ch)
		close(ch)
	}
	r.mu.Unlock()
	if r.live {
		s.record(r)
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(map[string]string{"message": err.Error()})
	}
	return b
}

// settleFailure explains a paid request the seller did not complete. The
// payment was signed and sent, so a transfer may still land.
func settleFailure(status int, cause string) string {
	msg := "the payment was signed and sent, but settlement failed or is unconfirmed (seller answered " + http.StatusText(status)
	if cause != "" {
		msg += ": " + redact(cause)
	}
	return msg + "). Check the payer's balance on the explorer before retrying"
}
