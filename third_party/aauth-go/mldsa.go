package aauth

// ML-DSA (FIPS 204) for AAuth tokens, per RFC 9964 (ML-DSA for JOSE and
// COSE): fully-specified alg identifiers ML-DSA-44/65/87, JWK key type
// "AKP" with the public key in "pub", JWK thumbprint over alg, kty, pub,
// pure ML-DSA (not HashML-DSA) with an empty context string.
//
// Added to aauth-go ae3796e by the aauth-x402-pq-demo project (phase 2).
// The JWK type has no member for private material, so an AKP private key
// ("priv", the 32-byte seed) can never be serialized from it.

import (
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// ML-DSA algorithm identifiers (RFC 9964 §8.1.4).
const (
	AlgMLDSA44 = "ML-DSA-44"
	AlgMLDSA65 = "ML-DSA-65"
	AlgMLDSA87 = "ML-DSA-87"
)

// ktyAKP is the RFC 9964 key type for ML-DSA keys.
const ktyAKP = "AKP"

var mldsaParams = map[string]mldsa.Parameters{
	AlgMLDSA44: mldsa.MLDSA44(),
	AlgMLDSA65: mldsa.MLDSA65(),
	AlgMLDSA87: mldsa.MLDSA87(),
}

func isMLDSA(alg string) bool { _, ok := mldsaParams[alg]; return ok }

// signingMethodMLDSA is the golang-jwt signing method for one ML-DSA
// parameter set. Signing accepts any crypto.Signer whose public key is an
// ML-DSA key of that set; verification takes a *mldsa.PublicKey.
type signingMethodMLDSA struct{ alg string }

func (m signingMethodMLDSA) Alg() string { return m.alg }

func (m signingMethodMLDSA) Sign(signingString string, key any) ([]byte, error) {
	s, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("%w: %s needs a crypto.Signer, got %T", ErrInvalidKey, m.alg, key)
	}
	return signJOSE(s, m.alg, []byte(signingString))
}

func (m signingMethodMLDSA) Verify(signingString string, sig []byte, key any) error {
	pk, ok := key.(*mldsa.PublicKey)
	if !ok || pk.Parameters() != mldsaParams[m.alg] {
		return fmt.Errorf("%w: %s needs a matching *mldsa.PublicKey, got %T", ErrInvalidKey, m.alg, key)
	}
	if err := mldsa.Verify(pk, []byte(signingString), sig, nil); err != nil {
		return jwt.ErrTokenSignatureInvalid
	}
	return nil
}

func init() {
	for alg := range mldsaParams {
		a := alg
		jwt.RegisterSigningMethod(a, func() jwt.SigningMethod { return signingMethodMLDSA{alg: a} })
	}
}

// NewMLDSAJWK builds the public AKP JWK for pub with Kid set to the RFC
// 9964 §6 thumbprint.
func NewMLDSAJWK(pub *mldsa.PublicKey) JWK {
	j := JWK{
		Kty: ktyAKP,
		Alg: pub.Parameters().String(),
		Pub: base64.RawURLEncoding.EncodeToString(pub.Bytes()),
		Use: "sig",
	}
	j.Kid = j.Thumbprint()
	return j
}

// decodeMLDSA decodes the pub member of an AKP JWK for alg.
func decodeMLDSA(alg, pub string) (*mldsa.PublicKey, error) {
	raw, err := decodeKeyMember("pub", pub)
	if err != nil {
		return nil, err
	}
	pk, err := mldsa.NewPublicKey(mldsaParams[alg], raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %s pub: %w", ErrInvalidKey, alg, err)
	}
	return pk, nil
}

// generateMLDSA returns a fresh in-memory ML-DSA key for alg.
func generateMLDSA(alg string) (crypto.Signer, error) {
	return mldsa.GenerateKey(mldsaParams[alg])
}

// signMLDSA signs msg: pure ML-DSA, empty context (RFC 9964 §5, §7.2).
func signMLDSA(key crypto.Signer, msg []byte) ([]byte, error) {
	return key.Sign(rand.Reader, msg, crypto.Hash(0))
}
