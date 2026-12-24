# Final repository health gate: Supervisor candidate

**Repository:** legioncodeinc/interstellar-zcode
**Local branch:** `legion/supervisor`
**Base and local HEAD:** `9d160f8c48490dbd43bcd51c3ee35c73469b8b21`
**Audit date and observation window:** 2026-12-24, 05:18:29 to 05:19:14 EST
**Data collection mode:** Local clone + gh CLI read-only API queries with `repo` access, plus direct upstream HTTP GETs
**Coverage gaps:** Organization-level Actions token defaults, hosted runner policy, cache provenance under an actual run, Actions environment protections, and external OIDC provider policy were not exposed. The workflow declares no environment or OIDC integration. Dependency-review enablement is not represented by the observed settings response. These unknowns do not make any of the eight dimensions N/A.
**Audited by:** github-repo-health-wasp-drone
**Audit boundary:** Observational only. Apart from creating this authorized report, no files were changed. No implementation, CI, ruleset, settings, installation, commit, push, PR, workflow execution, or external side effect was performed.

## Final disposition: CLEAR for a later owner-authorized commit

Both prior repository-health blockers are cleared on the combined evidence of the literal local candidate and the live Main ruleset:

| Prior blocker | Final result | Direct evidence |
| --- | --- | --- |
| Missing workflows and required checks | CLEARED for commit handoff | Local `.github/workflows/ci.yml` defines `Supervisor Go verification` and `Secret scan`, with `pull_request` and `merge_group` triggers and no conditional job skip. Live ruleset `Main` requires both exact contexts. |
| Missing CODEOWNERS and approval floor | CLEARED for commit handoff | Local `.github/CODEOWNERS` has a valid repository-wide rule and the referenced individual account exists. The live ruleset requires one approving review, CODEOWNER review, and stale-review dismissal. |

This is not merge, push, production, or hosted-CI approval. The `.github/` candidate remains untracked and uncommitted. Live base `main` therefore still has no `.github/` directory, no CODEOWNERS file, and no workflow. Actual GitHub Actions execution is **NOT_RUN** because commits and pushes remain unauthorized. The required contexts will be enforceable only after the candidate is published through separately authorized actions and GitHub reports results for the relevant candidate ref.

The supplied independent narrow Security result remains CLEAR. The supplied parent direct-evidence parity report also remains applicable: the current workflow SHA-256 exactly matches its recorded hash. This audit did not rerun the implementation suites or secret scan.

## Candidate-aware overall score: 66.6/100

All eight dimensions have sufficient evidence. Assessed weight is 100%. Formula: `10 x sum(raw score x decimal weight)`.

The primary score is candidate-aware: CODEOWNERS and CI density use the literal local candidate, while ruleset and settings scores use the live base repository. For comparison, scoring those two local-only dimensions as their current live-base values gives **42.6/100**. Neither figure claims hosted Actions success.

| # | Dimension | Candidate raw score | Weight | Candidate weighted | Current live-base raw score |
| --- | --- | ---: | ---: | ---: | ---: |
| 1 | Branch protection / rulesets | 8/10 | 20% | 1.60 | 8/10 |
| 2 | Commit quality | 8/10 | 15% | 1.20 | 8/10 |
| 3 | CODEOWNERS coverage | 6/10 | 15% | 0.90 | 0/10 |
| 4 | CI workflow density | 10/10 | 15% | 1.50 | 0/10 |
| 5 | Docs presence | 2/10 | 10% | 0.20 | 2/10 |
| 6 | Repository settings | 7/10 | 10% | 0.70 | 7/10 |
| 7 | Issue and PR templates | 0/10 | 8% | 0.00 | 0/10 |
| 8 | .gitignore coverage | 8/10 | 7% | 0.56 | 8/10 |
|  | **Total** |  | **100%** | **6.66 = 66.6/100** | **4.26 = 42.6/100** |

## Candidate identity and direct-evidence parity

- `git status --short --branch` reported `legion/supervisor...origin/main` with untracked `.github/`, `supervisor/`, and report paths. The candidate files are not represented by a commit SHA.
- Both local HEAD and the local `origin/main` reference resolved to the recorded base commit above. The branches API returned the same live `main` SHA.
- Fresh `shasum -a 256 .github/workflows/ci.yml` returned `9c5392f8102712a8db855dec787c6ee5f691099f22ae1fa86c819c024dc03921`, matching `library/requirements/reports/supervisor/repository-health/ci-quality-review.md` byte for byte for that digest.
- Literal `.github/workflows/ci.yml:30` contains `actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff`; the substring is `dde7`.
- Fresh direct upstream GETs returned HTTP 200 for all three literal pinned commits: `actions/checkout@11d5960a326750d5838078e36cf38b85af677262`, `actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff`, and `gitleaks/gitleaks-action@ff98106e4c7b2bc287b24eaf42907196329070c7`. The setup-go value contains `dde7`.

## Branching strategy (qualitative)

**Observed strategy:** GitHub Flow. History contains short-lived `legion/` branches merged by PR into `main`, with no `develop` branch. The local `legion/supervisor` branch follows that convention but is unpublished.

**Documented:** Yes. `README.md:64` describes one outcome on its own branch as one pull request.

**Branch inventory:** The live branches API returned only `main`, protected by the active ruleset, and no open PRs. Three local remote-tracking refs remain for merged work but were not returned by the live API and are not counted as live branches. Live stale branch count is zero; no open PR age exists to measure.

**Assessment:** The branch model is consistent with the documentation. The prior material gap was enforcement and verification, not branch naming.

## 1. Branch protection / rulesets (8/10)

**Enforcement mechanism:** Active repository GitHub Ruleset `Main`, ID 29356376, targeting `~DEFAULT_BRANCH`. Legacy branch protection returned HTTP 404, but the active ruleset is authoritative evidence of protection.

**Settings URL:** https://github.com/legioncodeinc/interstellar-zcode/rules/29356376

| Rule | Observed live status | Assessment |
| --- | --- | --- |
| Required pull request | Enabled, one approving review | Meets minimum floor |
| Required status checks | `Supervisor Go verification`, `Secret scan` | Exact candidate job-name parity |
| Non-fast-forward | Enabled | Force pushes blocked |
| Deletion | Enabled | Default-branch deletion blocked |
| Dismiss stale reviews | Enabled | Meets minimum floor |
| CODEOWNER review | Enabled | Candidate supplies the missing ownership map |
| Last-push approval | Disabled | Optional residual hardening |
| Conversation resolution | Disabled | Optional residual hardening |
| Strict up-to-date checks | Disabled | Optional residual hardening |
| Required linear history | Absent | Nice-to-have not present |
| Required signatures | Absent | Nice-to-have not present |
| Bypass actors | None listed | Querying identity cannot bypass |

The 8/10 score reflects all minimum rules without two rubric nice-to-have additions. The ruleset is live now; the files needed to satisfy its checks and CODEOWNER rule on future changes remain local candidate evidence until published.

## 2. Commit quality (8/10)

**Sample:** All 33 commits available from `git log -100`.

| Metric | Observed value |
| --- | ---: |
| Conventional Commits adherent | 26/33, 78.8% |
| Average subject length | 66.85 characters |
| Exact generic or noise subjects | 0 |
| Non-adherent subjects | 7 |
| Merge commits | 6 |
| Breaking-change documentation | One `!` subject with matching footer |
| Commitlint or equivalent CI | Absent |

The 8/10 score is the 75-89% adherence tier. Non-adherent subjects are six merge commits and one legacy non-CC subject. The history is not squash-only, so individual subjects remain auditable. No history rewrite is recommended.

## 3. CODEOWNERS (6/10 candidate, 0/10 live base)

**Candidate location:** `.github/CODEOWNERS:1-2`.

- The catch-all `*` rule covers the repository, including `supervisor/` and `.github/workflows/`.
- No malformed pattern was observed. The referenced account was independently resolved through the users API as a valid GitHub user.
- Ownership type is individual only, so the rubric caps the candidate at 6/10 despite full path coverage. Team ownership would be more resilient if a durable team exists.
- Live `GET contents/.github?ref=main` returned HTTP 404. The current live base therefore remains 0/10 for this dimension until the candidate is published.
- The live ruleset now has `require_code_owner_review: true`; this is settings evidence, not proof that an uncommitted ownership file is active.

No nonexistent owner was invented or silently skipped.

## 4. CI workflow density (10/10 candidate, 0/10 live base)

**Candidate workflows found:** One, `.github/workflows/ci.yml`, with two jobs.

| Workflow or job | Triggers | Quality and type | Tests | Build evidence | Security | Timeout | Required context |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `Supervisor Go verification` | PR, main push, merge group, manual | `gofmt`, Go vet, module verification, package compilation | Full normal and race-enabled suites | Relocated packaging and offline lifecycle integration | N/A in this job | 20 minutes | Exact match |
| `Secret scan` | Same workflow events | N/A | N/A | N/A | Gitleaks with candidate config | 10 minutes | Exact match |

For the Go stack, compilation through the Go test and packaging commands supplies type and build evidence. All five density categories are present across the workflow, both jobs have timeouts, PR triggering is present, and both policy-relevant jobs are named in required checks. No deduction applies.

The supplied parity report records PASS for formatting, module verification, vet, normal tests, race-enabled tests, packaging integration, and the configured Gitleaks scan. These are local receipts, not GitHub check results. The live Actions runs query returned `total_count: 0`; current live-base density remains 0/10 because no workflow exists there.

Any future reusable-workflow, runner, cache, or release redesign belongs to `ci-release-wasp-drone`. No such architecture repair is required to clear this commit gate.

## 5. Docs presence (2/10)

| File | Candidate and live-base status | Evidence |
| --- | --- | --- |
| `README.md` | Present | Project description, installation, usage, branch model, support link, and license statement |
| Root `LICENSE` or `LICENSE.md` | Absent | Nested license texts exist, but the community profile reports no recognized root license |
| `CONTRIBUTING.md` | Absent | Only a brief branch model in `README.md` |
| `SECURITY.md` or `.github/SECURITY.md` | Absent | No responsible disclosure policy |
| `CODE_OF_CONDUCT.md` | Absent | Community profile reports none |
| `CHANGELOG.md` | Absent | Optional, no extra deduction |

The strict README-only tier is 2/10. The live community profile reported 37% health. This does not block the two repaired controls. README structural rewriting, if desired, belongs to `readme-writing-wasp-drone`.

## 6. Repository settings (7/10)

**Settings URL:** https://github.com/legioncodeinc/interstellar-zcode/settings

| Setting | Observed live status |
| --- | --- |
| Auto-delete head branches | Enabled |
| Allow merge commits | Enabled |
| Allow squash merging | Enabled |
| Allow rebase merging | Enabled |
| Allow auto-merge | Disabled |
| Suggest updating branches | Disabled |
| Issues | Enabled |
| Secret scanning | Enabled |
| Secret-scanning push protection | Enabled |
| Secret-scanning AI detection | Enabled |
| Secret-scanning non-provider patterns | Enabled |
| Dependabot alerts | Enabled, enablement endpoint returned success with no content |
| Dependabot security updates | Enabled and not paused |
| Dependabot version updates | `.github/dependabot.yml` absent |
| Dependency review setting | Unknown; no dependency-review workflow observed |

The 7/10 tier is supported by auto-delete, secret scanning, and push protection. The score does not infer dependency-review enablement. Auto-merge remains an owner choice even though required checks now exist. Secret-alert meaning and incident handling remain a `security-wasp-drone` concern; no alert payloads were queried.

## 7. Issue and PR templates (0/10)

| Item | Candidate status | Exact location checked |
| --- | --- | --- |
| Bug report template | Absent | `.github/ISSUE_TEMPLATE/` |
| Feature request template | Absent | `.github/ISSUE_TEMPLATE/` |
| Blank-issue configuration | Absent | `.github/ISSUE_TEMPLATE/config.yml` |
| PR template | Absent | `.github/pull_request_template.md` and `.github/PULL_REQUEST_TEMPLATE/` |

No template or placeholder was treated as substantive. This remains a nonblocking intake and review-hygiene gap for the requested commit gate.

## 8. .gitignore coverage (8/10)

**Detected stack:** Base JavaScript and Node hooks, plus candidate Go under `supervisor/go.mod`.

**Evidence:** `.gitignore:1-41`.

- Environment files, example exceptions, private keys, certificate stores, identity keys, credential files, and credential directories are covered.
- `node_modules/`, `dist/`, `build/`, `coverage/`, `.cache/`, `.next/`, `out/`, and `.output/` are covered.
- Supervisor runtime state under `.tars/` is covered, and packaging output under `dist/` matches the existing rule.
- `**.DS_Store` is covered.
- The tracked-artifact scan returned no environment files, dependency directories, build outputs, coverage outputs, Finder files, IDE directories, key files, or incremental-build artifacts.
- Representative `git check-ignore` probes confirmed the main rules. They also showed that `.idea/`, `.vscode/`, `serviceAccount-prod.json`, `.aws/credentials`, and `.gcp/key` are not currently ignored. No matching tracked exposure was found, and no AWS or GCP use was inferred from these synthetic probes.

The 8/10 score retains strong active-stack and credential coverage with minor IDE and provider-specific hardening gaps. The unignored probe results are not themselves findings of committed secrets.

## Automation permission and trust review

### Source and event-to-execution trace

**Observed source:** `.github/workflows/ci.yml:1-82` on base HEAD plus uncommitted candidate bytes, with the matching SHA-256 above. Product is GitHub Actions, reviewed 2026-12-24. No workflow or referenced script was executed by this audit.

| Event and filter | Workflow source and checkout behavior | Executable input controllers |
| --- | --- | --- |
| `pull_request`, no path filter | Event-supplied workflow and default checkout for the PR candidate; no explicit repository, ref, or SHA override | PR authors can change Go source, tests, module files, and candidate Gitleaks config subject to review; maintainers control trusted workflow changes |
| `push` to `main` | Pushed revision and default event checkout | Users able to land changes under the live ruleset |
| `merge_group` | Merge-group candidate and default event checkout | Maintainers and the merge queue supply the proposed combined candidate |
| `workflow_dispatch` | Selected ref and default event checkout | Users authorized by GitHub to dispatch the workflow |

Both jobs use the same full-length pinned checkout commit and `persist-credentials: false`. Go setup and Gitleaks are also pinned to full commit SHAs. No `pull_request_target`, reusable workflow, local action, explicit fetch of a fork ref, downloaded artifact, or manually selected privileged ref was observed. The Go job intentionally executes candidate tests and packaging code with only the declared read repository grant.

### Job authority and external boundaries

| Boundary | Observed evidence | Residual limit |
| --- | --- | --- |
| Token grants | Top-level `permissions: contents: read` at `.github/workflows/ci.yml:11-12`, inherited by both jobs; no job override | Organization default policy does not add grants when an explicit top-level map is present; unspecified scopes receive none under GitHub permission semantics |
| Credential persistence | Both checkout steps set `persist-credentials: false` | No subsequent step needs an authenticated git push |
| Secrets | No explicit secret reference or secret environment input | Secret availability settings were not queried; no claim is made beyond observed YAML |
| OIDC and environments | No `id-token: write`, cloud role, or `environment:` declaration | No provider or environment trust path exists in this candidate YAML |
| Cache | Go setup enables cache with `cache-dependency-path: supervisor/go.sum` | Actual cache keys, restore provenance, and save behavior remain NOT_RUN evidence |
| Artifacts | No artifact upload or download | No cross-run artifact trust boundary observed |
| Runners | `macos-latest` for Go, `ubuntu-latest` for secret scanning | Hosted image behavior and organization runner policy require a later run or owner evidence |
| Privileged event chaining | No `workflow_run` consumer | No artifact or cache consumer crossing into a privileged workflow was observed |

No automation privilege escalation finding is asserted from this observational pass. Candidate-controlled code execution is visible and bounded by the explicit read-only grant and nonpersistent checkout credentials. Confidence is high for literal YAML and live ruleset observations, and limited for unobserved organization and runtime policy.

### Candidate proof and required-check alignment

| Item | Result |
| --- | --- |
| Candidate ref | `legion/supervisor`, based on the recorded HEAD plus uncommitted files |
| Candidate commit SHA | None for the new files because no commit is authorized |
| Workflow revision proof | Current local SHA-256 matches the supplied parity report |
| Required names | Live ruleset contexts exactly equal both candidate job names |
| Expected source App | The observed ruleset response lists contexts without a source App constraint; no stronger equality is claimed |
| Conditional skip | None present in either job |
| PR and merge-group coverage | Both triggers present without path filters |
| Run ID, attempt, hosted workflow revision, conclusion | None; Actions API returned zero runs |
| Actual GitHub stages executed | NOT_RUN |
| Local supplied stages | Parent parity records all listed verification stages PASS; independent narrow Security CLEAR |

A local PASS cannot be converted into a required-check success. Conversely, the absence of hosted runs does not reintroduce the repaired file-and-ruleset blockers for a later local commit. It remains the principal post-publication proof gap.

## Prioritized remaining remediation plan

Ordered by impact divided by effort. None of these remaining items reopens the two prior blockers for the requested commit handoff. Every settings or content change requires separate human authorization.

| Rank | Remaining finding and exact location | Impact | Effort | Priority | Recommended owner |
| ---: | --- | ---: | ---: | ---: | --- |
| 1 | No disclosure policy: `SECURITY.md` or `.github/SECURITY.md` | 3 | 1 | 3.00 | Human owner |
| 2 | No recognized root license: root `LICENSE` or `LICENSE.md` | 3 | 1 | 3.00 | Human owner, without assuming license terms |
| 3 | No PR checklist: `.github/pull_request_template.md` | 3 | 1 | 3.00 | Human owner |
| 4 | Version updates not configured: `.github/dependabot.yml` | 3 | 1 | 3.00 | Human owner with CI Release input |
| 5 | All three merge methods enabled: Settings > General > Pull Requests | 3 | 1 | 3.00 | Human owner |
| 6 | Individual-only ownership: `.github/CODEOWNERS` | 2 | 1 | 2.00 | Human owner if a durable team exists |
| 7 | Minor provider and IDE ignore gaps: `.gitignore` | 2 | 1 | 2.00 | Human owner, based on actual tooling and secret-manager use |
| 8 | Strict up-to-date checks disabled: live ruleset Main | 2 | 1 | 2.00 | Human owner after considering update toil |
| 9 | No contribution guide: `CONTRIBUTING.md` | 2 | 1 | 2.00 | Human owner |
| 10 | No issue intake forms: `.github/ISSUE_TEMPLATE/` | 3 | 2 | 1.50 | Human owner |
| 11 | No commit-convention enforcement: `.github/workflows/` | 3 | 2 | 1.50 | `ci-release-wasp-drone` design, human authorization |
| 12 | No community standards: `CODE_OF_CONDUCT.md` | 2 | 2 | 1.00 | Human owner if public participation is expected |
| 13 | Required linear history and signatures absent: live ruleset Main | 2 | 2 | 1.00 | Human owner, optional policy decision |

The immediate dependency after an authorized commit and push is not more local hygiene scoring. It is an actual GitHub Actions run on the published candidate, followed by verification that both required contexts report successfully for that exact ref and that merge-group behavior is proven before queue reliance.

## Checks actually run

- Read `github-repo-health-stinger` version 3.2.0 guides 00 through 10, the audit template, automation worksheet, and synthetic automation cases.
- Read literal current `.github/workflows/ci.yml`, `.github/CODEOWNERS`, `.github/gitleaks-ci.toml`, `.gitignore`, `README.md`, the prior audit, and the supplied parity report.
- `git status --short --branch`, `git rev-parse HEAD`, `git rev-parse origin/main`, `git diff --stat`, `git diff --check`, `git log -100`, `git for-each-ref`, and `git ls-files` risk scans. `git diff --check` exited 0 with no output.
- Workflow SHA-256 matched the supplied parity hash exactly.
- Conventional Commit calculation over 33 available subjects returned 26 adherent commits and a 66.85-character average subject length.
- Read-only gh API queries covered authentication scope, full and active Main rulesets, legacy protection, repository settings, vulnerability-alert enablement, automated security fixes, languages, branches, open PRs, Actions runs, community profile, live-base `.github` presence, and CODEOWNER account validity.
- Fresh direct upstream GETs returned HTTP 200 for checkout commit `11d5960a326750d5838078e36cf38b85af677262`, setup-go commit `40f1582b2485089dde7abd97c1529aa768e1baff` containing `dde7`, and Gitleaks commit `ff98106e4c7b2bc287b24eaf42907196329070c7`.
- Representative `git check-ignore` probes covered environment examples, credential and provider patterns, dependency and build paths, OS and IDE files, and Supervisor runtime state. No ignored-risk pattern was found in tracked files.
- Confirmed the requested final report path did not exist before creation. No pre-existing file was modified.

## Limits

- No local build, Go test, race test, packaging test, Gitleaks execution, YAML parser, or other implementation check was rerun. Their PASS results are explicitly supplied parity evidence bound to the current workflow by its hash.
- No hosted GitHub Actions execution, check run, status API receipt, merge-group run, runner receipt, cache restore, artifact receipt, OIDC exchange, or environment approval exists. Hosted execution remains NOT_RUN.
- The live base repository and local candidate are deliberately scored separately where they differ. The candidate-aware score does not assert that live `main` already contains `.github/`.
- Organization Actions defaults, hosted runner configuration, dependency-review setting state, external provider policy, and environment settings were not queried or inferred. None is referenced by the candidate workflow except the Go cache, whose runtime provenance remains unproven.
- API observations are point-in-time evidence for the stated window. A later ruleset or settings change requires a fresh read.
- This verdict grants no commit, push, PR, merge, workflow dispatch, settings, remediation, or deployment authorization.
