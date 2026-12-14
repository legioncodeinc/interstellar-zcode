import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  DomainError,
  countMessages,
  listPendingFor,
  loadConfig,
  markDelivered,
  registerSession,
  route,
  sha256,
  validateRouteArgs,
} from "../src/store.mjs";
import { KINDS, LIMITS } from "../src/constants.mjs";
import { makeFixture, SESS_A, SESS_B, SESS_UNKNOWN, SESS_REGISTRY_ONLY } from "./helpers.mjs";

const cfgOf = (f) => loadConfig(f.env);

async function assertDomainError(code, fn) {
  try {
    await fn();
  } catch (e) {
    assert.ok(e instanceof DomainError, `expected DomainError ${code}, got ${e}`);
    assert.equal(e.code, code);
    return e;
  }
  assert.fail(`expected DomainError ${code}, nothing threw`);
}

test("argument validation rejects pointers, oversized text, unknown kinds and bad keys", () => {
  const base = { targetSessionId: "sess_good-session", sender: "COOP", kind: "progress", text: "x", idempotencyKey: "abcdef12" };
  const cases = [
    [{ ...base, targetSessionId: "../../etc/passwd" }, "targetSessionId"],
    [{ ...base, targetSessionId: "sess/../escape" }, "targetSessionId"],
    [{ ...base, text: "x".repeat(4001) }, "text"],
    [{ ...base, kind: "GATE" }, "kind"],
    [{ ...base, kind: "not-a-real-kind" }, "kind"],
    [{ ...base, idempotencyKey: "short" }, "idempotencyKey"],
    [{ ...base, idempotencyKey: "has spaces in it 1234" }, "idempotencyKey"],
    [{ ...base, sender: "ROLE THAT SPACES" }, "sender"],
    [{ ...base, extraField: "no" }, "unknown argument"],
    [{ sender: "COOP", kind: "progress", text: "x", idempotencyKey: "abcdef12" }, "exactly one of targetRole or targetSessionId"],
    [{ targetRole: "TARS", targetSessionId: "sess_good-session", sender: "COOP", kind: "progress", text: "x", idempotencyKey: "abcdef12" }, "exactly one of targetRole or targetSessionId"],
  ];
  for (const [args, expected] of cases) {
    const { errors } = validateRouteArgs(args);
    assert.ok(errors.some((e) => e.includes(expected)), `case ${JSON.stringify(args)} expected an error mentioning ${expected}, got ${errors}`);
  }
  const ok = validateRouteArgs({ ...base, text: "x".repeat(4000) });
  assert.equal(ok.errors.length, 0);
  for (const kind of KINDS) {
    assert.equal(validateRouteArgs({ ...base, kind }).errors.length, 0, `${kind} must be accepted`);
  }
});

test("targetRole resolves through the roster to the exact claimed session", () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  const out = route(cfg, { targetRole: "TARS", sender: "CASE", kind: "notice", text: "hello TARS", idempotencyKey: "roster-key-0001" });
  assert.equal(out.message.target, SESS_B);
  assert.equal(out.via, "role");
});

test("unverified sessions and unclaimed roles are honest domain errors", async () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  await assertDomainError("unknownTargetSession", () =>
    route(cfg, { targetSessionId: SESS_UNKNOWN, sender: "COOP", kind: "progress", text: "x", idempotencyKey: "unknown-0001" }));
  await assertDomainError("roleNotClaimed", () =>
    route(cfg, { targetRole: "LADY", sender: "COOP", kind: "progress", text: "x", idempotencyKey: "lady-key-00001" }));
  const cfgNoRoster = loadConfig({ ...f.env, CREW_ROUTER_ROSTER: join(f.base, "missing-roster.md") });
  await assertDomainError("roleNotClaimed", () =>
    route(cfgNoRoster, { targetRole: "TARS", sender: "COOP", kind: "progress", text: "x", idempotencyKey: "roster-00001" }));
});

test("a session registered by the relay's own hook becomes a verified target", () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  registerSession(cfg, { sessionId: SESS_REGISTRY_ONLY, event: "SessionStart", cwd: "/tmp/ws-b" });
  const out = route(cfg, { targetSessionId: SESS_REGISTRY_ONLY, sender: "COOP", kind: "progress", text: "registry verified", idempotencyKey: "reg-key-000001" });
  assert.equal(out.message.target, SESS_REGISTRY_ONLY);
});

test("exact-recipient isolation: routed mail is pending only for its one target", () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  route(cfg, { targetRole: "MURPH", sender: "CASE", kind: "progress", text: "only for A", idempotencyKey: "iso-key-000001" });
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 1);
  assert.equal(listPendingFor(cfg, SESS_B).pending.length, 0);
  assert.equal(listPendingFor(cfg, SESS_REGISTRY_ONLY).pending.length, 0);
});

test("conflict is global per idempotencyKey, across senders and targets", async () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  const first = route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "one", idempotencyKey: "shared-key-0001" });
  const replay = route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "one", idempotencyKey: "shared-key-0001" });
  assert.equal(replay.duplicate, true);
  assert.equal(replay.message.id, first.message.id);
  await assertDomainError("conflict", () =>
    route(cfg, { targetRole: "TARS", sender: "CASE", kind: "progress", text: "one", idempotencyKey: "shared-key-0001" }));
  const still = listPendingFor(cfg, SESS_B);
  assert.equal(still.pending.length, 0, "conflicting write must not leak into another mailbox");
});

test("mailbox caps reserve bounded interruption capacity per target", async () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  for (let i = 0; i < LIMITS.maxPendingPerTarget; i += 1) {
    route(cfg, {
      targetRole: "MURPH",
      sender: "MOON",
      kind: "progress",
      text: `bulk ${i}`,
      idempotencyKey: `bulk-key-${String(i).padStart(6, "0")}`,
    });
  }
  await assertDomainError("mailboxFull", () =>
    route(cfg, { targetRole: "MURPH", sender: "MOON", kind: "progress", text: "over cap", idempotencyKey: "over-cap-000001" }));

  for (let i = 0; i < LIMITS.interruptionReservePerTarget; i += 1) {
    route(cfg, {
      targetRole: "MURPH",
      sender: "TARS",
      kind: "interruption",
      text: `STOP ${i}`,
      idempotencyKey: `urgent-key-${String(i).padStart(6, "0")}`,
    });
  }
  const { pending } = listPendingFor(cfg, SESS_A);
  assert.equal(pending.length, LIMITS.maxPendingPerTarget + LIMITS.interruptionReservePerTarget);
  assert.equal(pending[0].kind, "interruption", "urgent mail remains first at capacity");
  await assertDomainError("mailboxFull", () =>
    route(cfg, { targetRole: "MURPH", sender: "TARS", kind: "interruption", text: "reserve exhausted", idempotencyKey: "urgent-cap-000001" }));
});

test("routine traffic cannot consume the bounded global interruption reserve", async () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "seed store", idempotencyKey: "global-seed-0001" });
  for (let i = 1; i < LIMITS.maxMessagesDir; i += 1) {
    writeFileSync(join(f.stateRoot, "messages", `global-pad-${String(i).padStart(6, "0")}.json`), "{}");
  }
  assert.equal(countMessages(cfg), LIMITS.maxMessagesDir);
  await assertDomainError("storeFull", () =>
    route(cfg, { targetRole: "TARS", sender: "COOP", kind: "progress", text: "routine over cap", idempotencyKey: "shared-key-9101" }));

  route(cfg, { targetRole: "TARS", sender: "TARS", kind: "interruption", text: "STOP still fits", idempotencyKey: "shared-key-9102" });
  assert.equal(countMessages(cfg), LIMITS.maxMessagesDir + 1);
  for (let i = 1; i < LIMITS.interruptionReserveGlobal; i += 1) {
    writeFileSync(join(f.stateRoot, "messages", `urgent-pad-${String(i).padStart(6, "0")}.json`), "{}");
  }
  assert.equal(countMessages(cfg), LIMITS.maxMessagesDir + LIMITS.interruptionReserveGlobal);
  await assertDomainError("storeFull", () =>
    route(cfg, { targetRole: "TARS", sender: "TARS", kind: "interruption", text: "global reserve exhausted", idempotencyKey: "shared-key-9103" }));
});

test("delivered state is durable and specific: status flips, createdAt preserved", () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  const out = route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "deliver me", idempotencyKey: "deliver-key-001" });
  const updated = markDelivered(cfg, out.message);
  assert.equal(updated.status, "delivered");
  assert.equal(updated.createdAt, out.message.createdAt);
  assert.equal(updated.text, out.message.text);
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0, "delivered mail leaves the pending set");
});

test("symlinked mailbox entries are rejected on both write and read paths", async () => {
  const f = makeFixture();
  const cfg = cfgOf(f);
  const seed = route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "legit", idempotencyKey: "legit-key-00001" });
  assert.equal(seed.message.status, "pending");

  const hostileKey = "hostile-key-0001";
  const hostilePath = join(f.stateRoot, "messages", `${sha256(hostileKey)}.json`);
  const outsideDir = join(f.base, "outside");
  mkdirSync(outsideDir, { recursive: true });
  writeFileSync(join(outsideDir, "payload.json"), JSON.stringify({ id: "msg-fake", payloadHash: "x" }), { mode: 0o600 });

  // Write path: the message file slot for this key is a symlink.
  symlinkSync("outside/payload.json", hostilePath);

  await assertDomainError("symlinkRejected", () =>
    route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "poison", idempotencyKey: hostileKey }));

  // Read path: an existing slot that is a symlink must not be followed even for a replay.
  await assertDomainError("symlinkRejected", () =>
    route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "poison", idempotencyKey: hostileKey }));

  // A symlinked state-root messages dir is rejected too.
  const sideRoot = join(f.base, "side");
  const altCfg = loadConfig({ ...f.env, CREW_ROUTER_STATE_ROOT: sideRoot });
  mkdirSync(sideRoot, { recursive: true });
  writeFileSync(join(sideRoot, "sentinel.json"), "{}");
  symlinkSync("sentinel.json", join(sideRoot, "messages"));
  await assertDomainError("symlinkRejected", () =>
    route(altCfg, { targetSessionId: SESS_A, sender: "COOP", kind: "progress", text: "poison", idempotencyKey: "poison-key-0001" }));
});

test("conflicting duplicate role claims are rejected; consistent duplicates are not", async () => {
  const f = makeFixture();
  const headerRows = [
    "# Crew roster: fixture",
    "",
    "| Role | Runs as | Session or agent id | Hook session id | State |",
    "|---|---|---|---|---|",
  ];
  const ambiguousRoster = join(f.base, "roster-ambiguous.md");
  writeFileSync(
    ambiguousRoster,
    [
      ...headerRows,
      `| MURPH | session | ${SESS_A} | ${SESS_A} | ACTIVE |`,
      `| MURPH | session | ${SESS_B} | ${SESS_B} | ACTIVE |`,
      "",
    ].join("\n"),
  );
  const cfgAmbiguous = loadConfig({ ...f.env, CREW_ROUTER_ROSTER: ambiguousRoster });
  await assertDomainError("roleClaimAmbiguous", () =>
    route(cfgAmbiguous, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "which one", idempotencyKey: "amb-key-000001" }));
  const direct = route(cfgAmbiguous, { targetSessionId: SESS_B, sender: "COOP", kind: "progress", text: "by exact id", idempotencyKey: "amb-key-000002" });
  assert.equal(direct.message.target, SESS_B, "direct session targeting still works for a claimed id");

  const consistentRoster = join(f.base, "roster-consistent.md");
  writeFileSync(
    consistentRoster,
    [
      ...headerRows,
      `| TARS | session | ${SESS_B} | ${SESS_B} | ACTIVE |`,
      `| TARS | session | ${SESS_B} | ${SESS_B} | ACTIVE |`,
      "",
    ].join("\n"),
  );
  const cfgConsistent = loadConfig({ ...f.env, CREW_ROUTER_ROSTER: consistentRoster });
  const out = route(cfgConsistent, { targetRole: "TARS", sender: "COOP", kind: "progress", text: "same id twice is not ambiguity", idempotencyKey: "amb-key-000003" });
  assert.equal(out.message.target, SESS_B);
});
