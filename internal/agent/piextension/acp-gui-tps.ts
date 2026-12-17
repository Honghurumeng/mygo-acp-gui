/**
 * ACP GUI tokens-per-second extension — managed by ACP GUI; do not edit.
 *
 * ACP GUI writes this file into pi's user extensions directory
 * (`<agent-dir>/extensions/acp-gui-tps.ts`) before probing agents, so every
 * `pi --mode rpc` process the vendored pi-acp starts reports the live output
 * speed of a turn back to the GUI.
 *
 * It is a GUI-side port of the terminal `tokens-per-second.ts` extension. The
 * calculation is the same: `message_update` estimates live tokens from the
 * streamed text length until `message_end` reports real `usage.output`;
 * `agent_start` and `agent_settled` bound the turn.
 *
 * Instead of coloring pi's TUI footer, it reports a small JSON document with
 * `ctx.ui.setStatus("acp-gui-tps", json)`. pi's RPC mode forwards that status
 * request to pi-acp, whose fork translates it into the private
 * `_meta.piAcp.status` field on `session_info_update`; the GUI parses it for
 * the pi agent only. A terminal pi does not load this behavior because
 * pi-acp exports `PI_ACP=1` and a terminal pi does not.
 *
 * The status key is deliberately `acp-gui-tps`, not `tps`: a user's own
 * `tokens-per-second.ts` extension still loads under ACP and writes the `tps`
 * key, and the GUI must ignore it instead of mixing two formats.
 */

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const STATUS_KEY = "acp-gui-tps";
const MIN_EMIT_MS = 100;

type Phase = "running" | "settled";

type TpsReport = {
  state: Phase;
  tps: number;
  tokens: number;
  elapsedMs: number;
};

export default function (pi: ExtensionAPI): void {
  // Outside the adapter there is no GUI to receive this and a terminal pi may
  // already have the user's own tokens-per-second extension on key "tps".
  if (process.env.PI_ACP !== "1") return;

  let agentStart = 0;
  let totalOutput = 0;
  let lastTps = 0;
  let lastSent = 0;
  let lastPayload = "";

  const report = (ctx: any, state: Phase, liveTextLen = 0, force = false): void => {
    if (!agentStart) return;
    const now = Date.now();
    if (state === "running" && !force && now - lastSent < MIN_EMIT_MS) return;
    lastSent = now;

    const elapsedMs = Math.max(0, now - agentStart);
    const elapsed = elapsedMs / 1000;
    const liveEst = liveTextLen > 0 ? Math.round(liveTextLen / 4) : 0;
    const tokens = totalOutput > 0 ? totalOutput : liveEst;
    const tps = lastTps > 0 ? lastTps : elapsed > 0 ? tokens / elapsed : 0;

    const payload: TpsReport = {
      state,
      tps: Math.round(tps * 10) / 10,
      tokens: Math.round(tokens),
      elapsedMs: Math.round(elapsedMs),
    };
    const text = JSON.stringify(payload);
    if (text === lastPayload) return;
    lastPayload = text;
    try {
      ctx.ui.setStatus(STATUS_KEY, text);
    } catch {
      // Headless contexts without a setStatus implementation lose only the hint.
    }
  };

  const clear = (ctx: any): void => {
    lastPayload = "";
    try {
      ctx.ui.setStatus(STATUS_KEY, undefined);
    } catch {
      // Ignore the same missing UI method as report().
    }
  };

  pi.on("session_start", async (_event, ctx) => {
    agentStart = 0;
    totalOutput = 0;
    lastTps = 0;
    lastSent = 0;
    clear(ctx);
  });

  pi.on("agent_start", async (_event, ctx) => {
    agentStart = Date.now();
    totalOutput = 0;
    lastTps = 0;
    lastSent = 0;
    lastPayload = "";
    report(ctx, "running", 0, true);
  });

  pi.on("message_update", async (event, ctx) => {
    const msg: any = (event as any).message;
    if (!msg || msg.role !== "assistant") return;
    if (!agentStart) return;
    // Providers only report real usage on message_end, so live speed is
    // estimated from the streamed text length until then.
    let textLen = 0;
    for (const part of msg.content ?? []) {
      if (part.type === "text" && typeof part.text === "string") textLen += part.text.length;
    }
    report(ctx, "running", totalOutput === 0 ? textLen : 0);
  });

  pi.on("message_end", async (event, ctx) => {
    const msg: any = (event as any).message;
    if (!msg || msg.role !== "assistant") return;
    const usage = msg.usage;
    if (!usage || !agentStart) return;

    totalOutput += usage.output ?? 0;
    const elapsed = Math.max(0.001, (Date.now() - agentStart) / 1000);
    lastTps = totalOutput / elapsed;
    report(ctx, "running", 0, true);
  });

  pi.on("turn_end", async (_event, ctx) => {
    // Refresh after a tool call so the number does not stay stale between
    // assistant responses.
    if (agentStart) report(ctx, "running", 0, true);
  });

  pi.on("agent_end", async (_event, ctx) => {
    if (agentStart) report(ctx, "running", 0, true);
  });

  pi.on("agent_settled", async (_event, ctx) => {
    if (!agentStart) return;
    report(ctx, "settled", 0, true);
  });

  pi.on("session_shutdown", async (_event, ctx) => {
    agentStart = 0;
    totalOutput = 0;
    lastTps = 0;
    lastSent = 0;
    clear(ctx);
  });
}
