// Minimal pi host for the acp_gui_delegate extension integration test.
//
// The parent mode imports the real extension, registers the tool, and calls it.
// The extension spawns `node <this file> --mode json ...`, so the child mode
// below plays the child pi and emits one NDJSON message_end event. The test
// checks the >40k result reaches the parent unchanged and that the panel
// records keep the full task/result instead of a preview.

import { pathToFileURL } from "node:url";

const childArgs = process.argv.slice(2);
if (childArgs.includes("--mode") && childArgs.includes("json")) {
  const size = Number(process.env.PI_SUBAGENT_TEST_RESULT_CHARS || "0");
  const result = "result-head\n" + "r".repeat(size) + "\nresult-tail";
  process.stdout.write(
    JSON.stringify({
      type: "message_end",
      message: {
        role: "assistant",
        content: [{ type: "text", text: result }],
        usage: { input: 100, output: 200, totalTokens: 300, cost: { total: 0.01 } },
        model: "fake/child",
        stopReason: "stop",
      },
    }) + "\n",
  );
  process.exit(0);
}

const extensionPath = process.env.PI_SUBAGENT_TEST_EXTENSION;
if (!extensionPath) throw new Error("PI_SUBAGENT_TEST_EXTENSION is not set");

process.env.PI_ACP = "1";

let mod;
try {
  mod = await import(pathToFileURL(extensionPath).href);
} catch (error) {
  // Node without TypeScript type stripping cannot load the .ts extension
  // directly; let the Go test skip instead of reporting a false failure.
  if (/Unknown file extension.*\.ts|type stripping|strip-types/i.test(String(error))) {
    console.error(String(error));
    process.exit(77);
  }
  throw error;
}

const entries = [];
let tool;
const pi = {
  registerTool(def) {
    tool = def;
  },
  appendEntry(customType, data) {
    entries.push({ customType, data });
  },
  on() {},
};
mod.default(pi);
if (!tool || tool.name !== "acp_gui_delegate") {
  throw new Error("extension did not register acp_gui_delegate");
}

const task = "task-head\n" + "t".repeat(45000) + "\ntask-tail";
const updates = [];
const result = await tool.execute(
  "call-1",
  { task, title: "long-content" },
  undefined,
  (update) => updates.push(update),
  {
    cwd: process.cwd(),
    thinkingLevel: "off",
    model: { provider: "fake", id: "parent" },
    sessionManager: { getBranch: () => [] },
  },
);

if (!result || result.isError) throw new Error("tool failed: " + JSON.stringify(result));
const text = result.content?.[0]?.text ?? "";
if (!text.startsWith("result-head\n") || !text.includes("\nresult-tail")) {
  throw new Error("parent result is missing the full child output");
}
const parentResultLength = text.length;
if (parentResultLength <= 40000) {
  throw new Error(`parent result is too short (${parentResultLength} chars)`);
}
if (
  !updates.some(
    (update) =>
      typeof update?.content?.[0]?.text === "string" &&
      update.content[0].text.includes("[Output truncated:"),
  )
) {
  throw new Error("running progress was not bounded to the 2k preview");
}

const started = entries.find((entry) => entry.customType === "acp:subagents" && entry.data.status === "started");
const record = entries.find((entry) => entry.customType === "subagents:record" && entry.data.status === "completed");
if (!started || started.data.task !== task) {
  throw new Error("started panel entry did not keep the full task");
}
if (!record || record.data.task !== task) {
  throw new Error("final panel entry did not keep the full task");
}
if (record.data.result !== "result-head\n" + "r".repeat(45000) + "\nresult-tail") {
  throw new Error("final panel entry did not keep the full result");
}
console.log(
  JSON.stringify({
    ok: true,
    taskLength: task.length,
    parentResultLength,
    panelResultLength: record.data.result.length,
  }),
);
