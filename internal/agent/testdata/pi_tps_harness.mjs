// Minimal pi host for the acp-gui-tps extension integration test.
//
// It imports the real extension with PI_ACP=1, drives its event handlers with
// a fake clock and fake ctx.ui.setStatus, and verifies the JSON reports the
// GUI later parses. The second import with PI_ACP unset verifies the terminal
// gate registers nothing.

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
    "message_update",
    "message_end",
    "turn_end",
    "agent_end",
    "agent_settled",
    "session_shutdown",
  ]) {
    if (typeof active.handlers.get(name) !== "function") {
      throw new Error(`extension did not register ${name}`);
    }
  }

  let now = 1_000_000;
  Date.now = () => now;

  await active.handlers.get("session_start")({}, active.ctx);
  if (active.reports.at(-1)?.key !== "acp-gui-tps" || active.reports.at(-1)?.text !== undefined) {
    throw new Error("session_start did not clear the status");
  }

  now = 1_000_000;
  await active.handlers.get("agent_start")({}, active.ctx);
  let report = JSON.parse(active.reports.at(-1).text);
  if (report.state !== "running" || report.tps !== 0 || report.tokens !== 0 || report.elapsedMs !== 0) {
    throw new Error("agent_start report is wrong: " + JSON.stringify(report));
  }

  now += 1_000;
  await active.handlers.get("message_update")(
    { message: { role: "assistant", content: [{ type: "text", text: "x".repeat(4000) }] } },
    active.ctx,
  );
  report = JSON.parse(active.reports.at(-1).text);
  if (report.state !== "running" || report.tokens !== 1000 || report.tps !== 1000 || report.elapsedMs !== 1000) {
    throw new Error("live message_update report is wrong: " + JSON.stringify(report));
  }

  now += 1_000;
  await active.handlers.get("message_end")(
    { message: { role: "assistant", content: [], usage: { output: 1200 } } },
    active.ctx,
  );
  report = JSON.parse(active.reports.at(-1).text);
  if (report.state !== "running" || report.tokens !== 1200 || report.tps !== 600 || report.elapsedMs !== 2000) {
    throw new Error("message_end report is wrong: " + JSON.stringify(report));
  }

  now += 1_000;
  await active.handlers.get("agent_settled")({}, active.ctx);
  report = JSON.parse(active.reports.at(-1).text);
  if (report.state !== "settled" || report.tokens !== 1200 || report.tps !== 600 || report.elapsedMs !== 3000) {
    throw new Error("agent_settled report is wrong: " + JSON.stringify(report));
  }

  await active.handlers.get("session_shutdown")({}, active.ctx);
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
