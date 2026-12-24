# 05. Supervisor API and mailbox

> Category: API and Mailbox | Version: 1.0 | Date: December 2026 | Status: Draft

Crew-facing MCP tools, claims, delivery evidence, idempotency, and bounded operational queries.

**Related:**
- [04-lifecycle-and-native-protocol](04-lifecycle-and-native-protocol.md)
- [03-state-identity-and-registration](03-state-identity-and-registration.md)
- [09-authentication-and-authorization](09-authentication-and-authorization.md)

Crew-facing tools use MCP over stdio. For enrolled macOS roles, the signed Supervisor client is the only authorized entry point for cross-session communication. A separate crew-router installation uses its own protocol and cannot retry these requests. Native protocol calls are private adapter operations, not an alternate regular-chat channel.

## 1. Tool contract conventions

All mutating tool schemas use strict object validation with `additionalProperties: false`. Read-only status tools return bounded metadata by default. For domain errors, MCP versions `2024-11-05` and `2025-03-26` require `content` plus `isError`. Versions `2025-06-18` and `2025-11-25` require `content`, `structuredContent.error.code`, and `isError`. Malformed requests, unknown tools, invalid framing, and schema violations are protocol errors.

Workspace-scoped privileged tools require exactly one workspace selector. A scoped MCP connection with a literal `INTERSTELLAR_WORKSPACE_KEY` can infer it. Any supplied workspace key must exactly match the scope. Unknown keys, zero selectors, two selectors, and cross-scope selectors return `workspaceScopeRejected` before side effects.

Only `connectionInfo`, `connection_start`, and `connection_proof` are exempt from the selector requirement. These are the sole explicitly whitelisted handshake calls allowed before authentication on a shared registration. They may issue or prove a nonce but cannot read workspace details, bodies, or rosters, mutate state, or perform lifecycle actions. Other tools remain fail-closed on a shared registration until a signed principal proof is completed. The environment value remains a namespace selector, never proof.

Session targets must already be known in the same workspace's verified registry. Role targets resolve only through that workspace roster. Never accept a target path or shell argument.

## 2. Initial handshake

Support normal MCP version negotiation for `2025-11-25`, `2025-06-18`, `2025-03-26`, and `2024-11-05`. Additional versions require an explicit compatibility review.

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "initialize",
  "params": {
    "protocolVersion": "2025-06-18",
    "capabilities": {},
    "clientInfo": {"name": "<crew-or-workspace-client>", "version": "<version>"}
  }
}
```

The server declares only tools it actually supports. Pre-proof `connectionInfo` is service-only metadata: protocol version, input limits, non-secret instance generation, and the negotiated result-error envelope version. It contains no workspace binding, project identity, workspace path, display label, roster view, or principal state. It never returns provider secrets or filesystem credentials. A privileged authenticated call can request workspace status separately, subject to its own scope checks.

### 2.1 Version-dependent tool results

Every negotiated protocol version receives a content text array with fixed safe text. `isError: true` marks domain failure for versions that support tool errors. The text is either a human-readable fixed message containing the error code, or a compact JSON object with the same public error shape for clients that require structured text parsing.

For `2024-11-05` and `2025-03-26`, do not assume clients support `structuredContent`. Return:

```json
{
  "content": [
    {"type": "text", "text": "messageConflict"}
  ],
  "isError": true
}
```

For `2025-06-18` and `2025-11-25`, include the same legacy content and required parsed metadata:

```json
{
  "content": [
    {"type": "text", "text": "messageConflict"}
  ],
  "structuredContent": {
    "ok": false,
    "error": {"code": "messageConflict", "message": "Idempotency key already exists with different payload"}
  },
  "isError": true
}
```

The fixed message is non-secret allowlisted text, not a raw adapter error. `connectionInfo.resultEnvelope` tells clients which shape was negotiated. A version is accepted only after its own golden-envelope tests pass; unknown versions use the protocol-default behavior, never silent projection of unsupported fields.

Privileged calls also follow [the signed-principal and authorization contract](09-authentication-and-authorization.md). `connectionInfo` advertises the principal-proof requirement but never reveals a nonce, registered private key, or replay cache. Shared user-scope registration is limited to unambiguous metadata unless that proof has been completed.

## 3. `workspace_bind`

Purpose: resolve and validate a real local project before allowing crew claims. This is a local binding operation, not an arbitrary remote directory registration. On crew-facing and shared MCP connections it requires a completed principal proof and an exact scope match. It is never an unauthenticated setup shortcut.

First-run bootstrap lives exclusively in the operator-invoked `supervisor setup` channel. A new local activation that lacks an existing approved binding returns `workspaceVerificationRequired` and asks the operator to use setup; it does not call a pre-proof MCP mutation during `/interstellar` startup.

Input:

```json
{
  "workspace": {
    "workspacePath": "<canonical-path-from-host-hook>",
    "workspaceKey": "<host-binding-key>"
  },
  "workspaceIdentity": "<opaque-identity-when-provided-by-host>",
  "sourceServerId": "local",
  "projectId": "<opaque-desktop-project-id-when-verified>",
  "proof": {
    "schemaVersion": 1,
    "connectionId": "<proof-bound-id>",
    "requestSequence": 1,
    "clientNonce": "<base64url-32-byte>",
    "timestampMs": 1797238445314,
    "proofGeneration": 4,
    "keyId": "ed25519_<key-fingerprint>",
    "algorithm": "Ed25519",
    "signature": "<base64url-64-byte-signature>"
  }
}
```

The hook obtains paths from its trusted local runtime, not from message text. The supervisor canonicalizes them and checks an existing trusted registration. A first-time binding starts disabled while setup verifies Desktop compatibility.

Output fields:

- `workspaceKey`
- `state`: `unverified`, `verificationRequired`, `interactiveCompatible`, `enabled`, or `disabled`
- `connectionGeneration`
- `evidenceCode`
- `interactiveCompatible`

This call must not claim that a workspace is ready or Desktop-interactive without the checks in the lifecycle chapter.

## 4. `route`

Purpose: route all crew messages to one exact target through one workspace actor.

Input schema shape:

```json
{
  "workspaceKey": "ws1_<20-hex>",
  "targetRole": "COOP",
  "sender": "TARS",
  "kind": "handoff",
  "priority": "normal",
  "text": "<1-to-4000-char-message-body>",
  "idempotencyKey": "<8-to-128-char-opaque-key>",
  "proof": {
    "schemaVersion": 1,
    "connectionId": "<proof-bound-connection-id>",
    "requestSequence": 1,
    "clientNonce": "<base64url-32-byte>",
    "timestampMs": 1797238445314,
    "proofGeneration": 4,
    "keyId": "ed25519_<key-fingerprint>",
    "algorithm": "Ed25519",
    "signature": "<base64url-64-byte-signature>"
  }
}
```

`proof` is a strict top-level member of every privileged tool argument. The full schema, canonical params, replay sequence, and real public vector are in [Operator enrollment, proof, and reconciliation](10-operator-enrollment-proof-and-reconciliation.md).

Supply exactly one of `targetRole` or `targetSessionId`. `targetSessionId` matches the native `sess_` form and is known within the workspace. `sender` is a consistency selector only: if supplied, it must exactly match the authenticated role or a separately bounded label attached to that role. The effective sender always comes from the proof, and any impersonating selector fails with `principalProofRejected`. `priority` defaults to `normal`; `interruption` kinds can set `priority: "urgent"` or be mapped by the actor to that priority.

The text is untrusted data from another session. It cannot authorize actions. Receiver roles still apply the existing crew protocol and their external-action gates.

Structured success:

```json
{
  "ok": true,
  "duplicate": false,
  "via": "role",
  "message": {
    "messageId": "msg_<stable-hash>",
    "workspaceKey": "ws1_<20-hex>",
    "targetSessionId": "sess_<opaque-id>",
    "kind": "handoff",
    "state": "pending",
    "sequence": 421,
    "createdAt": "<RFC3339-UTC>"
  }
}
```

An exact duplicate returns the original receipt and `duplicate: true` without writing another file. A changed target, sender, kind, text, workspace, or payload hash under the same key returns `messageConflict` without writing anything.

Limits are applied by workspace, not across all projects. Keep bounded priority reserve capacity so a routine backlog cannot reject an urgent correction.

Do not expose raw `session/send` as a separate MCP tool. For a Desktop-backed route the service checks the recipient through the extension before sending. A delivered receipt records admission against a Desktop operation. Check the completed operation and reply separately. Never resubmit through another adapter.

## 5. `role_claim`

Purpose: create a generation-fenced assertion that this exact session holds one role in one workspace.

Input:

```json
{
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "role": "TARS",
  "claimGeneration": 7,
  "proof": {
    "schemaVersion": 1,
    "connectionId": "<proof-bound-id>",
    "requestSequence": 1,
    "clientNonce": "<base64url-32-byte>",
    "timestampMs": 1797238445314,
    "proofGeneration": 4,
    "keyId": "ed25519_<key-fingerprint>",
    "algorithm": "Ed25519",
    "signature": "<base64url-64-byte-signature>"
  }
}
```

Rules:

- Valid roles come only from the established ten-role registry.
- The effective session, role, workspace, and generation come from the authenticated principal and observed activation or valid delegation, not caller assertions.
- An input that disagrees with that principal is rejected before evaluating the claim. Self-assigning a title is not an activation.
- Another active claimant for the same role produces `roleClaimConflict`.
- One session cannot hold conflicting roles in a workspace without an explicit release.
- A claim older than the current generation returns `staleClaim` and changes nothing.
- `claimEvidence` is server-derived from the verified principal and host observation; callers cannot supply it as an authorization field.
- A claim starts in `starting`. It becomes `owned` only after actual hook confirmation.

Output contains `workspaceKey`, `role`, `sessionId`, `claimGeneration`, `state`, and `evidenceCode`. Lifecycle readiness is a separate later transition.

## 6. `role_release`

Input includes `workspaceKey`, `role`, `sessionId`, and `claimGeneration`.

Only the current authenticated claimant can release itself. The effective workspace, role, session, and generation must match the signed principal and current claim record. A valid signature for another role, workspace, or session returns `workspaceScopeRejected`. Forced replacement requires a separate owner-approved administrative action, never a normal crew request. An outdated session cannot clear a newer generation. Release writes a tombstone with generation and evidence so stale observations cannot resurrect ownership.

Rerunning an identical release with the same generation and claimant is idempotent. Releasing another role, workspace, claimant, or newer claim conflicts.

## 7. `role_list`

Read-only. Optional selector `workspaceKey` is mandatory unless scoped. Returns bounded claim metadata, never approved actions, mailbox text, or credential fields.

The authenticated response also includes `desktopConnected` for the local extension channel, `interactive` for an enabled and verified workspace, and the current binding’s `connectionGeneration`. The plugin requires a unique owned claim for the task and role with matching connection and claim generations. It checks the signed roster again before routing. Missing proof, a stale claim or a dropped channel keeps the task disconnected. Neither membership nor a connected socket proves the recipient is idle.

The service permits this authenticated snapshot during a pending Desktop handoff because the recipient hook may execute before Desktop returns admission. Mutating workspace calls remain serialized.

Each row includes:

- `role`, `sessionId`, `state`
- `claimGeneration`, `connectionGeneration`
- `claimedAt`, `lastObservedAt`
- `lifecycle`, when a protocol state has been observed
- `evidenceCode`

Ambiguous observations do not silently disappear. Surface them as `roleClaimAmbiguous` with no authoritative claimant.

## 8. `keepalive`

Purpose: perform bounded observation and native rebinds, without prompts or model turns.

Input:

```json
{
  "workspaceKey": "ws1_<20-hex>",
  "targetRole": "TARS",
  "proof": {
    "schemaVersion": 1,
    "connectionId": "<proof-bound-id>",
    "requestSequence": 1,
    "clientNonce": "<base64url-32-byte>",
    "timestampMs": 1797238445314,
    "proofGeneration": 4,
    "keyId": "ed25519_<key-fingerprint>",
    "algorithm": "Ed25519",
    "signature": "<base64url-64-byte-signature>"
  }
}
```

Supply exactly one role, one session ID, or `allCrew: true`. The all-crew selector covers at most 10 roles and uses only unambiguous claims in this workspace. Every target and batch is further limited by the authenticated role's authority in [Authentication and authorization](09-authentication-and-authorization.md). It never enumerates other projects.

Per-session output:

```json
{
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "state": "ready",
  "observedAt": "<RFC3339-UTC>",
  "wakeAttempted": false,
  "wakeSucceeded": false,
  "evidenceCode": "probeReady"
}
```

Use `staleBinding` for `proto.sessionNotFound` equivalent evidence only after registry resolution. Ordinary idle is an observation; unloaded is a native runtime condition; a host-control-unavailable outcome is a capability error, not proof that a session is dead.

`rebound` is permitted only when wake was attempted and a fresh probe reports ready. All rows expose explicit `wakeAttempted` and `wakeSucceeded` booleans. No message file is created as part of this call.

Lifecycle timeout, missing host preference, required credential interaction, unsupported capability, and model-registry problems isolate their respective sessions and do not block other workspaces.

## 9. `workspace_status`

Read-only. Returns overall service health and project-scoped counters:

```json
{
  "schemaVersion": 1,
  "supervisorState": "degraded",
  "instanceGeneration": 3,
  "workspaces": [
    {
      "workspaceKey": "ws1_<20-hex>",
      "displayName": "<approved-label>",
      "state": "ready",
      "enabled": true,
      "interactiveCompatible": true,
      "sessionCounts": {"ready": 4, "recovering": 1, "error": 0},
      "mailbox": {"pending": 2, "priorityPending": 0, "deadLetter": 0},
      "connectionGeneration": 2,
      "lastErrorCode": null,
      "lastObservedAt": "<RFC3339-UTC>"
    }
  ]
}
```

`displayName` must be an operator-approved label or hash-derived fallback, not automatic exposure of private absolute paths. Counts include only the requested workspace.

## 10. `event_list`

Read-only, paginated, bounded query for local metadata history.

Input allows `workspaceKey`, optional `afterSequence`, optional `code`, optional `sessionId`, optional `from`, optional `to`, and a `limit` capped at 200. Session filters are checked against the same binding before query execution.

Default rows contain timestamp, sequence, code, workspace key, connection generation, session ID hash, and allowlisted detail fields. Message bodies and tool-result blobs are excluded even at elevated local UI settings. Event export keeps the same redaction behavior as tray and logs.

## 11. `mailbox_status` and `mailbox_read`

`mailbox_status` returns counts, oldest pending sequence, last error code, and queue capacity by workspace.

`mailbox_read` is recipient-only by default. The effective session and role from the signed principal must match the entry's addressed recipient in the same workspace. Verification is the signed connection proof plus recipient lookup, not same-user IPC, a caller-supplied room, or a `verifiedCaller` flag. `workspaceKey` and filters constrain a query; they cannot expand read authority. TARS has no nonrecipient exception; it reads only mail explicitly addressed to TARS or to its authenticated session, with the same current-generation checks as every other role. Any other target produces `mailboxConsumerRejected` before reading content. Tray status and generic service status cannot read this call.

State machine:

```text
pending
   |
   v
readyToSend -> sending -> delivered
   |              |
   |              +-> pendingRetry -> readyToSend
   |              |
   |              +-> reconcileRequired
   |                         |
   |                         +-> operator resolution only
   |                             -> delivered, ordered retry, or deadLetter
   |
   +-> deadLetter
```

`delivered` means the native runtime acknowledged a matching input, not that a model answered successfully. A separate observed response may be associated with the message for diagnostics, but it is never inferred from acceptance.

Reconciliation rules:

1. Duplicate route calls compare the complete workspace payload hash before writing.
2. Native write correlation is opt-in only after proving a stable operation ID in both native admission and history, as specified in [the lifecycle contract](04-lifecycle-and-native-protocol.md).
3. If verified correlation exists, recovery uses only that native operation ID and matching generation. When no correlation is proven, the default is at-most-once and an inconclusive send becomes `reconcileRequired`.
4. No body-text match, repeated supervisor request, or concurrent Desktop submission is sufficient to resolve a write. An ambiguous outcome requires operator reconciliation and never triggers automatic replay.
5. A new supervisor generation cannot replay an earlier unconfirmed send without that exact correlation or operator-selected resolution.
6. A received busy or stale-generation response moves work back to a bounded pending retry. It never overwrites user execution, unless the terminal case is identified as a scope, schema, target, model, or permanent generation conflict, which moves it to `deadLetter` with a fixed cause code.

An explicitly authorized administrative retry re-enqueues only an identified dead-letter message after the cause is addressed. It retains the message idempotency identity so another generation cannot create duplicates.

## 12. Error and log contract

Use JSON-RPC `-32700` for malformed JSON, `-32600` for invalid envelope, `-32601` for unsupported method, and `-32602` for invalid tool input or unknown tool. Unexpected backend failures return `-32603` in JSON-RPC framing or a normal tool error for domain-specific storage failures.

Fixed domain codes include:

- `workspaceUnknown`, `workspaceScopeRejected`, `workspaceDisabled`
- `targetUnknown`, `roleNotClaimed`, `roleClaimConflict`, `roleClaimAmbiguous`
- `messageConflict`, `mailboxFull`, `priorityCapacityExhausted`, `storeFull`
- `sessionBusy`, `staleClaim`, `staleObservation`, `staleGeneration`
- `invalidProtocolEnvelope`, `hostPreferenceTimeout`, `modelUnavailable`
- `runtimeNotReady`, `staleBinding`, `rebindUnconfirmed`
- `desktopProjectUnavailable`, `unsupportedCapability`
- `timeout`, `storageRejected`, `healthWriteFailed`

Logs and tool responses use these codes with small allowlisted metadata. Do not return raw adapter error messages, decrypted payloads, prompt bodies, or arbitrary stack traces as operation evidence.

## 13. Internal adapter interface

Keep this interface internal and typed; do not expose it to agents:

```go
type NativeSession interface {
    Capabilities(ctx context.Context) (Capabilities, error)
    ListSessions(ctx context.Context, workspace WorkspaceBinding, limit int) ([]SessionSummary, error)
    LifecycleState(ctx context.Context, sessionID string) (LifecycleState, error)
    EnsureReady(ctx context.Context, sessionID string) error
    ProviderRefresh(ctx context.Context, reason string) error
    Send(ctx context.Context, req SendRequest) (SendReceipt, error)
    Messages(ctx context.Context, sessionID string, limit int) ([]VisibleMessage, error)
    Events(ctx context.Context, req EventQuery) ([]ProtocolEvent, error)
    Close(ctx context.Context) error
}
```

Every call receives a context deadline and connection generation. The implementation rejects a call using an older generation. A workspace actor cannot pass this interface or its connection pointer to another workspace actor.
