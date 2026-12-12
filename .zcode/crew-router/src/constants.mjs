// Bounded limits and whitelists for the crew-router relay.
// One source of truth. Server, hook and tests all import from here.

export const SERVER_NAME = "crew-router";
export const SERVER_VERSION = "1.0.0";

// MCP protocol versions this server can speak. Negotiation echoes the client's
// version when it is in this list, otherwise the server answers with 2025-06-18.
export const PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
export const DEFAULT_PROTOCOL_VERSION = "2025-06-18";

// Ordinary crew traffic only. Direct prompts still carry owner decisions,
// blockers, GATE, PASS, FAIL, INTERVENTION, HOLD, DEPLOYED, INCIDENT and
// deploy verdicts; this relay must not be used for those.
export const KINDS = ["progress", "notice", "handoff"];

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
  maxMessagesDir: 2000,
  hookStdinCap: 65536,
  maxLineBytes: 262144,
};
