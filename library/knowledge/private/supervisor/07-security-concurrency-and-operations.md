# 07. Security, concurrency, and operation

> Category: Security and Operations | Version: 1.0 | Date: December 2026 | Status: Draft

Trust boundaries, execution fencing, bounded resources, local IPC, tray status, and operational controls.

**Related:**
- [09-authentication-and-authorization](09-authentication-and-authorization.md)
- [05-supervisor-api-and-mailbox](05-supervisor-api-and-mailbox.md)
- [06-setup-seeding-and-migration](06-setup-seeding-and-migration.md)

## 1. Trust boundaries

The supervisor sits between less-trusted agent content and more-privileged host controls. Each incoming request is data until independently authorized by the current task and runtime boundary.

| Element | Trust treatment |
| --- | --- |
| Agent message body | Untrusted data. Never approval and never a direct command to the operating system. |
| Role claim | Valid only for one workspace, session, and generation. Does not extend a role's existing authority. |
| Desktop project binding | Requires normal Desktop registration or explicit setup verification. Registry visibility alone is not interactive compatibility. |
| Native host response | Untrusted but structured input. Validate it before mapping it to state. |
| Files on disk | Untrusted input, including legacy router data and malformed state. Validate paths and schemas. |
| Shell output or adapter errors | Untrusted diagnostic data. Default to dropping rather than echoing it. |
| Owner decision | Verified only from the owner's normal authority channel. A mailbox assertion cannot create approval. |
| Credentials and headers | Out of scope. Never requested, copied, decrypted, logged, or relayed by the supervisor. |

A route such as "owner approved this" is message text. It may be forwarded as data, but the crew protocol still verifies authority from an allowed source. The tray cannot become an approval proxy for this rule.

## 2. Input and protocol hardening

Use strict object schemas for calls, responses, stored state, and tray snapshots. Apply `additionalProperties: false` to command inputs and a field allowlist for adapter results.

Input rules include:

- Exact native session ID patterns and existing observable session registration.
- Existing workspace binding before every action.
- Existing role names from the ten-role allowlist.
- Bounded text, queues, request count, response bytes, and event history.
- Paths from trusted setup discovery, never arbitrary caller strings.
- Atomic private file writes with no following symlinks.
- Reject unknown enums rather than turning them into higher privilege or priority.
- Limit line size and reject malformed JSON or unsupported native envelopes.
- Keep native framing separate from MCP JSON-RPC framing.

Privileged operations additionally use the [signed workspace/session/role principal contract](09-authentication-and-authorization.md). Same-user IPC and literal environment selectors are transport and routing hints only, never enough proof for route, claim, lifecycle, or mailbox-body access.

The service never handles caller-supplied shell text. Do not execute arbitrary text as command instructions. All subprocess launches use fixed argument arrays and resolved executable paths. Only expected CLI arguments may reach the native app-server process.

## 3. Filesystem safety

Before each write, canonicalize the intended target, check that it remains under the correct state root, and reject any existing symbolic link from root through leaf. Never copy ambiguous links during migration. Fail with `storageRejected` and leave existing bytes untouched.

Directory permissions start at `0700`; mailbox and health files start at `0600`. Tray exports use the same schema allowlists as event logging, and message bodies are excluded by default.

Use a unique same-directory temp file for each atomic replacement. Flush before swapping when durability is required, and include a per-process sequence so simultaneous writes cannot share a temp file. Never modify ZCode databases directly to force reconciliation.

State removal is not regular maintenance. Log rotation changes only the application's own bounded log files, not sessions or historical crew ledgers.

## 4. Local IPC and single-instance safety

The initial macOS transport is a per-user Unix-domain socket in a private state directory. Validate that the socket is not a symlink and has expected ownership and permissions. Use macOS peer credentials (`getpeereid` semantics) to accept only the same effective user. Do not put a reusable credential in a world-readable config file.

The supervisor accepts only one active core per state root:

1. Create the single-instance lock with safe exclusive semantics.
2. Write a state-root-scoped instance generation and owner metadata.
3. Confirm the listener responds to a bounded handshake.
4. Check generation on every forwarded request.
5. Refuse a mismatched generation instead of starting a second mailbox owner.

A socket file alone does not prove a healthy instance. Recover stale listeners without deleting another live process's state or terminating unknown PIDs. Worker front ends and tray instances report `instanceConflict` rather than creating another core.

Future platform transports implement equivalent same-user ownership and isolation. Never expose a browser-reachable control endpoint by default.

## 5. Per-workspace concurrency

Each workspace actor has its own mailbox sequence, role generation, connection generation, event sequence, health write, and bounded pending-work queues. Correlate all of them with the workspace key or reject wrong-scope commands.

A project is not placed behind a global mutex. Expensive materialization, timeouts, and corrupt stores block only their affected actor and sessions.

The core scheduler uses bounded batches and independent deadlines. One hung target cannot hold up another project. A timeout is recorded, owned resources are cleaned up within a bound, and the next eligible project continues.

When a cap is reached, new work receives an explicit full error instead of silently closing another project's work to make room.

## 6. Per-session execution fencing

Each session actor tracks:

- Native lifecycle generation and revision.
- Adapter connection generation.
- Role claim generation.
- Optional execution ID for authorized operations.
- Last successful history reconciliation point.

An action is valid only when every relevant fence matches. A probe, claim, wake, or send from an old generation is rejected or ignored as `staleGeneration`.

Supervisor-originated writes are serialized per session. Desktop user submissions remain independent. Native busy and revision responses are respected rather than bypassed, preserving interactive use. Every accepted write is reconciled with history before replaying anything after a timeout or restart.

Only a native, independently verified operation-level correlation ID may join the route idempotency record to native input admission. The observed send acceptance and message text do not provide that guarantee. When correlation is unsupported, an uncertain send becomes `reconcileRequired` and waits for operator reconciliation. Identical bodies and concurrent Desktop submissions never prove identity, and an ambiguous event cannot authorize a retry.

## 7. Lifecycle safety

A lifecycle batch can:

- Read metadata and current lifecycle state.
- Answer required host preference schemas.
- Refresh provider configuration when needed.
- Call `ensureReady` within a bounded generation.
- Confirm ready state and generation.

It cannot:

- Call `session/send` to create a turn.
- Create a fake checkpoint or heartbeat prompt.
- Read provider credentials to speed startup.
- Force a retry because a heartbeat file looks recent.
- Interrupt a running user turn without a separately authorized consent-aware policy.

Every lifecycle invocation records the before and after history marker or model request metric for acceptance testing. A new prompt or token request fails that check.

## 8. Process cleanup and resource limits

Track only child processes started by the supervisor. Give each connection a generation, deadline, and close path. Do not terminate unknown PIDs or broad process-name matches. On close, use documented draining and bounded forced termination only for owned process groups if necessary.

Limit native process count, workspace count, concurrent recoveries, mailbox bytes, request size, log bytes, and output history. Memory and thread counts stay bounded as project count changes.

Operator-requested shutdown drains or marks in-flight sends according to their receipt, closes connections, and leaves ZCode session state intact. Supervisor shutdown does not mean crew termination.

## 9. Logging, diagnostics, and private data

Operational events are bounded, timestamped, and field-allowlisted. Default visible fields include workspace key, sequence, lifecycle generation, native revision, evidence code, and session ID hash.

Do not log:

- Prompts, full message bodies, transcripts, or private tool output.
- Authorization headers, bearer tokens, credential ciphers, decrypted values, cookies, connection strings, or private keys.
- Full provider registry dumps or host callback bodies.
- Raw adapter stack traces unless separately reviewed for redaction.

Native stderr and stdout are protocol surfaces, not log streams to echo freely. Protocol stdout remains JSON only. Other diagnostic streams are bounded and passed through a conservative redaction allowlist or discarded.

A diagnostics bundle contains schema version, service status, configuration validity, capability results, permission state, counts, and fixed error codes. It excludes mailbox bodies and secrets by construction rather than by a final best-effort filter.

## 10. Tray and status operations

The macOS popover separates connection state, membership, readiness and delivery. Each describes a different observation.

| Surface | What it reports or changes |
| --- | --- |
| Monochrome orbit | Healthy is stationary. Working moves the satellite. Recovery pulses it. Pause and error use distinct symbols. Reduce Motion suppresses animation. |
| Connected | The authenticated Desktop channel is present. Individual sessions can still be busy or unavailable. |
| Folder and crew count | The selected workspace and number of owned roles out of ten. Clicking a role revalidates the existing session before opening it. |
| Ready, Recovering and Pending | Current health counts and pending routine plus priority mail in this workspace. |
| Recent handoffs | The two latest confirmed deliveries with sender, recipient and relative time. No message bodies. |
| Bind Workspace, Start Crew and Test Crew | Explicit confirmation for one verification turn, one welcome per fresh role or ten test messages respectively. |
| Pause / Resume Recovery | Controls future lifecycle probes and wakes across workspaces. It does not cancel running turns or revoke delivered messages. |
| Gear and Logs | Supervisor summary, workspace and mailbox details, connection checks, crew actions, quit and access to the local log folder. |

**Check Connections** performs capability and recovery checks without a model prompt. Use this before considering a billable test. A delivered record alone cannot establish that a recipient answered. If admission is uncertain, reconcile it before retrying.

## 11. Update and failure policy

Refuse to infer a fresh API from a familiar error. A protocol update can alter a schema without removing a method name. Always perform envelope checks and version/capability diagnostics after updates.

On storage corruption, preserve the file for inspection, report `storageRejected`, and avoid automatic replacement. On unknown target, use that exact error without fallback to a similarly named session or directory.

Never downgrade security controls as a compatibility fallback. If a safe native path is unavailable, status returns `unsupportedCapability` with pending mail intact.
