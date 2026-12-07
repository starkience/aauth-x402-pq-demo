// Package pay is the agent's x402 side: an exact-EVM client scheme whose
// EIP-3009 nonce is supplied by the caller, and a RoundTripper that attaches
// the payment to the AAuth retry.
package pay

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"
	"github.com/x402-foundation/x402/go/v2/types"
)

type nonceKey struct{}

// WithNonce returns ctx carrying the EIP-3009 nonce to use (0x-hex, 32 bytes).
func WithNonce(ctx context.Context, nonce string) context.Context {
	return context.WithValue(ctx, nonceKey{}, nonce)
}

// NoncedExactScheme mirrors the x402 Go SDK's exact EVM client
// (mechanisms/evm/exact/client, EIP-3009 path) except that the nonce comes
// from the context instead of evm.CreateNonce(). The SDK has no option to
// supply a nonce (checked at x402 go/v2 v2.33.0).
type NoncedExactScheme struct {
	Signer evm.ClientEvmSigner
}

func (s *NoncedExactScheme) Scheme() string { return evm.SchemeExact }

func (s *NoncedExactScheme) CreatePaymentPayload(ctx context.Context, req types.PaymentRequirements, _ x402.PaymentPayloadContext) (types.PaymentPayload, error) {
	nonce, ok := ctx.Value(nonceKey{}).(string)
	if !ok || nonce == "" {
		return types.PaymentPayload{}, errors.New("pay: no nonce in context")
	}
	chainID, err := evm.GetEvmChainId(req.Network)
	if err != nil {
		return types.PaymentPayload{}, err
	}
	asset, err := evm.GetAssetInfo(req.Network, req.Asset)
	if err != nil {
		return types.PaymentPayload{}, err
	}
	value, ok := new(big.Int).SetString(req.Amount, 10)
	if !ok {
		return types.PaymentPayload{}, fmt.Errorf("pay: invalid amount %q", req.Amount)
	}
	validAfter, validBefore := evm.CreateValidityWindow(time.Duration(req.MaxTimeoutSeconds) * time.Second)
	name, version := asset.Name, asset.Version
	if req.Extra != nil {
		if v, ok := req.Extra["name"].(string); ok {
			name = v
		}
		if v, ok := req.Extra["version"].(string); ok {
			version = v
		}
	}
	nonceBytes, err := evm.HexToBytes(nonce)
	if err != nil || len(nonceBytes) != 32 {
		return types.PaymentPayload{}, fmt.Errorf("pay: nonce must be 32 bytes hex")
	}
	auth := evm.ExactEIP3009Authorization{
		From: s.Signer.Address(), To: req.PayTo, Value: value.String(),
		ValidAfter: validAfter.String(), ValidBefore: validBefore.String(), Nonce: nonce,
	}
	domain := evm.TypedDataDomain{Name: name, Version: version, ChainID: chainID, VerifyingContract: asset.Address}
	typesDef := map[string][]evm.TypedDataField{
		"EIP712Domain": {
			{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
			{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"},
		},
		"TransferWithAuthorization": {
			{Name: "from", Type: "address"}, {Name: "to", Type: "address"}, {Name: "value", Type: "uint256"},
			{Name: "validAfter", Type: "uint256"}, {Name: "validBefore", Type: "uint256"}, {Name: "nonce", Type: "bytes32"},
		},
	}
	msg := map[string]any{
		"from": auth.From, "to": auth.To, "value": value,
		"validAfter": validAfter, "validBefore": validBefore, "nonce": nonceBytes,
	}
	sig, err := s.Signer.SignTypedData(ctx, domain, typesDef, "TransferWithAuthorization", msg)
	if err != nil {
		return types.PaymentPayload{}, fmt.Errorf("pay: sign: %w", err)
	}
	p := &evm.ExactEIP3009Payload{Signature: evm.BytesToHex(sig), Authorization: auth}
	return types.PaymentPayload{X402Version: 2, Payload: p.ToMap()}, nil
}
