# Do default proxies accept post-quantum header sizes?

Re-run: `GOTOOLCHAIN=go1.27.0 tools/proxytest/run.sh` (needs Docker with compose v2 and Go >= 1.22; takes about 25 s; stops its containers at the end; `KEEP=1` leaves them running). The raw output goes to `tools/proxytest/.build/`. Run on 2026-12-06 on macOS arm64 with colima (Docker 29.5.2, Linux 6.8 aarch64, page size 4096).

## Method

- Backend: `tools/proxytest/backend` is a Go `net/http` server using `http.ListenAndServe` with defaults. It reports the received header bytes and a length and SHA-256 for each header value. With `?h=Name:size` it returns response headers of those sizes. `backend.js` is the same server on Node `http.createServer` with defaults.
- Every proxy forwards to the Go backend (1 MiB limit), so any failure comes from the proxy. The backends are also tested directly. Only HTTP/1.1 cleartext was tested.
- Only reverse-proxy wiring was configured, and no size, buffer or tune option was set. nginx: `default.conf` replaced by `server { listen 80; location / { proxy_pass http://backend-go:8080; } }`, with the image's `nginx.conf` untouched. Caddy: `:80 { reverse_proxy backend-go:8080 }`. HAProxy: `mode http`, timeouts, one frontend and one backend, plus `log stdout` and `option httplog` for visibility. Envoy: a minimal static listener, router and STRICT_DNS cluster with a stdout access log. Traefik: an entrypoint `:80`, a file provider with one router and service, and `--accesslog`. The files are in `tools/proxytest/conf/`.
- The client (`tools/proxytest/client`, Go) sends each scenario with random base64url values of the given sizes. A PASS needs the expected status and every big header arriving byte-identical: matching SHA-256 at the backend for requests, matching length and alphabet at the client for responses. A binary search then finds the largest passing size.
- Images: `nginx:1.30.8` (stable), `nginx:1.31.10` (mainline), `caddy:2.11.9`, `haproxy:3.4.9`, `envoyproxy/envoy:v1.40.2`, `traefik:v3.8.0` (Go 1.27.4), `node:24.23.0-alpine`, `alpine:3.23.8` (runs the Go backend). Host Go is 1.27.0.

## Results

Scenario sizes are the header values measured by `cmd/bench` (`docs/BENCHMARKS.md`, 2026-12-06): the largest request and the largest response of one purchase in each variant. "Tokens" = issuing keys (agent provider, person server, seller) in ML-DSA, agent's per-request key Ed25519. "Everywhere" = the per-request key too: its public key sits in `cnf.jwk` of the agent token inside `Signature-Key`, and `Signature` is ML-DSA. Re-run 2026-12-06 after the measured sizes replaced the first run's estimates.

| Target | 1 Ed25519 req 2.2 KB | 2 ML-DSA-65 tokens req 6.6 KB | 3 ML-DSA-65 everywhere req 14.3 KB | 4 ML-DSA-87 everywhere req 18.9 KB | 5 ML-DSA-65 402 resp 6.0 KB | 6 ML-DSA-65 200 resp 7.0 KB | 7 ML-DSA-87 200 resp 9.3 KB | 8 ML-DSA-44 402 resp 4.8 KB |
|---|---|---|---|---|---|---|---|---|
| Go net/http, direct | PASS | PASS | PASS | PASS | PASS | PASS | PASS | PASS |
| Node 24.23 http server, direct | PASS | PASS | PASS | **431**, empty body | PASS | PASS | PASS | PASS |
| nginx 1.30.8 and 1.31.10 | PASS | PASS | **400** "Request Header Or Cookie Too Large" (`Signature-Key` 8682 B > 8 KiB line) | **400**, same | **502**; error log `upstream sent too big header while reading response header from upstream` | **502**, same | **502**, same | **502**, same |
| Caddy 2.11.9 | PASS | PASS | PASS | PASS | PASS | PASS | PASS | PASS |
| HAProxy 3.4.9 | PASS | PASS | PASS | **431** "Request Header Fields Too Large"; log `PR-- "<BADREQ>"` | PASS | PASS | PASS | PASS |
| Envoy 1.40.2 | PASS | PASS | PASS | PASS | PASS | PASS | PASS | PASS |
| Traefik 3.8.0 | PASS | PASS | PASS | PASS | PASS | PASS | PASS | PASS |
| Node 24.23 as HTTP *client* (`http.get` and `fetch`), direct to Go backend | n/a | n/a | n/a | n/a | PASS | PASS | PASS | PASS |

The first run (estimates) also had a 16.8 KB response carrying `AAuth-Requirement` and `PAYMENT-RESPONSE` together. That combination does not occur in the purchase (the two headers come on different responses), so it was dropped. For the record it failed on HAProxy (502, log `PH--`) and in the default Node 24 client (`HPE_HEADER_OVERFLOW`, `UND_ERR_HEADERS_OVERFLOW`), consistent with their 16 KiB limits below.

### Observed limit against the documented default

| Target | Documented default (official page) | Largest passing: one request header value / one response header value | Docs vs observation |
|---|---|---|---|
| nginx 1.30 / 1.31 | `large_client_header_buffers 4 8k`: "A request header field cannot exceed the size of one buffer ... 400" ([core](https://nginx.org/en/docs/http/ngx_http_core_module.html#large_client_header_buffers)). `proxy_buffer_size 4k\|8k`, "equal to one memory page" ([proxy](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_buffer_size)). | 8175 B (= 8192 minus `Signature-Key: ` and CRLF) / 3967 B | Match. The page is 4 KiB here, so the response buffer is 4k. The docs say only "considered invalid"; we observed a 502. |
| Caddy 2.11 | `max_header_size` "By default, the limit is 16KiB", answered with 431 ([options](https://caddyserver.com/docs/caddyfile/options)). Response `max_response_header` 10MiB ([reverse_proxy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)). | 20362 B / >= 1 MiB (probe cap) | **Differs**: requests of about 20 KiB pass, which looks like Go's 4096 B read slack on top of the 16 KiB. Scenario 4 (18.9 KB) passes only because of that slack, since it is over the documented 16 KiB. |
| HAProxy 3.4 | `tune.bufsize` 16384; a request header block larger than `bufsize - maxrewrite` gets 400 and a response block larger than that gets 502 ([3.4 manual](https://docs.haproxy.org/3.4/configuration.html#3.2-tune.bufsize)). `maxrewrite` is 1024 per source code ([defaults.h](https://github.com/haproxy/haproxy/blob/master/include/haproxy/defaults.h)), giving 15360 B. | 15160 B / 15144 B | Size matches. **Status differs**: requests get **431**, not the documented 400. |
| Envoy 1.40 | `max_request_headers_kb` 60 KiB, then 431 ([HCM](https://www.envoyproxy.io/docs/envoy/v1.40.0/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto)). `max_response_headers_kb` 60 KiB, "except for HTTP/1 response headers which have a default of 80 KiB", then 503 ([protocol](https://www.envoyproxy.io/docs/envoy/v1.40.0/api-v3/config/core/v3/protocol.proto)). | 61308 B / 81791 B | Sizes match. A 100 KB response header gave **502** "reset reason: protocol error", not the documented 503. That is far above our sizes. |
| Traefik 3.8 | Entrypoint `http.maxHeaderBytes` 1048576 ([entrypoints](https://doc.traefik.io/traefik/v3.8/reference/install-configuration/entrypoints/)). No response-header limit is documented. | >= 1 MiB (limited by the backend) / >= 1 MiB | Request matches. Response: 2 MB passed and 11 MB gave 500, consistent with Go's 10 MiB Transport default (inference). |
| Go net/http | `DefaultMaxHeaderBytes = 1 << 20` ([pkg.go.dev](https://pkg.go.dev/net/http#pkg-constants)) | 1052540 B / n/a | Match (1 MiB plus the slack). With many 1 KB headers, the total stopped at about 500 headers, consistent with `DefaultMaxHeaderValueCount = 500`. That does not matter for 4 headers. |
| Node 24 | `http.maxHeaderSize` "Defaults to 16 KiB", for requests and parsed responses ([http](https://nodejs.org/docs/latest-v24.x/api/http.html#httpmaxheadersize)) | 16288 B / server sends >= 1 MiB; as a client, measured responses up to 9.3 KB pass, a 16.8 KB one failed (first run) | Match. |

## Findings

- **Default nginx carries only the Ed25519 purchase.** Every ML-DSA level breaks the response side, even ML-DSA-44 tokens (402 response 4.8 KB): the default `proxy_buffer_size` is one memory page (4 KiB here), the largest single response header value that passes is 3967 B, and the client sees a plain 502 with the cause only in nginx's error log. With the per-request key in ML-DSA too, the request side breaks as well: the agent token in `Signature-Key` (8682 B at ML-DSA-65) exceeds the 8 KiB limit per header line (largest passing 8175 B).
- **"ML-DSA-65 tokens" (the phase-2 default with an Ed25519 per-request key) passes every other target** on both sides.
- **"ML-DSA-65 everywhere" (14.3 KB request) passes every target except nginx,** but with thin margins: HAProxy accepts about 15.1 KB of request headers in total, the Node server 16 KiB, Caddy 16 KiB documented (about 20 KiB observed).
- **"ML-DSA-87 everywhere" (18.9 KB request) fails on nginx (400), HAProxy (431) and the Node http server (431).** It passes Caddy only through Go's undocumented 4 KiB read slack.
- **All measured responses (largest 9.3 KB, ML-DSA-87) pass every target except nginx,** including a default Node 24 client.
- **Envoy and Traefik passed everything with large headroom**: Envoy 60 KiB for requests and 80 KiB for HTTP/1 responses, Traefik about 1 MiB.
- **Raising nginx `proxy_buffer_size` fixes the response side:** tested below in [nginx response-buffer fix](#nginx-response-buffer-fix). Mitigations not tested here: raising `large_client_header_buffers` for requests; a discovery scheme (`jwks_uri`) instead of inline keys, which draft-hardt-httpbis-signature-key ("Post-Quantum Key and Signature Sizes") recommends for large keys, but AAuth agents present the jwt scheme, so the agent token, its `cnf.jwk` and the ML-DSA signature stay in headers; the draft's `cached` scheme (strawman) would avoid resending the token.
- **Where docs and observation differ:** HAProxy answers request overflow with 431 (docs: 400). Envoy answers response overflow with 502 (docs: 503). Caddy accepts about 4 KiB above its documented 16 KiB.

## nginx response-buffer fix

Re-run: `GOTOOLCHAIN=go1.27.0 tools/proxytest/run-nginx-buffers.sh` (same requirements as `run.sh`; stops its containers at the end). Run on 2026-12-09 on the same setup as above (colima, Docker 29.5.2, Linux aarch64, page size 4096), nginx 1.30.8 and 1.31.10. Configs: `tools/proxytest/conf/nginx-buffers/`. Each changes only `proxy_buffer_size` and, where noted, `proxy_busy_buffers_size`; `nginx.conf` stays the image default. Backend, client and scenarios are the ones above.

**Does nginx start?** (`nginx -t`, both versions):

| Config | Result |
|---|---|
| default | starts |
| `proxy_buffer_size 8k` | starts |
| `proxy_buffer_size 8k; proxy_busy_buffers_size 16k` | starts |
| `proxy_buffer_size 16k` | **refuses to start**: `"proxy_busy_buffers_size" must be less than the size of all "proxy_buffers" minus one buffer` |
| `proxy_buffer_size 16k; proxy_busy_buffers_size 24k` | starts |

`proxy_busy_buffers_size` defaults to twice the larger of `proxy_buffer_size` and one `proxy_buffers` buffer. With the default `proxy_buffers 8 4k` (32 KiB in total), `16k` raises it to 32 KiB, which exceeds the 28 KiB allowed, so nginx exits. Setting `proxy_busy_buffers_size` explicitly avoids this.

**Response scenarios** (requests are unchanged by these settings):

| Config | 8. ML-DSA-44 402 (4.8 KB) | 5. ML-DSA-65 402 (6.0 KB) | 6. ML-DSA-65 200 (7.0 KB) | 7. ML-DSA-87 200 (9.3 KB) |
|---|---|---|---|---|
| default | 502 | 502 | 502 | 502 |
| `proxy_buffer_size 8k` | PASS | PASS | PASS | 502 |
| `8k` + `proxy_busy_buffers_size 16k` | PASS | PASS | PASS | 502 |
| `16k` + `proxy_busy_buffers_size 24k` | PASS | PASS | PASS | PASS |

**Largest response that passes:**

| Config | One header value | All headers (1 KB each) |
|---|---|---|
| default | 3967 B | 3033 B |
| `proxy_buffer_size 8k` | 8063 B | 7077 B |
| `16k` + `proxy_busy_buffers_size 24k` | 16255 B | 16182 B |

Both nginx versions gave identical results.

- **`proxy_buffer_size 8k` is enough for ML-DSA-44 and ML-DSA-65 responses.** That includes the AAuth resource token in `AAuth-Requirement` (5,324 B at ML-DSA-65, `docs/BENCHMARKS.md`).
- **ML-DSA-87 responses need `16k`, and `16k` needs `proxy_busy_buffers_size` set too.** Setting `proxy_buffer_size 16k` alone, the obvious change, stops nginx from starting.
- **Not tested:** hosts with 8 KiB pages, where the default may already be 8k; `proxy_buffers` changes; HTTP/2 to the upstream (`grpc_pass`); response signatures as such. The probes use generic header values, so a signed response of the same size should behave the same.

## Not tested

- **HTTP/2 and HTTP/3** (HPACK/QPACK, `SETTINGS_MAX_HEADER_LIST_SIZE`), TLS termination, and keep-alive reuse after errors.
- **Other software:** Apache httpd, IIS, Kubernetes ingress-nginx (which has its own defaults), API gateways (Kong, Tyk), service meshes, and non-default builds or distro packages.
- **Other client libraries:** browsers, curl, Python, Rust and Go clients. Only Node 24 `http.get` and `fetch` were tested as clients.
- **Other platforms:** on hosts with 8 KiB or larger pages, nginx's response buffer may be 8k. Not tested.
- **CDNs and cloud load balancers** cannot be run locally, so none were tested. Their documented limits, from official pages:
  - Cloudflare: request headers 128 KB in total, response headers 128 KB in total ([connection limits](https://developers.cloudflare.com/fundamentals/reference/connection-limits/)).
  - AWS ALB: single header 16 K, entire request header 64 K, entire response header 32 K ([ALB quotas](https://docs.aws.amazon.com/elasticloadbalancing/latest/application/load-balancer-limits.html)).
  - AWS CloudFront: 32,768 bytes for a request or origin response, including headers ([CloudFront quotas](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/cloudfront-limits.html)).
  - Google Cloud external Application Load Balancer: request URL plus headers <= 60 KiB, backend response headers about 128 KB ([quotas](https://cloud.google.com/load-balancing/docs/quotas)).
  - Azure Application Gateway: 32 KB of headers; on HTTP/2, 8 KB per field and 16 KB in total. Azure Front Door Std/Premium: 64 KB in total ([Azure limits](https://learn.microsoft.com/en-us/azure/azure-resource-manager/management/azure-subscription-service-limits)).
  - Fastly: the official pages conflict, giving 128KB on [network services limits](https://docs.fastly.com/products/network-services-resource-limits) and 69KB on [VCL limits](https://www.fastly.com/documentation/reference/vcl/constraints-and-limitations/).
  - Akamai: not checked, because no official limits page was found.
- **On the CDN numbers:** CloudFront (32 KB) and the ALB 16 K single-header limit stay above every scenario here, but none of these were exercised.
