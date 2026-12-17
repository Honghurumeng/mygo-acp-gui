// Minimal pi host for the acp_gui_delegate model-choice test.
//
// The parent mode imports the real extension, binds (or clears) the GUI state
// variable, calls the tool with a model argument, and prints the `--model` and
// `--thinking` flags the spawned child actually received. The child mode plays
// the child pi: it records its argv and emits one NDJSON message_end event.

import { readFileSync, writeFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

const childArgs = process.argv.slice(2);
if (childArgs.includes("--mode") && childArgs.includes("json")) {
  const argsFile = process.env.PI_SUBAGENT_TEST_ARGS_FILE;
  if (argsFile) writeFileSync(argsFile, JSON.stringify(childArgs));
  process.stdout.write(
    JSON.stringify({
      type: "message_end",
      message: {
        role: "assistant",
        content: [{ type: "text", text: "ok" }],
        usage: { input: 10, output: 5, totalTokens: 15, cost: { total: 0.001 } },
        model: "reported/child",
        stopReason: "stop",
      },
    }) + "\n",
  );
  process.exit(0);
}

const extensionPath = process.env.PI_SUBAGENT_TEST_EXTENSION;
if (!extensionPath) throw new Error("PI_SUBAGENT_TEST_EXTENSION is not set");
const argsFile = process.env.PI_SUBAGENT_TEST_ARGS_FILE;
if (!argsFile) throw new Error("PI_SUBAGENT_TEST_ARGS_FILE is not set");

process.env.PI_ACP = "1";
const statePath = process.env.PI_SUBAGENT_TEST_STATE_PATH ?? "";
if (statePath) process.env.PI_ACP_SUBAGENT_STATE = statePath;
else delete process.env.PI_ACP_SUBAGENT_STATE;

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

let tool;
const pi = {
  registerTool(def) {
    tool = def;
  },
  appendEntry() {},
  on() {},
};
mod.default(pi);
if (!tool || tool.name !== "acp_gui_delegate") {
  throw new Error("extension did not register acp_gui_delegate");
}

const params = { task: "probe", title: "probe" };
const modelArg = process.env.PI_SUBAGENT_TEST_MODEL_ARG ?? "";
if (modelArg) params.model = modelArg;

const result = await tool.execute("call-1", params, undefined, undefined, {
  cwd: process.cwd(),
  thinkingLevel: process.env.PI_SUBAGENT_TEST_PARENT_THINKING || "low",
  model: { provider: "fake", id: "parent" },
  sessionManager: { getBranch: () => [] },
});
if (!result) throw new Error("tool returned nothing");

const args = JSON.parse(readFileSync(argsFile, "utf-8"));
console.log(
  JSON.stringify({
    ok: true,
    args,
    resultText: result.content?.[0]?.text ?? "",
  }),
);
