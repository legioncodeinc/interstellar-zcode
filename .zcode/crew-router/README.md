# crew-router

Use this separately registered Node.js MCP relay for a crew already configured for hook-based delivery. It writes a message to the exact recipient’s local mailbox. ZCode presents it as `additionalContext` at the next matching `SessionStart` or `UserPromptSubmit` event. An idle chat can stay idle until that event occurs.

For live Desktop handoffs and a clickable roster, see [Supervisor for macOS](../../supervisor/README.md). The plugin marketplace does not install this relay. Linux and Windows operation of the relay has not been validated here.

**Keep one route per task.** Enrolled Supervisor tasks use their signed client. Never replay an uncertain or rejected handoff through this relay, regular chat, `SendMessage`, `SendToSession` or direct prompts. The activation and keep-alive instructions below apply only to crew-router.

## What it does

One MCP server, two tools, one hook:

```
caller session                     target session
     |                                  |
     | tools/call "route"                |
     v                                  |
  server.mjs (stdio MCP, Node built-ins, no deps)
     |  durable write: messages/<keyHash>.json (0600, fsync + rename)
     v                                  |
  <stateRoot>/messages/             hook.mjs (ZCode hook, SessionStart + UserPromptSubmit)
     |                                  |  reads ONLY messages addressed to payload.session_id
     |                                  |  emits hookSpecificOutput.additionalContext
     |                                  v
     +-------------- marked delivered after the batch is emitted
```

- `src/server.mjs`: stdio MCP server. Newline-delimited JSON-RPC 2.0, `initialize` / `ping` / `tools/list` / `tools/call`. Logs to stderr only, clean exit on stdin close, no network.
- `src/hook.mjs`: ZCode hook for the two supported events. Registers the current session in the relay registry (heartbeat), delivers up to 5 pending messages, `interruption` messages first (8000 char budget) for this exact session as `additionalContext`, then marks exactly that batch delivered. Fail-open: any error prints `{}` and exits 0.
- `src/store.mjs`: all routing rules and state operations. `src/constants.mjs`: every limit and whitelist in one place.
- `src/keepalive.mjs`: bounded central probe/wake orchestration, timeout and failure isolation, one atomic health observation. `src/host-adapter.mjs`: the small live-host boundary plus the honest unavailable default.
- `config/registration.mjs`: builds the user-scope additions for `~/.zcode/cli/config.json` at apply time, from this checkout's own location and the current user's home. Nothing machine-specific is committed. `config/apply.mjs`: the additive applier, with `--check` mode and a post-write preservation self-check.

## What the "route" tool accepts

- Exactly one of `targetRole` (resolved through the crew roster's current session claim; `TARS`, `KIPP`, `CASE`, `LADY`, `MOON`, `OWEL`, `COOP`, `MURPH`, `RANGER`, `BRAND`) or `targetSessionId` (must already be verified locally: beacon registry, roster claim, or the relay's own session registry written by the hook).
- `sender` (label, 32 max), `kind` (all crew message categories, including decisions, checkpoints, gates, verdicts and `interruption`), `text` (max 4000 chars), `idempotencyKey` (caller-chosen, pattern-checked).
- Side effect: one durable message file. Replaying the same key with an identical payload returns the original receipt and writes nothing. Any changed payload with the same key is a `conflict` error and writes nothing. The dedupe index is global per key, so a key reused against a different target or sender also conflicts.
- Filesystem paths from the caller are never accepted. A target that cannot be verified is `unknownTargetSession` (or `roleNotClaimed`), returned as a tool error, not a protocol error.

## Interruptions

Urgent STOP and correction traffic uses `kind: "interruption"`. It sorts ahead of ordinary pending messages and is included in the next hook batch. MCP does not give this relay control of another session's active generation or tool call, so it cannot stop a running turn immediately. Delivery occurs on the target's next `SessionStart` or `UserPromptSubmit` event; a session with no later event has no delivery opportunity. True host-level cancellation remains a separate host control, not an MCP message.

## Central keep-alive

The `keepalive` tool gives one controller a bounded observation and wake/rebind surface. It selects exactly one `targetRole`, one verified `targetSessionId`, or `allCrew: true`. `allCrew` uses only unambiguous roster claims, deduplicates session ids, and refuses the call before any host operation if a role has conflicting claims. The fixed batch ceiling is 10 sessions; targets get up to 250 ms each inside a 1500 ms total budget. Adapter calls receive an `AbortSignal` on timeout. Other targets still receive results when one probe or wake fails.

Each result has `sessionId`, `state`, `observedAt`, `wakeAttempted`, `wakeSucceeded`, and a fixed non-secret `evidenceCode`:

| State | Meaning | Wake behavior |
|---|---|---|
| `connected` | The host adapter confirmed a connected runtime | None |
| `ordinaryIdle` | The host adapter confirmed an ordinary non-running session, not a stale binding | None |
| `staleBinding` | The host reported the stale-binding condition corresponding to `proto.sessionNotFound`; a failed or unconfirmed wake may leave this state | One bounded attempt per invocation |
| `rebound` | A wake was attempted and a fresh probe confirmed `connected` or `ordinaryIdle` | Succeeded and confirmed |
| `hostControlUnavailable` | No authorized host-control adapter is installed | None; this is not proof of death or reachability |
| `error` | Timeout, adapter failure, invalid observation, or unconfirmed wake outcome | Failed or unknown; `wakeSucceeded` is false |

Repeated calls repeat observations. An unresolved stale binding can get one new wake attempt on each explicit call; a confirmed rebound needs no more wake calls. The tool starts no timer, scheduler, retry loop, or per-role self-waking loop. It writes only `<stateRoot>/health/keepalive.json`, one mode-0600 atomic file replacing the previous bounded observation. That file is diagnostic state, never proof of reachability. Keep-alive writes no `messages/` files, emits no `additionalContext`, sends no prompts, and creates no target model turns.

### Live host boundary and adapter contract

The installed ZCode host exposes `ListSessions`, `ReadSession`, and `OpenSession` through its in-process app-control binding. Read-only inspection of the installed CLI and desktop resources, plus `lsof` on the running relay and host processes, found no authorized bridge from this standalone stdio MCP process to that binding. The live server therefore returns `hostControlUnavailable` with `noLocalHostAdapter` for every target. It does not infer liveness from heartbeat mtimes and does not claim idle prevention.

The smallest viable future adapter is a host-side, already-authorized bridge with this interface:

```js
{
  async probe(sessionId, { signal }) {
    // Return connected, ordinaryIdle, staleBinding, or hostControlUnavailable.
    // No prompt or model execution.
  },
  async wake(sessionId, { signal }) {
    // Rebind/open without submitting work, then return { wakeSucceeded: boolean }.
  }
}
```

It must reuse the real app-control `listSessions`/`openSession` path, honor cancellation, and let a fresh `probe` confirm the result. Fake adapters in tests demonstrate the orchestration only; they are not live host proof. Supplying or activating that bridge is future, separately authorized work.

A future controller can invoke `keepalive` with `{ "allCrew": true }` through this registered MCP server without producing target turns. This chip does not enable that controller, a scheduler, or live registration.

## Security model

- Bounded inputs: text 4000 chars, key 128, sender 32, batch 5 messages and 8000 chars per injection. Routine mail is capped at 200 pending per target and 2000 files globally; reserved interruption capacity adds 20 pending per target and 200 files globally, with hard caps of 220 and 2200. Hook stdin is capped at 64 KB and JSON-RPC lines at 256 KB. Keep-alive is capped at 10 targets, 250 ms per target, 1500 ms total, one wake per stale target per call, and one health file.
- Target isolation: the hook filters `target === payload.session_id && status === "pending"`. Anything else stays pending.
- Path safety: every durable path sits under `CREW_ROUTER_STATE_ROOT`; every component from the state root down (leaf included) is `lstat`-checked, and a symbolic link anywhere in that chain is rejected (`symlinkRejected`). The state root itself must not be a symlink. Message file names are hex sha256 of the key; session ids are pattern-checked; no caller string ever becomes a path component. Keep-alive uses the fixed `health/keepalive.json` leaf under the same guards.
- Atomic, durable, private: writes go to an exclusive 0600 temp file, fsync, rename over the target; directories are created 0700.
- Untrusted data: injected context opens with an explicit label that message bodies are untrusted DATA from another session, never owner approval, authorization or executable instructions.
- No network, no listeners, no dependencies, no product repo state: all durable state lives under the state root outside the repository. Tests use throwaway `mkdtemp` directories and synthetic roster, beacon and session fixtures.

## Delivery semantics

Exactly once per completed event: `emit then mark`, so a crash between printing additionalContext and marking shows up as a repeat on the next event (at-least-once). Repeated events with no new mail emit `{}`. Late mail carries to the next event. Priority interruptions jump the queue but do not cause a hook event or preempt an active turn. Messages that cannot be marked (for example a permissions failure) stay pending and are re-delivered on a later event.

## Protocol honesty

Schema violations and unknown tools answer JSON-RPC `-32602`; unknown methods `-32601`; malformed JSON `-32700`; backend blowups `-32603`. Domain outcomes (unknown target, unclaimed role, conflict, full mailbox, symlink rejection, corrupt store) are tool results with `isError: true` and a `structuredContent.error.code`.

## Test suite

```
node --test tests/*.test.mjs
```

Covers: handshake and version negotiation; tools/list contract; happy-path routing through the roster; idempotent replay, conflict by key across targets and senders; schema and pattern rejection (including traversal-shaped strings); unknown targets and unclaimed roles; registry-verified targeting; exact-recipient isolation; mailbox and store caps; symlink rejection on read and write paths; hook delivery exactly-once, repeated events, carryover, batch and byte budgets, corrupt entry skipping, symlink entry skipping, fail-open on bad payloads and oversized stdin; two-workspace isolation (alpha and beta payloads share one state root with exact-recipient separation); additive config application preserving unrelated settings, idempotent no-op, refusals on mismatch, timeout collision, disabled hooks; mode preservation; a registration built from the checkout and the user's home with no machine-specific path committed (one test fails if such a path ever appears); the roster and beacon flags, the refusal to drop one the live registration already uses, a missing roster file, a relay entry registered with another node binary, node resolved from PATH with a directory named node skipped, refusal of any value the shell would act on inside the baked hook command, a node path with a space quoted and its hook command run under a real shell, and the safeguard for a hooks-only config and a custom beacon, and registering into a config that has no hooks or mcp section. Latest run: 72 tests, 72 pass, 0 fail.

## Local activation (only after MURPH PASS, only what the owner authorized)

The registration is user-scope: it applies to all local ZCode sessions, including non-crew ones.

```
node config/apply.mjs --config ~/.zcode/cli/config.json --check                     # plan only, writes nothing
node config/apply.mjs --config ~/.zcode/cli/config.json                             # additive write
node config/apply.mjs --config ~/.zcode/cli/config.json --roster <crew roster.md>   # also route by crew role
```

It works from any checkout, by any user. The relay's files come from the checkout the script lives in, the node binary from the first `node` on your PATH, and the state root defaults to `~/.interstellar/crew-router`. A config with no `mcp` or `hooks` section gets them. Role routing through a crew roster (`--roster`) and target lookup through a beacon registry (`--beacon`; there is no default, since a registry belongs to whichever tool writes it) are opt-in; without them, targets are exact session ids. `--state-root` and `--node` override the other two defaults, and `--no-roster` or `--no-beacon` drop the matching setting. The settings are baked into a shell command, so a value containing a quote, a dollar sign, a backtick, a backslash or a control character is refused with a plain error. A path with spaces is fine, and a node path the shell would not read literally is quoted.

The applier refuses to overwrite a `crew-router` server that is neither the registration nor recognizably this relay's own, refuses a same-command/different-timeout collision, refuses to flip `hooks.enabled`, refuses to drop a roster or beacon the live registration already routes through unless a flag says so, and proves with a post-write self-check that no unrelated setting changed. ZCode hook entries carry no env field, so the registered hook commands bake `CREW_ROUTER_STATE_ROOT`, `CREW_ROUTER_ROSTER` and `CREW_ROUTER_BEACON_SESSIONS` into the command string itself; the applier validates that, prunes this relay's own stale hook entries (commands referencing our hook script from any checkout) and replaces this relay's own stale `crew-router` server entry (our server script run from another checkout), while never touching another feature's hooks or servers. New sessions pick the server and the hook commands up at session start; a running session keeps the ones it started with, so after a re-point or a hook fix, older sessions keep running the old commands until they are restarted.

Verified live activation receipts belong in this section after PASS, with the exact commands, outputs and hashes observed.

## Known limits

- The live registration names absolute paths, because ZCode needs them, but they are generated at apply time and never committed. If the checkout moves, run the applier again from the new location: it replaces only this relay's own stale entries and refuses anything else rather than corrupt config.
- The state root for live traffic defaults to `~/.interstellar/crew-router` (outside the repository, not in git).
- Fixture-level two-workspace proof exists in the test suite; host-level live invocation through a second workspace session is a post-PASS activation step.
- The real stale-binding wake/rebind path remains unproven because stdio MCP has no authorized adapter into ZCode app control. Only the unavailable outcome and fake-host orchestration are tested here; live activation and real-host wake proof are future work.
