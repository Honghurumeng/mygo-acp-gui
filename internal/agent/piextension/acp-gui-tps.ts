/**
 * ACP GUI tokens-per-second extension — managed by ACP GUI; do not edit.
 *
 * ACP GUI writes this file into pi's user extensions directory
 * (`<agent-dir>/extensions/acp-gui-tps.ts`) before probing agents, so every
 * `pi --mode rpc` process the vendored pi-acp starts reports the output speed
 * of a turn back to the GUI.
 *
 * It measures each assistant message's own generation window instead of the
 * whole turn: `message_start` records when the request's stream opened and
 * `message_end` contributes the provider's real `usage.output` plus the time
 * between the two. Tool execution, permission waits and retry gaps between
 * messages are excluded, so the reported number is the provider's generation
 * speed, weighted by each message's window. There is no live text estimate:
 * until a message ends there is no accurate number to show, so the GUI simply
 * shows no speed yet.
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

  // One settled turn spans every assistant message in the prompt, including
  // extra runs from retries or queued continuations. `turnActive` stays true
  // across those runs; agent_settled closes it and the next agent_start
  // starts a fresh turn.
  let turnActive = false;
  let messageStart = 0;
  let totalOutput = 0;
  let totalGenMs = 0;
  let lastPayload = "";

  const report = (ctx: any, state: Phase): void => {
    if (!turnActive) return;
    const elapsedMs = Math.round(totalGenMs);
    const tokens = Math.round(totalOutput);
    const tps = totalGenMs > 0 ? totalOutput / (totalGenMs / 1000) : 0;

    const payload: TpsReport = {
      state,
      tps: Math.round(tps * 10) / 10,
      tokens,
      elapsedMs,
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

  const reset = (): void => {
    turnActive = false;
    messageStart = 0;
    totalOutput = 0;
    totalGenMs = 0;
    lastPayload = "";
  };

  pi.on("session_start", async (_event, ctx) => {
    reset();
    clear(ctx);
  });

  pi.on("agent_start", async (_event, ctx) => {
    if (!turnActive) {
      totalOutput = 0;
      totalGenMs = 0;
      lastPayload = "";
    }
    turnActive = true;
    messageStart = 0;
    report(ctx, "running");
  });

  pi.on("message_start", async (event, _ctx) => {
    const msg: any = (event as any).message;
    if (!msg || msg.role !== "assistant" || !turnActive) return;
    messageStart = Date.now();
  });

  pi.on("message_end", async (event, ctx) => {
    const msg: any = (event as any).message;
    if (!msg || msg.role !== "assistant" || !turnActive) return;
    const started = messageStart;
    messageStart = 0;
    const usage = msg.usage;
    const tokens = usage?.output ?? 0;
    // Only messages with real provider usage and a measured window count. A
    // message that never started streaming has no generation window to add.
    if (!started || tokens <= 0) return;
    totalOutput += tokens;
    totalGenMs += Math.max(1, Date.now() - started);
    report(ctx, "running");
  });

  pi.on("agent_settled", async (_event, ctx) => {
    if (!turnActive) return;
    report(ctx, "settled");
    turnActive = false;
    messageStart = 0;
  });

  pi.on("session_shutdown", async (_event, ctx) => {
    reset();
    clear(ctx);
  });
}
