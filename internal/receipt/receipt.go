// Package receipt signs and verifies the seller's receipt in the x402
// "offer-receipt" extension format (specs/extensions/extension-offer-and-receipt.md
// in x402-foundation/x402), JWS form. The receipt is placed in the settlement
// response at extensions["offer-receipt"].info.receipt.
//
// Deviation: the spec asks for kid to be a DID URL; here kid is the seller's
// JWK kid, and the key is found through the seller's AAuth resource
// metadata (jwks_uri). The spec leaves signer authorization open (§4.5.1).
package receipt

import (
	"crypto"
	"encoding/json"
	"errors"
	"fmt"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/golang-jwt/jwt/v5"
)

// ExtensionKey is the x402 extension name.
const ExtensionKey = "offer-receipt"

// Payload is the receipt payload, version 1 (spec §5.2).
type Payload struct {
	Version     int    `json:"version"`
	Network     string `json:"network"`
	ResourceURL string `json:"resourceUrl"`
	Payer       string `json:"payer"`
	IssuedAt    int64  `json:"issuedAt"`
	Transaction string `json:"transaction,omitempty"`
}

// Artifact is the signed artifact (spec §3.1), JWS form only.
type Artifact struct {
	Format    string `json:"format"`
	Signature string `json:"signature"`
}

type claims struct {
	Payload
}

func (claims) GetExpirationTime() (*jwt.NumericDate, error) { return nil, nil }
func (claims) GetIssuedAt() (*jwt.NumericDate, error)       { return nil, nil }
func (claims) GetNotBefore() (*jwt.NumericDate, error)      { return nil, nil }
func (claims) GetIssuer() (string, error)                   { return "", nil }
func (claims) GetSubject() (string, error)                  { return "", nil }
func (claims) GetAudience() (jwt.ClaimStrings, error)       { return nil, nil }

// Sign signs p with key; jwk is the public key as published (its kid and
// alg go in the JWS header).
func Sign(key crypto.Signer, jwk aauth.JWK, p Payload) (Artifact, error) {
	m := jwt.GetSigningMethod(jwk.Alg)
	if m == nil {
		return Artifact{}, fmt.Errorf("receipt: no signing method for alg %q", jwk.Alg)
	}
	tok := jwt.NewWithClaims(m, claims{p})
	tok.Header["kid"] = jwk.Kid
	tok.Header["typ"] = "x402-receipt+jwt"
	s, err := tok.SignedString(key)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{Format: "jws", Signature: s}, nil
}

// ErrUnknownKey means the receipt's kid is not in the given key set.
var ErrUnknownKey = errors.New("receipt: kid not in key set")

// ErrAlgMismatch means the JWS header alg is not the alg of the key its kid
// names: the receipt contradicts the seller's published key.
var ErrAlgMismatch = errors.New("receipt: header alg is not the key's alg")

// Verify checks the JWS against keys and returns the payload and alg.
func Verify(a Artifact, keys aauth.JWKS) (Payload, string, error) {
	if a.Format != "jws" {
		return Payload{}, "", fmt.Errorf("receipt: format %q not supported", a.Format)
	}
	var c claims
	var alg string
	_, err := jwt.NewParser(jwt.WithValidMethods(aauth.AcceptedSignatureAlgs()), jwt.WithoutClaimsValidation()).ParseWithClaims(a.Signature, &c, func(t *jwt.Token) (any, error) {
		alg, _ = t.Header["alg"].(string)
		kid, _ := t.Header["kid"].(string)
		for _, k := range keys.Keys {
			if k.Kid == kid {
				if k.Alg != "" && k.Alg != alg {
					return nil, fmt.Errorf("%w: alg %q, key alg %q", ErrAlgMismatch, alg, k.Alg)
				}
				return k.PublicKey()
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrUnknownKey, kid)
	})
	if err != nil {
		return Payload{}, alg, err
	}
	if c.Version != 1 {
		return Payload{}, alg, fmt.Errorf("receipt: version %d not supported", c.Version)
	}
	return c.Payload, alg, nil
}

// FromExtensions extracts the receipt from a settlement response's
// extensions map.
func FromExtensions(ext map[string]any) (Artifact, bool) {
	e, ok := ext[ExtensionKey]
	if !ok {
		return Artifact{}, false
	}
	b, err := json.Marshal(e)
	if err != nil {
		return Artifact{}, false
	}
	var w struct {
		Info struct {
			Receipt Artifact `json:"receipt"`
		} `json:"info"`
	}
	if json.Unmarshal(b, &w) != nil || w.Info.Receipt.Signature == "" {
		return Artifact{}, false
	}
	return w.Info.Receipt, true
}

// Extension wraps a in the extension structure for SettleResponse.Extensions.
func Extension(a Artifact) map[string]any {
	return map[string]any{"info": map[string]any{"receipt": a}}
}
