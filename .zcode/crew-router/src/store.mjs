// crew-router state store and routing rules.
// Node built-ins only. All durable state lives under CREW_ROUTER_STATE_ROOT,
// outside the product repository. Nothing here opens a network socket.

import { createHash } from "node:crypto";
import {
  existsSync,
  lstatSync,
  mkdirSync,
  openSync,
  closeSync,
  fsyncSync,
  readdirSync,
  readFileSync,
  renameSync,
  statSync,
  unlinkSync,
  writeSync,
} from "node:fs";
import { basename, dirname, join, resolve, sep } from "node:path";
import { CREW_ROLES, KINDS, LIMITS, PRIORITY_KINDS, SESSION_ID_RE, SENDER_RE, KEY_RE } from "./constants.mjs";

// Domain failure: returned to the caller as an honest tool error, never as a JSON-RPC protocol error.
export class DomainError extends Error {
  constructor(code, message) {
    super(message);
    this.code = code;
  }
}

export function sha256(text) {
  return createHash("sha256").update(String(text), "utf8").digest("hex");
}

export function loadConfig(env) {
  const rawRoot = env.CREW_ROUTER_STATE_ROOT;
  if (typeof rawRoot !== "string" || rawRoot === "" || !rawRoot.startsWith("/")) {
    throw new Error("CREW_ROUTER_STATE_ROOT must be an absolute path");
  }
  const stateRoot = resolve(rawRoot);
  try {
    if (lstatSync(stateRoot).isSymbolicLink()) {
      throw new Error(`state root is a symlink, refusing: ${stateRoot}`);
    }
  } catch (e) {
    if (e.code !== "ENOENT") throw e;
  }
  if (typeof env.CREW_ROUTER_ROSTER === "string" && !env.CREW_ROUTER_ROSTER.startsWith("/")) {
    throw new Error("CREW_ROUTER_ROSTER must be an absolute path when set");
  }
  if (
    typeof env.CREW_ROUTER_BEACON_SESSIONS === "string" &&
    !env.CREW_ROUTER_BEACON_SESSIONS.startsWith("/")
  ) {
    throw new Error("CREW_ROUTER_BEACON_SESSIONS must be an absolute path when set");
  }
  return {
    stateRoot,
    rosterPath: env.CREW_ROUTER_ROSTER || null,
    beaconDir: env.CREW_ROUTER_BEACON_SESSIONS || null,
    messagesDir: join(stateRoot, "messages"),
    sessionsDir: join(stateRoot, "sessions"),
    healthFile: join(stateRoot, "health", "keepalive.json"),
  };
}

export function ensureStateDirs(cfg) {
  for (const dir of [cfg.messagesDir, cfg.sessionsDir]) {
    assertNoSymlinks(cfg.stateRoot, dir);
  }
  mkdirSync(cfg.messagesDir, { recursive: true, mode: 0o700 });
  mkdirSync(cfg.sessionsDir, { recursive: true, mode: 0o700 });
}

// --- path guards -----------------------------------------------------------

function assertInside(root, target) {
  const r = resolve(root);
  const t = resolve(target);
  if (t !== r && !t.startsWith(r + sep)) {
    throw new DomainError("pathRejected", `path escapes state root: ${target}`);
  }
  return t;
}

// Reject any path whose existing components, from the state root down to the
// leaf inclusive, contain a symbolic link. Missing components are fine.
function assertNoSymlinks(root, target) {
  const r = resolve(root);
  let chain = [];
  let cur = assertInside(r, target);
  while (cur.startsWith(r) && cur !== r) {
    chain.push(cur);
    cur = dirname(cur);
  }
  for (const p of chain) {
    let st;
    try {
      st = lstatSync(p);
    } catch (e) {
      if (e.code === "ENOENT") continue;
      throw e;
    }
    if (st.isSymbolicLink()) {
      throw new DomainError("symlinkRejected", `refusing symlinked path component: ${p}`);
    }
  }
}

// --- atomic writes ---------------------------------------------------------

let atomicWriteSequence = 0;

export function atomicWriteJSON(cfg, path, value) {
  const target = assertInside(cfg.stateRoot, path);
  assertNoSymlinks(cfg.stateRoot, target);
  const dir = dirname(target);
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const base = basename(target);
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]+\.json$/.test(base)) {
    throw new DomainError("pathRejected", `unsafe file name: ${base}`);
  }
  const data = JSON.stringify(value);
  atomicWriteSequence += 1;
  const tmp = join(dir, `.${base}.${process.pid}.${Date.now()}.${atomicWriteSequence}.tmp`);
  const fd = openSync(tmp, "wx", 0o600);
  try {
    writeSync(fd, data, "utf8");
    fsyncSync(fd);
  } finally {
    closeSync(fd);
  }
  try {
    renameSync(tmp, target);
  } catch (e) {
    try {
      unlinkSync(tmp);
    } catch {
      /* best effort cleanup */
    }
    throw e;
  }
}

function readFileJSON(path) {
  return JSON.parse(readFileSync(path, "utf8"));
}

// --- target resolution -----------------------------------------------------

// Parse crew roster table rows like:
//   | MURPH | session | sess_86075697-b1cd-414e-bbe8-4e61657e5d1b | ... |
// Returns the singly-claimed roles separately from ambiguous ones: a role
// claimed by two different session ids is ambiguous and role routing refuses
// to guess between them. Consistent duplicate rows are not ambiguity.
export function parseRosterClaims(text) {
  const seen = {};
  for (const line of String(text).split("\n")) {
    if (!line.trim().startsWith("|")) continue;
    const cells = line.split("|").map((c) => c.trim());
    const role = cells[1];
    const sid = cells[3];
    if (CREW_ROLES.includes(role) && typeof sid === "string" && SESSION_ID_RE.test(sid)) {
      (seen[role] = seen[role] || []).push(sid);
    }
  }
  const claims = {};
  const ambiguous = {};
  for (const role of Object.keys(seen)) {
    const distinct = [...new Set(seen[role])];
    if (distinct.length === 1) claims[role] = distinct[0];
    else ambiguous[role] = distinct;
  }
  return { claims, ambiguous };
}

function rosterClaims(cfg) {
  if (!cfg.rosterPath || !existsSync(cfg.rosterPath)) return { claims: {}, ambiguous: {} };
  try {
    return parseRosterClaims(readFileSync(cfg.rosterPath, "utf8"));
  } catch {
    return { claims: {}, ambiguous: {} };
  }
}

// A session is a verified target when any of these local sources knows it:
// the relay's own session registry (written by our hook), the beacon
// heartbeat registry, or an explicit roster claim.
export function sessionIsKnown(cfg, sessionId) {
  if (existsSync(join(cfg.sessionsDir, `${sessionId}.json`))) return true;
  if (cfg.beaconDir && existsSync(cfg.beaconDir)) {
    const exact = join(cfg.beaconDir, `zcode-${sessionId}.json`);
    if (existsSync(exact)) return true;
    for (const name of readdirSync(cfg.beaconDir)) {
      if (name.endsWith(`-${sessionId}.json`)) return true;
    }
  }
  const { claims, ambiguous } = rosterClaims(cfg);
  for (const sid of Object.values(claims)) {
    if (sid === sessionId) return true;
  }
  for (const ids of Object.values(ambiguous)) {
    if (ids.includes(sessionId)) return true;
  }
  return false;
}

export function resolveTarget(cfg, args, now) {
  if (args.targetSessionId !== undefined) {
    if (!SESSION_ID_RE.test(args.targetSessionId)) {
      throw new DomainError("invalidTarget", "targetSessionId failed format validation");
    }
    if (!sessionIsKnown(cfg, args.targetSessionId)) {
      throw new DomainError(
        "unknownTargetSession",
        `no local session claim found for ${args.targetSessionId}; the target must be a live local ZCode session`,
      );
    }
    return { target: args.targetSessionId, via: "session" };
  }
  const { claims, ambiguous } = rosterClaims(cfg);
  if (ambiguous[args.targetRole]) {
    throw new DomainError(
      "roleClaimAmbiguous",
      `role ${args.targetRole} has ${ambiguous[args.targetRole].length} conflicting roster claims (${ambiguous[args.targetRole].join(", ")}); refusing to guess between them, route by exact session id or fix the roster`,
    );
  }
  const sid = claims[args.targetRole];
  if (!sid) {
    throw new DomainError(
      "roleNotClaimed",
      `role ${args.targetRole} has no verified session claim in the roster`,
    );
  }
  return { target: sid, via: "role" };
}

export function listCrewTargets(cfg) {
  const { claims, ambiguous } = rosterClaims(cfg);
  const roles = Object.keys(ambiguous);
  if (roles.length > 0) {
    throw new DomainError("roleClaimAmbiguous", `allCrew refuses ambiguous roster claims: ${roles.sort().join(", ")}`);
  }
  const targets = [...new Set(Object.values(claims))];
  if (targets.length > LIMITS.keepaliveMaxBatch) {
    throw new DomainError("batchTooLarge", `allCrew resolved ${targets.length} targets; limit ${LIMITS.keepaliveMaxBatch}`);
  }
  return targets.map((target) => ({ target, via: "allCrew" }));
}

// --- argument validation (schema layer, answers as JSON-RPC -32602) --------

export function validateRouteArgs(args) {
  const errors = [];
  const push = (m) => errors.push(m);
  if (args === null || typeof args !== "object" || Array.isArray(args)) {
    return { errors: ["arguments must be a JSON object"] };
  }
  const hasRole = args.targetRole !== undefined;
  const hasSession = args.targetSessionId !== undefined;
  if (hasRole === hasSession) {
    push("provide exactly one of targetRole or targetSessionId");
  }
  if (hasRole && (typeof args.targetRole !== "string" || !CREW_ROLES.includes(args.targetRole))) {
    push(`targetRole must be one of: ${CREW_ROLES.join(", ")}`);
  }
  if (hasSession && (typeof args.targetSessionId !== "string" || !SESSION_ID_RE.test(args.targetSessionId))) {
    push("targetSessionId must match sess_ followed by 8 to 128 alphanumeric or hyphen characters");
  }
  if (typeof args.sender !== "string" || !SENDER_RE.test(args.sender)) {
    push("sender must match ^[A-Za-z][A-Za-z0-9._-]{0,31}$");
  }
  if (typeof args.kind !== "string" || !KINDS.includes(args.kind)) {
    push(`kind must be one of: ${KINDS.join(", ")}`);
  }
  if (typeof args.text !== "string" || args.text.length < 1 || args.text.length > LIMITS.maxTextLength) {
    push(`text must be 1 to ${LIMITS.maxTextLength} characters`);
  }
  if (typeof args.idempotencyKey !== "string" || !KEY_RE.test(args.idempotencyKey)) {
    push("idempotencyKey must match ^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$");
  }
  const allowed = new Set(["targetRole", "targetSessionId", "sender", "kind", "text", "idempotencyKey"]);
  for (const key of Object.keys(args)) {
    if (!allowed.has(key)) push(`unknown argument: ${key}`);
  }
  return { errors };
}

// --- routing ---------------------------------------------------------------

export function payloadHashOf(target, sender, kind, text) {
  return sha256(JSON.stringify([target, sender, kind, text]));
}

export function listMessages(cfg) {
  if (!existsSync(cfg.messagesDir)) return { messages: [], corrupted: [] };
  const messages = [];
  const corrupted = [];
  let names;
  try {
    names = readdirSync(cfg.messagesDir);
  } catch (e) {
    return { messages: [], corrupted: [`${cfg.messagesDir}: ${e && e.code ? e.code : "unreadable"}`] };
  }
  for (const name of names) {
    if (!name.endsWith(".json")) continue;
    const path = join(cfg.messagesDir, name);
    let st;
    try {
      st = lstatSync(path);
    } catch {
      continue;
    }
    if (st.isSymbolicLink()) {
      corrupted.push(name);
      continue;
    }
    try {
      const msg = readFileJSON(path);
      if (msg && typeof msg === "object" && typeof msg.keyHash === "string") messages.push(msg);
      else corrupted.push(name);
    } catch {
      corrupted.push(name);
    }
  }
  return { messages, corrupted };
}

export function listPendingFor(cfg, target) {
  const { messages, corrupted } = listMessages(cfg);
  const pending = messages
    .filter((m) => m.target === target && m.status === "pending")
    .sort((a, b) => {
      const priority = Number(PRIORITY_KINDS.includes(b.kind)) - Number(PRIORITY_KINDS.includes(a.kind));
      if (priority !== 0) return priority;
      return a.createdAt === b.createdAt
        ? String(a.id).localeCompare(String(b.id))
        : String(a.createdAt).localeCompare(String(b.createdAt));
    });
  return { pending, corrupted };
}

export function countMessages(cfg) {
  try {
    if (!existsSync(cfg.messagesDir)) return 0;
    return readdirSync(cfg.messagesDir).filter((n) => n.endsWith(".json")).length;
  } catch {
    return 0;
  }
}

export function route(cfg, args, now = () => new Date()) {
  const { target, via } = resolveTarget(cfg, args, now);
  const keyHash = sha256(args.idempotencyKey);
  const payloadHash = payloadHashOf(target, args.sender, args.kind, args.text);
  ensureStateDirs(cfg);
  const messagePath = join(cfg.messagesDir, `${keyHash}.json`);

  if (existsSync(messagePath)) {
    let st = null;
    try {
      st = lstatSync(messagePath);
    } catch (e) {
      if (e.code !== "ENOENT") throw e;
    }
    if (st !== null && st.isSymbolicLink()) {
      throw new DomainError("symlinkRejected", `refusing symlinked mailbox entry: ${messagePath}`);
    }
    let existing;
    try {
      existing = readFileJSON(messagePath);
    } catch {
      throw new DomainError("storeCorrupt", `stored message for this key is unreadable: ${keyHash}`);
    }
    if (existing && existing.payloadHash === payloadHash) {
      return { ok: true, duplicate: true, via, message: existing };
    }
    throw new DomainError(
      "conflict",
      "idempotencyKey already used with a different payload; use a new key",
    );
  }

  const { pending } = listPendingFor(cfg, target);
  const isInterruption = args.kind === "interruption";
  const targetLimit = LIMITS.maxPendingPerTarget + (isInterruption ? LIMITS.interruptionReservePerTarget : 0);
  if (pending.length >= targetLimit) {
    throw new DomainError(
      "mailboxFull",
      `target mailbox already holds ${pending.length} pending messages (limit ${targetLimit} for ${args.kind})`,
    );
  }
  const totalLimit = LIMITS.maxMessagesDir + (isInterruption ? LIMITS.interruptionReserveGlobal : 0);
  if (countMessages(cfg) >= totalLimit) {
    throw new DomainError("storeFull", `message store at its limit of ${totalLimit} entries for ${args.kind}`);
  }
  const message = {
    id: `msg-${keyHash.slice(0, 20)}`,
    keyHash,
    payloadHash,
    target,
    sender: args.sender,
    kind: args.kind,
    text: args.text,
    createdAt: now().toISOString(),
    status: "pending",
    via,
  };
  atomicWriteJSON(cfg, messagePath, message);
  return { ok: true, duplicate: false, via, message };
}

export function markDelivered(cfg, message, at = () => new Date()) {
  const updated = {
    ...message,
    status: "delivered",
    deliveredAt: at().toISOString(),
  };
  atomicWriteJSON(cfg, join(cfg.messagesDir, `${message.keyHash}.json`), updated);
  return updated;
}

export function registerSession(cfg, { sessionId, event, cwd }) {
  if (!SESSION_ID_RE.test(sessionId)) {
    throw new DomainError("invalidSession", "session id failed format validation");
  }
  atomicWriteJSON(cfg, join(cfg.sessionsDir, `${sessionId}.json`), {
    sessionId,
    lastEvent: event,
    lastEventAt: new Date().toISOString(),
    cwd: typeof cwd === "string" && cwd.length <= 4096 ? cwd : null,
  });
}
