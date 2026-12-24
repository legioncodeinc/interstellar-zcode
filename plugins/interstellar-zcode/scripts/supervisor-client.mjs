// Signed MCP transport for a ZCode task. Only an enrolled local task can select
// its own client. Message arguments never supply credentials or session scope.
import { spawnSync } from "node:child_process";
import { lstatSync, readFileSync, realpathSync } from "node:fs";
import { crewRoles, defaultRoot as root, enrollment, verifyEnrollment } from "./supervisor-mode.mjs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export { crewRoles };

const home = homedir();
const bin = join(home, "Applications/Interstellar Supervisor.app/Contents/MacOS/interstellar-supervisor");
const roles = new Set(crewRoles);

// Local lookup retained for callers that only need member metadata.
// This does not establish connectivity or authorize a route.
export function memberFor(session, directory, env = process.env, state = root, platform = process.platform) {
  return enrollment(session,directory,env,state,platform).member ?? null;
}

export function detectSupervisor(session, directory, env = process.env) {
  const local = enrollment(session, directory, env);
  return verifyEnrollment(local, member => call(member, "role_list", {}, env));
}

export function publicMode(result) {
  const {mode,reason} = result;
  return mode === "supervised" ? {mode,reason,role:result.member.role} : {mode,reason};
}

function call(member, action, args, original = process.env) {
  const executable = lstatSync(bin);
  if (!executable.isFile() || (executable.mode & 0o022) || executable.uid !== process.getuid() || realpathSync(bin) !== bin)
    throw new Error("Unexpected Supervisor executable");
  const env = {...original, INTERSTELLAR_WORKSPACE_KEY: member.key,
    INTERSTELLAR_IDENTITIES_ROOT: join(home, "Library/Application Support/Interstellar/identities")};
  delete env.INTERSTELLAR_PRINCIPAL_KEY_FILE;
  delete env.INTERSTELLAR_SUPERVISOR_CONFIG;
  const input = [
    {jsonrpc:"2.0",id:1,method:"initialize",params:{protocolVersion:"2025-11-25",capabilities:{},clientInfo:{name:"interstellar-zcode",version:"0.2.1"}}},
    {jsonrpc:"2.0",method:"notifications/initialized"},
    {jsonrpc:"2.0",id:2,method:"tools/call",params:{name:action,arguments:args}}
  ].map(item => JSON.stringify(item)).join("\n") + "\n";
  const child = spawnSync(bin, ["mcp", "--state-root", root], {env, input, encoding:"utf8", timeout:action === "role_list" ? 2000 : 65000, killSignal:"SIGKILL", maxBuffer:1048576});
  if (child.status !== 0) throw new Error("Supervisor unavailable");
  const responses = child.stdout.trim().split("\n").map(line => JSON.parse(line));
  if (responses.length !== 2 || responses[0].id !== 1 || responses[0].result?.serverInfo?.name !== "interstellar-supervisor" || responses[1].id !== 2) throw new Error("Invalid MCP response");
  const result = responses[1].result;
  if (result?.isError || !result?.structuredContent) throw new Error("Signed request rejected");
  return result.structuredContent;
}

function run() {
  const action = process.argv[2];
  if (process.argv.length !== 3 || !["mode", "status", "route"].includes(action)) throw new Error("Invalid arguments");
  const result = detectSupervisor(process.env.ZCODE_SESSION_ID, process.cwd());
  if (action === "mode") return publicMode(result);
  if (result.mode !== "supervised") throw new Error("Verified Supervisor connection required");
  const {member,roster} = result;
  if (action === "status") {
    return {role:member.role,crew:roster.claims.map(c=>({role:c.role,state:c.state}))};
  }
  const data = readFileSync(0,"utf8");
  if (data.length > 20000) throw new Error("Request too large");
  const {targetRole, kind, text, idempotencyKey} = JSON.parse(data);
  if (!roles.has(targetRole) || targetRole === member.role || roster.claims.filter(c=>c.role===targetRole).length !== 1 || !roster.claims.some(c=>c.role===targetRole&&c.state==="owned"&&c.connectionGeneration===roster.connectionGeneration)) throw new Error("Recipient unavailable");
  const receipt = call(member,"route",{targetRole,kind,text,idempotencyKey});
  if (!receipt.ok || receipt.message?.sender !== member.role || receipt.message?.targetRole !== targetRole) throw new Error("Invalid route receipt");
  return {state:receipt.message.state, duplicate:receipt.duplicate, sender:member.role,targetRole,sequence:receipt.message.sequence};
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try { console.log(JSON.stringify(run())); }
  catch { console.error("Supervisor could not verify this crew operation. Check the tray before retrying."); process.exitCode=1; }
}
