# Does HTTP/2 header compression avoid resending an AAuth agent token?

Measures how many bytes an agent's repeated `Signature-Key` header costs on an HTTP/2 connection, with a classical (Ed25519) and a post-quantum (ML-DSA-65) agent token. It answers the Editor's Note on Cached Assertion in [OpenID Signature Keys](https://github.com/openid/signature-keys/blob/main/openid-signature-keys-1_0.md), which asks whether HPACK or QPACK could replace assertion caching.

Result: at default settings (a 4,096-byte HPACK dynamic table), HTTP/2 compresses a repeated Ed25519 agent token to a 1-byte reference, but resends an ML-DSA-65 agent token in full on every request. The token is larger than the table, so it is never indexed (RFC 7541 §4.4).

## Node.js wire measurement

`node/measure.mjs` builds real AAuth request headers with `@hellocoop/httpsig` 2.8.0 (`jwt` scheme, RS256 agent key as in openid/aauth-protocol PR #23), sends three requests one second apart over Node.js `http2` (nghttp2), and counts the HEADERS frame bytes with a TCP proxy. Each request carries a fresh `Signature`.

```
cd node && npm install && node measure.mjs
```

Run on 2026-12-09, darwin/arm64:

```
node v24.13.0, nghttp2 1.67.1, @hellocoop/httpsig 2.8.0
Ed25519    Signature-Key  1046 B | server table  4096, client table  4096 | HEADERS bytes req1 1248, req2 361, req3 361
ML-DSA-65  Signature-Key  5374 B | server table  4096, client table  4096 | HEADERS bytes req1 4698, req2 4662, req3 4665
Ed25519    Signature-Key  1046 B | server table 65536, client table  4096 | HEADERS bytes req1 1247, req2 358, req3 359
ML-DSA-65  Signature-Key  5374 B | server table 65536, client table  4096 | HEADERS bytes req1 4694, req2 4663, req3 4658
Ed25519    Signature-Key  1046 B | server table 65536, client table 65536 | HEADERS bytes req1 1249, req2 360, req3 358
ML-DSA-65  Signature-Key  5374 B | server table 65536, client table 65536 | HEADERS bytes req1 4695, req2 360, req3 362
```

"server table" is the HPACK table size the server advertises (`SETTINGS_HEADER_TABLE_SIZE`). "client table" is the client encoder's own cap (Node's `maxDeflateDynamicTableSize`, default 4 KiB). Both must be raised before an ML-DSA-65 token is indexed. Signatures and token IDs are fresh in each run, so sizes vary by a few bytes.

## Go encoder cross-check

`go/main.go` encodes the same header set with `golang.org/x/net/http2/hpack` at several table sizes, and adds the `cached` scheme for comparison. Token parts are random bytes, base64url-encoded.

```
cd go && go run .
```

Run on 2026-12-09, Go 1.27.0, darwin/arm64, `golang.org/x/net` v0.64.0:

```
Ed25519: Signature-Key value 983 bytes, HPACK entry size (name+value+32) 1028 bytes
  table   4096 B: whole block req1  1166, req2     7, req3     7 B; Signature-Key alone req1   796, req2     1 B
  table   8192 B: whole block req1  1166, req2     7, req3     7 B; Signature-Key alone req1   796, req2     1 B
  table  16384 B: whole block req1  1166, req2     7, req3     7 B; Signature-Key alone req1   796, req2     1 B
  table  65536 B: whole block req1  1167, req2     7, req3     7 B; Signature-Key alone req1   796, req2     1 B
ML-DSA-65: Signature-Key value 5309 bytes, HPACK entry size (name+value+32) 5354 bytes
  table   4096 B: whole block req1  4630, req2  4266, req3  4266 B; Signature-Key alone req1  4260, req2  4260 B
  table   8192 B: whole block req1  4630, req2     7, req3     7 B; Signature-Key alone req1  4260, req2     1 B
  table  16384 B: whole block req1  4630, req2     7, req3     7 B; Signature-Key alone req1  4260, req2     1 B
  table  65536 B: whole block req1  4631, req2     7, req3     7 B; Signature-Key alone req1  4260, req2     1 B
cached: Signature-Key value 31 bytes, HPACK entry size (name+value+32) 76 bytes
  table   4096 B: whole block req1   406, req2     7, req3     7 B; Signature-Key alone req1    36, req2     1 B
  table   8192 B: whole block req1   406, req2     7, req3     7 B; Signature-Key alone req1    36, req2     1 B
  table  16384 B: whole block req1   406, req2     7, req3     7 B; Signature-Key alone req1    36, req2     1 B
  table  65536 B: whole block req1   407, req2     7, req3     7 B; Signature-Key alone req1    36, req2     1 B
```
