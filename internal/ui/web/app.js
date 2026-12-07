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
  refused: 'declined', failed: 'failed', skipped: 'not reached',
};
const USDC = '0x036cbd53842c5426634e7929541ec2318f3dcf7e';
const PAYMENT_LINE = 'classical (secp256k1). A post-quantum payer is next.';

const $ = (id) => document.getElementById(id);
// API origin: empty means this page's own server; the static build points it
// at the demo server (see tools/site).
const API = (document.querySelector('meta[name="api-base"]')?.content || '').replace(/\/$/, '');
const S = {
  config: null, planned: new Map(), steps: new Map(), prev: new Map(),
  selected: null, follow: true, runId: null, es: null, running: false,
  done: null, error: null, mode: 'simulated', fac: null, current: null, msgOpen: false,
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
  const ol = $('steps');
  ol.replaceChildren();
  for (const n of S.planned.keys()) {
    const btn = el('button', { type: 'button', class: 'step', 'data-n': n, onclick: () => select(n, true) });
    ol.append(el('li', {}, btn));
  }
  ol.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const cur = Number(document.activeElement?.dataset?.n);
    if (!cur) return;
    const next = Math.max(1, Math.min(S.planned.size, cur + (e.key === 'ArrowDown' ? 1 : -1)));
    e.preventDefault();
    select(next, true);
    ol.querySelector(`[data-n="${next}"]`).focus();
  });
}

function renderRow(n) {
  const s = stepOf(n);
  const btn = $('steps').querySelector(`[data-n="${n}"]`);
  if (!btn || !s) return;
  btn.dataset.state = s.state;
  btn.setAttribute('aria-current', S.selected === n ? 'true' : 'false');
  const ours = s.tag === 'our design' ? el('b', { class: 'tag ours', title: 'Our design: not in a spec', text: 'ours' }) : null;
  const what = el('span', { class: 'what' },
    el('span', { class: 'title' }, titleOf(s), ours),
    el('span', { class: 'sub', text: explainOf(s) }));
  const state = el('span', { class: 'state', 'data-state': s.state, text: STATE_TEXT[s.state] || s.state });
  btn.replaceChildren(el('span', { class: 'n', text: String(n) }), what, state, bytes(n, s));
  btn.setAttribute('aria-label', `Step ${n}: ${titleOf(s)}. ${STATE_TEXT[s.state] || s.state}.`);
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
  box.append(el('span', { class: 'num' }, el('span', { text: req ? kb(req) : '—' }), el('span', { text: kb(res) })));
  return box;
}

function renderAll() {
  for (const n of S.planned.keys()) renderRow(n);
  renderParties();
  renderNow();
  renderDetail();
  renderFoot();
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
  ['Who pays?', 'a wallet address', 'the wallet, plus the agent: its key vouched for by its agent provider. Nothing ties the wallet to the agent.'],
  ['On whose behalf?', 'unknown', 'a person, pseudonymous, via their person server'],
  ['Did a person allow this purchase?', 'unknown: whoever holds the wallet key can pay', 'a signed approval of this exact offer'],
  ['Same caller as before?', 'only if the same wallet is reused; a new wallet is free', 'agent and person ids persist; every request is signed'],
  ['Evidence if disputed', 'a transfer on chain', 'approval, signed request and payment, provably linked'],
];

function renderKnows() {
  const f = knowsFacts();
  if (!f.payer || !f.agent || !f.jti) {
    $('knows-table').tBodies[0].replaceChildren(...KNOWS_GENERAL.map(([q, a, b]) => el('tr', {},
      el('th', { scope: 'row', text: q }),
      el('td', { 'data-l': 'x402 alone' }, a.startsWith('unknown') ? [el('span', { class: 'no', text: 'unknown' }), a.slice(7)] : a),
      el('td', { class: 'plus', 'data-l': 'x402 + AAuth', text: b }))));
    $('knows-sub').textContent = 'x402 alone proves a wallet paid. AAuth adds who is paying, for whom, and that a person approved this exact offer. A run fills in its real values.';
    return;
  }
  const v = (x, fallback) => (x ? el('code', { text: x }) : el('span', { class: 'tbd', text: fallback }));
  const usdc = f.amount ? human(USDC, f.amount) : '';
  const txLabel = simulated() ? 'made-up tx ' : 'tx ';
  const rows = [
    ['Who pays?',
      [ 'wallet ', v(mid(f.payer), 'a wallet address') ],
      [ 'wallet ', v(mid(f.payer), 'address'), ' and agent ', v(f.agent, 'its id'), ', key vouched for by its agent provider', f.agentAlg ? ` (${f.agentAlg})` : '', '. ', el('span', { class: 'tbd', text: 'Nothing ties the wallet to the agent.' }) ]],
    ['On whose behalf?',
      [ el('span', { class: 'no', text: 'unknown' }) ],
      [ 'a person, pseudonymous id ', v(mid(f.person, 8, 4), 'from the person server'), ', via their person server' ]],
    ['Did a person allow this purchase?',
      [ el('span', { class: 'no', text: 'unknown' }), ': whoever holds the wallet key can pay' ],
      [ 'signed approval ', v(mid(f.jti, 6, 4), 'id'), ' of this exact offer', usdc ? `: ${usdc} to ` : '', f.payto ? el('code', { text: mid(f.payto) }) : '', f.approvalAlg ? ` (${f.approvalAlg})` : '' ]],
    ['Same caller as before?',
      [ 'only if the same wallet is reused; a new wallet is free' ],
      [ 'agent and person ids persist; every request is signed with the agent’s key. ', el('span', { class: 'tbd', text: 'This demo starts every run with fresh parties, so here they change.' }) ]],
    ['Evidence if disputed',
      [ 'a transfer on chain', f.tx ? [ ': ', txLabel, el('code', { text: mid(f.tx, 8, 4) }) ] : '' ],
      [ 'approval → nonce ', v(mid(f.nonce, 8, 4), 'derived from it'), ' → ', f.tx ? [ txLabel, el('code', { text: mid(f.tx, 8, 4) }) ] : 'the transfer', ': provably linked' ]],
  ];
  $('knows-table').tBodies[0].replaceChildren(...rows.map(([q, a, b]) =>
    el('tr', {}, el('th', { scope: 'row', text: q }), el('td', { 'data-l': 'x402 alone' }, a), el('td', { class: 'plus', 'data-l': 'x402 + AAuth' }, b))));
  $('knows-sub').textContent = f.tx
    ? `From this run. x402 alone proves a wallet paid; AAuth adds who is paying, for whom, and that a person approved this exact offer.${simulated() ? ' Simulated: the transaction is made up.' : ''}`
    : 'x402 alone proves a wallet paid. AAuth adds who is paying, for whom, and that a person approved this exact offer. Run a purchase to fill in real values.';
}

// ---------- parties and status line ----------

function renderParties() {
  const s = S.current ? stepOf(S.current) : null;
  for (const li of $('parties').querySelectorAll('li')) {
    li.classList.toggle('from', !!s && li.dataset.party === s.from);
    li.classList.toggle('to', !!s && li.dataset.party === s.to && s.to !== s.from);
    if (li.dataset.party === 'facilitator' || li.dataset.party === 'chain') li.lastChild.textContent = partyName(li.dataset.party);
  }
}

function renderNow() {
  const now = $('now');
  now.className = 'now';
  const waiting = S.steps.get(5)?.state === 'waiting';
  if (S.error) {
    now.classList.add('bad');
    now.replaceChildren('Stopped: ' + S.error, S.errorLink ? ' · ' : '',
      S.errorLink ? el('a', { href: S.errorLink, target: '_blank', rel: 'noopener', text: 'the payment went through: see the transaction' }) : '');
    return;
  }
  if (waiting) { now.classList.add('attention'); now.textContent = 'Your turn: approve or decline (step 5).'; return; }
  if (S.done) {
    const r = S.done.report;
    now.textContent = !S.done.paid
      ? `Ended: ${S.done.reason || 'nothing was paid'}`
      : simulated()
        ? `Done · simulated: nothing settled on chain · checker: off-chain checks ${r ? r.off_chain : 'n/a'}, chain made up`
        : `Done · paid on Base Sepolia · checker: ${r ? r.overall : 'n/a'}`;
    if (!S.done.paid || (r && shownOutcome(r) !== 'verified')) now.classList.add('bad');
    return;
  }
  if (S.running && S.current) {
    const s = stepOf(S.current);
    now.textContent = `Step ${s.n} · ${partyName(s.from)} → ${partyName(s.to)} · ${titleOf(s)}`;
    return;
  }
  now.textContent = S.running ? 'Starting…' : 'Ready.';
}

// ---------- detail panel ----------

function select(n, byUser) {
  if (byUser) S.follow = false;
  S.selected = n;
  for (const k of S.planned.keys()) renderRow(k);
  renderDetail();
}

function renderDetail() {
  const d = $('detail');
  d.replaceChildren();
  if (!S.selected) { d.append(emptyState()); return; }
  const s = stepOf(S.selected);
  const ours = s.tag === 'our design';
  d.append(
    el('p', { class: 'eyebrow' }, `Step ${s.n} · ${partyName(s.from)} → ${partyName(s.to)} · `, STATE_TEXT[s.state] || s.state),
    el('h2', {}, titleOf(s), el('b', { class: ours ? 'tag ours' : 'tag std', text: ours ? 'our design' : 'standard' })),
  );
  if (s.n === 5 && s.state === 'waiting' && s.purchase) d.append(approvalBox(s.purchase));
  d.append(el('p', { class: 'lead', text: explainOf(s) }));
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
  if (s.req_bytes) facts.push(['request headers', s.req_bytes.toLocaleString() + ' B']);
  if (s.res_bytes) facts.push(['response headers', s.res_bytes.toLocaleString() + ' B']);
  const big = Object.entries(s.largest || {}).sort((a, b) => b[1] - a[1])[0];
  if (big) facts.push(['largest', `${big[0]} ${big[1].toLocaleString()} B`]);
  if (facts.length) d.append(el('ul', { class: 'facts' }, facts.map(([k, v]) => el('li', {}, k + ' ', el('b', { text: String(v) })))));
  if (s.message) d.append(messageBlock(s));
  if (s.n === 11 && S.done) d.append(resultBlock(S.done));
  if (s.n === 11 && S.done?.paid) d.append(el('p', {}, el('a', { href: '#knows-title', text: 'What the seller knows: x402 alone vs x402 + AAuth ↓' })));
  for (const a of s.artifacts || []) d.append(artifactBlock(a));
  d.append(el('p', { class: 'spec' }, 'Source: ', s.spec));
}

function emptyState() {
  return el('div', { class: 'empty' },
    el('h2', { text: 'Press Run' }),
    el('ol', {},
      el('li', { text: 'At step 5 you approve the purchase.' }),
      el('li', { text: 'Click a step for its message, tokens and signatures.' }),
      el('li', { text: 'Bars: header bytes. Post-quantum signatures cross default proxy limits.' })));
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
const CHAIN_SOURCE = {
  rpc: 'chain receipt re-fetched from Base Sepolia',
  package: 'chain receipt from the evidence, not re-fetched',
  simulated: 'chain part made up (simulated), overall: indeterminate',
};

function resultBlock(done) {
  const r = done.report;
  const box = el('div', {});
  if (!r) return box;
  const ok = shownOutcome(r) === 'verified';
  const note = `${r.results.length} checks` + (r.simulated ? ' · off-chain only' : '') + (CHAIN_SOURCE[r.chain_source] ? ` · ${CHAIN_SOURCE[r.chain_source]}` : '');
  box.append(el('div', { class: 'result ' + (ok ? 'ok' : 'bad') }, el('span', { class: 'big', text: shownOutcome(r) }),
    el('span', { class: 'note', text: note })));
  const pq = r.horizon.filter((h) => h.class === 'post-quantum').length;
  const classical = r.horizon.filter((h) => h.class !== 'post-quantum').map((h) => h.artifact);
  box.append(el('p', { class: 'pqline' },
    el('b', { class: 'cls pq', text: `post-quantum: ${pq} of ${r.horizon.length} signatures` }),
    classical.length ? el('span', { class: 'cls classical', text: ` · classical: ${classical.join(', ')}` }) : null));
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
  if (r.horizon.some((h) => h.artifact === 'payment')) box.append(el('p', { class: 'note', text: 'Payment: ' + PAYMENT_LINE }));
  return box;
}

function renderFoot() {
  const x = $('exports');
  x.replaceChildren();
  if (S.done?.paid && S.runId) {
    x.append('Export: ',
      el('a', { href: `${API}/api/runs/${S.runId}/evidence.json`, download: 'evidence.json', text: 'evidence.json' }),
      el('a', { href: `${API}/api/runs/${S.runId}/checker.json`, download: 'checker.json', text: 'checker.json' }));
    if (S.done.explorer) x.append(el('a', { href: S.done.explorer, target: '_blank', rel: 'noopener', text: 'transaction' }));
  }
  $('foot-mode').textContent = simulated() ? 'Simulated: nothing reaches the chain.' : '';
}

// ---------- run ----------

function controls() {
  const f = $('controls');
  const v = f.mode.value;
  return {
    mode: v === 'simulated' ? 'simulated' : 'live',
    fac: v === 'live-hosted' ? 'hosted' : v === 'live' ? 'self' : null,
    preset: PRESETS[f.preset.value], passcode: $('passcode').value,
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
  if (!S.running) { S.mode = mode; S.fac = fac; }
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
  } else hint = 'Simulated: a stub facilitator makes up the settlement; nothing reaches the chain.';
  $('mode-hint').textContent = hint;
  renderParties();
  $('run').disabled = S.running;
  // Offered live options only; when today's cap is used up, none.
  const offered = { live: facs.includes('self'), 'live-hosted': facs.includes('hosted') };
  // Where anyone may pay through x402.org, that is the only mode shown.
  // Once today's cap is used up, Simulated comes back so the page can still run.
  const onlyHosted = offered['live-hosted'] && !S.config?.live_passcode_required && left !== 0;
  for (const i of $('controls').querySelectorAll('input')) {
    if (i.name !== 'mode') { i.disabled = S.running; continue; }
    const shown = i.value === 'simulated' ? !onlyHosted : offered[i.value];
    i.closest('label').hidden = !shown;
    i.disabled = S.running || !shown || (i.value !== 'simulated' && left === 0);
  }
  $('mode').hidden = [...$('mode').querySelectorAll('label')].filter((l) => !l.hidden).length < 2;
  renderFoot();
}

async function start(e) {
  e.preventDefault();
  if (S.running) return;
  const { mode, fac, preset, passcode } = controls();
  if (mode === 'live' && fac === 'self' && !confirm('Live run on Base Sepolia: spends 0.001 test USDC and facilitator gas. Continue?')) return;
  await run(mode, fac, preset, passcode);
}

async function run(mode, fac, preset, passcode) {
  // keep the last run's sizes for comparison
  if (S.steps.size) {
    S.prev = new Map([...S.steps].filter(([, s]) => s.req_bytes || s.res_bytes).map(([n, s]) => [n, { req: s.req_bytes || 0, res: s.res_bytes || 0 }]));
  }
  S.steps = new Map(); S.done = null; S.error = null; S.errorLink = null; S.current = null; S.follow = true; S.selected = null;
  S.running = true; S.mode = mode; S.fac = fac;
  syncControls(); renderAll();
  try {
    const res = await fetch(`${API}/api/run`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode, facilitator: fac || '', token_alg: preset.token_alg, request_alg: preset.request_alg, passcode }),
    });
    const body = await res.json().catch(() => ({}));
    if (res.status !== 201) throw new Error(body.error || `server answered ${res.status}`);
    S.runId = body.id;
    sessionStorage.setItem('run', JSON.stringify({ id: body.id, mode, fac }));
    listen(body.id);
  } catch (err) {
    stop(err.message);
  }
}

function listen(id) {
  const es = new EventSource(`${API}/api/runs/${id}/events`);
  S.es = es;
  es.addEventListener('step', (e) => {
    const s = { ...S.planned.get(JSON.parse(e.data).n), ...JSON.parse(e.data) };
    S.steps.set(s.n, s);
    S.current = s.n;
    if (S.follow) S.selected = s.n;
    if (s.n === 5 && s.state === 'waiting') { S.selected = 5; S.follow = true; }
    renderAll();
    if (s.n === 5 && s.state === 'waiting') $('detail').querySelector('.approval .primary')?.focus();
  });
  es.addEventListener('done', (e) => {
    S.done = JSON.parse(e.data);
    es.close();
    finishRun();
    S.selected = S.done.paid ? 11 : (S.steps.has(5) ? 5 : S.selected);
    renderAll();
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

function finishRun() {
  sessionStorage.removeItem('run');
  for (const [n, p] of S.planned) {
    const s = S.steps.get(n);
    if (!s || s.state === 'pending' || s.state === 'waiting') S.steps.set(n, { ...p, ...(s || {}), state: 'skipped' });
  }
  S.running = false;
  S.current = null;
  syncControls();
  if (S.mode === 'live') refreshConfig().then(() => { if (!S.running) syncControls(); });
}

function stop(msg) {
  S.error = msg;
  finishRun();
  renderAll();
}

async function decide(yes) {
  for (const b of $('detail').querySelectorAll('.approval button')) b.disabled = true;
  try {
    const res = await fetch(`${API}/api/runs/${S.runId}/approval`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ approve: yes }),
    });
    if (res.status !== 204) throw new Error((await res.json().catch(() => ({}))).error || `server answered ${res.status}`);
    const s5 = S.steps.get(5);
    if (s5) S.steps.set(5, { ...s5, state: yes ? 'pending' : 'refused' });
    renderAll();
  } catch (err) {
    for (const b of $('detail').querySelectorAll('.approval button')) b.disabled = false;
    $('now').textContent = 'Could not send the decision: ' + err.message;
  }
}

// ---------- boot ----------

async function boot() {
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
    syncControls(); renderAll();
    listen(saved.id);
  }
}

boot();
