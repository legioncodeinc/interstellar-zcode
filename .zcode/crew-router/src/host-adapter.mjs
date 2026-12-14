// Host-control boundary for keep-alive probes and wake/rebind attempts.
// The live stdio server has no authorized bridge into ZCode's in-process
// session-control binding, so its default outcome is explicitly unavailable.
// A future host-side adapter implements probe(sessionId, {signal}) and
// wake(sessionId, {signal}); neither method may generate prompts or model turns.

export const PROBE_STATES = new Set(["connected", "ordinaryIdle", "staleBinding", "hostControlUnavailable"]);

export const unavailableHostAdapter = Object.freeze({
  async probe() {
    return { state: "hostControlUnavailable", evidenceCode: "noLocalHostAdapter" };
  },
  async wake() {
    return { wakeSucceeded: false, evidenceCode: "noLocalHostAdapter" };
  },
});

export function normalizeProbe(value) {
  if (value && typeof value === "object" && PROBE_STATES.has(value.state)) {
    return { state: value.state };
  }
  throw new Error("invalidAdapterProbe");
}
