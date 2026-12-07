# Changes to aauth-go in this fork

Vendored from aauth-go `ae3796e` (MIT, unmodified at this repo's commit `1414986`). Changes made for the aauth-x402-pq-demo, phase 2. Kept in this fork, not proposed upstream (decision 2026-12-06).

Reproduce the full diff: `git diff 1414986 -- third_party/aauth-go`.

| File | Change |
|---|---|
| `mldsa.go` (new) | ML-DSA-44/65/87 per RFC 9964: `AKP` key type, `pub` member, thumbprint over `alg, kty, pub`, pure ML-DSA with empty context, golang-jwt signing methods. |
| `mldsa_test.go` (new) | RFC 9964 test vector, JWK round trip (no private member), malformed JWKs, JWS, RFC 9421 request signatures for all three levels. |
| `alg.go` | ML-DSA in the accepted JWS and request algorithms, `jwtMethodFor`, key-type map. |
| `jwk.go` | `pub` member; AKP thumbprint; `PublicKey` for AKP. |
| `keys.go` | ML-DSA in `GenerateKey`, `AlgForPublicKey`, `NewJWK`, `signJOSE`, `verifyJOSE`. |
| `httpsig.go` | ML-DSA RFC 9421 signers and verifiers (httpsign >= v0.6.5); `NewJWSSignerV3` to `NewJWSSigner`; jwx v3 to v4 import. |
| `sigerror.go` | `Accept-Signature-Alg` lists the request algorithms. |
| `agentprovider/schemes.go` | ML-DSA in `signJOSE`; `hwk` carries `pub` for AKP keys. |
| `alg_test.go`, `sigerror_test.go` | "Unsupported algorithm" examples use SLH-DSA-SHA2-128s; advertised algorithms include ML-DSA. |
| `go.mod`, `go.sum` | Go 1.27.0 (`crypto/mldsa`); yaronf/httpsign v0.5.2 to v0.6.5; lestrrat-go/jwx v3 to v4. |

Not changed: token claims, flows, schemes other than `hwk`.
