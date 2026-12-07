// Client for the proxy header-size test. Sends each scenario to each target and
// prints a markdown table (PASS or the exact failure).
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"
)

type kv struct {
	name string
	size int
}

type scenario struct {
	id, label string
	req       []kv // request headers to send
	resp      []kv // response headers the backend must return
	status    int  // expected status
}

var scenarios = []scenario{
	{id: "1", label: "classical (req ~2.2 KB)", status: 200, req: []kv{{"Signature-Key", 950}, {"PAYMENT-SIGNATURE", 1035}, {"Signature", 95}, {"Signature-Input", 80}}},
	// Sizes are header VALUE lengths measured by cmd/bench (docs/BENCHMARKS.md,
	// 2026-12-06): largest of each header across the purchase's exchanges.
	{id: "2", label: "ML-DSA-65 tokens (req 6.6 KB)", status: 200, req: []kv{{"Signature-Key", 5285}, {"PAYMENT-SIGNATURE", 1036}, {"Signature", 94}, {"Signature-Input", 71}}},
	{id: "3", label: "ML-DSA-65 everywhere (req 14.3 KB)", status: 200, req: []kv{{"Signature-Key", 8682}, {"PAYMENT-SIGNATURE", 1036}, {"Signature", 4418}, {"Signature-Input", 71}}},
	{id: "4", label: "ML-DSA-87 everywhere (req 18.9 KB)", status: 200, req: []kv{{"Signature-Key", 11578}, {"PAYMENT-SIGNATURE", 1036}, {"Signature", 6178}, {"Signature-Input", 71}}},
	{id: "5", label: "ML-DSA-65 402 (resp 6.0 KB)", status: 402, resp: []kv{{"AAuth-Requirement", 5305}, {"PAYMENT-REQUIRED", 520}}},
	{id: "6", label: "ML-DSA-65 200 (resp 7.0 KB)", status: 200, resp: []kv{{"PAYMENT-RESPONSE", 6832}}},
	{id: "7", label: "ML-DSA-87 200 (resp 9.3 KB)", status: 200, resp: []kv{{"PAYMENT-RESPONSE", 9176}}},
	{id: "8", label: "ML-DSA-44 402 (resp 4.8 KB)", status: 402, resp: []kv{{"AAuth-Requirement", 4120}, {"PAYMENT-REQUIRED", 520}}},
}

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

func gen(seed string, n int) string {
	h := sha256.Sum256([]byte(seed))
	r := rand.New(rand.NewSource(int64(h[0]) | int64(h[1])<<8 | int64(n)<<16))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:8]) }

func oneLine(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 90 {
		s = s[:90] + "..."
	}
	return s
}

var client = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

func run(base string, sc scenario) string {
	u := base + "/"
	if len(sc.resp) > 0 {
		var parts []string
		for _, h := range sc.resp {
			parts = append(parts, fmt.Sprintf("%s:%d", h.name, h.size))
		}
		u += fmt.Sprintf("?h=%s&status=%d", strings.Join(parts, ","), sc.status)
	}
	req, _ := http.NewRequest("GET", u, nil)
	want := map[string]string{}
	for _, h := range sc.req {
		v := gen(h.name, h.size)
		req.Header[h.name] = []string{v} // keep the name as given (no canonicalisation)
		want[strings.ToLower(h.name)] = v
	}
	resp, err := client.Do(req)
	if err != nil {
		return "FAIL: " + err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != sc.status {
		return fmt.Sprintf("FAIL: HTTP %d `%s`", resp.StatusCode, oneLine(body))
	}
	// request side: backend must have received every header intact
	if len(sc.req) > 0 {
		var rep struct {
			Total   int `json:"total_header_bytes"`
			Headers map[string]struct {
				Len    int    `json:"len"`
				SHA256 string `json:"sha256"`
			} `json:"headers"`
		}
		if err := json.Unmarshal(body, &rep); err != nil {
			return "FAIL: bad backend body: " + oneLine(body)
		}
		for name, v := range want {
			got, ok := rep.Headers[name]
			if !ok {
				return "FAIL: header " + name + " missing at backend"
			}
			if got.Len != len(v) || got.SHA256 != sum(v) {
				return fmt.Sprintf("FAIL: %s altered (sent %d B, got %d B)", name, len(v), got.Len)
			}
		}
		return fmt.Sprintf("PASS (%d B at backend)", rep.Total)
	}
	// response side: every big header must arrive at the client intact
	total := 0
	for _, h := range sc.resp {
		v := resp.Header.Get(h.name)
		if len(v) != h.size || strings.Trim(v, alphabet) != "" {
			return fmt.Sprintf("FAIL: %s altered (want %d B, got %d B)", h.name, h.size, len(v))
		}
		total += len(h.name) + 4 + len(v)
	}
	return fmt.Sprintf("PASS (%d B)", total)
}

// ---- limit probes: binary search for the largest size that still passes ----

func reqOK(base string, hs map[string]string) bool {
	req, _ := http.NewRequest("GET", base+"/", nil)
	for k, v := range hs {
		req.Header[k] = []string{v}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return false
	}
	var rep struct {
		Headers map[string]struct {
			Len    int    `json:"len"`
			SHA256 string `json:"sha256"`
		} `json:"headers"`
	}
	if json.Unmarshal(body, &rep) != nil {
		return false
	}
	for k, v := range hs {
		got := rep.Headers[strings.ToLower(k)]
		if got.Len != len(v) || got.SHA256 != sum(v) {
			return false
		}
	}
	return true
}

func respOK(base, query string, want map[string]int) bool {
	resp, err := client.Get(base + "/?" + query)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != 200 {
		return false
	}
	for k, n := range want {
		if len(resp.Header.Get(k)) != n {
			return false
		}
	}
	return true
}

// largest n in [1,hi] with ok(n); 0 if none (assumes monotonic)
func search(hi int, ok func(int) bool) int {
	if !ok(1) {
		return 0
	}
	if ok(hi) {
		return hi
	}
	lo := 1
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if ok(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func pads(n, sz int) (map[string]string, int) {
	hs := map[string]string{}
	total := 0
	for i := 0; i < n; i++ {
		k := "X-Pad-" + fmt.Sprint(i)
		hs[k] = gen(k, sz)
		total += len(k) + 4 + sz
	}
	return hs, total
}

func kb(n int) string {
	if n == 0 {
		return "0"
	}
	return fmt.Sprintf("%d B (%.1f KiB)", n, float64(n)/1024)
}

func probe(base string) []string {
	const padSz = 1000
	reqSingle := search(1<<20+8192, func(n int) bool {
		return reqOK(base, map[string]string{"Signature-Key": gen("probe", n)})
	})
	reqN := search(1100, func(n int) bool { hs, _ := pads(n, padSz); return reqOK(base, hs) })
	_, reqTotal := pads(reqN, padSz)
	respSingle := search(1<<20+8192, func(n int) bool {
		return respOK(base, fmt.Sprintf("h=PAYMENT-RESPONSE:%d", n), map[string]int{"PAYMENT-RESPONSE": n})
	})
	respN := search(1100, func(n int) bool {
		return respOK(base, fmt.Sprintf("n=%d&sz=%d", n, padSz), map[string]int{"X-Pad-0": padSz, fmt.Sprintf("X-Pad-%d", n-1): padSz})
	})
	_, respTotal := pads(respN, padSz)
	capped := func(n, max int, s string) string {
		if n >= max {
			return ">= " + s + " (probe cap)"
		}
		return s
	}
	return []string{
		capped(reqSingle, 1<<20+8192, kb(reqSingle)), capped(reqN, 1100, kb(reqTotal)),
		capped(respSingle, 1<<20+8192, kb(respSingle)), capped(respN, 1100, kb(respTotal)),
	}
}

func waitUp(base string) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(base + "/")
		if err == nil {
			resp.Body.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func main() {
	targets := flag.String("targets", "", "comma-separated name=url list")
	doProbe := flag.Bool("probe", true, "also binary-search the largest passing sizes")
	flag.Parse()
	type target struct{ name, url string }
	var ts []target
	for _, t := range strings.Split(*targets, ",") {
		n, u, _ := strings.Cut(t, "=")
		ts = append(ts, target{n, u})
	}
	fmt.Print("| target |")
	for _, sc := range scenarios {
		fmt.Printf(" %s. %s |", sc.id, sc.label)
	}
	fmt.Print("\n|---|")
	for range scenarios {
		fmt.Print("---|")
	}
	fmt.Println()
	for _, t := range ts {
		if err := waitUp(t.url); err != nil {
			fmt.Fprintf(os.Stderr, "%s not reachable: %v\n", t.name, err)
		}
		fmt.Printf("| %s |", t.name)
		for _, sc := range scenarios {
			fmt.Printf(" %s |", run(t.url, sc))
		}
		fmt.Println()
	}
	if !*doProbe {
		return
	}
	fmt.Print("\nLargest size that still passes (binary search; HTTP/1.1, 1000-B X-Pad-i headers for the totals):\n\n")
	fmt.Println("| target | req: one header value | req: all headers (1 KB each) | resp: one header value | resp: all headers (1 KB each) |")
	fmt.Println("|---|---|---|---|---|")
	for _, t := range ts {
		fmt.Printf("| %s | %s |\n", t.name, strings.Join(probe(t.url), " | "))
	}
}
