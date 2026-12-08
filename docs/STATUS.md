# Status

## Current (2026-12-07)

- Page: https://aauth-x402-pq-demo.vercel.app (static copy, Vercel). API: the demo server on Railway (details under "Online" below).
- Live is open to anyone (`LIVE_OPEN=true`, no passcode) with no daily cap (`LIVE_DAILY_CAP=none`): owner's decision. Each run pays 0.001 test USDC on Base Sepolia.
- The public page offers Live: x402.org only (no facilitator key on Railway), no Mode choice and no Simulated. x402.org runs may overlap, up to 8 runs at a time (a ninth gets 409). Runs on our own facilitator (local only) go one at a time; the server answers 409 while one is in progress.
- Signatures: ML-DSA-65 everywhere by default; the payment stays secp256k1. The demo is educational.
- Go 1.27.0 (`go.mod`). aauth-go ML-DSA patches stay in our fork (`third_party/aauth-go`), not upstreamed.
- 2026-12-08: page redesigned as a sequence diagram with five scenarios (you approve, spending rule approves, over spending limit, you decline, payment doesn't match approval), step timings, a run summary (time, requests, what AAuth adds on the wire), "Latest live transactions" with replay, x402 glossary terms, hover popups on the signature options and on "checker". The live-run log is kept in memory on Railway (`HISTORY_FILE` unset): it empties on each deploy. A volume would need the container to run as root (distroless nonroot cannot write a Railway volume).
- Next: phase 3 (below).

The dated sections below are a record. Where they differ from this section or from the code, this section and the code are current.

## Environment checks (2026-12-06)

- RPC: `eth_chainId` = `0x14a34` (84532, Base Sepolia).
- Payer `0x83FE…bfCe`: 0.0009 ETH, 1.000000 USDC.
- USDC `0x036C…CF7e`: name `USDC`, symbol `USDC`, EIP-712 version `2`, 6 decimals; proxy implementation `0xd74cc5d436923b8ba2c179b4bca2841d8a52c5b5`. Whether this implementation is FiatToken v2.2 (ERC-1271 `bytes signature` overload) is not checked; only matters for the post-quantum payer.
- Local Go install: 1.26.1. `go.mod` requires Go 1.27.0 (for `crypto/mldsa`); the go command fetches it with `GOTOOLCHAIN=auto`.

## Next

Phase 3: decision gate on a post-quantum payer (the EIP-3009 payment is the only classical signature left). aauth-go changes stay in our fork for now, not upstreamed (Victor, 2026-12-06; `third_party/aauth-go/PATCHES.md`). Open for Victor: receipt format (FractalAI #3758 not read).

## Demo UI (2026-12-06)

`go run ./cmd/ui`: one-screen page (stdlib server, SSE, plain HTML/CSS/JS embedded in the binary, no external assets). Live run through the page, ML-DSA-65 everywhere: tx [`0x12ec23fdf4ff7bec51b0886bf0e7bb54b990c6c41c93be2b66973a17e7392365`](https://sepolia.basescan.org/tx/0x12ec23fdf4ff7bec51b0886bf0e7bb54b990c6c41c93be2b66973a17e7392365), checker `verified` (8 checks). Browser check at 1440×900 (no scroll), 768 and 375 px; approve and decline paths. Dockerfile serves Simulated mode on `$PORT`. At this date Live online needed `LIVE_PASSCODE` and nothing was deployed; superseded, see Current and Online.

## Online (2026-12-06)

- Page (static, Vercel): https://aauth-x402-pq-demo.vercel.app, built with `tools/site/build.sh https://aauth-x402-pq-demo-production.up.railway.app`, deployed from `dist/site`.
- Demo server (Railway project `aauth-x402-pq-demo`): https://aauth-x402-pq-demo-production.up.railway.app, `ALLOWED_ORIGINS=https://aauth-x402-pq-demo.vercel.app`. Live on since 2026-12-07, x402.org facilitator only (no facilitator key on Railway). Open to anyone since 2026-12-07 (`LIVE_OPEN=true`, no passcode): the page defaults to Live, no daily cap since 2026-12-07 (`LIVE_DAILY_CAP=none`); the page shows Live through x402.org only, no Mode choice; x402.org runs may overlap (up to 8 runs at a time); runs on our own facilitator stay one at a time (not offered online). Railway holds `RPC_URL=https://sepolia.base.org` (public RPC, no Alchemy key), `PAYER_PRIVATE_KEY` (the demo payer from `.env`), `SELLER_PAY_TO`, `LIVE_OPEN`, `LIVE_DAILY_CAP=none`. First online Live run (from the Vercel page, all ML-DSA-65): tx [0x4c41cc21…](https://sepolia.basescan.org/tx/0x4c41cc212a0dc4dfe8330ca8e0bb082a343ec7b58735eb420377b459e2dc741f), block 68552021, sent by x402.org's signer `0xd407…bf1bf`, 0.001 USDC from payer `0x417e…5221` to `0x49eb…F5f2`, checker verified.
- Browser check on the live site (made while the public page still offered Simulated): Simulated purchase, ML-DSA-65 everywhere, checker `verified`; 1440x900, 1280x720, 390x844; no console errors.

## Hosted facilitator run (2026-12-06)

`go run ./cmd/demo -facilitator hosted` settles through the public `https://x402.org/facilitator`, unchanged, instead of our own. Live run, ML-DSA-65 everywhere: tx [`0x18d598f5b0016c3112ef6cc1c1b07de9bf2abb476dff77332518ec2ff40c109f`](https://sepolia.basescan.org/tx/0x18d598f5b0016c3112ef6cc1c1b07de9bf2abb476dff77332518ec2ff40c109f), block 68321795, submitted by the hosted facilitator's signer `0xd407…f1bf` (not our key). Checker `verified` offline and with `-rpc env`. Sample: `docs/samples/hosted-facilitator-evidence-allpq-mldsa65.json`.

What this shows: the approval-derived EIP-3009 nonce passes `/verify` and `/settle` at a facilitator we do not run, so the binding needs no change to x402 infrastructure. Only the facilitator role is independent; the other parties still run in one process.

The UI offers it too: Mode "Live: x402.org" next to "Live: ours". Live run through the UI server: tx [`0xb31c86c543bf0df16e34e5720105861e354ceeb76cbb33693b55458331d0cce7`](https://sepolia.basescan.org/tx/0xb31c86c543bf0df16e34e5720105861e354ceeb76cbb33693b55458331d0cce7), sent by `0xd407…f1bf`, checker `verified`. Without `FACILITATOR_PRIVATE_KEY`, Live offers x402.org only.

## Facilitator (2026-12-06)

Hosted `https://x402.org/facilitator` `/supported` lists x402 v2 `exact` on `eip155:84532` (signer `0xd407e409E34E0b9afb99EcCeb609bDbcD5e7f1bf`), no API key; it also lists Algorand testnet `exact`. Coinbase CDP facilitator answers 401 without credentials. Decision (Victor, 2026-12-06): self-hosted facilitator (x402 Go SDK) from phase 0. Its key pays gas on Base Sepolia. The hosted x402.org facilitator stays as a fallback and as a later check that the approval-derived nonce works with unmodified infrastructure.

## Keys (2026-12-06)

Two fresh standalone secp256k1 keys generated locally with `cast wallet new` (no link to any personal wallet seed), stored only in the git-ignored `.env`:
- payer `0x417e81790532FE35d8285aAd529616061A545221` (needs test USDC, a little ETH optional)
- facilitator `0x63dF57a3c9Fba63253F6468D71155ACd0e3D51EB` (needs Base Sepolia ETH for gas)

Funding comes from a separate testnet account. Earlier note on `0x83FE…bfCe` refers to that funding account.

## Phase 0 spike result (2026-12-06): GO

Run: `cmd/spike` at commit `492ed4e` (since replaced by `cmd/demo`) (reads `.env`; all servers in-process on localhost; payment real on Base Sepolia).
Stack: aauth-go `ae3796e` (unmodified), x402 Go SDK v2.33.0, go-ethereum v1.17.2, Go 1.26.10.

**Result.** Agent bought `GET /item` for 0.001 USDC with a person-approved AAuth auth token and an x402 payment on the same retry.
- Tx `0x768ba408c37441b35761f60fa6367b4d6d476082acddd076a0ed12c37f8af392`, block 68167253, status 1, submitted by our facilitator `0x63dF…51EB`, gas 102,820 at 0.006 gwei.
- The tx emits `AuthorizationUsed(payer, nonce)` with nonce `0x6552…a0cc` = `SHA-256("x402-aauth-approval-v1" ‖ 0 ‖ SHA-256(auth token) ‖ 0 ‖ offer_s256)`; recomputed from the auth token and offer: match.
- Balances after: payer 0.999 USDC, payTo 0.001 USDC.
- Negative run (`SPIKE_TAMPER_NONCE=1`): seller answers 403 "payment nonce not bound to approval", x402 does not settle, no tx.

**Answers to the spike questions.**
1. One `402` carries both: `PAYMENT-REQUIRED` (x402) and `AAuth-Requirement: requirement=auth-token; resource-token=…`. aauth-go's transport does: get auth token from the person server → call `PaymentHandler` → retry. That order is what binding needs.
2. Seam: a `RoundTripper` under `aauth.Transport.Base` works without changing aauth-go. It remembers the 402's `PAYMENT-REQUIRED` and, on the retry that presents the auth token, adds `PAYMENT-SIGNATURE` with the bound nonce. aauth-go's `PaymentHandler` is a no-op here (it cannot add headers or see the auth token).
3. Nonce: the x402 Go SDK hard-codes a random nonce; a ~70-line copy of its exact-EVM client with the nonce from context works, and the self-hosted facilitator and USDC accept it unchanged.
4. AAuth's request signature covers `@method @authority @path signature-key` (aauth-go `coveredComponents`), not `PAYMENT-SIGNATURE`. The payment is tied to the approval through the nonce, not through the HTTP signature. (Corrected 2026-12-07: this is aauth-go's default set, not an AAuth limit; a resource can require `PAYMENT-SIGNATURE` through `additional_signature_components`, which aauth-go supports. Our seller does not.)

**Finding to carry forward.** In base AAuth (Protocol -11, § Auth Token Structure) the auth token has no claim naming the resource token; what reaches the person server's signed approval from the resource token is `scope` (and `account`, `mission_s256`). R3 adds `r3_s256` to do this. Without R3, the spike puts the purchase in `scope` (`x402:offer:<digest> x402:amount:… x402:asset:… x402:payto:…`); aauth-go's person server copies it into the auth token unchanged, so the approval names the offer. Scope values are demo-only names, and using scope for purchase terms stretches its meaning; note for the R3 decision.

**Header sizes (classical, measured on this run, approx. bytes).**
| Exchange | Request headers | Response headers | Largest |
|---|---|---|---|
| 401 person-token challenge | 828 | 101 | Signature-Key (agent token) 629 |
| 402 offer + resource token | 862 | 1,651 | AAuth-Requirement 995, PAYMENT-REQUIRED 538 |
| 200 paid | 2,227 | 370 | PAYMENT-SIGNATURE 1,055, Signature-Key (auth token) 971 |
Not yet measured with ML-DSA-65 or through a proxy.

**Other facts found.**
- aauth-go's default discovery client refuses non-https; localhost runs need an explicit `HTTPClient`.
- `lestrrat-go/jwx` v3.3.0 has no `AKP` key type (only registration hooks), and aauth-go parses JWKs in its own code (`alg.go` rejects `AKP`): ML-DSA support goes into aauth-go's JWK/alg code, not jwx.

**Not done in the spike.** Evidence package and offline checker; signed receipt; ML-DSA; proxy header limits; hosted facilitator.

## Phase 1 result (2026-12-06): done

Run: `go run ./cmd/demo` (console approval; `-approve auto -max 1000` for a policy), then `go run ./cmd/checker -rpc env runs/<time>/evidence.json`.

**Live run on Base Sepolia.**
- The person was asked on the console and answered `y` (piped).
- Tx `0xf1ab18f1bb8da31f0bf4c320f5e8efa78bcfdd6e60b8e4a6ef79836b0ccbbd57`, block 68242718.
- The checker says `verified` offline, and again with `-rpc env`, where the receipt it re-fetched matches the packaged one.
- Sample package: `docs/samples/phase1-evidence.json`. It holds no keys; its tokens have expired; addresses are testnet.

**What was built.**
- **Person approval (`internal/demo`).** The person server's `Decider` parses the purchase from the auth-token request's `scope` and asks an `Approver` (console prompt or amount policy). A decline returns `Deny`, so no auth token is issued and nothing is paid.
- **Payer refuses mismatches.** The payer refuses to pay unless the approved scope names this offer's digest and its readable amount, asset and payTo equal the offer. The seller checks the same before settlement.
- **Receipt.** The receipt uses x402's own `offer-receipt` extension, in JWS form, with `transaction` included. It is signed by the seller's AAuth key and placed at `PAYMENT-RESPONSE.extensions["offer-receipt"].info.receipt`. The spec wants `kid` to be a DID URL; here `kid` is the AAuth JWK kid, resolved through the seller's AAuth metadata (§4.5.1 leaves signer authorization open). FractalAI's format (#3758) was not read; JWS was chosen because an ML-DSA `alg` drops in for phase 2.
- **Evidence package (`internal/evidence`).** It holds:
  - the offer and the 402;
  - the agent, resource and auth tokens;
  - the paid request as sent (headers included);
  - the payment payload and the settlement response with its receipt;
  - the nonce construction;
  - the chain receipt, with logs and block time;
  - JWKS snapshots for the seller, the person server and the agent provider.
- **Checker (`internal/checker`, `cmd/checker`).** It runs 8 checks, each `verified` / `contradicted` / `indeterminate`.
  - Agent token, resource token and auth token signatures (aauth-go verifiers over the snapshots).
  - The paid request's RFC 9421 signature by the approval's `cnf` key, which is also the agent token's key.
  - Offer digest and the scope terms in both the resource token and the approval.
  - The EIP-3009 authorization: to, value, the bound nonce, and the signer recovered via EIP-712.
  - On chain: status, `AuthorizationUsed(from, nonce)` and `Transfer(from, payTo, amount)` from the asset.
  - The seller's receipt: tx, payer, network and resource.
  - Optional `-rpc`, which re-fetches the receipt.
  - It also prints what each signature rests on (all classical today) and the scope/R3 note.
- **Clock.** Times are judged as of the paid request, so the package still checks after the tokens expire.

**Tests (`go test ./...`, offline, stub facilitator).**
- Happy path verified.
- Person declines: nothing settles.
- Policy approver sees the right terms.
- Unbound nonce: 403 before settlement.
- Checker gives `contradicted`, each at the intended check, for:
  - amount changed after approval;
  - payTo swapped;
  - asset swapped;
  - network swapped;
  - nonce not from the approval;
  - payment value differs from the offer;
  - transfer sent elsewhere on chain;
  - receipt naming another tx;
  - approval forged under the same kid;
  - resource token forged.
- Checker gives `indeterminate` for:
  - missing person-server keys;
  - no chain receipt;
  - RPC unreachable.

**Not done in phase 1.**
- **Unknown algorithm gives `indeterminate`.** Moves to phase 2, where ML-DSA arrives.
- **Hosted x402.org facilitator.** Not tried in phase 1; done later (see Hosted facilitator run).
- **"Approval reused for a second offer".** Covered by the digest checks (the approval names one offer) rather than by a separate two-purchase test.

**Sizes.** Same as phase 0, except `PAYMENT-RESPONSE`, which grows from 254 to 1,078 bytes with the receipt.

## Phase 2 result (2026-12-06): done

Run: `go run ./cmd/demo` (defaults: `-alg ML-DSA-65 -request-alg ML-DSA-65`), then `go run ./cmd/checker -rpc env runs/<time>/evidence.json`; cross-check with `node tools/crosscheck/verify.mjs <evidence.json>`.

**What is post-quantum now.** Every AAuth signature: agent token (agent provider), resource token (seller), auth token = approval (person server), the agent's RFC 9421 request signatures (key in `cnf.jwk`), and the seller's receipt. All ML-DSA-65 (RFC 9964: `kty` `AKP`, pure ML-DSA, empty context). The x402 payment stays secp256k1 (EIP-3009); that is phase 3.

**Live runs on Base Sepolia.** Both `verified` offline and with `-rpc env`; @noble/post-quantum 0.7.1 verifies every ML-DSA signature in the packages.
| Variant | Tx | Block | Sample |
|---|---|---|---|
| ML-DSA-65 tokens, Ed25519 per-request | `0xef689bdffd496f49cd357873a2bd7d83bfaca137cb3550aed4ddf2bfcaa9a721` | 68250172 | `docs/samples/phase2-evidence-mldsa65.json` |
| ML-DSA-65 everywhere | `0xb72c141db5ddf1024e0742d0f5e9ac15f7b882172ba2dc0ced19d6a0cebc995e` | 68252235 | `docs/samples/phase2-evidence-allpq-mldsa65.json` |

**What was built.**
- **aauth-go fork (`third_party/aauth-go`, from `ae3796e`).** ML-DSA-44/65/87 for JWS and RFC 9421, AKP JWKs and thumbprints, `hwk` with `pub`, httpsign v0.5.2 to v0.6.5 (jwx v3 to v4). List in `third_party/aauth-go/PATCHES.md`. aauth-go's own suite passes. RFC 9964 test vector matches.
- **Cross-check (`tools/crosscheck`).** Go signs, noble verifies (tokens, receipt, request signature with the signature base rebuilt from recorded headers), and noble signs, Go verifies; tampered copies fail.
- **Checker.** An algorithm it does not implement gives `indeterminate`, not `contradicted`. It prints the class of each signature (post-quantum / classical).
- **Tests.** Purchase verifies with Ed25519, ML-DSA-65 tokens and ML-DSA-65 everywhere; negative cases run for Ed25519 and ML-DSA-65.

**Measured (`docs/BENCHMARKS.md`, M2 Max, Go 1.27.0).**
- Requests: 2.2 KB (Ed25519), 6.6 KB (ML-DSA-65 tokens), 14.3 KB (ML-DSA-65 everywhere), 18.9 KB (ML-DSA-87 everywhere). Responses up to 7.0 KB (ML-DSA-65), 9.3 KB (ML-DSA-87).
- Purchase p50 in-process: 3.7 ms (Ed25519), 7.8 ms (ML-DSA-65 tokens), 10.9 ms (ML-DSA-65 everywhere). Settlement on chain about 1.4 s.
- Evidence package: 9.7 KB, 39 KB, 54 KB.

**Proxies (`docs/PROXY-HEADERS.md`, default settings, HTTP/1.1).** Default nginx (1.30, 1.31) carries only the Ed25519 purchase: any ML-DSA 402/200 response gets 502 (4 KiB `proxy_buffer_size`), and ML-DSA per-request keys push `Signature-Key` (8.7 KB) over its 8 KiB line limit (400). Caddy, Envoy, Traefik pass everything measured. HAProxy and the Node 24 server pass up to ML-DSA-65 everywhere and refuse ML-DSA-87 everywhere (431). Not tested: HTTP/2-3, TLS, CDNs (documented limits listed), tuned nginx.

**Not done in phase 2.**
- Tuned proxy configs and HTTP/2.
- Hosted x402.org facilitator (done later; see Hosted facilitator run).
- Upstreaming the aauth-go changes (Victor's decision; nothing posted).

