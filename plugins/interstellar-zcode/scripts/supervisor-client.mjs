// Signed MCP transport for a ZCode task. Only an enrolled local task can select
// its own client. Message arguments never supply credentials or session scope.
import { spawnSync } from "node:child_process";
import { lstatSync, readFileSync, readdirSync, realpathSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const home = homedir();
const root = join(home, "Library/Application Support/Interstellar Supervisor/state");
const bin = join(home, "Applications/Interstellar Supervisor.app/Contents/MacOS/interstellar-supervisor");
export const crewRoles = Object.freeze(["TARS", "KIPP", "CASE", "LADY", "MOON", "OWEL", "COOP", "MURPH", "RANGER", "BRAND"]);
const roles = new Set(crewRoles);

function record(path) {
  const f = lstatSync(path);
  if (!f.isFile() || f.size > 65536 || (f.mode & 0o022) || f.uid !== process.getuid() || realpathSync(path) !== path) throw new Error("Invalid local record");
  return JSON.parse(readFileSync(path, "utf8"));
}

export function memberFor(session, directory, env = process.env, state = root) {
  if (!/^sess_[a-zA-Z0-9_-]{1,128}$/.test(session || "") || session !== env.ZCODE_SESSION_ID || !directory || !env.ZCODE_PROJECT_DIR) return null;
  try {
    const cwd = realpathSync(directory);
    if (cwd !== realpathSync(env.ZCODE_PROJECT_DIR)) return null;
    const projects = join(state, "projects");
    let found = null;
    for (const key of readdirSync(projects)) {
      if (!/^ws1_[0-9a-f]{20}$/.test(key)) continue;
      const dir = join(projects, key);
      const b = record(join(dir, "binding.json"));
      if (!b.enabled || !b.interactiveCompatible || b.workspaceKey !== key || b.workspace.workspacePath !== cwd) continue;
      let roster;
      try { roster = record(join(dir, "roster.json")); } catch { continue; }
      if (roster.workspaceKey !== key) return null;
      for (const claim of roster.claims) {
        if (claim.sessionId !== session || claim.state !== "owned" || !roles.has(claim.role) || claim.connectionGeneration !== b.connectionGeneration) continue;
        const m = record(join(dir, "crew", claim.role + ".json"));
        if (found || m.session !== session || m.role !== claim.role || m.generation !== claim.claimGeneration || !/^prin_[a-zA-Z0-9_-]+$/.test(m.principal)) return null;
        found = { key, role: claim.role, session };
      }
    }
    return found;
  } catch { return null; }
}

function call(member, action, args) {
  const env = {...process.env, INTERSTELLAR_WORKSPACE_KEY: member.key,
    INTERSTELLAR_IDENTITIES_ROOT: join(home, "Library/Application Support/Interstellar/identities")};
  delete env.INTERSTELLAR_PRINCIPAL_KEY_FILE;
  delete env.INTERSTELLAR_SUPERVISOR_CONFIG;
  const input = [
    {jsonrpc:"2.0",id:1,method:"initialize",params:{protocolVersion:"2025-11-25",capabilities:{},clientInfo:{name:"interstellar-zcode",version:"0.2.1"}}},
    {jsonrpc:"2.0",method:"notifications/initialized"},
    {jsonrpc:"2.0",id:2,method:"tools/call",params:{name:action,arguments:args}}
  ].map(item => JSON.stringify(item)).join("\n") + "\n";
  const child = spawnSync(bin, ["mcp", "--state-root", root], {env, input, encoding:"utf8", timeout:65000, maxBuffer:1048576});
  if (child.status !== 0) throw new Error("Supervisor unavailable");
  const responses = child.stdout.trim().split("\n").map(line => JSON.parse(line));
  if (responses.length !== 2 || responses[0].result?.serverInfo?.name !== "interstellar-supervisor" || responses[1].id !== 2) throw new Error("Invalid MCP response");
  const result = responses[1].result;
  if (result?.isError || !result?.structuredContent) throw new Error("Signed request rejected");
  return result.structuredContent;
}

function run() {
  const member = memberFor(process.env.ZCODE_SESSION_ID, process.cwd());
  if (!member) throw new Error("An enrolled ZCode task is required");
  const action = process.argv[2];
  if (process.argv.length !== 3) throw new Error("Invalid arguments");
  const roster = call(member, "role_list", {});
  if (roster.workspaceKey !== member.key || !roster.claims.some(c => c.role === member.role && c.sessionId === member.session && c.state === "owned")) throw new Error("Inactive role");
  if (action === "status") {
    return {role:member.role,crew:roster.claims.map(c=>({role:c.role,state:c.state}))};
  }
  if (action !== "route") throw new Error("Unknown action");
  const data = readFileSync(0,"utf8");
  if (data.length > 20000) throw new Error("Request too large");
  const {targetRole, kind, text, idempotencyKey} = JSON.parse(data);
  if (!roles.has(targetRole) || targetRole === member.role || !roster.claims.some(c=>c.role===targetRole&&c.state==="owned")) throw new Error("Recipient unavailable");
  const receipt = call(member,"route",{targetRole,kind,text,idempotencyKey});
  if (!receipt.ok || receipt.message?.sender !== member.role || receipt.message?.targetRole !== targetRole) throw new Error("Invalid route receipt");
  return {state:receipt.message.state, duplicate:receipt.duplicate, sender:member.role,targetRole,sequence:receipt.message.sequence};
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try { console.log(JSON.stringify(run())); }
  catch { console.error("Supervisor could not verify this crew operation. Check the tray before retrying."); process.exitCode=1; }
}
