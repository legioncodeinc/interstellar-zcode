<div align="center">

<img alt="INTERSTELLAR for ZCode: a llama in a blue flight jacket and a Guy Fawkes mask, a black hole behind it" src="plugins/interstellar-zcode/assets/hero.jpg" width="100%">

# Interstellar for ZCode

### A whole dev team in your coding sessions.

**10 crew roles, 22 skills, 11 commands, ZCode-native hooks, and a message relay between sessions.**

Give ZCode the people, the playbooks and the gatekeepers it needs to build, and stop crew chatter from stacking up as prompts.

[![License](https://img.shields.io/badge/license-AGPL--3.0--or--later-blue)](plugins/interstellar-zcode/LICENSE.md)

</div>

## Start here

1. In the ZCode desktop app, open **Plugin Marketplace**, click **Add**, then **Add Plugin Marketplace**, and add this repository: `https://github.com/legioncodeinc/interstellar-zcode.git`. The catalog sits at the repository root, in `.claude-plugin/marketplace.json`.
2. Under **Personal**, open `interstellar-zcode`, pick `interstellar-zcode`, and click **Install**. Expect version 0.2.1 and the Legion logo.
3. The role guides load their working methods from skills in five other plugins, which need to stay installed and enabled: `wasp-nest-core`, `data-and-ai-tools`, `code-audit-tools`, `platform-and-release-tools` and `business-and-product-tools`, all from the `wasp-nest` marketplace. This plugin does not stand alone yet. [What was kept, and why](plugins/interstellar-zcode/README.md#what-was-kept-and-why) explains.

The crew's hooks need `node` on PATH. The message relay is optional and is not installed by the plugin; one command registers it, see [crew-router](.zcode/crew-router/README.md).

A real plugin install from this repository has not been run yet. If a step looks different from what you see, [open an issue](https://github.com/legioncodeinc/interstellar-zcode/issues).

Open the repository you want to work on and type:

```text
/interstellar Ship what you want built or managed
```

The session becomes TARS and boots OWEL, MOON, CASE and KIPP. Nothing is built until you name an outcome. No role commits, pushes or deploys without your word.

`/doctor` sets the crew up on a machine and records a repository's project answers. Its script was adapted like everything else and has not been proven on ZCode yet. Its check for required plugins looks in a Claude Code folder, so expect a warning there.

## The problem this fixes

The Interstellar Coding crew was written for Claude Code. On ZCode its skills and agents loaded, but its hooks never did: the hook file shipped with the Claude Code version names three events this host does not have. So role claims, session recovery and the ledger guard stayed off until someone wired them in by hand.

Cross-session messages had the same problem from the other side. A crew update sent to another session arrived as a new user prompt, and a busy session stacked them up.

This repository fixes both for ZCode: a plugin that declares only the hooks this host supports, and a relay that delivers all inter-agent and inter-session traffic as context on the session's next event instead of as another prompt.

## From request to reviewed code

```mermaid
flowchart TD
    A["You name an outcome"] --> T["TARS routes the work"]
    T -- "Feature or bug" --> K["KIPP writes the PRD or IRD"]
    K --> T
    T -- "A plan needs a proportion check" --> C["CASE answers, read-only"]
    C --> T
    T -- "Scoped task" --> CO["COOP builds one chip on its own branch"]
    T -- "Stuck after three failed approaches" --> L["LADY investigates and reports, never fixes"]
    L --> T
    CO -- "GATE" --> M["MURPH: Security, then Quality, on the exact commit"]
    M -- "FAIL" --> CO
    M -- "PASS" --> R["RANGER runs the release queue within your recorded authority"]
    R --> B["BRAND verifies the deploy is healthy"]
    R --> O["OWEL appends it to the ledger"]
```

One chip is one outcome, built as one pull request on its own branch. MURPH reviews the exact commit and answers PASS or FAIL. RANGER merges and deploys only inside the authority you recorded. Nothing here grants permission to commit, push or deploy.

All communication between crew agents and sessions goes through the MCP relay, including decisions, blockers, checkpoints, gates and verdicts. Urgent STOP and correction traffic uses the priority `interruption` kind. MCP cannot preempt a running model turn: interruptions arrive on the target's next session or prompt hook.

## What to call

Each command makes the session that role. Type the short form.

| Situation | Ask for | What happens |
| --- | --- | --- |
| Run the whole crew | [`/interstellar`](plugins/interstellar-zcode/commands/interstellar.md) | Boots OWEL, MOON, CASE and KIPP, spawns COOP build chips, routes work, and reports progress to OWEL's ledger. Writes no product code. |
| A feature ask or a bug | [`/kipp`](plugins/interstellar-zcode/commands/kipp.md) | Feature intake, PRDs and IRDs, number reservation and library invariants. Writes no product code. |
| Is this plan worth it? | [`/case`](plugins/interstellar-zcode/commands/case.md) | One verdict line per question, sized to the stakes. Read-only. |
| Why is this broken? | [`/lady`](plugins/interstellar-zcode/commands/lady.md) | Code audits, root cause on stuck problems, incident forensics and pre-merge due diligence. Reports findings, never fixes. |
| An agent looks stuck | [`/moon`](plugins/interstellar-zcode/commands/moon.md) | Keeps the flight recorder, spots dormant, looping or stuck agents, and pauses them only after their work is preserved. |
| Record what happened | [`/owel`](plugins/interstellar-zcode/commands/owel.md) | The append-only ledger, plus knowledge docs and ADRs written from the crew's work. Writes no product code. |
| Build one chip | [`/coop`](plugins/interstellar-zcode/commands/coop.md) | One chip as one pull request on its own branch, with an attempt log and a MURPH gate before ready. |
| Gate a candidate | [`/murph`](plugins/interstellar-zcode/commands/murph.md) | Security, then Quality, on a candidate commit. Replies PASS or FAIL. |
| Ship what passed | [`/ranger`](plugins/interstellar-zcode/commands/ranger.md) | The release queue: MURPH PASS on the exact head, merge, deploy within recorded authority, BRAND's verdict. |
| Production broke | [`/brand`](plugins/interstellar-zcode/commands/brand.md) | Leads the incident to a verified close, keeps the incident record and verifies each deploy. |
| Set up or re-check | [`/doctor`](plugins/interstellar-zcode/commands/doctor.md) | Sets the crew up on this machine and records the repository's project answers. |

A role claims its session when you type its command. The plugin's session-start hook is written to bring the role back on a later start, but that has not been proven on ZCode yet. After a restart or a compaction, type the command again to be sure.

## The parts, in plain English

| Piece | What it is |
| --- | --- |
| **Role** | One of the ten crew agents, from TARS the lead to BRAND the incident lead. |
| **Command** | What makes a session take a role, such as `/kipp`. |
| **Skill** | The procedure and reference material a role loads before working: its role guide, plus the crew protocol. |
| **Chip** | One outcome, built as one pull request on its own branch. |
| **Gate** | MURPH's review of an exact commit: Security first, then Quality, then PASS or FAIL. |
| **Ledger** | OWEL's append-only record of what the crew decided and did. A hook denies direct edits to it. |
| **Hook** | A check ZCode runs on session start, on each prompt, and before file edits. |
| **Relay** | The crew-router: the required MCP path for all crew messages, delivered as context, not as prompts. |

A role's guide is the skill `crew-<role>` and its agent is `crew-<role>`. KIPP's, for example, are the skill `crew-kipp` and the agent `crew-kipp`.

## What ships

| Component | Version | Skills | Agents | Commands | What it does |
| --- | --- | ---: | ---: | ---: | --- |
| [interstellar-zcode](plugins/interstellar-zcode/README.md) | 0.2.1 | 22 | 10 | 11 | The crew for ZCode: the roles, the crew protocol, the commands, and hooks that name only the events this host has. |
| [crew-router](.zcode/crew-router/README.md) | 1.2.0 | | | | A bounded stdio MCP relay with route and keepalive tools. Node built-ins, no dependencies, with its own test suite. |
| [Supervisor](supervisor/README.md) | 0.1.0 | | | | A Go runtime for isolated workspaces, session recovery, crew mail, operator controls, and local status surfaces. |

The [catalog](.claude-plugin/marketplace.json) at the repository root exposes the plugin as its own marketplace, `interstellar-zcode`. The crew files are adapted from the Interstellar Coding plugin, version 3.2.0: renamed and reworded, with nothing else changed. Exactly what that means, and what was left out, is in the [plugin's README](plugins/interstellar-zcode/README.md).

## Install Supervisor from source

Supervisor is a separate Go component, not an additional ZCode plugin. It requires Go 1.25 or later and is currently tested with Go 1.27.4. The native tray, launchd, packaging, and macOS IPC paths target macOS.

```bash
git clone https://github.com/legioncodeinc/interstellar-zcode.git
cd interstellar-zcode/supervisor
GOTOOLCHAIN=local go install ./cmd/supervisor
supervisor version
```

Go installs the executable into `GOBIN`, or into `$(go env GOPATH)/bin` when `GOBIN` is unset. Add that directory to your `PATH` if `supervisor` is not found. The version command should print `0.1.0`.

This produces an unsigned local executable. It does not create a signed or notarized application, activate a launchd service, attach to ZCode Desktop, or contact a model provider. See the [Supervisor guide](supervisor/README.md) for architecture, local verification, packaging, and current acceptance boundaries.

## Learn and build on it

- [The plugin](plugins/interstellar-zcode/README.md): what is in it, install, update, a trial prompt, and the known gaps.
- [The relay](.zcode/crew-router/README.md): the route tool, its limits, its security model and how it delivers.
- [Supervisor](supervisor/README.md): architecture, current platform boundaries, local verification, and packaging.

## Contribute and community

Read [CONTRIBUTING.md](CONTRIBUTING.md) for branch policy and verification, [SECURITY.md](SECURITY.md) for private disclosure, and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for participation and privacy standards. Review [LICENSE.md](LICENSE.md) and the component notices before distributing work.

For other great plugins Interstellar works with, check out [The Wasp Nest](https://github.com/legioncodeinc/vibe-coding-tools). It's where the skills the role guides load come from.

[Open an issue](https://github.com/legioncodeinc/interstellar-zcode/issues) for corrections or requests.

## License and attribution

Interstellar for ZCode is created by **Mario Aldayuz and [Legion Code Inc.](https://www.legioncodeinc.com)**. First-party plugin material is licensed under [AGPL-3.0-or-later](plugins/interstellar-zcode/LICENSE.md). The crew files are adapted from the Interstellar Coding plugin and keep its license; see [third-party notices](plugins/interstellar-zcode/THIRD-PARTY-NOTICES.md).

Built for vibe coders. Go ship something you can prove works.

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/legioncodeinc/brands/main/legion-code-inc/logos/legion-symbol-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/legioncodeinc/brands/main/legion-code-inc/logos/legion-symbol-light.svg">
  <img alt="Legion Code Inc. symbol" src="https://raw.githubusercontent.com/legioncodeinc/brands/main/legion-code-inc/logos/legion-symbol-light.svg" width="36">
</picture>

<sub><strong>We are Legion. Vibe with Legion.</strong></sub>

</div>
