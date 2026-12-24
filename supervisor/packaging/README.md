# macOS package pipeline

This tool builds and inspects a user-local `Interstellar Supervisor.app` without installing, registering, signing, notarizing, activating, or publishing anything. It uses the Go standard library and existing Go and macOS command-line tools. The produced application does not need Go at runtime.

## Platform and installation boundary

Supervisor packaging is **macOS only**. The package tool requires a Darwin host, a local Go toolchain, cached module dependencies and the Apple build tools. The [release file](release.json) sets the minimum macOS version to 13.0. `arm64` means Apple silicon and `amd64` means Intel Mac. Neither switch builds a Linux or Windows app.

The expected installed path is `~/Applications/Interstellar Supervisor.app/Contents/MacOS/interstellar-supervisor`. Opening the app with no arguments selects tray mode. The LaunchAgent includes `run --foreground --tray --state-root` followed by the private state directory. A generated package does not provision ZCode approvals or an installed service. See [operator prerequisites](../README.md#before-you-bind-a-workspace).

## Build

From `supervisor/`, choose a new or empty output directory. Existing contents are never deleted or replaced.

```sh
make package OUT=/tmp/supervisor-arm64 ARCH=arm64
make package OUT=/tmp/supervisor-amd64 ARCH=amd64
make package OUT=/tmp/supervisor-universal ARCH=universal
```

`ARCH=current` is the default. `universal` builds thin arm64 and amd64 executables and combines them with `xcrun lipo`. Compilation uses `-trimpath`, `-buildvcs=false`, a disabled linker build ID, fixed module resolution, offline module access, `SOURCE_DATE_EPOCH=0`, and `ZERO_AR_DATE=1`. A real universal build requires the already installed macOS cgo toolchain used by the supervisor.

Each fresh output contains:

- `Interstellar Supervisor.app/Contents/Info.plist` and `PkgInfo` with fixed bundle identity, version, minimum macOS version, and agent metadata.
- One executable at `Contents/MacOS/interstellar-supervisor` ready for a separate signing step.
- The approved application icon in `Contents/Resources/Interstellar.icns`. AppKit draws the menu bar orbit as a monochrome template.
- Five existing first-party tray PNG assets under `Contents/Resources/tray`.
- First-party and third-party license notices under `Contents/Resources/licenses`.
- `Contents/Resources/build/release.json` and `build-metadata.json` with architecture, build flags, Go toolchain, and module versions. These module records are metadata, not an SBOM or an independent license review.
- `Contents/Resources/build/bundle-manifest.json`, sorted by POSIX relative path, with each payload file's mode, byte size, and SHA-256.
- A deterministic ZIP with fixed timestamps, sorted entries, no symlinks, and preserved executable permissions.
- `archive-manifest.json` binding the archive SHA-256, exact bundle-manifest SHA-256, version, build number, and architecture declaration.

Manifests and archives contain no timestamps or developer checkout paths. Reproducibility requires the same source, module graph, Go and cgo toolchains, target, and flags.

## Local tests

```sh
make package-test
SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 make package-integration
```

Unit tests use synthetic minimal Mach-O fixtures. They prove two relocated sources and output paths produce byte-identical ZIPs and manifests, ditto can extract the ZIP with executable mode intact, package metadata has no developer paths, update build numbers cannot move backward, and payload content, extra files, executable mode, archive bytes, and symlinks fail closed. Synthetic binaries are never executed and are never signature, notarization, provider, Desktop, or native-target proof.

The opt-in integration test builds the actual supervisor from two relocated module copies, compares ZIP bytes, scans all package files for checkout paths, and runs the packaged binary offline. It needs only the existing Go module cache and system toolchain.

## Verify a built package

```sh
make package-verify OUT=/tmp/supervisor-arm64
```

For JSON evidence in a new file:

```sh
GOPROXY=off GOTOOLCHAIN=local go run ./packaging/cmd/supervisor-package verify \
  --artifact-dir /tmp/supervisor-arm64 \
  --receipt /tmp/supervisor-arm64-verification.json
```

Verification checks the canonical bundle inventory, Info.plist, release metadata, Mach-O slices, and every ZIP entry and digest. On a compatible host it executes `version`, reaches local IPC readiness from an empty temporary state root with lifecycle disabled, and sends SIGTERM. `sandbox-exec` denies IP outbound and inbound networking while allowing the required local Unix socket. It does not create a launchd agent, register MCP, select a project, activate a principal, contact a provider, or read user configuration. A package without a host-compatible slice remains NOT_RUN for runtime checks.

Successful local-only output has `overall: LOCAL_PASS_EXTERNAL_NOT_RUN`, not release clearance.

## Update evidence boundary

Build updates with the same bundle identifier, a larger integer `buildNumber`, and architecture coverage at least equal to the installed package. Static candidate checks do not install anything:

```sh
GOPROXY=off GOTOOLCHAIN=local go run ./packaging/cmd/supervisor-package verify \
  --artifact-dir /tmp/supervisor-new \
  --previous-artifact-dir /tmp/supervisor-current \
  --receipt /tmp/supervisor-update-static.json
```

The documented release update path is: verify both artifacts; stop new sends and reconcile existing work; back up state and verify schema permissions; obtain separate installation approval; replace the bundle through the selected user-local installation route; recheck version, bundle identity, signature/notarization, executable provenance, and required capabilities; run offline/startup/shutdown checks before optional service re-registration. Rollback requires forward-compatible state or an operator-approved backup, never blind state deletion.

Static update approval proves only identity, monotonic build number, and architecture coverage. Installation, restart with persisted state, service registration, and rollback remain `update_install_restart_rollback: NOT_RUN` until exercised on an authorized packaged target. No automatic updater or downgrade is implemented.

## External release proof

A locally signed Apple Development build was exercised separately on Apple silicon. See [macOS development evidence](../../library/knowledge/private/supervisor/08-delivery-and-acceptance.md#macos-development-evidence).

This pipeline never accesses signing identities or notarization credentials. `developer_id_signature`, `notarization_and_gatekeeper`, and `desktop_tray_and_service` remain NOT_RUN. An ad hoc linker signature is not Developer ID evidence. After separately authorized distribution work, reviewers still need real outputs from the source-plan commands:

```sh
codesign --verify --deep --strict --verbose=2 <SIGNED_APP_BUNDLE>
spctl -a -vv <SIGNED_APP_BUNDLE>
```

They also need notarization/stapler receipts, non-headless macOS tray/service evidence, and update/install/rollback evidence. The unsigned pre-sign bundle manifest cannot certify a later signed binary because signing changes executable bytes and adds signature resources. A distribution manifest must be produced and reviewed for the actual signed candidate. No DMG, PKG, notarized installer, or installed update artifact is generated here.
