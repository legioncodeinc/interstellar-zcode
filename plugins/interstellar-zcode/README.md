# interstellar-zcode

<img src="assets/icon.png" alt="Legion Code Inc." width="64" height="64">

Version 0.1.1.

The Interstellar Coding crew, packaged for ZCode. Same crew as the `interstellar-coding` plugin (TARS, KIPP, CASE, LADY, MOON, OWEL, COOP, MURPH, RANGER, BRAND), same skills, commands and agents, copied unchanged from version 3.2.0. What is new is the wiring: a ZCode manifest, and a hook file that only names events this host actually has.

## Why this exists

The `interstellar-coding` plugin ships hooks written for Claude Code: seven events, including `PreCompact`, `UserPromptExpansion` and `SubagentStart`. ZCode also supports seven events, but not those three, and that hook file never got declared here. So on ZCode the skills and agents loaded while role claims, session recovery and the ledger guard stayed off, until three hooks were wired into `~/.zcode/cli/config.json` by hand. This plugin declares those three hooks itself.

## What is in here

| Path | What it is | Source |
|---|---|---|
| `.zcode-plugin/plugin.json` | ZCode manifest: skills, commands, agents, hooks | new |
| `hooks/hooks.json` | Three hooks, on supported events only | new |
| `assets/icon.png` | The Legion logo, 512px. The catalog points at the public copy of the same file in the `legioncodeinc/brands` repo | new |
| `assets/hero.jpg` | The hero image at the top of the repository README | new |
| `hooks/crew-hook.mjs`, `hooks/lib/interstellar-env.mjs` | The crew hook and its one helper | unchanged from 3.2.0 |
| `skills/` | 22 skills: `crew-protocol`, the role guides, the command sources | unchanged |
| `commands/` | 11 commands: `/interstellar`, `/coop`, `/murph`, `/doctor` and the rest | unchanged |
| `agents/` | 10 crew agents | unchanged |
| `scripts/doctor.mjs` | The script behind `/doctor` | unchanged |
| `LICENSE.md`, `THIRD-PARTY-NOTICES.md` | License (AGPL-3.0-or-later) and notices | unchanged |

## Left out on purpose

- `hooks/crew-compliance.mjs` and `hooks/lib/compliance-util.mjs`: the optional external analysis payload sender. It is not enabled on this machine, and nothing in the kept skills references it.
- `hooks/first-run.mjs`: the first-run doctor reminder. It was never part of the wiring proven here.
- `codex-agents/`, `cursor-agents/`, and the Claude, Cursor and agent-plugins manifests: other harnesses. ZCode reads `.zcode-plugin/plugin.json` first and ignores the rest.
- The upstream `README.md`: it documents the other harnesses. This file replaces it for ZCode.

## Hooks declared

| Event | Matcher | What it does |
|---|---|---|
| `SessionStart` | none | Brings a claimed session its role and tells it to load the role skill |
| `UserPromptSubmit` | none | A typed crew command (`/kipp`, `/interstellar`, and so on) records the session's role |
| `PreToolUse` | `Edit\|Write\|MultiEdit\|NotebookEdit` | Denies edits to `ledger.jsonl`. Nothing else is ever denied |

Not declared, because ZCode has no such event: `PreCompact`, `UserPromptExpansion`, `SubagentStart`. After a compaction, bring the role back by typing its command again (`re-ingest /interstellar`, `/owel`, and so on).

## Install

1. In ZCode, open **Plugin Marketplace**, click **Add**, then **Add Plugin Marketplace**, and add this repository: `https://github.com/legioncodeinc/interstellar-zcode.git`. Its catalog sits at the repository root, in `.claude-plugin/marketplace.json`, which names the marketplace `interstellar-zcode`.
2. Under **Personal**, open `interstellar-zcode`, pick `interstellar-zcode`, and click **Install**. The details should show version 0.1.1, the name "Interstellar Coding for ZCode" and the Legion logo.
3. Leave `interstellar-coding@wasp-nest` and the other plugins listed under Requirements enabled. This plugin is not standalone yet: the copied content still names the old plugin in 9 files (22 mentions), so disabling it leaves those references stale. With both enabled you get the same skills under two namespaces, the same agents twice, and these three hooks running twice until the hand-wired copies in `~/.zcode/cli/config.json` come out.

A real install from this repository has not been run yet. If a step looks different from what you see, [open an issue](https://github.com/legioncodeinc/interstellar-zcode/issues).

Installed plugins are managed afterwards in **Settings**, under plugins.

## Try it in a new task

Start a new task after installing (old tasks keep the earlier capability list) and send: `Run /interstellar and tell me which crew roles are live.` Expected: the session takes the TARS role and lists the crew roles it started. A second one for the contrarian: `Run /case: is this plan over-engineered for a one-person repo?`

To update later: edit the source, bump the version in `.zcode-plugin/plugin.json` and in `.claude-plugin/marketplace.json` at the repository root, then in the marketplace page open **Marketplace Sources**, refresh `interstellar-zcode`, and click **Update** on the plugin.

## Requirements

- `node` on PATH. The hook commands call `node` by name.
- The `wasp-nest` plugins stay installed. The crew's armament skills (`pest-controller-suit`, `security-stinger`, `quality-stinger`, `time-blocked-turns` and the rest) come from `wasp-nest-core`, `data-and-ai-tools` and `code-audit-tools`. This plugin does not declare them as dependencies yet.

## What has been checked

- 114 copied files are byte-identical to the installed 3.2.0. The only new files are the manifest, `hooks/hooks.json`, this README, `assets/icon.png` and `assets/hero.jpg`.
- The plugin-creator file check (manifest JSON, declared resources exist, paths stay inside the plugin, no leftover placeholders) reports 0 errors.
- ZCode's own validator accepts the manifest: `zcode plugins validate` (CLI 0.18.4, the one bundled with the app) printed "Plugin manifest is valid".
- ZCode's own marketplace helper accepts the catalog under its fixed name and keeps every catalog field.
- The hook was run by hand from this location, as registered, against a throwaway home: `/kipp` recorded the role, session start brought the role back, an edit to `ledger.jsonl` was denied, an edit to any other file and an ordinary prompt changed nothing, and malformed input failed open. Every run exited 0.
- Not done: a real install, and a hook fired through the plugin path by the ZCode runner. Both need the ZCode app.

## Known gaps

- Not installed yet. The manifest passes ZCode's validator, but a real install, and hooks firing through the plugin path, are unproven until you install.
- `agents` in the manifest: one ZCode guide lists the field as executed, another as recorded only. The crew's agents do load on this host today through the compatibility manifest.
- Not standalone yet. Everything copied from 3.2.0 is unchanged, so it still names `interstellar-coding`. The hook's session-start hint says `interstellar-coding:crew-kipp-stinger`, the hook recognizes `/kipp` and `interstellar-coding:kipp` but not `interstellar-zcode:kipp`, and it matches crew agents only under the old name. Type the short commands. Making it standalone is a small, separate change: one constant in the hook, and two `/interstellar-coding:owel` references in the commands.
- The crew-router relay is not registered by this plugin. It runs from `.zcode/crew-router` in this repo. To register it, once per machine, run `node .zcode/crew-router/config/apply.mjs --config ~/.zcode/cli/config.json` from the repo root; it derives every path from the checkout and the current user, so nothing machine-specific is committed. If that config already routes roles through a roster or a beacon registry, the applier stops and names the flag to keep or drop it. See `.zcode/crew-router/README.md` for the options.
- `/doctor` tells the model to run `node "${CLAUDE_PLUGIN_ROOT}/scripts/doctor.mjs"`. ZCode documents that variable for hooks. Whether it expands it inside command text is unverified. Unchanged from 3.2.0.
- The hand-wired copies of these three hooks in `~/.zcode/cli/config.json` are still there. Once this plugin is installed they run twice. Take the hand-wired ones out then.
