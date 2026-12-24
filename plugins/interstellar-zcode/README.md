<img src="assets/icon.png" alt="Legion Code Inc." width="64" height="64">

# interstellar-zcode

Version 0.2.1.

The Interstellar Coding crew, packaged for ZCode: TARS, KIPP, CASE, LADY, MOON, OWEL, COOP, MURPH, RANGER and BRAND. It carries the crew's guides, commands and agents, a ZCode manifest, and a hook file that only names events this host actually has.

## Why this exists

The crew was written for Claude Code. Its hook file names seven events, including `PreCompact`, `UserPromptExpansion` and `SubagentStart`. ZCode also supports seven events, but not those three, and that hook file never got declared here. So on ZCode the skills and agents loaded while role claims, session recovery and the ledger guard stayed off, until three hooks were wired into `~/.zcode/cli/config.json` by hand. This plugin declares those three hooks itself.

This version also gives the crew its own names. The role skills are `crew-tars`, `crew-kipp` and so on, the agents are `crew-tars`, `crew-kipp` and so on, and the wording is the crew's own: a guide, a crew member, a loadout.

## What is in here

| Path | What it is | Source |
|---|---|---|
| `.zcode-plugin/plugin.json` | ZCode manifest: skills, commands, agents, hooks | new |
| `hooks/hooks.json` | Three hooks, on supported events only | new |
| `hooks/crew-hook.mjs`, `hooks/lib/interstellar-env.mjs` | The crew hook and its one helper | adapted from 3.2.0 |
| `skills/` | 22 skills: `crew-protocol`, the ten role guides `crew-<role>`, the eleven command sources | adapted from 3.2.0 |
| `commands/` | 11 commands: `/interstellar`, `/coop`, `/murph`, `/doctor` and the rest | adapted from 3.2.0 |
| `agents/` | 10 crew agents, `crew-<role>.md` | adapted from 3.2.0 |
| `scripts/doctor.mjs` | The script behind `/doctor` | adapted from 3.2.0 |
| `assets/icon.png` | The Legion logo, 512px. The catalog points at the public copy of the same file in the `legioncodeinc/brands` repo | new |
| `assets/hero.jpg` | The hero image at the top of the repository README | new |
| `LICENSE.md`, `THIRD-PARTY-NOTICES.md` | License (AGPL-3.0-or-later) and notices | unchanged from 3.2.0 |

"Adapted" means one thing only. A file equals its original plus three sets of rules:

- Exact renames: the skill names (`crew-kipp-stinger` to `crew-kipp`), the agent names (`crew-kipp-wasp-drone` to `crew-kipp`), the plugin name (`interstellar-coding` to `interstellar-zcode`) and the state folder (`~/.wasp-nest` to `~/.interstellar`).
- Themed wording: "Stinger" to "guide", "Drone" to "crew member", "armament" and "arm" to "loadout" and "load", and three metadata keys in each role guide (`hive-tier`, `hive-drone`, `pair-drone` to `crew-tier`, `crew-agent`, `paired-agent`).
- Exact corrections where the second set could not see a pattern or read a word wrongly: two guides that named the old agents with a placeholder, a doubled "crew crew member", and other plugins' agents that had been called crew members. Those are the audit agents LADY dispatches and the routed specialist COOP loads. They read "agent" now.

110 of the 113 files are exactly that. The other three are the doctor script, with one hand-written line; the hook, with two hand-written pieces (the agent-type pattern, and the recognition of ZCode's expanded command form described under "Hooks declared"); and this repository's own `hooks/hooks.json`.

## Left out on purpose

- `hooks/crew-compliance.mjs` and `hooks/lib/compliance-util.mjs`: the optional external analysis payload sender. Nothing in the kept files loads it.
- `hooks/first-run.mjs`: the first-run doctor reminder. It was never part of the wiring proven here.
- `codex-agents/`, `cursor-agents/`, and the Claude, Cursor and agent-plugins manifests: other harnesses. ZCode reads `.zcode-plugin/plugin.json` first and ignores the rest.
- The upstream `README.md`. This file replaces it.

## What was kept, and why

The role guides do not contain their working methods. They load them from skills in other plugins, and they link to those skills by name: 33 skill names across five plugins, 164 links in 48 files. The plugins are `wasp-nest-core`, `data-and-ai-tools`, `code-audit-tools`, `platform-and-release-tools` and `business-and-product-tools`, all from the `wasp-nest` marketplace. Those names are those plugins' own and are left exactly as they are. So are `/smoke-it`, `/ship-gate`, `pest-controller-suit` and `wasp-nest.lock`, which name commands and a file that other tools provide.

The skills, commands, agents, hooks and scripts no longer mention `interstellar-coding`, the plugin they were adapted from. This README does, where it explains what changed.

## Hooks declared

| Event | Matcher | What it does |
|---|---|---|
| `SessionStart` | none | Brings a claimed session its role and tells it to load the role guide |
| `UserPromptSubmit` | none | A typed crew command (`/kipp`, `/interstellar`, and so on) records the session's role |

How a typed command claims a role on ZCode. The host expands a slash command before any hook runs, so the hook receives the expanded text, not what you typed. That text opens with a line like `Run custom command /kipp.` The hook reads the command name from that first line, and nowhere else, so a command body that quotes the phrase, or a sentence that merely mentions `/kipp`, claims nothing. It also still recognizes a raw `/kipp` and the qualified `/interstellar-zcode:kipp`.
| `PreToolUse` | `Edit\|Write\|MultiEdit\|NotebookEdit` | Denies edits to `ledger.jsonl`. Nothing else is ever denied |

Not declared, because ZCode has no such event: `PreCompact`, `UserPromptExpansion`, `SubagentStart`. The hook handles a session start whose source is `compact`, but nothing shows ZCode sends one. After a compaction, bring the role back by typing its command again.

Role claims live in `~/.interstellar/interstellar-zcode/sessions/`. `INTERSTELLAR_HOME` moves the home folder and `INTERSTELLAR_CREW_DIR` the claims folder. Claims recorded by the older version under `~/.wasp-nest/interstellar-coding/` are not read.

## Install

1. In ZCode, open **Plugin Marketplace**, click **Add**, then **Add Plugin Marketplace**, and add this repository: `https://github.com/legioncodeinc/interstellar-zcode.git`. Its catalog sits at the repository root, in `.claude-plugin/marketplace.json`, which names the marketplace `interstellar-zcode`.
2. Under **Personal**, open `interstellar-zcode`, pick `interstellar-zcode`, and click **Install**. The details should show version 0.2.1, the name "Interstellar Coding for ZCode" and the Legion logo.
3. Keep the five plugins listed under "What was kept, and why" installed and enabled. `/doctor` checks for three of them: `wasp-nest-core`, `data-and-ai-tools` and `code-audit-tools`.

If the older `interstellar-coding` plugin has its hooks wired into your `~/.zcode/cli/config.json` by hand, they keep running alongside these three once this plugin is installed. Take the hand-wired ones out then.

A real install from this repository has not been run yet. If a step looks different from what you see, [open an issue](https://github.com/legioncodeinc/interstellar-zcode/issues).

Installed plugins are managed afterwards in **Settings**, under plugins.

## Try it in a new task

Start a new task after installing (old tasks keep the earlier capability list) and send: `Run /interstellar and tell me which crew roles are live.` Expected: the session takes the TARS role and lists the crew roles it started. A second one for the contrarian: `Run /case: is this plan over-engineered for a one-person repo?`

To update later: edit the source, bump the version in `.zcode-plugin/plugin.json` and in `.claude-plugin/marketplace.json` at the repository root, then in the marketplace page open **Marketplace Sources**, refresh `interstellar-zcode`, and click **Update** on the plugin.

## Interstellar Supervisor on macOS

The Desktop extension requests **Read and change sessions** (`sessions.write`). In ZCode, open the command center and choose **Reload extensions** after updating the plugin. If Interstellar shows **Needs permission**, use **Grant**. Leave your current tasks open. Session access is managed by ZCode. The supervisor never writes ZCode’s grant records.

1. Open a trusted local folder in ZCode and let a first task finish. Keep ZCode open.
2. Click the orbit in the macOS menu bar, then **Bind Workspace**. Choose the project, select a model and click **Verify and Bind** to authorize one billable verification turn.
3. Select that project from the folder dropdown and click **Start Crew**. Review the missing roles before confirming. Each gets a dedicated task and identity. TARS delegates each child separately.
4. Click a crew member to open its existing conversation. The Supervisor checks the selected workspace, role and current claim. Opening a chat never submits a message. A gray dot means the role is unclaimed or its state is unknown.
5. With all ten enrolled, **Test Crew** sends ten billable verification messages after confirmation. Each step checks the signed delivery, recipient mailbox and expected reply before moving on. The final reply returns to TARS. Recent handoffs show confirmed deliveries.

**Pause Recovery** suspends automatic recovery across workspaces. Click **Resume Recovery** to re-enable it. Use the gear for supervisor and workspace details, mailbox status, connection checks, crew actions and quit. **Logs** opens the local log folder. The orbit moves while the supervisor is working, pulses during recovery, and shows pause or error symbols when applicable. Reduce Motion keeps it still.

The role hook supplies the signed message client only to an enrolled task. **Check Connections** runs without a model prompt. A global MCP connection alone grants no crew authority.

For new tasks and messages the supervisor calls the Desktop extension over a private local socket. The extension checks the registered workspace, calls ZCode’s session API, and checks the returned operation. Task creation and handoffs stop if the extension is missing, access was revoked or the selected task is busy. Check the existing task and the mailbox before trying again if delivery is uncertain. The supervisor does not send a second copy through a standalone app server.

## What has been checked

- ZCode's own validator accepts the manifest: `zcode plugins validate` (CLI 0.18.4, the one bundled with the app) printed "Plugin manifest is valid".
- ZCode's marketplace helper, given the catalog's path, accepts it unchanged with all of its fields present.
- The plugin-creator file check (manifest JSON, declared resources exist, paths stay inside the plugin, no leftover placeholders) reports 0 errors.
- Every skill and agent is named after its folder or file, and the manifest points at all ten agent files.
- The 497 relative links inside the skills, commands and agents all resolve after the renames.
- No themed wording is left in the skills, commands, agents, hooks or scripts, apart from other plugins' own identifiers: no "Stinger" as a word, no "Drone", no "armament", no "hive". No sentence still names the old skills or agents, placeholder patterns included.
- The hook was run by hand from this location, as registered, against a throwaway home: `/kipp` recorded the role under `~/.interstellar/interstellar-zcode/sessions/`, session start brought the role back, `/interstellar-zcode:owel` was recognized and `/interstellar-coding:owel` was not, a session started as the `crew-owel` agent got the OWEL role, an edit to `ledger.jsonl` was denied, an edit to any other file and an ordinary prompt changed nothing, and malformed input failed open. Every run exited 0.
- Role claims in ZCode's expanded form: a prompt opening with `Run custom command /<name>.` claims the role for all ten crew commands, with each command's real text as the body. `/doctor`, another plugin's qualified command, a command mentioned mid-sentence, the phrase inside a sentence, and the phrase on a later line all claim nothing. The shape of that prompt was read from what ZCode 4.2.0 actually sends a hook, with a temporary recording hook that was removed afterwards.
- Not done: a real install, and a hook fired through the plugin path by the ZCode runner. Both need the ZCode app. The plugin has since been installed from this repository (0.2.0), and a typed `/kipp` through the installed plugin's hook wrote no claim, which is the defect fixed in 0.2.1. That fix has not yet been seen working through the installed plugin.

## Known gaps

- Not installed yet. The manifest passes ZCode's validator, but a real install, and hooks firing through the plugin path, are unproven until you install.
- `agents` in the manifest: one ZCode guide lists the field as executed, another as recorded only. The validator accepts it.
- Not standalone. The role guides load their working methods from five other plugins and link to the Wasp Nest repository for them. Giving the crew its own procedures is new content, not a rename, and is not done.
- `/doctor` tells the model to run `node "${CLAUDE_PLUGIN_ROOT}/scripts/doctor.mjs"`. ZCode documents that variable for hooks. Whether it expands it inside command text is unverified. Its script also checks for the required plugins in a Claude Code config folder (`CLAUDE_CONFIG_DIR`, else `~/.claude/plugins/installed_plugins.json`), while ZCode keeps its own registry at `~/.zcode/cli/plugins/installed_plugins.json`, so that check looks in the wrong place on ZCode.
- The relay is not part of this plugin, and hand-wired hooks from the older plugin in `~/.zcode/cli/config.json` will run twice alongside these until they are taken out.
