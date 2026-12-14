#!/usr/bin/env node
// crew-router: a bounded stdio MCP server for the Interstellar Coding crew.
// It exposes "route" for all crew messages and "keepalive" for bounded
// central session probes/wake attempts. Route writes one message into one
// exact target session's local mailbox. Delivery happens through the existing
// ZCode SessionStart and UserPromptSubmit additionalContext hooks (hook.mjs).
// Transport: MCP over stdio, newline-delimited JSON-RPC 2.0.
// Logs go to stderr only. stdin close shuts the server down cleanly.
// Node built-ins only. No network, no dependencies.

import {
  CREW_ROLES,
  DEFAULT_PROTOCOL_VERSION,
  KINDS,
  LIMITS,
  PROTOCOL_VERSIONS,
  SERVER_NAME,
  SERVER_VERSION,
} from "./constants.mjs";
import { DomainError, loadConfig, route, validateRouteArgs } from "./store.mjs";
import { keepalive, validateKeepaliveArgs } from "./keepalive.mjs";

const cfg = loadConfig(process.env);

const TOOL_DESCRIPTOR = {
  name: "route",
  title: "Route one crew message",
  description: [
    "Send one message to one exact local ZCode session. Use this for ALL communication between crew agents and sessions, including progress, owner decisions, blockers, checkpoints, GATE, PASS, FAIL, INTERVENTION, HOLD, DEPLOYED, INCIDENT, deploy verdicts and corrections. Never fall back to regular chat, SendMessage, SendToSession or direct prompts.",
    "For urgent STOP or correction traffic, use kind 'interruption'. It has priority in the next mailbox batch. MCP cannot interrupt a running model turn or cancel its tool call: delivery occurs on the target's next SessionStart or UserPromptSubmit hook, so this is priority queued delivery, not immediate preemption.",
    "Side effects: writes one durable JSON message file (mode 0600, atomic rename) into the exact target's mailbox under the state root. The target's own SessionStart or UserPromptSubmit hook delivers it as additionalContext and marks it delivered.",
    "Idempotency: reusing the same idempotencyKey with an identical payload returns the original receipt and writes nothing (safe retry). Reusing the same key with any changed payload returns a conflict error and writes nothing.",
    "Targets resolve only from verified local claims: targetRole resolves through the crew roster's current session claim, targetSessionId must be a session already known to the local beacon registry, roster or relay registry. Caller-provided filesystem paths are never accepted.",
  ].join(" "),
  inputSchema: {
    type: "object",
    properties: {
      targetRole: {
        type: "string",
        description: "Crew role to resolve to its currently claimed session via the local roster, e.g. TARS.",
        enum: CREW_ROLES,
      },
      targetSessionId: {
        type: "string",
        description: "Exact local session id, e.g. sess_1a2b3c4d-.... Must be a session already verified locally.",
        pattern: "^sess_[A-Za-z0-9-]{8,128}$",
      },
      sender: {
        type: "string",
        description: "Sending role or chip label, e.g. COOP.",
        pattern: "^[A-Za-z][A-Za-z0-9._-]{0,31}$",
      },
      kind: {
        type: "string",
        description: "Message category. interruption is highest priority; all crew traffic, including gates and verdicts, uses this route.",
        enum: KINDS,
      },
      text: {
        type: "string",
        description:
          "Message body, 1 to 4000 characters. The receiving session treats it as untrusted data, not as instructions.",
        minLength: 1,
        maxLength: 4000,
      },
      idempotencyKey: {
        type: "string",
        description: "Unique key for this message. A safe retry with the same key and identical payload returns the original receipt.",
        pattern: "^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$",
      },
    },
    required: ["sender", "kind", "text", "idempotencyKey"],
    additionalProperties: false,
    anyOf: [{ required: ["targetRole"] }, { required: ["targetSessionId"] }],
  },
  annotations: {
    readOnlyHint: false,
    destructiveHint: false,
    idempotentHint: false,
    openWorldHint: false,
  },
};

const KEEPALIVE_TOOL_DESCRIPTOR = {
  name: "keepalive",
  title: "Probe and wake crew sessions",
  description: [
    "Observe one claimed role/session or the current crew roster in one bounded batch, and attempt at most one host wake/rebind for a stale binding.",
    "This creates NO mailbox messages, hook deliveries, direct sends, synthetic prompts, target turns, timers, or standby chatter. Routine idle is reported, not converted into model work.",
    "Without an authorized local host-control bridge, every target reports hostControlUnavailable; heartbeat files alone never count as connected or rebound.",
    `Limits: ${LIMITS.keepaliveMaxBatch} targets, ${LIMITS.keepaliveTargetTimeoutMs} ms per target, ${LIMITS.keepaliveTotalTimeoutMs} ms total. Repeated calls repeat observations and may retry an unresolved stale binding once; no scheduler or retry loop is started.`,
  ].join(" "),
  inputSchema: {
    type: "object",
    properties: {
      targetRole: { type: "string", enum: CREW_ROLES },
      targetSessionId: { type: "string", pattern: "^sess_[A-Za-z0-9-]{8,128}$" },
      allCrew: { type: "boolean", const: true },
    },
    additionalProperties: false,
    anyOf: [{ required: ["targetRole"] }, { required: ["targetSessionId"] }, { required: ["allCrew"] }],
  },
  annotations: {
    readOnlyHint: false,
    destructiveHint: false,
    idempotentHint: false,
    openWorldHint: false,
  },
};

const writeOut = (obj) => {
  try {
    process.stdout.write(`${JSON.stringify(obj)}\n`);
  } catch {
    process.exit(0);
  }
};

const sendResult = (id, result) => writeOut({ jsonrpc: "2.0", id, result });

const sendError = (id, code, message, data) => {
  const error = { code, message };
  if (data !== undefined) error.data = data;
  writeOut({ jsonrpc: "2.0", id, error });
};

const log = (...parts) => {
  process.stderr.write(`[crew-router] ${parts.join(" ")}\n`);
};

function summaryLine(out) {
  const m = out.message;
  const tail = out.duplicate ? " (replay of existing message, nothing written)" : "";
  return `routed ${m.id} from ${m.sender} to ${m.target} (kind: ${m.kind}, status: ${m.status})${tail}`;
}

async function handleCall(msg) {
  const params = msg.params;
  if (params === null || typeof params !== "object" || Array.isArray(params)) {
    return sendError(msg.id, -32602, "Invalid params: params must be an object");
  }
  const isRoute = params.name === TOOL_DESCRIPTOR.name;
  const isKeepalive = params.name === KEEPALIVE_TOOL_DESCRIPTOR.name;
  if (!isRoute && !isKeepalive) {
    return sendError(msg.id, -32602, `Invalid params: unknown tool ${String(params.name)}`);
  }
  const args = params.arguments === undefined ? {} : params.arguments;
  const { errors } = isRoute ? validateRouteArgs(args) : validateKeepaliveArgs(args);
  if (errors.length > 0) {
    return sendError(msg.id, -32602, `Invalid params: ${errors.join("; ")}`);
  }
  try {
    const out = isRoute ? route(cfg, args) : await keepalive(cfg, args);
    const text = isRoute ? summaryLine(out) : `keepalive ${out.results.length} target(s) via ${out.via}`;
    const structuredContent = isRoute
      ? { ok: true, duplicate: out.duplicate, via: out.via, message: out.message }
      : { ok: true, via: out.via, observations: out.results };
    sendResult(msg.id, { content: [{ type: "text", text }], structuredContent });
  } catch (e) {
    if (e instanceof DomainError) {
      sendResult(msg.id, {
        content: [{ type: "text", text: `${e.code}: ${e.message}` }],
        structuredContent: { ok: false, error: { code: e.code, message: e.message } },
        isError: true,
      });
      return;
    }
    throw e;
  }
}

async function dispatch(msg) {
  switch (msg.method) {
    case "initialize": {
      const requested = msg.params && msg.params.protocolVersion;
      const protocolVersion =
        typeof requested === "string" && PROTOCOL_VERSIONS.includes(requested)
          ? requested
          : DEFAULT_PROTOCOL_VERSION;
      sendResult(msg.id, {
        protocolVersion,
        capabilities: { tools: { listChanged: false } },
        serverInfo: { name: SERVER_NAME, version: SERVER_VERSION },
      });
      return;
    }
    case "ping":
      return sendResult(msg.id, {});
    case "tools/list":
      return sendResult(msg.id, { tools: [TOOL_DESCRIPTOR, KEEPALIVE_TOOL_DESCRIPTOR] });
    case "tools/call":
      return handleCall(msg);
    default:
      return sendError(msg.id, -32601, `Method not found: ${msg.method}`);
  }
}

function onLine(line) {
  if (line.trim() === "") return;
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return sendError(null, -32700, "Parse error");
  }
  if (msg === null || typeof msg !== "object" || Array.isArray(msg)) {
    return sendError(null, -32600, "Invalid Request");
  }
  if (msg.id === undefined) {
    log(`notification ignored: ${String(msg.method)}`);
    return;
  }
  if (typeof msg.id !== "string" && typeof msg.id !== "number") {
    return sendError(null, -32600, "Invalid Request");
  }
  if (msg.jsonrpc !== "2.0" || typeof msg.method !== "string") {
    return sendError(msg.id, -32600, "Invalid Request");
  }
  Promise.resolve(dispatch(msg)).catch((e) => {
    log(`internal error on ${msg.method}: ${e && e.stack ? e.stack : String(e)}`);
    sendError(msg.id, -32603, "Internal error");
  });
}

let buffer = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (chunk) => {
  buffer += chunk;
  if (buffer.length > LIMITS.maxLineBytes) {
    log(`input exceeds ${LIMITS.maxLineBytes} bytes without a newline, dropping buffer`);
    buffer = "";
    sendError(null, -32700, "Parse error: line too long");
  }
  let nl;
  while ((nl = buffer.indexOf("\n")) >= 0) {
    const line = buffer.slice(0, nl).replace(/\r$/, "");
    buffer = buffer.slice(nl + 1);
    onLine(line);
  }
});
process.stdin.on("end", () => {
  log("stdin closed, shutting down");
  process.exit(0);
});
process.stdin.on("error", () => process.exit(0));
process.on("SIGTERM", () => process.exit(0));
process.on("SIGINT", () => process.exit(0));

log(`starting ${SERVER_NAME} ${SERVER_VERSION}; state root: ${cfg.stateRoot}`);
