# Interstellar Supervisor

**Supervisor 0.1.0 runs on macOS only.** It adds a menu bar app, dedicated ZCode Desktop conversations, signed handoffs and recovery to the [Interstellar plugin](../plugins/interstellar-zcode/README.md). Use the [plugin on its own](../README.md#install-the-plugin) for individual role commands.

## Current platform

The [bundle metadata](packaging/release.json) sets macOS 13.0 as the minimum. Packaging targets Apple silicon and Intel. The live ten-role exercise covered Apple silicon. Intel, universal packaging and the entire range of macOS releases need separate evidence.

| Platform | What a developer can verify | What still needs a native implementation |
| --- | --- | --- |
| macOS | AppKit popover, user LaunchAgent, local connections, signed client and Desktop extension | Distribution signing, notarization and release approval are separate from local development testing. |
| Linux | The Go command cross-compiles for AMD64 with cgo disabled. | The non-Darwin peer checks reject clients. Linux also needs a tray, private paths, service startup, host verification, packaging and live Desktop tests. |
| Windows | The AMD64 build currently stops at `syscall.Stat_t` and `syscall.Kill`. | Replace Unix ownership and process checks, implement authenticated local transport, adapt the Node client and extension, then add startup, tray, packaging and live Desktop tests. |

See [peer checks](internal/ipc/peer_other.go), [tray fallback](internal/tray/tray_other.go), [host verification](internal/nativeprotocol/signing.go) and [packaging](packaging/build.go). Cross-compilation alone cannot establish user isolation, provider behavior or Desktop compatibility.

## Before you bind a workspace

1. Install the plugin and companion packages. ZCode must be able to run Node.js hooks. In ZCode, grant the extension **Read and change sessions** (`sessions.write`) if prompted. Use **Reload extensions** once after an extension update.
2. Use an operator-configured copy of `~/Applications/Interstellar Supervisor.app`. The plugin expects `Contents/MacOS/interstellar-supervisor` inside that bundle. Building the repository alone does not install or activate it.
3. Check that the approved ZCode executable and matching approval records are provisioned. The default support directory is `~/Library/Application Support/Interstellar Supervisor/`. Binding reads `config.json`, `approval/approval.json` and `approval/zcode-package.json`. Keep those machine-specific records private.
4. Open Supervisor. The menu bar orbit should show **Connected** with ZCode open. A service started explicitly needs `run --foreground --tray` and its state root. A headless service can be running with no visible icon.
5. Follow [Bind Workspace and Start Crew](../README.md#start-a-supervised-crew-on-macos). Binding, enrollment and testing each have their own confirmation. **Check Connections** and opening an existing chat require no model turn.

There is no first-run installer in the build pipeline. For provisioning details see [setup and migration](../library/knowledge/private/supervisor/06-setup-seeding-and-migration.md) and the [package guide](packaging/README.md).

## How the two connections work

The local Go service uses the approved ZCode native protocol for discovery, lifecycle and history checks. The authenticated Desktop extension owns visible task creation, opening and sending. A supervised role uses a signed MCP client to ask the service to authorize a route. The extension then uses the existing Desktop session and observes the operation. An unavailable or uncertain send must be reconciled before another attempt.

**Connected** describes the extension channel. **Ready** describes individual roles. An owned claim can outlast a connection. A mailbox receipt confirms delivery, while a completed response requires separate evidence.

## Architecture

| Package or file | Responsibility |
| --- | --- |
| `internal/auth` | Principal identity, signed request proofs, replay fences, and revocation. |
| `internal/bootstrap` | Activation, delegation, incident authority, and enrollment. |
| `internal/workspace` | Durable workspace identity, roster state, mailboxes, capacity limits, and health. |
| `internal/nativeprotocol` | Bounded NDJSON host protocol, native history, process approval, and callbacks. |
| `internal/runtime` | Authenticated operation dispatch, lifecycle recovery, delivery, and model resolution. |
| `internal/operator` | Migration, reconciliation, retention exports, identity operations, and receipts. |
| `internal/ipc` | Same-user transport, separate operator authentication and the Desktop extension socket. |
| `internal/core` | Workspace lifecycle scheduling, authenticated operator methods, and service health. |
| `internal/tray` | Native AppKit popover, orbit states and bounded workspace snapshots. |
| `packaging/` | Deterministic bundles, archive manifests, offline verification, and update policy. |
| `cmd/supervisor` | CLI composition and host adapters. |
| `packaging/cmd/supervisor-package/` | Packaging CLI. |

The normative behavior and acceptance contract lives in `../library/knowledge/private/supervisor/`. Start with `01-scope-and-requirements.md` and `08-delivery-and-acceptance.md`.

## Develop locally

The module declares Go 1.25. The macOS development run used Go 1.27.4 and the macOS cgo toolchain. From the `supervisor/` directory, check the executable version and run the offline suite. The version command should print `0.1.0`.

```bash
GOTOOLCHAIN=local go run -mod=readonly ./cmd/supervisor version
gofmt -l .
GOTOOLCHAIN=local go mod verify
GOTOOLCHAIN=local go vet ./...
GOTOOLCHAIN=local go test -count=1 ./...
GOTOOLCHAIN=local go test -race -count=1 ./...
```

The formatting command must print no files. Run the opt-in relocated package integration separately:

```bash
SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 GOTOOLCHAIN=local go test -count=1 -timeout=60s -run '^TestRealRelocatedBuildAndOfflineLifecycle$' -v ./packaging
```

Review `Makefile` for local packaging entry points. Its targets validate reproducibility, bundle layouts, archive metadata, offline version startup, local IPC readiness, and orderly shutdown without registering a service. Use temporary output directories and synthetic identities.

For Desktop integration changes, run the [plugin tests](../CONTRIBUTING.md#plugin-and-crew-documentation) too. The [acceptance record](../library/knowledge/private/supervisor/08-delivery-and-acceptance.md#macos-development-evidence) separates local observations from distribution requirements.

Do not use real credentials, production host registration, Desktop sessions, provider configuration, signing services, or live service activation as test shortcuts. Keep proof produced by those environments separate and explicitly authorized.

## Package and security boundaries

Exports and migrations with message bodies require an explicit approved root from the operator. Roots must exist outside repositories, worktrees, plugin roots, dependency trees, and installation trees. Missing or unsafe roots fail closed.

Privilege boundaries are verified from supervisor-owned records, not mailbox text, environment selectors, parent-incident assertions, or IPC user identity. BRAND delegation is limited to its current incident and exact COOP fix chip. Activation rechecks that authority. Revocation must update durable state and live principal generations before reporting success.

Package approval binds the expected executable hash, version, capabilities, ownership, permissions, and platform signature verification. A metadata signing string alone is not proof of a signed binary. Unverifiable packages stay unexecuted.

See `packaging/README.md`, `packaging/release.json`, and the notices beside them for packaging details.

## Contribute

Keep changes to one operator or runtime outcome with regression tests for rejected and allowed cases. Follow `../CONTRIBUTING.md` for branch policy, secret handling, and the full release gates. Do not add live proof claims to reports or README examples unless the exact host behavior actually ran.
