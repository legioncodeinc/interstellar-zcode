// Bounded limits and whitelists for the crew-router relay.
// One source of truth. Server, hook and tests all import from here.

export const SERVER_NAME = "crew-router";
export const SERVER_VERSION = "1.2.0";

// MCP protocol versions this server can speak. Negotiation echoes the client's
// version when it is in this list, otherwise the server answers with 2025-06-18.
export const PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
export const DEFAULT_PROTOCOL_VERSION = "2025-06-18";

// All crew traffic uses the relay. "interruption" is the priority kind for
// STOP and corrections; it jumps the mailbox batch but cannot preempt a turn.
export const KINDS = [
  "progress",
  "notice",
  "handoff",
  "owner-decision",
  "blocker",
  "checkpoint",
  "gate",
  "pass",
  "fail",
  "verdict",
  "intervention",
  "hold",
  "deployed",
  "deploy-verdict",
  "incident",
  "correction",
  "interruption",
];
export const PRIORITY_KINDS = ["interruption"];

// Crew roles a message can be routed to by name. Resolved against the local
// roster claim file, never against caller-provided paths.
export const CREW_ROLES = [
  "TARS",
  "KIPP",
  "CASE",
  "LADY",
  "MOON",
  "OWEL",
  "COOP",
  "MURPH",
  "RANGER",
  "BRAND",
];

// The only ZCode hook events the injection hook supports.
export const HOOK_EVENTS = ["SessionStart", "UserPromptSubmit"];

export const SESSION_ID_RE = /^sess_[A-Za-z0-9-]{8,128}$/;
export const SENDER_RE = /^[A-Za-z][A-Za-z0-9._-]{0,31}$/;
export const KEY_RE = /^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$/;

export const LIMITS = {
  maxTextLength: 4000,
  maxBatchMessages: 5,
  maxBatchChars: 8000,
  maxPendingPerTarget: 200,
  interruptionReservePerTarget: 20,
  maxMessagesDir: 2000,
  interruptionReserveGlobal: 200,
  keepaliveMaxBatch: 10,
  keepaliveTargetTimeoutMs: 250,
  keepaliveTotalTimeoutMs: 1500,
  hookStdinCap: 65536,
  maxLineBytes: 262144,
};
