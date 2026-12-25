<div align="center">

<img alt="INTERSTELLAR for ZCode: a llama in a blue flight jacket and a Guy Fawkes mask, a black hole behind it" src="plugins/interstellar-zcode/assets/hero.jpg" width="100%">

# Interstellar for ZCode

### Run a ten-person development crew in ZCode

**The ZCode plugin provides 10 roles, 22 skills and 11 commands.**

**Interstellar Supervisor is a separate, optional macOS-only app.**

[![License](https://img.shields.io/badge/license-AGPL--3.0--or--later-blue)](plugins/interstellar-zcode/LICENSE.md)

</div>

## Choose how to work

| What you want | What you need | How it works |
| --- | --- | --- |
| Ask one role for help or lead a task with TARS | [ZCode plugin](plugins/interstellar-zcode/README.md) and its prerequisites | Type a role command in the current task. A command alone does not enroll a Supervisor crew. |
| Run ten dedicated chats with live handoffs and recovery | Plugin and [Interstellar Supervisor](supervisor/README.md) on **macOS only** | Bind the project in the menu bar, start the crew and open any enrolled chat from the grid. |
| Maintain an existing hook-based mailbox workflow | Separately configured [crew-router](.zcode/crew-router/README.md) | The recipient gets context on its next matching hook. This relay cannot take over a failed Supervisor send. |

**Linux and Windows** have no Supervisor release. For plugin use, start with the plugin prerequisites and check which commands and hooks your ZCode installation supports. End-to-end operation on those platforms remains unverified.

## Install the plugin

1. In ZCode Desktop, choose **Plugin Marketplace → Add → Add Plugin Marketplace**. Enter `https://github.com/legioncodeinc/interstellar-zcode.git`.
2. Under **Personal**, select **Interstellar Coding for ZCode** (`interstellar-zcode`) and click **Install**.
3. Make sure ZCode can run `node` and that the [five companion plugins](plugins/interstellar-zcode/README.md#what-was-kept-and-why) are enabled. The marketplace installs the plugin only. Supervisor and crew-router have separate setup paths.
4. Open a trusted project. In a new task, try a read-only question.

```text
/case Is this change too large for one pull request?
```

For a team assignment, use `/interstellar` followed by the outcome. TARS coordinates the work using the capabilities available in that task. Ask which roles are actually reachable before relying on cross-session delivery.

## Start a supervised crew on macOS

You need a [configured Supervisor installation](supervisor/README.md#before-you-bind-a-workspace) and ZCode Desktop with the plugin's **Read and change sessions** permission. Once configured, everyday controls are available in the menu bar.

1. Open your local project in ZCode. Let at least one task finish and keep ZCode open.
2. Click the **orbit → Bind Workspace**. Choose your project and model. **Verify and Bind** sends one billable verification prompt.
3. Select the project in the folder dropdown. Choose **Start Crew**. Each fresh role uses one billable welcome turn. Review the missing roles before confirming. Existing enrolled roles stay in place.
4. Click **TARS** or another crew member to open the existing conversation without sending anything. Keep one chat open to follow activity in the sidebar.
5. Once all ten roles are enrolled, **Test Crew → Run Test** sends ten billable messages, one to each role, ending with TARS. Check the completion dialog and recent handoffs.

The plugin checks [Supervisor mode](plugins/interstellar-zcode/README.md#check-the-current-mode) for the current task. A disconnected role keeps its enrollment. If a role is unavailable or delivery is uncertain, use **gear → Workspace Status** and **Mailbox Status**. Check the target chat before considering another send. Never send the same work through a second channel. See the [menu bar guide](plugins/interstellar-zcode/README.md#interstellar-supervisor-on-macos) for status indicators and recovery.

To stop managing just one project, select its folder and use **gear → Remove from Management…**. Its ZCode chats and files stay in place. [Restore the saved workspace](plugins/interstellar-zcode/README.md#remove-or-restore-a-workspace-on-macos) from **Bind Workspace** without starting another crew.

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

In a supervised task the signed client submits a handoff through MCP. ZCode Desktop starts the recipient’s turn and updates the chat and sidebar. A delivery receipt confirms admission. Check for a completed reply separately. Urgent corrections cannot preempt a running model turn or tool call.

## What to call

Each command makes the session that role. Type the short form.

| Situation | Ask for | What happens |
| --- | --- | --- |
| Run the whole crew | [`/interstellar`](plugins/interstellar-zcode/commands/interstellar.md) | Coordinates work, checks existing roles and assigns tasks within the available tools and approvals. |
| A feature ask or a bug | [`/kipp`](plugins/interstellar-zcode/commands/kipp.md) | Feature intake, PRDs and IRDs, number reservation and library invariants. Writes no product code. |
| Is this plan worth it? | [`/case`](plugins/interstellar-zcode/commands/case.md) | One verdict line per question, sized to the stakes. Read-only. |
| Why is this broken? | [`/lady`](plugins/interstellar-zcode/commands/lady.md) | Code audits, root cause on stuck problems, incident forensics and pre-merge due diligence. Reports findings, never fixes. |
| An agent looks stuck | [`/moon`](plugins/interstellar-zcode/commands/moon.md) | Keeps the flight recorder, spots dormant, looping or stuck agents, and pauses them only after their work is preserved. |
| Record what happened | [`/owel`](plugins/interstellar-zcode/commands/owel.md) | The append-only ledger, plus knowledge docs and ADRs written from the crew's work. Writes no product code. |
| Build one chip | [`/coop`](plugins/interstellar-zcode/commands/coop.md) | One chip as one pull request on its own branch, with an attempt log and a MURPH gate before ready. |
| Gate a candidate | [`/murph`](plugins/interstellar-zcode/commands/murph.md) | Security, then Quality, on a candidate commit. Replies PASS or FAIL. |
| Ship what passed | [`/ranger`](plugins/interstellar-zcode/commands/ranger.md) | The release queue: MURPH PASS on the exact head, merge, deploy within recorded authority, BRAND's verdict. |
| Production broke | [`/brand`](plugins/interstellar-zcode/commands/brand.md) | Leads the incident to a verified close, keeps the incident record and verifies each deploy. |
| Set up or re-check | [`/doctor`](plugins/interstellar-zcode/commands/doctor.md) | Checks setup and records project answers. See the [diagnostic limits](plugins/interstellar-zcode/README.md#diagnostic-limits). |

A plugin-only role claim belongs to the current session. A Supervisor enrollment also binds the workspace, role, session and identity. If a supervised chat loses its connection, check its binding before starting another task.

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
| **Supervisor** | The macOS app that manages enrolled roles, delivery, recovery and workspace status. |
| **Relay** | The optional crew-router mailbox that delivers context on a later hook. |

A role's guide is the skill `crew-<role>` and its agent is `crew-<role>`. KIPP's, for example, are the skill `crew-kipp` and the agent `crew-kipp`.

## What ships

| Component | Version | Skills | Agents | Commands | What it does |
| --- | --- | ---: | ---: | ---: | --- |
| [interstellar-zcode](plugins/interstellar-zcode/README.md) | 0.2.1 | 22 | 10 | 11 | The crew for ZCode: the roles, the crew protocol, the commands, and hooks that name only the events this host has. |
| [crew-router](.zcode/crew-router/README.md) | 1.2.0 | | | | A bounded stdio MCP relay with route and keepalive tools. Node built-ins, no dependencies, with its own test suite. |
| [Supervisor](supervisor/README.md) | 0.1.0 | | | | macOS-only Go service and menu bar app for live crew chats and recovery. |

The [catalog](.claude-plugin/marketplace.json) lists the plugin. The [Supervisor contributor guide](supervisor/README.md#develop-locally) covers local builds. Building the binary alone leaves the Desktop integration unconfigured.

## What we verified

On an Apple silicon Mac, a [ten-role test](library/knowledge/private/supervisor/08-delivery-and-acceptance.md#macos-development-evidence) completed ten handoffs and ten replies. The open chat and sidebar updated without switching tasks or restarting ZCode. This was a local development build. Check the [package guide](supervisor/packaging/README.md) before distributing a build.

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
