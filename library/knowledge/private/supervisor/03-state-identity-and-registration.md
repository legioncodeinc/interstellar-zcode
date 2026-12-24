# 03. State, identity, and registration

> Category: State and Registration | Version: 1.0 | Date: December 2026 | Status: Draft

Portable state formats, workspace identities, mailbox records, MCP and hook registration, and storage limits.

**Related:**
- [09-authentication-and-authorization](09-authentication-and-authorization.md)
- [05-supervisor-api-and-mailbox](05-supervisor-api-and-mailbox.md)
- [10-operator-enrollment-proof-and-reconciliation](10-operator-enrollment-proof-and-reconciliation.md)

All names below are portable placeholders resolved by setup. They are not literal user configuration. No checked-in artifact contains a developer's home directory, node installation path, real session ID, private workspace name, or provider credential.

## 1. Filesystem locations

macOS uses per-user locations by default:

| Purpose | Location template |
| --- | --- |
| Application bundle | `${USER_HOME}/Applications/Interstellar Supervisor.app/` |
| Executable | `${APP_BUNDLE}/Contents/MacOS/interstellar-supervisor` |
| Supervisor configuration | `${USER_HOME}/Library/Application Support/Interstellar Supervisor/config.json` |
| Mutable state | `${USER_HOME}/Library/Application Support/Interstellar Supervisor/state/` |
| Local IPC socket | `${STATE_ROOT}/control/supervisor.sock` |
| Desktop extension socket | `${STATE_ROOT}/control/ui.sock` |
| ZCode package approval | `${USER_HOME}/Library/Application Support/Interstellar Supervisor/approval/` |
| Project bindings | `${STATE_ROOT}/projects/<workspace-key>/binding.json` |
| Role claims | `${STATE_ROOT}/projects/<workspace-key>/roster.json` |
| Mailbox entries | `${STATE_ROOT}/projects/<workspace-key>/mailboxes/<session-id>/<message-id>.json` |
| Health snapshots | `${STATE_ROOT}/projects/<workspace-key>/health.json` |
| Bounded event history | `${STATE_ROOT}/projects/<workspace-key>/events/<UTC-date>.jsonl` |
| Lock and connection generations | `${STATE_ROOT}/projects/<workspace-key>/locks/` |
| Operational logs | `${USER_HOME}/Library/Logs/Interstellar Supervisor/` |
| Optional launch agent | `${USER_HOME}/Library/LaunchAgents/inc.legion.interstellar.supervisor.plist` |
| Principal enrollment storage | Described in [Operator enrollment and reconciliation](10-operator-enrollment-proof-and-reconciliation.md) |

Use restrictive permissions (`0700` for private directories and `0600` for private files). State is never written into a repository, worktree, plugin cache, or application bundle. Each atomic write uses a unique same-directory temporary file, a flush appropriate to the store, a symlink-safe path check, and an atomic replace.

Future platform adapters should map the same logical roles to:

- Windows: `%LOCALAPPDATA%\Interstellar Supervisor\` for configuration and state, `%LOCALAPPDATA%\Interstellar Supervisor\Logs\` for logs.
- Linux: `${XDG_CONFIG_HOME:-~/.config}/interstellar-supervisor/`, `${XDG_STATE_HOME:-~/.local/state}/interstellar-supervisor/`, and the platform service manager selected by the operator.

Those locations are design proposals. Only macOS has a supported installation path.

## 2. Workspace identity

### Binding key

Use an opaque key with a versioned derivation:

```text
workspaceKey = "ws1_" + lowercase(hex(SHA256(canonicalIdentity))[0:20])
```

`canonicalIdentity` is UTF-8 JSON with schema name and identity fields in a fixed order. Use the first available source in this order:

1. An explicit persisted ZCode workspace identity, when supplied by the host.
2. Desktop project ID plus source server ID.
3. Canonical absolute workspace path plus source server ID.

Never use a checkout folder basename, branch name, current user, ephemeral process ID, or unverified caller-supplied path as identity. A moved workspace needs an explicit binding migration, not a silently different crew. Separate worktrees are distinct workspaces by default even when they belong to one repository.

Store the source evidence and a hash of the canonical workspace path in the binding. When a collision is detected, stop and resolve it against the stored identity rather than joining two projects.

### Workspace aliases

Aliases are UI-only references validated against an existing key. A new alias must not change key derivation, mailbox ownership, or approvals. Rebinding a workspace to another checkout is an operator-confirmed state migration with a fresh readiness check.

## 3. Binding and configuration formats

### `binding.json`

```json
{
  "schemaVersion": 1,
  "workspaceKey": "ws1_<20-hex>",
  "canonicalIdentity": {
    "kind": "desktop-project",
    "projectId": "<opaque-project-id>",
    "sourceServerId": "local"
  },
  "workspace": {
    "workspacePath": "<absolute-canonical-workspace-path>",
    "workspaceKey": "<host-workspace-key>"
  },
  "workspacePathHash": "<sha256>",
  "displayName": "<operator-approved-label>",
  "mode": "interactive",
  "interactiveCompatible": false,
  "enabled": false,
  "connectionGeneration": 0,
  "createdAt": "<RFC3339-UTC>",
  "updatedAt": "<RFC3339-UTC>"
}
```

`workspace.workspacePath` and `workspace.workspaceKey` have the native protocol meanings used during lifecycle activation. `projectId` is not interchangeable with a session ID.

A binding begins disabled and `interactiveCompatible: false`. It can be enabled only after trust, lifecycle, and bidirectional history checks are recorded as passing.

### Supervisor `config.json`

```json
{
  "schemaVersion": 1,
  "zcode": {
    "cliCommand": "<path-to-supported-zcode-or-stable-resolution>",
    "surface": "desktop"
  },
  "connection": {
    "connectTimeoutMs": 10000,
    "readyTimeoutMs": 60000,
    "probeTimeoutMs": 250,
    "sendTimeoutMs": 60000
  },
  "workspaceLimit": 50,
  "maxRoleClaimsPerWorkspace": 10,
  "mailbox": {
    "maxPendingPerWorkspace": 100,
    "maxPriorityPendingPerWorkspace": 20,
    "maxDeliveredRetainedPerWorkspace": 500,
    "maxDeadLetterRetainedPerWorkspace": 200,
    "maxBodyChars": 4000,
    "maxMessageBytes": 16384,
    "maxBytesPerWorkspace": 536870912,
    "reservedPriorityBytesPerWorkspace": 67108864
  },
  "retention": {
    "maxBytesAllWorkspaces": 1073741824,
    "reservedPriorityBytesAllWorkspaces": 268435456,
    "maxEventBytesPerWorkspace": 134217728,
    "maxEventFileBytes": 1048576,
    "maxConcurrentRecoveryOperations": 10
  },
  "lifecycle": {
    "enabled": false,
    "probeIntervalSeconds": 30,
    "baseBackoffSeconds": 5,
    "maxBackoffSeconds": 300
  },
  "logging": {
    "includeMessageText": false,
    "maxFileBytes": 10485760,
    "maxFiles": 5
  }
}
```

Non-secret configuration must refer to stable executable resolution rather than a versioned internal ZCode package path. Bootstrap may discover the installed app bundle or supported CLI, then cache validated metadata.

### Bounded retention and exhaustion behavior

The caps cover **all** message states, not just pending mail. Per-workspace and global counters both apply. Counts include mailbox bodies, required metadata, receipts, retries, and dead-letter records. No state is invisible because it was delivered.

- Routine traffic may use only routine per-workspace and global allocations. `maxPendingPerWorkspace` cannot consume the priority reserve.
- A separate priority reserve covers corrections. Global `reservedPriorityBytesAllWorkspaces` is available only to verified priority records, preserving acceptance when the routine aggregate is full.
- Routine or priority exhaustion rejects with `mailboxFull` or `priorityCapacityExhausted` without dropping existing work.
- Delivered records retain confirmation receipts. At their cap, only completed, reconciled records may be evicted oldest-first, and only after required receipts have been exported to an operator-approved private archive outside repositories. Unconfirmed entries are never evicted for space.
- Dead-letter records never expire automatically. At their cap, retries return `retentionFull` until an operator inspects, exports, and explicitly clears them.
- Let `R_w` be routine bytes in a workspace and `P_w` be verified priority bytes in that workspace. Candidate record size `B` includes the serialized body, required metadata, receipt, and retry fields. Routine traffic fails when `R_w + B > maxBytesPerWorkspace` or global routine usage exceeds `maxBytesAllWorkspaces`. Priority is admitted only when `P_w + B <= reservedPriorityBytesPerWorkspace` and its global priority usage fits `reservedPriorityBytesAllWorkspaces`. Priority usage charges only these two reserves, never routine quotas.
- `reservedPriorityBytesPerWorkspace` = 67108864 bytes (64 MiB), independent of the 536870912-byte routine cap. `reservedPriorityBytesAllWorkspaces` = 268435456 bytes (256 MiB). No priority overflow enters routine allocation.
- Evaluation order is schema/principal checks, idempotency comparison, pending capacity, retention, then delivery. Exact replay returns the existing receipt before a quota check. `mailboxFull` means routine capacity; `priorityCapacityExhausted` means a priority reserve is full; `retentionFull` means delivered/dead-letter retention needs an operator receipt; `storeFull` means global routine storage. A full routine store cannot reject a correction when both priority reserves remain available. Rows remain counted until confirmed eviction or cleanup.

### ACC-12 numeric boundary model

With `R_w` at exactly 536870912 bytes, global routine storage at exactly 1073741824 bytes, and priority usage zero, a fitting correction is admitted from priority reserve despite routine `storeFull`. If either priority-byte reserve is full, it fails with `priorityCapacityExhausted` and never consumes routine space. Tests use tiny fixture budgets with the same arithmetic, serialization, error precedence, and overflow handling rather than large physical files.
- Event files rotate by UTC day and per-file bytes, with `maxEventBytesPerWorkspace` as a hard ceiling across all daily files. Oldest operational metadata files can rotate out only under the configured metadata-retention policy. Crew ledgers and confirmation receipts are not disposable logs.
- Archives require explicit operator approval, private `0700` directories and `0600` files, fixed byte budgets, and a verified source-hash record before eviction. There is no silent archive-and-delete path.

Each cap has boundary and overflow tests. Cover global routine exhaustion with priority acceptance, delivered retention with unconfirmed receipts, dead-letter exhaustion, and aggregate disk usage at the cap.

## 4. Role claim format

Identity is workspace plus role, never role alone.

```json
{
  "schemaVersion": 1,
  "workspaceKey": "ws1_<20-hex>",
  "generation": 7,
  "claims": [
    {
      "role": "TARS",
      "sessionId": "sess_<opaque-id>",
      "state": "starting",
      "claimGeneration": 7,
      "claimedAt": "<RFC3339-UTC>",
      "lastObservedAt": "<RFC3339-UTC>",
      "connectionGeneration": 2,
      "lifecycle": {
        "state": "unloaded",
        "generation": 0,
        "revision": 0,
        "lastError": null
      },
      "evidenceCode": "roleClaimObserved"
    }
  ]
}
```

Only the existing role set is accepted. One role has at most one active claimant per workspace. A new claim may advance only the current generation. An observation older than the claim or connection generation is ignored and logged as `staleObservation`.

Claim observation and readiness are separate. Advance to `owned` after the role claim is verified by the local hook. Advance an individual session connection to `ready` only after native confirmation.

## 5. Mailbox record format

A mailbox entry stores the content required for delivery but logs only bounded metadata:

```json
{
  "schemaVersion": 1,
  "messageId": "msg_<sha256-of-idempotency-material>",
  "workspaceKey": "ws1_<20-hex>",
  "targetSessionId": "sess_<opaque-id>",
  "targetRole": "COOP",
  "sender": "TARS",
  "kind": "handoff",
  "priority": "normal",
  "text": "<untrusted-message-body>",
  "idempotencyKey": "caller_key_<opaque-id>",
  "payloadHash": "<sha256>",
  "sequence": 421,
  "state": "pending",
  "createdAt": "<RFC3339-UTC>",
  "attempts": 0,
  "nextAttemptAt": null,
  "lastErrorCode": null
}
```

Valid kinds include existing `progress`, `notice`, `handoff`, `owner-decision`, `blocker`, `checkpoint`, `gate`, `pass`, `fail`, `verdict`, `intervention`, `hold`, `deployed`, `deploy-verdict`, `incident`, `correction`, and `interruption`. `interruption` is priority queued handling, not instant cancellation.

Include a bounded sender allowlist, exact-target validation, global idempotency-key uniqueness per workspace, byte caps, and a conflict error for payload changes under an existing key. Keep priority-only reserve capacity at both mailbox and global persistence limits so full routine queues cannot reject urgent traffic.

## 6. Health and event formats

### Health snapshots

`health.json` contains only the latest bounded snapshot per workspace and connection:

```json
{
  "schemaVersion": 1,
  "workspaceKey": "ws1_<20-hex>",
  "state": "ready",
  "observedAt": "<RFC3339-UTC>",
  "connectionGeneration": 2,
  "sessions": [
    {
      "sessionId": "sess_<opaque-id>",
      "state": "ready",
      "generation": 1,
      "revision": 2,
      "wakeAttempted": false,
      "wakeSucceeded": false,
      "evidenceCode": "probeReady"
    }
  ]
}
```

Health records never prove reachability from a heartbeat timestamp alone. Preserve per-target failures and distinguish `unsupportedCapability`, `desktopProjectUnavailable`, `staleBinding`, `busy`, `timeout`, and `error`.

### Operational events

Event history is append-only JSONL, rotated by UTC day and bounded per file. Entry shape:

```json
{
  "at": "<RFC3339-UTC>",
  "workspaceKey": "ws1_<20-hex>",
  "code": "sessionReady",
  "sessionIdHash": "<sha256>",
  "connectionGeneration": 2,
  "sequence": 913,
  "details": {
    "nativeGeneration": 1,
    "nativeRevision": 2
  }
}
```

Do not log message bodies, provider headers, authorization material, decrypted content, tool results containing transcripts, or full prompts. `details` is a field allowlist, not arbitrary JSON.

## 7. Interstellar plugin registration

The existing repository plugin remains a normal ZCode marketplace plugin. Supervisor integration is additive; it does not change ZCode installation files or the plugin manifest's identity.

Repository catalog shape:

```json
{
  "name": "<marketplace-name>",
  "plugins": [
    {
      "name": "interstellar-zcode",
      "source": "./plugins/interstellar-zcode",
      "version": "<plugin-version>"
    }
  ]
}
```

Plugin manifest shape:

```json
{
  "name": "interstellar-zcode",
  "version": "<plugin-version>",
  "description": "Interstellar crew roles, protocol, commands, and hooks for ZCode",
  "skills": "./skills",
  "commands": "./commands",
  "agents": [
    "./agents/crew-tars.md",
    "./agents/crew-coop.md",
    "./agents/crew-murph.md",
    "./agents/crew-kipp.md",
    "./agents/crew-lady.md",
    "./agents/crew-moon.md",
    "./agents/crew-owel.md",
    "./agents/crew-ranger.md",
    "./agents/crew-brand.md",
    "./agents/crew-case.md"
  ],
  "hooks": "./hooks/hooks.json"
}
```

Keep supported `skills`, `commands`, `agents`, and `hooks` paths inside the plugin root. Plugin resources use `${CLAUDE_PLUGIN_ROOT}` in commands. Do not invent a desktop workspace interpolation token: setup computes and writes explicit project bindings.

## 8. Supervisor MCP registration

The user-scope MCP entry launches a front end, not a duplicate controller:

```json
{
  "mcp": {
    "servers": {
      "interstellar-supervisor": {
        "type": "stdio",
        "command": "<SUPERVISOR_BINARY>",
        "args": [
          "mcp",
          "--state-root",
          "<STATE_ROOT>"
        ],
        "env": {
          "INTERSTELLAR_SUPERVISOR_CONFIG": "<SUPERVISOR_CONFIG_FILE>"
        }
      }
    }
  }
}
```

Setup resolves placeholders using platform home discovery and the selected installation location. It never relies on shell expansion of `~` when the launcher does not provide a shell.

If a workspace-scoped MCP entry is desired, use `<repo>/.zcode/config.json` with this complete additive server object. The literal workspace key is precomputed through a validated hook or setup, not an undocumented interpolation token:

```json
{
  "mcp": {
    "servers": {
      "interstellar-supervisor": {
        "type": "stdio",
        "command": "<SUPERVISOR_BINARY>",
        "args": ["mcp", "--state-root", "<STATE_ROOT>"],
        "env": {
          "INTERSTELLAR_SUPERVISOR_CONFIG": "<SUPERVISOR_CONFIG_FILE>",
          "INTERSTELLAR_WORKSPACE_KEY": "ws1_<20-hex>"
        }
      }
    }
  }
}
```

The environment entry selects a namespace only. It is not an authentication claim. Principal proof remains mandatory for privileged calls. Shared user-scope front ends are restricted to service-only handshake metadata until proof.

ZCode MCP registration uses `env`, not `environment`, and `type`, not `remote`, for canonical new configuration. New sessions load registration at startup; do not claim active sessions reload MCP or hook commands automatically.

## 9. Lifecycle hook registration

The plugin registers four reference sections on both `SessionStart` and `UserPromptSubmit`, plus the `PreToolUse` ledger guard. These hooks recognize existing membership. **Bind Workspace** and **Start Crew** handle supervised setup separately. Add no unsupported `Notification`, `SessionEnd`, or prompt hook on macOS.

The user-config forms live under `hooks.events`; plugin hooks use the plugin manifest's hook shape. Both entries below include event names and command timeouts. ZCode hook entries have no `env` field, so the precomputed namespace travels in the command string. The `${CLAUDE_PLUGIN_ROOT}` token is expanded by the host; never replace it with a checkout-specific path.

Plugin hook manifest addition:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "INTERSTELLAR_WORKSPACE_KEY=ws1_<20-hex> node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" SessionStart",
            "timeout": 10
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "INTERSTELLAR_WORKSPACE_KEY=ws1_<20-hex> node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" UserPromptSubmit",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

For user-scope config instead, use the same two events in this additive form:

```json
{
  "hooks": {
    "enabled": true,
    "events": {
      "SessionStart": [
        {
          "hooks": [
            {
              "type": "command",
              "command": "INTERSTELLAR_WORKSPACE_KEY=ws1_<20-hex> node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" SessionStart",
              "timeout": 10
            }
          ]
        }
      ],
      "UserPromptSubmit": [
        {
          "hooks": [
            {
              "type": "command",
              "command": "INTERSTELLAR_WORKSPACE_KEY=ws1_<20-hex> node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" UserPromptSubmit",
              "timeout": 10
            }
          ]
        }
      ]
    }
  }
}
```

The actual registration builder receives a validated literal key from the supervisor. Hook event execution is bounded and fails open, but fail-open is not permission to treat a failed observation as authority. Appliers preserve every unrelated setting and unrelated hook entry through normalized comparison.

Optional service activation writes the launch agent only after setup verification and an operator choice. No installation step requires `sudo` or modifies `/Applications/ZCode.app`.
