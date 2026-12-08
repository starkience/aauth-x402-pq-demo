// A run's events, subscribers (SSE) and the person's approval.

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

type event struct {
	name string
	data []byte
}

type run struct {
	id   string
	live bool
	// self: a live run settled by our own facilitator, which sends every
	// transaction from one key, so these runs go one at a time. x402.org
	// settles each payment on its own: hosted runs may overlap.
	self bool

	mu       sync.Mutex
	log      []event
	subs     map[chan event]struct{}
	finished bool
	waiting  bool
	tracker  *Tracker

	decide   chan bool
	declined string

	abandonAfter time.Duration
	abandoned    chan struct{} // closed when nobody has watched the run for abandonAfter
	abandonOnce  sync.Once
	idle         *time.Timer

	pkgJSON, reportJSON []byte

	// For the history of live runs.
	started                             time.Time
	scenario, tokenAlg, requestAlg, fac string
}

func (r *run) emit(name string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(map[string]string{"message": err.Error()})
		name = "error"
	}
	e := event{name, b}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, e)
	for ch := range r.subs {
		select {
		case ch <- e:
		default: // slow subscriber: drop it; it reconnects and replays
			delete(r.subs, ch)
			close(ch)
		}
	}
	r.watchers()
}

// watchers starts the abandon timer when nobody watches an unfinished run,
// and stops it when someone does. Caller holds r.mu.
func (r *run) watchers() {
	if r.idle != nil {
		r.idle.Stop()
		r.idle = nil
	}
	if len(r.subs) > 0 || r.finished || r.abandoned == nil {
		return
	}
	r.idle = time.AfterFunc(r.abandonAfter, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.subs) == 0 && !r.finished {
			r.abandonOnce.Do(func() { close(r.abandoned) })
		}
	})
}

func (r *run) subscribe() ([]event, chan event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snap := append([]event(nil), r.log...)
	if r.finished {
		return snap, nil, true
	}
	ch := make(chan event, 256)
	r.subs[ch] = struct{}{}
	r.watchers()
	return snap, ch, false
}

func (r *run) unsubscribe(ch chan event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.subs[ch]; ok {
		delete(r.subs, ch)
		close(ch)
	}
	r.watchers()
}

func (s *Server) approver(r *run) demo.Approver {
	return func(ctx context.Context, _ demo.Purchase) (bool, string) {
		reason := ""
		var ok bool
		select {
		case ok = <-r.decide:
			if !ok {
				reason = "declined by the person"
			}
		case <-r.abandoned:
			reason = "nobody was watching the run"
		case <-time.After(s.o.ApprovalTimeout):
			reason = fmt.Sprintf("no decision within %s", s.o.ApprovalTimeout)
		case <-ctx.Done():
			reason = "run cancelled"
		}
		r.mu.Lock()
		r.waiting = false
		r.declined = reason
		r.mu.Unlock()
		return ok, reason
	}
}

func (s *Server) lookup(w http.ResponseWriter, req *http.Request) *run {
	s.mu.Lock()
	r := s.runs[req.PathValue("id")]
	s.mu.Unlock()
	if r == nil {
		writeErr(w, http.StatusNotFound, "no such run")
	}
	return r
}

func (s *Server) events(w http.ResponseWriter, req *http.Request) {
	r := s.lookup(w, req)
	if r == nil {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	write := func(e event) bool {
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, e.data)
		fl.Flush()
		return err == nil
	}
	snap, ch, finished := r.subscribe()
	for _, e := range snap {
		if !write(e) {
			if ch != nil {
				r.unsubscribe(ch)
			}
			return
		}
	}
	if finished {
		return
	}
	defer r.unsubscribe(ch)
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	for {
		select {
		case e, ok := <-ch:
			if !ok || !write(e) {
				return
			}
		case <-keep.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
				return
			}
			fl.Flush()
		case <-req.Context().Done():
			return
		}
	}
}

func (s *Server) approval(w http.ResponseWriter, req *http.Request) {
	r := s.lookup(w, req)
	if r == nil {
		return
	}
	var body struct {
		Approve bool `json:"approve"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1024)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body")
		return
	}
	r.mu.Lock()
	if !r.waiting {
		r.mu.Unlock()
		writeErr(w, http.StatusConflict, "no approval is pending for this run")
		return
	}
	r.waiting = false
	r.mu.Unlock()
	select {
	case r.decide <- body.Approve:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) export(get func(*run) []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r := s.lookup(w, req)
		if r == nil {
			return
		}
		r.mu.Lock()
		b := get(r)
		r.mu.Unlock()
		if b == nil {
			writeErr(w, http.StatusNotFound, "nothing to export: the run was not paid")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", "attachment")
		_, _ = w.Write(b)
	}
}
