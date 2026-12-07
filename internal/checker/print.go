package checker

import (
	"fmt"
	"io"
	"strings"
)

// Print writes the report for a person to read.
func Print(w io.Writer, r Report) {
	fmt.Fprintf(w, "\n=== checker: %s ===\n", strings.ToUpper(string(r.Overall)))
	if r.Simulated {
		fmt.Fprintf(w, "SIMULATED RUN: the transaction is made up. Without the chain part: %s\n", r.OffChain)
	}
	if r.ChainSource != "" {
		fmt.Fprintf(w, "chain receipt from: %s\n", r.ChainSource)
	}
	for _, x := range r.Results {
		fmt.Fprintf(w, "[%s] %s\n      %s\n", x.Outcome, x.Check, x.Detail)
	}
	fmt.Fprintln(w, "\nWhat each signature rests on:")
	for _, h := range r.Horizon {
		fmt.Fprintf(w, "  %-22s %-32s %-13s key: %s\n", h.Artifact, h.Alg, h.Class, h.KeyFrom)
	}
	fmt.Fprintln(w, "\nNotes:")
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  - %s\n", n)
	}
}
