// Shared fixtures and a small MCP stdio client for the crew-router tests.
// Test state lives in mkdtemp directories, never in the live crew mailboxes.

import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

export const CREW_DIR = dirname(dirname(fileURLToPath(import.meta.url)));
export const SRC = join(CREW_DIR, "src");
export const SERVER = join(SRC, "server.mjs");
export const HOOK = join(SRC, "hook.mjs");
export const CONFIG_DIR = join(CREW_DIR, "config");

export const SESS_A = "sess_murph-00000001";
export const SESS_B = "sess_tars-00000002";
export const SESS_UNKNOWN = "sess_unknown-00000009";
export const SESS_REGISTRY_ONLY = "sess_registry-000001";

export function fixtureRoster() {
  return [
    "# Crew roster: fixture",
    "",
    "| Role | Runs as | Session or agent id | Hook session id | State |",
    "|---|---|---|---|---|",
    `| TARS | session | ${SESS_B} | ${SESS_B} | ACTIVE |`,
    `| MURPH | session | ${SESS_A} | ${SESS_A} | ACTIVE |`,
    "| LADY | on demand | | | |",
    "",
    "## Build chips (COOP)",
    "",
    "| Chip | Session or agent id | Branch |",
    "|---|---|---|",
    `| MCP router | ${SESS_A} | legion/crew-mcp-router |`,
    "",
  ].join("\n");
}

export function makeFixture() {
  const base = mkdtempSync(join(tmpdir(), "crew-router-test-"));
  const stateRoot = join(base, "state");
  const beaconDir = join(base, "beacon");
  const rosterPath = join(base, "roster.md");
  mkdirSync(beaconDir, { recursive: true });
  writeFileSync(rosterPath, fixtureRoster());
  writeFileSync(join(beaconDir, `zcode-${SESS_A}.json`), "{}");
  writeFileSync(join(beaconDir, `claude-${SESS_B}.json`), "{}");
  const env = {
    ...process.env,
    CREW_ROUTER_STATE_ROOT: stateRoot,
    CREW_ROUTER_ROSTER: rosterPath,
    CREW_ROUTER_BEACON_SESSIONS: beaconDir,
  };
  return { base, stateRoot, beaconDir, rosterPath, env };
}

export class Client {
  static start(env) {
    const child = spawn(process.execPath, [SERVER], { env, stdio: ["pipe", "pipe", "pipe"] });
    return new Client(child);
  }

  constructor(child) {
    this.child = child;
    this.rawLines = [];
    this.stderr = "";
    this.waiters = new Map();
    this.nextId = 1;
    this.exit = new Promise((resolve) => {
      child.once("exit", (code) => {
        this.exited = true;
        resolve(code);
      });
    });
    let buf = "";
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", (chunk) => {
      buf += chunk;
      let nl;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + 1);
        let msg = null;
        try {
          msg = JSON.parse(line);
        } catch {
          msg = null;
        }
        this.rawLines.push(line);
        if (msg && msg.id !== undefined && (msg.result !== undefined || msg.error !== undefined)) {
          const waiter = this.waiters.get(msg.id);
          if (waiter) {
            this.waiters.delete(msg.id);
            waiter(msg);
          }
        }
      }
    });
    child.stderr.setEncoding("utf8");
    child.stderr.on("data", (chunk) => {
      this.stderr += chunk;
    });
  }

  request(method, params, { timeoutMs = 5000 } = {}) {
    const id = this.nextId++;
    this.child.stdin.write(
      `${JSON.stringify({ jsonrpc: "2.0", id, method, ...(params === undefined ? {} : { params }) })}\n`,
    );
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        reject(new Error(`timeout waiting for ${method} (id ${id}); stderr so far: ${this.stderr}`));
      }, timeoutMs);
      this.waiters.set(id, (msg) => {
        clearTimeout(timer);
        resolve(msg);
      });
    });
  }

  quietlyInit() {
    return this.request("initialize", {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "test", version: "0" },
    });
  }

  callRoute(args) {
    return this.request("tools/call", { name: "route", arguments: args });
  }

  writeRaw(str) {
    this.child.stdin.write(`${str}\n`);
  }

  end() {
    this.child.stdin.end();
  }

  async stop() {
    this.end();
    const code = await this.exit;
    await new Promise((r) => setTimeout(r, 150));
    return code;
  }

  lineCount() {
    return this.rawLines.length;
  }
}

export async function quietFor(ms) {
  await new Promise((r) => setTimeout(r, ms));
}
