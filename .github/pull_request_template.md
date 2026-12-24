## Outcome

<!-- State the single user-visible outcome and link the issue or plan. -->

Issue:
PRD / IRD / plan:

## Change type

<!-- Mark the applicable categories and leave the rest unchecked. -->

- [ ] `fix`: defect correction
- [ ] `feat`: bounded new outcome
- [ ] `refactor`: behavior-preserving restructuring
- [ ] `docs`: documentation or templates
- [ ] `test`: verification or fixtures
- [ ] `chore`: maintenance without production behavior changes

## Changes

<!-- List implementation, behavior, schema, and documentation changes. Keep this scoped to the outcome. -->

## Not done and out of scope

<!-- List excluded work, regressions not observed, and remaining NOT RUN acceptance checks. Write None when applicable. -->

## Evidence

<!-- Provide exact command results, report paths, screenshots with labels/color contrast/responsive evidence for UI, and platform/version information. Do not paste secrets or private data. -->

- [ ] Relevant tests were run and actual results are included.
- [ ] UI evidence covers the affected light and dark states and responsive ranges when applicable.
- [ ] Limitations, skipped checks, negative proof, and unrelated failures are stated explicitly.
- [ ] Security review ran before Quality review, and Repository Health ran last.

Example command block:

```bash
cd supervisor
GOTOOLCHAIN=local go test -count=1 ./...
GOTOOLCHAIN=local go test -race -count=1 ./...
```

Actual output:

```text
<!-- Package outcomes and any limitations. -->
```

## Release hygiene

- [ ] The diff contains no credentials, private prompts, customer PII, victim information, live session IDs, developer-home paths, or production configuration.
- [ ] `.gitignore` covers runtime state, package outputs, generated working notes, and OS/editor artifacts.
- [ ] Existing copyright, license, license notices, and attribution are preserved.
- [ ] Commits use Conventional Commits and do not rewrite shared history.
- [ ] The required GitHub checks have run on this ref and one CODEOWNER approval is expected.

## External actions and authorization

<!-- Name every push, ruleset change, deployment, service activation, credential use, provider action, or other external effect and its specific approval. Write None when there are no such actions. -->

## Review focus

<!-- Tell reviewers which files, behaviors, regressions, and evidence deserve the closest inspection. -->
