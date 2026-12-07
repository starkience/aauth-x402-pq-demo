package demo

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

// StubFacilitator accepts every payment and invents a transaction hash. It
// stands in for chain settlement in tests and benchmarks; the checker, not the stub,
// verifies the payment. A run that uses it should set Config.Simulated, so
// that its evidence package says the chain part is made up.
type StubFacilitator struct {
	mu             sync.Mutex
	Network, Asset string
	FailSettle     string // non-empty: /settle fails with this reason
	Settled        []*evm.ExactEIP3009Payload
}

func (f *StubFacilitator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/supported" {
		_ = json.NewEncoder(w).Encode(types.SupportedResponse{
			Kinds:      []types.SupportedKind{{X402Version: 2, Scheme: "exact", Network: f.Network}},
			Extensions: []string{}, Signers: map[string][]string{"eip155:*": {"0x0000000000000000000000000000000000000001"}},
		})
		return
	}
	var b struct {
		PaymentPayload types.PaymentPayload `json:"paymentPayload"`
	}
	body, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(body, &b); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pl, err := evm.PayloadFromMap(b.PaymentPayload.Payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch r.URL.Path {
	case "/verify":
		_ = json.NewEncoder(w).Encode(map[string]any{"isValid": true, "payer": pl.Authorization.From})
	case "/settle":
		if f.FailSettle != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errorReason": f.FailSettle, "transaction": "", "network": f.Network, "payer": pl.Authorization.From})
			return
		}
		f.mu.Lock()
		f.Settled = append(f.Settled, pl)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "transaction": fakeTx(pl), "network": f.Network, "payer": pl.Authorization.From})
	default:
		http.NotFound(w, r)
	}
}

func fakeTx(pl *evm.ExactEIP3009Payload) string {
	return crypto.Keccak256Hash([]byte(pl.Authorization.Nonce)).Hex()
}

// Chain synthesizes the receipt USDC would produce for the settled payload.
func (f *StubFacilitator) Chain(_ context.Context, tx string) (*evidence.ChainReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, pl := range f.Settled {
		if fakeTx(pl) != tx {
			continue
		}
		a := pl.Authorization
		v, _ := new(big.Int).SetString(a.Value, 10)
		pad := func(addr string) string { return common.BytesToHash(common.HexToAddress(addr).Bytes()).Hex() }
		return &evidence.ChainReceipt{Network: f.Network, TxHash: tx, BlockNumber: 1, BlockTime: 0, Status: 1, Logs: []evidence.Log{
			{Address: f.Asset, Topics: []string{crypto.Keccak256Hash([]byte("AuthorizationUsed(address,bytes32)")).Hex(), pad(a.From), a.Nonce}, Data: "0x"},
			{Address: f.Asset, Topics: []string{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")).Hex(), pad(a.From), pad(a.To)},
				Data: common.BytesToHash(v.Bytes()).Hex()},
		}}, nil
	}
	return nil, io.ErrUnexpectedEOF
}
