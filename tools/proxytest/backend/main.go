// Backend for the proxy header-size test. Go net/http server with DEFAULT
// settings (http.ListenAndServe => MaxHeaderBytes = http.DefaultMaxHeaderBytes).
//
//	GET /                     -> JSON report of received request headers
//	GET /?h=Name:size,...     -> also sets response headers of those value sizes
//	GET /?n=N&sz=S            -> also sets N response headers X-Pad-i of S bytes
//	GET /?...&status=402      -> response status code
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
)

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

func gen(n int) string {
	r := rand.New(rand.NewSource(int64(n)))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

type hdr struct {
	Len    int    `json:"len"`
	SHA256 string `json:"sha256"`
}

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if spec := q.Get("h"); spec != "" {
			for _, kv := range strings.Split(spec, ",") {
				name, size, _ := strings.Cut(kv, ":")
				n, _ := strconv.Atoi(size)
				w.Header().Set(name, gen(n))
			}
		}
		if n, err := strconv.Atoi(q.Get("n")); err == nil { // n headers X-Pad-i of sz bytes
			sz, _ := strconv.Atoi(q.Get("sz"))
			for i := 0; i < n; i++ {
				w.Header().Set("X-Pad-"+strconv.Itoa(i), gen(sz))
			}
		}
		total := 0
		hs := map[string]hdr{}
		for k, vs := range r.Header {
			for _, v := range vs {
				total += len(k) + 2 + len(v) + 2 // "Name: value\r\n"
			}
			v := strings.Join(vs, ",")
			s := sha256.Sum256([]byte(v))
			hs[strings.ToLower(k)] = hdr{len(v), hex.EncodeToString(s[:8])}
		}
		status := 200
		if s, err := strconv.Atoi(q.Get("status")); err == nil {
			status = s
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"server": "go-net/http", "total_header_bytes": total, "headers": hs})
	})
	log.Println("go backend listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
