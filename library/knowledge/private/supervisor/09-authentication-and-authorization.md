# 09. Authentication and authorization

> Category: Authentication and Authorization | Version: 1.0 | Date: December 2026 | Status: Draft

Server-verified workspace, session, role, generation principals and their access boundaries.

**Related:**
- [10-operator-enrollment-proof-and-reconciliation](10-operator-enrollment-proof-and-reconciliation.md)
- [02-architecture-and-desktop](02-architecture-and-desktop.md)
- [05-supervisor-api-and-mailbox](05-supervisor-api-and-mailbox.md)

Same-user filesystem or IPC credentials identify the operating-system user, not a crew principal. They cannot prove that a caller belongs to workspace A rather than workspace B. Every privileged supervisor operation therefore requires a server-verified principal bound to a host-observed workspace, native session, role, and current claim generation.

## Authorization in the current macOS app

ZCode's `sessions.write` permission allows the Desktop extension to request session actions. It supplies no crew principal. A command claim, an open chat, the OS name and the Connected indicator are each insufficient to authorize a route. Check the workspace, current owned role, exact session and generation. If the signed operation fails, stop without changing channels. The plugin requests no `sessions.fullAccess` permission.

## 1. Security objective

A second client on the same account must not be able to:

- select another workspace and act as its TARS;
- forge `sender`, `sessionId`, `role`, `claimEvidence`, or a workspace-key environment value;
- claim or release another session's role;
- submit lifecycle work for an out-of-scope session;
- read mailbox bodies addressed to another role or workspace.

Environment variables, workspace paths, hook labels, same-user IPC credentials, and plaintext tool fields are selectors only. They are never proof of identity.

The boundary addressed here is untrusted callers and identity confusion across clients. It does not claim protection against a fully compromised OS account where an attacker can read client private keys, replace executables, or control the ZCode process itself. Such a compromise reduces the system to its last remaining protection: the operator and Desktop authority checks.

## 2. Principal model

A principal has this immutable identity tuple:

```text
(workspaceKey, sessionId, role, principalGeneration, publicKeyFingerprint)
```

Session and role claims are separate from the key registration. Changing any part creates a new principal binding, never silent reassignment of the old one.

Public registration metadata:

```json
{
  "schemaVersion": 1,
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "role": "TARS",
  "principalGeneration": 4,
  "keyId": "ed25519_<key-fingerprint>",
  "publicKey": "<base64url-public-key>",
  "state": "pending-verification",
  "registeredAt": "<RFC3339-UTC>",
  "verifiedAt": null,
  "evidenceCode": "principalPendingVerification"
}
```

The public key is not a bearer token. Authentication uses a signature from the corresponding private key. The key ID, fingerprint, algorithm, principal state, and generation are metadata allowed in local diagnostics. Signatures and private key material are never logged.

Use Ed25519, available in Go's standard library and suitable for narrow host-to-supervisor proofs. New algorith is not secretly negotiated from caller strings.

## 3. Key creation and registration

The local client hook or front end creates its key in a private client-owned filesystem location with `0700` directories and `0600` files. This location is outside the repository and is never copied between workspaces.

A new public key starts `pending-verification`. It may not call privileged operations merely because it is present in a config file, environment value, or tool argument.

For the first TARS in a workspace, verification requires:

1. A real native session list entry matching exact workspace and session ID.
2. A host-derived activation record for that session.
3. An explicit setup or operator confirmation of the new principal binding.
4. A signed proof from the client process holding the key.

For subsequent roles, TARS normally makes a signed delegation request naming exact child session, role, public key fingerprint, workspace, parent claim generation, and child principal generation. BRAND may sign a delegation only for incident-scoped COOP in an open incident it currently leads in that workspace; its request must additionally carry the open incident ID, current claim generation, and incident-scoped fix-chip identity. The supervisor independently verifies delegator, incident authority, workspace, role, and claim generation before recording `pending-principal`. The child's host-observed claim still has to match every field before activation. A process cannot promote itself to a crew role merely by possessing an arbitrary self-created key. Delegation never makes a child ready or widens that fix-chip authority.

A new principal does not inherit workspace authority just because its `workspaceKey` or `sessionId` already exists. Activation verifies it again rather than assuming continuity.

## 4. Connection challenge

Before privileged calls, the front end invokes `connection_start` with `keyId` only. It receives a per-instance connection ID and a cryptographically random server nonce of at least 256 bits:

```json
{
  "connectionId": "<opaque-instance-bound-id>",
  "serverNonce": "<base64url-random-256-bit>",
  "protocolVersion": "1",
  "proofAlgorithm": "Ed25519",
  "expiresAt": "<RFC3339-UTC-short-deadline>"
}
```

The nonce belongs to one supervisor instance generation and one pending connection proof. It is short lived, single use, and invalidated on successful proof, timeout, connection close, and core restart. No nonce is shared across projects or repeated between generations.

The client then makes a `connection_proof` containing:

```json
{
  "connectionId": "<id-from-connection_start>",
  "clientNonce": "<base64url-random-256-bit>",
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "role": "TARS",
  "principalGeneration": 4,
  "keyId": "ed25519_<key-fingerprint>",
  "proofAlgorithm": "Ed25519",
  "signature": "<base64url-signature>"
}
```

The signed canonical message includes the schema version, connection ID, both nonces, all identity fields, principal generation, key ID, and algorithm. Use deterministic length-prefixed byte encoding for string fields, not ambiguous string concatenation, locale-dependent encoding, or ad hoc JSON serialization.

The server validates the signature against the active registered public key and repeats all registry lookup and scope checks. A valid signature for an unregistered identity yields `principalUnknown`, not a new claim. Mismatched connection generation, nonce, key, workspace, session, or role yields `principalProofRejected` without side effects.

### 4.1 Canonical connection-proof bytes and success result

`connection_proof` uses standard Ed25519 over the following exact bytes. It does not use the different `REQUEST-PROOF-V1` header used by subsequent MCP tool calls. There is no prehash step.

```text
INTERSTELLAR-SUPERVISOR/CONNECTION-PROOF-V1
+ uint32BE(schemaVersion = 1)
+ lp16(connectionId)
+ fixed32(serverNonce)
+ fixed32(clientNonce)
+ lp16(workspaceKey)
+ lp16(sessionId)
+ lp8(role)
+ uint64BE(principalGeneration)
+ lp16(keyId)
+ lp8(proofAlgorithm = "Ed25519")
```

The domain prefix is exact ASCII `INTERSTELLAR-SUPERVISOR/CONNECTION-PROOF-V1`, followed by exactly one LF byte (hex `0A`). Every remaining encoded field is then concatenated with no additional textual separator.

Encoding is normative:

- `uint32BE(v)` is exactly 4 bytes, unsigned big endian, without a sign or padding. Version 1 is `00 00 00 01`.
- `uint64BE(v)` is exactly 8 bytes, unsigned big endian, in the range 0..18446744073709551615.
- `lp16(text)` is a 2-byte unsigned big-endian length `N`, then exactly `N` UTF-8 bytes. No NUL terminator.
- `lp8(text)` is a 1-byte unsigned length `N`, then exactly `N` UTF-8 bytes. Its value must fit one byte; role names use bounded ASCII.
- `fixed32(bytes)` is exactly the 32 nonce bytes with no length prefix. Nonces are decoded base64url binary bytes, never signed as their textual base64 form.

These application field limits are independent validation guards, not variable encodings:

| Field | Maximum bytes | Additional rule |
| --- | ---: | --- |
| connectionId | 128 | Previously issued by this supervisor instance. |
| serverNonce, clientNonce | exactly 32 | Match the active challenge. Never reused. |
| workspaceKey | 256 | Exact registered binding. |
| sessionId | 140 | Exact native `sess_` form and binding. |
| role | 32 | Existing role allowlist with exact uppercase ASCII role identifiers for this protocol version. |
| keyId | 128 | Existing registered public-key fingerprint. |
| proofAlgorithm | 32 | Exactly ASCII `Ed25519`. |

Integer values use network byte order without floating-point conversion. Unknown fields, missing version, length overflow, a short buffer, or any trailing bytes are rejected before signing or verification. Invalid UTF-8 and embedded NUL are also rejected. A parser must check the exact total byte count before computing the signature; a prefix match is not acceptance.

```text
signature = Ed25519.Sign(client private key, canonicalBytes)
```

After the server independently reconstructs those bytes and validates the signature, nonces, principal, workspace, role, and claim generations, the normal `connection_proof` result is:

```json
{
  "ok": true,
  "connectionId": "<accepted-id>",
  "principalGeneration": 4,
  "proofGeneration": 1,
  "principalState": "starting",
  "issuedAt": "<RFC3339-UTC>",
  "expiresAt": "<RFC3339-UTC>",
  "evidenceCode": "principalProofVerified"
}
```

`proofGeneration` is the accepted proof-chain generation required by all following privileged requests in this principal connection. It is not the role claim generation, native runtime generation, or an input operation ID. Advance it on explicit reauthentication, revocation, key rotation, workspace disable, and restart policy. Old signatures remain invalid after any of those transitions.

The initial `connection_start` response deliberately does not assert a proof generation: the proof has not yet been verified. It carries only the challenge metadata and deadline. The success result above is the sole issuance point for the new proof generation. Afterward, role state progresses from `starting` to `owned` when the host observes the claim, and to `ready` only after an independent native lifecycle confirmation.

A generic delegation child gets this same result shape with their own `proofGeneration`. Parent and child proof generations belong to different principal bindings, so a value of 1 on both does not imply shared identity, permission, or replay state.

A signed delegation request still uses the subsequent operator-request proof format in [Operator enrollment, proof, and reconciliation](10-operator-enrollment-proof-and-reconciliation.md). It does not replace this initial connection-proof contract; both are independently verified in the ordered activation flow.

The resulting authenticated connection context stores:

```text
principalBinding, proofGeneration, clientNonce, issuedAt, expiresAt, replayScope
```

After a short proof lifetime or any relevant claim change, require a fresh proof.

## 5. Request integrity and replay protection

Every privileged request includes `proof` with key ID, connection ID, request sequence, proof generation, timestamp, and signature.

Canonical signature material includes:

```text
schemaVersion
requestSequence
method
numeric-or-string JSON-RPC request id
connectionId
clientNonce
proofGeneration
timestamp
canonical-params bytes
```

The signature covers the actual params, not a separately trusted workspace or sender field. Canonical params use the validated strict schema's deterministic encoding. Unknown properties are rejected before signing or verification rather than being silently discarded.

The server tracks `(connectionId, requestSequence, proofGeneration)` and rejects duplicate sequence values, expired proofs, non-increasing timestamps beyond the clock-skew limit, and a generation older than the current connection state. Request-replay history is bounded and associated only with its live connection or short replay window.

Authentication is evaluated before deserializing message bodies or executing tool-specific side effects, but untrusted message content remains untrusted afterward.

## 6. Authorization model

The authenticated context supplies effective `workspaceKey`, `sessionId`, `role`, `principalGeneration`, and authenticity evidence. The caller may suggest selectors, but never override them. A supplied mismatched selector produces `workspaceScopeRejected`.

Tool authorization is explicit:

| Operation | Authorization rule |
| --- | --- |
| `workspace_bind` | Requires completed principal proof and exact scope matching on every crew-facing or shared MCP connection. First-run bootstrap is exclusively operator-invoked `supervisor setup` outside MCP, not a pre-proof MCP shortcut. |
| `route` | Effective sender is the authenticated role. Optional chip aliases are presentation labels bound to that role, not impersonation authority. Target must resolve in the authenticated workspace. |
| `role_claim` | Effective session and claim must match the authenticated principal plus an observed hook transition or valid pending delegation. `claimGeneration` and `claimEvidence` are server-derived, never caller-authored facts. |
| `role_release` | Only the current authenticated claimant can release itself. Replacement or forced removal requires a separate owner-approved administrative action outside the ordinary crew tool API. |
| `role_list` | Returns only claims in the authenticated workspace, subject to that caller's legitimate coordination scope. No global roster. |
| `keepalive` | A role can probe its currently claimed session. TARS may use `allCrew` only within its workspace and current claim generation. Other roles cannot use another workspace's roster or target roles they do not own. |
| `workspace_status` | Returns only the authenticated workspace's bounded metadata. An explicitly local operator UI can show multiple projects without granting that visibility to agents. |
| `event_list` | Returns only the authenticated workspace's allowed metadata. Session details are limited to coordination scope and contain no arbitrary bodies. |
| `mailbox_status` | Returns only the authenticated workspace's queue counters. No cross-workspace queue totals are exposed to agent callers. |
| `mailbox_read` | Default recipient only: effective session and role must match the addressed recipient. TARS gets no exception; it may read a body only when TARS or its exact session is that addressed recipient, with current-generation and workspace checks. Any other body fails with `mailboxConsumerRejected` before reading content. |
| crew-child delegation | TARS may delegate normal roles only in its current workspace and claim generation. BRAND may delegate COOP only for an incident it currently leads in the same workspace with an open incident ID, current claim generation, and exact fix-chip binding verified by the supervisor. It has no other delegation scope and no general crew-spawning authority. |
| service or registration mutations | Never normal crew calls. They go through explicit setup or operator UI, not a TARS or BRAND signature alone. |

The signature authenticates the caller, not the authority of the requested product action. Existing role policy still decides external effects, merges, deploys, credentials, spending, and owner gates.

## 7. Shared user-scope MCP registration

Shared user-scope registration is restricted to connection information and explicitly non-sensitive service metadata by default. It supplies no authenticated workspace identity and therefore cannot invoke `route`, role claim or release, `keepalive`, raw `mailbox_read`, `workspace_status` project details, or other workspace-scoped mutations.

A literal `INTERSTELLAR_WORKSPACE_KEY` on a workspace-scoped entry selects the intended namespace only. It is not a credential and cannot lift the principal proof requirement. An attacker changing it receives only service handshake metadata from the whitelisted `connectionInfo`, `connection_start`, and `connection_proof` calls. No project identity, setup details, workspace metadata, path, roster, mailbox body, or privileged action is returned without the matching verified principal.

Any workspace-scoped front end that cannot complete proof must run in fail-closed mode:

- allow only `connectionInfo`, `connection_start`, and `connection_proof`, restricted to service handshake metadata with no project-specific setup information;
- reject target, sender, role, lifecycle, setup, body-reading, and workspace-details operations as `principalProofRequired`;
- emit no mailbox writes and no native lifecycle actions;
- never convert an environment or hook-provided claim into authority.

Do not leave a global fallback that performs privileged work under a caller-selected workspace.

## 8. Principal changes and revocation

Principal revocation is explicit and generation fenced:

- Revocation creates a tombstone with key fingerprint, identity tuple, effective generation, timestamp, and evidence code.
- Newer claims cannot be replaced by requests signed with an older principal generation.
- Revoking TARS does not revoke other roles' existing claims automatically. Each continues to be limited to its own workspace and its normal role authority.
- Changing a role requires release plus new verified principal registration, not a public key swap.
- Public key rotation requires a fresh verification transition with overlap only if explicitly configured. No unsigned rotation request is accepted.
- Stale proof caches are discarded on core restart, principal revocation, workspace disable, and claim-generation advance.

Tray approval of principal changes, if provided, is a direct local operator action. It is not accepted when proposed by agent text, tray notification callbacks, or model output.

## 9. Failure codes and public evidence

Use the following fixed codes without including signatures, keys, proof bytes, private workspace paths, or callback bodies:

- `principalUnknown`
- `principalPendingVerification`
- `principalProofRequired`
- `principalProofRejected`
- `principalRevoked`
- `principalGenerationStale`
- `connectionNonceRejected`
- `requestReplayRejected`
- `workspaceScopeRejected`
- `mailboxConsumerRejected`
- `delegationRejected`

Operator diagnostics include principal state, key fingerprint, role, workspace key, proof generation, and a generic rejection reason where useful. These fields do not supply the proof and must not be accepted as authentication on a later call.

## 10. Required adversarial verification

Create two independent same-user clients, each with its own key, filesystem location, and intended workspace. Prove:

1. A client with no matching registered principal cannot perform mutations even when its environment names the other workspace.
2. A signature generated by client A for workspace A cannot authorize workspace B's route, claim, release, lifecycle, or mailbox read, even if A changes selectors after signing.
3. A valid route requires the effective sender to come from the proof; a mismatched `sender` argument changes nothing and is rejected.
4. A key holder cannot impersonate TARS in its own workspace by writing `role: TARS` or inventing `claimEvidence`. It still needs the observed activation or valid delegation.
5. A claimant cannot release a newer claimant with an old generation.
6. One mailbox recipient cannot read another role's body in the same workspace, and neither recipient can read the other workspace's mailbox.
7. Nonce reuse, request replay, stale proof, system clock skew beyond policy, core restart, and revocation all fail closed.
8. A real current TARS can delegate a valid child role in its workspace and no other.
9. BRAND can delegate COOP for its own current incident within the same workspace. The same request fails for a different role, a foreign or closed incident, a different workspace, a missing incident ID, incomplete proof, or a fix chip exceeding incident scope.

These tests become mandatory before enabling production mutating MCP calls. Until they pass, the service is read-only metadata-only for all untrusted front ends.
