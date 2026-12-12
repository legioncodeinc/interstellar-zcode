import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { delimiter, join, relative } from "node:path";
import { CREW_DIR } from "./helpers.mjs";
import { buildRegistration, nodeOnPath } from "../config/registration.mjs";

const APPLY = join(CREW_DIR, "config", "apply.mjs");

// Every apply runs with the optional settings pinned, so what the tests expect
// does not depend on the machine running them.
const OPTS = { stateRoot: join(tmpdir(), "crew-router-config-test-state"), roster: null, beacon: null };
const PINNED = ["--state-root", OPTS.stateRoot, "--no-roster", "--no-beacon"];
const registration = () => buildRegistration(OPTS);

const runApply = (configPath, extra = [], pinned = PINNED) =>
  spawnSync(process.execPath, [APPLY, "--config", configPath, ...pinned, ...extra], {
    encoding: "utf8",
    timeout: 20000,
  });

function baseConfig() {
  return {
    plugins: { enabledPlugins: { "some-market": true } },
    skills: { disabled: { "some-skill": true } },
    mcp: {
      servers: {
        Littlebird: { type: "http" },
        supabase: { type: "stdio", command: "/bin/node", args: ["-y", "supabase"], env: { SECRET: "placeholder-not-a-secret" } },
      },
    },
    hooks: {
      enabled: true,
      events: {
        SessionStart: [{ hooks: [{ type: "command", command: "node existing-cadence.mjs", timeout: 10 }] }],
        PreToolUse: [{ matcher: "Edit|Write", hooks: [{ type: "command", command: "node guard.mjs", timeout: 10 }] }],
      },
    },
    command: { disabled: {} },
  };
}

function writeFixtureConfig(mutate) {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-config-test-"));
  const path = join(dir, "config.json");
  const cfg = baseConfig();
  if (mutate) mutate(cfg);
  writeFileSync(path, JSON.stringify(cfg, null, 2), { mode: 0o755 });
  return path;
}

test("--check writes nothing and reports the plan", () => {
  const p = writeFixtureConfig();
  const before = readFileSync(p, "utf8");
  const r = runApply(p, ["--check"]);
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("will be added"), r.stdout);
  assert.equal(readFileSync(p, "utf8"), before, "check mode must not touch the file");
});

test("apply is additive and preserves every unrelated setting", () => {
  const p = writeFixtureConfig();
  const original = JSON.parse(readFileSync(p, "utf8"));
  const r = runApply(p);
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("unrelated settings preserved"), r.stdout);
  const after = JSON.parse(readFileSync(p, "utf8"));

  assert.deepEqual(after.mcp.servers.Littlebird, original.mcp.servers.Littlebird);
  assert.deepEqual(after.mcp.servers.supabase, original.mcp.servers.supabase);
  const reg = registration();
  assert.deepEqual(after.mcp.servers["crew-router"], reg.mcpServerEntry);

  assert.equal(after.hooks.events.SessionStart.length, 2);
  assert.deepEqual(after.hooks.events.SessionStart[0], original.hooks.events.SessionStart[0]);
  assert.equal(after.hooks.events.SessionStart[1].hooks[0].command, reg.hooks.SessionStart.command);
  assert.equal(after.hooks.events.SessionStart[1].hooks[0].timeout, reg.hooks.SessionStart.timeout);
  assert.equal(after.hooks.events.UserPromptSubmit.length, 1);
  assert.deepEqual(after.hooks.events.PreToolUse, original.hooks.events.PreToolUse);
  assert.deepEqual(after.plugins, original.plugins);
  assert.deepEqual(after.skills, original.skills);
  assert.deepEqual(after.command, original.command);
  assert.equal(after.hooks.enabled, true);

  assert.equal(statSync(p).mode & 0o777, 0o755, "file mode preserved");
});

test("second run is an idempotent no-op", () => {
  const p = writeFixtureConfig();
  runApply(p);
  const bytes = readFileSync(p, "utf8");
  const r = runApply(p);
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("no change needed"), r.stdout);
  assert.equal(readFileSync(p, "utf8"), bytes);
});

test("refuses to overwrite an existing different crew-router server entry", () => {
  const p = writeFixtureConfig((cfg) => {
    cfg.mcp.servers["crew-router"] = { type: "stdio", command: "/bin/other" };
  });
  const before = readFileSync(p, "utf8");
  const r = runApply(p);
  assert.equal(r.status, 1);
  assert.ok(r.stderr.includes("refusing to overwrite"), r.stderr);
  assert.equal(readFileSync(p, "utf8"), before);
});

test("refuses an identical command registered with a different timeout", () => {
  const reg = registration();
  const p = writeFixtureConfig((cfg) => {
    cfg.hooks.events.SessionStart = [
      ...cfg.hooks.events.SessionStart,
      { hooks: [{ type: "command", command: reg.hooks.SessionStart.command, timeout: 5 }] },
    ];
  });
  const before = readFileSync(p, "utf8");
  const r = runApply(p);
  assert.equal(r.status, 1);
  assert.ok(r.stderr.includes("timeout"), r.stderr);
  assert.equal(readFileSync(p, "utf8"), before);
});

test("prunes this relay's own stale hook command and registers the corrected one", () => {
  const reg = registration();
  const staleCommand = `${reg.node} "${reg.files.hookMjs}" SessionStart`;
  const p = writeFixtureConfig((cfg) => {
    cfg.hooks.events.SessionStart = [
      ...cfg.hooks.events.SessionStart,
      { hooks: [{ type: "command", command: staleCommand, timeout: 10 }] },
    ];
  });
  const r = runApply(p);
  assert.equal(r.status, 0, r.stderr);
  const after = JSON.parse(readFileSync(p, "utf8"));
  const flat = (groups) => (groups || []).flatMap((g) => g.hooks || []);
  assert.ok(!flat(after.hooks.events.SessionStart).some((h) => h.command === staleCommand), "stale own command must be pruned");
  assert.ok(flat(after.hooks.events.SessionStart).some((h) => h.command === reg.hooks.SessionStart.command));
  assert.equal(after.hooks.events.SessionStart[0].hooks[0].command, "node existing-cadence.mjs", "unrelated hook preserved in place");
  assert.equal(after.mcp.servers.Littlebird.type, "http");

  const r2 = runApply(p);
  assert.equal(r2.status, 0, r2.stderr);
  assert.ok(r2.stdout.includes("no change needed"), r2.stdout);
});

test("refuses when a hooks section exists with enabled !== true", () => {
  const p = writeFixtureConfig((cfg) => {
    cfg.hooks.enabled = false;
  });
  const before = readFileSync(p, "utf8");
  const r = runApply(p);
  assert.equal(r.status, 1);
  assert.ok(r.stderr.includes("enabled"), r.stderr);
  assert.equal(readFileSync(p, "utf8"), before);
});

test("re-points the live registration: replaces this relay's own stale server entry and stale hooks from another checkout", () => {
  const reg = registration();
  const oldDir = "/old/checkout/.zcode/crew-router";
  const toOldCheckout = (s) =>
    s.replace(reg.files.serverMjs, `${oldDir}/src/server.mjs`).replace(reg.files.hookMjs, `${oldDir}/src/hook.mjs`);
  const staleServer = JSON.parse(JSON.stringify(reg.mcpServerEntry));
  staleServer.args[0] = `${oldDir}/src/server.mjs`;
  const p = writeFixtureConfig((cfg) => {
    cfg.mcp.servers["crew-router"] = staleServer;
    cfg.hooks.events.SessionStart.push({
      hooks: [{ type: "command", command: toOldCheckout(reg.hooks.SessionStart.command), timeout: 10 }],
    });
    cfg.hooks.events.UserPromptSubmit = [
      { hooks: [{ type: "command", command: toOldCheckout(reg.hooks.UserPromptSubmit.command), timeout: 10 }] },
    ];
  });
  const original = JSON.parse(readFileSync(p, "utf8"));
  const check = runApply(p, ["--check"]);
  assert.equal(check.status, 0, check.stderr);
  assert.ok(check.stdout.includes("stale relay entry will be replaced"), check.stdout);
  assert.deepEqual(JSON.parse(readFileSync(p, "utf8")), original, "check mode must not touch the file");

  const r = runApply(p);
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("unrelated settings preserved"), r.stdout);
  const after = JSON.parse(readFileSync(p, "utf8"));

  assert.deepEqual(after.mcp.servers["crew-router"], reg.mcpServerEntry);
  const flat = (groups) => (groups || []).flatMap((g) => g.hooks || []);
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    const relayHooks = flat(after.hooks.events[event]).filter((h) => h.command.includes("/crew-router/src/hook.mjs"));
    assert.equal(relayHooks.length, 1, `${event}: exactly one relay hook after the re-point`);
    assert.equal(relayHooks[0].command, reg.hooks[event].command);
    assert.equal(relayHooks[0].timeout, reg.hooks[event].timeout);
    assert.ok(!JSON.stringify(after.hooks.events[event]).includes(oldDir), `${event}: the stale checkout command must be gone`);
  }
  assert.equal(after.hooks.events.SessionStart[0].hooks[0].command, "node existing-cadence.mjs", "unrelated hook preserved in place");
  assert.deepEqual(after.mcp.servers.Littlebird, original.mcp.servers.Littlebird);
  assert.deepEqual(after.mcp.servers.supabase, original.mcp.servers.supabase);
  assert.deepEqual(after.hooks.events.PreToolUse, original.hooks.events.PreToolUse);

  const again = runApply(p);
  assert.equal(again.status, 0, again.stderr);
  assert.ok(again.stdout.includes("no change needed"), again.stdout);
});

test("still refuses a crew-router server that is not exactly this relay", () => {
  const reg = registration();
  const lookalikes = [
    { ...reg.mcpServerEntry, env: { ...reg.mcpServerEntry.env, UNRELATED_TOKEN: "x" } },
    { ...reg.mcpServerEntry, args: [...reg.mcpServerEntry.args, "--extra"] },
    { ...reg.mcpServerEntry, args: ["crew-router/src/server.mjs"] },
    { ...reg.mcpServerEntry, args: [reg.files.serverMjs.replace("/crew-router/src/server.mjs", "/other-tool/src/server.mjs")] },
    { ...reg.mcpServerEntry, command: "" },
    { type: "http", url: "https://example.invalid/mcp" },
  ];
  for (const lookalike of lookalikes) {
    const p = writeFixtureConfig((cfg) => {
      cfg.mcp.servers["crew-router"] = lookalike;
    });
    const before = readFileSync(p, "utf8");
    const r = runApply(p);
    assert.equal(r.status, 1, JSON.stringify(lookalike));
    assert.ok(r.stderr.includes("refusing to overwrite"), r.stderr);
    assert.equal(readFileSync(p, "utf8"), before);
  }
});

test("the registration is built from this checkout and the user's home", () => {
  const r = buildRegistration();
  assert.equal(r.name, "crew-router");
  assert.equal(r.node, nodeOnPath());
  assert.equal(r.files.serverMjs, join(CREW_DIR, "src", "server.mjs"));
  assert.equal(r.files.hookMjs, join(CREW_DIR, "src", "hook.mjs"));
  assert.equal(r.stateRoot, join(homedir(), ".interstellar", "crew-router"));
  assert.deepEqual(r.mcpServerEntry.env, { CREW_ROUTER_STATE_ROOT: r.stateRoot }, "no roster or beacon unless given");
  assert.equal(r.mcpServerEntry.command, r.node);
  assert.equal(r.mcpServerEntry.args[0], r.files.serverMjs);
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    assert.equal(r.hooks[event].command, `CREW_ROUTER_STATE_ROOT="${r.stateRoot}" ${r.node} "${r.files.hookMjs}" ${event}`);
    assert.equal(r.hooks[event].timeout, 10);
  }

  const full = buildRegistration({ roster: "/tmp/roster.md", beacon: "/tmp/beacon" });
  assert.deepEqual(full.mcpServerEntry.env, {
    CREW_ROUTER_STATE_ROOT: full.stateRoot,
    CREW_ROUTER_ROSTER: "/tmp/roster.md",
    CREW_ROUTER_BEACON_SESSIONS: "/tmp/beacon",
  });
  assert.ok(
    full.hooks.SessionStart.command.startsWith(
      `CREW_ROUTER_STATE_ROOT="${full.stateRoot}" CREW_ROUTER_ROSTER="/tmp/roster.md" CREW_ROUTER_BEACON_SESSIONS="/tmp/beacon" `,
    ),
  );
});

test("no file in the relay commits a path from one particular machine", () => {
  const offenders = [];
  const walk = (dir) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) walk(path);
      else if (/\.(?:mjs|md|json)$/.test(entry.name)) {
        const text = readFileSync(path, "utf8");
        if (/(?:^|[\s"'(=])\/(?:Users|home)\/[A-Za-z0-9._-]+/.test(text) || /\/opt\/homebrew\//.test(text)) {
          offenders.push(relative(CREW_DIR, path));
        }
      }
    }
  };
  walk(CREW_DIR);
  assert.deepEqual(offenders, [], `a machine-specific path is committed in: ${offenders.join(", ")}`);
});

test("refuses to drop a roster the live registration routes through, unless told", () => {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-roster-"));
  const roster = join(dir, "roster.md");
  writeFileSync(roster, "# Crew roster: fixture\n");
  const live = buildRegistration({ ...OPTS, roster });
  const withLive = (cfg) => {
    cfg.mcp.servers["crew-router"] = live.mcpServerEntry;
    cfg.hooks.events.UserPromptSubmit = [{ hooks: [{ type: "command", command: live.hooks.UserPromptSubmit.command, timeout: 10 }] }];
    cfg.hooks.events.SessionStart.push({
      hooks: [{ type: "command", command: live.hooks.SessionStart.command, timeout: 10 }],
    });
  };
  const noRosterFlag = ["--state-root", OPTS.stateRoot, "--no-beacon"];

  const p = writeFixtureConfig(withLive);
  const before = readFileSync(p, "utf8");
  const refused = runApply(p, [], noRosterFlag);
  assert.equal(refused.status, 1, refused.stderr);
  assert.ok(refused.stderr.includes("CREW_ROUTER_ROSTER") && refused.stderr.includes("--roster"), refused.stderr);
  assert.equal(readFileSync(p, "utf8"), before, "a refused run must not touch the file");

  const kept = runApply(p, ["--roster", roster], noRosterFlag);
  assert.equal(kept.status, 0, kept.stderr);
  assert.ok(kept.stdout.includes("no change needed"), kept.stdout);
  assert.equal(readFileSync(p, "utf8"), before);

  const dropped = runApply(p, ["--no-roster"], noRosterFlag);
  assert.equal(dropped.status, 0, dropped.stderr);
  assert.equal(JSON.parse(readFileSync(p, "utf8")).mcp.servers["crew-router"].env.CREW_ROUTER_ROSTER, undefined);
});

test("the flags end up in what is written, and a missing roster file is refused", () => {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-opts-"));
  const roster = join(dir, "roster.md");
  const beacon = join(dir, "beacon");
  const stateRoot = join(dir, "state");
  mkdirSync(beacon);
  writeFileSync(roster, "# Crew roster: fixture\n");
  const p = writeFixtureConfig();
  const r = runApply(p, ["--roster", roster, "--beacon", beacon, "--state-root", stateRoot]);
  assert.equal(r.status, 0, r.stderr);
  const after = JSON.parse(readFileSync(p, "utf8"));
  assert.deepEqual(after.mcp.servers["crew-router"], buildRegistration({ stateRoot, roster, beacon }).mcpServerEntry);
  assert.ok(r.stdout.includes(`resolved roster: ${roster}`), r.stdout);

  const missing = runApply(writeFixtureConfig(), ["--roster", join(dir, "absent.md")]);
  assert.equal(missing.status, 1);
  assert.ok(missing.stderr.includes("CREW_ROUTER_ROSTER"), missing.stderr);
});

test("the relay's own entry is refreshed when it was registered with another node binary", () => {
  const p = writeFixtureConfig((cfg) => {
    cfg.mcp.servers["crew-router"] = { ...registration().mcpServerEntry, command: "/old/node/bin/node" };
  });
  const r = runApply(p);
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("stale relay entry will be replaced"), r.stdout);
  assert.deepEqual(JSON.parse(readFileSync(p, "utf8")).mcp.servers["crew-router"], registration().mcpServerEntry);
});

test("node defaults to the first executable node on PATH, else the running node", { skip: process.platform === "win32" }, () => {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-node-"));
  const first = join(dir, "node");
  writeFileSync(first, "#!/bin/sh\n");
  chmodSync(first, 0o755);
  assert.equal(nodeOnPath({ PATH: `${dir}${delimiter}:/usr/bin` }), first);
  assert.equal(nodeOnPath({ PATH: "/definitely/not/here" }), process.execPath);
  assert.equal(nodeOnPath({ PATH: "" }), process.execPath);
});

test("refuses values the shell would act on inside the baked hook command, and keeps a path with spaces as one word", () => {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-shell-"));
  const roster = join(dir, "crew roster.md");
  writeFileSync(roster, "# Crew roster: fixture\n");
  const fine = buildRegistration({ ...OPTS, roster });
  assert.ok(fine.hooks.SessionStart.command.includes(`CREW_ROUTER_ROSTER="${roster}" `), "a path with a space is quoted as one word");

  for (const [setting, value] of [
    ["roster", '/tmp/a";echo pwned;.md'],
    ["roster", "/tmp/$(reboot)/roster.md"],
    ["stateRoot", "/tmp/my$home/crew-router"],
    ["beacon", "/tmp/bea`whoami`con"],
    ["node", "/tmp/node\\x"],
    ["stateRoot", "/tmp/line\nbreak"],
    ["node", ""],
  ]) {
    assert.throws(
      () => buildRegistration({ ...OPTS, [setting]: value }),
      new RegExp(`${setting} cannot be empty`),
      `${setting}: ${JSON.stringify(value)}`,
    );
  }

  const p = writeFixtureConfig();
  const before = readFileSync(p, "utf8");
  const r = runApply(p, ["--roster", '/tmp/a";echo pwned;.md']);
  assert.equal(r.status, 1);
  assert.ok(r.stderr.includes("roster cannot be empty"), r.stderr);
  assert.equal(readFileSync(p, "utf8"), before, "a refused run must not touch the file");
});

test("a node path with a space, or one the shell would not read literally, is quoted and the hook command still runs", { skip: process.platform === "win32" }, () => {
  // Shaped like an nvm install under a home folder with a space in its name.
  const spaced = join(tmpdir(), "some one", ".nvm", "versions", "node", "v22.0.0", "bin", "node");
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    assert.ok(buildRegistration({ ...OPTS, node: spaced }).hooks[event].command.includes(` "${spaced}" "`), `${event}: a node path with a space is quoted`);
    assert.ok(buildRegistration({ ...OPTS, node: "/opt/a&b(node)/bin/node" }).hooks[event].command.includes(` "/opt/a&b(node)/bin/node" "`), `${event}: a node path with a shell metacharacter is quoted`);
  }
  assert.ok(buildRegistration({ ...OPTS, node: "/usr/local/bin/node" }).hooks.SessionStart.command.includes(" /usr/local/bin/node \""), "a path the shell reads literally stays bare, as registered before");

  // Run the generated command under a real shell, with a stand-in node in a
  // folder whose name has a space. The stand-in prints its arguments.
  const dir = join(mkdtempSync(join(tmpdir(), "crew-router-spaced-")), "node dir");
  mkdirSync(dir);
  const standIn = join(dir, "node");
  writeFileSync(standIn, '#!/bin/sh\nprintf "%s\\n" "$@"\n');
  chmodSync(standIn, 0o755);
  const r = buildRegistration({ ...OPTS, node: standIn });
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    const run = spawnSync("sh", ["-c", r.hooks[event].command], { encoding: "utf8" });
    assert.equal(run.status, 0, `${event}: ${run.stderr}`);
    assert.equal(run.stdout, `${r.files.hookMjs}\n${event}\n`, `${event}: node receives the hook path and the event as two arguments`);
  }
});

test("no beacon is registered unless one is named", () => {
  const p = writeFixtureConfig();
  const r = runApply(p, [], ["--state-root", OPTS.stateRoot, "--no-roster"]);
  assert.equal(r.status, 0, r.stderr);
  const after = JSON.parse(readFileSync(p, "utf8"));
  assert.equal(Object.hasOwn(after.mcp.servers["crew-router"].env, "CREW_ROUTER_BEACON_SESSIONS"), false);
  for (const event of ["SessionStart", "UserPromptSubmit"]) {
    assert.equal(JSON.stringify(after.hooks.events[event]).includes("CREW_ROUTER_BEACON_SESSIONS"), false, `${event}: no beacon in the hook command`);
  }
});

test("a directory named node on PATH is skipped", { skip: process.platform === "win32" }, () => {
  const base = mkdtempSync(join(tmpdir(), "crew-router-nodedir-"));
  mkdirSync(join(base, "node"));
  assert.equal(nodeOnPath({ PATH: base }), process.execPath);
});

test("the safeguard also covers a config holding only the relay's hooks, and a custom beacon", () => {
  const dir = mkdtempSync(join(tmpdir(), "crew-router-safeguard-"));
  const roster = join(dir, "roster.md");
  const beacon = join(dir, "beacon");
  mkdirSync(beacon);
  writeFileSync(roster, "# Crew roster: fixture\n");

  // The relay's hooks but no server entry: the roster in them is still live.
  const live = buildRegistration({ ...OPTS, roster });
  const hooksOnly = writeFixtureConfig((cfg) => {
    cfg.hooks.events.UserPromptSubmit = [
      { hooks: [{ type: "command", command: live.hooks.UserPromptSubmit.command, timeout: 10 }] },
    ];
  });
  const before = readFileSync(hooksOnly, "utf8");
  const refused = runApply(hooksOnly, [], ["--state-root", OPTS.stateRoot, "--no-beacon"]);
  assert.equal(refused.status, 1, refused.stderr);
  assert.ok(refused.stderr.includes("CREW_ROUTER_ROSTER"), refused.stderr);
  assert.equal(readFileSync(hooksOnly, "utf8"), before, "a refused run must not touch the file");

  // A custom beacon in the server entry is not swapped for another one without a flag.
  const custom = buildRegistration({ ...OPTS, beacon });
  const withCustom = writeFixtureConfig((cfg) => {
    cfg.mcp.servers["crew-router"] = custom.mcpServerEntry;
  });
  const untouched = readFileSync(withCustom, "utf8");
  const swapRefused = runApply(withCustom, ["--no-roster"], ["--state-root", OPTS.stateRoot]);
  assert.equal(swapRefused.status, 1, swapRefused.stderr);
  assert.ok(swapRefused.stderr.includes("CREW_ROUTER_BEACON_SESSIONS"), swapRefused.stderr);
  assert.equal(readFileSync(withCustom, "utf8"), untouched, "a refused run must not touch the file");

  // Named explicitly, the same beacon is kept.
  const kept = runApply(withCustom, ["--no-roster", "--beacon", beacon], ["--state-root", OPTS.stateRoot]);
  assert.equal(kept.status, 0, kept.stderr);
  assert.ok(!kept.stdout.includes("stale relay entry will be replaced"), kept.stdout);
  assert.deepEqual(JSON.parse(readFileSync(withCustom, "utf8")).mcp.servers["crew-router"], custom.mcpServerEntry);
});

test("registers into a config that has no hooks section or no mcp section", () => {
  const shapes = [
    ["empty object", {}],
    ["mcp only, no hooks key", { mcp: { servers: { Littlebird: { type: "http" } } } }],
    ["hooks only, no mcp key", { hooks: { enabled: true, events: { PreToolUse: [] } } }],
    ["neither key, other settings present", { plugins: { enabledPlugins: { "some-market": true } }, command: { disabled: {} } }],
    ["mcp with no servers key", { mcp: {} }],
    ["hooks with no events key", { hooks: { enabled: true } }],
  ];
  for (const [label, cfg] of shapes) {
    const dir = mkdtempSync(join(tmpdir(), "crew-router-shape-"));
    const p = join(dir, "config.json");
    writeFileSync(p, JSON.stringify(cfg, null, 2));
    const r = runApply(p);
    assert.equal(r.status, 0, `${label}: ${r.stderr}`);
    assert.ok(r.stdout.includes("unrelated settings preserved"), `${label}: ${r.stdout}`);
    const after = JSON.parse(readFileSync(p, "utf8"));

    assert.deepEqual(after.mcp.servers["crew-router"], registration().mcpServerEntry, label);
    const flat = (groups) => (groups || []).flatMap((g) => g.hooks || []);
    for (const event of ["SessionStart", "UserPromptSubmit"]) {
      const relayHooks = flat(after.hooks.events[event]).filter((h) => h.command.includes("/crew-router/src/hook.mjs"));
      assert.equal(relayHooks.length, 1, `${label}: one relay hook on ${event}`);
    }
    assert.equal(after.hooks.enabled, true, label);

    // Everything the user already had is still there.
    for (const [key, value] of Object.entries(cfg)) {
      if (key !== "mcp" && key !== "hooks") assert.deepEqual(after[key], value, `${label}: ${key} preserved`);
    }
    if (cfg.mcp?.servers) {
      const others = Object.fromEntries(Object.entries(after.mcp.servers).filter(([name]) => name !== "crew-router"));
      assert.deepEqual(others, cfg.mcp.servers, `${label}: other servers preserved`);
    }
    if (cfg.hooks?.events) {
      for (const [event, groups] of Object.entries(cfg.hooks.events)) {
        if (event === "SessionStart" || event === "UserPromptSubmit") continue;
        assert.deepEqual(after.hooks.events[event], groups, `${label}: ${event} hooks preserved`);
      }
    }

    const again = runApply(p);
    assert.equal(again.status, 0, `${label}: ${again.stderr}`);
    assert.ok(again.stdout.includes("no change needed"), `${label}: second run`);
  }
});
