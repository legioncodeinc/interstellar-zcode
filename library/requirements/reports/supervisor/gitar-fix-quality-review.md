# QA Report: Supervisor PR 6 Gitar remediation and integration candidate

**Plan document:** `library/knowledge/private/supervisor/` (13 files; primary contracts `01-scope-and-requirements.md` and `08-delivery-and-acceptance.md`)
**Focused acceptance contract:** 19 Gitar findings on PR #6, three additional integration defects, and relative artifact path validation. Closely related review assertions are traced in 23 rows below.
**Audit date:** 2026-12-24
**Base branch:** `origin/main` at `9d160f8c48490dbd43bcd51c3ee35c73469b8b21`
**Head:** `legion/supervisor` at `dd1ff8c7c1f5bf670e9f15dfaaa18bcb18f6b1e5`, plus the reviewed uncommitted Supervisor working tree.
**Auditor:** quality-wasp-drone
**Candidate scope and identity:** all 150 regular files under `supervisor/`; scoped tree SHA-256 `db8791ee0b7f87f485ee54589473c61c1a13766edce8bb2c4e9ef05bf54aaa89`.
**Candidate freeze:** the same 150-file scoped digest was observed before and after all local checks. The digest was computed over sorted `repository/relative/path  file_sha256` records ending in newlines. No separate manifest file was written; this is a scoped byte identity, not a whole-repository identity or signature.
**Plan tree SHA-256:** 13-file scoped tree digest `dec8bc8650425b9373c2f0c8cd98b55a9dd843e7443d5f1f76236b891afb7257`.
**Security evidence:** Invoker-supplied inline Security CLEAR on this exact candidate for registration-only accepted-receipt retry, separate ambiguous versus authoritative roster caps, and final-state retry receipt. No new Security file or signed attestation was supplied. The predecessor Security report is not reused as clearance for these changed bytes.
**Verification packet:** embedded in this report because only one new report file was authorized.
**Local behavioral receipts:** Fresh `GOTOOLCHAIN=local go test -mod=readonly -count=1 ./...` passed all 17 packages, with 15 `ok` and 2 `[no test files]`. Fresh `GOTOOLCHAIN=local go test -mod=readonly -race -count=1 ./...` produced the same all-package PASS result. Fresh `go vet -mod=readonly ./...` exited 0 with no findings, `go mod verify` returned `all modules verified`, `gofmt -l` returned no files, and staged and unstaged `git diff --check` exited 0. Fresh `SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 GOPROXY=off go test -mod=readonly -count=1 -run '^TestRealRelocatedBuildAndOfflineLifecycle$' -v ./packaging` returned `--- PASS: TestRealRelocatedBuildAndOfflineLifecycle (1.67s)`, package PASS, and exit 0. Commands ran from `supervisor/` with Go 1.27.4 darwin/arm64; exact command timestamps were not retained. The parent's separate PASS summary is consistent with these fresh observations but was not substituted for them.
**Claim boundary:** Focused source comparison, static checks, local headless Go behavior, and one relocated unsigned offline package run only. GUI screenshot evidence is NOT_PRESENT and NOT_RUN. Desktop, provider, signing, notarization, installed service, installed update, and performance acceptance are NOT_RUN. Headless tray projection and offline package checks are not GUI, provider, distribution, or production acceptance.
**Final Repository Health handoff:** CLEAR for final repository-health evaluation on these exact bytes. This Drone did not perform a separate hosted repository-settings or Actions audit, and this verdict grants no commit, push, merge, activation, or release approval.

## Summary

Fresh focused Quality is CLEAR for final Repository Health handoff with exactly 0 Critical, 0 Warning, and 0 Suggestion findings. Every scoped acceptance item traces to current implementation and regression coverage, and fresh local normal, race, static, and relative-path package checks passed. External and visual acceptance remains NOT_RUN and is not waived or converted into production approval.

## Scorecard

| Category | Status | Notes |
|---|---|---|
| Completeness | PASS (local) | All 23 scoped acceptance rows are implemented and locally traced; external acceptance remains NOT_RUN. |
| Correctness | PASS (local) | Current guards, state transitions, retry receipts, framing, selectors, retention, and package path handling match the focused contract in reviewed paths and tests. |
| Alignment | PASS | Repairs stay within the existing Go package boundaries and the 13-document Supervisor contract. |
| Gaps | PASS (local gate) | The three integration gaps and relative path validation gap are closed on the reviewed tree; no additional scoped evidence gap was found. |
| Detrimental | PASS | Fresh normal and race-enabled suites found no exercised regression or race failure; no scoped detrimental pattern was identified. |

## Critical Issues (must fix)

None. Count: 0.

## Warnings (should fix)

None. Count: 0.

## Suggestions (consider improving)

None. Count: 0.

## Plan Item Traceability

Status legend: LOCAL_PASS means current source and local behavioral proof support the scoped item within headless coverage. It does not certify external, visual, provider, service, distribution, or performance behavior.

| # | Plan requirement | Status | Implementation location and evidence | Notes |
|---|---|---|---|---|
| GF-01 | Shutdown notification and concurrent shutdown are synchronized without channel-close races. | LOCAL_PASS | `supervisor/cmd/supervisor/main.go:137-172`; `main_lifecycle_test.go:97-135` | `sync.Once` guards the close and cancellation path; concurrent shutdown regression passes. The workspace lock regression at `internal/core/service_test.go:83-112` now blocks A before checking B rather than relying on a lock-holder timing assumption. |
| GF-02 | IPC and tray exits close the core service and backends exactly once. | LOCAL_PASS | `supervisor/cmd/supervisor/main.go:115-172`; `main_lifecycle_test.go:47-95` | Shared wait and idempotent service cleanup cover IPC-error and tray-error exits. |
| GF-03 | Default tray logs resolve under the macOS Library Logs directory. | LOCAL_PASS | `supervisor/cmd/supervisor/tray.go:40-45`; `main_lifecycle_test.go:137-143`; `internal/setup/paths.go:27-44` | The tray computation now agrees with `InstallationPaths.LogRoot`. |
| GF-04 | Pausing and closing cancel in-flight probes, and manual checks remain single-flight. | LOCAL_PASS | `supervisor/internal/core/service.go:145-181,275-371`; `service_lifecycle_test.go:36-125` | Probe contexts derive from service lifecycle state, pause and close cancel them, completion is awaited, and repeated checks do not stack sweeps. |
| GF-05 | A dead owned lock and stale instance metadata recover without replacing live authority. | LOCAL_PASS | `supervisor/internal/ipc/transport.go:41-127`; `transport_test.go:26-91` | Stale metadata is replaced after owned-lock recovery; a second live listener is rejected and the current generation stays unchanged. |
| GF-06 | Partial delegation registration, record, and receipt writes repair safely on retry. | LOCAL_PASS | `supervisor/internal/bootstrap/delegation.go:228-353`; `delegation_persistence_test.go:13-75` | Exact pending candidates and matching records are idempotent; missing records and receipts are restored without accepting independently active principals. |
| GF-07 | Restore revives only principals with completed proof state, while pending records remain pending. | LOCAL_PASS | `supervisor/internal/bootstrap/enrollment.go:151-204`; `enrollment_regression_test.go:47-91` | Only starting, owned, and ready registrations receive `ConfirmPrincipal`; pending verification and pending proof do not bypass proof. |
| GF-08 | Registration-write failure removes only the newly owned private key directory. | LOCAL_PASS | `supervisor/internal/bootstrap/enrollment.go:83-94,216-257`; `enrollment_regression_test.go:13-45` | Cleanup targets the generated identity file and its principal directory; an unrelated sibling remains byte-preserved. |
| GF-09 | Applied revocation rejects nil `LiveRevoke` before any durable write. | LOCAL_PASS | `supervisor/internal/operator/identity.go:257-282`; `identity_regression_test.go:14-42` | The nil fence precedes revocation tombstone and registration writes; regression asserts no durable effects. |
| GF-10 | One corrupt registration does not block another valid proof candidate. | LOCAL_PASS | `supervisor/internal/operator/identity.go:98-126`; `identity_regression_test.go:44-79` | Invalid candidates are skipped while exact identity, key, and generation matching remains required. |
| GF-11 | An already-ready principal can complete claim synchronization without an invalid owned transition or roster rollback gap. | LOCAL_PASS | `supervisor/internal/runtime/dispatch.go:168-217`; `dispatch_ready_test.go:9-29` | Ready is accepted as a current final principal state and remains ready after the claim operation. |
| GF-12 | Ambiguous observations remain visible without authority and survive roster writes and restart. | LOCAL_PASS | `supervisor/internal/workspace/actor.go:85-153,330-357,378-435,443-482`; `claims_test.go:57-145`; `internal/runtime/runtime_test.go:489-553` | Ambiguous rows are preserved separately from authoritative claims; conflicting authority and lifecycle probes are denied. |
| GF-13 | Private-body migration and mailbox exports require explicit approved roots before destination creation, including empty manifests. | LOCAL_PASS | `supervisor/internal/operator/migration.go:390-455`; `internal/operator/reconcile.go:378-410`; `migration_security_test.go:14-133` | Destination approval no longer depends on a nonempty entry list; rejected destinations are not created. |
| GF-14 | MCP input remains bounded even when an oversized stream has no newline. | LOCAL_PASS | `supervisor/internal/mcp/server.go:68-121`; `server_test.go:99-108` | Chunked reads accumulate only to the named line ceiling and return `requestTooLarge` beyond it. |
| GF-15 | A final valid JSON-RPC value is processed when EOF arrives without a trailing newline. | LOCAL_PASS | `supervisor/internal/mcp/server.go:68-106`; `server_test.go:110-124` | Nonempty data returned with EOF is decoded and answered before the next empty EOF terminates the server. |
| GF-16 | Route targeting requires every supplied role and session selector to match the same claim. | LOCAL_PASS | `supervisor/internal/runtime/route.go:106-131`; `runtime_test.go:662-681` | Mixed role/session pairs reject with `targetUnknown`; the exact pair resolves. |
| GF-17 | Administrative retry is restricted to unresolved delivery dead letters and its source resolution is one-shot. | LOCAL_PASS | `supervisor/internal/operator/reconcile.go:234-275`; `reconcile_test.go:66-120` | Resolution type, message error, durable receipt, and absence of a retry receipt are checked before mutation; replay rejects without changing state or attempts. |
| GF-18 | Normally confirmed delivered mail can clear against an exact archive hash without requiring ambiguous-delivery reconciliation. | LOCAL_PASS | `supervisor/internal/workspace/mailbox.go:549-593`; `workspace_test.go:324-376` | Confirmed normal delivery requires the exact source SHA-256, while `Reconciled` is no longer mandatory for that normal path. |
| GF-19 | Lifecycle before/after evidence and native-history receipt hashes remain durable, bounded, and redacted. | LOCAL_PASS | `supervisor/internal/runtime/lifecycle.go:34-77,137-149`; `internal/operator/native_history.go:28-67`; `runtime_test.go:556-660`; `native_history_test.go:1-53` | Durable lifecycle before/after markers use native cursors, and receipt-bound history evidence requires exact bytes, operation identity, generation, and revision. No private history text is emitted in tested events. |
| INT-01 | Registration-only delegation state retries only with matching durable runtime acceptance. | LOCAL_PASS | `supervisor/cmd/supervisor/delegation.go:75-100`; `internal/bootstrap/delegation_runtime_acceptance.go:20-66`; `internal/bootstrap/delegation.go:228-256`; `delegation_persistence_test.go:77-99` | Runtime acceptance is recorded before final persistence and bound to delegation, workspace, state, and canonical request SHA-256. Matching registration-only repair proceeds; independently active states remain rejected. |
| INT-02 | Authoritative and ambiguous roster entries have independent caps. | LOCAL_PASS | `supervisor/internal/workspace/actor.go:107-121`; `claims_test.go:180-227` | Ten authoritative roles plus one bounded ambiguous observation survive restart, while excessive ambiguity rejects as storage corruption. |
| INT-03 | Applied administrative retry persists the final message state, not its preview state, in its durable receipt. | LOCAL_PASS | `supervisor/internal/operator/reconcile.go:260-275`; `reconcile_test.go:92-120` | `result.State` becomes `readyToSend` before both message and receipt writes; replay remains rejected. |
| REL-01 | Offline package verification accepts a validated relative artifact path without embedding or relying on a developer path. | LOCAL_PASS | `supervisor/packaging/verify.go:179-193`; `packaging/integration_test.go:15-55` | The app path is resolved with `filepath.Abs` before use. The fresh relocated test passed relative verification, offline version/startup/shutdown checks, and kept all four external checks NOT_RUN. |

External acceptance boundary: no current Desktop session, provider registry or model call, GUI screenshot, Developer ID signature, Gatekeeper or notarization result, installed launchd service, installed update or rollback, or measured performance budget was exercised. These remain NOT_RUN rather than local failures or production passes.

## Files Changed

This list covers the remediation working-tree delta against the reviewed HEAD above. The requested report is new audit output outside the implementation subject set; no implementation file was changed by this audit.

- `supervisor/cmd/supervisor/delegation.go` (M), records matching durable runtime acceptance before final delegation persistence.
- `supervisor/cmd/supervisor/main.go` (M), makes shutdown idempotent and centralizes core cleanup.
- `supervisor/cmd/supervisor/main_lifecycle_test.go` (A), adds concurrent shutdown, exit cleanup, and default log path regressions.
- `supervisor/cmd/supervisor/tray.go` (M), corrects macOS log discovery and binds connection checks and tray exit to lifecycle cancellation.
- `supervisor/internal/bootstrap/delegation.go` (M), adds registration-only preflight and retry-safe delegation persistence.
- `supervisor/internal/bootstrap/delegation_persistence_test.go` (M), covers exact candidates, partial writes, and accepted registration-only retry.
- `supervisor/internal/bootstrap/delegation_runtime_acceptance.go` (A), adds the request-hash-bound durable runtime acceptance receipt.
- `supervisor/internal/bootstrap/enrollment.go` (M), scopes private-key cleanup and proof-only restoration.
- `supervisor/internal/bootstrap/enrollment_regression_test.go` (A), covers sibling key preservation and proof-state restoration.
- `supervisor/internal/core/service.go` (M), adds cancellable single-flight probes and close coordination.
- `supervisor/internal/core/service_lifecycle_test.go` (A), asserts pause, close, cancellation, and single-flight behavior.
- `supervisor/internal/core/service_test.go` (M), makes independent-workspace lock coverage actually wait on the blocked workspace.
- `supervisor/internal/ipc/transport.go` (M), replaces stale instance metadata during owned stale-lock recovery.
- `supervisor/internal/ipc/transport_test.go` (M), verifies recovered generation metadata and live-instance rejection.
- `supervisor/internal/mcp/server.go` (M), bounds fragmented input and processes final JSON without a newline.
- `supervisor/internal/mcp/server_test.go` (M), adds oversized no-newline and final-JSON regressions.
- `supervisor/internal/operator/identity.go` (M), isolates corrupt registrations and checks live revocation before durable writes.
- `supervisor/internal/operator/identity_regression_test.go` (A), covers revocation side-effect denial and corrupt registration isolation.
- `supervisor/internal/operator/migration.go` (M), requires approved body destinations for empty as well as nonempty migrations.
- `supervisor/internal/operator/migration_security_test.go` (M), covers unapproved nonempty and empty migration and export destinations.
- `supervisor/internal/operator/reconcile.go` (M), constrains one-shot retry and persists its final applied state.
- `supervisor/internal/operator/reconcile_test.go` (A), asserts unresolved-only one-shot retry and final-state durable receipts.
- `supervisor/internal/runtime/dispatch.go` (M), accepts ready principals during claim synchronization.
- `supervisor/internal/runtime/dispatch_ready_test.go` (A), adds the ready-principal claim regression.
- `supervisor/internal/runtime/route.go` (M), requires all supplied target selectors to match one claim.
- `supervisor/internal/runtime/runtime_test.go` (M), adds mixed-selector rejection and exact-match coverage.
- `supervisor/internal/workspace/actor.go` (M), separates ambiguous state, durable preservation, and independent roster caps.
- `supervisor/internal/workspace/claims_test.go` (M), covers ambiguity persistence, no authority, restart, and combined boundaries.
- `supervisor/internal/workspace/mailbox.go` (M), allows normal confirmed-delivery retention clearing without reconciliation.
- `supervisor/internal/workspace/workspace_test.go` (M), adds normal-delivery exact-hash retention coverage.
- `supervisor/packaging/integration_test.go` (M), exercises relocated verification through a relative artifact path.
- `supervisor/packaging/verify.go` (M), resolves the offline app path before package lifecycle checks.
- `library/requirements/reports/supervisor/gitar-fix-quality-review.md` (A), this fresh sanitized Quality report, outside the reviewed implementation subject set.
