// Package live holds what cmd/demo and cmd/ui share for runs that settle on
// Base Sepolia: the network, the price and the run config.
package live

import (
	"context"
	"log/slog"

	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

const (
	Network  = x402.Network("eip155:84532") // Base Sepolia
	USDC     = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	Price    = "$0.001"
	Explorer = "https://sepolia.basescan.org/tx/"
)

// Config is a run that pays payTo through facURL and reads the chain
// receipt from rpc.
func Config(log *slog.Logger, rpc, facURL, payTo string, payer evm.ClientEvmSigner) demo.Config {
	return demo.Config{
		Log: log, Network: Network, FacilitatorURL: facURL, PayTo: payTo, Price: Price, Payer: payer,
		Chain: func(ctx context.Context, tx string) (*evidence.ChainReceipt, error) {
			return evidence.FetchChain(ctx, rpc, string(Network), tx)
		},
	}
}
