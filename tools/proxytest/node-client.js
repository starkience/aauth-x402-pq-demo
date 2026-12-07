// Node 24 as the HTTP CLIENT (e.g. a TypeScript x402/AAuth client) receiving the
// big response headers straight from backend-go. Default options only.
const http = require('node:http');
const base = process.argv[2] || 'http://backend-go:8080';
const cases = [ // sizes as in client/main.go (measured by cmd/bench)
  ['5. ML-DSA-65 402', 'h=AAuth-Requirement:5305,PAYMENT-REQUIRED:520&status=402', 402],
  ['6. ML-DSA-65 200', 'h=PAYMENT-RESPONSE:6832&status=200', 200],
  ['7. ML-DSA-87 200', 'h=PAYMENT-RESPONSE:9176&status=200', 200],
  ['8. ML-DSA-44 402', 'h=AAuth-Requirement:4120,PAYMENT-REQUIRED:520&status=402', 402],
];
const viaGet = (url) => new Promise((ok) => {
  http.get(url, (r) => { r.resume(); ok(r.statusCode); }).on('error', (e) => ok(`${e.code || ''} ${e.message}`.trim()));
});
const viaFetch = (url) => fetch(url).then((r) => r.status, (e) => `${e.cause?.code || ''} ${e.cause?.message || e.message}`.trim());
(async () => {
  for (const [name, q, want] of cases) {
    const u = `${base}/?${q}`;
    const a = await viaGet(u), b = await viaFetch(u);
    const fmt = (x) => (x === want ? 'PASS' : `FAIL: ${x}`);
    console.log(`${name}: http.get ${fmt(a)} | fetch ${fmt(b)}`);
  }
})();
