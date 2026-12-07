// Node backend for the proxy header-size test: http.createServer with DEFAULT
// options (maxHeaderSize = http.maxHeaderSize). Same API as backend/main.go.
const http = require('node:http');
const crypto = require('node:crypto');
const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
function gen(n) { // content differs from the Go backend; client checks length + alphabet only
  let s = '', x = n >>> 0 || 1;
  for (let i = 0; i < n; i++) { x = (x * 1103515245 + 12345) >>> 0; s += alphabet[(x >>> 16) & 63]; }
  return s;
}
const server = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://x');
  const spec = u.searchParams.get('h');
  if (spec) for (const kv of spec.split(',')) { const [name, size] = kv.split(':'); res.setHeader(name, gen(+size)); }
  const n = u.searchParams.get('n'), sz = +u.searchParams.get('sz');
  if (n) for (let i = 0; i < +n; i++) res.setHeader('X-Pad-' + i, gen(sz));
  let total = 0; const hs = {};
  for (let i = 0; i < req.rawHeaders.length; i += 2) total += req.rawHeaders[i].length + 2 + req.rawHeaders[i + 1].length + 2;
  for (const [k, v] of Object.entries(req.headers)) {
    const val = Array.isArray(v) ? v.join(',') : v;
    hs[k] = { len: val.length, sha256: crypto.createHash('sha256').update(val).digest('hex').slice(0, 16) };
  }
  res.setHeader('Content-Type', 'application/json');
  res.writeHead(+(u.searchParams.get('status') || 200));
  res.end(JSON.stringify({ server: 'node ' + process.version, max_header_size: http.maxHeaderSize, total_header_bytes: total, headers: hs }));
});
server.listen(8080, () => console.log('node backend listening on :8080, http.maxHeaderSize=' + http.maxHeaderSize));
