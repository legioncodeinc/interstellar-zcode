# Crew router keep-alive attempt log

Date: 2026-12-14
Branch: `legion/crew-router-keepalive-20261214`
Worktree: `/Users/marioaldayuz/GitHub/interstellar-zcode-crew-keepalive`
Base: `2478caec78c8115593aae4079fc82855f8178503`

## Scope

Owner requests carried into this candidate:

1. All inter-agent and inter-session communication uses the MCP route tool, with no regular-chat or direct-prompt exclusions.
2. Urgent STOP and correction traffic uses the priority `interruption` kind; true immediate model cancellation is not claimed.
3. One central MCP keep-alive capability observes and, where host support exists, rebinds idle sessions without creating target turns or messages.

The handoff brief at `.notes/crew-router-keepalive-brief.md` in the original checkout required this new branch and worktree. The uncommitted routing changes from `legion/minor-fixes` were carried into this isolated working tree without committing or changing `main`.

## Attempts and findings

| Attempt | Result | Change that followed |
|---|---|---|
| Inspect relay and ZCode app-control facilities | Found `ListSessions`, `ReadSession`, and `OpenSession` in the in-process app-control binding; no authorized stdio bridge was found | Implemented a narrow `probe`/`wake` adapter boundary with honest `hostControlUnavailable` default |
| Security gate on MCP-only routing | FAIL: routine mailbox exhaustion could reject STOP | Reserved 20 interruption slots per target and 200 global file slots, with hard caps |
| First combined test invocation | Setup failure: server could not resolve `src/keepalive.mjs` | Moved the module into the isolated router source tree and reran |
| Router plus keepalive behavior suite | 68 pass, 0 fail before the explicit global reserve regression | Added global capacity regression and final count became 69 |
| Secret scan | 3 findings, all high-entropy test idempotency keys | Renamed fixtures to the existing low-entropy key pattern and reran with no findings |
| Security recheck | FAIL: third-party adapter evidence text could enter MCP and health output | Strip adapter observations to state only, return fixed evidence codes, and add sentinel regression over both outputs |
| Repaired full suite | 70 pass, 0 fail | Submitted the exact tree for another full Security evaluation |

## Implemented controls

- `route`: all crew message kinds; priority interruption ordering; hard caps of 200 routine pending + 20 urgent pending per target, and 2000 routine files + 200 urgent files globally.
- `keepalive`: exact role/session or unambiguous all-crew selectors; at most 10 targets; 250 ms per-target and 1500 ms total budgets; `AbortSignal`; failure isolation; one wake attempt per stale target per invocation.
- `keepalive` results distinguish `connected`, `ordinaryIdle`, `staleBinding`, `rebound`, `hostControlUnavailable`, and `error`, with fixed non-secret evidence codes.
- Only `health/keepalive.json` is written for diagnostics, atomically with symlink guards. It is not reachability proof. No mailbox, hook delivery, direct send, prompt, timer, scheduler, or target LLM side effects.
- Plugin and root documentation no longer names regular chat as a messaging fallback.

## Verification evidence

- Full suite: `npm test --prefix ../interstellar-zcode-crew-keepalive/.zcode/crew-router` -> 72 tests, 72 pass, 0 fail.
- Source syntax: `node --check` over every `.zcode/crew-router/src/*.mjs` -> exit 0, no output.
- Formatting: `git -C ../interstellar-zcode-crew-keepalive diff --check` -> exit 0, no output.
- Secret scan: `gitleaks dir ../interstellar-zcode-crew-keepalive --no-banner --verbose --redact` -> `no leaks found`.
- Plugin manifest: ZCode bundled `plugins validate ../interstellar-zcode-crew-keepalive/plugins/interstellar-zcode` -> `Plugin manifest is valid`.

## Final gates and artifacts

Security: PASS on the final patched candidate, zero findings. Quality: PASS on the same candidate; its only warning was this stale checkpoint, now refreshed. The reviewable patch is present beside this log as `crew-router-keepalive.diff`; its SHA-256 is `4b585930a8f680f26077a82e56efafd265a56b867a02c5056339b8d8af9272fe`, byte-matched to `git diff --binary` and accepted by `git apply --check --reverse`.

## Explicitly not done

No live adapter or scheduler activation, no real-host stale-binding recovery proof, no commit, push, PR, installation, new dependency, credential access, external service call, or change to ZCode settings. The previous checkout remains uncommitted. This worktree contains the implementation candidate.
