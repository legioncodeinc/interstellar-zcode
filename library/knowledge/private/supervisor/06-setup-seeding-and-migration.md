# 06. Setup, seeding, and migration

> Category: Setup and Operations | Version: 1.0 | Date: December 2026 | Status: Draft

Installation, workspace seeding, launchd setup, legacy migration, upgrades, and rollback.

**Related:**
- [03-state-identity-and-registration](03-state-identity-and-registration.md)
- [07-security-concurrency-and-operations](07-security-concurrency-and-operations.md)
- [08-delivery-and-acceptance](08-delivery-and-acceptance.md)

**macOS only.** For an already provisioned installation, follow the [menu bar guide](../../../../plugins/interstellar-zcode/README.md#interstellar-supervisor-on-macos). Below, `supervisor` denotes the installed `interstellar-supervisor` binary. Examples with placeholders are templates for operators. Keep machine-specific paths and state out of version control.

## 1. Prerequisites

For the initial production release:

- A ZCode version whose `app-server` supports the required native lifecycle capabilities.
- ZCode Desktop with the intended project opened and trusted through its normal user flow.
- The Interstellar plugin installed from its repository marketplace under its existing identity.
- The macOS app bundle. The current minimum in the release metadata is macOS 13.0. See [packaging](../../../../supervisor/packaging/README.md) for targets and test limits.
- No administrator privileges. Install for one user, not system-wide.
- A working `node` command in the ZCode hook environment and the companion plugins. The Desktop extension needs `sessions.write` for supervised session actions.

Go is a build-time requirement only. A produced supervisor application must not require a Go toolchain at runtime.

## 2. Build and package

Use a user-local `.app` bundle containing the signed supervisor executable, tray icon, license notices, and version metadata. Reproducible builds must use trimmed paths so developer checkout locations do not enter the binary or manifests.

Use first-party or properly licensed tray artwork stored in the release source tree. Do not make the application depend on a live brand asset download.

Package two macOS architectures as selected by the release policy, with a universal bundle when practical. Code sign and notarize for distribution. Validate with:

```bash
codesign --verify --deep --strict --verbose=2 <APP_BUNDLE>
spctl -a -vv <APP_BUNDLE>
```

Do not instruct users to remove quarantine attributes, disable Gatekeeper, grant Full Disk Access, or run the app as root. Basic lifecycle control requires only normal user process, local file, and local IPC permissions.

Record hashes of the bundle and installer in release evidence. Dependency additions, especially the tray library, receive an independent supply-chain and license review before introduction.

## 3. First-run initialization

The build pipeline produces an app bundle. Provisioning the per-user service, ZCode package approval and plugin integration is a separate operator action. Use the [default paths](03-state-identity-and-registration.md) and the approved installed ZCode executable. Do not copy approvals, identities or bindings from another machine.

1. Verify the expected CLI path and its package approval and metadata. The menu bar uses `approval/approval.json` and `approval/zcode-package.json` beside the state directory.
2. Check that the service and extension are connected. Keep the intended local project open in ZCode with an idle task.
3. Choose **Bind Workspace**, select the exact folder and model, then confirm **Verify and Bind**. This creates a tagged verification task and checks one billable reply through separate connections.
4. Confirm the binding is enabled and interactive before enrollment. If verification fails, inspect the project and evidence before any retry. Routine lifecycle probes must never send prompts.

The CLI `setup` path takes explicit workspace, host, session, role and verification arguments. Omitting `--apply` selects a preview. A preview cannot prove live interaction. Project registration and writing a LaunchAgent have separate flags. See [the setup handler](../../../../supervisor/cmd/supervisor/operator.go).

## 4. Discovery and initial seeding

### Empty installation

Start with no enabled workspaces and no role claims. Discovery reads registered metadata without attaching to every accessible session. It presents a bounded candidate list and requires an operator selection.

Do not auto-bind every repository or assume every directory containing `.git` is a workspace. A candidate is eligible only after its project trust, identity, and runtime paths are resolved.

### Seeding a project

For each selected project:

1. Canonicalize the host-provided workspace binding and identity evidence.
2. Derive the workspace key and collision-check existing bindings.
3. Write `binding.json` and an empty generation-zero roster.
4. Set `interactiveCompatible` only after explicit proof.
5. Preserve existing role history when re-seeding rather than replacing it with a blank roster.
6. Generate a verification receipt containing key, checks, timestamps, code versions, and failure codes.

### Invoking a crew

Use **Start Crew** for a verified workspace. The confirmation distinguishes existing enrollments to resume from new tasks to create. Each new role gets one billable welcome turn. Resuming an existing role reuses its session without a new welcome. The service validates TARS and each child's signed delegation, host observation and claim generation. A regular `/interstellar` command alone cannot supply these proofs.

With all ten roles enrolled the primary button becomes **Test Crew**. Confirming it starts ten billable verification messages. Review the route, recipient mailbox and completed answer for each leg. See [enrollment and proof](10-operator-enrollment-proof-and-reconciliation.md).

If an identical TARS activation is repeated, reconcile it to the current claim. If another session seeks TARS in that workspace, return `roleClaimConflict`. Replacing it requires an explicit release and newer generation, not two active TARS processes.

## 5. Optional MCP registration

Setup writes a user-scope stdio MCP server entry using the installed executable and state root, as specified in the registration chapter. It may alternatively write a bounded workspace-scoped entry with a literal precomputed workspace key.

Do not use `environment` instead of `env`, a `remote` type instead of the canonical `stdio` form, undocumented `${cwd}` substitutions, or a command that relies on a shell expanding `~`. Validate that the resulting JSON preserves unrelated user settings before replacing it.

Use per-project literal workspace values only after the local hook or setup has supplied a validated binding. Shared user-scope MCP connections receive `INTERSTELLAR_SUPERVISOR_CONFIG`, not credentials or provider configuration. New sessions load registration at start. Report restart requirements truthfully.

## 6. Optional launch-at-login setup

Create the user agent only when the operator selects background activation:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>inc.legion.interstellar.supervisor</string>
  <key>ProgramArguments</key>
  <array>
    <string>&lt;SUPERVISOR_BINARY&gt;</string>
    <string>run</string>
    <string>--foreground</string>
    <string>--tray</string>
    <string>--state-root</string>
    <string>&lt;STATE_ROOT&gt;</string>
  </array>
  <key>WorkingDirectory</key>
  <string>&lt;STATE_ROOT&gt;</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
```

The [LaunchAgent writer](../../../../supervisor/internal/setup/launchd.go) supplies the resolved executable and state directory. Writing the file does not load the job. Do not put provider configuration, passwords, account tokens, or plaintext environment files into this property list. Do not add `StandardOutPath` or `StandardErrorPath`, because those launchd-managed files would bypass application retention controls. All service diagnostics use the application's bounded logger and privacy fields. If native launchd crash output is required, its operator-selected destination must have a separately enforced bounded rotation policy with equivalent permissions and caps.

Registration examples for an enabled operator:

```bash
launchctl bootstrap "gui/$(id -u)" <AGENT_PLIST>
launchctl kickstart -k "gui/$(id -u)/inc.legion.interstellar.supervisor"
launchctl print "gui/$(id -u)/inc.legion.interstellar.supervisor"
```

The service controller reports crashes using bounded identifiers and a throttle, rather than restarting unbounded child trees. `supervisor shutdown` requests orderly draining; it does not instruct launchd to disable the agent or delete persisted sessions.

A manual stop is distinct from disabling launch-at-login. Both require explicit operator action. Basic tray usage does not require a service to be registered.

## 7. Configuration validation and seed receipts

Write the registration through a temp-file-plus-rename applier with a post-write comparison proving that unrelated settings did not change. Log count-limited summaries rather than complete configuration files.

A seed receipt records:

```json
{
  "schemaVersion": 1,
  "workspaceKey": "ws1_<20-hex>",
  "zcodeVersion": "<observed-version>",
  "requiredCapabilities": {
    "sessionLifecycleWorkspace": true,
    "sessionWorkspaceRouting": true
  },
  "nativeRecovery": "pass",
  "desktopAttachment": "pass",
  "bidirectionalHistory": "pass",
  "intentionalTestTurns": 0,
  "registeredMcp": false,
  "registeredService": false,
  "createdAt": "<RFC3339-UTC>"
}
```

If a tagged bidirectional test is selected, preserve its intentional prompt count separately. Never present that as proof of a zero-turn keep-alive check.

## 8. Legacy router migration

The current relay's default state lives outside product repositories under an operator-configured root, commonly `${HOME}/.interstellar/crew-router`. Treat its filesystem API as a migration source only, not a second live backend.

Migration steps:

1. Inventory router, roster, session registry, beacon sources, and message counts without following symlinks.
2. Archive to an operator-approved private destination outside repositories and installation directories. Create `0700` directories and `0600` files without following symlinks, using bounded source and destination sizes plus an item cap. The manifest contains per-file hashes and allowlisted metadata only. Mailbox bodies remain local to that private archive, never public artifacts or migration logs. `-check` preserves source bytes and computes destination hashes before cutover. Do not include desktop `.DS_Store` artifacts.
3. Run `supervisor migrate --check --source <LEGACY_STATE_ROOT>` with no writes.
4. Resolve each target against a verified workspace binding. Mark unknown targets `bindingUnresolved` rather than merging them by apparent repository name.
5. Preserve message idempotency identity, creation timestamps, sequence order, priority, attempts, and delivery state.
6. Run the new supervisor in shadow mode. It reads imported state but does not submit pending work or alter legacy state.
7. Compare message counts, mailbox states, target identities, and sampled contents.
8. Pause writes briefly, apply the final delta, and then re-enroll or explicitly re-verify every principal that will remain active, including matching host observation and valid delegation. Imported roster rows remain history until that fresh proof completes. Mailbox idempotency state does not automatically grant active role authority, and private client keys are not copied between independent client contexts. Do not enable supervisor operations until all of those checks and operator approval are complete. Keep recovery nonactive while any verification step is pending or failing.
9. Keep the legacy router disabled but recoverable until acceptance is complete.

A failed count or identity comparison stops cutover. There is no forced merge. Any rollback or deletion of migrated material is separately authorized; no migration routine erases old mail.

## 9. Upgrades and rollback

For ZCode upgrades:

1. Run the existing supervisor without updating its state schema.
2. Re-detect executable metadata and required capabilities.
3. Execute a non-model sandbox handshake and lifecycle smoke test.
4. If required support is absent, stop only affected lifecycle operations and retain pending mail and claims.
5. If compatible, resume operations using explicit model availability checks for work sends.

For supervisor upgrades:

1. Stop new work sends while existing sends reconcile.
2. Back up state and confirm state-schema permissions.
3. Replace the signed bundle through the selected installation path.
4. Apply only reviewed migrations, with `--check` receipts.
5. Validate before re-registering an existing service.

Rollback must preserve forward compatibility or explicitly restore an operator-approved backup, not blindly erase post-upgrade state. No automatic application downgrade or direct edit of ZCode internals is allowed.

## 10. Diagnostics and removal

`supervisor diagnose` returns structured fields for executable resolution, supported protocol methods, workspace counts, lock ownership, state permissions, config integrity, queue capacities, and the last health snapshot. It never runs `session/send` unless the operator explicitly selects a bidirectional connectivity test.

Removal can stop the supervisor and unregister only its own MCP and launchd entries after confirmation. Retain state by default so future installation can recover. State deletion, credential deletion, and removal of ZCode itself are separate operations and never implicit in uninstalling this supervisor.
