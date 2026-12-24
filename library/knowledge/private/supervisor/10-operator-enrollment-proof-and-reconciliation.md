# 10. Operator enrollment, proof fixtures, and reconciliation

> Category: Operator Enrollment and Reconciliation | Version: 1.0 | Date: December 2026 | Status: Draft

First-TARS and child delegation flows, signed envelopes, retained-state export, and exception resolution.

**Related:**
- [09-authentication-and-authorization](09-authentication-and-authorization.md)
- [05-supervisor-api-and-mailbox](05-supervisor-api-and-mailbox.md)
- [04-lifecycle-and-native-protocol](04-lifecycle-and-native-protocol.md)

This chapter supplies the concrete operator and wire surfaces required by [Authentication and authorization](09-authentication-and-authorization.md), [Mailbox and API](05-supervisor-api-and-mailbox.md), and [Lifecycle recovery](04-lifecycle-and-native-protocol.md).

## Current menu bar entry points

On macOS, **Bind Workspace** verifies a local project and **Start Crew** enrolls missing members. An existing member record can support a resumed enrollment only when its identity and session still match. The controller checks the current generation before opening a conversation. An open action cannot grant a claim, create a session or send a message. See [the enrollment controller](../../../../supervisor/cmd/supervisor/crew.go) and [navigation checks](../../../../supervisor/cmd/supervisor/panel.go).

## 1. Enrollment and delegation storage

In addition to the paths in [State, identity, and registration](03-state-identity-and-registration.md):

| Purpose | Location template |
| --- | --- |
| Public principal registration | `${STATE_ROOT}/projects/<workspace-key>/principals/<principal-id>/registration.json` |
| Principal revocation tombstone | `${STATE_ROOT}/projects/<workspace-key>/principals/<principal-id>/revocation.json` |
| Pending delegation | `${STATE_ROOT}/projects/<workspace-key>/delegations/<delegation-id>.json` |
| Delegation decision receipt | `${STATE_ROOT}/projects/<workspace-key>/delegations/<delegation-id>.receipt.json` |
| Pending proof handshake state | `${STATE_ROOT}/projects/<workspace-key>/proofs/<connection-id>.json` |
| Operator ambiguity receipt | `${STATE_ROOT}/projects/<workspace-key>/receipts/<operation-id>.json` |
| Private retention export | `${USER_HOME}/Library/Application Support/Interstellar Supervisor/exports/<export-id>/` |
| Client-owned private key material | `${USER_HOME}/Library/Application Support/Interstellar/identities/<principal-id>/` |

Client and state data directories are `0700`; private files are `0600`. Principal IDs and delegation IDs are opaque hashes derived from their full workspace/session/role/generation/fingerprint identity, not path fragments copied from callers.

Private key files never enter `STATE_ROOT` accessible to the supervisor's read APIs. Client key material never enters exports, transfer archives, logs, MCP responses, tray exports, or repository fixtures. Public registration hashes are not proof of a current claim. Pending proof files are short lived and single use, purged on successful verification, expiry, revocation, or restart.

Storage errors or missing registration locations cause `principalProofRequired` on mutations and `mailboxConsumerRejected` on body reads. Create missing enrollment directories from an explicit operator action only, not from an unauthenticated message.

## 2. Operator surface

These are local operator commands, not general crew MCP calls. They never generate model work. By default each returns a preview. An actual state transition requires `--apply`, followed by validation and a durable receipt.

| Command surface | Responsibility |
| --- | --- |
| `supervisor identity generate --binding <BINDING_JSON> --session-id <ID> --role TARS` | Create a local client key and public enrollment candidate; does not claim TARS. |
| `supervisor identity enroll --request <REQUEST_JSON>` | Register first-TARS candidate after operator confirmation and return its pending-proof context. |
| `supervisor identity activate --request <PROOF_JSON>` | Verify signed host activation and mark principal `starting`. No key-less activation is allowed. |
| `supervisor identity delegate --request <DELEGATION_JSON> --parent-proof <PROOF_JSON>` | Record valid TARS or incident-scoped BRAND delegation pending the child host claim. |
| `supervisor identity activate-delegation --delegation <ID> --child-proof <PROOF_JSON>` | Verify child observation and delegation fences; move role claim to `starting`, then hook confirmation to `owned`. |
| `supervisor identity revoke --principal <ID> --generation <N>` | Create revocation tombstone and advance proof generation. Atomic with all relevant proof invalidations. |
| `supervisor reconcile inspect <MESSAGE_ID>` | Inspect operation and history metadata for an ambiguous send. Body requires explicit operator selection. |
| `supervisor reconcile resolve <MESSAGE_ID> --receipt <RECEIPT_JSON>` | Resolve only against verified operation identity and native fences. |
| `supervisor mailbox export --request <EXPORT_JSON>` | Create manifest-hashed retention archive to a new private destination. |
| `supervisor mailbox retry <MESSAGE_ID> --after <RECEIPT_ID>` | Re-enqueue only addressed failure with preserved idempotency identity. |
| `supervisor mailbox clear-dead-letters --export <EXPORT_ID>` | Clear only dead-letter records covered by a verified export receipt. |

The normal crew-facing API exposes no alias for raw `session/send`, principal enrollment, service mutation, retention clearing, or ambiguous-send approval.

## 3. First TARS enrollment example

### 3.1 Operator request

`supervisor identity activate` consumes activation proof only after identity enrollment and confirmation produced a pending challenge. Public request context:

```json
{
  "schemaVersion": 1,
  "operation": "enroll-first-principal",
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "role": "TARS",
  "principalGeneration": 4,
  "keyId": "ed25519_<key-fingerprint>",
  "publicKey": "<base64url-public-key>",
  "proofAlgorithm": "Ed25519",
  "hostObservation": {
    "sessionRegistered": true,
    "workspaceMatchesBinding": true,
    "activationEvidence": "nativeActivationObserved"
  }
}
```

No `role: TARS` field on this request establishes TARS. That role comes from the confirmed activation or an already valid delegation after proof.

### 3.2 Operator approval transition

Enrollment response:

```json
{
  "principalId": "prin_<stable-identity-hash>",
  "state": "pending-proof",
  "connectionId": "<instance-bound-connection-id>",
  "serverNonce": "<base64url-single-use-nonce>",
  "proofAlgorithm": "Ed25519",
  "expiresAt": "<RFC3339-UTC>",
  "evidenceCode": "principalPendingVerification"
}
```

Only a pending nonce can activate that pending principal, but the nonce does not itself expand scope. The client processes its corresponding private key and received challenge, then returns a correctly framed `connection_proof` from [Authentication and authorization](09-authentication-and-authorization.md).

### 3.3 Activation outcome and ordered states

After proof succeeds:

```json
{
  "principalId": "prin_<stable-identity-hash>",
  "workspaceKey": "ws1_<20-hex>",
  "sessionId": "sess_<opaque-id>",
  "role": "TARS",
  "state": "starting",
  "principalGeneration": 4,
  "proofGeneration": 1,
  "evidenceCode": "principalProofVerified"
}
```

The required transition order is:

```text
interactive-compatible workspace binding
  -> generated client key
  -> operator-confirmed public registration candidate
  -> pending-proof
  -> client activation proof verified
  -> starting principal
  -> actual hook claim observed
  -> owned role claim
  -> native lifecycle ready
```

Any skipped step leaves the next credential invalid. A client with a key but no signed proof cannot reach `starting`. A verified principal without actual hook observation is not `owned`. An owned role without a fresh native ready snapshot is not `ready`.

## 4. TARS-to-child delegation example

TARS has already passed proof and currently owns TARS in this workspace. This delegation request creates a pending child registration, not a ready worker:

```json
{
  "schemaVersion": 1,
  "operation": "delegate-principal",
  "delegationId": "deleg_<stable-delegation-hash>",
  "workspaceKey": "ws1_<20-hex>",
  "parent": {
    "principalId": "prin_<parent-identity-hash>",
    "role": "TARS",
    "sessionId": "sess_<parent-opaque-id>",
    "claimGeneration": 4
  },
  "child": {
    "sessionId": "sess_<child-opaque-id>",
    "role": "COOP",
    "principalGeneration": 1,
    "publicKey": "<base64url-child-public-key>",
    "proofAlgorithm": "Ed25519",
    "scope": "<bounded-chip-or-role-scope>"
  }
}
```

For this local operator CLI delegation, the signing mapping is explicit:

```text
method = operator.identity.delegate
rpcIdType = operation
rpcId = <delegationId>
params = <entire DELEGATION_JSON>
```

Only `operator.identity.delegate` may use `rpcIdType=operation`. It is a local CLI action, not an MCP or JSON-RPC invocation. The canonical params object is the complete example above without any embedded parent proof. `--parent-proof <PROOF_JSON>` is the exclusive parent proof location; `parent.proof` no longer exists. Parent and child signatures are not nested.

The parent signs with the standard canonical-request encoding below, not the initial connection-proof frame. The supervisor verifies parent ownership, workspace, child binding, claim generation, and scope, then returns:


```json
{
  "delegationId": "deleg_<stable-delegation-hash>",
  "state": "pending-child-observation",
  "principalGeneration": 1,
  "evidenceCode": "delegationPendingChildObservation"
}
```

After the pending registration, the child client supplies `connection_proof` plus the native host observation proving exact child session and role. Its normal connection-proof result returns `proofGeneration: 1` and `principalState: starting`, just like initial TARS activation. This proof generation belongs to the child's own authenticated connection. `activate-delegation` accepts only a matching child key, pending delegation, workspace, and both current generations. It advances to `starting`, then the actual hook confirmation to `owned`.

BRAND uses `parent.role: BRAND` and adds `incidentId`, `incidentState: open`, and an exact `fixChipBinding`. The child role must be COOP in the same workspace and incident scope. Everything else in the verification sequence is identical. Any deviation returns `delegationRejected` before a pending delegation is created.

## 5. Privileged MCP envelope and proof schema

Every privileged tool argument contains an application object plus a top-level `proof` member. There is no alternate header, metadata-only proof, query argument, or hidden authorization context accepted by another tool.

```text
ToolArguments = {
  ...strictToolFields,
  proof: {
    schemaVersion: 1,
    connectionId: string bounded 1..128,
    requestSequence: uint64 > 0,
    clientNonce: base64url 32 bytes,
    timestampMs: int64 UTC milliseconds,
    proofGeneration: uint64 >= 1,
    keyId: bounded registered key identifier,
    algorithm: "Ed25519",
    signature: base64url raw 64-byte Ed25519 signature
  }
}
```

`connectionInfo`, `connection_start`, and `connection_proof` use their explicitly documented pre-proof shapes instead. `connectionInfo` is not privileged and does not carry workspace data. All other tools require this `proof` member in their strict input schemas.

The supervisor derives effective identity from the completed connection proof, then verifies the request signature against actual other tool params. The application fields must not contradict the authenticated session, workspace or role. `claimEvidence`, an authorization flag, a `verifiedCaller` flag, or a changed sender cannot substitute.

### 5.1 Canonical bytes

Use the exact header sequence below, in this exact field order:

The signed header contains these fields in exactly this order, with one LF byte after each field, including `params`:

1. Domain separator `INTERSTELLAR-SUPERVISOR/REQUEST-PROOF-V1`.
2. `schemaVersion` as an unsigned decimal integer.
3. `method` as the exact ASCII tool name.
4. `rpcIdType` as ASCII `integer` or `string` for JSON-RPC calls, or the restricted `operation` type only for `operator.identity.delegate`.
5. `rpcId` as its typed lexical identifier: decimal number, exact string ID, or exact delegation ID for that single operator action.
6. `connectionId` as a UTF-8 string.
7. `requestSequence` as an unsigned decimal integer.
8. `proofGeneration` as an unsigned decimal integer.
9. `clientNonce` as base64url text.
10. `timestampMs` as a signed decimal integer of UTC milliseconds.
11. `workspaceKey` as a UTF-8 string.
12. `sessionId` as a UTF-8 string.
13. `role` as a UTF-8 string.
14. `principalGeneration` as an unsigned decimal integer.
15. `keyId` as its UTF-8 string.
16. `params` as RFC 8785 canonical JSON bytes, followed by the terminal LF that is part of the signature.

Numeric RPC IDs use canonical decimal representation without a decimal point, exponent, plus sign, leading zero padding, or floating-point coercion. String RPC IDs are tagged as strings in the header; their JSON representation inside canonically encoded application params also retains its type. Integer `1` and string `"1"` therefore produce different signature material and cannot share a valid signature.

There is no text after `params` other than its required terminal LF. The normative ASCII form is the exact message in the golden fixture below. Any binary transport that uses length-prefixed fields must encode each typed field and its exact UTF-8 byte length independently; it cannot infer lengths from source substrings or concatenate extra metadata into the signature.A proof connection is short lived, with default maximum age 120 seconds and a separate request-replay window of 5 minutes. `timestampMs` must increase for each new request sequence inside a proof generation, apart from a bounded, explicitly configured wall-clock skew of 5000 ms. Sequence 1 is valid on the first proof request; subsequent sequences are strictly increasing and each accepted once. Duplicate sequence, stale timestamp, old connection, old proof generation, revoked key, or reuse after restart fails closed.

## 6. Public golden signature vector

This vector uses an intentionally public test key. It contains no secret seed or live authority. Compute the canonical message exactly as written, including the single trailing LF after the last `params` field.

### 6.1 Public algorithm and key

```text
proofAlgorithm = Ed25519
digestAlgorithm = SHA-256
keyId = ed25519_Vkdap1RjR0wChd9dvyvKtw
publicKey = A6EHv_POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg
```

The nonce is:

```text
AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=
```

The application params, serialized with RFC 8785 and without the top-level proof member, are:

```json
{"idempotencyKey":"fixture_key_000001","kind":"handoff","sender":"TARS","targetRole":"TARS","text":"Test signed privileged envelope","workspaceKey":"ws1_0123456789abcdef0123"}
```

The decoded application argument also carries the required `proof` member with `schemaVersion: 1`, `connectionId: conn_golden_001`, `requestSequence: 1`, `proofGeneration: 4`, `timestampMs: 1797238445314`, `algorithm: Ed25519`, and the signature below. Its signing principal is `TARS` in the named fixture workspace with principal generation 4.

### 6.2 Exact canonical message

```text
INTERSTELLAR-SUPERVISOR/REQUEST-PROOF-V1
schemaVersion=1
method=route
rpcIdType=integer
rpcId=1
connectionId=conn_golden_001
requestSequence=1
proofGeneration=4
clientNonce=AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=
timestampMs=1797238445314
workspaceKey=ws1_0123456789abcdef0123
sessionId=sess_golden000001
role=TARS
principalGeneration=4
keyId=ed25519_Vkdap1RjR0wChd9dvyvKtw
params={"idempotencyKey":"fixture_key_000001","kind":"handoff","sender":"TARS","targetRole":"TARS","text":"Test signed privileged envelope","workspaceKey":"ws1_0123456789abcdef0123"}
```

The last JSON character is followed by exactly one LF byte, then the documentation fence. It is part of the signed bytes.

### 6.3 Expected digest and signature

```text
digest = 0ac9c6335a587e2dae0221274d8625be1498681f0935579a04718f5e37a81dae
```

```text
signature = Slbwr7hQO6EYZtLnA-2H5IivmJKEliCS0BGA5ZsRxpRdjvIWhPTe6htujlXcyyyEiV6VHwD-QOYS58n8wfwqCw
```

The displayed signature decodes to exactly 64 raw bytes. Go's standard Ed25519 implementation verified these exact digest and signature bytes against the exact public key, with the terminal LF included.

A compatible implementation must verify the vector without adding whitespace after the canonical LF. Verification must then fail when one byte changes in the domain, request ID type, request ID, workspace, role, method, params, nonce, timestamp, generations, or signature. This fixture is test material only, never a principal registration.

## 7. Operator ambiguity resolution

`reconcile inspect` reads route and native operation metadata by exact message ID. It defaults to metadata only; `--include-body` is an explicit local operator action and never a model or remote-client authorization.

`reconcile resolve` accepts a receipt with exact outcomes, identity, and native fencing. The `resolution` enum is `confirmed-delivered`, `retry-now`, or `unresolved`.

```json
{
  "schemaVersion": 1,
  "operation": "resolve-delivery",
  "receiptId": "receipt_<stable-operation-hash>",
  "messageId": "msg_<stable-id>",
  "workspaceKey": "ws1_<20-hex>",
  "resolution": "confirmed-delivered",
  "nativeOperationId": "<independently-observed-operation-id>",
  "nativeGeneration": 2,
  "nativeRevision": 5,
  "historyObserved": true,
  "receiptHash": "<sha256-of-these-fields>"
}
```

The outcomes are strictly defined:

1. `confirmed-delivered` is permitted only when the exact route message maps to the same independently observed native operation ID, actual history, current generation, and any available revision. It becomes `delivered`. A failed fence or ambiguous mapping cannot choose this outcome.
2. `retry-now` explicitly authorizes one new native send attempt by the operator. It moves `reconcileRequired` to `readyToSend`, preserving message ID and idempotency key while attempts increase by one. The uncertainty is retained in evidence rather than turned into delivery. A successful admission records the new native operation ID and links it to this resolution receipt. Stale claims, changed execution, unaddressed scope/model/permission errors, changed body, missing receipt, or native busy state return `retryRejected` without forcing a turn.
3. `unresolved` confirms that delivery was not proven and no automatic retry is allowed. It becomes `deadLetter` with `unresolvedDelivery` as its cause code and never claims success. A later `supervisor mailbox retry` is an administrative retry of that named dead-letter record and requires the resolution and remediation receipts after its cause is addressed.

Every receipt contains receipt ID, workspace, operation kind, identity hashes, native generation/revision when required, actor generation, timestamp, and resulting state. Resolution and receipt persistence are one durable transition, with no receipt emitted for a failed state change. Repeated supervisor messages and concurrent Desktop posts cannot prove operation identity by matching text.

## 8. Retention export and cleanup

`mailbox export` accepts a workspace key, allowed state filters, optional date range, a new private destination directory, and a maximum archive byte budget. The destination is created only after checking no existing content, safe canonical parent, `0700` directories, `0600` files, and no symlink component. Refuse any reused or nonempty directory.

Export receipt:

```json
{
  "exportId": "export_<stable-hash>",
  "workspaceKey": "ws1_<20-hex>",
  "state": "verified",
  "manifestHash": "<sha256-of-sorted-entry-hashes>",
  "entryCount": 421,
  "byteCount": 1048576,
  "destinationHash": "<sha256-of-private-destination-id>",
  "createdAt": "<RFC3339-UTC>"
}
```

`mailbox clear-dead-letters` requires this verified receipt and recalculates coverage independently before deleting only dead-letter rows it fully contains. No pending, sending, or `reconcileRequired` record is cleared with it. Hash, count, bytes, workspace, or content mismatch leaves every source row intact and returns `archiveMismatch`.

Operational log rotation needs no such approval only when it discards old, non-authoritative diagnostic metadata under the configured retention policy. It cannot discard route evidence or mailbox confirmation records under the guise of logging.

## 9. Positive and negative fixtures

Implement these fixtures before activation:

1. Generate a key and enroll first TARS using the full ordered state sequence.
2. Reject self-claimed TARS with only public key text and no signed activation.
3. Reject a valid parent delegation when child observation, workspace, or claim generation differs.
4. Allow BRAND only for the verified current incident and COOP child. Reject anything else by the same BRAND principal.
5. Verify the public signature vector, then alter a single byte in each signed field and demand rejection.
6. Repeat identical route bodies while a distinct Desktop post occurs. With no operation correlation, require `reconcileRequired` and no auto-send.
7. Export and clear dead letters only after a valid receipt. Prove bad hash, reused destination, over-budget content, wrong workspace, partial export, and pending coverage all fail closed.
8. Revoke a principal during request replay. Old connection, old proof generation, old sequence and even correctly calculated old-request signatures must be rejected.
