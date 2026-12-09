// Measures HPACK-encoded size of a repeated Signature-Key header across
// requests on one HTTP/2 connection, at several dynamic table sizes.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"golang.org/x/net/http2/hpack"
)

func b64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	// Agent token: JWT header and payload, then the signature.
	// Signature bytes: Ed25519 64, ML-DSA-65 3,309.
	variants := []struct {
		name   string
		sigLen int
	}{{"Ed25519", 64}, {"ML-DSA-65", 3309}}
	for _, v := range variants {
		jwt := b64(150) + "." + b64(505) + "." + b64(v.sigLen)
		measure(v.name, `sig1=jwt;jwt="`+jwt+`";cache`)
	}
	// The cached scheme from OpenID Signature Keys, for comparison.
	measure("cached", `sig1=cached;cid="2f9c8a1e-a7b3"`)
}

func measure(name, sk string) {
	sig := "sig1=:" + base64.StdEncoding.EncodeToString(make([]byte, 256)) + ":"
	input := `sig1=("@method" "@authority" "@path" "signature-key");created=1732210000`
	fmt.Printf("%s: Signature-Key value %d bytes, HPACK entry size (name+value+32) %d bytes\n",
		name, len(sk), len("signature-key")+len(sk)+32)

	req := []hpack.HeaderField{
		{Name: ":method", Value: "GET"}, {Name: ":scheme", Value: "https"},
		{Name: ":authority", Value: "api.example"}, {Name: ":path", Value: "/data"},
		{Name: "signature-input", Value: input},
		{Name: "signature", Value: sig},
		{Name: "signature-key", Value: sk},
	}
	for _, ts := range []uint32{4096, 8192, 16384, 65536} {
		var buf bytes.Buffer
		enc := hpack.NewEncoder(&buf)
		enc.SetMaxDynamicTableSizeLimit(ts)
		enc.SetMaxDynamicTableSize(ts)
		var sizes, skBytes []int
		for i := 0; i < 3; i++ {
			buf.Reset()
			for _, f := range req[:6] {
				enc.WriteField(f)
			}
			before := buf.Len()
			enc.WriteField(req[6])
			sizes = append(sizes, buf.Len())
			skBytes = append(skBytes, buf.Len()-before)
		}
		fmt.Printf("  table %6d B: whole block req1 %5d, req2 %5d, req3 %5d B; Signature-Key alone req1 %5d, req2 %5d B\n",
			ts, sizes[0], sizes[1], sizes[2], skBytes[0], skBytes[1])
	}
}
