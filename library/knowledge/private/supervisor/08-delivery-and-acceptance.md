# 08. Delivery plan and acceptance tests

> Category: Delivery and Acceptance | Version: 1.0 | Date: December 2026 | Status: Draft

Implementation ownership, phased releases, and proof-oriented acceptance coverage for production.

**Related:**
- [01-scope-and-requirements](01-scope-and-requirements.md)
- [07-security-concurrency-and-operations](07-security-concurrency-and-operations.md)
- [10-operator-enrollment-proof-and-reconciliation](10-operator-enrollment-proof-and-reconciliation.md)

## macOS development evidence

[PR #8](https://github.com/legioncodeinc/interstellar-zcode/pull/8) merged the tested source revision `6e1455a`. The December 24, 2026 exercise covered one isolated crew in ZCode Desktop on a locally development-signed Apple silicon build. Local transcripts, identity files and installation receipts remain outside source control.

| Observation | Result |
| --- | --- |
| Enrollment | Ten distinct owned roles with nine child delegations. Resuming KIPP reused the existing enrollment. |
| Installed instructions | All ten roles returned evidence for the role, guides, shared contract and loadout sections. This verifies reference availability only. |
| Menu bar | The operator opened TARS, CASE and KIPP without prompting. All ten role mappings matched the roster. Other buttons were not individually exercised live. |
| Desktop events | An earlier run missed two conversation observations. Releasing subscriptions after confirmation yielded ten conversation changes and ten sidebar changes on the final run. |
| Final test | Ten signed deliveries, ten mailbox reads and ten linked completed replies in 37.7 seconds. The operator observed the final TARS reply, sidebar updates and moving orbit without switching or restarting. |
| Queue | Zero pending or dead-letter messages after the run. |

The test advanced one signed handoff at a time through TARS, KIPP, CASE, LADY, MOON, OWEL, COOP, MURPH, RANGER and BRAND, then returned to TARS. It exercised delivery and replies, without executing a production assignment.

**Still unverified** are fresh marketplace provisioning, live operation on Intel Macs, Linux and Windows, unattended production workloads and distribution notarization. The requirements below retain their own acceptance criteria. A later documentation edit does not extend this observed result to changed role instructions.

## 1. Suggested production ownership

The Go module `github.com/legioncodeinc/interstellar-supervisor` lives under [supervisor/](../../../../supervisor/README.md) in this repository. Persisted identities and MCP registration must remain independent of checkout location.

Current package ownership in the [Supervisor module](../../../../supervisor/README.md#architecture) follows this split.

| Package | Responsibility |
| --- | --- |
| `cmd/supervisor` | Entry-point selection, exit codes, shutdown handling, version reporting. |
| `internal/core` | Single-instance coordination, routing, immutable status snapshots, scheduler. |
| `internal/workspace` | Project binding, role claims, mailbox actor, generation fences. |
| `internal/runtime` | Claim verification, routing, delivery evidence and native lifecycle management. |
| `internal/nativeprotocol` | Strict native codec, call correlation, host-request handlers, typed operations. |
| `internal/mcp` | Crew-facing JSON-RPC tools, schemas, bounded results, MCP lifecycle. |
| `internal/store` | Atomic state, locks, mailbox durability, health, event rotation, migration validation. |
| `internal/setup` | Interactive registration, seed receipts, configuration application, capability diagnostics. |
| `internal/ipc` | Same-user local transport and frontend forwarding, isolated per operating system. |
| `internal/tray` | Native AppKit popover, orbit animation, operator actions and immutable snapshots. |
| `internal/operator` | Read-only legacy inventory, backups, dry-run mapping, comparison receipts. |
| `packaging` | Release metadata, reproducible bundles, archive and package verification. |

Do not let tray types leak into the core. The non-GUI core and integration tests must run headlessly with fake native host adapters and fake clock sources.

The native tray uses AppKit through cgo. The Desktop extension lives in [the plugin](../../../../plugins/interstellar-zcode/scripts/desktop-extension.mjs) and uses the host session API. Keep ZCode internals outside the Go dependency graph.

## 2. Delivery phases

### D0: Contract and fixtures

Deliver:

- Versioned schemas for binding, roster, mailbox, health, event, and API tools.
- Native and MCP golden envelopes.
- Fake native app-server and fixtures for two projects with independent stores.
- A test matrix mapped to requirement IDs.

Exit gate:

- Every public input rejects missing, extra, ambiguous, and out-of-scope fields before side effects. Include public-key registration and nonce-challenge vectors, with privileged MCP calls remaining fail-closed until authentication and delegation checks pass.

### D1: Native connection and lifecycle

Deliver:

- Native protocol codec and interleaved host-request handling.
- Capability gating and provider refresh.
- `session/list`, lifecycle read, `ensureReady`, history, event, and send operations.
- Model resolution for work sends only.
- Full recovery on the same client connection.

Exit gate:

- Reproduce the shared Desktop baseline behavior on each of two independent registered projects.
- Confirm lifecycle recovery alone generates no prompt, user message, or model usage.
- Prove pending messages are preserved through provider and registry failures.

### D2: Workspace state and mailbox

Deliver:

- Workspace actors and independent durable stores.
- Role claims and release handoffs with generation fences.
- Priority mailbox, reserved capacity, idempotency, reconciliation, and bounded event history.
- Status and event queries.

Exit gate:

- Two workspaces pass independent role and mailbox activities concurrently. Each uses a distinct registered principal and cannot borrow the other's workspace, sender, or claim context.
- Failures in one workspace do not block another.
- Restart and accepted-but-unconfirmed-write tests produce no duplicate submissions.

### D3: Workspace crew activation

Deliver:

- Validated `/interstellar` binding and TARS activation flow.
- Crew claim reconciliation and duplicate-role rejection.
- Host registration appliers preserving unrelated configuration.
- Verification receipts identifying interactive compatibility.

Exit gate:

- Two ZCode project fixtures each spawn TARS and a crew scoped to itself.
- No shared mutable role state and no cross-project message reaches a target.
- Desktop interaction remains usable throughout the test.

### D4: macOS tray and service

Deliver:

- Basic tray icon, summary, workspace, mailbox, and event-list views.
- Safe connection-check and lifecycle pause controls.
- Signed application packaging and diagnostics output.
- Optional per-user service setup, disabled by default.

Exit gate:

- A non-headless macOS test confirms correct icon and metadata changes as fixture state changes.
- Package signature, offline startup, shutdown, and update smoke tests pass.
- Setup cannot activate service or supervision without a separately confirmed operator choice.

### D5: Legacy migration and rollout

Deliver:

- Dry-run importer and verified archive receipts.
- Shadow comparison, unresolved-target reports, staged write-pause cutover.
- Recoverable upgrade and rollback instructions.

Exit gate:

- No count, identity, hash, or delivery-state mismatch exists in a test migration.
- A failed comparison leaves both old and new systems recoverable without duplication.

## 3. Acceptance matrix

| ID | Test | Passing evidence |
| --- | --- | --- |
| ACC-01 | Two registered project fixtures run independent TARS activations. | Each TARS is bound to its own verified workspace; the other has no claimant record or authority for it. |
| ACC-02 | Both projects use all role names concurrently. | Names are namespaced by workspace and claims never collide. |
| ACC-03 | Use two same-user clients without matching registered principals, then forge workspace, sender, session, or environment values. | `principalProofRequired`, `principalProofRejected`, or `workspaceScopeRejected` before any write or native call. Never accept an environment value, label, or same-user peer credential as identity. |
| ACC-03A | Present client A's valid signature while changing workspace, session, role, sender, delegation, or mailbox recipient to client B's values. | Proof fails before side effects. TARS may delegate valid children in its own workspace. BRAND may delegate COOP only for its own open incident in that workspace, with the incident ID and fix-chip binding independently checked. Other roles, other incidents, other workspaces, missing incident authority, and overbroad fix-chip claims fail. Nonce reuse, replay, old generations, and revocation also fail. |
| ACC-03B | Read mailbox bodies using a same-user but nonrecipient principal, including TARS crossing its own workspace. | `mailboxConsumerRejected` before reading content. Recipient reads stay within this recipient's workspace. Shared registration exposes only whitelisted service handshake metadata and rejects every project-specific setup detail, identity, workspace metadata request, and privileged call without proof. |
| ACC-04 | Run different protocol work concurrently for A and B. | Generation fence and destination remains exact; no session from B appears in A's actor inputs or outputs. |
| ACC-05 | A hangs during preference or recovery while B is healthy. | B completes normally; A gets a bounded timeout and cleanup. |
| ACC-06 | Recover the same persisted Desktop-created session. | Native state moves from unloaded to ready. Both clients contain the same session and visible history. |
| ACC-07 | Compare events and model usage across keep-alive. | No prompt, new user message, `TurnStarted`, or inference usage from lifecycle operations. |
| ACC-08 | Send a marked message through each client. | Both directions appear exactly once in both histories. |
| ACC-09 | Submit Desktop work while a supervisor send is eligible. | Native busy or revision handling preserves the user's turn, with no clobbered execution or blind retry. |
| ACC-10 | Lose a connection after acceptance, then compare recovery with and without verified operation-level correlation. | With proven correlation, restart joins only the exact native operation and does not duplicate it. Without it, the result is `reconcileRequired`, with no automatic replay or ambiguous delivery claim. Repeat the same body from the supervisor and submit different Desktop text concurrently; neither can be used as an identity match. |
| ACC-11 | Restart supervisor in the middle of pending mail and role claims. | Sequence and generation survive; stale clients cannot claim or send after restart. |
| ACC-12 | Fill routine per-workspace and global storage, then submit a correction; separately fill delivered and dead-letter retention. | With routine bytes at 536870912 per workspace and 1073741824 globally, admit a fitting correction from the independent 67108864-byte per-workspace reserve and 268435456-byte global reserve. If either priority-byte reserve is full, reject with `priorityCapacityExhausted` and never use routine allowance. Unconfirmed receipts and dead letters remain retained until an operator export receipt matches exactly. |
| ACC-13 | Target an unregistered project or unregister its trust binding. | `desktopProjectUnavailable`; no interactive-compatibility claim and no trust bypass. |
| ACC-14 | Make a credential callback or secret-bearing error arrive during runtime creation. | No secret reaches health, tray, logs, event exports, or tool results. Untrusted callback fields are not printed. |
| ACC-15 | Remove a required capability on an upgraded fake runtime. | `unsupportedCapability`, no hidden fallback, and mailbox persistence remains intact. |
| ACC-16 | Supply malformed state and symlinked health/mailbox targets. | Writes stop with `storageRejected`; existing files are not replaced or followed. |
| ACC-17 | Run a second core against one state root. | `instanceConflict`; the original generation remains authoritative and no mailbox is shared accidentally. |
| ACC-18 | Kill and restart the per-user service repeatedly and inspect its stream paths. | Backoff is bounded, child ownership is correct, state is consistent, no unrelated process is terminated, and launchd writes no unbounded logs outside the application's rotation policy. |
| ACC-19 | Pause lifecycle recovery from the tray. | Future lifecycle probes stop, but current user work and safe status views continue correctly. |
| ACC-20 | Execute setup twice with unrelated MCP or hook config present. | Registration is additive and idempotent; unrelated settings are byte-preserved after normalized comparison. |
| ACC-21 | Run the protocol against valid but undiscovered methods and unknown fields. | Validated failures occur before execution, with no dynamic dispatch to undefined behavior. |
| ACC-22 | Verify tray contents for busy and degraded fixtures. | Summary remains truthful without exposing message text, private stack traces, or secret material. |
| ACC-23 | Validate a malicious migration archive. | Traversal, symlink, target mismatch, and invalid body cases are rejected with an intact source archive. |
| ACC-24 | Build and inspect the macOS application. | Reproducible metadata, correct architecture, valid signature, documented update path, no developer-specific embedded paths. |

## 4. Required adversarial fixtures

Use synthetic, non-secret data to reproduce:

- Same display name but different workspace identities.
- Two worktrees for one repository.
- One stalled native connection and one healthy connection.
- Second claim for TARS with an older generation.
- Concurrent role release and stale readiness notification.
- Host request arriving while an outbound call is waiting for a response.
- Model present in persisted history but absent from the current registry.
- Unknown capability fields added, and required capability removed.
- Mailbox body containing credential-shaped text and private-looking transcript content.
- Invalid JSON, extra keys, negative sequence values, oversized lines, and symlinked path components.
- Crash points before acceptance, after acceptance, before history observation, and before marking delivered.

Repeat concurrent isolation suites enough times to expose timing-sensitive failures under varied fixture delays. Pass/fail is based on actual call capture, not an assertion that actor boundaries look correct in code.

## 5. Performance and operational budgets

Measure rather than assume:

- Base memory with lifecycle scheduling disabled and no active connections.
- Connection count and resource use at project and role caps.
- Native process cleanup duration after timeout, normal close, and supervisor shutdown.
- Maximum filesystem use after mailbox, health, and log retention reaches rated limits.
- Cold-start and warm-probe time per workspace, with failures isolated by independent deadlines.

A healthy idle configuration performs zero model turns and zero session sends as a direct result of keep-alive. Resource metrics belong in release evidence with the machine class, app version, test fixture, and commit identifier.

## 6. Future platform packages

Do not ship untested Windows or Linux behavior merely because Go compiles for those systems. Isolate future work for:

- Windows: named-pipe or reviewed local transport, process/job management, service registration, codesigning and updater behavior, and directory mapping.
- Linux: same-user local IPC, user service integration, file permissions, executable resolution, and desktop trust behavior.

State schemas and core workspace isolation stay shared. Platform-specific code gets its own tests and release gate.

## 7. Close-out gates

For every production development candidate:

1. Run Security first and remediate required findings.
2. Run Security again against the repaired final bytes when changes occurred.
3. Run Quality against that same final candidate, including the acceptance matrix.
4. Run repository health last before any separately authorized commit or push.

Commit, push, pull request, deploy, installation, service registration, and live activation each need their own explicit approval. Passing checks never authorizes them implicitly.

## 8. Scoping complete definition

This document set is complete for implementation planning when a reviewer can derive:

- The component and process model.
- Exact external protocols and native call shapes.
- Durable state formats and portable filesystem locations.
- MCP, plugin, hook, and service registration formats.
- Workspace and role identity rules.
- Failure and concurrency boundaries.
- Setup, migration, upgrade, and tray responsibilities.
- Testable production acceptance criteria.

No implementation or activation is implied by this scoping work.
