# Interstellar Supervisor production scope

> Category: Architecture | Version: 1.0 | Date: December 2026 | Status: Draft

Interstellar's production supervisor: independent TARS crews, native lifecycle management, and macOS-first operation.

**Related:**
- [01-scope-and-requirements](01-scope-and-requirements.md)
- [02-architecture-and-desktop](02-architecture-and-desktop.md)
- [04-lifecycle-and-native-protocol](04-lifecycle-and-native-protocol.md)

Status: architecture and delivery scope, not an activation plan.
Audience: implementers, reviewers, security reviewers, and operators.
Initial platform: macOS. Windows and Linux are portability requirements, not current commitments.

This document set specifies a supervisor that ZCode, the Interstellar plugin, and its tools reach over MCP. One user-level supervisor coordinates multiple concurrent workspace crews while each TARS and its crew retain responsibility only for their own workspace.

## Recommended architecture

Build one Go supervisor executable, packaged as a user-installed macOS application with a basic tray icon. The same executable contains the MCP front end, native ZCode Protocol client, project-scoped mailbox and roster actors, lifecycle controller, and tray UI.

The supervisor communicates with `zcode app-server` over its native newline-delimited stdio protocol. Crew-facing tools use MCP over stdio. These are separate wire protocols and must have separate codecs.

No third-party component is injected into ZCode, Electron, application bundles, or persisted ZCode sessions. Upgrades are handled through capability negotiation and fail-closed behavior.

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
| INV-08 | Native lifecycle recovery happens on the same connection used for subsequent session messaging. |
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
- Expose bounded status, health, mailbox, and event information to a basic tray application.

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

Use Go for the supervisor because a single, small, user-installable binary is appropriate for a long-lived background controller with bounded filesystem state and child-process ownership. Keep protocol and mailbox logic on the standard library. Introduce a basic tray dependency only after a separate dependency review; the core must remain testable without a GUI.

ZCode remains an external prerequisite resolved at runtime. The supervisor never vendors or patches ZCode internals. A supported CLI entry point and its native capabilities are the compatibility boundary.

## Production evidence labels

Use these labels in reports and documentation:

- PROVEN: observed directly with cited commands and outputs for a named implementation version.
- DERIVED: logically expected from a verified capability, not yet exercised as a whole.
- HYPOTHESIS: design choice requiring an experiment before production use.

The existing single-session probe is PROVEN for lifecycle recovery and bidirectional history on one registered project. Everything else remains DERIVED until the corresponding acceptance test passes.
