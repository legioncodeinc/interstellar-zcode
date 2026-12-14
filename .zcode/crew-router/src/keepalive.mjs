// Central crew-session keep-alive. Probes and wake/rebind attempts go through
// the narrow host adapter, never through crew mailboxes or prompt channels.

import {
  atomicWriteJSON,
  listCrewTargets,
  loadConfig,
  resolveTarget,
} from "./store.mjs";
import { CREW_ROLES, LIMITS, SESSION_ID_RE } from "./constants.mjs";
import { normalizeProbe, unavailableHostAdapter } from "./host-adapter.mjs";

export function validateKeepaliveArgs(args) {
  const errors = [];
  if (args === null || typeof args !== "object" || Array.isArray(args)) {
    return { errors: ["arguments must be a JSON object"] };
  }
  const selectors = [args.targetRole !== undefined, args.targetSessionId !== undefined, args.allCrew !== undefined];
  if (selectors.filter(Boolean).length !== 1) {
    errors.push("provide exactly one of targetRole, targetSessionId or allCrew");
  }
  if (args.targetRole !== undefined && (typeof args.targetRole !== "string" || !CREW_ROLES.includes(args.targetRole))) {
    errors.push(`targetRole must be one of: ${CREW_ROLES.join(", ")}`);
  }
  if (args.targetSessionId !== undefined && (typeof args.targetSessionId !== "string" || !SESSION_ID_RE.test(args.targetSessionId))) {
    errors.push("targetSessionId must match sess_ followed by 8 to 128 alphanumeric or hyphen characters");
  }
  if (args.allCrew !== undefined && args.allCrew !== true) {
    errors.push("allCrew must be true when used");
  }
  for (const key of Object.keys(args)) {
    if (!["targetRole", "targetSessionId", "allCrew"].includes(key)) {
      errors.push(`unknown argument: ${key}`);
    }
  }
  return { errors };
}

class AdapterCallError extends Error {
  constructor(code) {
    super(code);
    this.code = code;
  }
}

function observation(sessionId, state, observedAt, wakeAttempted, wakeSucceeded, evidenceCode) {
  return { sessionId, state, observedAt, wakeAttempted, wakeSucceeded, evidenceCode };
}

async function observeTarget(cfg, resolved, adapter, options, totalDeadline) {
  const { target } = resolved;
  const targetDeadline = options.monotonic() + options.targetTimeoutMs;
  let wakeAttempted = false;

  async function invoke(name, method) {
    const targetRemaining = targetDeadline - options.monotonic();
    const totalRemaining = totalDeadline - options.monotonic();
    const remaining = Math.min(targetRemaining, totalRemaining);
    if (remaining <= 0) {
      throw new AdapterCallError("totalTimeout");
    }
    const controller = new AbortController();
    let timer;
    const timeoutCode = totalRemaining <= targetRemaining ? "totalTimeout" : `${name}Timeout`;
    try {
      return await Promise.race([
        Promise.resolve()
          .then(() => method(target, { signal: controller.signal }))
          .catch(() => {
            throw new AdapterCallError(`${name}Error`);
          }),
        new Promise((_, reject) => {
          timer = setTimeout(() => {
            controller.abort();
            reject(new AdapterCallError(timeoutCode));
          }, remaining);
        }),
      ]);
    } finally {
      clearTimeout(timer);
    }
  }

  try {
    const probe = normalizeProbe(await invoke("probe", adapter.probe));
    if (probe.state === "connected" || probe.state === "ordinaryIdle") {
      return observation(target, probe.state, options.now(), false, false, `probe${probe.state[0].toUpperCase()}${probe.state.slice(1)}`);
    }
    if (probe.state === "hostControlUnavailable") {
      const evidenceCode = adapter === unavailableHostAdapter ? "noLocalHostAdapter" : "hostControlUnavailable";
      return observation(target, probe.state, options.now(), false, false, evidenceCode);
    }

    wakeAttempted = true;
    const wake = await invoke("wake", adapter.wake);
    if (!wake || wake.wakeSucceeded !== true) {
      return observation(target, "staleBinding", options.now(), true, false, "wakeRejected");
    }
    const confirmation = normalizeProbe(await invoke("confirm", adapter.probe));
    if (confirmation.state === "connected" || confirmation.state === "ordinaryIdle") {
      return observation(target, "rebound", options.now(), true, true, "rebindConfirmed");
    }
    if (confirmation.state === "staleBinding") {
      return observation(target, "staleBinding", options.now(), true, false, "rebindUnconfirmed");
    }
    return observation(target, "error", options.now(), true, false, "rebindUnconfirmed");
  } catch (error) {
    const code = error instanceof AdapterCallError ? error.code : "invalidAdapterProbe";
    return observation(target, "error", options.now(), wakeAttempted, false, code);
  }
}

export async function keepalive(cfg, args, options = {}) {
  const resolved = args.allCrew === true ? listCrewTargets(cfg) : [resolveTarget(cfg, args)];
  const via = args.allCrew === true ? "allCrew" : resolved[0].via;
  const settings = {
    adapter: options.adapter || unavailableHostAdapter,
    now: options.now || (() => new Date().toISOString()),
    monotonic: options.monotonic || (() => Date.now()),
    targetTimeoutMs: Math.min(options.targetTimeoutMs || LIMITS.keepaliveTargetTimeoutMs, LIMITS.keepaliveTargetTimeoutMs),
    totalTimeoutMs: Math.min(options.totalTimeoutMs || LIMITS.keepaliveTotalTimeoutMs, LIMITS.keepaliveTotalTimeoutMs),
  };
  const totalDeadline = settings.monotonic() + settings.totalTimeoutMs;
  const results = [];
  for (const target of resolved) {
    if (target.target.length === 0) continue;
    if (settings.monotonic() >= totalDeadline) {
      results.push(observation(target.target, "error", settings.now(), false, false, "totalTimeout"));
      continue;
    }
    results.push(await observeTarget(cfg, target, settings.adapter, settings, totalDeadline));
  }
  atomicWriteJSON(cfg, cfg.healthFile, { schemaVersion: 1, via, results });
  return { via, results };
}

export function keepaliveFromEnv(env, args, options) {
  return keepalive(loadConfig(env), args, options);
}
