// Command checker checks an evidence package offline and prints verified,
// contradicted or indeterminate per check.
//
//	checker [-rpc URL|env] [-json] evidence.json
//
// -rpc re-fetches the chain receipt and compares it with the packaged one;
// "env" reads RPC_URL (from the environment or .env). Exit code: 0
// verified, 1 contradicted, 2 indeterminate, 3 usage or read error.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/starkience/aauth-x402-pq-demo/internal/checker"
	"github.com/starkience/aauth-x402-pq-demo/internal/envfile"
	"github.com/starkience/aauth-x402-pq-demo/internal/evidence"
)

func main() {
	rpc := flag.String("rpc", "", `RPC URL to re-fetch the chain receipt, or "env" for RPC_URL`)
	asJSON := flag.Bool("json", false, "print the report as JSON")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: checker [-rpc URL|env] [-json] evidence.json")
		os.Exit(3)
	}
	if *rpc == "env" {
		_ = envfile.Load(".env")
		*rpc = os.Getenv("RPC_URL")
	}
	p, err := evidence.Load(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	rep := checker.Check(context.Background(), p, checker.Options{RPC: *rpc, Timeout: 20 * time.Second})
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		checker.Print(os.Stdout, rep)
	}
	switch rep.Overall {
	case checker.Verified:
	case checker.Contradicted:
		os.Exit(1)
	default:
		os.Exit(2)
	}
}
