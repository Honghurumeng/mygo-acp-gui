/**
 * ACP GUI subagent extension — managed by ACP GUI; do not edit.
 *
 * ACP GUI writes this file into pi's user extensions directory
 * (`<agent-dir>/extensions/acp-gui-subagent.ts`) before probing agents, so every
 * `pi --mode rpc` process the vendored pi-acp starts gets the `acp_gui_delegate`
 * tool without patching the adapter or its spawn arguments.
 *
 * The tool runs a child `pi` in an isolated context (fresh session, no
 * extensions, a tool subset), streams its progress into the parent tool call,
 * and returns the child's final text plus a short run summary. Lifecycle
 * records go through `pi.appendEntry` as `acp:subagents` and `subagents:record`
 * custom entries: pi-acp already decodes those into ACP plan entries, so the
 * GUI's Agents panel works even when the pi-acp bridge extension is not
 * installed.
 *
 * The extension is inert outside ACP: pi-acp exports `PI_ACP=1` to the pi
 * process it drives, and a terminal `pi` never sets it.
 *
 * The GUI's composer can pin the model and reasoning effort children run with.
 * It writes that pick to the file named by `PI_ACP_SUBAGENT_STATE` (one file
 * per conversation, set when the process is started) and rewrites it when the
 * pick changes, so every tool call reads the current value instead of the one
 * the process booted with.
 */

import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { basename } from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

const TOOL_NAME = "acp_gui_delegate";
const AGENT_ID_PREFIX = "gui-";
const AGENT_TYPE = "subagent";
const MAX_STREAMED_CHARS = 2_000;
const KILL_GRACE_MS = 5_000;
/** The GUI hands the pick over in a file, named by this variable. */
const STATE_ENV = "PI_ACP_SUBAGENT_STATE";
const MAX_STATE_CHARS = 4_096;

/** Built-in tools a child gets when the parent does not ask for a subset. */
const DEFAULT_TOOLS = ["read", "grep", "find", "ls", "bash"];
const ALLOWED_TOOLS = new Set([...DEFAULT_TOOLS, "edit", "write"]);

type ChildUsage = {
	input: number;
	output: number;
	cacheRead: number;
	cacheWrite: number;
	cost: number;
	turns: number;
	tokens: number;
};

/**
 * The provider, model and reasoning effort a child runs with, when they are
 * known. The panel shows them beside the worker's name, so they travel with
 * the lifecycle entries instead of only inside the tool result.
 */
type ChildModel = { provider?: string; model?: string; thinking?: string };

/**
 * Cumulative token counters for one child, as the GUI's agent row shows them
 * once the run is over. The row prints the total and the tooltip breaks it
 * down; the entry keeps only the counters that are non-zero.
 */
type ChildStats = {
	tokens: number;
	inputTokens: number;
	outputTokens: number;
	cacheReadTokens: number;
	cacheWriteTokens: number;
};

type ChildMessagePart = { type?: unknown; text?: unknown; name?: unknown; arguments?: unknown };
type ChildMessage = {
	role?: unknown;
	content?: unknown;
	usage?: Record<string, unknown>;
	model?: unknown;
	stopReason?: unknown;
	errorMessage?: unknown;
};

type SubagentParams = {
	task: string;
	title?: string;
	model?: string;
	tools?: string;
};

/** Node/Bun invocation of the pi currently running this extension. */
function getPiInvocation(args: string[]): { command: string; args: string[] } {
	const currentScript = process.argv[1];
	if (currentScript && !currentScript.startsWith("/$bunfs/root/") && !/^[A-Za-z]:[\\/]~BUN[\\/]root[\\/]/.test(currentScript)) {
		try {
			if (existsSync(currentScript)) {
				return { command: process.execPath, args: [currentScript, ...args] };
			}
		} catch {
			// Fall through to the executable checks below.
		}
	}
	const execName = basename(process.execPath).toLowerCase();
	if (!/^(node|bun)(\.exe)?$/.test(execName)) {
		// A compiled pi binary: spawn it again with the flags only.
		return { command: process.execPath, args };
	}
	return { command: "pi", args };
}

/**
 * Live descendant pids of `pid`, read from the OS. Only the cancel path needs
 * this: the child shares the agent's process group (see the spawn call), so a
 * group signal would hit the ACP agent too, and `proc.kill` stops at the child
 * while its bash tool descendants survive.
 *
 * Best effort and bounded: `ps` runs synchronously for a few milliseconds, and
 * a pid that is recycled inside the kill grace window could be signalled for
 * nothing. Both are acceptable for an explicit user cancel.
 */
function collectDescendants(pid: number): number[] {
	try {
		const out = execFileSync("ps", ["-A", "-o", "pid=,ppid="], { encoding: "utf-8", timeout: 2_000 });
		const children = new Map<number, number[]>();
		for (const line of out.split("\n")) {
			const [child, parent] = line.trim().split(/\s+/).map(Number);
			if (!child || !parent || child === pid) continue;
			const siblings = children.get(parent);
			if (siblings) siblings.push(child);
			else children.set(parent, [child]);
		}
		const found = new Set<number>();
		const queue = [pid];
		while (queue.length > 0) {
			for (const child of children.get(queue.pop() as number) ?? []) {
				if (found.has(child)) continue;
				found.add(child);
				queue.push(child);
			}
		}
		return [...found];
	} catch {
		return [];
	}
}

function firstLine(text: string, max = 80): string {
	const line = text.split(/\r?\n/, 1)[0].trim();
	return line.length > max ? `${line.slice(0, max - 1)}…` : line;
}

/** Bounds live progress only: the final result reaches the caller whole. */
function truncate(text: string, max: number): string {
	if (text.length <= max) return text;
	return `${text.slice(0, max)}\n\n[Output truncated: ${text.length - max} characters omitted.]`;
}

/**
 * Split pi's `provider/model` label. The parent's active model and the child's
 * reported `message.model` both use that shape; a bare model id or a custom
 * `--model` pattern keeps the whole string as the model.
 */
function splitModel(label: string): ChildModel {
	const trimmed = label.trim();
	if (!trimmed) return {};
	const slash = trimmed.indexOf("/");
	if (slash <= 0 || slash === trimmed.length - 1) return { model: trimmed };
	return { provider: trimmed.slice(0, slash), model: trimmed.slice(slash + 1) };
}

/**
 * The model and reasoning effort the ACP GUI chose for child runs, as pi's
 * `provider/id` pattern and a pi thinking level. `bound` says the GUI handed
 * this conversation a state file path: from then on the composer's choice is
 * the user's decision, and "inherit" is a decision too (the child must follow
 * the parent model, not the model argument). The file is re-read on every
 * call because the user can change the pick while the conversation runs; a
 * missing, unreadable or malformed file still means inherit.
 */
function pinnedState(): { bound: boolean; model: string; thinking: string } {
	const path = (process.env[STATE_ENV] ?? "").trim();
	if (!path) return { bound: false, model: "", thinking: "" };
	const inherit = { bound: true, model: "", thinking: "" };
	try {
		const raw = readFileSync(path, "utf-8");
		if (raw.length > MAX_STATE_CHARS) return inherit;
		const state = JSON.parse(raw) as { model?: unknown; thinking?: unknown };
		return {
			bound: true,
			model: typeof state.model === "string" ? state.model.trim() : "",
			thinking: typeof state.thinking === "string" ? state.thinking.trim() : "",
		};
	} catch {
		return inherit;
	}
}

/** Keep the entry payload free of empty strings. */
function modelFields(model: ChildModel): ChildModel {
	const out: ChildModel = {};
	if (model.provider) out.provider = model.provider;
	if (model.model) out.model = model.model;
	if (model.thinking) out.thinking = model.thinking;
	return out;
}

/** Flatten the accumulated counters into the entry payload, dropping zeros. */
function statsFields(usage: ChildUsage): Partial<ChildStats> {
	const out: Partial<ChildStats> = {};
	if (usage.tokens > 0) out.tokens = usage.tokens;
	if (usage.input > 0) out.inputTokens = usage.input;
	if (usage.output > 0) out.outputTokens = usage.output;
	if (usage.cacheRead > 0) out.cacheReadTokens = usage.cacheRead;
	if (usage.cacheWrite > 0) out.cacheWriteTokens = usage.cacheWrite;
	return out;
}

/**
 * The parent chat turn this call runs in: how many user prompts the parent
 * session has already seen. The Agents row says which round dispatched the
 * worker, and unlike pi's per-run turn index this number spans the whole
 * session, so it still makes sense in a restored conversation. Returns 0 when
 * the branch cannot be read (the row then omits it).
 */
function parentTurnOf(ctx: ExtensionContext): number {
	try {
		const branch = ctx.sessionManager?.getBranch?.();
		if (!branch) return 0;
		let turns = 0;
		for (const entry of branch) {
			if (entry?.type === "message" && entry.message?.role === "user") turns += 1;
		}
		return turns;
	} catch {
		return 0;
	}
}

function numberField(value: unknown): number {
	return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function textFromParts(content: unknown): { text: string; toolCalls: number; paths: string[] } {
	let text = "";
	let toolCalls = 0;
	const paths: string[] = [];
	if (!Array.isArray(content)) return { text, toolCalls, paths };
	for (const raw of content as ChildMessagePart[]) {
		if (raw?.type === "text" && typeof raw.text === "string") {
			text += raw.text;
			continue;
		}
		if (raw?.type === "toolCall") {
			toolCalls += 1;
			const args = raw.arguments as Record<string, unknown> | undefined;
			const path = args?.path ?? args?.file_path;
			if (typeof path === "string" && path) paths.push(path);
		}
	}
	return { text, toolCalls, paths };
}

function normalizeTools(value: string | undefined): string[] {
	if (!value) return [...DEFAULT_TOOLS];
	const requested = value
		.split(",")
		.map((name) => name.trim())
		.filter((name) => ALLOWED_TOOLS.has(name));
	return requested.length > 0 ? requested : [...DEFAULT_TOOLS];
}

export default function (pi: ExtensionAPI): void {
	// Outside the adapter there is nothing to delegate to and the pi-acp plan
	// bridge would not forward our entries anyway. Stay inert in a terminal pi.
	if (process.env.PI_ACP !== "1") return;

	/** Append a custom entry, tolerating an older pi or a session-less context. */
	const append = (customType: string, data: unknown): void => {
		try {
			pi.appendEntry(customType, data);
		} catch {
			// Best effort: the tool result is still useful without panel state.
		}
	};

	// `task` is not part of pi-subagents' own record shape. pi-acp passes it through in
	// `_meta.piAcp.subagent`, so the GUI can show the exact prompt in its detail dialog
	// while the panel row keeps the short title. `parentTurn` says which parent round
	// dispatched the worker, and the token counters only travel with the final entries:
	// the row shows a finished run's usage, not a ticking number.
	const turnFields = (parentTurn: number): { parentTurn?: number } =>
		parentTurn > 0 ? { parentTurn } : {};
	const announce = (
		id: string,
		description: string,
		task: string,
		status: string,
		model: ChildModel,
		parentTurn: number,
		usage?: ChildUsage,
	): void => {
		append("acp:subagents", {
			id,
			type: AGENT_TYPE,
			description,
			status,
			task,
			...modelFields(model),
			...turnFields(parentTurn),
			...(usage ? statsFields(usage) : {}),
		});
	};
	const record = (
		id: string,
		description: string,
		task: string,
		status: string,
		details: { result?: string; error?: string; startedAt: number; completedAt: number },
		model: ChildModel,
		parentTurn: number,
		usage?: ChildUsage,
	): void => {
		append("subagents:record", {
			id,
			type: AGENT_TYPE,
			description,
			status,
			task,
			...details,
			...modelFields(model),
			...turnFields(parentTurn),
			...(usage ? statsFields(usage) : {}),
		});
	};

	pi.registerTool({
		name: TOOL_NAME,
		label: "Delegate to subagent",
		description: [
			"Run a self-contained task in an isolated child pi and return its summary.",
			"The child starts with a fresh context, its own session (not persisted), no extensions,",
			`and the tools you pass (default: ${DEFAULT_TOOLS.join(", ")}).`,
			"Use it for long, independent work that would otherwise fill the parent context,",
			"or to get a second pass from a fresh context. The child cannot ask questions,",
			"so the task must contain everything it needs: goal, scope, constraints, done criteria.",
			"ACP GUI sets the child's model and reasoning effort in its composer: inherit follows the parent's current model and effort, a pick overrides it, and either choice wins over the model argument.",
		].join(" "),
		promptSnippet:
			"Delegate a self-contained task to an isolated child pi and receive its summary",
		promptGuidelines: [
			`Use ${TOOL_NAME} only for tasks that are large enough to keep out of this context; passing a one-line task to it wastes tokens.`,
			`${TOOL_NAME} returns the child's final message and a short run summary, not its transcript.`,
		],
		parameters: Type.Object({
			task: Type.String({
				description: "Complete, self-contained task: goal, scope, constraints, and what done looks like.",
			}),
			title: Type.Optional(Type.String({ description: "Short label shown in the subagent list." })),
			tools: Type.Optional(
				Type.String({
					description: `Comma-separated child tool names. Default: ${DEFAULT_TOOLS.join(",")}. Allowed: ${[...ALLOWED_TOOLS].join(",")}.`,
				}),
			),
			model: Type.Optional(
				Type.String({
					description:
						"Model pattern for the child. Default: the parent's active model. Under ACP GUI the composer's setting (inherit or a pinned model) is the user's choice and always wins, so this argument is ignored there.",
				}),
			),
		}),

		async execute(_toolCallId, params, signal, onUpdate, ctx: ExtensionContext) {
			const input = params as SubagentParams;
			const task = String(input.task ?? "").trim();
			if (!task) {
				return { content: [{ type: "text", text: "Task is empty." }], details: {}, isError: true };
			}

			const title = input.title?.trim() || firstLine(task);
			const tools = normalizeTools(input.tools);
			const id = AGENT_ID_PREFIX + randomUUID();
			const startedAt = Date.now();
			// The child inherits the parent's thinking level and model unless the
			// GUI composer chose otherwise; report what it actually runs with so
			// the panel can show the child's provider, model and effort. In a GUI
			// conversation the composer's choice is the user's decision, and
			// "inherit" is one of the choices: the child follows the parent model
			// and the model argument must not override it. Only when no GUI state
			// is bound (another ACP client, an older GUI) may a call ask for a
			// different model.
			const pinned = pinnedState();
			const thinking = pinned.thinking || (typeof ctx.thinkingLevel === "string" ? ctx.thinkingLevel : "");
			const parentModel = ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : "";
			const requestedModel = pinned.bound
				? pinned.model || parentModel
				: input.model?.trim() || parentModel;
			const childModelInfo = (label: string): ChildModel => ({ thinking, ...splitModel(label) });
			// Which parent round dispatched this worker, so the Agents row can
			// say where in the conversation it came from.
			const parentTurn = parentTurnOf(ctx);

			if (signal?.aborted) {
				announce(id, title, task, "aborted", childModelInfo(requestedModel), parentTurn);
				record(
					id,
					title,
					task,
					"aborted",
					{
						error: "The subagent was cancelled before it started.",
						startedAt,
						completedAt: Date.now(),
					},
					childModelInfo(requestedModel),
					parentTurn,
				);
				return { content: [{ type: "text", text: "Cancelled before the subagent started." }], details: {}, isError: true };
			}

			announce(id, title, task, "started", childModelInfo(requestedModel), parentTurn);
			onUpdate?.({
				content: [{ type: "text", text: `Subagent started: ${title}` }],
				details: { subagentId: id, status: "started" },
			});

			const args = ["--mode", "json", "-p", "--no-session", "-ne", "--tools", tools.join(",")];
			if (requestedModel) args.push("--model", requestedModel);
			if (thinking) args.push("--thinking", thinking);
			args.push(`Task: ${task}`);

			const usage: ChildUsage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0, turns: 0, tokens: 0 };
			const files = new Set<string>();
			let lastText = "";
			let toolCalls = 0;
			let stopReason = "";
			let errorMessage = "";
			let childModel = requestedModel;
			let stderrTail = "";
			let buffer = "";
			let aborted = false;
			let settled = false;
			let killTimer: ReturnType<typeof setTimeout> | undefined;

			const invocation = getPiInvocation(args);
			let proc: ReturnType<typeof spawn>;
			try {
				proc = spawn(invocation.command, invocation.args, {
					cwd: ctx.cwd,
					stdio: ["ignore", "pipe", "pipe"],
					// Deliberately not detached: the child must stay in the agent's
					// process group so the GUI's group kill (on quit, on a forced
					// stop, or when pi dies on its own) reaps it instead of leaving
					// a pi and its bash tools burning tokens in the background.
					// A cancel therefore walks the tree itself, see terminate().
					detached: false,
				});
			} catch (error) {
				const message = error instanceof Error ? error.message : String(error);
				announce(id, title, task, "failed", childModelInfo(childModel), parentTurn);
				record(
					id,
					title,
					task,
					"failed",
					{
						error: `Failed to start the child pi: ${message}`,
						startedAt,
						completedAt: Date.now(),
					},
					childModelInfo(childModel),
					parentTurn,
				);
				return {
					content: [{ type: "text", text: `Failed to start the subagent: ${message}` }],
					details: { subagentId: id, status: "failed" },
					isError: true,
				};
			}

			// Descendants are remembered because they are reparented to init once the
			// child exits, so a second walk before the SIGKILL would miss them.
			const descendants = new Set<number>();
			const terminate = (sig: NodeJS.Signals) => {
				const pid = proc.pid;
				if (!pid) return;
				if (process.platform === "win32") {
					// No signals to forward: /T is the only way to reach the tree.
					try {
						spawn("taskkill", ["/pid", String(pid), "/T", "/F"], {
							stdio: "ignore",
							windowsHide: true,
						}).on("error", () => {
							try {
								proc.kill();
							} catch {
								// Already gone.
							}
						});
					} catch {
						// Already gone.
					}
					return;
				}
				for (const child of collectDescendants(pid)) descendants.add(child);
				const send = (target: number) => {
					try {
						process.kill(target, sig);
					} catch {
						// Already gone.
					}
				};
				send(pid);
				for (const child of descendants) send(child);
			};

			const onAbort = () => {
				aborted = true;
				terminate("SIGTERM");
				killTimer ??= setTimeout(() => terminate("SIGKILL"), KILL_GRACE_MS);
			};
			signal?.addEventListener("abort", onAbort, { once: true });

			const streamUpdate = () => {
				const text = lastText.trim();
				onUpdate?.({
					content: [
						{
							type: "text",
							text: text ? truncate(text, MAX_STREAMED_CHARS) : `Subagent running: ${title}`,
						},
					],
					details: { subagentId: id, status: "started", turns: usage.turns, toolCalls },
				});
			};

			const processLine = (line: string) => {
				if (!line.trim()) return;
				let event: any;
				try {
					event = JSON.parse(line);
				} catch {
					return;
				}
				if (event?.type !== "message_end") return;
				const message = event.message as ChildMessage | undefined;
				if (!message) return;

				if (message.role === "assistant") {
					const parts = textFromParts(message.content);
					if (parts.text) lastText = parts.text;
					toolCalls += parts.toolCalls;
					for (const path of parts.paths) files.add(path);
					usage.turns += 1;
					const rawUsage = (message.usage ?? {}) as Record<string, unknown>;
					const input = numberField(rawUsage.input);
					const output = numberField(rawUsage.output);
					const cacheRead = numberField(rawUsage.cacheRead);
					const cacheWrite = numberField(rawUsage.cacheWrite);
					usage.input += input;
					usage.output += output;
					usage.cacheRead += cacheRead;
					usage.cacheWrite += cacheWrite;
					const cost = rawUsage.cost as { total?: unknown } | undefined;
					usage.cost += numberField(cost?.total);
					// pi's per-message total already counts cache reads, so prefer it and
					// fall back to the components the same way pi-acp's usage mapping does.
					usage.tokens += numberField(rawUsage.totalTokens) || input + output + cacheRead + cacheWrite;
					if (typeof message.model === "string" && message.model) childModel = message.model;
					if (typeof message.stopReason === "string") stopReason = message.stopReason;
					if (typeof message.errorMessage === "string") errorMessage = message.errorMessage;
					streamUpdate();
				}
			};

			const outcome = await new Promise<{ code: number | null; signal: NodeJS.Signals | null; spawnError?: Error }>(
				(resolve) => {
					proc.stdout?.on("data", (chunk: Buffer) => {
						buffer += chunk.toString("utf-8");
						let index = buffer.indexOf("\n");
						while (index >= 0) {
							processLine(buffer.slice(0, index));
							buffer = buffer.slice(index + 1);
							index = buffer.indexOf("\n");
						}
					});
					proc.stderr?.on("data", (chunk: Buffer) => {
						stderrTail = (stderrTail + chunk.toString("utf-8")).slice(-4_000);
					});
					proc.on("error", (error) => {
						if (!settled) {
							settled = true;
							resolve({ code: null, signal: null, spawnError: error });
						}
					});
					proc.on("close", (code, signal) => {
						if (!settled) {
							settled = true;
							resolve({ code, signal });
						}
					});
				},
			);

			if (killTimer) clearTimeout(killTimer);
			signal?.removeEventListener("abort", onAbort);
			// Flush a final line without a trailing newline.
			if (buffer.trim()) processLine(buffer);

			const durationMs = Date.now() - startedAt;
			let status: "completed" | "failed" | "aborted" = "completed";
			let failure = "";
			if (outcome.spawnError) {
				status = "failed";
				failure = `Failed to start the child pi: ${outcome.spawnError.message}`;
			} else if (aborted || signal?.aborted) {
				status = "aborted";
				failure = "The subagent was cancelled.";
			} else if (outcome.code !== 0) {
				status = "failed";
				failure = errorMessage || stderrTail.trim() || `The child pi exited with code ${outcome.code}.`;
			} else if (stopReason === "error") {
				status = "failed";
				failure = errorMessage || "The child pi reported an error.";
			} else if (stopReason === "aborted") {
				status = "aborted";
				failure = "The child pi run was aborted.";
			}

			const body = lastText.trim() || (status === "completed" ? "(the subagent produced no output)" : "");
			// The child reports the model it actually ran, which can differ from
			// the requested one when the parent left the pick to pi.
			const finalModel = childModelInfo(childModel);
			announce(id, title, task, status, finalModel, parentTurn, usage);
			record(
				id,
				title,
				task,
				status,
				{
					...(body ? { result: body } : {}),
					...(failure ? { error: failure } : {}),
					startedAt,
					completedAt: Date.now(),
				},
				finalModel,
				parentTurn,
				usage,
			);

			const summary = [
				`[subagent ${status} · ${(durationMs / 1000).toFixed(1)}s · ${usage.turns} turns · ${toolCalls} tool calls` +
					(files.size > 0 ? ` · ${files.size} files` : "") +
					(childModel ? ` · ${childModel}` : "") +
					"]",
				failure ? `error: ${failure}` : "",
			]
				.filter(Boolean)
				.join("\n");

			// The whole result goes to the parent: the parent asked for that answer,
			// and cutting it would hide work the child already paid for. The panel
			// record carries the same full text, so the dialog matches what the
			// parent model saw.
			const text = [body, summary].filter(Boolean).join("\n\n");
			return {
				content: [{ type: "text", text }],
				details: {
					subagentId: id,
					status,
					title,
					model: childModel,
					exitCode: outcome.code,
					signal: outcome.signal,
					durationMs,
					usage,
					toolCalls,
					files: [...files],
				},
				isError: status !== "completed",
			};
		},
	});
}
