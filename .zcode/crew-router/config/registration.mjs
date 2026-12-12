// Builds the user-scope registration for the crew-router relay.
//
// Nothing machine-specific is committed. The registration is derived where it
// is used: the relay's own files from this checkout's location, the node binary
// from the user's PATH, and the state directory from the current user's home.
// The same source therefore registers correctly from any checkout, by any
// user, on any machine.

import { accessSync, constants as fsConstants, statSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, dirname, isAbsolute, join } from "node:path";
import { fileURLToPath } from "node:url";

// .../<checkout>/.zcode/crew-router, wherever the checkout lives.
export const RELAY_DIR = dirname(dirname(fileURLToPath(import.meta.url)));

export const DEFAULT_STATE_ROOT = join(homedir(), ".wasp-nest", "crew-router");
export const DEFAULT_BEACON_DIR = join(homedir(), ".wasp-nest", "beacon", "sessions");

// The node a shell would run: the first executable `node` file on PATH. That is
// the stable name a package manager keeps across upgrades. process.execPath is
// only the fallback, because it names the real file behind a symlink, version
// number included, and that path disappears on the next upgrade.
export function nodeOnPath(env = process.env, platform = process.platform) {
  const exe = platform === "win32" ? "node.exe" : "node";
  const path = platform === "win32" ? env.PATH || env.Path || "" : env.PATH || "";
  for (const entry of String(path).split(delimiter)) {
    const dir = entry.replace(/^"|"$/g, "");
    if (!isAbsolute(dir)) continue;
    const candidate = join(dir, exe);
    try {
      // A directory named `node` is not a node.
      if (!statSync(candidate).isFile()) continue;
      accessSync(candidate, fsConstants.X_OK);
      return candidate;
    } catch {
      /* not here, keep looking */
    }
  }
  return process.execPath;
}

// Every value that ends up in a hook command is placed between double quotes,
// with one exception: the node binary is left bare when the shell reads every
// character of it literally, which keeps the command identical to the form this
// relay registered before. Anything the shell would act on between those quotes
// is refused rather than escaped: a quote, a dollar, a backtick or a backslash
// would change what runs, and a control character should never be in a path.
const UNSAFE_IN_DOUBLE_QUOTES = /["`$\\\u0000-\u001f\u007f]/;
function shellSafe(setting, value) {
  if (typeof value !== "string" || value === "" || UNSAFE_IN_DOUBLE_QUOTES.test(value)) {
    throw new Error(
      `${setting} cannot be empty or contain a quote, a dollar sign, a backtick, a backslash or a control character, because it is placed inside a shell command; got ${JSON.stringify(value)}`,
    );
  }
  return value;
}
const LITERAL_SAFE = /^[A-Za-z0-9_/.+-]+$/;
const shellWord = (value) => (LITERAL_SAFE.test(value) ? value : `"${value}"`);

// Optional settings are simply absent unless given. The relay treats a missing
// roster as "no role routing" and a missing beacon registry as "no beacon
// lookup"; exact session-id targeting works either way.
export function buildRegistration({
  relayDir = RELAY_DIR,
  node = nodeOnPath(),
  stateRoot = DEFAULT_STATE_ROOT,
  roster = null,
  beacon = null,
} = {}) {
  for (const [setting, value] of [
    ["relayDir", relayDir],
    ["node", node],
    ["stateRoot", stateRoot],
    ["roster", roster],
    ["beacon", beacon],
  ]) {
    if (value !== null) shellSafe(setting, value);
  }
  const serverMjs = join(relayDir, "src", "server.mjs");
  const hookMjs = join(relayDir, "src", "hook.mjs");
  const env = { CREW_ROUTER_STATE_ROOT: stateRoot };
  if (roster) env.CREW_ROUTER_ROSTER = roster;
  if (beacon) env.CREW_ROUTER_BEACON_SESSIONS = beacon;

  // ZCode hook entries carry no env field, so the same settings are baked into
  // each hook command string.
  const assignments = Object.entries(env)
    .map(([key, value]) => `${key}="${value}"`)
    .join(" ");
  const hook = (event) => ({
    command: `${assignments} ${shellWord(node)} "${hookMjs}" ${event}`,
    timeout: 10,
  });

  return {
    name: "crew-router",
    node,
    stateRoot,
    files: { serverMjs, hookMjs },
    mcpServerEntry: { type: "stdio", command: node, args: [serverMjs], env },
    hooks: { SessionStart: hook("SessionStart"), UserPromptSubmit: hook("UserPromptSubmit") },
  };
}
