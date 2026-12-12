import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, mkdtempSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { CONFIG_DIR, CREW_DIR } from "./helpers.mjs";

const APPLY = join(CREW_DIR, "config", "apply.mjs");
const REG = join(CONFIG_DIR, "registration.json");

const runApply = (configPath, extra = []) =>
  spawnSync(process.execPath, [APPLY, "--config", configPath, "--registration", REG, ...extra], {
    encoding: "utf8",
    timeout: 20000,
  });

function baseConfig() {
  return {
    plugins: { enabledPlugins: { "wasp-nest": true } },
    skills: { disabled: { "some-skill": true } },
    mcp: {
      servers: {
        Littlebird: { type: "http" },
        supabase: { type: "stdio", command: "/bin/node", args: ["-y", "supabase"], env: { SECRET: "tok_private" } },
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
  const reg = JSON.parse(readFileSync(REG, "utf8"));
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
  const reg = JSON.parse(readFileSync(REG, "utf8"));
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
  const reg = JSON.parse(readFileSync(REG, "utf8"));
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
  const reg = JSON.parse(readFileSync(REG, "utf8"));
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
  const reg = JSON.parse(readFileSync(REG, "utf8"));
  const lookalikes = [
    { ...reg.mcpServerEntry, env: { ...reg.mcpServerEntry.env, UNRELATED_TOKEN: "x" } },
    { ...reg.mcpServerEntry, args: [...reg.mcpServerEntry.args, "--extra"] },
    { ...reg.mcpServerEntry, command: "/bin/other" },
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
