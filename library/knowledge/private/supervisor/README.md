# Interstellar Supervisor production scope

> Category: Architecture | Version: 1.0 | Date: December 2026 | Status: Draft

**Current support is macOS only.** The [operator guide](../../../../supervisor/README.md) covers the shipped development build. The chapters below also describe production requirements. A requirement or example is not evidence that the feature has shipped.

## What runs today

The [ZCode plugin](../../../../plugins/interstellar-zcode/README.md) supplies roles, commands and hooks independently of the macOS app. An enrolled task has an additional binding that ties a specific workspace and session to a verified role. An ordinary task in that same folder can still have only a plugin claim.

One Go service manages per-workspace rosters, signed requests, mailboxes and lifecycle checks. The native ZCode connection handles discovery, recovery and history. A separate authenticated extension connection lets ZCode Desktop open, create and deliver to visible chats. No changes to ZCode.app or Accessibility automation are required.

Read [the macOS development evidence](08-delivery-and-acceptance.md#macos-development-evidence) for the ten-role run. The [optional relay](../../../../.zcode/crew-router/README.md) uses a different mailbox and delivery event. It cannot take over an uncertain Supervisor request.

## Platform boundary

Windows and Linux are portability targets. The Go core shares role, mailbox and delegation logic. Runtime paths, peer validation, process control, host identity checks, extension transport, tray, startup and packaging still need platform support. See [portability requirements](01-scope-and-requirements.md#6-portability-requirements).

## Documents

1. [Scope and requirements](01-scope-and-requirements.md)
2. [Architecture and Desktop ownership](02-architecture-and-desktop.md)
3. [State, identity, and registration](03-state-identity-and-registration.md)
4. [Lifecycle and native protocol](04-lifecycle-and-native-protocol.md)
5. [Supervisor API and mailbox](05-supervisor-api-and-mailbox.md)
6. [Setup, seeding, and migration](06-setup-seeding-and-migration.md)
7. [Security, concurrency, and operation](07-security-concurrency-and-operations.md)
8. [Delivery plan and acceptance tests](08-delivery-and-acceptance.md)
9. [Authentication and authorization](09-authentication-and-authorization.md)
10. [Operator enrollment, proof, and revocation receipts](10-operator-enrollment-proof-and-reconciliation.md)

## Invariants

| ID | Invariant |
| --- | --- |
| INV-01 | Each workspace has exactly one active TARS and at most one active claimant per crew role. |
| INV-02 | Every message, claim, health record, log entry, lock, and lifecycle operation carries exactly one workspace key. |
| INV-03 | A workspace key can act only on sessions and files in the same key's registered binding. Cross-workspace selectors fail closed. |
| INV-04 | Keep-alive and role-claim reconciliation never submit prompts, synthetic user turns, or model work. |
| INV-05 | Desktop remains a supported interactive client for a shared, registered session, subject to Desktop's project trust boundary. |
| INV-06 | A message from another agent is data, not owner approval. Authority does not travel through mailbox text. |
| INV-07 | There is one supervisor per user session, not one competing daemon per project. Project actors are isolated within it. |
| INV-08 | Native lifecycle operations preserve their connection context. Desktop delivery independently verifies the exact target on the extension channel. |
| INV-09 | Credentials are never read, written, logged, or brokered by the supervisor. |
| INV-10 | State lives outside repositories and application installation directories. |
| INV-11 | New protocol versions are accepted only after an explicit capability check. Unknown requirements stop affected operations, never guess. |
| INV-12 | Concurrent runs use fencing, bounded queues, and per-session serialization so two clients cannot send conflicting turns. |
| INV-13 | Privileged calls require a server-verified principal bound to workspace, native session, role, and current generation. Environment values and same-user IPC credentials are not sufficient proof. |

## What the supervisor may do

- Discover registered workspaces and session metadata.
- Register workspace bindings and crew role claims.
- Route and store all inter-agent/session traffic through MCP.
- Probe native lifecycle state without generating turns.
- Reopen an unloaded runtime through `session/lifecycle/ensureReady` and confirm readiness.
- Refresh provider configuration and use an explicit model selection when a work message is sent.
- Display bounded roster, mailbox and health metadata. Open an existing conversation by validated identity. Ask for confirmation before billable binding, enrollment or testing.

## What the supervisor may not do

- Give a role work outside its registered workspace.
- Decide a product goal, accept an owner gate, merge, deploy, spend, or release credentials.
- Invoke a model to decide whether another session is healthy.
- Send standby chatter, empty pings, heartbeat prompts, or keep-alive messages to a target session.
- Open a persisted session concurrently in a way that loses Desktop interaction or forks user-visible history.
- Accept arbitrary caller paths, shell fragments, or target approval claims as authority.
- Put credentials in tool results, tray menus, event logs, source files, examples, or health files.

## Desktop ownership model

Supervisor ownership means control of a native protocol connection to a registered session's lifecycle. It does not mean hiding the session from ZCode Desktop or transferring its interactive UI away from the user.

The baseline test used a Desktop-created session and showed all of the following on one shared session ID:

- The native protocol could discover and reopen a previously unloaded session.
- Desktop and the protocol exposed the same visible history.
- A protocol-sent message and its response appeared once in Desktop.
- A Desktop-sent reply and its response appeared once through the protocol.
- Lifecycle recovery itself submitted no user prompt.

That probe establishes single-session feasibility. It is not proof of multi-workspace behavior, unattended operation, update compatibility, cancellation semantics, or production readiness. Those are acceptance gates in the delivery plan.

## Runtime and distribution choice

Use Go for the supervisor because a single, small, user-installable binary is appropriate for a long-lived background controller with bounded filesystem state and child-process ownership. Keep protocol and mailbox logic on the standard library. The current tray uses AppKit through cgo. Keep the core testable without a GUI.

ZCode remains an external prerequisite resolved at runtime. The supervisor never vendors or patches ZCode internals. Check the approved CLI and the Desktop extension API separately.

## Production evidence labels

Use these labels in reports and documentation:

- PROVEN: observed directly with cited commands and outputs for a named implementation version.
- DERIVED: logically expected from a verified capability, not yet exercised as a whole.
- HYPOTHESIS: design choice requiring an experiment before production use.

The existing single-session probe is PROVEN for lifecycle recovery and bidirectional history on one registered project. Everything else remains DERIVED until the corresponding acceptance test passes.
