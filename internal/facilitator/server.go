package facilitator

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	x402 "github.com/x402-foundation/x402/go/v2"
	evm "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/facilitator"
)

// Hosted is the public x402.org facilitator (run by Coinbase): no API key,
// x402 v2 exact on Base Sepolia. Used unchanged, as an operator we do not
// control.
const Hosted = "https://x402.org/facilitator"

// New returns a self-hosted x402 facilitator for the EVM exact scheme on one
// network, served as /supported, /verify and /settle. The key pays gas.
func New(privateKeyHex, rpcURL string, network x402.Network, log *slog.Logger) (http.Handler, string, error) {
	signer, err := newFacilitatorEvmSigner(privateKeyHex, rpcURL)
	if err != nil {
		return nil, "", err
	}
	f := x402.Newx402Facilitator()
	f.Register([]x402.Network{network}, evm.NewExactEvmScheme(signer, &evm.ExactEvmSchemeConfig{EIP6492AllowedFactories: []string{}}))
	f.OnAfterSettle(func(ctx x402.FacilitatorSettleResultContext) error {
		log.Info("facilitator settled", "tx", ctx.Result.Transaction, "network", ctx.Result.Network)
		return nil
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /supported", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, f.GetSupported())
	})
	type body struct {
		PaymentPayload      json.RawMessage `json:"paymentPayload"`
		PaymentRequirements json.RawMessage `json:"paymentRequirements"`
	}
	mux.HandleFunc("POST /verify", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		var b body
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
			return
		}
		res, err := f.Verify(ctx, b.PaymentPayload, b.PaymentRequirements)
		if err != nil {
			var ve *x402.VerifyError
			if errors.As(err, &ve) {
				writeJSON(w, http.StatusOK, x402.VerifyResponse{IsValid: false, InvalidReason: ve.InvalidReason, InvalidMessage: ve.InvalidMessage, Payer: ve.Payer})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("POST /settle", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		var b body
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
			return
		}
		res, err := f.Settle(ctx, b.PaymentPayload, b.PaymentRequirements)
		if err != nil {
			var se *x402.SettleError
			if errors.As(err, &se) {
				writeJSON(w, http.StatusOK, x402.SettleResponse{Success: false, ErrorReason: se.ErrorReason, ErrorMessage: se.ErrorMessage, Payer: se.Payer, Transaction: se.Transaction, Network: se.Network})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	return mux, signer.address.Hex(), nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
