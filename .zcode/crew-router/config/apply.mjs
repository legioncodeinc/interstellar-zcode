#!/usr/bin/env node
// Additive user-scope registration applier for the crew-router relay.
//
// Usage:
//   node apply.mjs --config <ZCode user config.json> [options] [--check]
//
// Options. Everything else is derived from this checkout and the current user,
// so nothing machine-specific has to be committed:
//   --roster <crew roster.md>   route by crew role through that roster
//   --no-roster                 register without a roster (exact session ids only)
//   --beacon <sessions dir>     also verify targets against a beacon registry
//   --no-beacon                 register without one (default: the user's
//                               ~/.wasp-nest/beacon/sessions when it exists)
//   --state-root <dir>          default ~/.wasp-nest/crew-router
//   --node <binary>             default: the first node on your PATH
//
// Adds ONLY:
//   mcp.servers.crew-router (when absent; an identical existing entry is a no-op;
//     this relay's own stale entry, our server script run from another checkout,
//     is replaced in place)
//   hooks.events.SessionStart and hooks.events.UserPromptSubmit,
//     one {hooks:[{type:"command",...}]} group per event (when the exact command
//     is absent; an identical existing command is a no-op)
//
// Preserves every unrelated setting and proves it with a post-write self-check.
// Refuses to run (exit 1) when:
//   - crew-router is already registered with a definition that is neither the
//     registration nor recognizably this relay's own
//   - the same hook command exists with a different timeout
//   - a hooks section exists with enabled !== true
//   - the resolved registration points at a missing or unreadable file
//   - the live registration routes through a roster or beacon that this run
//     would drop, and no flag said to drop it
//   - the preservation self-check fails after writing
//
// --check prints the planned additions and writes nothing.

import { accessSync, constants as fsConstants, existsSync, openSync, readFileSync, renameSync, statSync, fsyncSync, writeSync, closeSync, unlinkSync, mkdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { buildRegistration, DEFAULT_BEACON_DIR } from "./registration.mjs";

const USAGE =
  "usage: node apply.mjs --config <config.json> [--roster <crew roster.md> | --no-roster] [--beacon <sessions dir> | --no-beacon] [--state-root <dir>] [--node <binary>] [--check]";

const out = (line) => process.stdout.write(`${line}\n`);
const fail = (msg) => {
  process.stderr.write(`[crew-router-apply] ${msg}\n`);
  process.exit(1);
};

function parseArgv(argv) {
  const opts = { check: false };
  let i = 2;
  // Paths are resolved against the working directory, so relative paths work.
  const value = (flag) => {
    const v = argv[++i];
    if (v === undefined || v.startsWith("--")) fail(`${flag} needs a value`);
    return resolve(v);
  };
  for (; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === "--check") opts.check = true;
    else if (a === "--config") opts.config = value("--config");
    else if (a === "--node") opts.node = value("--node");
    else if (a === "--state-root") opts.stateRoot = value("--state-root");
    else if (a === "--roster") opts.roster = value("--roster");
    else if (a === "--no-roster") opts.roster = null;
    else if (a === "--beacon") opts.beacon = value("--beacon");
    else if (a === "--no-beacon") opts.beacon = null;
    else fail(`unknown argument: ${a}`);
  }
  if (!opts.config) fail(USAGE);
  return opts;
}

function canonical(value) {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === "object") {
    const out = {};
    for (const k of Object.keys(value).sort()) out[k] = canonical(value[k]);
    return out;
  }
  return value;
}

function deepEqual(a, b) {
  return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));
}

function readFileJSON(path) {
  try {
    return JSON.parse(readFileSync(path, "utf8"));
  } catch (e) {
    fail(`cannot read JSON ${path}: ${e && e.message ? e.message : e}`);
  }
}

const opts = parseArgv(process.argv);
const { config: configPath, check } = opts;

// The beacon registry is used when the user has one. A directory that does not
// exist means "none", not an error.
const isDirectory = (p) => {
  try {
    return statSync(p).isDirectory();
  } catch {
    return false;
  }
};
let reg;
try {
  reg = buildRegistration({
    node: opts.node,
    stateRoot: opts.stateRoot,
    roster: opts.roster === undefined ? null : opts.roster,
    beacon: opts.beacon !== undefined ? opts.beacon : isDirectory(DEFAULT_BEACON_DIR) ? DEFAULT_BEACON_DIR : null,
  });
} catch (e) {
  fail(e && e.message ? e.message : String(e));
}
for (const [key, value] of [
  ["relay", dirname(reg.files.serverMjs)],
  ["node", reg.node],
  ["stateRoot", reg.stateRoot],
  ["roster", reg.mcpServerEntry.env.CREW_ROUTER_ROSTER || "(none)"],
  ["beacon", reg.mcpServerEntry.env.CREW_ROUTER_BEACON_SESSIONS || "(none)"],
]) {
  out(`resolved ${key}: ${value}`);
}

// ---- validate the registration against the files it names ----------------

const required = [
  ["name", reg.name, "crew-router"],
  ["node", reg.node],
  ["files.serverMjs", reg.files && reg.files.serverMjs],
  ["files.hookMjs", reg.files && reg.files.hookMjs],
  ["mcpServerEntry", reg.mcpServerEntry],
  ["hooks.SessionStart", reg.hooks && reg.hooks.SessionStart],
  ["hooks.UserPromptSubmit", reg.hooks && reg.hooks.UserPromptSubmit],
];
for (const [key, value, expect] of required) {
  if (value === undefined) fail(`registration is missing ${key}`);
  if (expect !== undefined && value !== expect) fail(`registration ${key} must be ${expect}`);
}
const isAbs = (p) => typeof p === "string" && p.startsWith("/");
if (!isAbs(reg.node) || !isAbs(reg.files.serverMjs) || !isAbs(reg.files.hookMjs)) {
  fail("registration paths must be absolute");
}
try {
  accessSync(reg.node, fsConstants.X_OK);
} catch {
  fail(`registration node binary is missing or not executable: ${reg.node}`);
}
for (const p of [reg.files.serverMjs, reg.files.hookMjs]) {
  try {
    accessSync(p, fsConstants.R_OK);
  } catch {
    fail(`registration points at a missing or unreadable file: ${p}`);
  }
}
for (const [key, p] of [
  ["CREW_ROUTER_ROSTER", reg.mcpServerEntry.env.CREW_ROUTER_ROSTER],
  ["CREW_ROUTER_BEACON_SESSIONS", reg.mcpServerEntry.env.CREW_ROUTER_BEACON_SESSIONS],
]) {
  if (p === undefined) continue;
  try {
    accessSync(p, fsConstants.R_OK);
  } catch {
    fail(`registration ${key} points at a missing or unreadable path: ${p}`);
  }
}
if (reg.mcpServerEntry.command !== reg.node) {
  fail("mcpServerEntry.command must equal registration.node");
}
if (reg.mcpServerEntry.args?.[0] !== reg.files.serverMjs) {
  fail("mcpServerEntry.args[0] must equal files.serverMjs");
}
if (!reg.mcpServerEntry.env || reg.mcpServerEntry.env.CREW_ROUTER_STATE_ROOT !== reg.stateRoot) {
  fail("mcpServerEntry.env.CREW_ROUTER_STATE_ROOT must equal registration.stateRoot");
}
for (const [event, want] of Object.entries(reg.hooks)) {
  if (typeof want.command !== "string" || !Number.isInteger(want.timeout)) {
    fail(`hooks.${event} needs a command string and integer timeout`);
  }
  if (
    !want.command.includes(reg.node) ||
    !want.command.includes(reg.files.hookMjs) ||
    !want.command.trim().endsWith(event) ||
    !want.command.includes(`CREW_ROUTER_STATE_ROOT="${reg.stateRoot}"`)
  ) {
    fail(
      `hooks.${event} command must set CREW_ROUTER_STATE_ROOT from registration.stateRoot and invoke registration.node on files.hookMjs with the event name (ZCode hook entries carry no env field, so config must be baked into the command string)`,
    );
  }
}

// ---- read the config and plan additive changes ----------------------------

const original = readFileJSON(configPath);
const plannedCopy = JSON.parse(JSON.stringify(original));

const serverName = reg.name;
const desiredServer = reg.mcpServerEntry;
const mcp = plannedCopy.mcp;
const existingServer = mcp?.servers?.[serverName];

// Never change a roster or beacon the live registration already routes through
// unless a flag said so: losing role routing silently is worse than stopping.
// The live value is read from the server entry and, for a config that holds the
// relay's hooks but no server, from the relay's own hook commands.
const liveRelayHookCommands = ["SessionStart", "UserPromptSubmit"].flatMap((event) =>
  (plannedCopy.hooks?.events?.[event] || []).flatMap((group) => (Array.isArray(group?.hooks) ? group.hooks : [])),
)
  .map((item) => (typeof item?.command === "string" ? item.command : ""))
  .filter((command) => command.includes("/crew-router/src/hook.mjs"));
const liveOptional = (key) => {
  const fromServer = existingServer?.env?.[key];
  if (typeof fromServer === "string") return fromServer;
  for (const command of liveRelayHookCommands) {
    const found = new RegExp(`${key}="([^"]*)"`).exec(command);
    if (found) return found[1];
  }
  return undefined;
};
for (const [flag, key] of [
  ["roster", "CREW_ROUTER_ROSTER"],
  ["beacon", "CREW_ROUTER_BEACON_SESSIONS"],
]) {
  const live = liveOptional(key);
  if (typeof live === "string" && live !== reg.mcpServerEntry.env[key] && opts[flag] === undefined) {
    fail(`the live registration sets ${key}=${live}; pass --${flag} <path> to keep it or --no-${flag} to drop it`);
  }
}
const additions = { mcpServer: false, hookEvents: [] };

// Removes exactly our additions from a config snapshot. `reference` decides the
// shape an event-that-was-entirely-ours collapses to: it matches what the
// original config had (absent key, or an empty group array kept as-is).
const snapshotOriginalWithoutOurs = (obj, reference) => {
  const copy = JSON.parse(JSON.stringify(obj || {}));
  if (copy.mcp?.servers?.[serverName] !== undefined) delete copy.mcp.servers[serverName];
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    const groups = copy.hooks?.events?.[event];
    if (!Array.isArray(groups)) continue;
    const stripped = [];
    for (const group of groups) {
      const originalHooks = Array.isArray(group.hooks) ? group.hooks : [];
      if (originalHooks.length === 0) {
        stripped.push(group);
        continue;
      }
      const kept = originalHooks.filter((h) => !isOursHook(h));
      if (kept.length === 0) continue; // the whole group is ours
      stripped.push(kept.length === originalHooks.length ? group : { ...group, hooks: kept });
    }
    const referenceGroups = reference?.hooks?.events?.[event];
    if (stripped.length === 0 && !Array.isArray(referenceGroups)) {
      delete copy.hooks.events[event]; // the event key itself was entirely ours
    } else {
      copy.hooks.events[event] = stripped;
    }
  }
  // Containers the applier itself had to create (the mcp section, the servers
  // map, the hooks section and its enabled flag and events map) are part of the
  // addition, not a change to an unrelated setting: drop each one that is empty
  // now and was absent in the original. Without this, a user who never wired a
  // hook or a server by hand could not register at all.
  if (copy.mcp?.servers !== undefined && Object.keys(copy.mcp.servers).length === 0 && reference?.mcp?.servers === undefined) {
    delete copy.mcp.servers;
  }
  if (copy.mcp !== undefined && Object.keys(copy.mcp).length === 0 && reference?.mcp === undefined) delete copy.mcp;
  if (copy.hooks?.events !== undefined && Object.keys(copy.hooks.events).length === 0 && reference?.hooks?.events === undefined) {
    delete copy.hooks.events;
  }
  if (copy.hooks?.enabled === true && reference?.hooks?.enabled === undefined) delete copy.hooks.enabled;
  if (copy.hooks !== undefined && Object.keys(copy.hooks).length === 0 && reference?.hooks === undefined) delete copy.hooks;
  return copy;
};

// Any registration of this relay runs our server script, whatever checkout it
// lives in and whatever node launches it. The interpreter is not part of the
// relay's identity: an entry registered with a node binary that has since
// moved is still ours and gets refreshed. Only such an entry counts as ours;
// anything else under our server name is foreign and is never touched.
const RELAY_SERVER_SUFFIX = "/crew-router/src/server.mjs";
const isOurRelayServer = (entry) =>
  entry !== null &&
  typeof entry === "object" &&
  !Array.isArray(entry) &&
  entry.type === "stdio" &&
  typeof entry.command === "string" &&
  entry.command !== "" &&
  Array.isArray(entry.args) &&
  entry.args.length === 1 &&
  typeof entry.args[0] === "string" &&
  entry.args[0].endsWith(RELAY_SERVER_SUFFIX) &&
  (entry.env === undefined ||
    (entry.env !== null &&
      typeof entry.env === "object" &&
      !Array.isArray(entry.env) &&
      Object.keys(entry.env).every((k) => k.startsWith("CREW_ROUTER_"))));

// If mcp.servers must be created, mark for addition; replace only our own stale
// entry; refuse anything foreign.
if (existingServer !== undefined) {
  if (deepEqual(existingServer, desiredServer)) {
    out(`mcp server ${serverName}: already registered identically, no change`);
  } else if (isOurRelayServer(existingServer)) {
    plannedCopy.mcp.servers[serverName] = desiredServer;
    additions.mcpServer = true;
    out(`mcp server ${serverName}: stale relay entry will be replaced`);
  } else {
    fail(`mcp.servers.${serverName} is already registered with a different definition; refusing to overwrite it`);
  }
} else {
  if (mcp === undefined) plannedCopy.mcp = { servers: {} };
  if (plannedCopy.mcp.servers === undefined) plannedCopy.mcp.servers = {};
  plannedCopy.mcp.servers[serverName] = desiredServer;
  additions.mcpServer = true;
  out(`mcp server ${serverName}: will be added`);
}

const hooks = plannedCopy.hooks;
if (hooks !== undefined && hooks.enabled !== true) {
  fail("config hooks section exists with enabled !== true; the applier never changes the enabled flag");
}
if (hooks === undefined) {
  plannedCopy.hooks = { enabled: true, events: {} };
} else if (plannedCopy.hooks.events === undefined) {
  plannedCopy.hooks.events = {};
}

// Prune our own stale hook items from an event's groups (keeping an exact
// registration match), then append when the exact command is absent. Stale own
// entries are commands referencing our hook script that differ from the
// registration: the pre-fix env-less commands, or our hook script run from
// another checkout after a re-point. Another feature's hooks are never touched.
const RELAY_HOOK_SUFFIX = "/crew-router/src/hook.mjs";
const isOursHook = (h) =>
  h.type === "command" &&
  typeof h.command === "string" &&
  (h.command.includes(reg.files.hookMjs) || h.command.includes(RELAY_HOOK_SUFFIX));

for (const event of ["SessionStart", "UserPromptSubmit"]) {
  const want = reg.hooks[event];
  const groups = plannedCopy.hooks.events[event];
  if (Array.isArray(groups)) {
    for (const group of groups) {
      for (const h of group.hooks || []) {
        if (h.type === "command" && h.command === want.command && h.timeout !== want.timeout) {
          fail(`hooks.events.${event} already contains this command with timeout ${h.timeout}, expected ${want.timeout}`);
        }
      }
    }
    const cleaned = [];
    for (const group of groups) {
      const hooks = Array.isArray(group.hooks) ? group.hooks : [];
      const keptItems = hooks.filter(
        (h) => !isOursHook(h) || (h.command === want.command && h.timeout === want.timeout),
      );
      if (keptItems.length === hooks.length) cleaned.push(group);
      else if (keptItems.length > 0) cleaned.push({ ...group, hooks: keptItems });
    }
    plannedCopy.hooks.events[event] = cleaned;
    const alreadyRegistered = cleaned.some((g) =>
      (g.hooks || []).some((h) => isOursHook(h) && h.command === want.command && h.timeout === want.timeout),
    );
    if (alreadyRegistered) {
      out(`hooks.events.${event}: already registered identically, no change`);
      continue;
    }
  }
  if (!Array.isArray(plannedCopy.hooks.events[event])) {
    plannedCopy.hooks.events[event] = [];
  }
  plannedCopy.hooks.events[event].push({
    hooks: [{ type: "command", command: want.command, timeout: want.timeout }],
  });
  additions.hookEvents.push(event);
  out(`hooks.events.${event}: will be added`);
}

// ---- preservation proof before writing ------------------------------------

const beforeOursRemoved = snapshotOriginalWithoutOurs(original, original);
const afterOursRemoved = snapshotOriginalWithoutOurs(plannedCopy, original);
if (!deepEqual(beforeOursRemoved, afterOursRemoved)) {
  if (process.env.CREW_ROUTER_APPLY_DEBUG === "1") {
    const b = JSON.stringify(canonical(beforeOursRemoved));
    const a = JSON.stringify(canonical(afterOursRemoved));
    let i = 0;
    while (i < Math.min(b.length, a.length) && b[i] === a[i]) i += 1;
    fail(`debug: preservation diff at char ${i}:\nbefore: ...${b.slice(Math.max(0, i - 120), i + 160)}\nafter:  ...${a.slice(Math.max(0, i - 120), i + 160)}`);
  }
  fail("internal error: planned changes touch unrelated settings; refusing");
}

if (!additions.mcpServer && additions.hookEvents.length === 0) {
  out("no change needed");
  process.exit(0);
}

if (check) {
  out(`--check only, nothing written. planned: mcpServer=${additions.mcpServer}, hookEvents=${additions.hookEvents.join(", ")}`);
  process.exit(0);
}

// ---- atomic write with the original file's mode ----------------------------

const serialized = JSON.stringify(plannedCopy, null, 2);
let mode = 0o600;
try {
  mode = statSync(configPath).mode & 0o777;
} catch {
  /* default */
}
const tmp = join(dirname(configPath), `.config.json.crew-router.${process.pid}.tmp`);
const fd = openSync(tmp, "wx", mode);
try {
  writeSync(fd, serialized, "utf8");
  fsyncSync(fd);
} finally {
  closeSync(fd);
}
try {
  renameSync(tmp, configPath);
} catch (e) {
  try {
    unlinkSync(tmp);
  } catch {
    /* best effort */
  }
  fail(`failed to replace ${configPath}: ${e && e.message ? e.message : e}`);
}

// Post-write self-check: reparse and prove every unrelated value survived.

const written = readFileJSON(configPath);
const writtenOursRemoved = snapshotOriginalWithoutOurs(written, original);
if (!deepEqual(writtenOursRemoved, beforeOursRemoved)) {
  fail("post-write self-check failed: unrelated settings changed; restore the config from git or backup");
}
out(`written. added: mcpServer=${additions.mcpServer}, hookEvents=${additions.hookEvents.join(", ")}; unrelated settings preserved`);
process.exit(0);
