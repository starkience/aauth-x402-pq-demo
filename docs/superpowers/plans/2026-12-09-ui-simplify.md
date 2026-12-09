# Demo UI simplified for newcomers: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restructure the demo page into intro, three scenarios, four beats, a result line and "Why both?", with post-quantum, live transactions and raw messages one click away.

**Architecture:** Page-only change in `internal/ui/web/` (`index.html`, `app.js`, `app.css`). The server, API and step events stay as they are; `app.js` groups the existing 11 steps into the 4 beats (`PHASES`). One Go test file guards the page structure and the copy rules.

**Tech Stack:** Go 1.x `embed` server, plain HTML/CSS/JS, no build step.

**Spec:** `docs/superpowers/specs/2026-12-09-ui-simplify-design.md`

## Global Constraints

- No framework, no npm, no external fonts or hosts; `TestPageServed` offline URL check stays.
- All wire data rendered with `textContent` (existing `el()` helper); nothing from the wire becomes HTML.
- Copy: groups' terms (Agent, Seller, Wallet, Facilitator, Principal, Pairwise Identifier, Evidence Record; person, person server, agent token, resource token, auth token), each glossed once on hover; no WG or RFP names on the page.
- Copy passes `x402-second-brain/skills/no-ai-slop/SKILL.md`: no banned words, no "not X, it's Y", no colon reveals, no em dashes (U+2014) in page copy, active voice, concrete values.
- Public site shows only Live (x402.org); local runs keep Simulated, Live: x402.org, Live: our facilitator (with its confirm dialog).
- Default signature preset unchanged (`everywhere`).

## Review Focus

1. A reload mid-run (sessionStorage reattach) must land in the right beat, with the approval box in beat ③ if step 5 is waiting.
2. Replaying a `policy` or `over-limit` run from history must not tick a scenario radio and beat ③ must use the spending-rule label.
3. A run that settled but errored on the receipt must show the transaction link in the result line.
4. Simulated runs must never show a Basescan link and must say "(simulated, nothing on chain)".
5. Approve/Decline buttons must still disable while the decision is in flight and re-enable on error.

Items 1-5 are browser behaviours with no JS test harness in this repo; Task 4 checks each by hand on localhost.

---

### Task 1: Page structure and copy guard

**Files:**
- Modify: `internal/ui/web/index.html`
- Modify: `internal/ui/web_test.go`

**Interfaces:**
- Produces (ids used by Task 2): `controls` (form), `scenario` (3 radios: `approve`, `decline`, `cheat`), `run`, `run-options` (contains `mode` fieldset, `passcode-field`, `mode-hint`), `now`, `beats` (empty `<ol>`), `result`, `knows-table`, `pq` (`<details>` holding `preset` fieldset with `form="controls"`, `sizes`), `txlog` (`<details>`, `txbody`), `about`, `about-open`, `detail` (shared panel, initially outside any beat, `hidden`).

- [ ] **Step 1: Write the failing test** in `web_test.go`: extend `TestPageServed` id list to `id="run"`, `id="beats"`, `id="result"`, `id="detail"`, `id="pq"`, `value="live-hosted"`; assert `id="lanes"`, `value="policy"`, `value="over-limit"` are absent. Add `TestPageCopy`: in `index.html`, no U+2014, none of `delve foster leverage utilize facilitate empower streamline robust cutting-edge game changer tapestry realm beacon multifaceted meticulous intricate paramount transformative elevate embark supercharge harness ever-evolving` (case-insensitive, word match), and no `Identity WG`/`RFP`.
- [ ] **Step 2: Run** `go test ./internal/ui -run 'TestPage'` . Expected: FAIL (missing ids, lanes present).
- [ ] **Step 3: Rewrite `index.html`** to the spec's page order: intro (title, one sentence, two definition lines for x402 and AAuth), scenarios, Run button with `run-options` under it, About and GitHub links, `now`, `beats`, `result`, "Why both?" table (`knows-table`), `pq` details (status note, preset fieldset, size chart, legend), `txlog` details, footer exports, About dialog (trimmed Setup). Glossed terms are `<span class="term" tabindex="0" data-tip="...">`.
- [ ] **Step 4: Run** `go test ./internal/ui -run 'TestPage'`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(ui): newcomer page structure, copy guard test`.

### Task 2: Beats, approval, result line

**Files:**
- Modify: `internal/ui/web/app.js`

**Interfaces:**
- Consumes: Task 1 ids.
- Produces: `BEATS` (replaces `PHASES`: `{n, title, tag, steps, say}`), `beatOf(stepN) -> beat`, `renderBeats()`, `renderResult()`, `term(word, tip) -> HTMLElement`.

- [ ] **Step 1: Beats.** `BEATS` = ① "The Agent asks" steps 1-3 tag `AAuth`; ② "402: pay, and who are you?" step 4 tag `x402 + AAuth`; ③ "You approve" steps 5-6 tag `AAuth`; ④ "Pay and deliver" steps 7-10 tag `x402, tied to ③`. Sentences from the spec table, with scenario variants (`decline` ③, `cheat` ④, `policy`/`over-limit` ③ from `SCENARIO_LABEL`). Beat state: waiting (no step started), running, done (all done), stopped (any refused/failed); current beat gets `aria-current`.
- [ ] **Step 2: Real messages.** Each beat holds `<details class="real">` "Show the real messages" listing its steps as rows (`From → To: label`, state, ours tag). Clicking a row sets `S.selected` and moves the shared `#detail` panel into that beat's details (`renderDetail` unchanged otherwise). Remove lane rendering (`renderParties`, `LANE`, `lanes` DOM).
- [ ] **Step 3: Approval in beat ③.** When step 5 is `waiting`, render `approvalBox` into beat ③ (open, focused); `decide()` queries buttons there, not in `#detail`.
- [ ] **Step 4: Result line.** `renderResult()` per spec: from `S.done.report` via `shownOutcome`; texts "Paid 0.001 test USDC. Approval and payment verified." / "Paid 0.001 test USDC. Verification incomplete: see details." / suffix " (simulated, nothing on chain)" / "Declined: nothing was paid." / "Refused: the payment didn't match your approval. Nothing was paid." / spending-rule refusal uses `S.done.reason`; `S.errorLink` gives the tx link on receipt errors. A `<details>` "Details" holds `renderRunSum` content, `resultBlock`, exports. Step 11 is not a beat.
- [ ] **Step 5: Opening state and history.** `boot()` calls `loadHistory(false)`. `SCENARIO_NAME` becomes a static map including `policy: 'Spending rule approves'`, `'over-limit': 'Over spending limit'`; `replay()` ticks a radio only if it exists.
- [ ] **Step 6: Terms.** Tooltip text = `term.dataset.tip || CHECKER_TIP`. `KNOWS_GENERAL` and per-run rows use `term()` for Principal, Pairwise Identifier, Wallet, Evidence Record on first use. `SCENARIO_HINT` rewritten in plain words for the 3 scenarios.
- [ ] **Step 7: Run** `go test ./internal/ui` and `node --check internal/ui/web/app.js`. Expected: PASS, no syntax error.
- [ ] **Step 8: Commit** `feat(ui): four beats, approval in beat 3, result line`.

### Task 3: Styles

**Files:**
- Modify: `internal/ui/web/app.css`

- [ ] **Step 1:** Styles for intro, `run-options` (small, muted), beats (four columns on wide screens, stacked under 760px; tag chips use existing `aauth`/`x402`/`both` colours; states), result line (ok/bad), details summaries. Delete rules for `.lanes`, `.seq-top .keys`, `.mark` lane geometry once unused. Keep palette and fonts.
- [ ] **Step 2: Run** `go test ./internal/ui`. Expected: PASS.
- [ ] **Step 3: Commit** `style(ui): minimal layout for beats and sections`.

### Task 4: Verify on localhost

- [ ] **Step 1:** `go test ./...` → all PASS.
- [ ] **Step 2:** `go run ./cmd/ui` (127.0.0.1:8402, Simulated without `.env`). Check by hand: clean opening state; approve, decline, cheat runs; Review Focus 1-5; post-quantum and transactions closed by default.
- [ ] **Step 3:** Read every visible string against no-ai-slop `eval.md`; fix and re-run tests.
- [ ] **Step 4: Commit** fixes; push to `main` (allowed for this repo). Deploy only on Victor's go.
