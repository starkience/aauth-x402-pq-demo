// Demo UI: runs one purchase through the local server and explains each step.
// All data is rendered with textContent; nothing from the wire becomes HTML.
'use strict';

const SCALE = 20480; // bytes at the right edge of every bar (20 KiB)
const PRESETS = {
  classical: { token_alg: 'Ed25519', request_alg: 'Ed25519', label: 'Ed25519' },
  tokens: { token_alg: 'ML-DSA-65', request_alg: 'Ed25519', label: 'ML-DSA-65 tokens' },
  everywhere: { token_alg: 'ML-DSA-65', request_alg: 'ML-DSA-65', label: 'ML-DSA-65 everywhere' },
};
const PARTY = {
  agent: 'Agent', 'agent-provider': 'Agent provider', 'person-server': 'Person server', person: 'Person (you)',
  seller: 'Seller', facilitator: 'Facilitator', chain: 'Base Sepolia', checker: 'Checker',
};
const STATE_TEXT = {
  planned: 'planned', pending: 'in progress', waiting: 'your turn', done: 'done',
  refused: 'refused', failed: 'failed', skipped: 'not reached',
};
const USDC = '0x036cbd53842c5426634e7929541ec2318f3dcf7e';

// Header names by protocol, for the "on the wire" view.
const X402_HEADERS = ['payment-required', 'payment-signature', 'payment-response'];
const AAUTH_HEADERS = ['aauth-requirement', 'signature', 'signature-input', 'signature-key', 'signature-error'];
// Header names as the specs write them (Go sends them in canonical case).
const SPEC_NAME = {
  'payment-required': 'PAYMENT-REQUIRED', 'payment-signature': 'PAYMENT-SIGNATURE', 'payment-response': 'PAYMENT-RESPONSE',
  'aauth-requirement': 'AAuth-Requirement', signature: 'Signature', 'signature-input': 'Signature-Input',
  'signature-key': 'Signature-Key', 'signature-error': 'Signature-Error',
};
const WORD = ['no', 'one', 'two', 'three', 'four', 'five'];
const ms = (v) => (v >= 1000 ? (v / 1000).toFixed(1) + ' s' : Math.round(v) + ' ms');
const PARTY_SHORT = { seller: 'the seller', 'person-server': 'the person server', 'agent-provider': 'the agent provider' };

// The four beats a newcomer reads. Each groups some of the 11 steps; step 11
// (the checker) is shown in the result line instead.
const BEATS = [
  { n: 1, title: 'The Agent asks', tag: 'AAuth', cls: 'aauth', steps: [1, 2, 3] },
  { n: 2, title: '402: pay, and who are you?', tag: 'x402 + AAuth', cls: 'both', steps: [4] },
  { n: 3, title: 'You approve', tag: 'AAuth', cls: 'aauth', steps: [5, 6] },
  { n: 4, title: 'Pay and deliver', tag: 'x402, tied to ③', cls: 'x402', steps: [7, 8, 9, 10] },
];
const beatOf = (n) => BEATS.find((b) => b.steps.includes(n));
const BEAT_TITLE = {
  decline: { 3: 'You decline' },
  policy: { 3: 'Your spending rule approves' },
  'over-limit': { 3: 'Your spending rule says no' },
};
// One plain paragraph per beat, by scenario. Glossed terms are wrapped by withTerms.
const BEAT_SAY = {
  1: () => 'The Agent signs its request with its own key, so the Seller knows which Agent is asking. Your person server then vouches, with a person token, that the Agent acts for a person.',
  2: () => 'The Seller answers 402 Payment Required. In the same response, x402 gives the price and AAuth asks for your approval.',
  3: (sc) => ({
    decline: 'You say no. Your person server issues no auth token, so the Seller accepts no payment and nothing is paid.',
    policy: 'Your spending rule (up to 0.01 USDC at this Seller) approves without asking you. Your person server turns that into an auth token, a signed approval of this offer.',
    'over-limit': 'Your spending rule allows 0.0005 USDC and the item costs 0.001, so your person server says no. Nothing is paid.',
  }[sc] || 'You see the exact price and who gets paid. Your yes becomes an auth token, a signed approval of this offer, bound to this Agent’s key.'),
  4: (sc) => sc === 'cheat'
    ? 'The Agent sends a payment that does not match your approval. The Seller compares the two and refuses it before settlement, so nothing is paid.'
    : 'The Agent’s Wallet signs an x402 payment whose nonce comes from your auth token, so one approval pays once. A Facilitator settles 0.001 test USDC on Base Sepolia, and the Seller delivers the item with a signed receipt.',
};
const BEAT_SAY_SIM = {
  4: 'The Agent’s Wallet signs an x402 payment whose nonce comes from your auth token, so one approval pays once. In Simulated mode a stub Facilitator makes up the settlement, and the Seller delivers the item with a signed receipt.',
};
// Short definitions of the groups' terms, shown on hover or focus.
const GLOSS = {
  'person token': 'A token from your person server saying the Agent acts for a person, with an ID only this Seller sees.',
  'auth token': 'The signed approval in AAuth. It names this Seller, this offer and the Agent’s key.',
  Wallet: 'The key-holding software that signs the payment.',
  Facilitator: 'A service that verifies the payment and settles it on chain for the Seller. Live runs here use x402.org.',
  nonce: 'A one-time number inside the payment. Here it is derived from your approval, so the same approval cannot pay twice. This link is our design, not part of either spec.',
  Principal: 'The person the Agent acts for. AAuth calls them the person.',
  'Pairwise Identifier': 'An ID for the person that only this Seller sees.',
  'Evidence Record': 'What a party keeps to prove what was presented, by whom and when.',
};
const GLOSS_RE = new RegExp('\\b(' + Object.keys(GLOSS).sort((a, b) => b.length - a.length).join('|') + ')\\b');
function term(word, tip) {
  return el('span', { class: 'term', tabindex: '0', 'data-tip': tip, 'aria-describedby': 'floattip' }, word);
}
// Text with each glossed term wrapped in a hover definition.
function withTerms(text) {
  return String(text).split(GLOSS_RE).map((part, i) => (i % 2 ? term(part, GLOSS[part]) : part));
}
// Step labels that change with the scenario.
const SCENARIO_LABEL = {
  policy: { 5: 'Your spending rule approves' },
  'over-limit': { 5: 'Your spending rule checks the price' },
  decline: { 5: 'You say no' },
  cheat: { 7: 'Signs a Payment Authorization that does not match the approval' },
};
const scenarioNow = () => (S.running || S.done || S.error ? S.scenario : null) || controls().scenario;
const labelOf = (n) => SCENARIO_LABEL[scenarioNow()]?.[n] || FLOW[n].label;
// One line per scenario, shown under the scenario buttons.
const SCENARIO_HINT = {
  approve: 'The run stops at ③ for your answer. Approve, and the Agent pays 0.001 test USDC.',
  decline: 'You say no at ③. Without your approval the Seller accepts no payment, so nothing is paid.',
  cheat: 'You approve, then the Agent sends a payment that does not match. The Seller compares the two and refuses it before settlement.',
};
const FLOW = {
  1: { label: 'Gets its agent token from its provider', proto: 'aauth', self: 0 },
  2: { label: 'Asks for the Resource. 401: acting for whom?', proto: 'aauth', from: 0, to: 1 },
  3: { label: 'Person token: the agent acts for a Principal', proto: 'aauth', from: 2, to: 0 },
  4: { label: '402: payment requirements + AAuth challenge', proto: 'both', from: 1, to: 0 },
  5: { label: 'You, the Principal, approve the exact offer', proto: 'aauth', self: 2 },
  6: { label: 'Auth token: the signed approval', proto: 'aauth', from: 2, to: 0 },
  7: { label: 'Signs the Payment Authorization, tied to the approval', proto: 'x402', self: 0 },
  8: { label: 'Payment Authorization + approval, one request', proto: 'both', from: 0, to: 1 },
  9: { label: 'Verifies and settles 0.001 USDC', proto: 'x402', from: 1, to: 3 },
  10: { label: 'Resource + signed receipt', proto: 'x402', from: 1, to: 0 },
};

const $ = (id) => document.getElementById(id);
// API origin: empty means this page's own server; the static build points it
// at the demo server (see tools/site).
const API = (document.querySelector('meta[name="api-base"]')?.content || '').replace(/\/$/, '');
const S = {
  config: null, planned: new Map(), steps: new Map(), prev: new Map(),
  selected: null, follow: true, runId: null, es: null, running: false,
  done: null, error: null, mode: 'simulated', fac: null, current: null, msgOpen: false,
  replay: null, history: [], picked: false, moreOpen: false,
};

// A simulated run never reaches the chain.
const simulated = () => S.mode !== 'live';

// facilitator shown for the current run or selection: stub, ours or x402.org
function facName() {
  if (simulated()) return 'stub';
  return S.fac === 'hosted' ? 'x402.org' : 'ours';
}
function partyName(p) {
  if (p === 'facilitator') return `Facilitator (${facName()})`;
  if (p === 'chain' && simulated()) return 'Chain (simulated)';
  return PARTY[p];
}
// step title; a simulated run never reaches the chain, so step 9 says so
function titleOf(s) {
  return s.n === 9 && simulated() ? 'Stub facilitator fakes the settlement (simulated)' : s.title;
}
function explainOf(s) {
  return s.n === 9 && simulated()
    ? 'A stub makes up the transaction and receipt: nothing reaches the chain.'
    : s.explain;
}

function el(tag, attrs, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') n.className = v;
    else if (k === 'text') n.textContent = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k === 'style') n.setAttribute('style', v);
    else n.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat(Infinity)) if (c !== null && c !== undefined && c !== false) n.append(c instanceof Node ? c : String(c));
  return n;
}

const kb = (b) => (b / 1000).toFixed(1);
const pct = (b) => Math.min(100, (100 * b) / SCALE).toFixed(2) + '%';
const short = (s, n = 120) => (s.length > n ? s.slice(0, n) + '…' : s);
const terms = (p) => (p && (p.Terms || p.terms)) || {};
const field = (o, k) => o[k] ?? o[k.charAt(0).toLowerCase() + k.slice(1)] ?? '';

function human(asset, amount) {
  if (String(asset).toLowerCase().endsWith(USDC) && /^\d+$/.test(amount)) {
    return (Number(amount) / 1e6).toFixed(6).replace(/0+$/, '').replace(/\.$/, '') + ' USDC';
  }
  return amount + ' (smallest units)';
}

// ---------- steps list ----------

function stepOf(n) { return S.steps.get(n) || S.planned.get(n); }

function buildRows() {
  $('beats').replaceChildren(...BEATS.map((b) => el('li', { class: 'beat', 'data-beat': b.n },
    el('div', { class: 'bhead' },
      el('span', { class: 'bn', text: '①②③④'[b.n - 1] }),
      el('span', { class: 'btag k ' + b.cls, text: b.tag }),
      el('span', { class: 'bstate' })),
    el('h3', { class: 'bt' }),
    el('p', { class: 'say' }),
    el('div', { class: 'slot' }),
    el('details', { class: 'real' },
      el('summary', { text: 'Show the real messages' }),
      el('ol', { class: 'srows' }, b.steps.filter((n) => S.planned.has(n)).map((n) =>
        el('li', {}, el('button', { type: 'button', class: 'srow', 'data-n': n, onclick: () => select(n, true) }))))))));
  const sizes = $('sizes');
  sizes.replaceChildren(...[...S.planned.keys()].filter((n) => FLOW[n]).map((n) =>
    el('li', { class: 'size', 'data-n': n })));
}

// One step inside a beat's "real messages": who to whom, what, and its state.
function renderRow(n) {
  const s = stepOf(n);
  const f = FLOW[n];
  const btn = $('beats').querySelector(`[data-n="${n}"]`);
  if (!btn || !s || !f) return;
  btn.dataset.state = s.state;
  btn.dataset.proto = f.proto;
  btn.setAttribute('aria-current', S.picked && S.selected === n ? 'true' : 'false');
  const ours = s.tag === 'our design' ? el('b', { class: 'tag ours', title: 'Our design: not in a spec', text: 'ours' }) : null;
  const who = s.from === s.to ? partyName(s.from) : `${partyName(s.from)} → ${partyName(s.to)}`;
  btn.replaceChildren(
    el('span', { class: 'sn', text: String(n) }),
    el('span', { class: 'who', text: who }),
    el('span', { class: 'lbl' }, labelOf(n), ours),
    el('span', { class: 'st', text: (STATE_TEXT[s.state] || s.state) + (s.dur_ms ? ' · ' + ms(s.dur_ms) : '') }));
  btn.setAttribute('aria-label', `Step ${n}: ${s.title}. ${labelOf(n)}. ${STATE_TEXT[s.state] || s.state}.`);
  renderSize(n);
}

const BEAT_STATE_TEXT = { waiting: '', running: 'in progress', done: 'done', stopped: 'stopped', skipped: 'not reached' };
function beatState(b) {
  const st = b.steps.map((n) => S.steps.get(n)?.state);
  if (st.some((x) => x === 'refused' || x === 'failed')) return 'stopped';
  if (st.every((x) => x === 'done')) return 'done';
  if (st.every((x) => !x || x === 'skipped')) return st.some((x) => x === 'skipped') ? 'skipped' : 'waiting';
  return 'running';
}

// The four beats: state, title and sentence for this scenario, and the
// approval box in beat 3 while the run waits for the person.
function renderBeats() {
  let sc = scenarioNow();
  // A refusal at step 5 reads as a decline, whatever scenario was picked.
  if (S.steps.get(5)?.state === 'refused' && (sc === 'approve' || sc === 'cheat')) sc = 'decline';
  for (const li of $('beats').querySelectorAll('.beat')) {
    const b = BEATS[Number(li.dataset.beat) - 1];
    const state = beatState(b);
    li.dataset.state = state;
    const cur = S.running && b.steps.includes(S.current);
    li.classList.toggle('current', cur);
    if (cur) li.setAttribute('aria-current', 'step'); else li.removeAttribute('aria-current');
    li.querySelector('.bstate').textContent = BEAT_STATE_TEXT[state];
    li.querySelector('.bt').textContent = BEAT_TITLE[sc]?.[b.n] || b.title;
    const say = b.n === 4 && simulated() && sc !== 'cheat' ? BEAT_SAY_SIM[4] : BEAT_SAY[b.n](sc);
    li.querySelector('.say').replaceChildren(...withTerms(say));
    const slot = li.querySelector('.slot');
    const s5 = S.steps.get(5);
    const waiting = b.n === 3 && s5?.state === 'waiting' && s5.purchase && !S.replay;
    if (!waiting) slot.replaceChildren();
    else if (!slot.querySelector('.approval')) slot.replaceChildren(approvalBox(s5.purchase));
  }
}

// Headers of one HTTP part, sorted into x402, AAuth and other.
function wireSplit(part) {
  const out = { x402: [], aauth: [] };
  for (const h of part?.headers || []) {
    const n = h.name.toLowerCase();
    const size = h.name.length + 2 + h.value.length;
    if (X402_HEADERS.includes(n)) out.x402.push([SPEC_NAME[n], size]);
    else if (AAUTH_HEADERS.includes(n)) out.aauth.push([SPEC_NAME[n], size]);
  }
  return out;
}
const kbOf = (list) => (list.reduce((a, [, b]) => a + b, 0) / 1000).toFixed(1) + ' KB';
const names = (list) => list.map(([n]) => n).join(', ');

// After a run: how long it took, how many requests the agent made, and
// what AAuth added to x402's messages.
function runSumLines() {
  const d = S.done;
  if (!d) return [];
  const lines = [];
  const purchase = Math.max(0, (d.elapsed_ms || 0) - (d.wait_ms || 0));
  const s8 = S.steps.get(8);
  const t = [`The purchase took ${ms(purchase)}`];
  if (d.wait_ms > 50) t.push(`plus ${ms(d.wait_ms)} waiting for ${S.scenario === 'policy' || S.scenario === 'over-limit' ? 'the spending rule' : 'you'}`);
  let time = t.join(', ') + '.';
  if (s8?.dur_ms && d.paid) time += ` Step 8 took ${ms(s8.dur_ms)}, settlement included${simulated() ? ' (simulated: the stub settles instantly)' : ''}.`;
  lines.push(['Time', time]);
  const req = d.requests || {};
  const total = Object.values(req).reduce((a, b) => a + b, 0);
  if (total) {
    const parts = ['seller', 'person-server', 'agent-provider'].filter((p) => req[p]).map((p) => `${req[p]} to ${PARTY_SHORT[p]}`);
    lines.push(['Requests', `The Agent made ${total} HTTP requests: ${parts.join(', ')}. With x402 alone it makes 2, both to the Seller.`]);
  }
  const w4 = wireSplit(S.steps.get(4)?.message?.response);
  const w8 = wireSplit(S.steps.get(8)?.message?.request);
  if (w4.x402.length || w8.x402.length) {
    const bits = [];
    const count = (n) => `${WORD[n] || n} header${n === 1 ? '' : 's'}`;
    if (w4.aauth.length) bits.push(`${count(w4.aauth.length)} to the 402 (${names(w4.aauth)}, ${kbOf(w4.aauth)})`);
    if (w8.aauth.length) bits.push(`${count(w8.aauth.length)} to the paid request (${names(w8.aauth)}, ${kbOf(w8.aauth)})`);
    lines.push(['On the wire', `x402 keeps its own headers (${[...new Set([...w4.x402, ...w8.x402].map(([n]) => n))].join(', ')}) in the standard format. AAuth adds ${bits.join(' and ')}. The payment's nonce is derived from the approval (ours).`]);
  }
  return lines.map(([k, v]) => el('p', {}, el('span', { class: 'label', text: k }), el('span', {}, v)));
}

// One line after the beats: what happened, from the checker's result.
function resultSummary() {
  const sim = simulated() ? ' (simulated, nothing on chain)' : '';
  if (S.error) {
    return S.errorLink
      ? { ok: false, text: 'Paid, but the transaction receipt could not be read from Base Sepolia. Verification incomplete.', link: S.errorLink }
      : { ok: false, text: `Stopped: ${S.error.replace(/\.?$/, '.')}` };
  }
  const d = S.done;
  if (d.paid) {
    const f = knowsFacts();
    const amount = f.amount ? human(USDC, f.amount).replace(' USDC', ' test USDC') : '0.001 test USDC';
    const ok = !d.report || shownOutcome(d.report) === 'verified';
    return { ok, text: `Paid ${amount}${sim}. ${ok ? 'Approval and payment verified.' : 'Verification incomplete: see details.'}`, link: simulated() ? null : d.explorer };
  }
  const st = (n) => S.steps.get(n)?.state;
  // Settlement failed or unconfirmed: a transfer may still land, so say only what the server said.
  if (st(8) === 'failed' || st(9) === 'failed') return { ok: false, text: `Stopped: ${(d.reason || 'the payment failed').replace(/\.?$/, '.')}` };
  if (st(8) === 'refused') return { ok: false, text: 'Refused: the payment did not match your approval. Nothing was paid.' };
  if (st(5) === 'refused') {
    return { ok: false, text: S.scenario === 'over-limit' ? 'Your spending rule said no. Nothing was paid.'
      : S.scenario === 'policy' ? 'Your spending rule did not approve. Nothing was paid.' : 'You declined. Nothing was paid.' };
  }
  const reason = (d.reason || 'nothing was paid').replace(/\.?$/, '.');
  return { ok: false, text: /nothing was paid/i.test(reason) ? `Ended: ${reason}` : `Ended: ${reason} Nothing was paid.` };
}

function renderResult() {
  const box = $('result');
  if (S.running || (!S.done && !S.error)) { box.hidden = true; box.replaceChildren(); return; }
  const r = resultSummary();
  box.hidden = false;
  box.className = 'result-line ' + (r.ok ? 'ok' : 'bad');
  const more = el('details', { class: 'more', open: S.moreOpen },
    el('summary', { text: 'Details' }),
    runSumLines(),
    S.done ? resultBlock(S.done) : null,
    S.done?.paid && S.runId ? el('p', { class: 'exports' }, 'Export: ',
      el('a', { href: `${API}/api/runs/${S.runId}/evidence.json`, download: 'evidence.json', text: 'evidence.json' }), ' ',
      el('a', { href: `${API}/api/runs/${S.runId}/checker.json`, download: 'checker.json', text: 'checker.json' })) : null);
  more.addEventListener('toggle', () => { S.moreOpen = more.open; });
  box.replaceChildren(
    el('p', { class: 'rtext' }, r.text, r.link && r.link.startsWith('https://sepolia.basescan.org/') ? [' ', el('a', { href: r.link, target: '_blank', rel: 'noopener', text: 'See the transaction ↗' })] : null),
    S.done ? more : null);
}

// Detail panel: the step's headers, split by protocol.
function wireBlock(s) {
  const parts = [['Request', s.message?.request], ['Response', s.message?.response]]
    .map(([k, p]) => [k, wireSplit(p)]).filter(([, w]) => w.x402.length || w.aauth.length);
  if (!parts.length) return null;
  const col = (title, cls, list) => el('div', { class: 'wcol ' + cls },
    el('p', { class: 'label', text: title }),
    list.length ? el('ul', {}, list.map(([n, b]) => el('li', {}, el('code', { text: n }), el('span', { text: b.toLocaleString() + ' B' })))) : el('p', { class: 'note', text: 'none' }));
  return el('section', { class: 'wire' },
    el('h3', { text: 'On the wire' }),
    parts.map(([k, w]) => el('div', { class: 'wrow' },
      el('p', { class: 'wk', text: k }),
      col('x402, unchanged', 'x', w.x402),
      col('AAuth, added', 'a', w.aauth))));
}


function renderSizesNote() {
  const any = [...S.steps.values()].some((s) => s.req_bytes || s.res_bytes) || S.prev.size > 0;
  document.querySelector('.pqsec').classList.toggle('empty', !any);
}

function renderSize(n) {
  const li = $('sizes').querySelector(`[data-n="${n}"]`);
  const s = stepOf(n);
  if (!li || !s) return;
  li.replaceChildren(el('button', { type: 'button', class: 'size-row', onclick: () => select(n, true) },
    el('span', { class: 'sl' }, el('span', { class: 'n', text: String(n) }), labelOf(n)), bytes(n, s)));
}

function bytes(n, s) {
  const track = el('span', { class: 'track' });
  const box = el('span', { class: 'bytes', 'aria-hidden': 'true' }, track);
  const p = S.prev.get(n);
  if (p?.req) track.append(el('span', { class: 'bar prev req', style: `--w:${pct(p.req)}` }));
  if (p?.res) track.append(el('span', { class: 'bar prev res', style: `--w:${pct(p.res)}` }));
  const req = s.req_bytes || 0, res = s.res_bytes || 0;
  if (!req && !res) {
    if (['done', 'refused', 'failed'].includes(s.state)) box.append(el('span', { class: 'num none', text: 'no HTTP' }));
    return box;
  }
  track.append(el('span', { class: 'bar req', style: `--w:${pct(req)}` }));
  track.append(el('span', { class: 'bar res', style: `--w:${pct(res)}` }));
  box.append(el('span', { class: 'num' }, el('span', { text: req ? kb(req) : '-' }), el('span', { text: kb(res) })));
  return box;
}

function renderAll() {
  for (const n of S.planned.keys()) renderRow(n);
  renderBeats();
  renderResult();
  renderSizesNote();
  renderNow();
  renderDetail();
  renderKnows();
}

// ---------- what the seller knows: x402 alone vs x402 + AAuth ----------

const art = (n, name) => (S.steps.get(n)?.artifacts || []).find((a) => a.name === name);
const mid = (s, a = 6, b = 4) => (s && s.length > a + b + 1 ? `${s.slice(0, a)}…${s.slice(-b)}` : s || '');

// Values come from this run's own tokens and payment, as the seller saw them.
function knowsFacts() {
  const auth3009 = art(7, 'EIP-3009 authorization')?.claims?.authorization || {};
  const agentTok = art(1, 'Agent token');
  const authTok = art(6, 'Auth token');
  const terms = {};
  for (const v of String(authTok?.claims?.scope || '').split(' ')) {
    const m = v.match(/^x402:(amount|payto):(.+)$/);
    if (m) terms[m[1]] = m[2];
  }
  return {
    payer: auth3009.from, agent: agentTok?.claims?.sub, agentAlg: agentTok?.alg,
    person: authTok?.claims?.sub, jti: authTok?.claims?.jti, approvalAlg: authTok?.alg,
    amount: terms.amount, payto: terms.payto,
    nonce: art(7, 'Nonce (from the approval)')?.value, tx: S.done?.paid ? (S.done.tx || S.steps.get(9)?.tx) : null,
  };
}

// Before a run: the general answers.
const KNOWS_GENERAL = [
  ['Which Principal does the Agent act for?', 'unknown', 'the Principal, as a Pairwise Identifier from their person server'],
  ['Did the Principal approve this purchase?', 'unknown: anyone holding the Wallet key can pay', 'a signed approval of this exact offer'],
  ['Evidence Record if disputed', 'a transfer on chain', 'the approval and the payment, provably linked'],
];

function renderKnows() {
  const f = knowsFacts();
  // Per-run values only once a run has paid; otherwise the general answers.
  if (!S.done?.paid || !f.payer || !f.agent || !f.jti) {
    $('knows-table').tBodies[0].replaceChildren(...KNOWS_GENERAL.map(([q, a, b]) => el('tr', {},
      el('th', { scope: 'row' }, withTerms(q)),
      el('td', { 'data-l': 'x402 alone' }, a.startsWith('unknown') ? [el('span', { class: 'no', text: 'unknown' }), withTerms(a.slice(7))] : a),
      el('td', { class: 'plus', 'data-l': 'x402 + AAuth' }, withTerms(b)))));
    return;
  }
  const v = (x, fallback) => (x ? el('code', { text: x }) : el('span', { class: 'tbd', text: fallback }));
  const usdc = f.amount ? human(USDC, f.amount) : '';
  const txLabel = simulated() ? 'made-up tx ' : 'tx ';
  const rows = [
    ['Which Principal does the Agent act for?',
      [ el('span', { class: 'no', text: 'unknown' }) ],
      [ 'the Principal, Pairwise Identifier ', v(mid(f.person, 8, 4), 'from the person server'), ', from their person server' ]],
    ['Did the Principal approve this purchase?',
      [ el('span', { class: 'no', text: 'unknown' }), ': anyone holding the Wallet key can pay' ],
      [ 'signed approval ', v(mid(f.jti, 6, 4), 'id'), ' of this exact offer', usdc ? `: ${usdc} to ` : '', f.payto ? el('code', { text: mid(f.payto) }) : '', f.approvalAlg ? ` (${f.approvalAlg})` : '' ]],
    ['Evidence Record if disputed',
      [ 'a transfer on chain', f.tx ? [ ': ', txLabel, el('code', { text: mid(f.tx, 8, 4) }) ] : '' ],
      [ 'approval → nonce ', v(mid(f.nonce, 8, 4), 'derived from it'), ' → ', f.tx ? [ txLabel, el('code', { text: mid(f.tx, 8, 4) }) ] : 'the transfer', ': provably linked' ]],
  ];
  $('knows-table').tBodies[0].replaceChildren(...rows.map(([q, a, b]) =>
    el('tr', {}, el('th', { scope: 'row' }, withTerms(q)), el('td', { 'data-l': 'x402 alone' }, a), el('td', { class: 'plus', 'data-l': 'x402 + AAuth' }, b))));
}

// ---------- parties and status line ----------

function renderNow() {
  const now = $('now');
  now.className = 'now';
  const waiting = S.steps.get(5)?.state === 'waiting';
  if (S.error) { now.textContent = ''; return; }
  if (waiting) { now.classList.add('attention'); now.textContent = 'Your turn. Approve or decline in ③ below.'; return; }
  if (S.done) { now.textContent = ''; return; }
  if (S.running && S.current) {
    const s = stepOf(S.current);
    const b = beatOf(s.n);
    now.textContent = b ? `${'①②③④'[b.n - 1]} ${titleOf(s)}` : 'Checking the evidence…';
    return;
  }
  now.textContent = S.running ? 'Starting…' : '';
}

// ---------- detail panel ----------

function select(n, byUser) {
  if (byUser) { S.follow = false; S.picked = true; }
  S.selected = n;
  for (const k of S.planned.keys()) renderRow(k);
  renderDetail();
  if (byUser) $('detail').scrollIntoView({ block: 'nearest', behavior: 'smooth' });
}

function renderDetail() {
  const d = $('detail');
  d.replaceChildren();
  const b = S.picked && S.selected ? beatOf(S.selected) : null;
  if (!b) { d.hidden = true; return; }
  // Full width under the beats, so the four columns keep their height.
  d.hidden = false;
  d.append(el('button', { type: 'button', class: 'link close', text: 'Close', onclick: () => { S.picked = false; renderAll(); } }));
  const s = stepOf(S.selected);
  const ours = s.tag === 'our design';
  if (s.n !== 11) d.append(el('p', { class: 'eyebrow' }, `Step ${s.n} · ${partyName(s.from)} → ${partyName(s.to)} · `, STATE_TEXT[s.state] || s.state));
  d.append(
    el('h2', {}, titleOf(s), el('b', { class: ours ? 'tag ours' : 'tag std', text: ours ? 'our design' : 'standard' })),
  );
  if (s.n !== 11) d.append(el('p', { class: 'lead', text: explainOf(s) }));
  if (s.n === 9 && S.mode === 'simulated' && s.state !== 'planned') {
    d.append(el('p', { class: 'note', text: 'Simulated: no USDC moves.' }));
  }
  if (s.n === 9 && S.mode === 'live' && S.fac === 'hosted' && s.state !== 'planned') {
    d.append(el('p', { class: 'note', text: 'Settled by x402.org (Coinbase), unchanged: it accepts the approval-derived nonce as is.' }));
  }
  if (s.n === 9 && s.tx) {
    d.append(el('p', {}, simulated() ? 'Made-up transaction ' : 'Transaction ', el('code', { text: short(s.tx, 20) }), ' ',
      S.done?.explorer ? el('a', { href: S.done.explorer, target: '_blank', rel: 'noopener', text: 'Basescan' }) : null));
  }
  const facts = [];
  if (s.status) facts.push(['HTTP', s.status]);
  if (s.dur_ms) facts.push(['time', ms(s.dur_ms) + (s.n === 8 ? ', settlement included' : '')]);
  if (s.req_bytes) facts.push(['request headers', s.req_bytes.toLocaleString() + ' B']);
  if (s.res_bytes) facts.push(['response headers', s.res_bytes.toLocaleString() + ' B']);
  const big = Object.entries(s.largest || {}).sort((a, b) => b[1] - a[1])[0];
  if (big) facts.push(['largest', `${big[0]} ${big[1].toLocaleString()} B`]);
  if (facts.length) d.append(el('ul', { class: 'facts' }, facts.map(([k, v]) => el('li', {}, k + ' ', el('b', { text: String(v) })))));
  const wb = wireBlock(s);
  if (wb) d.append(wb);
  if (s.message) d.append(messageBlock(s));
  if (s.n === 11 && S.done) d.append(resultBlock(S.done));
  for (const a of s.artifacts || []) d.append(artifactBlock(a));
  if (s.n !== 11) d.append(el('p', { class: 'spec' }, 'Source: ', s.spec));
}

function approvalBox(p) {
  const t = terms(p);
  const amount = field(t, 'Amount'), asset = field(t, 'Asset');
  const box = el('div', { class: 'approval', role: 'group', 'aria-label': 'Approve this purchase' },
    el('p', { class: 'eyebrow', text: 'The person server asks you' }),
    el('dl', {},
      el('dt', { text: 'Amount' }), el('dd', { class: 'amount', text: human(asset, amount) }),
      el('dt', { text: 'Asset' }), el('dd', {}, el('code', { text: asset })),
      el('dt', { text: 'Pay to' }), el('dd', {}, el('code', { text: field(t, 'PayTo') })),
      el('dt', { text: 'Offer' }), el('dd', {}, el('code', { text: 'sha-256 ' + field(t, 'OfferDigest') })),
      el('dt', { text: 'Agent' }), el('dd', {}, el('code', { text: field(p, 'Agent') }))),
    el('div', { class: 'buttons' },
      el('button', { type: 'button', class: 'primary', onclick: () => decide(true), text: 'Approve' }),
      el('button', { type: 'button', class: 'secondary', onclick: () => decide(false), text: 'Decline' })),
  );
  const secs = S.config?.approval_timeout_s;
  if (secs) box.append(el('p', { class: 'note', text: `No answer within ${Math.round(secs / 60)} min counts as a decline.` }));
  return box;
}

// ---------- HTTP message ----------

// The step's HTTP exchange as it went over the wire. Long values are cut;
// a tag says what each one is (token, signature, payment) and expands it.
function messageBlock(s) {
  const arts = s.artifacts || [];
  const part = (p, title) => p && el('div', { class: 'mpart' },
    el('p', { class: 'label', text: title }),
    el('div', { class: 'mlines' },
      el('div', { class: 'ml first', text: p.line }),
      p.headers.map((h) => el('div', { class: 'ml' }, el('span', { class: 'hn', text: h.name + ': ' }), valueOf(h.value, arts))),
      p.body ? [el('div', { class: 'ml gap' }), el('div', { class: 'ml' }, valueOf(p.body, arts))] : null));
  const box = el('details', { class: 'msg', open: S.msgOpen },
    el('summary', {}, 'HTTP message', el('span', { class: 'note', text: s.message.request ? ' request and response, as sent' : ' response, as sent' })),
    part(s.message.request, 'Request'), part(s.message.response, 'Response'));
  box.addEventListener('toggle', () => { S.msgOpen = box.open; });
  return box;
}

function valueOf(v, arts) {
  if (v.length <= 110) return el('span', { class: 'hv', text: v });
  const a = arts.find((x) => x.value && x.value.length > 40 && v.includes(x.value));
  const what = a ? `${a.name}${a.alg ? ' · ' + a.alg : ''}${a.class ? ' · ' + a.class : ''} · ${a.bytes.toLocaleString()} B` : `${v.length.toLocaleString()} B`;
  const cls = a?.class === 'post-quantum' ? 'pq' : a?.class === 'classical' ? 'classical' : '';
  const val = el('span', { class: 'hv', text: v.slice(0, 64) + '…' });
  const tag = el('button', { type: 'button', class: 'vtag ' + cls, 'aria-expanded': 'false', text: what + ' ▸' });
  tag.addEventListener('click', () => {
    const open = tag.getAttribute('aria-expanded') !== 'true';
    tag.setAttribute('aria-expanded', String(open));
    val.textContent = open ? v : v.slice(0, 64) + '…';
    val.classList.toggle('full', open);
    tag.textContent = what + (open ? ' ▾' : ' ▸');
  });
  return [val, ' ', tag];
}

function artifactBlock(a) {
  const cls = a.class === 'post-quantum' ? 'pq' : a.class === 'classical' ? 'classical' : '';
  const decoded = {};
  if (a.header) decoded.header = a.header;
  if (a.claims) decoded[a.header ? 'claims' : 'decoded'] = a.claims;
  const copy = el('button', { type: 'button', class: 'copy', text: 'Copy' });
  copy.addEventListener('click', () => {
    navigator.clipboard?.writeText(a.value).then(() => { copy.textContent = 'Copied'; setTimeout(() => (copy.textContent = 'Copy'), 1500); },
      () => { copy.textContent = 'Copy failed'; });
  });
  return el('section', { class: 'artifact' },
    el('header', {},
      el('h3', { text: a.name }),
      a.alg ? el('span', { class: 'cls ' + cls, text: `${a.alg}${a.class ? ' · ' + a.class : ''}` }) : null,
      el('span', { class: 'cls', text: `${a.bytes.toLocaleString()} B` })),
    Object.keys(decoded).length ? el('pre', { tabindex: '0', text: JSON.stringify(decoded, null, 2) }) : null,
    el('div', { class: 'raw' }, el('code', { text: short(a.value) }), copy));
}

// A simulated run can only show its off-chain checks; its overall result is
// indeterminate because the transaction is made up.
const shownOutcome = (r) => (r.simulated ? r.off_chain : r.overall);

function resultBlock(done) {
  const r = done.report;
  const box = el('div', {});
  if (!r) return box;
  const ok = shownOutcome(r) === 'verified';
  box.append(el('div', { class: 'result ' + (ok ? 'ok' : 'bad') }, el('span', { class: 'big', text: shownOutcome(r) })));
  box.append(el('h3', { class: 'label', text: 'Checks' }));
  // In a simulated run the chain checks only see the stub's made-up receipt.
  const fake = (c) => r.simulated && c.check.startsWith('chain:');
  box.append(el('ul', { class: 'checks' }, r.results.map((c) => el('li', {},
    el('details', {}, el('summary', {}, fake(c)
      ? el('span', { class: 'state', 'data-state': 'skipped', text: 'simulated' })
      : el('span', { class: 'state', 'data-state': c.outcome === 'verified' ? 'done' : 'failed', text: c.outcome }), ' ', c.check),
      el('p', { class: 'd', text: fake(c) ? 'Simulated: checked against the stub facilitator’s made-up receipt, not the chain. ' + c.detail : c.detail }))))));
  box.append(el('h3', { class: 'label', text: 'Signatures' }));
  box.append(el('ul', { class: 'horizon' }, r.horizon.map((h) => el('li', {},
    el('span', { text: h.artifact }),
    el('span', { class: 'alg', text: h.alg }),
    el('span', { class: 'cls ' + (h.class === 'post-quantum' ? 'pq' : 'classical'), text: h.class })))));
  return box;
}

// ---------- run ----------

function controls() {
  const f = $('controls');
  const v = f.mode.value;
  return {
    mode: v === 'simulated' ? 'simulated' : 'live',
    fac: v === 'live-hosted' ? 'hosted' : v === 'live' ? 'self' : null,
    preset: PRESETS[f.preset.value], passcode: $('passcode').value,
    scenario: f.elements.scenario.value || 'approve',
  };
}

// live runs left today, or null when there is no cap or no live mode
function liveLeft() {
  const c = S.config;
  if (!c?.live || !c.live_daily_cap) return null;
  return Math.max(0, c.live_daily_cap - c.live_runs_today);
}

// The default: a real payment when anyone may make one, else Simulated.
function pickDefaultMode() {
  const c = S.config, f = $('controls');
  const open = c?.live && !c.live_passcode_required && liveLeft() !== 0;
  f.mode.value = open && c.live_facilitators.includes('hosted') ? 'live-hosted' : open ? 'live' : 'simulated';
}

async function refreshConfig() {
  try {
    const c = await (await fetch(`${API}/api/config`)).json();
    S.config = { ...S.config, ...c };
  } catch { /* keep the old one */ }
}

function syncControls() {
  const { mode, fac } = controls();
  if (!S.running && !S.replay) { S.mode = mode; S.fac = fac; }
  const live = S.config?.live;
  const facs = S.config?.live_facilitators || [];
  const needCode = live && S.config.live_passcode_required && mode === 'live';
  $('passcode-field').hidden = !needCode;
  const left = liveLeft();
  let hint = '';
  if (!live) hint = 'Simulated: no keys on this server, nothing reaches the chain.';
  else if (left === 0) hint = `Today’s ${S.config.live_daily_cap} live payments are used up; Simulated only (nothing reaches the chain) until 00:00 UTC.`;
  else if (mode === 'live') {
    hint = fac === 'hosted'
      ? 'Real payment: 0.001 test USDC on Base Sepolia, settled by x402.org.'
      : 'Real payment: 0.001 test USDC plus gas, settled by our facilitator.';
    if (left !== null) hint += ` ${left} of ${S.config.live_daily_cap} left today.`;
  } else hint = 'Simulated: a stub facilitator makes up the settlement. Nothing reaches the chain.';
  $('mode-hint').textContent = hint;
  $('sc-hint').textContent = SCENARIO_HINT[controls().scenario] || '';
  if (!S.running) for (const n of S.planned.keys()) renderRow(n);
  $('run').disabled = S.running;
  renderBeats();
  // Offered live options only; when today's cap is used up, none.
  const offered = { live: facs.includes('self'), 'live-hosted': facs.includes('hosted') };
  // Where anyone may pay through x402.org, that is the only mode shown.
  // Once today's cap is used up, Simulated comes back so the page can still run.
  const onlyHosted = offered['live-hosted'] && !S.config?.live_passcode_required && left !== 0;
  for (const i of $('controls').elements) {
    if (i.tagName !== 'INPUT') continue;
    if (i.name !== 'mode') { i.disabled = S.running; continue; }
    const shown = i.value === 'simulated' ? !onlyHosted : offered[i.value];
    i.closest('label').hidden = !shown;
    i.disabled = S.running || !shown || (i.value !== 'simulated' && left === 0);
  }
  $('mode').hidden = [...$('mode').querySelectorAll('label')].filter((l) => !l.hidden).length < 2;
}

async function start(e) {
  e.preventDefault();
  if (S.running) return;
  const { mode, fac, preset, passcode, scenario } = controls();
  if (mode === 'live' && fac === 'self' && !confirm('Live run on Base Sepolia: spends 0.001 test USDC and facilitator gas. Continue?')) return;
  await run(mode, fac, preset, passcode, scenario);
}

async function run(mode, fac, preset, passcode, scenario) {
  // keep the last run's sizes for comparison
  if (S.steps.size) {
    S.prev = new Map([...S.steps].filter(([, s]) => s.req_bytes || s.res_bytes).map(([n, s]) => [n, { req: s.req_bytes || 0, res: s.res_bytes || 0 }]));
  }
  S.steps = new Map(); S.done = null; S.error = null; S.errorLink = null; S.current = null; S.follow = true; S.selected = null; S.picked = false;
  S.running = true; S.mode = mode; S.fac = fac; S.scenario = scenario; S.replay = null;
  syncControls(); renderAll(); renderHistory();
  try {
    const res = await fetch(`${API}/api/run`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode, facilitator: fac || '', token_alg: preset.token_alg, request_alg: preset.request_alg, passcode, scenario }),
    });
    const body = await res.json().catch(() => ({}));
    if (res.status !== 201) throw new Error(body.error || `server answered ${res.status}`);
    S.runId = body.id;
    sessionStorage.setItem('run', JSON.stringify({ id: body.id, mode, fac, scenario }));
    listen(body.id);
  } catch (err) {
    stop(err.message);
  }
}

function listen(id) {
  const es = new EventSource(`${API}/api/runs/${id}/events`);
  S.es = es;
  es.addEventListener('step', (e) => {
    const s = applyStep(e.data);
    renderAll();
    if (s.n === 5 && s.state === 'waiting') $('beats').querySelector('.approval .primary')?.focus();
  });
  es.addEventListener('done', (e) => {
    es.close();
    applyDone(e.data);
    renderAll();
    loadHistory(false);
  });
  es.addEventListener('error', (e) => {
    if (!(e instanceof MessageEvent) && es.readyState === EventSource.CLOSED) {
      // Deferred: a reload also closes the stream, and this timer then never fires,
      // so the saved run survives for the next page to reattach.
      setTimeout(() => { if (S.es === es && S.running) stop('lost the connection to the run (the server may have restarted)'); }, 1000);
      return;
    }
    if (e instanceof MessageEvent && e.data) {
      es.close();
      let msg = 'the run failed';
      try {
        const d = JSON.parse(e.data);
        msg = d.message || msg;
        // Settled but the receipt could not be read: link the transaction.
        S.errorLink = typeof d.explorer === 'string' && d.explorer.startsWith('https://sepolia.basescan.org/tx/') ? d.explorer : null;
      } catch { /* keep default */ }
      stop(msg);
    }
    // otherwise a connection drop: EventSource reconnects and the server replays the run
  });
}

function applyStep(data) {
  const d = JSON.parse(data);
  const s = { ...S.planned.get(d.n), ...d };
  S.steps.set(s.n, s);
  S.current = s.n;
  if (S.follow) S.selected = s.n;
  if (s.n === 5 && s.state === 'waiting') { S.selected = 5; S.follow = true; }
  return s;
}

function applyDone(data) {
  S.done = JSON.parse(data);
  finishRun();
  // Show where the run stopped: the last refused or failed step.
  const stoppedAt = [...S.steps.values()].filter((x) => x.state === 'refused' || x.state === 'failed').map((x) => x.n).pop();
  S.selected = S.done.paid ? 11 : (stoppedAt || (S.steps.has(5) ? 5 : S.selected));
}

// ---------- latest live transactions ----------

const BASESCAN = 'https://sepolia.basescan.org/tx/';
const when = (iso) => (iso || '').replace('T', ' ').slice(0, 16);
const presetName = (h) => Object.values(PRESETS).find((p) => p.token_alg === h.token_alg && p.request_alg === h.request_alg)?.label
  || `${h.token_alg} / ${h.request_alg}`;

const SCENARIO_NAME = {
  approve: 'You approve', decline: 'You decline', cheat: 'Payment doesn’t match',
  policy: 'Spending rule approves', 'over-limit': 'Over spending limit',
};

function resultText(h) {
  if (h.paid) return 'Paid 0.001 USDC';
  if (h.stopped_at === 8) return 'Refused before settlement (step 8)';
  if (h.stopped_at) return `No payment (step ${h.stopped_at})`;
  return 'Failed';
}

async function loadHistory(autoReplay) {
  try {
    const res = await fetch(`${API}/api/history`);
    if (!res.ok) return;
    S.history = await res.json();
  } catch { return; }
  renderHistory();
  // The page opens clean; history rows replay on click. (autoReplay is off at boot.)
  if (autoReplay && !S.running && !S.done && !S.error) {
    const h = S.history.find((x) => x.replay && x.paid) || S.history.find((x) => x.replay);
    if (h) replay(h.id);
  }
}

function renderHistory() {
  const box = $('txlog');
  box.hidden = !S.history.length;
  $('txbody').replaceChildren(...S.history.map((h) => {
    const link = h.tx && (h.explorer || '').startsWith(BASESCAN)
      ? el('a', { href: h.explorer, target: '_blank', rel: 'noopener', text: mid(h.tx, 8, 6) + ' ↗' }) : el('span', { class: 'muted', text: '-' });
    const open = h.replay
      ? el('button', { type: 'button', class: 'link', text: when(h.at), onclick: () => { replay(h.id); $('beats').scrollIntoView({ block: 'start' }); } })
      : el('span', { text: when(h.at) });
    const tr = el('tr', { class: S.replay?.id === h.id ? 'current' : '' },
      el('td', {}, open),
      el('td', { text: SCENARIO_NAME[h.scenario] || h.scenario }),
      el('td', { text: presetName(h) }),
      el('td', { class: h.paid ? 'ok' : 'bad', text: resultText(h), title: h.reason || '' }),
      el('td', { class: 'num', text: h.paid && h.settle_ms ? ms(h.settle_ms) : '-' }),
      el('td', {}, link));
    return tr;
  }));
}

async function replay(id) {
  if (S.running) return;
  let h;
  try {
    const res = await fetch(`${API}/api/history/${id}`);
    if (!res.ok) throw new Error(`server answered ${res.status}`);
    h = await res.json();
  } catch (err) {
    $('now').textContent = 'Could not load that run: ' + err.message;
    return;
  }
  S.steps = new Map(); S.done = null; S.error = null; S.errorLink = null; S.current = null; S.follow = true; S.selected = null; S.picked = false;
  S.mode = 'live'; S.fac = h.facilitator; S.scenario = h.scenario; S.replay = h; S.runId = null;
  // The controls show the replayed run, so Run repeats it.
  const f = $('controls');
  const sc = document.querySelector(`#scenario input[value="${h.scenario}"]`);
  for (const r of document.querySelectorAll('#scenario input')) r.checked = r === sc;
  const pk = Object.entries(PRESETS).find(([, p]) => p.token_alg === h.token_alg && p.request_alg === h.request_alg)?.[0];
  if (pk) f.preset.value = pk;
  for (const e of h.events) {
    const data = JSON.stringify(e.data);
    if (e.name === 'step') applyStep(data);
    else if (e.name === 'done') applyDone(data);
    else if (e.name === 'error') {
      S.error = e.data.message || 'the run failed';
      S.errorLink = typeof e.data.explorer === 'string' && e.data.explorer.startsWith(BASESCAN) ? e.data.explorer : null;
      finishRun();
    }
  }
  if (!S.done && !S.error) finishRun();
  syncControls();
  renderAll();
  renderHistory();
}

function finishRun() {
  sessionStorage.removeItem('run');
  for (const [n, p] of S.planned) {
    const s = S.steps.get(n);
    if (!s || s.state === 'pending' || s.state === 'waiting') S.steps.set(n, { ...p, ...(s || {}), state: 'skipped' });
  }
  S.running = false;
  S.current = null;
  syncControls();
  if (S.mode === 'live' && !S.replay) refreshConfig().then(() => { if (!S.running) syncControls(); });
}

function stop(msg) {
  S.error = msg;
  finishRun();
  renderAll();
}

async function decide(yes) {
  for (const b of $('beats').querySelectorAll('.approval button')) b.disabled = true;
  try {
    const res = await fetch(`${API}/api/runs/${S.runId}/approval`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ approve: yes }),
    });
    if (res.status !== 204) throw new Error((await res.json().catch(() => ({}))).error || `server answered ${res.status}`);
    const s5 = S.steps.get(5);
    if (s5) S.steps.set(5, { ...s5, state: yes ? 'pending' : 'refused' });
    renderAll();
  } catch (err) {
    for (const b of $('beats').querySelectorAll('.approval button')) b.disabled = false;
    $('now').textContent = 'Could not send the decision: ' + err.message;
  }
}

// ---------- boot ----------

// ---------- "checker" explained on hover ----------

const CHECKER_TIP = 'Our checker is a separate program that re-checks the run after it ends. ' +
  'It verifies every signature, checks that the payment matches the offer and your approval, ' +
  'and on live runs reads the transfer from Base Sepolia itself instead of trusting the Facilitator. ' +
  'Each check comes out verified, contradicted or indeterminate. It is our tool, not part of AAuth or x402.';
const CHECKER_RE = /\b[Cc]hecker\b(?!\.json)/;
const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'CODE', 'PRE', 'TEXTAREA', 'TITLE', 'OPTION']);

// Wraps each mention of "checker" in an underlined term.
function markCheckers(root) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(n) {
      for (let p = n.parentElement; p; p = p.parentElement) {
        if (SKIP_TAGS.has(p.tagName) || p.classList.contains('term') || p.id === 'floattip') return NodeFilter.FILTER_REJECT;
      }
      return CHECKER_RE.test(n.data) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT;
    },
  });
  const hits = [];
  while (walker.nextNode()) hits.push(walker.currentNode);
  for (let node of hits) {
    let m;
    while (node && (m = CHECKER_RE.exec(node.data))) {
      const word = node.splitText(m.index);
      node = word.splitText(m[0].length);
      const inButton = word.parentElement.closest('button, a, label');
      const term = el('span', { class: 'term', tabindex: inButton ? null : '0', 'aria-describedby': 'floattip' });
      word.replaceWith(term);
      term.append(word);
    }
  }
}

// One popup for every term, placed by script so no scrolling panel clips it.
function setupTermTip() {
  const tip = el('div', { id: 'floattip', class: 'floattip', role: 'tooltip', text: CHECKER_TIP });
  document.body.append(tip);
  let current = null;
  const show = (term) => {
    current = term;
    tip.textContent = term.dataset.tip || CHECKER_TIP;
    (term.closest('dialog') || document.body).append(tip);
    const r = term.getBoundingClientRect();
    const w = Math.min(320, innerWidth - 16);
    tip.style.width = w + 'px';
    const left = Math.max(8, Math.min(r.left + r.width / 2 - w / 2, innerWidth - w - 8));
    tip.style.left = left + 'px';
    tip.style.setProperty('--arrow', (r.left + r.width / 2 - left) + 'px');
    const below = r.bottom + 10 + tip.offsetHeight < innerHeight;
    tip.classList.toggle('above', !below);
    tip.style.top = (below ? r.bottom + 10 : r.top - 10 - tip.offsetHeight) + 'px';
    tip.classList.add('on');
  };
  const hide = (term) => { if (current === term) { current = null; tip.classList.remove('on'); } };
  for (const [ev, fn] of [['mouseover', show], ['focusin', show], ['mouseout', hide], ['focusout', hide]]) {
    document.addEventListener(ev, (e) => {
      const term = e.target.closest?.('.term');
      if (!term) return;
      if ((ev === 'mouseout') && term.contains(e.relatedTarget)) return;
      fn(term);
    });
  }
  addEventListener('scroll', () => { if (current) hide(current); }, true);
  markCheckers(document.body);
  new MutationObserver((list) => {
    for (const m of list) for (const n of m.addedNodes) {
      if (n.nodeType === 1 && n.id !== 'floattip') markCheckers(n);
      else if (n.nodeType === 3 && n.parentElement) markCheckers(n.parentElement);
    }
  }).observe(document.body, { childList: true, subtree: true });
}

async function boot() {
  setupTermTip();
  $('controls').addEventListener('submit', start);
  $('controls').addEventListener('change', syncControls);
  $('about-open').addEventListener('click', () => $('about').showModal());
  try {
    const res = await fetch(`${API}/api/config`);
    S.config = await res.json();
    for (const s of S.config.steps) S.planned.set(s.n, s);
  } catch (err) {
    $('now').textContent = 'Cannot reach the demo server: ' + err.message;
    $('now').className = 'now bad';
    $('run').disabled = true;
    return;
  }
  buildRows();
  pickDefaultMode();
  syncControls();
  renderAll();
  // A reload mid-run reattaches: the server replays the run's events.
  let saved = null;
  try { saved = JSON.parse(sessionStorage.getItem('run') || 'null'); } catch { /* ignore */ }
  if (saved?.id) {
    S.runId = saved.id; S.mode = saved.mode || 'simulated'; S.fac = saved.fac || null; S.running = true;
    S.scenario = saved.scenario || 'approve';
    const sc = document.querySelector(`#scenario input[value="${S.scenario}"]`);
    if (sc) sc.checked = true;
    syncControls(); renderAll();
    listen(saved.id);
  }
  loadHistory(false);
}

boot();
