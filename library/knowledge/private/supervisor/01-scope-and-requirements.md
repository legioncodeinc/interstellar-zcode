# 01. Scope and requirements

> Category: Requirements | Version: 1.0 | Date: December 2026 | Status: Draft

Production goals, operating defaults, non-goals, and compatibility requirements for the multi-workspace Interstellar Supervisor.

**Related:**
- [README](README.md)
- [02-architecture-and-desktop](02-architecture-and-desktop.md)
- [08-delivery-and-acceptance](08-delivery-and-acceptance.md)

## 1. Production goal

Run independent crews in trusted ZCode workspaces. In a regular task, `/interstellar` selects TARS. To establish a supervised crew on macOS, verify the workspace and use **Start Crew**. An ordinary plugin claim alone grants no signed role authority.

Routine status and lifecycle recovery use no model turns. Workspace verification, fresh welcome turns, crew tests and delivered work can use a provider. The following table describes the production acceptance targets. See [recorded evidence](08-delivery-and-acceptance.md#macos-development-evidence) for actual coverage.

## 2. Must-have behavior

| ID | Requirement | Acceptance evidence |
| --- | --- | --- |
| REQ-01 | Multiple registered projects can run concurrently. | Two or more independent project fixtures execute lifecycle and message tests simultaneously with no shared actor state. |
| REQ-02 | `/interstellar` activates one TARS in its invoking workspace. | The activation record binds that TARS to a verified workspace and no other. Duplicate activation is handled explicitly. |
| REQ-03 | TARS manages only its own crew. | Every spawn, role claim, handoff, and release resolves in the workspace of the TARS making the request. |
| REQ-04 | Cross-workspace messages, role claims, health reads, and control calls are rejected. | Tests forge workspace selectors and out-of-scope session IDs and observe a stable error with no side effects. |
| REQ-05 | Every inter-agent/session communication enters through MCP. | There is no `SendMessage`, `SendToSession`, direct chat, or side-band relay between crew members in the production design. Native `session/send` exists only behind the supervisor adapter. |
| REQ-06 | Lifecycle recovery never starts a model turn. | Event comparison around probe and `ensureReady` shows no new prompt, `TurnStarted`, user message, or output tokens. |
| REQ-07 | A Desktop-created session remains visible and usable. | Both clients return identical visible history in both directions, exactly once. |
| REQ-08 | One reconnection serializes the protocol steps correctly. | Host preference requests, provider configuration, lifecycle confirmation, and explicit model selection are tested in one connection. |
| REQ-09 | Two workspaces can use the same crew role names independently. | Both can claim TARS or COOP without ambiguity, with identity composed of workspace plus role. |
| REQ-10 | State survives supervisor restarts. | Roster, pending messages, sequence numbers, and health history remain correct after a clean or unplanned restart. |
| REQ-11 | Mailbox and logs are bounded. | Excess traffic is rejected or rotated according to explicit limits without silent loss or unbounded disk growth. |
| REQ-12 | No secrets or private prompt text leak through status or logging. | Secret injection and prompt inspection tests verify redaction and default-to-metadata-only views. |
| REQ-13 | A user can perform normal interactive work in Desktop. | The baseline attachment test passes on the exact registered workspace that is under supervision. |
| REQ-14 | macOS tray reports useful health at a glance. | Users can see at least overall state, project count, live session count, pending message count, and the last error category. |
| REQ-15 | No application patch is necessary. | Upgrade tests use the existing ZCode installation and require no Electron, application bundle, or internal package edits. |
| REQ-16 | Workspace/session/role identity is server verified before every mutation and mailbox-body read. | Same-user clients without registered principals attempt selectors, claim forgery, role release, lifecycle calls, and recipient reads and fail closed. |

## 3. Operating defaults

- One supervisor process per logged-in macOS user and state root.
- At most 50 registered workspaces, configurable downward but not upward without review.
- One TARS per workspace, one claimant per role.
- At most 10 crew roles per workspace by default, matching the existing role set.
- At most 100 pending messages per workspace and 20 priority messages per workspace, each with explicit byte limits.
- Per-project actors are independent. One slow or unhealthy workspace cannot block another.
- Tray behavior is read-only by default. Mutating operations require a separate, explicit control action and no model-generated action.
- Launch-at-login and background activation are disabled until separately enabled by the operator.
- The default lifecycle controller probes only on operator-configured cadence or connection loss, never through prompt generation.

Limits must have named error codes, tests at the limit, and tests beyond the limit. Do not make caps so small that a full routine mailbox can reject a priority correction.

## 4. Crew scope

The initial role set is TARS, KIPP, CASE, LADY, MOON, OWEL, COOP, MURPH, RANGER, and BRAND.

TARS alone is the general crew spawner, except the existing BRAND exception for incident-scoped COOP fix chips. The supervisor enforces the workspace boundary and role identity rules, not product policy delegated to those roles. The crew protocol remains the authority for what each role may decide and which external actions require the owner.

A claimed role can be in states `starting`, `owned`, `unloaded`, `ready`, `stopping`, `stale`, `error`, and `released`. Claiming and waking are different operations. A role claim is never promoted to `ready` because a roster row or heartbeat alone exists.

## 5. Non-goals for the first production release

- A controller LLM, autonomous supervisor planning, or automatic model turns for keep-alive.
- Moving users from Desktop into a custom chat frontend.
- Global TARS, a cross-workspace crew, or shared role ownership across projects.
- Remote/public network listeners or a hosted fleet product.
- Secret management, provider login, credential decryption, or MCP credential proxying.
- An arbitrary JavaScript bridge into Electron or a modification of ZCode internals.
- Guaranteed immediate cancellation of active model generation. Priority queued interruption and consent-aware interruption are separate designs.
- Windows or Linux installers, signing, packaging, or platform verification in the initial release.
- Silently attaching to an unregistered Desktop project or bypassing Desktop's trusted scope.

## 6. Portability requirements

Supervisor currently runs only on macOS. An AMD64 cross-build of the Go command succeeded for Linux, where local clients are still rejected by the non-Darwin peer checks. The Windows build stops on Unix-specific executable ownership and process checks. Both platforms need user isolation, host verification, Desktop session integration and native user-interface tests before support can be claimed.

Keep the following responsibilities platform-specific.

- Home, configuration, state, and log directory discovery.
- Process spawning, cancellation, process-group handling, and executable lookup.
- Lock files, atomic replacement, directory permissions, and symlink policy.
- Tray integration and application bundle creation.
- Service installation and startup management.

macOS paths appear in the state document for the initial release. Windows and Linux path guidance is included for later implementation only. No shared state format may assume POSIX path separators in persisted JSON.

## 7. Compatibility requirements

Check native protocol capabilities before enabling a feature. A version number alone is not permission to use a method.

A successful check must establish all of the following:

- `sessionLifecycleWorkspace`
- `sessionWorkspaceRouting`
- Any additional capability required by the specific feature

If a capability is absent, retain mailbox persistence and status reporting, but return `unsupportedCapability` for the affected operation. Do not invent fallback HTTP endpoints, query the database directly, or substitute model-generated health checks.

## 8. Acceptance ownership

Implementers own unit and integration tests. Security reviews cover project isolation, untrusted content, credentials, filesystem boundaries, subprocess controls, and authorization. Quality reviews then cover the same final candidate against the requirements and acceptance matrix. Repository health runs last before any separately authorized commit or push.
