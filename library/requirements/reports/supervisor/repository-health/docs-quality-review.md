# Supervisor documentation quality review

**Review date:** 2026-12-24
**Review entry point:** Standalone, documentation-only candidate review
**Reviewer:** technical-writing-craft-wasp-drone
**Response Repository Health verdict:** **NOT_CLEAR**
**Exact finding count:** 1 Blocker, 0 Suggestions, 0 Nits

## Review boundary

Reviewed only the ten requested documentation files. The root `README.md` review covers the added Supervisor link and Contribute and community section, plus link and formatting regression checks. It does not propose an unrelated root README rewrite.

This sanitized report uses repository-relative paths only. It contains no credentials, private prompts, customer data, live session identifiers, hostnames, or developer-home paths. No reviewed source file was modified. No external system was contacted.

## Scorecard

| Criterion | Rating | Evidence |
| --- | --- | --- |
| Diataxis mode | Pass | Each file has a usable primary mode. Architecture, policy, and reference sections support rather than obscure the reader's task. |
| Inverted pyramid | Pass | Openings lead with the required action, scope, or subject. The new community section immediately identifies the relevant contributor documents. |
| Code discipline | Pass | Procedural shell examples are language-tagged, introduced, scoped to a working directory, and consistent with the module and CI commands. |
| Voice and tone | Pass | Procedures use direct imperatives and second-person framing where useful. The writing remains specific to this project and matches its restrained voice. |
| Reader lens | Pass | Contributor guides state audience, tools, versions, platform boundaries, and working directories. Policy and reference files state their scope. |
| Structural completeness | Pass | Contributor, disclosure, conduct, licensing, PR, bug, feature, and contact-link structures are present and substantive. |
| Truthfulness and live-proof boundaries | Fail | One sentence claims current CI verification although the supplied repository-health evidence records hosted Actions as NOT RUN. |

## Primary Diataxis mode by file

| File | Primary mode | Result | Note |
| --- | --- | --- | --- |
| `LICENSE.md` | Reference | Pass | Repository-specific licensing boundaries precede the preserved component terms. |
| `CONTRIBUTING.md` | How-to | **Fail** | Onboarding structure is complete, but the CI claim must be corrected. |
| `SECURITY.md` | How-to | Pass | Private reporting comes first, followed by scope, safe research, and disclosure handling. |
| `CODE_OF_CONDUCT.md` | Reference | Pass | Expected behavior, unacceptable behavior, privacy, reporting, and enforcement are distinct and scannable. |
| `README.md` | How-to | Pass | The added Supervisor and community links are specific, direct, and consistent with the existing voice. |
| `supervisor/README.md` | How-to | Pass | Audience and platform limits are explicit. Architecture and security boundaries support local development. |
| `.github/pull_request_template.md` | How-to scaffold | Pass | Outcome, scope, evidence, release hygiene, authorization, and review focus are substantive. |
| `.github/ISSUE_TEMPLATE/bug_report.yml` | How-to scaffold | Pass | Eight substantive fields capture behavior, revision, component, reproduction, environment, evidence, and research boundaries. |
| `.github/ISSUE_TEMPLATE/feature_request.yml` | How-to scaffold | Pass | Eight substantive fields capture problem, outcome, component, alternatives, acceptance evidence, non-goals, and scope. |
| `.github/ISSUE_TEMPLATE/config.yml` | Reference | Pass | Blank issues are disabled and three specific contact routes are configured. |

## Blocker

### B1: Unsupported current-CI-verification claim

**Location:** `CONTRIBUTING.md:16`, Set up the tools.

**Current text:**

> The base repository uses Node.js for the crew router and its tests. Supervisor is a Go module targeting `go 1.25` and currently verifies with Go `1.27.4` in CI. macOS is required for the current tray, native package, and launchd paths. Other desktop platforms are not presented as supported yet.

**Finding:** `Currently verifies with Go 1.27.4 in CI` asserts hosted verification. The supplied final repository-health report records `Actual GitHub stages executed: NOT_RUN` and no hosted Actions runs. The candidate workflow selects Go `1.27.4`, and local verification evidence exists, but neither proves a hosted run. This contradicts the repository's explicit proof boundary and can mislead contributors about candidate readiness.

**Exact proposed replacement:**

> The base repository uses Node.js for the crew router and its tests. Supervisor is a Go module targeting `go 1.25`. Local verification uses Go `1.27.4`, and the candidate CI workflow selects that version; hosted GitHub Actions execution remains NOT RUN. macOS is required for the current tray, native package, and launchd paths. Other desktop platforms are not presented as supported yet.

## Suggestions

None.

## Nits

None.

## Checks and observed results

| Check | Result | Observed evidence |
| --- | --- | --- |
| Relative Markdown and HTML links | Pass | 27 local targets resolved with 0 missing files or fragment anchors. External URLs were not contacted. |
| Inline repository paths | Pass | 33 path references resolved, including the two referenced Supervisor acceptance-contract documents and packaging references. |
| Packaging CLI path | Pass | `supervisor/packaging/cmd/supervisor-package/` exists and matches the corrected architecture entry and Makefile package-tool path. |
| YAML parsing and structure | Pass | Ruby YAML parsed all three issue-template files. Bug and feature forms each contain 8 fields, unique IDs, and the same 6 distinct component choices. `config.yml` contains 3 substantive contact links. |
| Component parity | Pass | Both forms separately offer `Supervisor runtime or operator` and `Packaging or signing boundaries`; no combined option remains. |
| Template substance | Pass | PR, bug, and feature templates require concrete outcome, evidence, scope, privacy, and authorization information rather than placeholder-only content. |
| Command parity | Pass | The five shared Go commands match after removing the contributing guide's directory-change line. The relocated package integration command also matches exactly. Go and package flags match the CI candidate. |
| Example introductions and fences | Pass | Procedural shell examples have introductory language and `bash` tags. Output and diagram blocks in the existing root README are outside the new-section prose scope. |
| Em dashes and en dashes | Pass | Literal scans found 0 occurrences across all ten requested files. |
| Unresolved editorial markers | Pass | Scans found 0 TODO, TBD, FIXME, or equivalent unfinished editorial markers. YAML `placeholder` attributes and PR author-fill instructions are intentional form content. |
| Whitespace | Pass | No trailing-whitespace finding was produced; `git diff --check` exited 0 with no output. |
| License integrity | Pass | Terms embedded after the new root header are byte-identical to `plugins/interstellar-zcode/LICENSE.md`. |
| Component notices | Pass | Referenced notices exist, including `supervisor/packaging/THIRD_PARTY_NOTICES.txt`. No component notice was edited by this review. |
| Live-proof limitations | Fail | B1 is the only unsupported proof claim found. Existing unproven install, ZCode Desktop, provider, signing, notarization, service-activation, and installed-update boundaries remain stated. |
| Exposure regression | Pass by supplied evidence | The supplied Security result reports no exposure after the packaging CLI path correction. This writing review did not rerun Security or independently reclassify exposure. |

## Verification limits

- Shell examples were checked for introduction, syntax, path existence, working-directory context, current Go declarations, and CI parity. The implementation commands themselves were **NOT RUN** by this documentation-only review.
- Hosted GitHub Actions execution remains **NOT RUN**. Local receipts are not presented as hosted check success.
- No external URL, repository setting, deployment, or live service behavior was tested.
- This is writing-quality input to Repository Health, not a replacement Security, implementation-quality, or hosted-CI verdict.

## Gate conclusion

**Repository Health: NOT_CLEAR.** Correct B1 and rerun a byte-scoped documentation check. No other exact findings were produced.

**One-line summary:** Documentation set: Diataxis Pass, 1 Blocker, 0 Suggestions, 0 Nits; replace the unsupported CI-verification sentence with the explicit local-versus-hosted proof boundary.
