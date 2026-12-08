# AAuth × x402, post-quantum

An agent buys something for a person. **AAuth** says who the agent is, who it acts for, and that the person approved this purchase. **x402** pays for it over HTTP. This Go demo runs both in one purchase, ties the approval to the payment, and signs every AAuth message with a post-quantum algorithm (ML-DSA-65). The AAuth library it uses, aauth-go, has no ML-DSA, so we forked it and added ML-DSA ourselves.

Research demo, work in progress. Testnet only (Base Sepolia, test USDC).

**Try it:** https://aauth-x402-pq-demo.vercel.app. Press Run and approve the purchase. You see each step, the full signed HTTP message, every signature's algorithm and size, and a real settlement on Base Sepolia.

## Why combine them

A core x402 payment (v2, exact scheme, an EIP-3009 transfer) proves that a wallet signed a transfer matching the offer. AAuth answers the other questions a seller has about the buyer.

| The seller asks | x402 core today | x402 + AAuth |
|---|---|---|
| Who pays? | a wallet address (the sign-in-with-x extension can add proof that the client controls a wallet) | the wallet, plus the agent: its key vouched for by its agent provider |
| On whose behalf? | unknown | a person, pseudonymous, through their person server |
| Did a person allow this purchase? | unknown: whoever holds the wallet key can pay | a signed approval of this exact offer |
| Same caller as before? | only if the same wallet is reused (a new one is free) | agent and person ids persist; every request is signed |
| Evidence if disputed | a transfer on chain, plus a seller-signed receipt if the seller uses the offer-receipt extension | approval, signed request and payment, linked |

The middle column is core x402 v2 (as in the Go SDK v2.33.0) plus the two extensions named: sign-in-with-x is in that SDK; offer-receipt is an x402 extension this demo implements itself.

You need both when an agent spends for someone: a person's budget, a company card, a seller that must know its customer, or a dispute. For anonymous pay-per-call, x402 alone is enough.

## How they fit

AAuth and x402 run side by side, each answering its own question. The seller checks both on the same request. It verifies the AAuth tokens itself, against the issuers' keys, and hands the payment to x402.

```mermaid
flowchart LR
    AG["Agent"]
    S["Seller<br/>(the resource)"]
    subgraph AAUTH["AAuth: who is asking, for whom, approved?"]
        AP["Agent provider<br/>vouches for the agent"]
        PS["Person server<br/>the person approves"]
    end
    subgraph X402["x402: is it paid?"]
        F["Facilitator<br/>verifies, settles"]
        C[("Base<br/>USDC transfer")]
    end
    B["Binding (our construction)<br/>approval names the offer,<br/>payment nonce derived from the approval"]
    AP -- "agent token" --> AG
    PS -- "person token,<br/>approval" --> AG
    AG == "one HTTP request:<br/>AAuth tokens + signature<br/>+ x402 payment" ==> S
    S -- "settle" --> F --> C
    AAUTH -.- B -.- X402

    classDef aauth fill:#3b82f633,stroke:#3b82f6,stroke-width:2px
    classDef x402 fill:#f59e0b33,stroke:#d97706,stroke-width:2px
    classDef both fill:#8b5cf61f,stroke:#8b5cf6,stroke-width:1px
    classDef ours fill:#10b98126,stroke:#10b981,stroke-width:2px,stroke-dasharray:5 3
    class AP,PS aauth
    class F,C x402
    class AG,S both
    class B ours
    style AAUTH fill:#3b82f614,stroke:#3b82f6,stroke-width:2px
    style X402 fill:#f59e0b14,stroke:#d97706,stroke-width:2px
    linkStyle 0,1 stroke:#3b82f6,stroke-width:2px
    linkStyle 3,4 stroke:#d97706,stroke-width:2px
    linkStyle 5,6 stroke:#10b981,stroke-width:2px
```

**Colors:** blue = AAuth, amber = x402, green (dashed) = this demo's addition. Purple (Agent, Seller) speaks both. Grey boxes on arrows are plain labels.

Both work at the HTTP level, with status codes and headers:

| | AAuth | x402 |
|---|---|---|
| Asks | `401` + `AAuth-Requirement`: acting for whom? | `402` + `PAYMENT-REQUIRED`: the offer |
| Proof sent | `Signature-Key` (a token) + `Signature` ([RFC 9421](https://www.rfc-editor.org/rfc/rfc9421)) | `PAYMENT-SIGNATURE` (an [EIP-3009](https://eips.ethereum.org/EIPS/eip-3009) transfer authorization) |
| Checked by | the seller, against the issuers' keys | a facilitator (`/verify`, `/settle`) and the chain |

One purchase, as the demo runs it:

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
    rect rgba(59,130,246,0.12)
    A->>AP: 1. get agent token
    A->>S: 2. GET /item, signed with the agent's key
    S-->>A: 401: acting for whom?
    A->>PS: 3. get person token
    end
    A->>S: GET /item with person token
    S-->>A: 4. 402: x402 offer + AAuth resource token naming the same terms
    rect rgba(59,130,246,0.12)
    A->>PS: ask to approve the purchase
    PS->>P: 5. approve 0.001 USDC to 0x49eb…?
    P-->>PS: approve
    PS-->>A: 6. auth token = signed approval of this offer
    end
    rect rgba(245,158,11,0.14)
    Note over A: 7. sign the USDC transfer (EIP-3009), nonce derived from the approval
    end
    A->>S: 8. GET /item: approval + payment in one signed request
    rect rgba(16,185,129,0.16)
    Note over S: checks approval matches offer and nonce matches approval (ours)
    end
    rect rgba(245,158,11,0.14)
    S->>F: 9. settle
    F->>C: transferWithAuthorization
    end
    S-->>A: 10. item + signed receipt
    rect rgba(16,185,129,0.16)
    Note over A,C: 11. checker verifies the evidence package (ours)
    end
```

**Colors:** blue = AAuth messages, amber = x402 messages, green = this demo's additions. Uncolored steps (4, 8, 10) carry both: the 402 holds the x402 offer and an AAuth resource token, the paid request holds the approval and the payment, and the receipt is x402's offer-receipt signed with the seller's AAuth key.

The person approves at step 5. Without that approval the person server issues no auth token, and without the auth token the seller refuses the payment.

## The binding: what is ours

AAuth and x402 don't refer to each other, so this demo adds two links:

1. **The approval names the offer.** The seller writes the x402 offer into the AAuth `scope` of its resource token. The person server signs that scope into the auth token.
   ```
   x402:offer:<SHA-256 of the offer> x402:amount:<units> x402:asset:<network>/<token> x402:payto:<address>
   ```
2. **The payment names the approval.** The EIP-3009 nonce is derived from the auth token and the offer:
   ```
   nonce = SHA-256( "x402-aauth-approval-v1" ‖ 0 ‖ SHA-256(auth token) ‖ 0 ‖ offer digest )
   ```

**Who enforces it:**
- **The payer** refuses to sign unless the approval matches the offer.
- **The seller** checks three things before letting x402 settle: the approval comes from the person server it trusts, the approval names this offer, and the nonce matches. If any check fails, it answers `403` and nothing settles.
- **USDC** accepts each nonce once, so one approval pays at most once.
- **The facilitator** (x402.org) runs unchanged and sees the nonce as 32 opaque bytes.

**What it does not do:**
- On chain the nonce looks random. Only someone holding the evidence (approval, offer and transaction) can show the link.
- Nothing ties the wallet to the agent or the person. The binding ties this approval to this payment.
- The AAuth request signature covers `@method @authority @path signature-key`, not `PAYMENT-SIGNATURE`. Only the nonce ties the payment to the approval.

| Part | Standard or ours |
|---|---|
| Agent, person, resource and auth tokens; signed requests | AAuth ([protocol draft -11](https://datatracker.ietf.org/doc/draft-hardt-oauth-aauth-protocol/), [aauth-go](https://pkg.go.dev/github.com/aauth-dev/aauth-go)) |
| `402` offer, `PAYMENT-SIGNATURE`, facilitator settlement | x402 v2, exact scheme on EVM ([x402.org](https://x402.org)) |
| Seller's receipt | x402 `offer-receipt` extension, JWS; **ours:** signed with the seller's AAuth key, named by key id instead of a DID |
| Offer terms in `scope`, `x402:*` values | **ours** |
| Nonce derived from the approval | **ours** |
| Evidence package and checker (`verified` / `contradicted` / `indeterminate`) | **ours** |
| ML-DSA in aauth-go | **ours**, a patch in `third_party/aauth-go` |

Carrying the terms in `scope` stretches a field meant for permissions. The design note at the end covers the problems and what AAuth R3 would bring.

## What we hit in aauth-go

AAuth's protocol needed no change. The gaps were in aauth-go, the Go library (checked at `ae3796e`, its latest `main`, and x402 Go SDK v2.33.0).

**Agent side: the payment hook.** When a resource answers 402, aauth-go's `Transport` gets the auth token if the 402 asks for one, calls `Payment.Settle(ctx, *PaymentRequiredError)`, then resends the request (`third_party/aauth-go/transport.go:285-303`).

- **It can't see the price.** With x402 v2, the hook gets the seller's URL, the AAuth requirement and a body holding only an error message, but not the price, which is only in the `PAYMENT-REQUIRED` header. (x402 v1 put it in the body.)
- **It can't send the payment.** With x402 (v1 and v2), the payment travels inside the retried request, as a header (`PAYMENT-SIGNATURE`; `X-PAYMENT` in v1). `Settle` can only return "paid" or an error.
- **It doesn't get the auth token.** In our design the payment's nonce is derived from it, to link the payment to the person's approval.

**Resource side.**

- **No 402 with AAuth.** The protocol allows a 402 carrying `AAuth-Requirement: requirement=auth-token` (approval and payment both required), but `ChallengeAuthToken` always writes 401 (`requirement.go:133`), and `ResourceGuard` takes a fixed `Scope` per route (`guard.go:56`), so it can't ask approval for a per-request price.

**How the demo gets the payment through.**

- **Agent:** a thin layer under aauth-go (`internal/pay/transport.go`) reads the price from the 402's header, then adds the payment, with its nonce derived from the auth token, to the retried request. aauth-go's own hook is left empty; it is only set because aauth-go does not retry a 402 without one.
- **Seller:** x402's middleware writes its 402 with the price, then the seller adds `AAuth-Requirement` to that same response (`internal/seller/seller.go`), so one 402 asks for both.

`TestPaymentHookAloneCannotPayX402` (`internal/demo/hookonly_test.go`) runs the purchase with only aauth-go's hook: the retries carry the auth token but no payment, the seller answers 402 each time, and nothing settles.

A possible fix in aauth-go: pass the 402's headers and the auth token to the hook, let it return headers for the retry, and add a 402 variant of the auth-token challenge. aauth-go's own tests use a fake payment handler, and we found no issue or pull request on this (checked 2026-12-07).

## Post-quantum

The upstream AAuth Go library, [aauth-go](https://github.com/aauth-dev/aauth-go), has no ML-DSA (checked on its `main` at `ae3796e`, 2026-12-07). We copied aauth-go at `ae3796e` into `third_party/aauth-go`, added ML-DSA there ourselves, and the demo builds against that copy through a `replace` line in `go.mod`. The changes stay in this fork; they have not been proposed upstream. Since then, AAuth's JavaScript library added ML-DSA-65 verification and ML-DSA resource tokens (`aauth-dev/packages-js` PR #41, `@aauth/resource` 3.2.0, merged 2026-12-07); interop with this fork is not tested. `third_party/aauth-go/PATCHES.md` lists every changed file.

Every AAuth signature can be ML-DSA ([RFC 9964](https://www.rfc-editor.org/rfc/rfc9964), Go's `crypto/mldsa`): the agent token, person token, resource token and auth token, each request signature, and the seller's receipt. The demo defaults to ML-DSA-65 everywhere; Ed25519 can still be selected.

**Still classical:**
- The payment. USDC's EIP-3009 checks secp256k1 signatures, so x402's exact scheme on EVM is classical by construction. A post-quantum payer would need a smart-contract account (ERC-1271), which is not built.
- The facilitator's transaction and the chain itself.

**Cost:** ML-DSA-65 signs in about 0.4 ms and verifies in about 0.1 ms. Size grows far more (`docs/BENCHMARKS.md`):

| | Ed25519 | ML-DSA-65 tokens, Ed25519 request key | ML-DSA-65 everywhere |
|---|---|---|---|
| Agent token | 600 B | 4.9 KB | 8.3 KB |
| Headers of the paid request | 2.2 KB | 6.6 KB | 14.3 KB |
| Largest single header (`Signature-Key`) | 1.0 KB | 5.3 KB | 8.7 KB |

The paid request is the largest message, so a proxy that rejects big headers fails on the request that carries the payment. With default proxy settings (`docs/PROXY-HEADERS.md`):
- nginx fails at every ML-DSA level: 502 when response headers exceed 4 KiB, 400 when one request header line exceeds 8 KiB.
- HAProxy and Node fail at ML-DSA-87 (431).
- Caddy, Envoy and Traefik pass every size measured.

ML-DSA tokens with an Ed25519 per-request key pass everything except nginx.

**Adding ML-DSA to aauth-go** needed no change to the protocol, its claims or its flows. The changes are in the libraries:
- an `AKP` key type with a `pub` member and RFC 9964 thumbprints;
- ML-DSA JWS;
- RFC 9421 request signatures, which need httpsign ≥ v0.6.5;
- jwx v4;
- Go 1.27.

The patch passes aauth-go's own tests, matches the RFC 9964 test vector, and cross-checks both ways against a JavaScript ML-DSA implementation (`tools/crosscheck`, @noble/post-quantum).

## What this demo does not show

- All parties run in one process, with fresh keys each run. The agent provider and person server share one server, and ids are local (`aauth:buyer-1@127.0.0.1`), so they change every run.
- The checker verifies against the keys recorded in the run. Those issuers exist only for the run, so the checker shows the package is consistent; it cannot show who the issuers are. Live runs also re-fetch the chain receipt. In Simulated mode the transaction is made up, so the overall result is `indeterminate`.
- The person is pseudonymous. No legal identity, KYC or attributes are involved.
- You cannot bring your own agent, identity or wallet. On the website you play the person; the agent and the wallet are the demo's.

## Run it

Requires Go 1.27 (for `crypto/mldsa`); with `GOTOOLCHAIN=auto`, the go command fetches it.

```sh
go run ./cmd/ui     # the web page at http://127.0.0.1:8402
```

Without keys, the page runs in Simulated mode: a stub facilitator, nothing on chain. For live runs on Base Sepolia, copy `.env.example` to `.env` (git-ignored) and set `RPC_URL`, `PAYER_PRIVATE_KEY` and `SELLER_PAY_TO`. The payer needs test USDC. Live runs settle through the public x402.org facilitator, unchanged. They also go through our own facilitator if you set `FACILITATOR_PRIVATE_KEY`, whose key pays the gas.

```sh
go run ./cmd/demo                         # one purchase from the terminal, you approve on the console (our facilitator: needs FACILITATOR_PRIVATE_KEY)
go run ./cmd/demo -facilitator hosted     # settle through x402.org instead of our own facilitator
go run ./cmd/demo -alg Ed25519 -request-alg Ed25519    # classical run
go run ./cmd/checker -rpc env runs/<time>/evidence.json # re-check a run, re-fetching the chain receipt
go test ./...                             # offline (stub facilitator), negative cases included
go run ./cmd/bench                        # sizes and timings, classical vs ML-DSA -> docs/BENCHMARKS.md
node tools/crosscheck/verify.mjs runs/<time>/evidence.json   # independent ML-DSA check (npm ci first)
GOTOOLCHAIN=go1.27.0 tools/proxytest/run.sh                  # header sizes through default proxies (Docker)
```

## Repository map

| Path | What it is |
|---|---|
| `internal/binding` | offer digest, `x402:*` scope values, nonce derivation |
| `internal/seller` | the resource: AAuth challenge, x402 middleware, approval check before settlement, receipt |
| `internal/pay` | the agent's payer: signs the EIP-3009 transfer with the approval-derived nonce |
| `internal/demo` | one purchase end to end, with the parties in-process; stub facilitator for Simulated |
| `internal/evidence`, `internal/checker`, `internal/receipt` | evidence package, offline checker, seller's receipt |
| `internal/facilitator` | our own x402 facilitator (optional) |
| `internal/ui` | the web page and its server (runs, event stream, approval) |
| `cmd/ui`, `cmd/demo`, `cmd/checker`, `cmd/bench` | entry points |
| `third_party/aauth-go` | our fork of aauth-go at `ae3796e`, with ML-DSA added; the demo builds against it (`replace` in `go.mod`) |
| `tools/crosscheck`, `tools/proxytest`, `tools/site` | JS cross-check, proxy test harness, static build of the page |
| `docs/` | `STATUS.md` (log and current deployment), `BENCHMARKS.md`, `PROXY-HEADERS.md`, `flow-diagram.html`, `samples/` (evidence packages) |

## Hosting

The page and the server can run together (`docker build -t aauth-x402-pq-demo-ui .`) on any long-running host, or split: a static page plus a server for the runs. Serverless hosts don't work, because runs stream events.

**Split setup:**
1. Build the static page with `tools/site/build.sh https://<server-origin>`.
2. Deploy `dist/site` (it includes a `vercel.json`).
3. Set `ALLOWED_ORIGINS=https://<site-origin>` on the server.

**Server settings:**
- **Live runs:** the keys go in the host's secret env vars, plus either `LIVE_PASSCODE` or `LIVE_OPEN=true` (anyone may pay). The server refuses to start in public mode with neither.
- **`LIVE_DAILY_CAP`:** paid runs per UTC day, 20 by default, or `none` for no cap. A run that ends without paying doesn't count.
- **`HISTORY_FILE`:** where the server keeps its latest live runs, which the page lists under "Latest live transactions" and replays on load. Point it at a persistent volume; without one the list starts empty after each deploy.
- **Concurrent runs:** runs on x402.org may overlap, up to 8; runs on our own facilitator go one at a time.

`docs/STATUS.md` describes the current deployment.

## Design note: purchase terms in AAuth `scope`, and what R3 would bring

**How it works today.** In base AAuth (Protocol -11, § Auth Token Structure), the auth token has no claim that names the resource token. The only field that carries the seller's terms into the person server's signed approval is `scope`, which the person server copies from the resource token unless it narrows it. So the seller writes the purchase as `x402:*` scope values, and the person server signs them. This needs no change to aauth-go.

**Why it is a stretch:**
- `scope` is meant for access permissions, not transaction terms such as an amount or a recipient.
- The `x402:*` names are made up for this demo. AAuth defines none of them.
- The person server sees raw strings. It gets no consent text from the seller (no `display`).
- Only the digest binds. The readable values (amount, asset, pay-to) are the seller's claims, so someone has to check that they match the offer behind the digest. Here the payer checks before paying and the checker checks afterwards. The person server can't, because it never sees the offer.

**What R3 ([draft-hardt-aauth-r3](https://datatracker.ietf.org/doc/draft-hardt-aauth-r3/)) adds:**
- The resource token carries `r3_uri` and `r3_s256`, which point to a content-addressed document with `operations` and a `display` section. `display.implications` covers "costs incurred", and `display.irreversible` covers actions that can't be undone.
- The person server fetches the document with a signed request, checks it against `r3_s256`, and shows its `display` to the person.
- The auth token carries `r3_uri`, `r3_s256` and `r3_granted` (or `r3_per_call`), a hash-pinned record of what was approved.

**What R3 would not change:** the nonce binding and the classical payment.

**Request signature coverage.** Our seller does not ask the agent to sign `PAYMENT-SIGNATURE`, so the AAuth request signature covers only `@method @authority @path signature-key`. That is our seller's choice, not an AAuth limit: a resource can require more components through `additional_signature_components` (AAuth protocol, Covered Components), and aauth-go supports it. The demo ties the payment to the approval through the nonce instead.

**Not checked:**
- whether R3's per-call grants or budget annotations can carry an amount and a recipient;
- aauth-go doesn't implement R3 (as of `ae3796e`).

## Status

- **Done:**
  - AAuth approval and x402 payment in one purchase, bound by the nonce;
  - the seller's receipt, the evidence package and the offline checker, with negative cases;
  - ML-DSA on every AAuth signature, measured for sizes, timings and proxies;
  - live settlement through x402.org;
  - the public page.
- **Open:** a post-quantum payer (an ERC-1271 smart account): go, defer or drop.

Details and the dated log are in `docs/STATUS.md`.
