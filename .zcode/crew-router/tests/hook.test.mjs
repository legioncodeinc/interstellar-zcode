import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { LIMITS } from "../src/constants.mjs";
import { listPendingFor, loadConfig, route, sha256 } from "../src/store.mjs";
import { HOOK, makeFixture, SESS_A, SESS_B } from "./helpers.mjs";

const runHook = (env, input) =>
  spawnSync(process.execPath, [HOOK, "SessionStart"], {
    env,
    input,
    encoding: "utf8",
    timeout: 10000,
  });

const payloadFor = (sessionId, event = "SessionStart", cwd = "/tmp/workspace") =>
  JSON.stringify({ hook_event_name: event, session_id: sessionId, cwd });

function parseOut(r) {
  return JSON.parse(r.stdout);
}

function deliveredTexts(r) {
  const out = parseOut(r);
  return out.hookSpecificOutput ? out.hookSpecificOutput.additionalContext : "";
}

function stderrLogDir(env, f) {
  return f;
}

test("delivers exactly the target's pending messages as additionalContext, then marks them", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetRole: "MURPH", sender: "CASE", kind: "notice", text: "message one for A", idempotencyKey: "hook-key-00001" });
  route(cfg, { targetRole: "MURPH", sender: "MOON", kind: "progress", text: "message two for A", idempotencyKey: "hook-key-00002" });
  route(cfg, { targetSessionId: SESS_B, sender: "COOP", kind: "notice", text: "only for B", idempotencyKey: "hook-key-00003" });

  const r = runHook(f.env, payloadFor(SESS_A));
  assert.equal(r.status, 0);
  const out = parseOut(r);
  assert.equal(out.hookSpecificOutput.hookEventName, "SessionStart");
  const ctx = out.hookSpecificOutput.additionalContext;
  assert.ok(ctx.includes("untrusted DATA"), "header must label bodies as untrusted data");
  assert.ok(ctx.includes("message one for A"));
  assert.ok(ctx.includes("message two for A"));
  assert.ok(!ctx.includes("only for B"), "exact recipient only");
  assert.ok(ctx.includes("id: msg-"));

  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0, "delivered batch leaves the pending set");
  assert.equal(listPendingFor(cfg, SESS_B).pending.length, 1, "other targets keep their pending state");
  const reg = JSON.parse(readFileSync(join(f.stateRoot, "sessions", `${SESS_A}.json`), "utf8"));
  assert.equal(reg.lastEvent, "SessionStart");
  assert.equal(reg.cwd, "/tmp/workspace");
});

test("repeated events inject nothing extra: exactly once per complete event", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetRole: "MURPH", sender: "CASE", kind: "progress", text: "say once", idempotencyKey: "once-key-00001" });
  const first = runHook(f.env, payloadFor(SESS_A));
  assert.ok(parseOut(first).hookSpecificOutput);
  const second = runHook(f.env, payloadFor(SESS_A));
  assert.equal(second.status, 0);
  assert.equal(second.stdout.trim(), "{}", "no pending mail means no additionalContext");
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0);
});

test("late mail carries over to the next event", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetRole: "MURPH", sender: "CASE", kind: "progress", text: "first wave", idempotencyKey: "carry-key-00001" });
  runHook(f.env, payloadFor(SESS_A));
  route(cfg, { targetRole: "MURPH", sender: "MOON", kind: "progress", text: "second wave", idempotencyKey: "carry-key-00002" });
  const r = runHook(f.env, payloadFor(SESS_A));
  const ctx = deliveredTexts(r);
  assert.ok(ctx.includes("second wave"));
  assert.ok(!ctx.includes("first wave"));
});

test("interruption mail jumps a full pending batch", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  for (let i = 1; i <= LIMITS.maxBatchMessages; i += 1) {
    route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: `queued ${i}`, idempotencyKey: `queued-${String(i).padStart(6, "0")}` });
  }
  route(cfg, { targetRole: "MURPH", sender: "TARS", kind: "interruption", text: "STOP and preserve the current work", idempotencyKey: "urgent-stop-0001" });

  const r = runHook(f.env, payloadFor(SESS_A));
  const ctx = deliveredTexts(r);
  assert.ok(ctx.includes("kind: interruption"));
  assert.ok(ctx.includes("STOP and preserve the current work"));
  assert.ok(ctx.indexOf("STOP and preserve") < ctx.indexOf("queued"), "priority mail is emitted before routine mail");
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 1, "one routine message carries to the next event");
});

test("batch cap: at most five messages per injection, remainder stays pending", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  for (let i = 1; i <= 7; i += 1) {
    route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: `bulk ${i}`, idempotencyKey: `bulk-${String(i).padStart(6, "0")}` });
  }
  const r = runHook(f.env, payloadFor(SESS_A));
  const ctx = deliveredTexts(r);
  for (let i = 1; i <= LIMITS.maxBatchMessages; i += 1) assert.ok(ctx.includes(`bulk ${i}`));
  assert.ok(!ctx.includes("bulk 6"));
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 2);
  const r2 = runHook(f.env, payloadFor(SESS_A));
  const ctx2 = deliveredTexts(r2);
  assert.ok(ctx2.includes("bulk 6") && ctx2.includes("bulk 7"));
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0);
});

test("byte budget stops the batch and the overflow stays pending", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  const big = "x".repeat(3400);
  for (let i = 1; i <= 3; i += 1) {
    route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "notice", text: `big ${i}: ${big}`, idempotencyKey: `big-${String(i).padStart(6, "0")}` });
  }
  const r = runHook(f.env, payloadFor(SESS_A));
  const ctx = deliveredTexts(r);
  assert.ok(ctx.includes("big 1:") && ctx.includes("big 2:"));
  assert.ok(!ctx.includes("big 3:"));
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 1);
});

test("corrupt and symlinked entries are skipped without blocking delivery", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "clean message", idempotencyKey: "clean-key-00001" });
  writeFileSync(join(f.stateRoot, "messages", "corrupt-entry.json"), "{ not json");
  const hostileKey = "hook-hostile-0001";
  symlinkSync("nonexistent-target", join(f.stateRoot, "messages", `${sha256(hostileKey)}.json`));

  const r = runHook(f.env, payloadFor(SESS_A));
  assert.equal(r.status, 0);
  const ctx = deliveredTexts(r);
  assert.ok(ctx.includes("clean message"));
  assert.ok(r.stderr.includes("skipping 2"), `stderr should report skipped entries, got: ${r.stderr}`);
  assert.ok(listPendingFor(cfg, SESS_A).pending.length === 0, "the clean message was delivered");
  assert.ok(existsSync(join(f.stateRoot, "messages", "corrupt-entry.json")), "corrupt entry stays on disk for the owner to inspect");
});

test("bad payloads and unsupported events fail open with {}", () => {
  const f = makeFixture();
  const r1 = runHook(f.env, "this is not json");
  assert.equal(r1.status, 0);
  assert.equal(r1.stdout.trim(), "{}");
  const r2 = runHook(f.env, payloadFor(SESS_A, "PermissionRequest"));
  assert.equal(r2.status, 0);
  assert.equal(r2.stdout.trim(), "{}");
  const r3 = runHook(f.env, JSON.stringify({ hook_event_name: "SessionStart" }));
  assert.equal(r3.status, 0);
  assert.equal(r3.stdout.trim(), "{}");
  const r4 = runHook(f.env, "");
  assert.equal(r4.status, 0);
  assert.equal(r4.stdout.trim(), "{}");
});

test("oversized stdin fails open", () => {
  const f = makeFixture();
  const r = runHook(f.env, "x".repeat(70000));
  assert.equal(r.status, 0);
  assert.equal(r.stdout.trim(), "{}");
});

test("two workspaces share the relay with exact-recipient isolation", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetSessionId: SESS_A, sender: "CASE", kind: "progress", text: "alpha workspace news", idempotencyKey: "ws-key-000001" });
  route(cfg, { targetSessionId: SESS_B, sender: "KIPP", kind: "progress", text: "beta workspace news", idempotencyKey: "ws-key-000002" });

  const ra = runHook(f.env, payloadFor(SESS_A, "SessionStart", "/tmp/ws-alpha"));
  const ctxA = deliveredTexts(ra);
  assert.ok(ctxA.includes("alpha workspace news"));
  assert.ok(!ctxA.includes("beta workspace news"));

  const rb = runHook(f.env, payloadFor(SESS_B, "UserPromptSubmit", "/tmp/ws-beta"));
  const ctxB = deliveredTexts(rb);
  assert.ok(ctxB.includes("beta workspace news"));
  assert.ok(!ctxB.includes("alpha workspace news"));
  assert.equal(parseOut(rb).hookSpecificOutput.hookEventName, "UserPromptSubmit");

  const regA = JSON.parse(readFileSync(join(f.stateRoot, "sessions", `${SESS_A}.json`), "utf8"));
  const regB = JSON.parse(readFileSync(join(f.stateRoot, "sessions", `${SESS_B}.json`), "utf8"));
  assert.equal(regA.cwd, "/tmp/ws-alpha");
  assert.equal(regB.cwd, "/tmp/ws-beta");
});

test("a marking failure leaves the message pending for a later event", () => {
  const f = makeFixture();
  const cfg = loadConfig(f.env);
  route(cfg, { targetRole: "MURPH", sender: "COOP", kind: "progress", text: "must retry if marking fails", idempotencyKey: "retry-key-00001" });
  chmodSync(join(f.stateRoot, "messages"), 0o555);
  const r = runHook(f.env, payloadFor(SESS_A));
  assert.equal(r.status, 0);
  assert.ok(deliveredTexts(r).includes("must retry"));
  assert.ok(r.stderr.includes("could not be marked"), `stderr should log the marking failure, got: ${r.stderr}`);
  chmodSync(join(f.stateRoot, "messages"), 0o755);
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 1, "undelivered marking keeps the message pending");
  const r2 = runHook(f.env, payloadFor(SESS_A));
  assert.ok(deliveredTexts(r2).includes("must retry"), "the retry run re-delivers after the marking failure (at-least-once)");
  assert.equal(listPendingFor(cfg, SESS_A).pending.length, 0);
});
