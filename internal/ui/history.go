// Recent live runs, kept so the page can show real transactions before
// anyone runs one, and replay any of them step by step.

package ui

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	keepHistory       = 20      // entries listed
	keepReplays       = 8       // newest entries that keep their events
	maxReplayBytes    = 2 << 20 // a run's events larger than this are not kept
	maxHistoryFileLen = 32 << 20
)

type storedEvent struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// historyEntry is one finished live run. Events, when kept, are the run's
// event stream exactly as the page received it.
type historyEntry struct {
	ID          string        `json:"id"`
	At          time.Time     `json:"at"`
	Scenario    string        `json:"scenario"`
	TokenAlg    string        `json:"token_alg"`
	RequestAlg  string        `json:"request_alg"`
	Facilitator string        `json:"facilitator"`
	Paid        bool          `json:"paid"`
	Reason      string        `json:"reason,omitempty"`
	StoppedAt   int           `json:"stopped_at,omitempty"` // last refused or failed step
	Tx          string        `json:"tx,omitempty"`
	Explorer    string        `json:"explorer,omitempty"`
	ElapsedMS   int64         `json:"elapsed_ms"`
	WaitMS      int64         `json:"wait_ms"`
	SettleMS    int64         `json:"settle_ms,omitempty"` // step 8: paid request, settlement included
	Overall     string        `json:"overall,omitempty"`   // the checker's overall result
	Replay      bool          `json:"replay"`              // events are kept
	Events      []storedEvent `json:"events,omitempty"`
}

// summarize builds the entry from a finished run's events.
func summarize(r *run) historyEntry {
	r.mu.Lock()
	log := append([]event(nil), r.log...)
	r.mu.Unlock()
	h := historyEntry{ID: r.id, At: r.started.UTC(), Scenario: r.scenario, TokenAlg: r.tokenAlg,
		RequestAlg: r.requestAlg, Facilitator: r.fac}
	if h.Scenario == "" {
		h.Scenario = scApprove
	}
	size := 0
	for _, e := range log {
		size += len(e.data)
		h.Events = append(h.Events, storedEvent{e.name, json.RawMessage(e.data)})
		switch e.name {
		case "step":
			var s struct {
				N     int    `json:"n"`
				State string `json:"state"`
				DurMS int64  `json:"dur_ms"`
			}
			if json.Unmarshal(e.data, &s) != nil {
				continue
			}
			if s.State == "refused" || s.State == "failed" {
				h.StoppedAt = s.N
			}
			if s.N == 8 && s.DurMS > 0 {
				h.SettleMS = s.DurMS
			}
		case "done":
			var d struct {
				Done
				Report *struct {
					Overall string `json:"overall"`
				} `json:"report"`
			}
			if json.Unmarshal(e.data, &d) != nil {
				continue
			}
			h.Paid, h.Reason, h.Tx, h.Explorer = d.Paid, d.Reason, d.Tx, d.Explorer
			h.ElapsedMS, h.WaitMS = d.ElapsedMS, d.WaitMS
			if d.Report != nil {
				h.Overall = d.Report.Overall
			}
		case "error":
			var m map[string]string
			if json.Unmarshal(e.data, &m) == nil {
				h.Reason, h.Tx, h.Explorer = m["message"], m["tx"], m["explorer"]
			}
		}
	}
	if h.Paid {
		h.StoppedAt = 0
	}
	if size > maxReplayBytes {
		h.Events = nil
	}
	h.Replay = h.Events != nil
	return h
}

// record adds a finished live run to the history and saves the file.
func (s *Server) record(r *run) {
	h := summarize(r)
	s.mu.Lock()
	s.history = append([]historyEntry{h}, s.history...)
	if len(s.history) > keepHistory {
		s.history = s.history[:keepHistory]
	}
	for i := keepReplays; i < len(s.history); i++ {
		s.history[i].Events, s.history[i].Replay = nil, false
	}
	b, err := json.Marshal(s.history)
	s.mu.Unlock()
	if err != nil || s.o.HistoryFile == "" {
		return
	}
	if err := writeFileAtomic(s.o.HistoryFile, b); err != nil {
		s.o.Log.Error("history", "err", err)
	}
}

// loadHistory reads the saved history; a missing or bad file starts empty.
func loadHistory(path string) []historyEntry {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) > maxHistoryFileLen {
		return nil
	}
	var h []historyEntry
	if json.Unmarshal(b, &h) != nil {
		return nil
	}
	return h
}

func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".history-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// historyList serves the entries without their events.
func (s *Server) historyList(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]historyEntry, len(s.history))
	for i, h := range s.history {
		h.Events = nil
		out[i] = h
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// historyRun serves one entry with its events, for a replay.
func (s *Server) historyRun(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	s.mu.Lock()
	var found *historyEntry
	for _, h := range s.history {
		if h.ID == id && h.Replay {
			found = &h
			break
		}
	}
	s.mu.Unlock()
	if found != nil {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		writeJSON(w, http.StatusOK, found)
		return
	}
	writeErr(w, http.StatusNotFound, "no replay for that run")
}
