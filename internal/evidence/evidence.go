// Package evidence defines the evidence package: one JSON file holding
// everything needed to check, offline, that a payment was approved by a
// person for that exact offer and settled on chain.
package evidence

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	aauth "github.com/aauth-dev/aauth-go"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/starkience/aauth-x402-pq-demo/internal/binding"
	"github.com/starkience/aauth-x402-pq-demo/internal/pay"
)

// Format names this package layout.
const Format = "aauth-x402-evidence/v1"

// BindingNote is carried in every package while purchase terms travel in
// AAuth scope (see README, design note).
const BindingNote = "Purchase terms are carried in AAuth scope values (x402:offer/amount/asset/payto); " +
	"this stretches what scope is for and the x402:* names are demo-only. AAuth R3 would carry them as a " +
	"hash-pinned R3 document (r3_uri, r3_s256, display) with r3_s256 and r3_granted in the auth token."

// Package is the evidence package.
type Package struct {
	Format      string    `json:"format"`
	BindingNote string    `json:"binding_note"`
	CreatedAt   time.Time `json:"created_at"`

	// Parties, by server identifier.
	Resource      string `json:"resource"`       // the seller (resource) identifier
	PersonServer  string `json:"person_server"`  // PS that signed the approval
	AgentProvider string `json:"agent_provider"` // issuer of the agent token
	// LocalIdentifiers is true when the parties are http/localhost
	// identifiers (a local run): the checker then relaxes AAuth's server
	// identifier rule and says so.
	LocalIdentifiers bool `json:"local_identifiers"`
	// Simulated is true when a stub facilitator settled the payment: the
	// transaction and its chain receipt are made up. The checker then
	// reports the chain checks indeterminate, never verified.
	Simulated bool `json:"simulated,omitempty"`

	PaymentRequired types.PaymentRequired     `json:"payment_required"`
	Offer           types.PaymentRequirements `json:"offer"` // the accepted entry
	OfferDigest     string                    `json:"offer_s256"`

	AgentToken    string `json:"agent_token"`
	ResourceToken string `json:"resource_token"`
	AuthToken     string `json:"auth_token"`

	PaidRequest     pay.WireRequest      `json:"paid_request"`
	Payment         types.PaymentPayload `json:"payment"` // PAYMENT-SIGNATURE, decoded
	PaymentResponse map[string]any       `json:"payment_response"`

	Nonce NonceInputs   `json:"nonce"`
	Chain *ChainReceipt `json:"chain,omitempty"`
	Keys  []KeySet      `json:"keys"` // JWKS snapshots
}

// NonceInputs documents the nonce derivation.
type NonceInputs struct {
	Construction string `json:"construction"`
	Tag          string `json:"tag"`
	Nonce        string `json:"nonce"`
}

// ChainReceipt is the part of the transaction receipt the checker needs.
type ChainReceipt struct {
	Network     string `json:"network"`
	TxHash      string `json:"tx_hash"`
	BlockNumber uint64 `json:"block_number"`
	BlockTime   int64  `json:"block_time"`
	Status      uint64 `json:"status"`
	Logs        []Log  `json:"logs"`
}

// Log is one event log.
type Log struct {
	Address string   `json:"address"`
	Topics  []string `json:"topics"`
	Data    string   `json:"data"`
}

// KeySet is a JWKS snapshot for one (issuer, metadata document) pair.
type KeySet struct {
	Issuer    string     `json:"issuer"`
	DWK       string     `json:"dwk"`
	JWKSURI   string     `json:"jwks_uri"`
	FetchedAt time.Time  `json:"fetched_at"`
	JWKS      aauth.JWKS `json:"jwks"`
}

// Build assembles a package from the payer's trace.
func Build(tr pay.Trace, resource, ps, ap string) (*Package, error) {
	if tr.Paid == nil || tr.PaidRequest == nil || tr.PaymentRequired == nil {
		return nil, errors.New("evidence: trace has no paid request")
	}
	return &Package{
		Format: Format, BindingNote: BindingNote, CreatedAt: time.Now().UTC(),
		Resource: resource, PersonServer: ps, AgentProvider: ap,
		LocalIdentifiers: isLocal(resource) || isLocal(ps) || isLocal(ap),
		PaymentRequired:  *tr.PaymentRequired, Offer: tr.Paid.Offer, OfferDigest: tr.Paid.OfferDigest,
		AgentToken: tr.AgentToken, ResourceToken: tr.ResourceToken, AuthToken: tr.Paid.AuthToken,
		PaidRequest: *tr.PaidRequest, Payment: tr.Paid.Payload, PaymentResponse: tr.PaymentResponse,
		Nonce: NonceInputs{
			Construction: "SHA-256(tag || 0x00 || SHA-256(auth_token) || 0x00 || offer_s256)",
			Tag:          binding.NonceTag, Nonce: tr.Paid.Nonce,
		},
	}, nil
}

func isLocal(u string) bool {
	return strings.HasPrefix(u, "http://127.0.0.1") || strings.HasPrefix(u, "http://localhost")
}

// Snapshot fetches {iss}/.well-known/{dwk}, then its jwks_uri.
func Snapshot(ctx context.Context, hc *http.Client, iss, dwk string) (KeySet, error) {
	var md aauth.ServerMetadata
	if err := getJSON(ctx, hc, strings.TrimSuffix(iss, "/")+"/.well-known/"+dwk, &md); err != nil {
		return KeySet{}, err
	}
	if md.Issuer != iss {
		return KeySet{}, fmt.Errorf("evidence: metadata issuer %q, want %q", md.Issuer, iss)
	}
	var ks aauth.JWKS
	if err := getJSON(ctx, hc, md.JWKSURI, &ks); err != nil {
		return KeySet{}, err
	}
	return KeySet{Issuer: iss, DWK: dwk, JWKSURI: md.JWKSURI, FetchedAt: time.Now().UTC(), JWKS: ks}, nil
}

func getJSON(ctx context.Context, hc *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("evidence: GET %s: %s", url, res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

// FetchChain reads the transaction receipt and block time over RPC.
func FetchChain(ctx context.Context, rpc, network, tx string) (*ChainReceipt, error) {
	ec, err := ethclient.DialContext(ctx, rpc)
	if err != nil {
		return nil, err
	}
	defer ec.Close()
	r, err := ec.TransactionReceipt(ctx, common.HexToHash(tx))
	if err != nil {
		return nil, err
	}
	h, err := ec.HeaderByHash(ctx, r.BlockHash)
	if err != nil {
		return nil, err
	}
	out := &ChainReceipt{Network: network, TxHash: r.TxHash.Hex(), BlockNumber: r.BlockNumber.Uint64(),
		BlockTime: int64(h.Time), Status: r.Status}
	for _, l := range r.Logs {
		lg := Log{Address: l.Address.Hex(), Data: "0x" + common.Bytes2Hex(l.Data)}
		for _, t := range l.Topics {
			lg.Topics = append(lg.Topics, t.Hex())
		}
		out.Logs = append(out.Logs, lg)
	}
	return out, nil
}

// Save writes p as indented JSON.
func (p *Package) Save(path string) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Load reads a package.
func Load(path string) (*Package, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Package
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.Format != Format {
		return nil, fmt.Errorf("evidence: format %q, want %q", p.Format, Format)
	}
	return &p, nil
}

// ErrNoKey means the snapshot holds no key for (issuer, dwk, kid).
var ErrNoKey = errors.New("evidence: no key in snapshot")

// Resolver is an aauth.KeyResolver over the package's JWKS snapshots: no
// network. Missing records whether a lookup failed for lack of a key (an
// indeterminate outcome, not a contradiction).
type Resolver struct {
	Keys    []KeySet
	Missing bool
}

// ResolveKey implements aauth.KeyResolver.
func (r *Resolver) ResolveKey(_ context.Context, iss, dwk, kid string, _ *aauth.JWK) (crypto.PublicKey, error) {
	k, ok := r.Find(iss, dwk, kid)
	if !ok {
		r.Missing = true
		return nil, fmt.Errorf("%w: iss=%s dwk=%s kid=%s", ErrNoKey, iss, dwk, kid)
	}
	return k.PublicKey()
}

// Find returns the JWK for (iss, dwk, kid).
func (r *Resolver) Find(iss, dwk, kid string) (aauth.JWK, bool) {
	for _, ks := range r.Keys {
		if ks.Issuer != iss || ks.DWK != dwk {
			continue
		}
		for _, k := range ks.JWKS.Keys {
			if k.Kid == kid {
				return k, true
			}
		}
	}
	return aauth.JWK{}, false
}

// Set returns the JWKS snapshot for (iss, dwk).
func (r *Resolver) Set(iss, dwk string) (aauth.JWKS, bool) {
	for _, ks := range r.Keys {
		if ks.Issuer == iss && ks.DWK == dwk {
			return ks.JWKS, true
		}
	}
	return aauth.JWKS{}, false
}
