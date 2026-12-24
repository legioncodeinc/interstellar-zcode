# QA Report: Supervisor native verification and source installation, final repaired candidate

**Plan document:** `library/knowledge/private/supervisor/01-scope-and-requirements.md`, `02-architecture-and-desktop.md`, `04-lifecycle-and-native-protocol.md`, `06-setup-seeding-and-migration.md`, and `08-delivery-and-acceptance.md`
**Audit date:** 2026-12-24
**Base branch:** `origin/main` at `d167c39446120b67efe67a5ffbc67b8d96cee059`
**Head:** `legion/supervisor-readme` at `d167c39446120b67efe67a5ffbc67b8d96cee059`, plus the reviewed uncommitted bytes
**Auditor:** quality-wasp-drone
**Report path:** `library/requirements/reports/supervisor/native-verification-quality-final.md`
**Candidate manifest SHA-256:** `5b6a41ac5f13bed84deedb065b7ad526cf9e97650d5702636af9e55e8e9e549f`
**Plan manifest SHA-256:** `19036e63604c22ba36bd44dc85b13b8e8773f7179edc0548532276b3f2826b3a`
**Security evidence:** Imported invoker statement supplied with this task: a fresh Security re-evaluation returned CLEAR on the repaired visible-projection comparison in the exact current uncommitted candidate. No separate Security report path, completion timestamp, digest, or candidate manifest was supplied, so none is invented here. Older file-backed Security and Quality verdicts were not reused.
**Verification packet:** Embedded here because only this report file was authorized. This is a self-authored evidence record, not a signed attestation or independent approval.
**Claim boundary:** Source/diff review, local affected-package tests, race tests, vet, and the documented offline relocated packaging lifecycle. No live ZCode host, Desktop UI, provider/model call, signing, notarization, Gatekeeper, launchd/service activation, installed update, rollback, or performance acceptance was exercised.

**Candidate identity and freeze rules**

- Repository: `<supervisor-worktree>`. HEAD equals `origin/main`; identity is the dirty content, not HEAD alone. No developer-home directories are retained in this report.
- Manifest algorithm: sort relative paths lexicographically, emit `<lowercase SHA-256><two spaces><relative path><newline>` for each file, then SHA-256 hash the concatenated bytes. The five plans use the same algorithm independently.
- Scope: the 18 implementation, directly load-bearing adapter/runtime, module, documentation, and packaging files listed below. Unchanged repository files, unrelated agent reports, `library/reports/`, credentials, module caches, external toolchains, generated temporary package output, and this report are excluded.
- Content is pinned; file modes and symlink metadata are outside this manifest. Temporary packaging output was removed by the Go test harness and has no retained output digest.
- Freeze observed at 2026-12-24 06:36:03 EST. Recomputation after the checks emitted the same candidate aggregate and plan aggregate. The candidate in-process double hash printed `CANDIDATE_DOUBLE_HASH_MATCH=True` at 06:36:48 EST. Printed values, rather than discarded audit-side typed-literal comparisons, are the retained consistency evidence.
- Prior history: `native-verification-quality.md` remains untouched and historical. Its NOT_CLEAR verdict applied to older bytes. Earlier full 17-package normal/race suites, vet, and module verification remain imported evidence for their older candidate and were not promoted to fresh final-candidate proof.

**Candidate manifest rows**

```text
e9ca8cd9c5f27d4aeb71dfac0af8ed4d884403cb6069eb6c4ed7a0c81744629f  README.md
4ca05837a1f2fffb282fa2b42b0271bd8021490d53463ebd6bfa442737d36631  supervisor/README.md
3a375b06cb7b83a76f2ea6f122490abd02d316734c685f943025b0202cd7dd6b  supervisor/cmd/supervisor/operator.go
f4f2dcc0a8f841634762ab500bc1ca71c6e8bb1cc93c130d083ed391ece2a445  supervisor/cmd/supervisor/registry.go
937c4b42d5352239ca908ab3a5e4ae24339171b8a9716b70c38c0f32b24ee828  supervisor/cmd/supervisor/setup_native.go
a6cad5dd8f20399c2ac2fa3dc7640fc6cd9494dbe1016befa168381dd623adc3  supervisor/cmd/supervisor/setup_native_test.go
9dc91885084c9338330e57b60f38ccdd2482068dd80b43f5949fa85d81e66809  supervisor/go.mod
bab6d782756125d2480be916ca51f344a532de96180510bac364d3d9a683e47f  supervisor/go.sum
124eb8938c9eb487f8bbb7787226e122a804bf59737e44c615b657ff9655a7c2  supervisor/internal/nativeprotocol/connection.go
1acb065efaaec628e5e417d5c35d8f89b37aadba4d4e8e66509d85a152dc72b7  supervisor/internal/nativeprotocol/operations.go
5387d5af048eec863fff21e95a958d38774f14d0d0611be1802346848464fed6  supervisor/internal/nativeprotocol/process_test.go
42e79c59c0151688d2b761c2baf6e73683c2d744f4ed5e541c7e07531593f4cc  supervisor/internal/nativeprotocol/types.go
5a1e268f144ba86456da01fa1ff70369f104d6b80c7bd9d544818bf9319668cc  supervisor/internal/runtime/delivery_evidence.go
802d51128f58970c146ff5943c7903740f8dae5de87166f342b26ca2428ed62a  supervisor/internal/setup/verification.go
994e1cf60be21240fdce6edce80a38aa2cb917b586c072e85ac2f0210008d103  supervisor/internal/setup/verification_close_test.go
b0a13f4ed58e5035893838b611e19571581e4d9316392b56b8d78a4931e109ee  supervisor/packaging/README.md
e39705b995402d7632b280cb1cc23e27343c67bc5cef84e9209bc76b147381da  supervisor/packaging/integration_test.go
e34bc83053e43c13c0df9227aa4e6a57a1a8e0543a483a5641fc37d0322a6da5  supervisor/packaging/release.json
```

**Checks actually run by this Quality audit**

| ID | Invocation and cwd | Timing / runner | Observed result | Scope / status |
|---|---|---|---|---|
| Q01 | `git -C <repo> status --short --branch`, `rev-parse HEAD origin/main`, tracked/staged/three-dots name-status and `git diff --check` | Local Git; first inventory 06:35 EST | Exit 0. HEAD and base both `d167c394...e059`. Five modified files and three new Go files in the implementation; pre-existing report artifacts were excluded. No staged or committed delta. `git diff --check` and staged equivalent exited 0 with no whitespace output | PASS for inventory and whitespace |
| Q02 | Full reads of all eight changed implementation/documentation files plus directly load-bearing native types, operations, runtime delivery, packaging integration, both READMEs, module files, and all five source guides; plan helper used as a seed and manual extraction used where the guides are tables rather than PRD stories | Static review during 06:35 to 06:36 EST | Complete scoped read. The repair retains complete `VisibleMessage` values and compares them with `reflect.DeepEqual`; body mismatch, operation mismatch, missing operation, duplicate, no-retry and close coverage is present | PASS for static coverage only |
| Q03 | From `supervisor/`: `GOPROXY=off GOTOOLCHAIN=local go test -mod=readonly -count=1 -timeout=60s ./cmd/supervisor ./internal/setup ./internal/nativeprotocol` | 06:36:08 to 06:36:10 EST; Go 1.27.4 darwin/arm64 | Exit 0, signal NONE. `cmd/supervisor ok 1.449s`; `internal/setup ok 0.221s`; `internal/nativeprotocol ok 0.410s` | PASS for all tests in the three affected packages |
| Q04 | From `supervisor/`: `GOPROXY=off GOTOOLCHAIN=local go test -mod=readonly -race -count=1 -timeout=60s ./cmd/supervisor ./internal/setup ./internal/nativeprotocol` | 06:36:10 to 06:36:13 EST; Go 1.27.4 darwin/arm64 | Exit 0, signal NONE. `cmd/supervisor ok 2.566s`; `internal/setup ok 1.198s`; `internal/nativeprotocol ok 2.439s` | PASS for affected-package race coverage |
| Q05 | From `supervisor/`: `SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 GOPROXY=off GOTOOLCHAIN=local go test -mod=readonly -count=1 -timeout=60s -run '^TestRealRelocatedBuildAndOfflineLifecycle$' -v ./packaging` | 06:36:13 to 06:36:15 EST; Go 1.27.4 darwin/arm64 | Exit 0, signal NONE. One test run and passed: `TestRealRelocatedBuildAndOfflineLifecycle (1.43s)`; package `ok 1.525s` | PASS for reproducible relocated current-architecture builds, embedded-path exclusion, offline version/headless startup, and orderly shutdown. Explicit signature/notarization/update/Desktop service assertions remained NOT_RUN inside the test |
| Q06 | From `supervisor/`: `GOPROXY=off GOTOOLCHAIN=local go vet ./cmd/supervisor ./internal/setup ./internal/nativeprotocol` | 06:36:27 EST; Go 1.27.4 darwin/arm64 | Exit 0, no diagnostics | PASS for affected-package vet |
| Q07 | `gofmt -l` over the seven changed Go files | Local gofmt during 06:36 EST | No changed Go file was reported for formatting. Two aggregate audit invocations contained incorrect paths and exited 2; the remaining close test was then checked directly and exited 0. These were audit invocation errors, not compiler or formatting failures in candidate bytes | PASS for formatting content; no files rewritten |
| Q08 | Deterministic SHA-256 inventory and recomputation; bounded five-guide glob for final plan receipt | Freeze 06:36:03 EST; recomputation 06:36:36 to 06:36:53 EST | Candidate aggregate `5b6a41ac5f13bed84deedb065b7ad526cf9e97650d5702636af9e55e8e9e549f` before and after; candidate double hash true. Plan aggregate `19036e63604c22ba36bd44dc85b13b8e8773f7179edc0548532276b3f2826b3a` before and after. Mistyped expected literals in two audit-only comparisons were discarded; no expected value is inferred from those false labels | PASS for scoped integrity binding only; no signature or independent attestation |
| Q09 | Fresh full 17-package normal/race suites, full-module vet, module verification, `go install`, and direct source-installed `supervisor version` | Not executed | Earlier parent results predate the final cmd-only remediations; affected packages and packaging were freshly checked instead. Unaffected full suites were not rerun | NOT_RUN independently |
| Q10 | Live native host operation-correlation canary, intentional provider turn, Desktop UI, signing/notarization/Gatekeeper, service/update activation, and performance measurements | Not executed | No live evidence supplied or collected by this audit | NOT_RUN |

**Acceptance boundaries**

- Genuine host operation correlation: NOT_RUN. The setup path now requires a nonempty acknowledged `NativeOperationID` and the same assistant `Metadata.OperationID` through both readers. A host without that support fails closed and remains unverified; this is required behavior, not a defect.
- Positive intentional-turn support is source and fake-host capability only. No live prompt or provider call occurred. The zero-turn setup path performs no `Send` and therefore does not claim a zero-turn production acceptance test beyond the fake scope.
- Exact visible fidelity is established at the bounded `VisibleMessage` projection: IDs, role, ordered text parts, and `InputID`, `QueryID`, `OperationID` metadata. Private synthetic context and visibility bytes are not compared as visible content.
- Direct Desktop UI, interactive usability, Desktop concurrency, genuine provider/model connectivity, non-headless tray, launchd/service activation, codesign/Developer ID, notarization/Gatekeeper, installed update/rollback, and performance budgets remain NOT_RUN.
- README installation: static PASS. The instructions match `go 1.25`, tested Go 1.27.4, Supervisor 0.1.0, and the unsigned/no-activation boundary. The documented `go install` command itself was not run; relocated package version startup was exercised by Q05.

## Summary

The repaired candidate is CLEAR with zero Critical issues, zero Warnings, and zero Suggestions in the assigned scope. The former false-positive path is closed by complete visible-message comparison and a same-ID, same-metadata assistant-body mismatch regression test, while operation correlation still fails closed without replay. This exact candidate is ready to hand to Repository Health; that recommendation does not assert live acceptance or authorize any commit, push, activation, or release action.

## Scorecard

| Category | Status | Notes |
|---|---|---|
| Completeness | PASS | Every in-scope delta requirement is implemented; unexecuted live acceptance is explicitly NOT_RUN |
| Correctness | PASS | Full bounded visible projections are compared, correlation is mandatory, and cleanup/no-retry behavior passed ordinary and race tests |
| Alignment | PASS | Changes stay within setup/native verification, package version propagation, cleanup, and source-install documentation |
| Gaps | PASS | Assistant-body mismatch coverage now accompanies ID, operation, duplicate, no-retry and close cases; no remaining scoped test gap found |
| Detrimental | PASS | Affected-package tests, race tests, vet and relocated offline lifecycle passed; no accidental edit damage or new side channel found |

## Critical Issues (must fix)

None.

## Warnings (should fix)

None.

## Suggestions (consider improving)

None.

## Plan Item Traceability

`N/A` means unchanged baseline or outside this delta, not fresh acceptance proof. `NOT_RUN` is an execution boundary, not a newly assigned defect. Fake hosts and packaged headless fixtures are not promoted to live host, Desktop, provider, signing, service, or release proof.

| # | Plan Requirement | Status | Implementation Location | Notes |
|---|---|---|---|---|
| REQ-01 | Concurrent registered projects | N/A | unchanged baseline | No new concurrency proof claimed |
| REQ-02 | Workspace-bound `/interstellar` activation | N/A | unchanged baseline | Activation not changed |
| REQ-03 | TARS manages only its own crew | N/A | unchanged baseline | Role authority not changed |
| REQ-04 | Cross-workspace actions rejected | PASS for scoped setup binding | `supervisor/cmd/supervisor/setup_native.go:145-168`; tests `:139-174` | Exact session and workspace required |
| REQ-05 | Inter-agent/session communication enters through MCP | PASS for delta | `supervisor/cmd/supervisor/setup_native.go:22-35` | Setup adapter only; no crew side channel added |
| REQ-06 | Lifecycle recovery never starts a model turn | PASS for source/fake zero-turn scope | `setup_native.go:120-197`; `setup_native_test.go:121-137` | No zero-turn Send; real-host model trace NOT_RUN |
| REQ-07 | Shared session has identical visible history exactly once | PASS for bounded source/fake scope | `setup_native.go:170-175,253-255,298-325`; `nativeprotocol/types.go:180-199`; tests `:271-346` | Complete visible messages compared; real Desktop proof NOT_RUN |
| REQ-08 | Reconnection serializes native protocol steps | PASS for fake scope | `setup_native.go:83-256` | Ordered protocol, recovery, discovery and optional work send |
| REQ-09 | Role names remain workspace independent | N/A | unchanged baseline | Roster not changed |
| REQ-10 | State survives restarts | N/A | unchanged baseline | Correlation restart canary NOT_RUN |
| REQ-11 | Bounded mailbox and logs | N/A | unchanged baseline | Retention not changed |
| REQ-12 | No secrets/private prompts in status or logs | PASS for delta | `setup_native.go:104-345`; `nativeprotocol/types.go:193-199` | No new body-bearing status or logging path |
| REQ-13 | Normal Desktop interaction remains usable | NOT_RUN | no Desktop observation | Fakes cannot close this requirement |
| REQ-14 | Useful tray health | N/A | unchanged baseline | Packaged headless startup is not tray UI acceptance |
| REQ-15 | No application patch required | PASS for delta | `internal/nativeprotocol/connection.go:151-213` | Existing approved app-server executable boundary reused |
| REQ-16 | Server-verified identity before privileged operations | N/A | unchanged baseline | Auth/delegation not changed |
| NG-1 | No controller LLM or keep-alive turns | PASS | `setup_native.go:177-197` | Explicit authorized setup turns only |
| NG-2 | No replacement chat frontend | PASS | `README.md:113-126` | Source-install documentation only |
| NG-3 | No global/shared crew authority | PASS | unchanged baseline | Scope preserved |
| NG-4 | No public listener or hosted fleet | PASS | unchanged baseline | No listener added |
| NG-5 | No credential/proxy/provider-login feature | PASS for delta | `cmd/supervisor/registry.go:118-135` | Existing approved-host boundary reused |
| NG-6 | No Electron bridge or ZCode edits | PASS | `internal/nativeprotocol/connection.go:168-177` | Existing app-server boundary |
| NG-7 | No guaranteed immediate generation cancellation | PASS | unchanged baseline | No interruption added |
| NG-8 | No unauthorized platform/signing claim | PASS | `README.md:115-126`; `supervisor/README.md:5-10` | Explicit macOS and unsigned-local limits |
| NG-9 | No silent unregistered Desktop attachment | PASS for source/fake scope | `setup_native.go:145-168` | Exact discovery enforced; real trust/attachment NOT_RUN |
| ARC-DESKTOP | Discovery, registration, attachment and exact history precede compatibility | PASS for native source/fake scope | `setup_native.go:145-256`; `operator.go:105-121,175-250` | Promotion follows all checks; direct Desktop checks NOT_RUN |
| ARC-CONNECTION | Keep-alive stops before model work; work uses same connection | PASS for source/fake scope | `setup_native.go:120-143,199-256` | Recovery precedes optional Send |
| PROTO-CODEC | Native frames and interleaved host requests supported | N/A | existing native codec | Codec structure unchanged |
| PROTO-CAP | Required capabilities gate setup | PASS | `setup_native.go:104-118`; `internal/setup/verification.go:64-79` | Version and required capabilities observed |
| PROTO-RECOVERY | Ready confirmation has fresh nonrolling generation revision | PASS for fake scope | `setup_native.go:120-143`; tests `:121-174` | Generation and revision failures covered; live host NOT_RUN |
| PROTO-HISTORY | Exact visible identity/body compared, not private context | PASS for bounded source/fake scope | `setup_native.go:172-175,253-255,298-335`; `nativeprotocol/operations.go:357-443` | Full public projection compared, including ordered parts and complete metadata |
| PROTO-CORRELATION | Missing/inconsistent correlation fails closed with no replay | PASS for fake fail-closed scope; host compatibility NOT_RUN | `setup_native.go:199-256,272-325`; tests `:250-269,332-420`; `nativeprotocol/operations.go:278-354` | Missing ID yields no second connection; send failure and mismatches are not replayed |
| SETUP-ORDER | Verified checks precede compatibility evidence | PASS | `internal/setup/verification.go:33-97`; `operator.go:105-121` | Ordered stop-on-failure checks |
| SETUP-RECEIPT | Intentional turns remain separate from zero-turn proof | PASS | `operator.go:145-151,175-250` | Only 0, 1 or 2 accepted; failures become NOT_VERIFIED |
| SETUP-CLEANUP | Connected children close on success and failure | PASS for unit/fake scope | `internal/setup/verification.go:49-51`; `verification_close_test.go:47-70`; `setup_native_test.go:301-330` | Both primary and secondary close once in body mismatch case |
| D0 | Contract fixtures and adversarial input rejection | N/A | unchanged baseline | No fresh D0 gate claimed |
| D1 | Native connection and lifecycle delivery | Scoped implementation PASS; full exit NOT_RUN | native setup delta and existing native protocol | Affected headless tests pass; live two-project baseline NOT_RUN |
| D2 | Workspace state and mailbox | N/A | unchanged baseline | No fresh D2 proof |
| D3 | Crew activation and verification receipts | Scoped verification PASS; full exit NOT_RUN | `operator.go:175-250` | Live crew/Desktop interaction NOT_RUN |
| D4 | Tray, signed package and optional service | Headless packaging subset PASS; full exit NOT_RUN | `packaging/integration_test.go:15-55` | Q05 passed; non-headless, signature, service and update checks remain NOT_RUN |
| D5 | Migration and rollout | N/A | unchanged baseline | Migration not changed |
| ACC-01 | Independent TARS activations | N/A | unchanged baseline | NOT_RUN here |
| ACC-02 | Concurrent shared role names | N/A | unchanged baseline | NOT_RUN here |
| ACC-03 | Unregistered principal/scope forgery | N/A | unchanged baseline | NOT_RUN here |
| ACC-03A | Delegated proof field substitution | N/A | unchanged baseline | NOT_RUN here |
| ACC-03B | Nonrecipient mailbox reads | N/A | unchanged baseline | NOT_RUN here |
| ACC-04 | Concurrent project protocol fences | N/A | unchanged baseline | NOT_RUN here |
| ACC-05 | Stalled A and healthy B | N/A | unchanged baseline | NOT_RUN here |
| ACC-06 | Recover persisted Desktop session and share history | Scoped fake PASS; live NOT_RUN | `setup_native.go:120-256` | Synthetic recovery passes; real Desktop session NOT_RUN |
| ACC-07 | Keep-alive has no message or inference | PASS for zero-turn source/fake scope | `setup_native.go:177-197`; `setup_native_test.go:121-137` | Real model metrics NOT_RUN |
| ACC-08 | Marked histories match exactly once in both clients | PASS for bounded fake scope | `setup_native.go:253-255,298-325`; tests `:271-420` | Body mismatch test varies only assistant text and expects failure, one send and both closes |
| ACC-09 | Concurrent Desktop work is preserved | NOT_RUN | no live concurrency observation | No-retry source path reviewed only |
| ACC-10 | Post-acceptance recovery joins exact operations | Fail-closed source PASS; full host matrix NOT_RUN | `setup_native.go:211-256`; `internal/runtime/delivery_evidence.go:11-42` | No restart, repeated-body or concurrent Desktop canary |
| ACC-11 | Pending work and claims survive restart | N/A | unchanged baseline | NOT_RUN here |
| ACC-12 | Exact storage reserves and retention | N/A | unchanged baseline | NOT_RUN here |
| ACC-13 | Unregistered project fails without compatibility | Scoped source/fake PASS; real trust NOT_RUN | `setup_native.go:145-168` | Discovery failures pass closed |
| ACC-14 | Credential errors do not leak | N/A for deep Security; delta PASS | public verification result paths | No credential callback changed |
| ACC-15 | Missing capability disables operation | PASS for setup fake scope | `setup_native_test.go:139-174` | Mailbox preservation unchanged and not rerun |
| ACC-16 | Malformed/symlinked storage rejected | N/A | unchanged baseline | Storage not changed |
| ACC-17 | Second core conflicts | N/A | unchanged baseline | Core lock not changed |
| ACC-18 | Bounded service restart and logs | NOT_RUN | unchanged baseline | No service activation performed |
| ACC-19 | Tray pause preserves status/user work | NOT_RUN | unchanged baseline | No non-headless tray proof |
| ACC-20 | Additive idempotent registration | N/A | unchanged baseline | Registration appliers unchanged |
| ACC-21 | Unknown methods/fields rejected | N/A | existing strict codec | Wire schema unchanged |
| ACC-22 | Truthful private-safe degraded tray | N/A | unchanged baseline | Tray projection unchanged |
| ACC-23 | Malicious migration archive rejected | N/A | unchanged baseline | Migration unchanged |
| ACC-24 | Reproducible signed macOS application and update proof | Offline unsigned subset PASS; full criterion NOT_RUN | `packaging/integration_test.go:15-55`; `packaging/release.json:6` | Q05 covers relocated reproducibility and offline lifecycle only |
| README-INSTALL | Verified source-install instructions and honest limits | PASS for static docs; source install NOT_RUN | `README.md:109-126`; `supervisor/go.mod:3`; `supervisor/packaging/release.json:6` | Go 1.25 minimum, Go 1.27.4 tested, Supervisor 0.1.0, unsigned/no activation |

## Files Changed

- `README.md` (M), adds Supervisor 0.1.0 source installation, Go requirements, and unsigned/no-activation limits
- `supervisor/cmd/supervisor/operator.go` (M), installs the native verification host, caps intentional turns at two, and wires receipt/binding promotion to observed checks
- `supervisor/cmd/supervisor/setup_native.go` (A), adds approved-host checks, recovery, discovery, full visible-history comparison, exact operation correlation, no-retry behavior and cleanup
- `supervisor/cmd/supervisor/setup_native_test.go` (A), covers lifecycle/discovery failures, zero-turn, explicit turns, no retry, duplicate/correlation, full-body mismatch and cleanup
- `supervisor/internal/nativeprotocol/connection.go` (M), carries verified package provenance version into `Connection.PackageVersion()` without changing package approval gates
- `supervisor/internal/nativeprotocol/process_test.go` (M), asserts accepted package version `0.18.4`
- `supervisor/internal/setup/verification.go` (M), closes an optional context-aware verification host after success or failure
- `supervisor/internal/setup/verification_close_test.go` (A), verifies exactly one close at each verification outcome
