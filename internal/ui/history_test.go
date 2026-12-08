package ui

import (
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func getHistory(t *testing.T, base string) []historyEntry {
	t.Helper()
	res, err := http.Get(base + "/api/history")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var h []historyEntry
	if err := json.NewDecoder(res.Body).Decode(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

// waitHistory polls until the history has n entries: a run is recorded
// just after its stream ends.
func waitHistory(t *testing.T, base string, n int) []historyEntry {
	t.Helper()
	for i := 0; i < 100; i++ {
		if h := getHistory(t, base); len(h) >= n {
			return h
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("history never reached %d entries", n)
	return nil
}

func TestLiveRunsRecordedAndReplayable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history.json")
	srv := newTestServer(t, Options{LiveHosted: stubBackend(t), HistoryFile: file})

	paid := maps.Clone(liveRun("hosted"))
	paid["scenario"] = scPolicy
	d, _ := untilDone(t, stream(t, srv.URL, startRun(t, srv.URL, paid)))
	if !d.Paid {
		t.Fatalf("policy run not paid: %+v", d)
	}
	cheat := maps.Clone(liveRun("hosted"))
	cheat["scenario"] = scCheat
	id := startRun(t, srv.URL, cheat)
	next := stream(t, srv.URL, id)
	untilStep(t, next, 5, "waiting")
	approve(t, srv.URL, id, true)
	untilDone(t, next)

	h := waitHistory(t, srv.URL, 2)
	if h[0].Scenario != scCheat || h[0].Paid || h[0].StoppedAt != 8 || h[0].Facilitator != "hosted" {
		t.Fatalf("newest entry: %+v", h[0])
	}
	if !h[1].Paid || h[1].Tx == "" || h[1].SettleMS == 0 || h[1].StoppedAt != 0 {
		t.Fatalf("paid entry: %+v", h[1])
	}
	if h[0].Events != nil {
		t.Fatal("the list carries events")
	}
	res, err := http.Get(srv.URL + "/api/history/" + h[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	var full historyEntry
	_ = json.NewDecoder(res.Body).Decode(&full)
	res.Body.Close()
	if len(full.Events) == 0 || full.Events[len(full.Events)-1].Name != "done" {
		t.Fatalf("replay events: %d", len(full.Events))
	}

	// A restarted server reads the same history back.
	again := newTestServer(t, Options{HistoryFile: file})
	if got := getHistory(t, again.URL); len(got) != 2 || got[1].ID != h[1].ID {
		t.Fatalf("after restart: %d entries", len(got))
	}
}

func TestSimulatedRunsNotRecorded(t *testing.T) {
	srv := newTestServer(t, Options{})
	untilDone(t, stream(t, srv.URL, startRun(t, srv.URL, scenario(scPolicy))))
	time.Sleep(100 * time.Millisecond)
	if h := getHistory(t, srv.URL); len(h) != 0 {
		t.Fatalf("simulated run recorded: %+v", h)
	}
}
