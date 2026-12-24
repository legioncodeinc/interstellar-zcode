# Interstellar Supervisor

Run the local Supervisor runtime that keeps Interstellar workspaces isolated while it recovers sessions, routes crew mail, and exposes bound status surfaces. This guide is for contributors building or reviewing the Go module.

## Current platform

The module targets `go 1.25` and is tested with Go `1.27.4`. Current native tray, launchd, package, executable ownership, and macOS IPC behavior target macOS. Other platforms have explicit unsupported boundaries, not equivalent native support.

Do not infer live ZCode Desktop, provider, signing, notarization, service activation, or installed-update support from headless tests. Those acceptance checks remain NOT RUN unless separately authorized evidence exists.

## Architecture

| Package or file | Responsibility |
| --- | --- |
| `internal/auth` | Principal identity, signed request proofs, replay fences, and revocation. |
| `internal/bootstrap` | Activation, delegation, incident authority, and enrollment. |
| `internal/workspace` | Durable workspace identity, roster state, mailboxes, capacity limits, and health. |
| `internal/nativeprotocol` | Bounded NDJSON host protocol, native history, process approval, and callbacks. |
| `internal/runtime` | Authenticated operation dispatch, lifecycle recovery, delivery, and model resolution. |
| `internal/operator` | Migration, reconciliation, retention exports, identity operations, and receipts. |
| `internal/ipc` | Same-user transport plus distinct per-instance operator authentication. |
| `internal/core` | Workspace lifecycle scheduling, authenticated operator methods, and service health. |
| `internal/tray` | Immutable status projection and macOS tray assets. |
| `packaging/` | Deterministic bundles, archive manifests, offline verification, and update policy. |
| `cmd/supervisor` | CLI composition and host adapters. |
| `packaging/cmd/supervisor-package/` | Packaging CLI. |

The normative behavior and acceptance contract lives in `../library/knowledge/private/supervisor/`. Start with `01-scope-and-requirements.md` and `08-delivery-and-acceptance.md`.

## Develop locally

Run checks from this module's directory:

```bash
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

Do not use real credentials, production host registration, Desktop sessions, provider configuration, signing services, or live service activation as test shortcuts. Keep proof produced by those environments separate and explicitly authorized.

## Package and security boundaries

Exports and migrations with message bodies require an explicit approved root from the operator. Roots must exist outside repositories, worktrees, plugin roots, dependency trees, and installation trees. Missing or unsafe roots fail closed.

Privilege boundaries are verified from supervisor-owned records, not mailbox text, environment selectors, parent-incident assertions, or IPC user identity. BRAND delegation is limited to its current incident and exact COOP fix chip. Activation rechecks that authority. Revocation must update durable state and live principal generations before reporting success.

Package approval binds the expected executable hash, version, capabilities, ownership, permissions, and platform signature verification. A metadata signing string alone is not proof of a signed binary. Unverifiable packages stay unexecuted.

See `packaging/README.md`, `packaging/release.json`, and the notices beside them for packaging details.

## Contribute

Keep changes to one operator or runtime outcome with regression tests for rejected and allowed cases. Follow `../CONTRIBUTING.md` for branch policy, secret handling, and the full release gates. Do not add live proof claims to reports or README examples unless the exact host behavior actually ran.
