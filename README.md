# AAuth × x402, post-quantum

An agent buys something for a person. **AAuth** tells the seller which person the agent acts for, and that the person approved this exact purchase. **x402** pays for it over HTTP. This demo runs both in one purchase, ties the approval to the payment, and can sign every AAuth message with a post-quantum algorithm (ML-DSA-65).

AAuth began as an individual [IETF Internet-Draft](https://datatracker.ietf.org/doc/draft-hardt-oauth-aauth-protocol/) by Dick Hardt, editor of OAuth 2.0 ([RFC 6749](https://www.rfc-editor.org/rfc/rfc6749)), and moved on 6 December 2026 to the OpenID Foundation's AAuth Working Group, where it continues as AAuth Protocol 1.0.

**Try it:** https://aauth-x402-pq-demo.vercel.app. Pick a scenario and press Run purchase. The page shows each step, the signed HTTP messages, every signature's size, and a real settlement on Base Sepolia (test USDC).

> **Work in progress.** Both standards are still changing, and so is this demo.
> - **AAuth** is a draft of the OpenID Foundation [AAuth Working Group](https://openid.net/wg/aauth/), still being written. For the official text, follow the Foundation's GitHub: [openid/aauth-protocol](https://github.com/openid/aauth-protocol) is the spec (AAuth Protocol 1.0, draft 00, 6 December 2026), and [openid/aauth](https://github.com/openid/aauth) is the working group's home (charter, meetings, process). This demo was built against the earlier individual draft, [draft-hardt-oauth-aauth-protocol-11](https://datatracker.ietf.org/doc/draft-hardt-oauth-aauth-protocol/), and has not been re-checked against draft 00.
> - **Algorithms.** The published draft uses Ed25519. The working group's current direction is ML-DSA-65 for every server key and RS256 for the agent's key ([PR #23](https://github.com/openid/aauth-protocol/pull/23), open, not merged). AAuth's JavaScript library has started on it: an RS256 key for every agent token, and ML-DSA-65 agent provider keys as an option ([`aauth-dev/packages-js`](https://github.com/aauth-dev/packages-js), 8 December 2026). This demo does not follow it yet: it offers Ed25519, ML-DSA-65 tokens with an Ed25519 request key, or ML-DSA-65 everywhere. It has no RS256.
> - **aauth-go runs from our own fork.** The demo uses [aauth-go](https://github.com/aauth-dev/aauth-go), a community Go implementation of the draft, not part of the official spec work. It runs through our own fork in `third_party/aauth-go`. Upstream aauth-go has no ML-DSA. We added it in the fork. The patches are not upstreamed.
> - **The link between AAuth and x402 is ours.** Neither standard defines it. See [The binding](#the-binding-ours).
>
> Testnet only. Educational, not production code.

## How AAuth fits in x402

This section describes the two specs, not a library. The AAuth draft plans for x402: a `402` "says authorization and payment are both required; the payment requirement is conveyed separately, by x402" ([AAuth Protocol, Requirement Responses](https://openid.github.io/aauth-protocol/main.html#requirement-responses)). In this demo, aauth-go needs wrappers from us to carry the payment: see [A gap in aauth-go](#a-gap-in-aauth-go).

An x402 payment (v2, exact scheme, an EIP-3009 USDC transfer) proves that a wallet signed a transfer matching the offer. It says nothing about who the buyer is. AAuth fills that gap:

| The seller asks | x402 alone | x402 + AAuth |
|---|---|---|
| Which person does the agent act for? | unknown | a pseudonymous id per seller, from the person's person server |
| Did that person approve this purchase? | unknown: anyone holding the wallet key can pay | a signed approval of this exact offer |
| Evidence if disputed | a transfer on chain | the approval, the signed request and the payment, linked |

For anonymous pay-per-call, x402 alone is enough. AAuth matters when an agent spends for someone: a person's budget, a company card, a seller that must know its customer, or a dispute.

Both protocols work at the HTTP level, so they share one request:

| | AAuth | x402 |
|---|---|---|
| Asks | `401` + `AAuth-Requirement`: acting for whom? | `402` + `PAYMENT-REQUIRED`: the offer |
| Proof sent | `Signature-Key` (a token) + `Signature` ([RFC 9421](https://www.rfc-editor.org/rfc/rfc9421)) | `PAYMENT-SIGNATURE` (an [EIP-3009](https://eips.ethereum.org/EIPS/eip-3009) authorization) |
| Checked by | the seller, against the issuers' keys | a facilitator (`/verify`, `/settle`) and the chain |

x402's own headers go through unchanged. AAuth adds one header to the 402 and three to the paid request. The x402.org facilitator settles the payment without any change.

One purchase:

```mermaid
sequenceDiagram
    participant A as Agent
    box rgba(59,130,246,0.12) AAuth
    participant AP as Agent provider
    participant PS as Person server
    actor P as Person
    end
    participant S as Seller
    box rgba(245,158,11,0.14) x402
    participant F as Facilitator (x402.org)
    participant C as Base Sepolia
    end
    A->>AP: 1. get agent token
    A->>S: 2. GET /item, signed with the agent's key
    S-->>A: 401: acting for whom?
    A->>PS: 3. get person token
    A->>S: GET /item with person token
    S-->>A: 4. 402: x402 offer + AAuth challenge naming the same terms
    A->>PS: ask to approve the purchase
    PS->>P: 5. approve 0.001 USDC to 0x49eb…?
    P-->>PS: approve
    PS-->>A: 6. auth token = signed approval of this offer
    Note over A: 7. sign the USDC transfer, nonce derived from the approval (ours)
    A->>S: 8. approval + payment in one signed request
    Note over S: approval matches offer, nonce matches approval (ours)
    S->>F: 9. verify and settle
    F->>C: transferWithAuthorization
    S-->>A: 10. item + signed receipt
```

Without the approval at step 5, the person server issues no auth token, and the seller refuses the payment.

## The binding (ours)

AAuth and x402 do not refer to each other, so the demo adds two links:

1. **The approval names the offer.** The seller writes the x402 offer into the `scope` of its AAuth resource token, and the person server signs that scope into the auth token:
   ```
   x402:offer:<SHA-256 of the offer> x402:amount:<units> x402:asset:<network>/<token> x402:payto:<address>
   ```
2. **The payment names the approval.** The EIP-3009 nonce is derived from the auth token and the offer:
   ```
   nonce = SHA-256( "x402-aauth-approval-v1" ‖ 0 ‖ SHA-256(auth token) ‖ 0 ‖ offer digest )
   ```

Before x402 settles, the seller checks that the approval comes from a person server it trusts, that it names this offer, and that the nonce matches. If any check fails, it answers `403` and nothing settles. USDC accepts each nonce once, so one approval pays at most once.

**Limits:**
- On chain the nonce looks random. Only someone holding the approval, the offer and the transaction can show the link.
- Nothing ties the wallet to the agent or the person.
- `scope` is meant for permissions, not prices. The `x402:*` values are made up for this demo, and the person server sees raw strings, not consent text. AAuth's [R3 draft](https://datatracker.ietf.org/doc/draft-hardt-aauth-r3/) (a hash-pinned document with a `display` section) may fit better. We have not tried it.

| Part | Standard or ours |
|---|---|
| Agent, person, resource and auth tokens; signed requests | AAuth ([openid/aauth-protocol](https://github.com/openid/aauth-protocol)), through our fork of aauth-go |
| `402` offer, `PAYMENT-SIGNATURE`, facilitator settlement | x402 v2, exact scheme on EVM |
| Seller's receipt | x402 `offer-receipt` extension, signed with the seller's AAuth key (ours) |
| Offer in `scope`, nonce from the approval | ours |
| Evidence package and checker (`verified` / `contradicted` / `indeterminate`) | ours |
| ML-DSA in aauth-go | ours, in `third_party/aauth-go` |

## Scenarios

The server runs five purchases. The page offers three of them (You approve, You decline, Payment doesn't match); the two spending-rule scenarios run through the API (`"scenario": "policy"` or `"over-limit"` on `POST /api/run`), and their runs still replay from the page's history.

| Scenario | What happens |
|---|---|
| You approve | The run waits at step 5 (beat ③ on the page) for your click, then pays. |
| Spending rule approves | The person server approves on its own: the rule allows up to 0.01 USDC at this seller. |
| Over spending limit | The rule allows 0.0005 USDC, the item costs 0.001. No auth token, no payment. |
| You decline | No auth token, no payment. |
| Payment doesn't match approval | The agent signs a payment with a nonce not derived from the approval. The seller refuses at step 8, before settlement. |

The spending rule is written into this demo's person server. AAuth does not define spending rules.

## Post-quantum

Every AAuth signature can be ML-DSA-65 ([RFC 9964](https://www.rfc-editor.org/rfc/rfc9964), Go's `crypto/mldsa`): the agent, person, resource and auth tokens, each request signature, and the seller's receipt. The payment stays classical: USDC's EIP-3009 checks secp256k1 signatures. A post-quantum payer would need a smart-contract account (ERC-1271), which is not built.

Signing and verifying are fast (about 0.4 ms and 0.1 ms). Size is the cost (`docs/BENCHMARKS.md`):

| | Ed25519 | ML-DSA-65 tokens, Ed25519 request key | ML-DSA-65 everywhere |
|---|---|---|---|
| Headers of the paid request | 2.2 KB | 6.6 KB | 14.3 KB |
| Largest header (`Signature-Key`) | 1.0 KB | 5.3 KB | 8.7 KB |

With default settings, nginx rejects every ML-DSA level (8 KiB per request header line, 4 KiB of response headers). HAProxy and Node fail at ML-DSA-87. Caddy, Envoy and Traefik pass every size measured (`docs/PROXY-HEADERS.md`). On the response side, `proxy_buffer_size 8k` fixes nginx for ML-DSA-44 and ML-DSA-65. ML-DSA-87 needs `16k` plus `proxy_busy_buffers_size 24k`, because `16k` alone stops nginx from starting (`docs/PROXY-HEADERS.md`, nginx response-buffer fix).

The fork needed no protocol change: an `AKP` key type with RFC 9964 thumbprints, ML-DSA JWS, ML-DSA RFC 9421 signatures (httpsign ≥ v0.6.5), jwx v4 and Go 1.27. It passes aauth-go's own tests, matches the RFC 9964 test vector, and cross-checks both ways against a JavaScript ML-DSA implementation (`tools/crosscheck`). Interop with `packages-js` is not tested. `third_party/aauth-go/PATCHES.md` lists every change.

## A gap in aauth-go

aauth-go is a community implementation, so this is a gap in one library, not in the AAuth spec. Its payment hook cannot carry an x402 v2 payment: it does not see the price (in the `PAYMENT-REQUIRED` header), it cannot add the payment header to the retried request, and it does not get the auth token. Its resource side also always answers `401`, never a `402` carrying `AAuth-Requirement`. The demo works around both (`internal/pay/transport.go`, `internal/seller/seller.go`). Reported upstream as [aauth-go#14](https://github.com/aauth-dev/aauth-go/issues/14). `internal/demo/hookonly_test.go` reproduces it.

## What the demo does not show

- All parties run in one process with fresh keys each run, so ids change every run.
- The checker verifies against the keys recorded in the run. It shows the evidence is consistent, not who the issuers are. Live runs re-fetch the transfer from the chain.
- The person is pseudonymous: no legal identity or KYC.
- On the website you play the person. The agent and the wallet are the demo's.

## Run it

Requires Go 1.27 (`GOTOOLCHAIN=auto` fetches it).

```sh
go run ./cmd/ui     # the page at http://127.0.0.1:8402
go test ./...       # offline, negative cases included
```

Without keys the page runs Simulated: a stub facilitator, nothing on chain. For live runs, copy `.env.example` to `.env` and set `RPC_URL`, `PAYER_PRIVATE_KEY` (with test USDC) and `SELLER_PAY_TO`. Live runs settle through the public x402.org facilitator.

```sh
go run ./cmd/demo -facilitator hosted                   # one purchase from the terminal
go run ./cmd/checker -rpc env runs/<time>/evidence.json # re-check a run against the chain
go run ./cmd/bench                                      # sizes and timings -> docs/BENCHMARKS.md
```

| Path | What it is |
|---|---|
| `internal/binding` | offer digest, `x402:*` scope values, nonce derivation |
| `internal/seller` | the seller: AAuth challenge, x402 middleware, checks before settlement, receipt |
| `internal/pay` | the payer: EIP-3009 transfer with the approval-derived nonce |
| `internal/demo` | one purchase end to end, all parties in-process |
| `internal/checker`, `internal/evidence`, `internal/receipt` | evidence package and offline checker |
| `internal/ui` | the page and its server |
| `third_party/aauth-go` | our fork of aauth-go at `ae3796e`, with ML-DSA |

**Hosting.** Run page and server together (`Dockerfile`), or build a static page with `tools/site/build.sh https://<server>` and set `ALLOWED_ORIGINS` on the server. Server settings are in `.env.example`: `LIVE_OPEN` or `LIVE_PASSCODE`, `LIVE_DAILY_CAP`, `HISTORY_FILE` (keeps the "Latest live transactions" list across restarts). `docs/STATUS.md` has the current deployment and a dated log.
