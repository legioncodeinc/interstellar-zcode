// Only a local enrollment plus a live signed roster can select supervised
// delivery. Failure to verify a known task must not trigger another transport.
import { createHash } from "node:crypto";
import { lstatSync, readFileSync, readdirSync, realpathSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { crewHome } from "../hooks/lib/interstellar-env.mjs";

export const crewRoles = Object.freeze(["TARS", "KIPP", "CASE", "LADY", "MOON", "OWEL", "COOP", "MURPH", "RANGER", "BRAND"]);
export const defaultRoot = join(homedir(), "Library/Application Support/Interstellar Supervisor/state");
const validSession = value => typeof value === "string" && /^sess_[a-zA-Z0-9_-]{1,128}$/.test(value);
const generation = n => Number.isSafeInteger(n) && n > 0;

function record(path) {
  const f = lstatSync(path);
  if (!f.isFile() || f.size > 65536 || (f.mode & 0o022) || f.uid !== process.getuid() || realpathSync(path) !== path)
    throw new Error("Invalid local record");
  return JSON.parse(readFileSync(path, "utf8"));
}

function optional(path) {
  try { return record(path); }
  catch (err) { if (err.code === "ENOENT") return null; throw err; }
}

// This marker can only restrict a session if its enrollment files go missing.
// It never selects a role or proves authority.
export function enrollmentMarker(session) {
  return createHash("sha256").update("supervisor-enrollment/v1/" + session).digest("hex");
}
function remembered(session, env) {
  try { return lstatSync(join(crewHome(env), "loaded-roles", enrollmentMarker(session))).isFile(); }
  catch (err) { return err.code !== "ENOENT"; }
}

const blocked = reason => ({mode:"disconnected", reason});
const ordinary = reason => ({mode:"plugin-only", reason});

function matchingClaim(roster, session, role) {
  const matches = roster.claims.filter(c => c.sessionId === session || c.role === role);
  const c = matches[0];
  return matches.length === 1 && c.sessionId === session && c.role === role &&
    c.state === "owned" && generation(c.claimGeneration) ? c : null;
}

// The platform and file root are injectable for offline tests, never taken
// from a prompt, hook payload, workspace file or command line override.
export function enrollment(session, directory, env, state = defaultRoot, platform = process.platform) {
  if (platform !== "darwin") return ordinary("unsupported-platform");
  if (!validSession(session)) return validSession(env.ZCODE_SESSION_ID) ? blocked("identity-mismatch") : ordinary("no-session");
  if (env.ZCODE_SESSION_ID && session !== env.ZCODE_SESSION_ID) return blocked("identity-mismatch");
  const previous = remembered(session, env);
  const absent = () => previous ? blocked("enrollment-missing") : ordinary("not-enrolled");
  const projects = join(state, "projects");
  let keys;
  try { keys = readdirSync(projects); }
  catch (err) { return err.code === "ENOENT" ? absent() : blocked("state-unavailable"); }
  try {
    const cwd = directory && realpathSync(directory);
    const host = env.ZCODE_PROJECT_DIR && realpathSync(env.ZCODE_PROJECT_DIR);
    let found = null, associated = false, removed = false;
    for (const key of keys) {
      if (!/^ws1_[0-9a-f]{20}$/.test(key)) continue;
      const dir = join(projects,key);
      const b = record(join(dir,"binding.json"));
      if (b.workspaceKey !== key || typeof b.workspace?.workspacePath !== "string") return blocked("invalid-binding");
      const path = b.workspace.workspacePath;
      if (path !== cwd && path !== host) continue;
      // Only an intentional, persisted removal overrides a remembered
      // enrollment. A disabled, missing or damaged binding still fails closed.
      if (b.unmanagedAt !== undefined) {
        if (b.enabled !== false || b.interactiveCompatible !== true ||
            !generation(b.connectionGeneration) || typeof b.unmanagedAt !== "string" ||
            !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$/.test(b.unmanagedAt) ||
            !Number.isFinite(Date.parse(b.unmanagedAt))) return blocked("invalid-binding");
        if (session !== env.ZCODE_SESSION_ID || cwd !== path || host !== path) return blocked("identity-mismatch");
        if (found || removed) return blocked("ambiguous-claim");
        removed = true;
        continue;
      }
      const roster = optional(join(dir,"roster.json"));
      // Go serializes an empty cloned claim slice as null. A bound
      // workspace with no claims is still an ordinary task.
      if (roster?.claims === null) roster.claims = [];
      if (roster && (roster.workspaceKey !== key || !Array.isArray(roster.claims))) return blocked("invalid-roster");
      const claim = roster?.claims.find(c => c.sessionId === session);
      if (!claim) {
        // Welcome turns may have stored a member before the final roster
        // confirmation. Don't claim that task locally while enrollment resumes.
        for (const role of crewRoles) {
          if (optional(join(dir,"crew",role+".json"))?.session === session) return blocked("enrollment-incomplete");
        }
        if (roster?.releaseTombstones?.some(t => t.sessionId === session)) return blocked("released");
        if (roster?.claims.length) associated = true;
        continue;
      }
      if (found || !crewRoles.includes(claim.role) || !matchingClaim(roster,session,claim.role)) return blocked("ambiguous-claim");
      if (session !== env.ZCODE_SESSION_ID || cwd !== path || host !== path) return blocked("identity-mismatch");
      if (b.enabled !== true || b.interactiveCompatible !== true) return blocked("binding-disabled");
      if (!generation(b.connectionGeneration) || b.connectionGeneration !== claim.connectionGeneration) return blocked("stale-claim");
      const m = record(join(dir,"crew",claim.role+".json"));
      if (m.session !== session || m.role !== claim.role || m.generation !== claim.claimGeneration ||
          !/^prin_[a-zA-Z0-9_-]+$/.test(m.principal)) return blocked("invalid-member");
      found = {member:{key,role:claim.role,session}, claimGeneration:m.generation, connectionGeneration:b.connectionGeneration};
    }
    if (removed) return found || associated ? blocked("ambiguous-claim") : ordinary("workspace-unmanaged");
    if (found) return found;
    if (previous) return blocked("enrollment-missing");
    return associated ? ordinary("other-task-in-crew-workspace") : absent();
  } catch { return blocked("state-unavailable"); }
}

export function verifyEnrollment(local, readRoster) {
  if (!local.member) return local;
  const {member,claimGeneration,connectionGeneration} = local;
  try {
    const roster = readRoster(member);
    if (!roster || roster.workspaceKey !== member.key || !Array.isArray(roster.claims)) return blocked("invalid-roster");
    if (typeof roster.desktopConnected !== "boolean") return blocked("supervisor-update-required");
    const claim = matchingClaim(roster,member.session,member.role);
    if (!claim || claim.claimGeneration !== claimGeneration || claim.connectionGeneration !== connectionGeneration ||
        roster.connectionGeneration !== connectionGeneration || roster.interactive !== true) return blocked("stale-claim");
    if (!roster.desktopConnected) return blocked("desktop-offline");
    return {mode:"supervised",reason:"connected",member,roster};
  } catch { return blocked("supervisor-unavailable"); }
}

export function modeMessage(result) {
  if (result.mode === "supervised") return "Interstellar mode: supervised. The signed roster confirms " + result.member.role +
    " and the ZCode Desktop channel is connected. Reuse this workspace’s existing crew. Do not spawn duplicate roles.";
  if (result.mode === "disconnected") return "Interstellar mode: disconnected (" + result.reason +
    "). Supervisor enrollment or connectivity could not be verified. Preserve the current crew. Stop routing and spawning. Never switch transports, re-claim roles or replay a message. Check Supervisor and the ZCode extension.";
  if (result.reason === "workspace-unmanaged") return "Interstellar mode: plugin-only. Management was removed for this workspace. Earlier Supervisor instructions are inactive. Do not route or start a replacement crew automatically.";
  if (result.reason === "other-task-in-crew-workspace") return "Interstellar mode: plugin-only. This workspace already has a crew. This task is not enrolled. Open the existing role from Supervisor. Do not start a duplicate crew.";
  return "Interstellar mode: plugin-only. No verified Supervisor enrollment for this task. Use available plugin capabilities only. Check authorization and available tools before delegating. Do not assume cross-session delivery.";
}
