package aauth

import (
	"context"
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/yaronf/httpsign"
)

// RFC 9964 Figure 1 / Appendix A.1: the all-zeros-seed ML-DSA-44 JWK.
func TestMLDSARFC9964Vector(t *testing.T) {
	sk, err := mldsa.NewPrivateKey(mldsa.MLDSA44(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	j := NewMLDSAJWK(sk.PublicKey())
	if want := "T4xl70S7MT6Zeq6r9V9fPJGVn76wfnXJ21-gyo0Gu6o"; j.Kid != want {
		t.Fatalf("kid %s, want RFC 9964 %s", j.Kid, want)
	}
	if !strings.HasPrefix(j.Pub, "unH59k4Ru") || !strings.HasPrefix(hex.EncodeToString(sk.PublicKey().Bytes()), "ba71f9f64e11baeb") {
		t.Fatalf("pub %s... does not match RFC 9964", j.Pub[:16])
	}
	if j.Kty != "AKP" || j.Alg != AlgMLDSA44 {
		t.Fatalf("kty %s alg %s", j.Kty, j.Alg)
	}
}

func TestMLDSAJWKRoundTripAndNoPrivateMember(t *testing.T) {
	for _, alg := range []string{AlgMLDSA44, AlgMLDSA65, AlgMLDSA87} {
		key, err := GenerateKey(alg)
		if err != nil {
			t.Fatal(err)
		}
		j, err := NewJWK(key.Public())
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(j)
		if strings.Contains(string(b), `"priv"`) || strings.Contains(string(b), `"d"`) {
			t.Fatalf("%s: public JWK carries private material: %s", alg, b)
		}
		var back JWK
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		pub, err := back.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		if !pub.(*mldsa.PublicKey).Equal(key.Public()) {
			t.Fatalf("%s: round trip changed the key", alg)
		}
		if back.Thumbprint() != j.Kid {
			t.Fatalf("%s: thumbprint not stable", alg)
		}
	}
}

func TestMLDSAJWKRejects(t *testing.T) {
	key, _ := GenerateKey(AlgMLDSA65)
	j, _ := NewJWK(key.Public())
	short := j
	short.Pub = j.Pub[:100]
	if _, err := short.PublicKey(); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short pub: %v", err)
	}
	wrongSet := j
	wrongSet.Alg = AlgMLDSA44 // a 65 key labelled 44
	if _, err := wrongSet.PublicKey(); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("parameter set mismatch: %v", err)
	}
	okp := j
	okp.Kty = "OKP"
	if _, err := okp.PublicKey(); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("kty mismatch: %v", err)
	}
}

func TestMLDSAJWS(t *testing.T) {
	for _, alg := range []string{AlgMLDSA44, AlgMLDSA65, AlgMLDSA87} {
		key, _ := GenerateKey(alg)
		m, err := jwtMethodFor(alg)
		if err != nil {
			t.Fatal(err)
		}
		s, err := jwt.NewWithClaims(m, jwt.MapClaims{"sub": "x"}).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		parse := func(tok string) error {
			_, err := newJWTParser().Parse(tok, func(*jwt.Token) (any, error) { return key.Public(), nil })
			return err
		}
		if err := parse(s); err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		parts := strings.Split(s, ".")
		tampered := parts[0] + "." + parts[1] + "x." + parts[2]
		if parse(tampered) == nil {
			t.Fatalf("%s: tampered payload verified", alg)
		}
	}
	// Header claims ML-DSA-65, key is ML-DSA-44.
	k44, _ := GenerateKey(AlgMLDSA44)
	k65, _ := GenerateKey(AlgMLDSA65)
	m65, _ := jwtMethodFor(AlgMLDSA65)
	s, _ := jwt.NewWithClaims(m65, jwt.MapClaims{}).SignedString(k65)
	if _, err := newJWTParser().Parse(s, func(*jwt.Token) (any, error) { return k44.Public(), nil }); err == nil {
		t.Fatal("verified with a key of another parameter set")
	}
	if _, err := signJOSE(k44, AlgMLDSA65, []byte("m")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("signJOSE alg/key mismatch: %v", err)
	}
}

// HTTP message signatures with ML-DSA (httpsign >= v0.6.5): a signed
// request verifies with the public key, and fails if tampered or checked
// against another parameter set.
func TestMLDSAHTTPSignatures(t *testing.T) {
	for _, alg := range []string{AlgMLDSA44, AlgMLDSA65, AlgMLDSA87} {
		key, _ := GenerateKey(alg)
		req, _ := http.NewRequest(http.MethodGet, "https://resource.example/x", nil)
		req.Header.Set(HeaderSignatureKey, `sig=jwt;jwt="e30.e30.sig"`)
		if err := SignRequest(req, key, ""); err != nil {
			t.Fatalf("%s sign: %v", alg, err)
		}
		opts := RequestVerifyOptions{Now: time.Now}
		if err := VerifyRequestWithOptions(req, key.Public(), opts); err != nil {
			t.Fatalf("%s verify: %v", alg, err)
		}
		other, _ := GenerateKey(alg)
		if VerifyRequestWithOptions(req, other.Public(), opts) == nil {
			t.Fatalf("%s: verified with another key", alg)
		}
		req.URL.Path = "/y"
		if VerifyRequestWithOptions(req, key.Public(), opts) == nil {
			t.Fatalf("%s: verified a tampered path", alg)
		}
	}
	found := false
	for _, a := range AcceptedSignatureAlgs() {
		found = found || a == AlgMLDSA65
	}
	if !found {
		t.Fatal("ML-DSA-65 not advertised for requests")
	}
	_ = context.Background()
	_ = httpsign.Fields{}
}
