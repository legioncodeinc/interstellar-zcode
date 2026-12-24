# 02. Architecture and Desktop ownership

> Category: Architecture | Version: 1.0 | Date: December 2026 | Status: Draft

Supervisor processes, workspace isolation, ZCode Desktop and the macOS menu bar.

**Related:**
- [01-scope-and-requirements](01-scope-and-requirements.md)
- [04-lifecycle-and-native-protocol](04-lifecycle-and-native-protocol.md)
- [07-security-concurrency-and-operations](07-security-concurrency-and-operations.md)

## 1. Logical model

The supervisor is one local control plane with isolated workspace actors. It is not an agent, a second TARS, or a crew authority.

```text
                             ZCode Desktop
                          (interactive user)
                                  |
                               same session
                                  |
 Crew-facing MCP shims         Native connection
                                  v
+--------------------------------------------------------------+
|                    Supervisor application                    |
|                                                              |
|  Workspace actor A          Workspace actor B                |
|  - project binding          - project binding                |
|  - roster and claims        - roster and claims              |
|  - mailbox actor            - mailbox actor                  |
|  - lifecycle generation     - lifecycle generation           |
|  - health + diagnostics     - health + diagnostics           |
|         |                           |                        |
|         +-- session actor 1           +-- session actor 1     |
|         +-- session actor 2           +-- session actor 2     |
|                                                              |
|  Native protocol clients       Durable state       Tray UI  |
+--------------------------------------------------------------+
```

A workspace actor owns only its binding, claims, mailbox metadata, and native connections. A session actor serializes supervisor-originated sends for one session. Actors do not share mutable queues or approval state between workspaces.

## 2. Single-binary process structure

In the examples, `supervisor` stands for the installed `interstellar-supervisor` executable. Launching the app without arguments selects `run --tray`.

| Command | Purpose |
| --- | --- |
| `supervisor run` | Start or attach to the per-user core and, when enabled, the tray icon. |
| `supervisor mcp` | Serve one crew-facing stdio MCP connection and forward requests to the core through a local per-user IPC endpoint. |
| `supervisor setup` | Preview or apply a binding with explicit arguments. The interactive flow is **Bind Workspace** in the macOS app. |
| `supervisor status` | Print a bounded metadata-only machine-readable status snapshot. |
| `supervisor diagnose` | Run a non-model protocol, filesystem, and configuration self-check with structured output. |
| `supervisor migrate` | Import legacy router state only after an explicit archive backup and migration plan. |
| `supervisor identity` | Operator-only principal enrollment, child delegation, activation confirmation, revocation, and proof inspection. See [Operator enrollment, proof, and reconciliation](10-operator-enrollment-proof-and-reconciliation.md). |
| `supervisor reconcile` | Inspect ambiguous sends, resolve them against exact operation identity, and issue durable resolution receipts. |
| `supervisor mailbox` | Export retention records, perform receipt-fenced administrative retry, and clear exported dead letters. These are operator-only commands, not crew APIs. |
| `supervisor shutdown` | Drain new requests and stop supervisor connections without ending persisted ZCode sessions. |

Each `supervisor mcp` invocation is a small front end for the long-lived core, not another core with its own mailboxes. The default local transport is a per-user Unix-domain socket in the state area, with file permissions and peer-user verification. There is no public or remote listener. Platform-specific transport code is isolated behind a small interface for future Windows support.

The core can be started explicitly or by an existing locally enabled service. An MCP invocation may not start duplicate daemons merely because it sees a socket file; it must perform the single-instance handshake first.

## 3. Actor responsibilities

### Core coordinator

- Owns the single-instance lock and IPC service.
- Resolves registered project keys to bindings.
- Rejects unknown, inactive, or mismatched workspace keys.
- Creates and retires workspace actors through bounded commands.
- Owns lifecycle scheduler cadence, not agent work cadence.
- Publishes immutable status snapshots to local consumers.
- Writes sanitized operational events.

### Workspace actor

- Handles all commands for exactly one binding.
- Serializes roster and mailbox mutations.
- Maintains independent pending work and bounded queues.
- Tracks session actors by exact session ID.
- Reconciles observed native lifecycle state with role claims.
- Runs one lifecycle generation at a time.
- Reports failure without poisoning another workspace.

### Session actor

- Maps to one exact persisted session within one workspace.
- Maintains native protocol connection generation and fences.
- Runs the ordered connection handshake before messaging or lifecycle work.
- Serializes supervisor-originated sends.
- Retries only idempotent reads or reconciles inconclusive writes by session history.
- Records metadata about ready, stale, busy, and failed states.

## 4. Desktop ownership and interaction

An authorized handoff passes through the signed MCP client, the workspace mailbox and the authenticated Desktop extension. The extension validates the local session reference, asks Desktop to admit the operation and observes task-list and conversation events. Native history alone cannot prove that the open window updated.

```text
Role → signed MCP request → Supervisor → Desktop extension → existing conversation
                               │
                               └─ approved ZCode app-server → lifecycle and history
```

The two connections share a verified workspace and task identity. They serve different operations. Never retry a rejected or ambiguous Desktop write through the native connection.

Desktop project access is a prerequisite, not an optional implementation detail. A session visible through a native registry is not automatically eligible for `OpenSession`. If Desktop does not trust the project, the supervisor must report `desktopProjectUnavailable` and avoid claiming interactive compatibility.

For each candidate workspace, setup records this explicitly:

| Check | Passing behavior |
| --- | --- |
| Native discovery | Exact workspace and session ID are returned. |
| Desktop registration | The project is available through the user's normal trusted project surface. |
| Desktop attachment | The user can open that exact session ID without a duplicate project or session. |
| Bidirectional history | A test message is visible once in both directions. |

Only after these checks pass may a project be marked `interactiveCompatible`.

If a workspace intentionally uses noninteractive workers, mark it `headless`. Do not claim Desktop visibility for headless workers, and never migrate an interactive workspace into this mode silently.

## 5. Concurrent interaction, not serialized human access

Session actors serialize supervisor sends. They cannot and must not stop a user from typing in Desktop.

A Desktop user can submit work while the supervisor also has mail for that session. The native runtime is the final execution arbiter. If it reports an active prompt, a changed execution, or a revision mismatch, the supervisor does not preempt or overwrite the user's turn. It queues by explicit policy and reconciles the next opportunity through the native state and history APIs.

A send accepted without a confirmed result is never blindly replayed. If the native client and history do not expose a verified operation-level correlation ID, the send becomes `reconcileRequired`. It cannot be resolved using message text alone, and the operator must reconcile it before any new attempt. Identical messages may be legitimate independent sends.

## 6. Client connection lifecycle

Each session actor follows this order on every new native connection generation:

1. Start `zcode app-server` with the registered workspace binding.
2. Verify native capabilities.
3. Answer host requests concurrent with normal calls.
4. Refresh provider configuration with a nonempty reason.
5. Read lifecycle state.
6. Call `ensureReady` if recovery is needed and wait for its result.
7. Confirm a fresh `ready` state with a generation and revision.
8. Resolve the model selection only for an actual work send.
9. Send through the same connection.
10. Read the resulting events and history without inferring success from acceptance alone.

Keep-alive stops at step 7. It never performs steps 8 through 10.

If a target is already active on another trusted client, the actor observes that fact and does not declare ownership of its current prompt. Supervisor ownership covers adapter coordination, not exclusive ownership of the user's behavior.

## 7. Role and crew activation

A typed `/interstellar` command establishes a plugin role. In the macOS menu bar, **Start Crew** enrolls missing roles after confirmation. It reuses owned sessions, establishes TARS authority and requests a separate delegation for each child. Enrollment does not authorize role work.

TARS may spawn its normal roles only within that same binding. Every spawn request carries the workspace key resolved by the supervisor, not a path or session ID supplied by another workspace. BRAND's incident-scoped COOP exception retains its existing authority contract.

The supervisor rejects:

- A second simultaneously active TARS in one workspace.
- A role claim whose session already has a conflicting role in that workspace.
- A session moved between workspaces without a validated new binding and ownership handoff.
- Stale generations trying to replace a newer claim.

Activation and delegation use the signed-principal model in [Authentication and authorization](09-authentication-and-authorization.md). A hook label, an inherited environment value, or a same-user socket alone never establishes that identity. Before privileged messages, role mutations, lifecycle operations, or mailbox-body reads, the server verifies a proof tied to this exact workspace, session, role, and generation. No privileged fallback exists without it.

## 8. Tray application boundary

The AppKit popover projects bounded status from the service, roster, session health and two most recent confirmed handoffs. The selected workspace scopes counts, the crew grid and navigation. **Pause Recovery** applies across workspaces. The gear keeps summary, workspace, mailbox, connection and quit actions available.

Clicking a role checks the current binding, unique owned claim, saved role identity and generation before calling `openSession`. A stale or ambiguous match stops the action. Opening a role sends no prompt. Binding, enrollment and the optional ten-role test have separate confirmations because they can incur model charges.

Quitting Supervisor preserves ZCode sessions and persisted role state. The tray grants no merge or deploy authority. See [tray operations](07-security-concurrency-and-operations.md#10-tray-and-status-operations).

## 9. Upgrade behavior

On ZCode or supervisor upgrades:

- Re-discover executable metadata without importing internal packages.
- Re-read capability results.
- Validate protocol envelopes against conservative schemas.
- Run a bounded no-model smoke test in a sandbox or noninteractive fixture first.
- Keep pending messages and roster state intact.
- Stop only unsupported lifecycle features if a required capability disappears.
- Require an explicit operator decision before a state-schema migration or production activation.
