# Security disclosure

Report suspected vulnerabilities privately so maintainers can reproduce and address them without exposing users, credentials, or other systems. This policy covers first-party code and automation maintained in this repository.

## Private reporting

Use [this repository’s private Security Advisory form](https://github.com/legioncodeinc/interstellar-zcode/security/advisories/new). If you cannot access the form, contact the repository owner through an existing trusted channel rather than posting the issue publicly.

Do not open a public issue, pull request, social-media post, or support ticket containing the vulnerability details, exploitation data, secret material, private prompt text, customer PII, victim information, or live session identifiers.

Include:

- Affected component and full commit SHA.
- Operating system, architecture, and relevant runtime version.
- The smallest synthetic reproduction or failing test you can provide.
- Expected secure behavior and actual unsafe behavior.
- Impact, required attacker position, and affected trust boundary.
- Suggested remediation, if known.
- Any constraints on a coordinated disclosure date.

Redact proof before sharing it. Never include an actual token, private key, cookie, connection string, credential-encrypted payload, or authentication header. If a credential was exposed, state its type and where it appeared, rotate it through the authorized owner, and do not send its value.

## Scope

The maintained trust boundaries include:

- Workspace, roster, principal, delegation, incident, and revocation isolation.
- The macOS Supervisor’s private Desktop extension connection, session permission checks and navigation to the exact enrolled task. Identify whether the report concerns an enrolled task, an ordinary plugin task or the separately configured crew-router.
- MCP request schemas, message delivery, native framing, and callback refusals.
- Operator authentication, file permissions, symlinks, traversal, exports, and migration destinations.
- Native process approval, package identity, signing verification boundaries, and update policy.
- Workflow tokens, action pins, checkout credentials, release artifacts, and secret handling.

A report should identify a concrete confidentiality, integrity, authorization, or delivery impact in maintained code. Local vulnerabilities must include a practical path to impact, not just a generic scanner match or version observation.

The following are outside this policy's scope unless they demonstrate a maintained-code security defect:

- Hosting-provider outages or another organization's systems.
- Physical device compromise, malicious browser extensions, or an already fully privileged OS account.
- Social engineering, phishing, denial of service, mass scanning, or automated exploitation attempts.
- Feature requests, product disagreements, or defects without security impact.

## Safe research

Use synthetic identities, temporary directories, and disposable worktrees. Limit tests to code and fixtures you control. Do not access another person's account, credentials, prompts, customer data, victim data, production configuration, or live service. Do not perform destructive actions, denial of service, persistence, privatized testing, or external delivery of payloads.

Proof must preserve the victim's data and machine. When a bug requires live host or signing proof, stop at the authorization boundary and describe the remaining evidence needed instead of proceeding.

## Triage and disclosure

Maintainers will acknowledge the report when triage begins and identify any evidence still needed. There is no fixed resolution SLA. Severity, reproduction confidence, affected users, and required provider changes determine remediation priority.

Coordinated disclosure is the default. Do not publish exploit details while a fix and reasonable adoption window are pending. If a fix is not possible, maintainers should document the constraint and a safe mitigation before public discussion.

Routine version upgrades, public dependency advisories without a demonstrated repository impact, and product-support questions belong in normal issues rather than private security intake.
