// Package crosscheck checks Go's ML-DSA (aauth-go over crypto/mldsa)
// against an independent implementation, @noble/post-quantum.
package crosscheck

import (
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/golang-jwt/jwt/v5"
)

// noble-vector.json is produced by `node sign.mjs` (checked in, so this
// test needs no Node).
func TestGoVerifiesNobleJWS(t *testing.T) {
	b, err := os.ReadFile("noble-vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		SeedHex string    `json:"seed_hex"`
		JWK     aauth.JWK `json:"jwk"`
		JWS     string    `json:"jws"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	// Same seed, same key: FIPS 204 KeyGen agrees across implementations.
	seed, _ := hex.DecodeString(v.SeedHex)
	sk, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		t.Fatal(err)
	}
	if got := aauth.NewMLDSAJWK(sk.PublicKey()); got.Pub != v.JWK.Pub || got.Kid != v.JWK.Kid {
		t.Fatal("Go derives a different public key or thumbprint from the same seed")
	}
	pub, err := v.JWK.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.NewParser(jwt.WithValidMethods([]string{aauth.AlgMLDSA65})).Parse(v.JWS, func(*jwt.Token) (any, error) { return pub, nil })
	if err != nil || !tok.Valid {
		t.Fatalf("aauth-go does not verify the noble JWS: %v", err)
	}
	if sub, _ := tok.Claims.GetSubject(); sub != "signed-by-noble" {
		t.Fatalf("sub %q", sub)
	}
}
