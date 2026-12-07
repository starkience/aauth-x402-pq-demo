// Package binding ties an AAuth approval to an x402 offer and payment.
//
// Spike version. The offer digest uses a JCS-like canonical JSON (Go map
// key ordering after a JSON round trip), not a full RFC 8785 implementation.
package binding

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x402-foundation/x402/go/v2/types"
)

// NonceTag separates this nonce derivation from any other use of SHA-256
// over the same inputs.
const NonceTag = "x402-aauth-approval-v1"

// ScopePrefix marks the scope values that carry the purchase.
const ScopePrefix = "x402:"

// Canonical returns a canonical JSON encoding of v: sorted object keys,
// no insignificant whitespace, no HTML escaping.
func Canonical(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// OfferDigest is the base64url (no padding) SHA-256 of the canonical JSON
// of one x402 PaymentRequirements entry (the offer the payer accepts).
func OfferDigest(offer types.PaymentRequirements) (string, error) {
	c, err := Canonical(offer)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c)
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// Scope renders the purchase as AAuth scope values, so that the person
// server copies it into the auth token it signs (Protocol -11: an auth
// token's scope is the resource token's scope unless narrowed). Readable
// values are for the person; the offer digest is what binds.
//
// DESIGN NOTE (keep while the binding works this way): carrying purchase
// terms in scope stretches what scope is for, and the x402:* values are
// demo-only names. AAuth R3 would carry them as a hash-pinned R3 document
// (r3_uri, r3_s256, display) with r3_s256 and r3_granted in the auth token.
// See README "Design note: purchase terms travel in AAuth scope".
func Scope(offer types.PaymentRequirements, digest string) string {
	return strings.Join([]string{
		ScopePrefix + "offer:" + digest,
		ScopePrefix + "amount:" + offer.Amount,
		ScopePrefix + "asset:" + offer.Network + "/" + offer.Asset,
		ScopePrefix + "payto:" + offer.PayTo,
	}, " ")
}

// Nonce derives the EIP-3009 nonce from the auth token (the person
// server's signed approval, compact JWS as presented) and the offer digest:
//
//	SHA-256( NonceTag || 0x00 || SHA-256(authToken) || 0x00 || offerDigest )
//
// returned as 0x-prefixed hex (32 bytes).
func Nonce(authToken, offerDigest string) string {
	at := sha256.Sum256([]byte(authToken))
	h := sha256.New()
	h.Write([]byte(NonceTag))
	h.Write([]byte{0})
	h.Write(at[:])
	h.Write([]byte{0})
	h.Write([]byte(offerDigest))
	return "0x" + hex.EncodeToString(h.Sum(nil))
}

// EqualNonce compares two 0x-hex nonces case-insensitively.
func EqualNonce(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return strings.TrimPrefix(a, "0x") == strings.TrimPrefix(b, "0x")
}

// NonceFromPayload extracts authorization.nonce from an exact EVM payload.
func NonceFromPayload(p *types.PaymentPayload) (string, error) {
	auth, ok := p.Payload["authorization"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("payload has no authorization")
	}
	n, ok := auth["nonce"].(string)
	if !ok {
		return "", fmt.Errorf("authorization has no nonce")
	}
	return n, nil
}

// Terms are the purchase as written in scope.
type Terms struct {
	OfferDigest string
	Amount      string
	Asset       string // <CAIP-2 network>/<token address>
	PayTo       string
}

// ParseScope reads the x402:* values from a space-separated scope. Other
// scope values are ignored. A value that appears twice is an error, so a
// scope cannot name two offers or two amounts.
func ParseScope(scope string) (Terms, error) {
	var t Terms
	seen := map[string]bool{}
	for _, s := range strings.Fields(scope) {
		rest, ok := strings.CutPrefix(s, ScopePrefix)
		if !ok {
			continue
		}
		k, v, ok := strings.Cut(rest, ":")
		if !ok || v == "" {
			return Terms{}, fmt.Errorf("binding: malformed scope value %q", s)
		}
		if seen[k] {
			return Terms{}, fmt.Errorf("binding: scope names %q twice", k)
		}
		seen[k] = true
		switch k {
		case "offer":
			t.OfferDigest = v
		case "amount":
			t.Amount = v
		case "asset":
			t.Asset = v
		case "payto":
			t.PayTo = v
		default:
			return Terms{}, fmt.Errorf("binding: unknown scope value %q", s)
		}
	}
	if t.OfferDigest == "" || t.Amount == "" || t.Asset == "" || t.PayTo == "" {
		return Terms{}, fmt.Errorf("binding: scope lacks offer, amount, asset or payto")
	}
	return t, nil
}

// Matches reports, as an error, any difference between the scope terms and
// the offer: the digest must be the offer's, and the readable values (what
// the person saw) must equal the offer's fields.
func (t Terms) Matches(offer types.PaymentRequirements) error {
	d, err := OfferDigest(offer)
	if err != nil {
		return err
	}
	switch {
	case t.OfferDigest != d:
		return fmt.Errorf("binding: scope offer %s, offer digest %s", t.OfferDigest, d)
	case t.Amount != offer.Amount:
		return fmt.Errorf("binding: scope amount %s, offer amount %s", t.Amount, offer.Amount)
	case !strings.EqualFold(t.Asset, offer.Network+"/"+offer.Asset):
		return fmt.Errorf("binding: scope asset %s, offer asset %s/%s", t.Asset, offer.Network, offer.Asset)
	case !strings.EqualFold(t.PayTo, offer.PayTo):
		return fmt.Errorf("binding: scope payTo %s, offer payTo %s", t.PayTo, offer.PayTo)
	}
	return nil
}

// DecodeRequired decodes an x402 PAYMENT-REQUIRED header (base64 JSON).
func DecodeRequired(v string) (types.PaymentRequired, error) {
	var pr types.PaymentRequired
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return pr, err
	}
	return pr, json.Unmarshal(b, &pr)
}
