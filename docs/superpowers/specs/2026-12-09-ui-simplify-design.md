# Demo UI, simplified for newcomers: design (2026-12-09)

Supersedes the page layout in `2026-12-06-ui-design.md` (already marked superseded). Server, API, run flow and step events are unchanged.

## Intent

The page is for people who don't know AAuth, or don't know x402, or know one and not how the two connect. After one visit they can explain:

1. **x402 basics.** The seller answers `402 Payment Required` with a price; the buyer signs a payment; a facilitator settles it on chain; the seller delivers.
2. **AAuth basics.** The agent proves who it is (every request is signed with its key); the person's server vouches for the person and gives a signed approval.
3. **How they connect.** One 402 asks for both; approval comes first; the payment is tied to that approval, so one approval pays once.
4. **Why.** With x402 alone the seller knows it was paid, but not for whom or whether a person agreed. AAuth adds both.

Post-quantum stays on the page, as a secondary section (Victor, 2026-12-09).

## Goals

- The four points above are readable without opening anything: one intro, four beats, one "why" table.
- Minimalistic and easy to understand (Victor): few words per element, few controls, one thing to click first.
- Every technical detail that exists today stays reachable (raw tokens, headers, bytes, standard vs ours, checker), one click away.

## Non-goals

- Backend or protocol changes. No new run modes (no x402-only or AAuth-only run).
- Changing algorithms or defaults because of AAuth PR #23 (still open). Handled separately (README note).
- New visual identity. Keep the current palette, fonts and the AAuth / x402 / both colour keys.

## Anti-goals (a failure even if it works)

- Marketing copy, hero gradients, card dashboards.
- Losing accuracy: what is ours must still be labelled ours (in the details and About); nothing may claim the payment is post-quantum.
- A newcomer has to pick an algorithm, a mode or read a token before they see the story.
- New dependencies, a build step, external fonts or hosts (the CSP and `TestPageServed` offline rule stay).

## Constraints

- Plain HTML/CSS/JS in `internal/ui/web/` (`index.html`, `app.js`, `app.css`), embedded by Go. No framework.
- Same API: `/api/config`, `/api/run`, events, `/approval`, history and replay, exports.
- Public site (Vercel page + Railway API) runs Live through x402.org only; local runs still offer Simulated.
- Tests in `internal/ui/*_test.go` that check page ids are updated with the page, not weakened.

## Approaches considered

- **A. One page, story first (picked by Victor).** Intro, run, four beats, "why both", then post-quantum and About collapsed. No backend change: the page groups the existing 11 steps into 4 beats (`PHASES` in `app.js` already does).
- B. Guided chapters (x402 alone, AAuth alone, together). Teaches each protocol separately, but needs x402-only and AAuth-only runs the backend doesn't have; about twice the work.
- C. Explainer tab + run tab + post-quantum tab. Cheapest, but splits the explanation from the run, and newcomers skip text-only tabs.

B's "each protocol on its own" is folded into A: each beat says which protocol speaks and what it does by itself.

## Design

### Page order

```
AAuth × x402
An AI agent buys something. You approve the exact price. Then it pays.
  x402  = payments over HTTP: "402 Payment Required", then pay.
  AAuth = who the agent is, and proof that you agreed.

Scenario: (•) You approve  ( ) You decline  ( ) Payment doesn't match
[ Run purchase ]                          Live on Base Sepolia · About · GitHub

 ① The agent asks        ② "Pay, and who are you?"   ③ You approve        ④ Pay and deliver
   AAuth                    x402 + AAuth                AAuth                 x402, tied to ③
   one plain sentence       one plain sentence          approve/decline box   one plain sentence
   ▸ Show the real messages (per beat)

Result: one line (paid / refused / declined) + transaction link when live

Why both?
  The seller asks                 x402 alone          x402 + AAuth
  Who is the agent acting for?    unknown             a person, under a per-seller ID
  Did a person agree to this?     unknown             a signed approval of this exact price
  If disputed, what's the proof?  a transfer on chain the approval and the payment, linked

▸ Post-quantum (collapsed)
▸ Latest live transactions (collapsed)
About (dialog, as today, trimmed)
```

### Opening state (Victor, 2026-12-09: option A)

- The page opens clean: no automatic replay of the latest run (drop `loadHistory(true)` auto-replay; keep loading the history list). Beats show "waiting", "Why both?" shows the general rows, Run purchase is the one thing to click. Past runs stay replayable from the collapsed "Latest live transactions" section.

### Intro

- Title plus one sentence plus two definition lines (x402, AAuth). Nothing else above the run button.

### Controls

- Visible: scenario (3 options) and **Run purchase**.
- Scenarios kept: `approve`, `decline`, `cheat` (label "Payment doesn't match"). `policy` and `over-limit` leave the page; the backend keeps them.
- Scenario hint: one short sentence under the choice, plain words (rewrite `SCENARIO_HINT`).
- Mode: on the public site there is only Live (x402.org), shown as a small status line ("Live on Base Sepolia, test USDC"), not a control. Locally, Simulated/Live stays as a small toggle next to that line. Passcode field unchanged where required.
- Signatures choice moves into the Post-quantum section.

### The four beats

Reuse `PHASES` (steps 1-3, 4, 5-6, 7-10) with new titles and one plain sentence each. Step 11 (checker) moves to the result line and the details.

| Beat | Steps | Tag | Sentence (draft, builder may polish) |
|---|---|---|---|
| ① The agent asks | 1-3 | AAuth | The agent signs its request with its own key, so the seller knows which agent is asking. Your person server vouches that it acts for a person. |
| ② "Pay, and who are you?" | 4 | x402 + AAuth | The seller answers 402: x402 gives the price, AAuth asks for your approval. Same response. |
| ③ You approve | 5-6 | AAuth | You see the exact item and price. Your yes becomes a signed approval, bound to this agent. |
| ④ Pay and deliver | 7-10 | x402, tied to ③ | The agent pays with x402. The payment carries a number derived from your approval, so one approval pays once. A facilitator settles it on chain; the seller delivers. |

- Each beat: number, title, tag chip, sentence, state (waiting / running / done / stopped). The current beat is highlighted.
- The approval box (approve / decline with the exact terms) lives inside beat ③ when the run waits for it.
- **Show the real messages** (per beat, closed by default): the beat's original steps with today's detail content (artifacts, headers, bytes, standard/ours tag, spec reference). This is where the 11 steps, the four-lane view and `detail` content live.
- Scenario variants change the beat's sentence and state (decline stops at ③; mismatch stops at ④ "refused before settlement").

### Result line

- One line after the beats: "Paid 0.001 test USDC. Approval and payment verified." with the Base Sepolia transaction link when live; or "Declined: nothing was paid." / "Refused: the payment didn't match your approval. Nothing was paid."
- Checker detail and exports (`evidence.json`, `checker.json`) behind a "details" link.

### Why both?

- Keep `KNOWS_GENERAL` and the per-run facts, three rows, in the groups' terms with a plain gloss (see Vocabulary): "Which Principal does the Agent act for?", "Did the Principal approve this purchase?", "Evidence Record if disputed".

### Post-quantum (collapsed `<details>`, closed by default)

- Opening line: "Every AAuth signature here can be post-quantum (ML-DSA). It makes headers bigger; the payment itself stays classical." Plus the existing status note (algorithms not decided; PR #23 link).
- Contains: the Signatures choice (Ed25519 / ML-DSA-65 tokens / ML-DSA-65 everywhere, default unchanged), the header-size chart with the nginx/HAProxy guides, the legend.

### About

- Keep the dialog. Keep "The spec", "Ours, not in a spec", "Header-size guides". Shorten "Setup".

### Vocabulary (Victor, 2026-12-09)

- **Use the groups' own terms**, each with a plain one-line gloss on hover (existing `.term` tooltip), first use only:
  - x402 side (x402 spec and x402 Identity WG glossary): Agent, Seller, Wallet, Facilitator, Principal, Pairwise Identifier, Evidence Record, payment requirements (`402`), payment payload, settlement.
  - AAuth side (AAuth Protocol): person, person server, agent token, resource token, auth token (shown as "approval (auth token)").
  - The human is "you" in the beats; the hover on "you" says "the person (AAuth) / Principal (x402): the human the Agent acts for".
- Glosses come from the definitions, shortened, not invented. Examples: Wallet "the key-holding software that signs the payment"; Facilitator "verifies the payment and settles it on chain for the Seller"; Pairwise Identifier "an ID for you that only this Seller sees".
- No WG or RFP name on the page (public repo rule); the terms stand on their own.
- **Writing:** every sentence on the page passes the no-ai-slop skill (`x402-second-brain/skills/no-ai-slop/SKILL.md`): no banned words, no binary contrasts ("not X, it's Y"), no colon reveals, no em dashes, no puffery, active voice, concrete facts (0.001 test USDC, Base Sepolia). Check the final copy against its `eval.md`.

### Edge cases (settled after the builder check)

- **Runs from removed scenarios** (`policy`, `over-limit`, from history or API clients): listed in the transactions table with a plain-text scenario name, replayable; no scenario radio is ticked during their replay. Beat ③ uses the existing `SCENARIO_LABEL` variants ("Your spending rule approves" / "checks the price"), so it never says "You approve" for them. The About bullet on the spending rule stays. (My call.)
- **Local mode control:** the public site shows only the Live status line. Locally, the existing three options (Simulated, Live: x402.org, Live: our facilitator with its confirm dialog) stay, but as a small "Run options" line under the Run button, not in the intro. (My call: the public audience never sees it, and removing the own-facilitator path is out of scope.)
- **Result line comes from the checker's result**, not from the scenario:
  - paid and checker `verified`: "Paid 0.001 test USDC. Approval and payment verified." + transaction link;
  - paid, checker `indeterminate` or `contradicted`, or the receipt could not be read: "Paid 0.001 test USDC. Verification incomplete: see details." + transaction link;
  - Simulated: same lines with "(simulated, nothing on chain)" and no link;
  - declined / over limit / refused: as listed above, "Nothing was paid."
  (My call.)

## Left to the builder

- Exact wording of sentences and hints within the above meaning; layout spacing and responsive behaviour.
- How the per-beat "Show the real messages" renders the existing step detail (inline list vs today's side panel moved under the beat).
- Whether the four-lane view survives inside the details or is dropped.
- Test updates: replace removed ids (`lanes` if dropped) with the new ones; keep the offline URL check.

## Calls I made (Victor to check)

- Drop the `policy` and `over-limit` scenarios from the page (backend keeps them).
- Checker (step 11) folds into the result line.
- Default signature choice unchanged (ML-DSA-65 everywhere) until PR #23 settles.
- Live transactions table becomes a collapsed section.

## Revision (2026-12-09, after first review)

Victor preferred the original lane diagram (Agent · Seller · person server · Facilitator, one arrow per message) over the four beat cards. The diagram is back with all ten arrows and the side detail panel. It is simplified rather than replaced: plain arrow labels, the four phases carry a title, a protocol tag and one plain sentence, durations and "ours" tags moved into the detail panel, and the technical content of a step sits behind "Show the real messages". Intro, three scenarios, result line, seller table, collapsed post-quantum and transactions, and glossed terms are kept.
