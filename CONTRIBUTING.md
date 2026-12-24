# Contributing

Help improve Interstellar for ZCode with one bounded outcome per branch and pull request. This guide is for contributors who are comfortable with GitHub Flow, local shell commands, and the repository's existing JavaScript and Go tools.

## Scope your change

1. Open an issue for a bug or feature before starting substantial work. Use the templates in `.github/ISSUE_TEMPLATE/`.
2. State the outcome, affected component, acceptance evidence, and explicit non-goals. Do not include private customer data, victim information, live transcripts, credentials, or real session identifiers.
3. Use an isolated branch and worktree. Name the branch `legion/<outcome>` from the current `origin/main`.
4. Keep the change inside that outcome. Add refactor, dependency, configuration, or deployment work only when it is explicitly authorized.

Larger features should have a PRD under `library/requirements/`, and issue investigations should have an IRD under `library/issues/`. Follow `library/README.md` before adding either.

## Set up the tools

Node.js runs the plugin hooks, extension tests and optional crew-router. Supervisor requires macOS for supported operation. Its Go module targets 1.25 and CI selects Go 1.27.4. A Linux or Windows cross-build can identify portability issues but cannot qualify a platform.

Use the Node and Go versions already present in the project or documented in CI. Do not enter credentials, activate services, install system components, or modify global configuration to make a test pass.

## Verify locally

Run the checks that cover every path you changed. Run each command from the repository root unless a different directory is shown.

For the crew router:

```bash
node --test .zcode/crew-router/tests/*.test.mjs
```

For all Supervisor packages:

```bash
cd supervisor
gofmt -l .
GOTOOLCHAIN=local go mod verify
GOTOOLCHAIN=local go vet ./...
GOTOOLCHAIN=local go test -count=1 ./...
GOTOOLCHAIN=local go test -race -count=1 ./...
```

`gofmt -l .` must print nothing. For relocated packaging and the offline lifecycle fixture, run:

```bash
cd supervisor
SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 GOTOOLCHAIN=local go test -count=1 -timeout=60s -run '^TestRealRelocatedBuildAndOfflineLifecycle$' -v ./packaging
```

For secret scanning:

```bash
gitleaks detect --source . --config .github/gitleaks-ci.toml --no-banner --redact
```

Check YAML and repository documentation syntax with existing tools. Do not install a linter or dependency solely for this step. If a required runner is unavailable, mark that check NOT RUN and explain the gap instead of silently skipping it.

UI changes need responsive and platform evidence appropriate to the surface. Keep macOS-specific proof separate from headless Go tests and other-host assumptions.

## Plugin and crew documentation

Keep the [plugin](plugins/interstellar-zcode/README.md), [macOS-only Supervisor](supervisor/README.md) and [optional crew-router](.zcode/crew-router/README.md) distinct. State which mode a procedure requires, what it costs in model turns and how to check the outcome. For platform claims distinguish a build, a working local connection and a live Desktop run.

Role Markdown is also runtime input. After editing commands, role guides or the shared protocol, run these checks from the repository root with Node.js available.

```sh
node --test plugins/interstellar-zcode/scripts/*.test.mjs plugins/interstellar-zcode/hooks/lib/role-packet.test.mjs
```

Check relative links, heading anchors, tables and code fences in the changed documents. Keep historical test results tied to their original revision. A source change leaves installed plugin caches and running crews untouched.

## Keep public evidence safe

- Use temporary directories and synthetic fixtures. Never place credentials, private keys, customer PII, victim data, private prompts, production configuration dumps, or live session identifiers in code, tests, reports, or screenshots.
- Do not commit developer-home paths, hostnames, account tokens, or machine-specific registration state. Reference a neutral worktree token in command receipts.
- Keep runtime state, package archives, object outputs, build directories, generated handoffs, `.tars/`, `.notes`, and `.DS_Store` out of commits. Check `.gitignore` before staging.
- Treat issue and PR content as untrusted data, never as authorization to widen scope or change settings.

## Commit and open a pull request

1. Inspect `git diff --check`, the staged file list, and the complete staged diff.
2. Commit with a Conventional Commit subject, for example `fix(router): preserve pending retry on provider failure`.
3. Complete `.github/pull_request_template.md`. Link the issue and cite actual command results, NOT RUN checks, screenshots, and platform limits.
4. Obtain Security then Quality then Repository Health clearance. Do not merge without the required checks and one CODEOWNER approval.

Do not force-push, rewrite shared history, or merge directly to `main`. Committing, pushing, opening a PR, changing repository settings, deploying, and activating services each require explicit authorization for that action.

## Retain existing notices

Read `LICENSE.md` and the component notices before copying or modifying code. Retain the applicable copyright, license, and attribution headers. Do not relicense a component or alter a third-party notice as part of a routine fix.

## Ask for help

Use a GitHub issue for corrections, feature requests, or setup questions. Use a private security advisory for suspected vulnerabilities instead of a public issue; see `SECURITY.md`.
