// Verifies, with @noble/post-quantum (an implementation independent of Go's
// crypto/mldsa), every ML-DSA JWS in an evidence package written by Go:
// agent token, resource token, auth token (approval), receipt. Also
// recomputes each key's RFC 9964 thumbprint and checks a tampered copy fails.
// If the paid request is signed with ML-DSA, rebuilds its RFC 9421 signature
// base from the recorded headers and verifies it with the auth token's
// cnf.jwk.
//   node verify.mjs evidence-mldsa65.json
import { readFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { ml_dsa44, ml_dsa65, ml_dsa87 } from '@noble/post-quantum/ml-dsa.js';

const impl = { 'ML-DSA-44': ml_dsa44, 'ML-DSA-65': ml_dsa65, 'ML-DSA-87': ml_dsa87 };
const b64u = (s) => new Uint8Array(Buffer.from(s, 'base64url'));
const pkg = JSON.parse(readFileSync(process.argv[2] ?? 'evidence-mldsa65.json', 'utf8'));
const receipt = pkg.payment_response.extensions['offer-receipt'].info.receipt.signature;
const items = [
  ['agent token', pkg.agent_token, pkg.agent_provider, 'aauth-agent.json'],
  ['resource token', pkg.resource_token, pkg.resource, 'aauth-resource.json'],
  ['auth token (approval)', pkg.auth_token, pkg.person_server, 'aauth-person.json'],
  ['receipt', receipt, pkg.resource, 'aauth-resource.json'],
];
let failed = 0;
for (const [name, jws, iss, dwk] of items) {
  const [h, p, s] = jws.split('.');
  const hdr = JSON.parse(Buffer.from(h, 'base64url').toString());
  const set = pkg.keys.find((k) => k.issuer === iss && k.dwk === dwk);
  const jwk = set?.jwks.keys.find((k) => k.kid === hdr.kid);
  const alg = impl[hdr.alg];
  if (!jwk || !alg || jwk.kty !== 'AKP' || jwk.alg !== hdr.alg) {
    console.log(`FAIL ${name}: no AKP key ${hdr.kid} for ${hdr.alg}`); failed++; continue;
  }
  const thumb = createHash('sha256').update(JSON.stringify({ alg: jwk.alg, kty: jwk.kty, pub: jwk.pub })).digest('base64url');
  const msg = new TextEncoder().encode(`${h}.${p}`);
  const sig = b64u(s);
  const ok = alg.verify(sig, msg, b64u(jwk.pub));
  const bad = sig.slice(); bad[100] ^= 1;
  const tamperedRejected = !alg.verify(bad, msg, b64u(jwk.pub));
  const pass = ok && tamperedRejected && thumb === jwk.kid;
  if (!pass) failed++;
  console.log(`${pass ? 'PASS' : 'FAIL'} ${name}: ${hdr.alg}, signature ${sig.length} B, verify=${ok}, tampered rejected=${tamperedRejected}, RFC 9964 thumbprint ${thumb === jwk.kid ? 'matches kid' : 'MISMATCH'}`);
}

// RFC 9421 request signature of the paid request.
const req = pkg.paid_request;
const hv = (n) => (Object.entries(req.header).find(([k]) => k.toLowerCase() === n) ?? [])[1]?.[0];
const input = hv('signature-input'), sigHdr = hv('signature');
const claims = JSON.parse(Buffer.from(pkg.auth_token.split('.')[1], 'base64url').toString());
const cnf = claims.cnf?.jwk;
if (cnf?.kty === 'AKP' && impl[cnf.alg]) {
  const label = input.slice(0, input.indexOf('='));
  const params = input.slice(label.length + 1);
  const comps = params.slice(params.indexOf('(') + 1, params.indexOf(')')).match(/"[^"]+"/g).map((c) => c.slice(1, -1));
  const u = new URL(req.url);
  const val = { '@method': req.method, '@authority': u.host, '@path': u.pathname };
  const base = comps.map((c) => `"${c}": ${c.startsWith('@') ? val[c] : hv(c)}`).join('\n') + `\n"@signature-params": ${params}`;
  const m = sigHdr.match(new RegExp(`^${label}=:([^:]+):$`));
  const sig = new Uint8Array(Buffer.from(m[1], 'base64'));
  const msg = new TextEncoder().encode(base);
  const ok = impl[cnf.alg].verify(sig, msg, b64u(cnf.pub));
  const other = new TextEncoder().encode(base.replace(`"@path": ${u.pathname}`, '"@path": /other'));
  const tamperedRejected = !impl[cnf.alg].verify(sig, other, b64u(cnf.pub));
  const pass = ok && tamperedRejected;
  if (!pass) failed++;
  console.log(`${pass ? 'PASS' : 'FAIL'} paid request (RFC 9421, key = auth token cnf.jwk): ${cnf.alg}, signature ${sig.length} B, covers ${comps.join(' ')}, verify=${ok}, other path rejected=${tamperedRejected}`);
} else {
  console.log(`SKIP paid request: agent key is ${cnf?.kty}/${cnf?.alg ?? cnf?.crv}, not ML-DSA`);
}
process.exit(failed ? 1 : 0);
