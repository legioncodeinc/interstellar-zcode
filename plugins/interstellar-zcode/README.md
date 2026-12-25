<img src="assets/icon.png" alt="Legion Code Inc." width="64" height="64">

# interstellar-zcode

Version 0.2.1 provides commands, role guides, agents and hooks for ZCode. You can use commands in an ordinary task. For a roster of dedicated conversations, live handoffs and automatic recovery, install and configure the separate **macOS-only [Supervisor](../../supervisor/README.md)**.

## How a task gets its role

- **Plugin only.** A role command such as `/kipp` records a claim for the current session. The start hook can restore that role. A typed command does not provision a Supervisor identity.
- **Enrolled on macOS.** The hook checks the actual ZCode project and session against the enabled binding, owned claim and matching member generation. It loads the assigned role and gives that task its signed client instructions. Check the current roster before sending.
- **Enrolled but unavailable.** Local membership can outlast the running service. If the client cannot verify the role or reach Desktop, stop and check the connection. Never create a second crew or use another route to retry an uncertain send.

The plugin does not automatically choose a transport by operating system. The optional [crew-router](../../.zcode/crew-router/README.md) has a separate registration and delivers context only on a recipient hook. Linux and Windows have no supported Supervisor integration. Plugin-only parity on those systems remains unverified.

## Check the current mode

Use the `supervisor-mode` line in the doctor report. The primary hook checks the current task on session start and prompt submission. Only enrolled candidates trigger a signed roster read, with a two-second timeout. The three supplemental reference hooks do not make additional connection checks. Detection never opens a chat, creates a task, wakes a model or sends a message.

| Mode | What to do |
| --- | --- |
| `plugin-only` | Use role commands within the tools available. If the folder already has a crew, open its existing role from the menu bar. |
| `supervised` | The current claim and live Desktop channel match. Reuse the existing role. A recipient can still be busy. |
| `disconnected` | Preserve enrollment. Check **Workspace Status**, ZCode’s extension permission and **Check Connections**. Do not switch routes. The next prompt checks again. |

For a read-only diagnostic, the plugin’s `scripts/supervisor-client.mjs mode` accepts no selectors. Run it with Node from the task’s project root in the original ZCode environment. It reports the mode, a short reason and the verified role when available. Outside a task, `no-session` describes the missing task context and says nothing about other sessions.

Update the app and plugin together. `supervisor-update-required` means the signed roster lacks the Desktop connection field required by this plugin. A local marker remembers a previously verified session if its enrollment files disappear. That marker can block an unsafe fallback but cannot authorize a role.

## What is in here

| Path | Responsibility |
| --- | --- |
| `.zcode-plugin/plugin.json` | Plugin resources, Desktop extension and requested `sessions.write` access |
| `commands/`, `agents/`, `skills/` | 11 commands, 10 agent profiles and 22 skills adapted from Interstellar Coding 3.2.0 |
| `hooks/hooks.json`, `hooks/crew-hook.mjs` | Session and prompt context, claim handling and the ledger edit guard |
| `hooks/lib/role-packet.mjs` | Reads the installed command, agent, skill, guides, shared agreement and role-specific reference files |
| `scripts/supervisor-mode.mjs` | Classifies local enrollment and validates the signed roster without picking an alternate transport |
| `scripts/supervisor-client.mjs` | Checks an enrolled task's identity and requests signed roster and delivery operations |
| `scripts/desktop-extension.mjs` | Connects to the local Supervisor and uses ZCode Desktop’s session API for creation, opening, delivery and updates |
| `scripts/doctor.mjs` | Setup checks used by `/doctor` |
| `assets/` | Plugin artwork and repository banner |
| [License](LICENSE.md) and [third-party notices](THIRD-PARTY-NOTICES.md) | License and attribution |

## Left out on purpose

- `hooks/crew-compliance.mjs` and `hooks/lib/compliance-util.mjs`: the optional external analysis payload sender. Nothing in the kept files loads it.
- `hooks/first-run.mjs`: the first-run doctor reminder. It was never part of the wiring proven here.
- `codex-agents/`, `cursor-agents/`, and the Claude, Cursor and agent-plugins manifests: other harnesses. ZCode reads `.zcode-plugin/plugin.json` first and ignores the rest.
- The upstream `README.md`. This file replaces it.

## What was kept, and why

The crew uses working methods from five companion plugins in the [Wasp Nest marketplace](https://github.com/legioncodeinc/vibe-coding-tools). Keep `wasp-nest-core`, `data-and-ai-tools`, `code-audit-tools`, `platform-and-release-tools` and `business-and-product-tools` installed and enabled. The installed reference loader resolves its external files from user-scoped Wasp Nest packages. A missing section blocks work that depends on it.

## Hooks declared

| Event | Behavior |
| --- | --- |
| `SessionStart` | Restores a local role claim or supplies the enrolled role’s installed references. |
| `UserPromptSubmit` | Recognizes a role command in a regular task. In an enrolled task, the verified assignment takes precedence. |
| `PreToolUse` | Blocks Edit, Write, MultiEdit and NotebookEdit operations targeting the protected ledger. Use the ledger append procedure. |

The first two events each register four sections. **Role** includes the slash command, agent, skill and startup guide. **Guides** includes the role reference and two working guides. **Contract** contains the shared crew protocol. **Loadout** supplies role-specific procedures or templates. Reading a command does not execute it. Unchanged sections can be cached between prompts.

In a regular task the hook recognizes raw `/kipp`, qualified `/interstellar-zcode:kipp` and ZCode’s expanded first line `Run custom command /kipp.`. Mentioning the command later in prose does not claim the role. Local claims default to `~/.interstellar/interstellar-zcode/sessions/`. The plugin supports `INTERSTELLAR_HOME` and `INTERSTELLAR_CREW_DIR` overrides for those files. Supervisor enrollment uses separate records.

The manifest does not register `PreCompact`, `UserPromptExpansion` or `SubagentStart`. In a plugin-only session, repeat the role command if context is missing after compaction. In an enrolled session, check the existing role first.

## Install

1. In ZCode, open **Plugin Marketplace**, click **Add**, then **Add Plugin Marketplace**, and add this repository: `https://github.com/legioncodeinc/interstellar-zcode.git`. Its catalog sits at the repository root, in `.claude-plugin/marketplace.json`, which names the marketplace `interstellar-zcode`.
2. Under **Personal**, open `interstellar-zcode`, pick `interstellar-zcode`, and click **Install**. The details should show version 0.2.1, the name "Interstellar Coding for ZCode" and the Legion logo.
3. Keep the five plugins listed under "What was kept, and why" installed and enabled. `/doctor` checks for three of them: `wasp-nest-core`, `data-and-ai-tools` and `code-audit-tools`.

Older hand-wired hooks can run twice alongside the plugin. Check for duplicate registrations before changing anything. Keep unrelated hooks and settings intact.

## Try it in a new task

Ask `/case Is this plan over-engineered for a one-person repo?` for a read-only assessment. Use `/interstellar` to assign an outcome to TARS. Ask which tasks are reachable before delegating work. A list of installed roles alone says nothing about active sessions.

For a published plugin update, refresh the marketplace source and use **Update**. A source merge alone does not update an installed cache. An existing task can retain an older hook registration.

## Interstellar Supervisor on macOS

The Desktop extension requests **Read and change sessions** (`sessions.write`). In ZCode, open the command center and choose **Reload extensions** after updating the plugin. If Interstellar shows **Needs permission**, use **Grant**. Leave your current tasks open. Session access is managed by ZCode. The supervisor never writes ZCode’s grant records.

First check the [macOS prerequisites](../../supervisor/README.md#before-you-bind-a-workspace).

1. Open a trusted local folder in ZCode and let a first task finish. Keep ZCode open.
2. Click the orbit in the macOS menu bar, then **Bind Workspace**. Choose the project, select a model and click **Verify and Bind** to authorize one billable verification turn.
3. Select that project from the folder dropdown and click **Start Crew**. Review the missing roles before confirming. Each fresh role gets a dedicated task, an identity and one billable welcome turn. Resumed enrollments reuse their welcome turn. TARS delegates each child separately.
4. Click a crew member to open its existing conversation. The Supervisor checks the selected workspace, role and current claim. Opening a chat never submits a message. A gray dot means the role is unclaimed or its state is unknown.
5. With all ten enrolled, **Test Crew** sends ten billable verification messages after confirmation. Each step checks the signed delivery, recipient mailbox and expected reply before moving on. The final reply returns to TARS. Recent handoffs show confirmed deliveries.

**Pause Recovery** suspends automatic recovery across workspaces. Click **Resume Recovery** to re-enable it. Use the gear for supervisor and workspace details, mailbox status, connection checks, crew actions and quit. **Logs** opens the local log folder. The orbit moves while the supervisor is working, pulses during recovery, and shows pause or error symbols when applicable. Reduce Motion keeps it still.

The role hook supplies the signed message client only to an enrolled task. **Check Connections** runs without a model prompt. A global MCP connection alone grants no crew authority.

For new tasks and messages the supervisor calls the Desktop extension over a private local socket. The extension checks the registered workspace, calls ZCode’s session API, and checks the returned operation. Task creation and handoffs stop if the extension is missing, access was revoked or the selected task is busy. Check the existing task and the mailbox before trying again if delivery is uncertain. The supervisor does not send a second copy through a standalone app server.

## Remove or restore a workspace on macOS

Select the folder in the orbit menu. Open **gear → Remove from Management…** and check the full folder path, role count and mailbox totals before confirming. Cancel leaves everything in place. An active delivery, pending mail or unresolved failure blocks removal. Check **Mailbox Status** before trying again.

Supervisor removes only that folder from its managed list, stops recovery for it and invalidates its active crew connections. Its chats, files, model, registration records and message history stay on disk. Supervisor archives a copy of the receipts. The plugin reports `plugin-only` with reason `workspace-unmanaged`. A dropped connection or missing registration still reports `disconnected`.

To bring it back, keep the original folder and chats available in ZCode. Choose **Bind Workspace**, select **Rebind ·** followed by the original path, click **Continue**, then **Rebind Workspace**. Supervisor verifies the project and idle conversations and requires fresh signed connections. Rebinding the saved workspace creates no tasks and sends no prompts. If the project or a role cannot be verified, check the original conversation and workspace before retrying. Never select a new project as a substitute.

## Read the popover

| Indicator | Meaning |
| --- | --- |
| Connected | The local Desktop extension channel is connected. Check each role separately. |
| Crew count | Enrolled roles out of ten in the selected workspace. |
| Ready / Recovering / Pending | Ready roles, roles recovering and queued messages, including priority mail. |
| Green / orange / red / gray | Ready, starting or recovering, error or offline, and unclaimed or unknown. Hover for the role state. |
| Recent handoffs | The two most recently confirmed deliveries and their ages. Check the chat for a completed answer. |
| Orbit | Stationary when healthy, moving while working, pulsing during recovery, pause symbol when paused, exclamation mark on error. |

Use the gear to inspect **Workspace Status** and **Mailbox Status**. If the role is missing, check the folder selector first. If the connection is offline, check that ZCode is open and the extension has permission. Use **Check Connections** for a prompt-free check. Normal delivery needs no chat restart, focus change or manual paste.

## Diagnostic limits

- `/doctor` checks three dependencies using a Claude-style registry. Confirm the five installed packages in ZCode before acting on a warning. Command-text expansion of `${CLAUDE_PLUGIN_ROOT}` for this utility remains unverified.
- Granting `sessions.write` does not select Autonomous or Full Access for your crew. The extension requests no `sessions.fullAccess` grant.
- The macOS acceptance run used an installed development build. It verified the four instruction sections for each role, ten completed turns and live chat and sidebar updates. It did not establish fresh marketplace installation on every machine, every compaction scenario or cross-platform support.
