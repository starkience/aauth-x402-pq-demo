// Wire measurement: AAuth request headers built by @hellocoop/httpsig 2.8.0,
// sent over Node.js http2 (nghttp2), HEADERS frame bytes counted by a TCP proxy.
import http2 from 'node:http2';
import net from 'node:net';
import crypto from 'node:crypto';
import { fetch as sigFetch } from '@hellocoop/httpsig';

const b64u = (b) => Buffer.from(b).toString('base64url');

function agentToken(apAlg, agentPubJwk) {
  const now = Math.floor(Date.now() / 1000);
  const header = { alg: apAlg, typ: 'aa-agent+jwt', kid: 'ap-key-2026-12' };
  const payload = {
    iss: 'https://agent-provider.example', dwk: 'aauth-agent.json',
    sub: 'aauth:7f3c9a2e-41b8-4d6a-9c1e-5b2f8d0a6e13@agent-provider.example',
    jti: crypto.randomUUID(), iat: now, exp: now + 3600,
    ps: 'https://ps.example', cnf: { jwk: agentPubJwk },
  };
  const input = `${b64u(JSON.stringify(header))}.${b64u(JSON.stringify(payload))}`;
  const key = crypto.generateKeyPairSync(apAlg === 'EdDSA' || apAlg === 'Ed25519' ? 'ed25519' : 'ml-dsa-65').privateKey;
  return `${input}.${b64u(crypto.sign(null, Buffer.from(input), key))}`;
}

// Agent key: RS256, 2048-bit, as openid/aauth-protocol PR #23 proposes.
const { privateKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
const agentPriv = { ...privateKey.export({ format: 'jwk' }), alg: 'RS256' };
const { d, p, q, dp, dq, qi, ...agentPub } = agentPriv;

async function signedHeaders(jwt, url) {
  const r = await sigFetch(url, { dryRun: true, signingKey: agentPriv, signatureKey: { type: 'jwt', jwt } });
  const h = {};
  for (const [k, v] of r.headers.entries()) h[k] = v;
  return h;
}

function parseFrames(state, chunk, onHeaders) {
  state.buf = Buffer.concat([state.buf, chunk]);
  if (!state.prefaceDone) {
    if (state.buf.length < 24) return;
    state.buf = state.buf.subarray(24); state.prefaceDone = true;
  }
  while (state.buf.length >= 9) {
    const len = state.buf.readUIntBE(0, 3), type = state.buf[3];
    if (state.buf.length < 9 + len) return;
    if (type === 0x1 || type === 0x9) onHeaders(len, type);
    state.buf = state.buf.subarray(9 + len);
  }
}

async function run(label, jwt, serverTable, clientTable) {
  const server = http2.createServer({ settings: { headerTableSize: serverTable }, maxHeaderListPairs: 128 });
  server.on('stream', (s) => { s.respond({ ':status': 200 }); s.end('ok'); });
  await new Promise((r) => server.listen(0, r));
  const counts = [];
  const proxy = net.createServer((c) => {
    const up = net.connect(server.address().port);
    const st = { buf: Buffer.alloc(0), prefaceDone: false };
    c.on('data', (chunk) => { parseFrames(st, chunk, (len, type) => {
      if (type === 0x1) counts.push(len); else counts[counts.length - 1] += len; }); up.write(chunk); });
    up.on('data', (x) => c.write(x));
    c.on('error', () => {}); up.on('error', () => {});
    c.on('close', () => up.destroy()); up.on('close', () => c.destroy());
  });
  await new Promise((r) => proxy.listen(0, r));
  const url = `http://127.0.0.1:${proxy.address().port}/data`;
  const client = http2.connect(url, { maxDeflateDynamicTableSize: clientTable, maxHeaderListSize: 65536 });
  await new Promise((r) => client.once('remoteSettings', r));
  let skLen;
  for (let i = 0; i < 3; i++) {
    if (i) await new Promise((r) => setTimeout(r, 1100)); // new created, new Signature
    const h = await signedHeaders(jwt, url);
    skLen = h['signature-key'].length;
    await new Promise((res, rej) => {
      const req = client.request({ ':method': 'GET', ':path': '/data', ...h });
      req.on('response', () => {}); req.resume(); req.on('end', res); req.on('error', rej);
    });
  }
  client.close(); proxy.close(); server.close();
  console.log(`${label.padEnd(10)} Signature-Key ${String(skLen).padStart(5)} B | server table ${String(serverTable).padStart(5)}, client table ${String(clientTable).padStart(5)} | HEADERS bytes req1 ${counts[0]}, req2 ${counts[1]}, req3 ${counts[2]}`);
}

const ed = agentToken('Ed25519', agentPub);
const ml = agentToken('ML-DSA-65', agentPub);
console.log(`node ${process.version}, nghttp2 ${process.versions.nghttp2}, @hellocoop/httpsig 2.8.0`);
for (const [s, c] of [[4096, 4096], [65536, 4096], [65536, 65536]]) {
  await run('Ed25519', ed, s, c);
  await run('ML-DSA-65', ml, s, c);
}
