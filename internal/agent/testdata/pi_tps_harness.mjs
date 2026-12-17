// Minimal pi host for the acp-gui-tps extension integration test.
//
// It imports the real extension with PI_ACP=1, drives its event handlers with
// a fake clock and fake ctx.ui.setStatus, and verifies the JSON reports the
// GUI later parses: each assistant message contributes its real usage.output
// and its own message_start→message_end generation window, while tool gaps
// between messages are excluded. The second import with PI_ACP unset verifies
// the terminal gate registers nothing.

import { pathToFileURL } from "node:url";

const extensionPath = process.env.PI_TPS_TEST_EXTENSION;
if (!extensionPath) throw new Error("PI_TPS_TEST_EXTENSION is not set");

let mod;
try {
  mod = await import(pathToFileURL(extensionPath).href);
} catch (error) {
  if (/Unknown file extension.*\.ts|type stripping|strip-types/i.test(String(error))) {
    console.error(String(error));
    process.exit(77);
  }
  throw error;
}

function host() {
  const handlers = new Map();
  const reports = [];
  const pi = {
    on(name, handler) {
      handlers.set(name, handler);
    },
  };
  const ctx = {
    ui: {
      setStatus(key, text) {
        reports.push({ key, text });
      },
    },
  };
  return { pi, handlers, reports, ctx };
}

const realNow = Date.now;
try {
  process.env.PI_ACP = "1";
  const active = host();
  mod.default(active.pi);

  for (const name of [
    "session_start",
    "agent_start",
    "message_start",
    "message_end",
    "agent_settled",
    "session_shutdown",
  ]) {
    if (typeof active.handlers.get(name) !== "function") {
      throw new Error(`extension did not register ${name}`);
    }
  }
  for (const name of ["message_update", "turn_end", "agent_end"]) {
    if (active.handlers.has(name)) {
      throw new Error(`extension should not depend on ${name}`);
    }
  }

  let now = 1_000_000;
  Date.now = () => now;
  const fire = (name, event = {}) => active.handlers.get(name)(event, active.ctx);
  const last = () => {
    const report = active.reports.at(-1);
    if (!report || report.key !== "acp-gui-tps" || typeof report.text !== "string") {
      throw new Error("missing acp-gui-tps report: " + JSON.stringify(report));
    }
    return JSON.parse(report.text);
  };

  await fire("session_start");
  if (active.reports.at(-1)?.key !== "acp-gui-tps" || active.reports.at(-1)?.text !== undefined) {
    throw new Error("session_start did not clear the status");
  }

  await fire("agent_start");
  let report = last();
  if (report.state !== "running" || report.tps !== 0 || report.tokens !== 0 || report.elapsedMs !== 0) {
    throw new Error("agent_start report is wrong: " + JSON.stringify(report));
  }

  // First assistant message: 1200 output tokens over a 2000ms window → 600 tok/s.
  now += 1_000;
  await fire("message_start", { message: { role: "user", content: [] } });
  await fire("message_end", { message: { role: "user", content: [] } });
  await fire("message_start", { message: { role: "assistant", content: [] } });
  now += 2_000;
  await fire("message_end", {
    message: { role: "assistant", content: [], usage: { output: 1200 } },
  });
  report = last();
  if (report.state !== "running" || report.tps !== 600 || report.tokens !== 1200 || report.elapsedMs !== 2000) {
    throw new Error("first message_end report is wrong: " + JSON.stringify(report));
  }

  // A 5000ms tool gap must not dilute the rate. The second message adds 800
  // tokens over a 1000ms window, so the weighted turn rate is 2000 / 3s.
  now += 5_000;
  await fire("message_start", { message: { role: "assistant", content: [] } });
  now += 1_000;
  await fire("message_end", {
    message: { role: "assistant", content: [], usage: { output: 800 } },
  });
  report = last();
  if (report.state !== "running" || report.tps !== 666.7 || report.tokens !== 2000 || report.elapsedMs !== 3000) {
    throw new Error("tool gap changed the report: " + JSON.stringify(report));
  }

  // Messages without provider usage or without a counted window add nothing.
  now += 500;
  await fire("message_start", { message: { role: "assistant", content: [] } });
  now += 3_000;
  await fire("message_end", { message: { role: "assistant", content: [] } });
  report = last();
  if (report.tps !== 666.7 || report.tokens !== 2000 || report.elapsedMs !== 3000) {
    throw new Error("usage-less message changed the report: " + JSON.stringify(report));
  }

  // A second agent_start before agent_settled (retry / queued continuation)
  // continues the same turn instead of resetting the totals.
  now += 2_000;
  await fire("agent_start");
  report = last();
  if (report.tps !== 666.7 || report.tokens !== 2000 || report.elapsedMs !== 3000) {
    throw new Error("mid-turn agent_start reset the totals: " + JSON.stringify(report));
  }
  await fire("message_start", { message: { role: "assistant", content: [] } });
  now += 2_000;
  await fire("message_end", {
    message: { role: "assistant", content: [{ type: "thinking", thinking: "..." }], usage: { output: 1000 } },
  });
  report = last();
  if (report.state !== "running" || report.tps !== 600 || report.tokens !== 3000 || report.elapsedMs !== 5000) {
    throw new Error("continuation message report is wrong: " + JSON.stringify(report));
  }

  await fire("agent_settled");
  report = last();
  if (report.state !== "settled" || report.tps !== 600 || report.tokens !== 3000 || report.elapsedMs !== 5000) {
    throw new Error("agent_settled report is wrong: " + JSON.stringify(report));
  }

  // The next turn starts from zero after the previous one settled.
  await fire("agent_start");
  report = last();
  if (report.state !== "running" || report.tps !== 0 || report.tokens !== 0 || report.elapsedMs !== 0) {
    throw new Error("new turn after settle did not reset: " + JSON.stringify(report));
  }

  await fire("session_shutdown");
  if (active.reports.at(-1)?.key !== "acp-gui-tps" || active.reports.at(-1)?.text !== undefined) {
    throw new Error("session_shutdown did not clear the status");
  }

  // Outside ACP (terminal pi) the extension must not register anything.
  delete process.env.PI_ACP;
  const inactive = host();
  mod.default(inactive.pi);
  if (inactive.handlers.size !== 0 || inactive.reports.length !== 0) {
    throw new Error("extension stayed active without PI_ACP=1");
  }
  console.log(JSON.stringify({ ok: true, activeReports: active.reports.length }));
} finally {
  Date.now = realNow;
}
