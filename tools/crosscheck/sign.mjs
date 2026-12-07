// Writes a JWS signed by @noble/post-quantum (ML-DSA-65, fixed test seed),
// with its AKP JWK and the seed, for Go's aauth-go to verify
// (crosscheck_test.go).   node sign.mjs > noble-vector.json
import { createHash } from 'node:crypto';
import { ml_dsa65 } from '@noble/post-quantum/ml-dsa.js';

const seed = Uint8Array.from({ length: 32 }, (_, i) => i); // test-only seed 00 01 .. 1f
const { publicKey, secretKey } = ml_dsa65.keygen(seed);
const pub = Buffer.from(publicKey).toString('base64url');
const kid = createHash('sha256').update(JSON.stringify({ alg: 'ML-DSA-65', kty: 'AKP', pub })).digest('base64url');
const enc = (o) => Buffer.from(JSON.stringify(o)).toString('base64url');
const signingInput = `${enc({ alg: 'ML-DSA-65', kid, typ: 'JWT' })}.${enc({ sub: 'signed-by-noble', iat: 1765000000 })}`;
const sig = ml_dsa65.sign(new TextEncoder().encode(signingInput), secretKey);
console.log(JSON.stringify({
  library: '@noble/post-quantum 0.7.1',
  seed_hex: Buffer.from(seed).toString('hex'),
  jwk: { kty: 'AKP', alg: 'ML-DSA-65', pub, kid, use: 'sig' },
  jws: `${signingInput}.${Buffer.from(sig).toString('base64url')}`,
}, null, 2));
