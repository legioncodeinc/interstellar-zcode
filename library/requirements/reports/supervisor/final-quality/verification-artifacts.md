# Verification artifacts: Supervisor final post-repair Quality

Companion to `2026-12-24-qa-report.md`. This packet records local evidence only; it is not a signed attestation. Exact SHA-256 values for every packet file are in `artifact-inventory.sha256`.

## Candidate identity

- Plan path and identity: `library/knowledge/private/supervisor/`, 13 files, pinned by `plan-manifest.txt`.
- Repository/worktree and resolved base/head IDs: worktree `interstellar-zcode-supervisor`, branch `legion/supervisor`, base `origin/main`. Exact full IDs are recorded in `checks/candidate-identity.txt`.
- Dirty state and included/excluded paths: all 142 files under `supervisor/` are untracked additions; the 13 source-contract files are tracked and unchanged. Unrelated dirty reports and `library/reports/` are excluded.
- Candidate manifest: `candidate-manifest.txt`, binding 155 files: 142 implementation files plus 13 contract files. Exact digest is in `artifact-inventory.sha256`.
- Manifest rules: sorted SHA-256 records with repository-relative paths; regular-file bytes only; scoped symlink scan returned NONE; deleted paths not applicable; evidence, logs, unrelated repository files, credentials, host state, Go caches, and toolchains excluded. This is not a whole-repository identity or signature.
- Freeze consistency: Security's 142-file manifest was rechecked against the current tree and returned 142 OK records, `security_manifest_match_exit=0`, and `scoped_symlinks=NONE`. See `checks/candidate-freeze.txt` for timestamp and exact output.
- Previous candidate and superseded evidence: `library/requirements/reports/supervisor/2026-12-24-qa-report.md` is STALE pre-repair evidence and was not used as a verdict or runtime receipt. Current Security CLEAR applies only while its manifest keeps matching.

## Producers and chronology

| Artifact or report | Producer and role | Start/end UTC | Candidate identity | Output and digest | Basis and limits |
|---|---|---|---|---|---|
| Security | security-wasp-drone, focused independent reviewer | 2026-12-24T10:04:03Z to 2026-12-24T10:05:09Z | 142-file Security manifest, rechecked OK by Quality | `../../2026-12-24-security-final-post-repair.md`; digest in `artifact-inventory.sha256` | H1/M1 source call-chain review and two focused race tests. No live service, provider, Desktop, signing, packaging, or production certification. |
| Quality | quality-wasp-drone, source and local behavioral reviewer | start 2026-12-24T10:05:36Z; end in `checks/candidate-identity.txt` | `candidate-manifest.txt` | `2026-12-24-qa-report.md`; digest in `artifact-inventory.sha256` | Fresh C1-C8/W1-W7 and contract review after Security. No activation, provider, Desktop, signing, notarization, install, service, or external effects. |
| Package integration output | Go 1.27.4 test runner and candidate packaging code | 2026-12-24T10:06:58Z to 2026-12-24T10:06:59Z | same candidate | Temporary outputs removed by Go test cleanup; receipt `checks/package-integration.txt` | Test asserts two relocated builds match, payload paths are absent, offline startup/shutdown pass, and distribution checks remain NOT_RUN. No retained signed artifact. |

## Check receipts

| ID and requirement | Command/runner, cwd, versions and nonsecret inputs | Candidate | Start/end UTC | Exit and signal | Observed outcomes | Log/output | Result and limitation |
|---|---|---|---|---|---|---|---|
| C01, local behavioral matrix | `GOTOOLCHAIN=local go test -count=1 ./...`; cwd `supervisor/`; Go 1.27.4 darwin/arm64 | `candidate-manifest.txt` | 2026-12-24T10:06:35Z to 10:06:46Z | exit 0; no signal | 15 packages `ok`; 2 packages `[no test files]`; 0 package failures | `checks/go-test.txt`; digest in `artifact-inventory.sha256` | PASS. Unit/integration coverage only; opt-in package build test was separately run below. |
| C02, race-enabled isolation/concurrency | `GOTOOLCHAIN=local go test -race -count=1 ./...`; cwd `supervisor/`; Go 1.27.4 darwin/arm64 | same candidate | 2026-12-24T10:06:46Z to 10:06:58Z | exit 0; no signal | 15 packages `ok`; 2 packages `[no test files]`; 0 package failures | `checks/go-test-race.txt`; digest in `artifact-inventory.sha256` | PASS for exercised headless paths, not varied-delay live Desktop/provider races. |
| C03, static gate | `GOTOOLCHAIN=local go vet ./...`, `GOTOOLCHAIN=local go mod verify`, `gofmt -l .`; cwd `supervisor/`; Go 1.27.4 | same candidate | 2026-12-24T10:06:24Z | vet 0; module verify 0; gofmt 0; no signal | no vet findings; `all modules verified`; gofmt output EMPTY | `checks/static-checks.txt`; digest in `artifact-inventory.sha256` | PASS. Module verification is checksum integrity, not vulnerability or provenance certification. |
| C04, D4 local package/offline gate | `SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 GOTOOLCHAIN=local GOPROXY=off go test -count=1 -run TestRealRelocatedBuildAndOfflineLifecycle -v ./packaging`; cwd `supervisor/`; Go 1.27.4 | same candidate | 2026-12-24T10:06:58Z to 10:06:59Z | exit 0; no signal | 1 named test PASS; package PASS | `checks/package-integration.txt`; digest in `artifact-inventory.sha256` | PASS for reproducible unsigned local build and offline binary checks asserted at `supervisor/packaging/integration_test.go:15-47`. Developer ID, notarization, installed update, tray/service remain NOT_RUN. |
| C05, candidate freeze | `shasum -a 256 -c ../../security-final/candidate-manifest.sha256`; explicit scoped symlink loop; cwd repository root | same candidate | timestamp in receipt | security match 0; symlink scan 0; no signal | 142 Security entries OK; scoped symlinks NONE | `checks/candidate-freeze.txt`; digest in `artifact-inventory.sha256` | PASS. Confirms exact implementation bytes remained those Security cleared at observation time. |

## NOT_RUN acceptance boundary

The following have no execution evidence in this pass and remain NOT_RUN, not failures and not passed production acceptance:

- Live ZCode app-server against an installed approved distribution, real provider registry/refresh, model use, and actual provider failures.
- ZCode Desktop attachment, shared-session two-client bidirectional history, concurrent user work, normal interactive usability, and unregistered-project trust behavior.
- Non-headless macOS tray icon/menu behavior, actual pause controls, repeated launchd/service restart, child cleanup measurements, and service log behavior.
- Developer ID signing, Gatekeeper, notarization/stapling, signed-artifact manifest review, packaging of final signed bytes, and notarized distribution.
- Installed update/restart/persisted-state/rollback smoke tests and automatic updater behavior. Static update compatibility alone is not installed update acceptance.
- Performance/resource budgets at caps: idle memory, capped connections, cleanup durations, filesystem high-water use, and cold/warm probe latency with machine metadata.

## Trust and claim boundary

- Collection type: direct source inspection, local static analysis, and observed local Go execution. The imported baseline fixture is historical context only and was not used as current runtime proof.
- Artifact producer and evidence collector: quality-wasp-drone authored this packet and ran the listed local checks. Go tooling produced raw command output. Parent summaries were not substituted for these receipts.
- Signature/attestation: NOT_PRESENT. SHA-256 equality establishes byte identity only, not trust, independent approval, license review, or release authorization.
- Inputs/dependencies/platform omitted from manifest: Go and cgo toolchains, module cache, OS services, external ZCode installation, provider registries, user configuration, credentials, temporary outputs, and unrelated repository files.
- Permitted conclusion: local Quality gate is CLEAR for parent inspection and subsequent repository-health evaluation on these exact bytes. Production acceptance is not declared.
- Runtime/provider/other-host proof not supplied: every item in the NOT_RUN section above.
- Sensitive fields excluded or redacted: personal home paths, usernames, host paths, credentials, tokens, private payloads, provider data, and unrelated reports. Logs contain repository-relative module/package names and public tool output only.
- Reviewer decision and open findings: CLEAR; 0 Critical, 0 Warning, 0 Suggestion. NOT_RUN limits are acceptance boundaries, not waived production checks. Repository health was not run by this Drone.
