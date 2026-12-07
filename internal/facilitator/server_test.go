package facilitator

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	x402 "github.com/x402-foundation/x402/go/v2"
)

// rpcStub answers the JSON-RPC calls New may make at start (chain id).
func rpcStub(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := "0x14a34" // 84532, Base Sepolia
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(req.ID)+`,"result":"`+result+`"}`)
	}))
}

// A throwaway key, never funded.
const testKey = "4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318"

func TestFacilitatorServes(t *testing.T) {
	rpc := rpcStub(t)
	defer rpc.Close()
	h, addr, err := New(testKey, rpc.URL, x402.Network("eip155:84532"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(addr, "0x") || len(addr) != 42 {
		t.Fatalf("gas payer address %q", addr)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/supported")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"exact"`) || !strings.Contains(string(body), "eip155:84532") {
		t.Fatalf("/supported: %d %s", res.StatusCode, body)
	}

	for _, path := range []string{"/verify", "/settle"} {
		res, err := http.Post(srv.URL+path, "application/json", strings.NewReader("not json"))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s with a bad body: %d, want 400", path, res.StatusCode)
		}
	}
}
