import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { keepalive, validateKeepaliveArgs } from "../src/keepalive.mjs";
import { DomainError, listPendingFor, loadConfig } from "../src/store.mjs";
import { HOOK, makeFixture, SESS_A, SESS_B, SESS_UNKNOWN } from "./helpers.mjs";
import { CREW_ROLES } from "../src/constants.mjs";

const observedAt = "2026-12-14T00:00:00.000Z";
const fixtureConfig = () => {
  const fixture = makeFixture();
  return { fixture, cfg: loadConfig(fixture.env) };
};
const fakeOptions = (adapter, overrides = {}) => ({ adapter, now: () => observedAt, ...overrides });

async function assertKeepaliveDomainError(code, promise) {
  await assert.rejects(promise, (error) => {
    assert.ok(error instanceof DomainError);
    assert.equal(error.code, code);
    return true;
  });
}

test("keepalive validation accepts exactly one selector and rejects ambiguity and unknown fields", () => {
  assert.deepEqual(validateKeepaliveArgs({ targetRole: "TARS" }).errors, []);
  assert.deepEqual(validateKeepaliveArgs({ targetSessionId: SESS_A }).errors, []);
  assert.deepEqual(validateKeepaliveArgs({ allCrew: true }).errors, []);
  const invalid = [
    [{}, "exactly one"],
    [{ allCrew: false }, "allCrew must be true"],
    [{ allCrew: true, targetRole: "TARS" }, "exactly one"],
    [{ targetRole: "NOPE" }, "targetRole"],
    [{ targetSessionId: "../../tmp" }, "targetSessionId"],
    [{ allCrew: true, batchSize: 1000 }, "unknown argument"],
  ];
  for (const [args, expected] of invalid) {
    assert.ok(validateKeepaliveArgs(args).errors.some((error) => error.includes(expected)));
  }
});

test("exact role and exact session probes distinguish connected from ordinary idle", async () => {
  const { cfg } = fixtureConfig();
  const seen = [];
  const adapter = {
    async probe(sessionId) {
      seen.push(sessionId);
      return { state: seen.length === 1 ? "connected" : "ordinaryIdle" };
    },
    async wake() {
      throw new Error("idle targets must not wake");
    },
  };
  const role = await keepalive(cfg, { targetRole: "TARS" }, fakeOptions(adapter));
  const session = await keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions(adapter));
  assert.deepEqual(seen, [SESS_B, SESS_A]);
  assert.equal(role.results[0].state, "connected");
  assert.equal(role.results[0].wakeAttempted, false);
  assert.equal(session.results[0].state, "ordinaryIdle");
  assert.equal(session.results[0].observedAt, observedAt);
  assert.equal(session.results[0].evidenceCode, "probeOrdinaryIdle");
});

test("allCrew returns one bounded observation per exact roster session with failure isolation", async () => {
  const { cfg } = fixtureConfig();
  const adapter = {
    async probe(sessionId) {
      if (sessionId === SESS_A) throw new Error("sensitive backend detail");
      return { state: "ordinaryIdle" };
    },
  };
  const out = await keepalive(cfg, { allCrew: true }, fakeOptions(adapter));
  assert.equal(out.results.length, 2);
  const failed = out.results.find((result) => result.sessionId === SESS_A);
  const healthy = out.results.find((result) => result.sessionId === SESS_B);
  assert.equal(failed.state, "error");
  assert.equal(failed.evidenceCode, "probeError");
  assert.ok(!JSON.stringify(failed).includes("sensitive backend detail"), "adapter details never leak into evidence");
  assert.equal(healthy.state, "ordinaryIdle");
});

test("adapter-controlled evidence cannot enter observations or health storage", async () => {
  const { fixture, cfg } = fixtureConfig();
  const sentinel = "arbitrary-untrusted-adapter-sentinel";
  const adapter = {
    async probe() {
      return { state: "hostControlUnavailable", evidenceCode: sentinel, detail: sentinel };
    },
  };
  const out = await keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions(adapter));
  assert.equal(out.results[0].state, "hostControlUnavailable");
  assert.equal(out.results[0].evidenceCode, "hostControlUnavailable");
  const health = readFileSync(join(fixture.stateRoot, "health", "keepalive.json"), "utf8");
  assert.ok(!JSON.stringify(out).includes(sentinel), "MCP result excludes adapter evidence text");
  assert.ok(!health.includes(sentinel), "health JSON excludes adapter evidence text");
});

test("allCrew refuses ambiguous roster claims before any host call", async () => {
  const { fixture, cfg } = fixtureConfig();
  writeFileSync(
    fixture.rosterPath,
    [
      "| Role | Runs as | Session or agent id | Hook session id | State |",
      "|---|---|---|---|---|",
      `| MURPH | session | ${SESS_A} | ${SESS_A} | ACTIVE |`,
      `| MURPH | session | ${SESS_B} | ${SESS_B} | ACTIVE |`,
      "",
    ].join("\n"),
  );
  let probes = 0;
  const adapter = { async probe() { probes += 1; return { state: "connected" }; } };
  await assertKeepaliveDomainError("roleClaimAmbiguous", keepalive(cfg, { allCrew: true }, fakeOptions(adapter)));
  assert.equal(probes, 0);
});

test("a stale binding rebounds once through a fake host, then repeat calls only observe", async () => {
  const { fixture, cfg } = fixtureConfig();
  let probes = 0;
  let wakes = 0;
  const adapter = {
    async probe() {
      probes += 1;
      return { state: probes === 1 ? "staleBinding" : "ordinaryIdle" };
    },
    async wake() {
      wakes += 1;
      return { wakeSucceeded: true };
    },
  };
  const first = await keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions(adapter));
  const second = await keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions(adapter));
  assert.equal(first.results[0].state, "rebound", "fake adapter evidence only, not live host proof");
  assert.equal(first.results[0].wakeAttempted, true);
  assert.equal(first.results[0].wakeSucceeded, true);
  assert.equal(second.results[0].state, "ordinaryIdle");
  assert.equal(second.results[0].wakeAttempted, false);
  assert.equal(probes, 3);
  assert.equal(wakes, 1);
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0);
  assert.equal(existsSync(join(fixture.stateRoot, "messages")), false, "no mailbox namespace is created");
  assert.deepEqual(readdirSync(join(fixture.stateRoot, "health")), ["keepalive.json"], "one bounded diagnostic file");
  const hook = spawnSync(process.execPath, [HOOK, "SessionStart"], {
    env: fixture.env,
    input: JSON.stringify({ hook_event_name: "SessionStart", session_id: SESS_A, cwd: "/tmp/fixture" }),
    encoding: "utf8",
    timeout: 10000,
  });
  assert.equal(hook.status, 0);
  assert.equal(hook.stdout.trim(), "{}", "keepalive produces zero hook deliveries");
});

test("a rejected fake wake stays stale and never claims success", async () => {
  const { cfg } = fixtureConfig();
  const adapter = {
    async probe() { return { state: "staleBinding" }; },
    async wake() { return { wakeSucceeded: false }; },
  };
  const out = await keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions(adapter));
  assert.equal(out.results[0].state, "staleBinding");
  assert.equal(out.results[0].wakeAttempted, true);
  assert.equal(out.results[0].wakeSucceeded, false);
  assert.equal(out.results[0].evidenceCode, "wakeRejected");
});

test("a per-target probe timeout aborts that call and does not block the next target", async () => {
  const { cfg } = fixtureConfig();
  let aborted = false;
  const adapter = {
    async probe(sessionId, { signal }) {
      if (sessionId === SESS_B) return { state: "ordinaryIdle" };
      return new Promise((resolve) => {
        signal.addEventListener("abort", () => {
          aborted = true;
          resolve({ state: "connected" });
        }, { once: true });
      });
    },
  };
  const out = await keepalive(cfg, { allCrew: true }, fakeOptions(adapter, { targetTimeoutMs: 10, totalTimeoutMs: 1000 }));
  assert.equal(aborted, true, "timeouts pass an AbortSignal to the adapter");
  const timedOut = out.results.find((result) => result.sessionId === SESS_A);
  const healthy = out.results.find((result) => result.sessionId === SESS_B);
  assert.equal(timedOut.state, "error");
  assert.equal(timedOut.evidenceCode, "probeTimeout");
  assert.equal(healthy.state, "ordinaryIdle");
});

test("the total budget stops later probes and returns bounded per-target errors", async () => {
  const { cfg } = fixtureConfig();
  let probes = 0;
  const adapter = {
    async probe() {
      probes += 1;
      return new Promise(() => {});
    },
  };
  const out = await keepalive(cfg, { allCrew: true }, fakeOptions(adapter, { targetTimeoutMs: 1000, totalTimeoutMs: 10 }));
  assert.equal(probes, 1, "the second target is not called after the total deadline");
  assert.equal(out.results.length, 2);
  for (const result of out.results) {
    assert.equal(result.state, "error");
    assert.equal(result.evidenceCode, "totalTimeout");
  }
});

function batchRoster(roles) {
  return [
    "| Role | Runs as | Session or agent id | Hook session id | State |",
    "|---|---|---|---|---|",
    ...roles.map((role, index) => {
      const sessionId = `sess_batch-${String(index).padStart(8, "0")}`;
      return `| ${role} | session | ${sessionId} | ${sessionId} | ACTIVE |`;
    }),
    "",
  ].join("\n");
}

test("a maximum-size 10-target batch succeeds", async () => {
  const { fixture, cfg } = fixtureConfig();
  const roles = [...CREW_ROLES];
  writeFileSync(fixture.rosterPath, batchRoster(roles));
  let probes = 0;
  const adapter = { async probe() { probes += 1; return { state: "ordinaryIdle" }; } };
  const out = await keepalive(cfg, { allCrew: true }, fakeOptions(adapter));
  assert.equal(out.results.length, 10);
  assert.equal(probes, 10);
  assert.ok(out.results.every((result) => result.state === "ordinaryIdle"));
});

test("an oversized resolved roster fails before any adapter call", async () => {
  const { fixture, cfg } = fixtureConfig();
  CREW_ROLES.push("OVERFLOW");
  try {
    writeFileSync(fixture.rosterPath, batchRoster(CREW_ROLES));
    let probes = 0;
    const adapter = { async probe() { probes += 1; return { state: "connected" }; } };
    await assertKeepaliveDomainError("batchTooLarge", keepalive(cfg, { allCrew: true }, fakeOptions(adapter)));
    assert.equal(probes, 0);
  } finally {
    CREW_ROLES.pop();
  }
});

test("unknown targets fail before health or mailbox writes", async () => {
  const { fixture, cfg } = fixtureConfig();
  await assertKeepaliveDomainError("unknownTargetSession", keepalive(cfg, { targetSessionId: SESS_UNKNOWN }, fakeOptions({})));
  assert.equal(existsSync(join(fixture.stateRoot, "health")), false);
  assert.equal(existsSync(join(fixture.stateRoot, "messages")), false);
});

test("a symlinked health target is rejected without mailbox side effects", async () => {
  const { fixture, cfg } = fixtureConfig();
  mkdirSync(join(fixture.stateRoot, "health"), { recursive: true });
  writeFileSync(join(fixture.stateRoot, "health-target.json"), "{}");
  symlinkSync("../health-target.json", join(fixture.stateRoot, "health", "keepalive.json"));
  await assertKeepaliveDomainError("symlinkRejected", keepalive(cfg, { targetSessionId: SESS_A }, fakeOptions({})));
  assert.equal(existsSync(join(fixture.stateRoot, "messages")), false);
});

test("health output remains the bounded per-session result shape", async () => {
  const { fixture, cfg } = fixtureConfig();
  await keepalive(cfg, { allCrew: true }, fakeOptions({ async probe() { return { state: "connected" }; } }));
  const health = JSON.parse(readFileSync(join(fixture.stateRoot, "health", "keepalive.json"), "utf8"));
  assert.equal(health.schemaVersion, 1);
  assert.equal(health.results.length, 2);
  for (const result of health.results) {
    assert.deepEqual(Object.keys(result).sort(), ["evidenceCode", "observedAt", "sessionId", "state", "wakeAttempted", "wakeSucceeded"]);
  }
});
