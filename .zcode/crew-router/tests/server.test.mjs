import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { Client, makeFixture, SESS_A, SESS_UNKNOWN, quietFor } from "./helpers.mjs";

function routeArgs(overrides = {}) {
  return {
    targetRole: "MURPH",
    sender: "COOP",
    kind: "progress",
    text: "steady progress on the relay",
    idempotencyKey: "server-test-0001",
    ...overrides,
  };
}

test("initialize negotiates the client's supported protocol version", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  const r = await c.request("initialize", {
    protocolVersion: "2025-06-18",
    capabilities: {},
    clientInfo: { name: "test", version: "0" },
  });
  assert.equal(r.jsonrpc, "2.0");
  assert.equal(r.result.protocolVersion, "2025-06-18");
  assert.ok(r.result.capabilities.tools);
  assert.equal(r.result.serverInfo.name, "crew-router");
  const code = await c.stop();
  assert.equal(code, 0);
});

test("initialize falls back to the server default for an unknown version", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  const r = await c.request("initialize", { protocolVersion: "1999-01-01", capabilities: {} });
  assert.equal(r.result.protocolVersion, "2025-06-18");
  await c.stop();
});

test("tools/list exposes one honest route tool", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.request("tools/list", {});
  assert.equal(r.result.tools.length, 2);
  const tool = r.result.tools.find((candidate) => candidate.name === "route");
  assert.equal(tool.name, "route");
  assert.equal(tool.annotations.readOnlyHint, false);
  assert.equal(tool.annotations.destructiveHint, false);
  assert.ok(tool.inputSchema.required.includes("idempotencyKey"));
  assert.ok(tool.inputSchema.anyOf.length >= 2);
  assert.ok(tool.inputSchema.properties.targetRole.enum.includes("MURPH"));
  assert.ok(tool.inputSchema.properties.targetSessionId.pattern.startsWith("^sess_"));
  assert.ok(tool.description.includes("ALL communication"));
  assert.ok(tool.description.includes("cannot interrupt a running model turn"));
  assert.ok(tool.inputSchema.properties.kind.enum.includes("gate"));
  assert.ok(tool.inputSchema.properties.kind.enum.includes("interruption"));
  assert.ok(tool.description.includes("same idempotencyKey"));
  assert.ok(tool.description.includes("Side effects"));
  const keepaliveTool = r.result.tools.find((candidate) => candidate.name === "keepalive");
  assert.ok(keepaliveTool);
  assert.ok(keepaliveTool.description.includes("NO mailbox messages"));
  assert.ok(keepaliveTool.description.includes("hostControlUnavailable"));
  assert.equal(keepaliveTool.inputSchema.additionalProperties, false);
  assert.equal(keepaliveTool.inputSchema.properties.allCrew.const, true);
  await c.stop();
});

test("tools/call routes a crew message to the exact roster-claimed session", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.callRoute(routeArgs());
  assert.equal(r.error, undefined);
  assert.equal(r.result.isError, undefined);
  assert.equal(r.result.structuredContent.ok, true);
  assert.equal(r.result.structuredContent.via, "role");
  assert.equal(r.result.structuredContent.message.target, SESS_A);
  assert.equal(r.result.structuredContent.message.status, "pending");
  const dir = join(f.stateRoot, "messages");
  const files = readdirSync(dir);
  assert.equal(files.length, 1);
  const stored = JSON.parse(readFileSync(join(dir, files[0]), "utf8"));
  assert.equal(stored.sender, "COOP");
  assert.equal(stored.kind, "progress");
  assert.equal(stored.text, "steady progress on the relay");
  assert.equal(stored.target, SESS_A);
  await c.stop();
});

test("retrying the same key and payload replays the original receipt without a second write", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const first = await c.callRoute(routeArgs());
  const second = await c.callRoute(routeArgs());
  assert.equal(second.result.structuredContent.ok, true);
  assert.equal(second.result.structuredContent.duplicate, true);
  assert.equal(second.result.structuredContent.message.id, first.result.structuredContent.message.id);
  assert.equal(second.result.structuredContent.message.createdAt, first.result.structuredContent.message.createdAt);
  assert.equal(readdirSync(join(f.stateRoot, "messages")).length, 1);
  await c.stop();
});

test("the same key with a changed payload is an explicit conflict", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  await c.callRoute(routeArgs());
  const r = await c.callRoute(routeArgs({ text: "different payload same key" }));
  assert.equal(r.error, undefined);
  assert.equal(r.result.isError, true);
  assert.equal(r.result.structuredContent.error.code, "conflict");
  assert.equal(readdirSync(join(f.stateRoot, "messages")).length, 1);
  await c.stop();
});

test("a malformed line gets -32700 and the server keeps serving", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  c.writeRaw("{this is not json");
  await quietFor(200);
  const last = JSON.parse(c.rawLines[c.rawLines.length - 1]);
  assert.equal(last.error.code, -32700);
  assert.equal(last.id, null);
  const r = await c.request("ping", {});
  assert.deepEqual(r.result, {});
  await c.stop();
});

test("a JSON null line is invalid request -32600", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  c.writeRaw("null");
  await quietFor(200);
  const last = JSON.parse(c.rawLines[c.rawLines.length - 1]);
  assert.equal(last.error.code, -32600);
  await c.stop();
});

test("unknown methods get -32601 and notifications stay silent on stdout", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  const r = await c.request("no/such/method", {});
  assert.equal(r.error.code, -32601);
  const before = c.lineCount();
  c.writeRaw(JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }));
  await quietFor(250);
  assert.equal(c.lineCount(), before);
  await c.stop();
});

test("schema violations and unknown tools answer -32602", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const badArgs = await c.callRoute({ sender: "COOP" });
  assert.equal(badArgs.error.code, -32602);
  assert.ok(badArgs.error.message.includes("exactly one of targetRole or targetSessionId"));
  const wrongTool = await c.request("tools/call", { name: "bogus", arguments: {} });
  assert.equal(wrongTool.error.code, -32602);
  const unknownKind = await c.callRoute(routeArgs({ kind: "not-a-real-kind" }));
  assert.equal(unknownKind.error.code, -32602);
  await c.stop();
});

test("routing to an unverified session is a tool error, never a protocol error", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.callRoute(routeArgs({ targetRole: undefined, targetSessionId: SESS_UNKNOWN }));
  assert.equal(r.error, undefined);
  assert.equal(r.result.isError, true);
  assert.equal(r.result.structuredContent.ok, false);
  assert.equal(r.result.structuredContent.error.code, "unknownTargetSession");
  await c.stop();
});

test("registry-verified sessions and direct session targeting work end to end", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.callRoute(routeArgs({ targetRole: undefined, targetSessionId: SESS_A }));
  assert.equal(r.result.structuredContent.message.target, SESS_A);
  assert.equal(r.result.structuredContent.via, "session");
  await c.stop();
});

test("keepalive reports the real unavailable host boundary without touching mailboxes", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.request("tools/call", { name: "keepalive", arguments: { allCrew: true } });
  assert.equal(r.error, undefined);
  assert.equal(r.result.structuredContent.ok, true);
  assert.equal(r.result.structuredContent.observations.length, 2);
  for (const observation of r.result.structuredContent.observations) {
    assert.equal(observation.state, "hostControlUnavailable");
    assert.equal(observation.wakeAttempted, false);
    assert.equal(observation.wakeSucceeded, false);
    assert.equal(observation.evidenceCode, "noLocalHostAdapter");
    assert.ok(observation.observedAt);
  }
  const health = JSON.parse(readFileSync(join(f.stateRoot, "health", "keepalive.json"), "utf8"));
  assert.equal(health.results.length, 2);
  assert.equal(existsSync(join(f.stateRoot, "messages")), false, "keepalive never creates a mailbox");
  await c.stop();
});

test("stdin close shuts the server down cleanly with no trailing stdout", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const code = await c.stop();
  assert.equal(code, 0);
  for (const line of c.rawLines) {
    assert.doesNotThrow(() => JSON.parse(line), `stdout must only contain JSON lines: ${line}`);
  }
  assert.ok(c.stderr.length > 0, "logs belong on stderr");
});

test("every startup line on stdout is JSON: no unexpected stdout noise", async () => {
  const f = makeFixture();
  const c = Client.start(f.env);
  await c.quietlyInit();
  const r = await c.callRoute(routeArgs({ idempotencyKey: "noise-check-0001" }));
  assert.equal(r.result.structuredContent.ok, true);
  await c.stop();
  for (const line of c.rawLines) {
    assert.doesNotThrow(() => JSON.parse(line), `non-JSON stdout: ${line}`);
  }
});
