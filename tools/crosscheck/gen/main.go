// Command gen writes an evidence package whose tokens and receipt are
// signed with ML-DSA-65 (in-process purchase, stub facilitator), for the
// cross-check by a second ML-DSA implementation (verify.mjs).
package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"

	aauth "github.com/aauth-dev/aauth-go"
	gethcrypto "github.com/ethereum/go-ethereum/crypto"
	evmsigners "github.com/x402-foundation/x402/go/v2/signers/evm"

	"github.com/starkience/aauth-x402-pq-demo/internal/demo"
)

func main() {
	out := "evidence-mldsa65.json"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	f := &demo.StubFacilitator{Network: "eip155:84532", Asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e"}
	fs := httptest.NewServer(f)
	defer fs.Close()
	k, _ := gethcrypto.GenerateKey()
	signer, err := evmsigners.NewClientSignerFromPrivateKey(hex.EncodeToString(gethcrypto.FromECDSA(k)))
	if err != nil {
		panic(err)
	}
	res, err := demo.Run(context.Background(), demo.Config{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Network: "eip155:84532", FacilitatorURL: fs.URL,
		PayTo: "0x49eb0465BF175F0a88113EfB55B642fe7307F5f2", Price: "$0.001", Payer: signer,
		Approve: func(context.Context, demo.Purchase) (bool, string) { return true, "" }, Chain: f.Chain, Simulated: true,
		TokenAlg: aauth.AlgMLDSA65,
	})
	if err != nil || res.Package == nil {
		fmt.Fprintln(os.Stderr, "run failed:", err)
		os.Exit(1)
	}
	if err := res.Package.Save(out); err != nil {
		panic(err)
	}
	fmt.Println("wrote", out)
}
