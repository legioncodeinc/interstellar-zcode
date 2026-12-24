# 04. Lifecycle and native protocol

> Category: Protocol | Version: 1.0 | Date: December 2026 | Status: Draft

Native connection handshakes, lifecycle recovery, event evidence, and standard Ed25519 proof envelopes.

**Related:**
- [05-supervisor-api-and-mailbox](05-supervisor-api-and-mailbox.md)
- [08-delivery-and-acceptance](08-delivery-and-acceptance.md)
- [01-baseline](fixtures/baseline/01-baseline.json)

This chapter is the implementable protocol contract for the supervisor-to-ZCode boundary. It distinguishes native ZCode Protocol framing from crew-facing MCP JSON-RPC.

**Interactive Desktop path on macOS.** The native protocol below supports discovery, recovery, history verification and isolated protocol exercises. The extension performs visible session creation, navigation and sending. Use its operation identity to verify completion and check list and conversation events separately. A changed native event cursor does not refresh an open Desktop chat.

## 1. Two separate codecs

Crew-facing MCP uses standard JSON-RPC 2.0 over stdio. Native `zcode app-server` uses newline-delimited protocol objects that are not JSON-RPC 2.0.

### Native request

```json
{"id":1,"method":"runtime/capabilities","params":{}}
```

### Native success response

```json
{"id":1,"result":{"sessionLifecycleWorkspace":true,"sessionWorkspaceRouting":true}}
```

### Native error response

```json
{"id":1,"error":{"code":-32602,"message":"Invalid params","data":{"name":"ZodError"}}}
```

### Native notification

```json
{"method":"session/lifecycle/changed","params":{"sessionId":"sess_<opaque-id>","state":"ready","generation":1,"revision":2,"lastError":null}}
```

### Native host-to-client request

```json
{"id":"server-1","method":"session/requestRuntimePreferences","params":{"sessionId":"sess_<opaque-id>","scope":"runtime-materialization"}}
```

The native codec must support outbound requests, inbound responses, notifications, and independently interleaved host requests. IDs may be numbers or strings. Do not wrap native messages in a `jsonrpc` property: the native validator rejects that shape.

Use two decoder tracks:

1. A message with `method` is a call or notification; accept it even when its ID resembles a local request ID.
2. A message with matching `id` and no `method` is a response to a pending request and can carry `result` or `error`.

Use an incremental buffer, a line-size cap, schema allowlists, and pending-request timeouts. Close malformed or oversized output without executing it.

## 2. Connection setup

The interface exposed to actors is small:

```text
connect(binding, generation) -> Connection
connection.call(method, validatedParams, deadline) -> validatedResult
connection.close() -> drain or bounded cancellation
```

Setup launches the supported ZCode CLI, rather than importing ZCode packages:

```text
zcode app-server --cwd <registered-workspace-path> --surface desktop
```

This is an illustrative argument sequence, not code that accepts an arbitrary string. Execute an argv array directly, without a shell. Resolve ZCode only from an installation-derived app bundle or an explicitly approved distribution. Before execution, validate canonical location, expected ownership, a non-world-writable package, expected signing identity where signing is available, version metadata, and required capabilities. Ordinary PATH discovery is not sufficient proof of runtime identity.

The baseline also supports `--resume <sessionId>` for explicitly owned persisted session recovery. Do not use an interactive TUI as a hidden controller or model prompt.

## 3. Required capability gate

Always call:

```json
{"id":1,"method":"runtime/capabilities","params":{}}
```

The integration probe returned, among other capabilities:

```json
{
  "sessionLifecycleWorkspace": true,
  "sessionWorkspaceRouting": true,
  "independentPlanState": true,
  "highspeedCardOwner": true,
  "historyFirst": true,
  "pluginDiscoveryUi": true,
  "sessionDirectorySource": true,
  "residentRowsRange": true,
  "genUiContext": true,
  "worktreeCwd": true,
  "extensionInputSource": true,
  "conversationQuoteComment": true,
  "pluginExtensionSummary": true
}
```

Only the required fields should be asserted for a given feature. Preserve unknown additional capabilities as informative data, not permission to use new methods. On upgrade, record CLI version, observed capability set, and whether each required feature is enabled.

If a required capability is false or missing, return `unsupportedCapability`. Do not invent a private endpoint or bypass the protocol through the database.

## 4. Runtime preference responses

The supervisor is the outer host to the protocol client and must answer host requests while continuing other calls.

Observed requests included:

```json
{
  "id": "server-1",
  "method": "session/requestRuntimePreferences",
  "params": {
    "sessionId": "sess_<opaque-id>",
    "scope": "runtime-materialization"
  }
}
```

The first complete response accepted by the probe was:

```json
{
  "id": "server-1",
  "result": {
    "nativeSearchEnhancementsEnabled": false
  }
}
```

An empty `result: {}` was rejected with a schema error requiring `nativeSearchEnhancementsEnabled` to be a boolean. Copy configured non-secret preferences into a validated response rather than treating `{}` as a supported default. Record additional scopes and their schemas; do not guess unsupported preferences.

The server may continue with requests such as `interaction/requestOfficialMcpAuthHeaders` and `interaction/requestCredentialCipher`. These are not ordinary status calls. The initial production adapter must never reveal, persist, log, or return credential material. If it cannot satisfy the request through an explicitly approved host integration, return a structured unavailable failure and report its effect. Do not print callbacks or encrypted payloads in debug output.

A follow-up production decision is whether supervisor-owned runtimes should have a minimal MCP configuration for lifecycle-only connections. That setup requires separate authorization; do not silently change global plugin or credential configuration.

## 5. Provider configuration

Before a work send, refresh provider configuration with a nonempty reason:

```json
{
  "id": 2,
  "method": "provider/refreshRegistry",
  "params": {
    "reason": "Lifecycle recovery validation"
  }
}
```

Observed success:

```json
{"id":2,"result":{"refreshed":true}}
```

A missing `reason` fails schema validation. Refreshing does not by itself prove that a restored session's model is available. For a work send, resolve and validate a model against the current registry or host model inventory. Do not silently pick a different model.

Use the selection shape:

```json
{
  "modelSelection": {
    "providerId": "<configured-provider-id>",
    "modelId": "<configured-model-id>",
    "options": {
      "reasoningLevel": "high"
    }
  }
}
```

Keep restored model history separate from current availability. If resolution fails, preserve the message as pending and return a fixed `modelUnavailable` error. No substitute provider or model is chosen for the user.

## 6. Discovery and read calls

### Session discovery

```json
{"id":3,"method":"session/list","params":{"limit":200}}
```

A returned entry includes `sessionId`, `status`, `title`, and a `workspace` object with `workspacePath` and `workspaceKey`. Discovery may span projects. Always match the exact workspace binding before using a session.

### Lifecycle state

```json
{"id":4,"method":"session/lifecycle/getState","params":{"sessionId":"sess_<opaque-id>"}}
```

Observed unloaded shape:

```json
{
  "id": 4,
  "result": {
    "sessionId": "sess_<opaque-id>",
    "state": "unloaded",
    "generation": 0,
    "revision": 0,
    "lastError": null
  }
}
```

An unloaded result is a real runtime condition, not proof of a deleted session. A ready result carries a fresh generation and revision.

### History

```json
{"id":5,"method":"session/messages","params":{"sessionId":"sess_<opaque-id>","limit":20}}
```

Messages contain structured metadata, parts, synthetic context, role, and visibility fields. Public status should select only visible, bounded display data. For functional tests, compare exact user-visible message identity and body, not total history bytes or private system context.

## 7.1 `session/events` request and response

This shape was observed against `zcode 0.18.4`; it is PROVEN for that implementation baseline only. Version and redaction provenance is in [the sanitized baseline receipt](fixtures/baseline/01-baseline.json).

### Native request

```json
{
  "id": 8,
  "method": "session/events",
  "params": {
    "sessionId": "sess_<opaque-id>",
    "afterSeq": 100,
    "limit": 200
  }
}
```

Only these fields are supported by the observed schema. `sessionId` is required. `afterSeq` is an optional non-negative exclusive cursor: entries with `seq <= afterSeq` are skipped. `limit` is an optional positive integer, additionally capped at 200 by the adapter. Unknown cursor fields such as `beforeSeq`, `direction`, or arbitrary operation IDs are rejected instead of being repurposed.

If runtime is not ready, return `runtimeNotReady` and recover with `ensureReady` before history reads. An exhausted cursor returns `events: []` rather than an error.

### Observed native result envelope

```json
{
  "id": 8,
  "result": {
    "events": [
      {
        "eventId": "evt_<opaque-id>",
        "type": "<native-event-type>",
        "sessionId": "sess_<opaque-id>",
        "timestamp": 1797238445314,
        "seq": 101,
        "traceId": "<opaque-correlation-context>",
        "payload": {
          "state": "ready",
          "generation": 1,
          "revision": 2
        }
      }
    ]
  }
}
```

The `result` key contains the observed event-array payload described below. Each sampled event inside that array had the seven fields shown. `payload` is variable native JSON, not a stable public authorization schema.

### Ordering and identity

- `eventId` is the native event identity for deduplication. It is not an input ID for supervisor-send correlation.
- `seq` increases in native delivery order, but is not interchangeable with lifecycle generation, lifecycle revision, actor sequence, or another connection's sequence.
- `timestamp` is a native integer interpreted as UTC milliseconds. It is observation time, not authorization evidence.
- `traceId` is correlation context, not an owner decision, session ID, or operation ID.
- Lifecycle generation and revision come from `getState` and remain distinct fences. An older generation cannot advance state merely because an event sequence appears later.
- Event `sessionId` must exactly match the queried workspace-bound target or be rejected as `eventScopeRejected`.

Continue from `afterSeq=<last accepted seq>` only after confirming its `eventId`, session scope, and state constraints. Duplicate event IDs, differing content for duplicate IDs, malformed payloads, out-of-scope sessions, and unsupported mandatory types produce `invalidEvent` without advancing authoritative state. Capability-gate every new event type before consuming it.

Allowlisted input IDs, query IDs, operation IDs, or command IDs do not establish supervisor-to-native operation mapping merely by appearing in history. That association still needs the dedicated canary test in [Correlation before any retry](#81-correlation-before-any-retry). Without it, send recovery stays at-most-once with `reconcileRequired`.

Raw event payloads never appear in generic service status, tray output, metadata events, or diagnostic exports. Health snapshots contain only allowlisted event identity, state, generation, revision, cursor, and timestamp metadata.

### Runtime preferences and provider registry

These calls do not imply that model inference occurred. During startup, measure actual model request metrics and history. A lifecycle-only path must not include `session/send`.

## 7. Lifecycle recovery

The core keep-alive operation is:

```json
{"id":6,"method":"session/lifecycle/ensureReady","params":{"sessionId":"sess_<opaque-id>"}}
```

Observed success returns:

```json
{"id":6,"result":{"completed":true}}
```

Confirm it with another `getState`:

```json
{
  "sessionId": "sess_<opaque-id>",
  "state": "ready",
  "generation": 1,
  "revision": 2,
  "lastError": null
}
```

The actor then records `probeReady`. Acceptance and emission are not interchangeable: `completed: true` means the call completed. Readiness confirmation is the separate observation.

Lightweight state reads and runtime materialization require different budgets:

| Operation | Default ceiling | Why |
| --- | ---: | --- |
| Single metadata read | 250 ms | Fast liveness observation without blocking unrelated actors. |
| Connection setup | 10 s | Detect broken process startup. |
| `ensureReady` with host responses and recovery | 60 s | Runtime materialization can require host requests. |
| Workspace lifecycle batch | Bounded by actor deadlines | Never waits serially on every project in a global loop. |
| Work send | 60 s plus an explicitly measured drain | Prevent adapter shutdown from abandoning accepted work. |

The 250 ms read cap is not a cap for `ensureReady`. Do not close a process as soon as a prompt is accepted. Either await the matching completion state or perform an explicit documented handoff with reconciliation after disconnect.

## 8. Verified work-send envelope

The following example describes the native protocol. For an enrolled Desktop chat, use the [Desktop extension path](02-architecture-and-desktop.md#4-desktop-ownership-and-interaction). Never use this example to replay an uncertain delivery.

The successful tagged integration send used this shape:

```json
{
  "id": 7,
  "method": "session/send",
  "params": {
    "sessionId": "sess_<opaque-id>",
    "content": "<bounded-message-body>",
    "toolDenylist": ["<explicitly-denied-tool>"],
    "modelSelection": {
      "providerId": "<configured-provider-id>",
      "modelId": "<configured-model-id>",
      "options": {
        "reasoningLevel": "high"
      }
    }
  }
}
```

A success acknowledgement had this shape:

```json
{
  "id": 7,
  "result": {
    "accepted": true,
    "sessionId": "sess_<opaque-id>",
    "stateRevision": 1
  }
}
```

If the runtime is not active in that connection, send may fail with `Session is not active`. New app-server connections can discover a session yet show it as unloaded. Therefore `ensureReady` and the subsequent send use the same connection.

Do not treat `accepted: true` as a completed assistant response. This baseline acknowledgement supplies no operation-level input ID that the supervisor can later correlate unambiguously to history.

## 8.1 Correlation before any retry

An implementation may pass an optional native input ID only after a dedicated compatibility test proves both admission and history association. The successful baseline send did not supply or prove that behavior. Discovery of history metadata named `inputId`, `queryId`, or a command ID is not by itself proof that it can join a supervisor message to the native operation.

Before enabling automatic correlation, a canary test must establish all of the following:

1. A stable supervisor message ID maps to a native input or operation identifier accepted by the runtime.
2. The acknowledged response and persisted history expose that same identifier, including any expected revision.
3. The association is preserved after a clean client disconnect and supervisor restart.
4. The algorithm remains correct when the same body is sent repeatedly and when Desktop submits a different message concurrently.

Only then may recovery proceed as follows:

1. Persist the route message ID before attempting a native send.
2. Record the exact native operation ID and generation at admission.
3. Reconcile only on that native operation ID, with every matching fence checked.
4. Mark delivered only when that precise history association is present.
5. If any correlation field is missing or inconsistent, move the message to `reconcileRequired` instead of retrying.

Without this opt-in verified correlation, behavior is at-most-once. A timeout after admission leaves `reconcileRequired`; an operator must inspect the actual history and choose a resolution. Message text cannot identify an operation, because identical text may be an intentional independent send from the supervisor or a concurrent Desktop submission. No ambiguous match is permission to resend.

## 9. Failure mapping

Return fixed non-secret evidence codes. Preserve the native code separately in a restricted diagnostic field only when it cannot contain sensitive text.

| Observed condition | Supervisor outcome | Recovery rule |
| --- | --- | --- |
| Native request rejected because `jsonrpc` was added | `invalidProtocolEnvelope` | Fix the codec, not the session. |
| `proto.sessionNotFound` or `Session not found` for an exact stored ID | `staleBinding` | Verify binding and attempt one bounded `ensureReady`. |
| `runtimeNotReady` | `runtimeNotReady` | Recover on this connection before reading or sending. |
| Host runtime preference request times out | `hostPreferenceTimeout` | Answer the host request; do not retry blindly. |
| Provider model is unavailable | `modelUnavailable` | Refresh, resolve explicitly, and preserve the pending send as pending. |
| Session is not active | `runtimeNotReady` | Call `ensureReady` and send on that same connection. |
| Desktop says target is outside trusted scope | `desktopProjectUnavailable` | Register or open the project normally; never bypass trust. |
| Conflicting role claims | `roleClaimAmbiguous` | Stop that claim; do not pick one. |
| Changed execution or active prompt | `sessionBusy` | Preserve user work and queue or reconcile according to policy. |
| Required capability absent | `unsupportedCapability` | Continue safe state reads; stop only the affected operation. |

Do not require exact English error text when a stable native code is available. Preserve a generic non-secret code in public health and logs.

## 10. Keep-alive and interruption boundaries

Keep-alive is complete only after the ready observation. It must never send a ping prompt, keep-alive body, synthetic user turn, or standby instruction.

`interruption` currently means a priority mailbox record. It has reserved capacity and queue priority, but it is not proof of an interrupted generation. Any use of execution interruption requires a separately reviewed, consent-aware operation with an expected execution ID, current-generation validation, checkpoint behavior, and post-interruption reconciliation. It is not a default consequence of receiving a STOP message.
