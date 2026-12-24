# Security audit - 2026-12-24 - legion/supervisor final post-repair

## Executive summary

- Security verdict for Quality: **CLEAR**.
- Scope: Focused re-evaluation of the two previously open defects: H1 current-incident revalidation during delegated activation, and M1 top-level health aggregation for valid degraded workspace snapshots. The exact current source, activation callers, regression tests, and focused race-enabled test results were reviewed.
- Candidate: Branch `legion/supervisor`, HEAD `9d160f8c48490dbd43bcd51c3ee35c73469b8b21`, with the uncommitted Supervisor working tree bound by the evidence manifest below.
- Coverage: REDUCED COVERAGE. This is a focused Go source/call-chain and local headless test pass, not a live service, provider, Desktop, signing, packaging, or production certification.
- Open findings in this focused scope: 0 Critical, 0 High, 0 Medium, 0 Low. H1 and M1 are verified closed by the current source and tests. No new regression was found.
- Ship Gate status: Security clears this exact candidate to proceed to a fresh Quality pass. The stale pre-repair Quality report must not be reused.

## Surface coverage checklist

### SvelteKit attack surface

Not applicable. No SvelteKit surface was part of these Go repairs.

### Authorization and tenancy (Drizzle / Neon)

None detected in the focused delegated-authorization call chains. Drizzle and Neon are not used by the reviewed code. This is not a new whole-repository authorization certification.

### Secrets and environment

None introduced by the reviewed repair logic. No credential material was read or printed. The broader prior confidentiality review is outside this focused re-run.

### Webhooks and third-party intake

Not applicable. The reviewed changes contain no webhook or provider intake path.

### Dependencies and supply chain

No dependency changes were part of this focused review. `go mod verify` was not independently re-run in this pass; the parent's claim is not treated as this pass's evidence.

### Headers and transport

Not applicable. No HTTP header or transport configuration changed in the reviewed paths.

### AI-generated code patterns

The activation trust boundary was explicitly re-read rather than inferred from test descriptions. No new missing-check or fail-open pattern was found in the two repaired paths.

### PII and logging hygiene

None detected in the reviewed repair paths. No personal paths, credentials, or private payloads are included in the report evidence.

## Findings detail

### [HIGH] H1 closed: current incident authority is revalidated during both activation paths

- **Location:** `supervisor/internal/bootstrap/delegation.go:385-394`, `:397-451`; `supervisor/internal/bootstrap/incident.go:36-64`; `supervisor/internal/bootstrap/delegation_test.go:176-204`.
- **Surface:** Delegated activation authorization.
- **Description:** The previous gap allowed a delegation saved during an open incident to remain usable after that incident was closed or its authority changed. The current shared helper loads the durable parent registration and calls `VerifyIncidentDelegation` for BRAND requests. `DelegationForIdentity` invokes it at line 419, and `verifyDelegatedClaim` invokes it at line 443.
- **Evidence:** `VerifyIncidentDelegation` reads the durable incident at `incident.go:44-49` and requires schema version 1, an exact incident and workspace match, `incident.State == "open"`, the current leader identity and generation, and the current roster generation. Lines 51-62 require exactly one matching COOP fix chip with the exact child session, principal generation, and key identity. `activation.go:57-61` and `:97-100` route COOP record and claim verification through `verifyDelegatedClaim`; `operator/identity.go:154-159` and `cmd/supervisor/hook.go:116-119` use `DelegationForIdentity` for identity activation.
- **Repair verification:** The regression at `delegation_test.go:176-204` first saves and accepts a valid delegation, then persists `incident.State = "closed"` and requires both `DelegationForIdentity` and `verifyDelegatedClaim` to return `delegationRejected`. The original authenticated delegation path also still calls `VerifyIncidentDelegation` at `internal/runtime/delegation.go:55-63`.
- **Status:** Closed on the current candidate. Focused runtime evidence: `library/requirements/reports/security-final/focused-tests.txt`.

### [MEDIUM] M1 closed: valid degraded snapshots now degrade top-level service health

- **Location:** `supervisor/internal/core/service.go:192-206`; `supervisor/internal/core/snapshot_failure_test.go:45-68`.
- **Surface:** Operator status integrity and truthful health reporting.
- **Description:** The previous aggregator copied valid workspace JSON while only reacting to snapshot errors, empty snapshots, and malformed JSON. The current loop also decodes each valid snapshot's `state` and sets the top-level state to `degraded` when the workspace state is `degraded`.
- **Evidence:** `service.go:195-199` preserves fail-closed handling for snapshot failures and malformed data. Lines 200-205 unmarshal the snapshot and apply `health.State == "degraded"` to the aggregate state before returning it at lines 208-215.
- **Repair verification:** The regression at `snapshot_failure_test.go:51-68` returns valid JSON with `state=degraded`, invokes `operator_status`, and fails if the top-level state is not `degraded`. The pre-existing malformed/failure test remains present at lines 18-43.
- **Status:** Closed on the current candidate. Focused runtime evidence: `library/requirements/reports/security-final/focused-tests.txt`.

## Remediation summary

| Severity | Previously open findings | Fixed by this audit session | Verified closed on current candidate | Open after re-evaluation |
|---|---:|---:|---:|---:|
| Critical | 0 | 0 | 0 | 0 |
| High | 1 | 0, parent repaired before this frozen pass | 1 | 0 |
| Medium | 1 | 0, parent repaired before this frozen pass | 1 | 0 |
| Low | 0 in focused scope | 0 | 0 | 0 |

## Re-evaluation

Independent focused checks ran against the actual working tree, not the parent's report:

- `GOTOOLCHAIN=local go test -race -count=1 -run 'TestDelegationRevalidatesCurrentIncidentAuthority|TestDelegationAcceptsBoundedBRANDFixChip|TestBRANDDelegationRequiresSupervisorOwnedCurrentIncidentBinding' ./internal/bootstrap`: PASS, package result `ok`, exit 0.
- `GOTOOLCHAIN=local go test -race -count=1 -run 'TestOperatorStatusDegradesWhenValidWorkspaceSnapshotIsDegraded|TestOperatorStatusDegradesOnAnyWorkspaceSnapshotFailure' ./internal/core`: PASS, package result `ok`, exit 0.
- Observed in `library/requirements/reports/security-final/focused-tests.txt`, timestamped `2026-12-24 05:04:03 EST` to `05:04:05 EST`, Go `1.27.4 darwin/arm64`.
- `library/requirements/reports/security-final/candidate-manifest.sha256` binds the reviewed Supervisor files. Manifest SHA-256: `52c42a894af1cdd1df4be436015257692927e5058f56030f02b264662a7808c8`. No implementation files were edited during this pass.

Remaining limits: the full suite, full race suite, vet, gofmt, and module verification were not independently re-run here because the assigned pass was focused and time-bounded. Live ZCode, provider, Desktop, service activation, signing, notarization, packaged artifacts, and non-headless tray behavior remain NOT_RUN. The earlier whole-candidate confidentiality findings are not re-certified by this narrow report.

## Next step

Proceed to `quality-stinger` on this exact candidate with a fresh Quality report. The existing pre-repair `library/requirements/reports/supervisor/2026-12-24-qa-report.md` is NOT_CLEAR and stale; it must not be reused. If any reviewed source changes after this report, Security clearance expires and the focused re-evaluation must be repeated on the changed bytes.

Commit, push, and merge remain outside this pass and require their own authorization. The parent orchestrator remains responsible for `github-repo-health-stinger` after fresh Quality upon subsequent approval.
