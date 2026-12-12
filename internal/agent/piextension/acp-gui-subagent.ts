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
 *
 * The GUI also names a child-session root (`PI_ACP_SUBAGENT_HOME`). The tool
 * then persists every child's pi session under it, one directory per parent
 * session, instead of running with `--no-session`. A failed, interrupted or
 * cancelled run therefore keeps its tool results on disk and a later call can
 * continue the same child with `resume`, and a transient failure is retried
 * once automatically.
 */

import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync, readdirSync, unlinkSync } from "node:fs";
import { basename, isAbsolute, join } from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

const TOOL_NAME = "acp_gui_delegate";
const AGENT_ID_PREFIX = "gui-";
const AGENT_TYPE = "subagent";
const MAX_RESULT_CHARS = 40_000;
const MAX_STREAMED_CHARS = 2_000;
const MAX_TASK_CHARS = 8_000;
const MAX_PANEL_RESULT_CHARS = 8_000;
const KILL_GRACE_MS = 5_000;
/** The GUI hands the pick over in a file, named by this variable. */
const STATE_ENV = "PI_ACP_SUBAGENT_STATE";
const MAX_STATE_CHARS = 4_096;

/**
 * Root directory for children's pi sessions, one subdirectory per parent
 * session id. Unset (an app run without a data directory) keeps the old
 * ephemeral `--no-session` children, which cannot be continued.
 */
const HOME_ENV = "PI_ACP_SUBAGENT_HOME";
/** Extra automatic runs after a failure. One keeps a transient hiccup cheap. */
const MAX_RESUME_ATTEMPTS = 1;
/** The instruction a continued child gets when the caller writes none. */
const CONTINUE_PROMPT =
	"Continue the task from where you stopped. The earlier run was interrupted: keep the work that is already done, do not repeat finished steps, and finish the rest.";
/** Failures resuming cannot fix; another run would only cost tokens. */
const UNRECOVERABLE =
	/insufficient|quota|credit|401|403|unauthori[sz]ed|invalid[ _-]?api[ _-]?key|no such model|model not found|unknown model/i;
/** How often the extension looks for a continuation request from the GUI. */
const RESUME_POLL_MS = 1_000;
const MAX_REQUEST_CHARS = 4_096;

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
	/** An earlier run to continue; `task` is then the next instruction. */
	resume?: string;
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

function truncate(text: string, max: number): string {
	if (text.length <= max) return text;
	return `${text.slice(0, max)}\n\n[Output truncated: ${text.length - max} characters omitted.]`;
}

/** Bound the task copied into the panel entries; the tool call keeps the full text. */
function taskForPanel(task: string): string {
	return task.length <= MAX_TASK_CHARS ? task : `${task.slice(0, MAX_TASK_CHARS)}…`;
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
 * The model and reasoning effort the ACP GUI pinned for child runs, as pi's
 * `provider/id` pattern and a pi thinking level. The file is re-read on every
 * call because the user can change the pick while the conversation runs; a
 * missing, unreadable or malformed file means the child inherits both, as it
 * did before the picker existed.
 */
function pinnedState(): { model: string; thinking: string } {
	const empty = { model: "", thinking: "" };
	const path = (process.env[STATE_ENV] ?? "").trim();
	if (!path) return empty;
	try {
		const raw = readFileSync(path, "utf-8");
		if (raw.length > MAX_STATE_CHARS) return empty;
		const state = JSON.parse(raw) as { model?: unknown; thinking?: unknown };
		return {
			model: typeof state.model === "string" ? state.model.trim() : "",
			thinking: typeof state.thinking === "string" ? state.thinking.trim() : "",
		};
	} catch {
		return empty;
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

/**
 * Directory holding this parent conversation's child pi sessions. It is keyed
 * by the parent session id rather than the GUI's chat id, so a conversation
 * restored after a restart still finds the children its earlier turns
 * dispatched, and two conversations never share files. Empty when the GUI did
 * not name a root: the child then runs with `--no-session` as before.
 */
function childSessionDir(ctx: ExtensionContext): string {
	const home = (process.env[HOME_ENV] ?? "").trim();
	if (!home || !isAbsolute(home)) return "";
	let id = "";
	try {
		id = String(ctx.sessionManager?.getSessionId?.() ?? "").trim();
	} catch {
		// Fall through to the session file name.
	}
	if (!id) {
		try {
			id = basename(String(ctx.sessionManager?.getSessionFile?.() ?? "")).replace(/\.jsonl$/, "");
		} catch {
			// Keep the shared fallback directory below.
		}
	}
	const cleaned = id.replace(/[^A-Za-z0-9._-]/g, "_").replace(/^[._-]+/, "").slice(0, 96);
	return join(home, cleaned || "session");
}

/** The persisted pi session file of one child, or null when it has none yet. */
function childSessionFile(dir: string, id: string): string | null {
	if (!dir) return null;
	try {
		const name = readdirSync(dir).find((entry) => entry.endsWith(`_${id}.jsonl`));
		return name ? join(dir, name) : null;
	} catch {
		return null;
	}
}

/**
 * A continuation of an earlier child run. `gui-<uuid>` is the child's pi
 * session id; every tool result returns it so a later call can continue the
 * same child. The `.r<N>` suffix marks the N-th run, which is the record id the
 * Agents panel books, so each run keeps its own usage row while all of them
 * share one pi session.
 */
function parseResumeId(raw: string): { base: string; attempt: number } | null {
	const value = raw.trim();
	if (!value) return null;
	const match = /^(gui-[0-9a-z-]+)(?:\.r(\d+))?$/i.exec(value);
	if (!match) return null;
	const attempt = match[2] ? Math.max(1, Number(match[2])) : 1;
	return { base: match[1], attempt };
}

/** One spawned child pi, as the tool call and its progress updates see it. */
type ChildRun = {
	usage: ChildUsage;
	lastText: string;
	toolCalls: number;
	files: string[];
	model: string;
	stopReason: string;
	errorMessage: string;
	stderrTail: string;
	code: number | null;
	signal: NodeJS.Signals | null;
	spawnError?: Error;
	/** True only when this tool call's own cancel signal killed the child. */
	aborted: boolean;
};

/**
 * Spawn one child pi and stream its JSON events into `onProgress`. A fresh run
 * creates the session named by `opts.sessionId`; `resume` opens that session
 * instead and appends the new instruction, so finished tool calls survive an
 * interruption instead of being replayed from the start.
 */
async function runChild(opts: {
	cwd: string;
	dir: string;
	sessionId: string;
	resume: boolean;
	tools: string[];
	model: string;
	thinking: string;
	prompt: string;
	signal?: AbortSignal;
	onProgress: (run: ChildRun) => void;
}): Promise<ChildRun> {
	const run: ChildRun = {
		usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0, turns: 0, tokens: 0 },
		lastText: "",
		toolCalls: 0,
		files: [],
		model: opts.model,
		stopReason: "",
		errorMessage: "",
		stderrTail: "",
		code: null,
		signal: null,
		aborted: false,
	};
	const files = new Set<string>();
	const args = ["--mode", "json", "-p", "-ne", "--tools", opts.tools.join(",")];
	if (opts.dir) {
		// The session dir keeps children out of the user's own session list while
		// still persisting them; without a session an interrupted run could only
		// be replayed from the start.
		args.push("--session-dir", opts.dir);
		args.push(opts.resume ? "--session" : "--session-id", opts.sessionId);
	} else {
		args.push("--no-session");
	}
	if (opts.model) args.push("--model", opts.model);
	if (opts.thinking) args.push("--thinking", opts.thinking);
	// A continued child already has the original task in its history, so only a
	// fresh child gets the "Task:" prefix.
	args.push(opts.resume ? opts.prompt : `Task: ${opts.prompt}`);

	let buffer = "";
	let killTimer: ReturnType<typeof setTimeout> | undefined;
	let settled = false;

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
		if (!message || message.role !== "assistant") return;

		const parts = textFromParts(message.content);
		if (parts.text) run.lastText = parts.text;
		run.toolCalls += parts.toolCalls;
		for (const path of parts.paths) files.add(path);
		run.usage.turns += 1;
		const rawUsage = (message.usage ?? {}) as Record<string, unknown>;
		const input = numberField(rawUsage.input);
		const output = numberField(rawUsage.output);
		const cacheRead = numberField(rawUsage.cacheRead);
		const cacheWrite = numberField(rawUsage.cacheWrite);
		run.usage.input += input;
		run.usage.output += output;
		run.usage.cacheRead += cacheRead;
		run.usage.cacheWrite += cacheWrite;
		const cost = rawUsage.cost as { total?: unknown } | undefined;
		run.usage.cost += numberField(cost?.total);
		// pi's per-message total already counts cache reads, so prefer it and
		// fall back to the components the same way pi-acp's usage mapping does.
		run.usage.tokens += numberField(rawUsage.totalTokens) || input + output + cacheRead + cacheWrite;
		if (typeof message.model === "string" && message.model) run.model = message.model;
		if (typeof message.stopReason === "string") run.stopReason = message.stopReason;
		if (typeof message.errorMessage === "string") run.errorMessage = message.errorMessage;
		opts.onProgress(run);
	};

	const invocation = getPiInvocation(args);
	let proc: ReturnType<typeof spawn>;
	try {
		proc = spawn(invocation.command, invocation.args, {
			cwd: opts.cwd,
			stdio: ["ignore", "pipe", "pipe"],
			// Deliberately not detached: the child must stay in the agent's
			// process group so the GUI's group kill (on quit, on a forced
			// stop, or when pi dies on its own) reaps it instead of leaving
			// a pi and its bash tools burning tokens in the background.
			// A cancel therefore walks the tree itself, see terminate().
			detached: false,
		});
	} catch (error) {
		run.spawnError = error instanceof Error ? error : new Error(String(error));
		return run;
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
		run.aborted = true;
		terminate("SIGTERM");
		killTimer ??= setTimeout(() => terminate("SIGKILL"), KILL_GRACE_MS);
	};
	opts.signal?.addEventListener("abort", onAbort, { once: true });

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
				run.stderrTail = (run.stderrTail + chunk.toString("utf-8")).slice(-4_000);
			});
			proc.on("error", (error) => {
				if (!settled) {
					settled = true;
					resolve({ code: null, signal: null, spawnError: error });
				}
			});
			proc.on("close", (code, sig) => {
				if (!settled) {
					settled = true;
					resolve({ code, signal: sig });
				}
			});
		},
	);

	if (killTimer) clearTimeout(killTimer);
	opts.signal?.removeEventListener("abort", onAbort);
	// Flush a final line without a trailing newline.
	if (buffer.trim()) processLine(buffer);
	run.code = outcome.code;
	run.signal = outcome.signal;
	if (outcome.spawnError) run.spawnError = outcome.spawnError;
	run.files = [...files];
	return run;
}

/** The reasoning effort this run uses: the GUI's pick, else the parent's. */
function requestedThinking(ctx: ExtensionContext): string {
	const pinned = pinnedState();
	return pinned.thinking || (typeof ctx.thinkingLevel === "string" ? ctx.thinkingLevel : "");
}

/** The model this run uses: the GUI's pick, else the caller's, else the parent's. */
function requestedModelFor(ctx: ExtensionContext, requested?: string): string {
	const pinned = pinnedState();
	return pinned.model || (requested ?? "").trim() || (ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : "");
}

/**
 * One child run's terminal state, as both the tool call and the GUI's
 * continuation watcher report it. `cancelled` says this app aborted the child.
 */
function runOutcome(run: ChildRun, cancelled: boolean): { status: "completed" | "failed" | "aborted"; failure: string } {
	if (run.spawnError) {
		return { status: "failed", failure: `Failed to start the child pi: ${run.spawnError.message}` };
	}
	if (run.aborted || cancelled) {
		return { status: "aborted", failure: "The subagent was cancelled." };
	}
	if (run.code !== 0) {
		return {
			status: "failed",
			failure: run.errorMessage || run.stderrTail.trim() || `The child pi exited with code ${run.code}.`,
		};
	}
	if (run.stopReason === "error") {
		return { status: "failed", failure: run.errorMessage || "The child pi reported an error." };
	}
	if (run.stopReason === "aborted") {
		return { status: "aborted", failure: "The child pi run was aborted." };
	}
	return { status: "completed", failure: "" };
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
			task: taskForPanel(task),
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
			task: taskForPanel(task),
			...details,
			...modelFields(model),
			...turnFields(parentTurn),
			...(usage ? statsFields(usage) : {}),
		});
	};

	// The GUI cannot call a tool: ACP only lets it send prompts. To continue a
	// child from its Agents row it writes a request file next to the model-pick
	// state file, and this watcher runs the child itself. That keeps the run in
	// the agent's process group and its records in the parent session, and it
	// spends no parent turn.
	const resumeRequestPath = (): string => {
		const state = (process.env[STATE_ENV] ?? "").trim();
		if (!state) return "";
		return state.replace(/\.json$/, "") + "-resume.json";
	};

	// One run per child session at a time: a request that arrives while the
	// same child runs stays in the file and is picked up on a later tick.
	const runningSessions = new Set<string>();
	let pollTimer: ReturnType<typeof setInterval> | undefined;
	let pollCtx: ExtensionContext | null = null;
	// The run a request started, so a session switch can stop it instead of
	// letting the child finish into a session nobody shows anymore.
	let continuation: AbortController | null = null;

	const discardRequest = (path: string): void => {
		try {
			unlinkSync(path);
		} catch {
			// Already consumed by another tick.
		}
	};

	/**
	 * The run number a request books: the GUI's guess, unless an earlier run of
	 * the same child already used it (two clicks before the panel caught up).
	 */
	const attemptForRequest = (ctx: ExtensionContext, base: string, requested: number): number => {
		let used = 0;
		try {
			for (const entry of ctx.sessionManager?.getBranch?.() ?? []) {
				const data = (entry as { type?: unknown; data?: unknown })?.type === "custom" ? entry.data : null;
				const id = typeof (data as { id?: unknown })?.id === "string" ? (data as { id: string }).id : "";
				if (id !== base && !id.startsWith(`${base}.r`)) continue;
				used = Math.max(used, parseResumeId(id)?.attempt ?? 1);
			}
		} catch {
			// No branch to read: trust the request.
		}
		return Math.max(2, requested, used + 1);
	};

	const continueChild = async (
		ctx: ExtensionContext,
		target: { base: string; attempt: number },
		request: Record<string, unknown>,
	): Promise<void> => {
		const dir = childSessionDir(ctx);
		const requested = numberField(request.attempt);
		const id = `${target.base}.r${attemptForRequest(ctx, target.base, requested)}`;
		const task = typeof request.task === "string" ? request.task.trim() : "";
		const title = (typeof request.title === "string" ? request.title.trim() : "") || `Resume ${target.base}`;
		const panelTask = taskForPanel(task || CONTINUE_PROMPT);
		const thinking = requestedThinking(ctx);
		const requestedModel = requestedModelFor(ctx);
		const childModelInfo = (label: string): ChildModel => ({ thinking, ...splitModel(label) });
		const parentTurn = parentTurnOf(ctx);
		const startedAt = Date.now();
		if (!childSessionFile(dir, target.base)) {
			announce(id, title, panelTask, "failed", childModelInfo(requestedModel), parentTurn);
			record(
				id,
				title,
				panelTask,
				"failed",
				{ error: `No persisted subagent session ${target.base}.`, startedAt, completedAt: Date.now() },
				childModelInfo(requestedModel),
				parentTurn,
			);
			return;
		}
		announce(id, title, panelTask, "started", childModelInfo(requestedModel), parentTurn);
		// The row's button carries no tool choice, so the child keeps the default
		// read-only set; a task that has to write needs the parent's resume call.
		const controller = new AbortController();
		continuation = controller;
		let run: ChildRun;
		try {
			run = await runChild({
				cwd: ctx.cwd,
				dir,
				sessionId: target.base,
				resume: true,
				tools: [...DEFAULT_TOOLS],
				model: requestedModel,
				thinking,
				prompt: task || CONTINUE_PROMPT,
				signal: controller.signal,
				onProgress: () => {
					// No tool card to stream into: the panel shows the final record.
				},
			});
		} finally {
			if (continuation === controller) continuation = null;
		}
		const outcome = runOutcome(run, false);
		const childModel = run.model || requestedModel;
		const body = run.lastText.trim();
		announce(id, title, panelTask, outcome.status, childModelInfo(childModel), parentTurn, run.usage);
		record(
			id,
			title,
			panelTask,
			outcome.status,
			{
				...(body ? { result: truncate(body, MAX_PANEL_RESULT_CHARS) } : {}),
				...(outcome.failure ? { error: outcome.failure } : {}),
				startedAt,
				completedAt: Date.now(),
			},
			childModelInfo(childModel),
			parentTurn,
			run.usage,
		);
	};

	const processResumeRequest = async (ctx: ExtensionContext): Promise<void> => {
		const path = resumeRequestPath();
		if (!path) return;
		let raw = "";
		try {
			raw = readFileSync(path, "utf-8");
		} catch {
			return;
		}
		if (raw.length > MAX_REQUEST_CHARS) {
			discardRequest(path);
			return;
		}
		let request: Record<string, unknown>;
		try {
			const parsed = JSON.parse(raw) as unknown;
			if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
				discardRequest(path);
				return;
			}
			request = parsed as Record<string, unknown>;
		} catch {
			discardRequest(path);
			return;
		}
		const target = parseResumeId(typeof request.id === "string" ? request.id : "");
		if (!target) {
			discardRequest(path);
			return;
		}
		if (runningSessions.has(target.base)) return;
		// Consume before awaiting: the next tick must not start the same run.
		discardRequest(path);
		runningSessions.add(target.base);
		try {
			await continueChild(ctx, target, request);
		} finally {
			runningSessions.delete(target.base);
		}
	};

	const ensurePolling = (): void => {
		if (pollTimer || !resumeRequestPath()) return;
		pollTimer = setInterval(() => {
			const ctx = pollCtx;
			if (!ctx) return;
			void processResumeRequest(ctx).catch(() => {});
		}, RESUME_POLL_MS);
		// The poller must not keep the host alive on its own.
		(pollTimer as { unref?: () => void }).unref?.();
	};

	pi.on("session_start", (_event, ctx: ExtensionContext) => {
		pollCtx = ctx;
		ensurePolling();
	});
	pi.on("session_shutdown", () => {
		if (pollTimer) clearInterval(pollTimer);
		pollTimer = undefined;
		pollCtx = null;
		continuation?.abort();
	});

	pi.registerTool({
		name: TOOL_NAME,
		label: "Delegate to subagent",
		description: [
			"Run a self-contained task in an isolated child pi and return its summary.",
			"The child starts with a fresh context, no extensions,",
			`and the tools you pass (default: ${DEFAULT_TOOLS.join(", ")}).`,
			"Its pi session is kept under the app's data directory, so a failed or interrupted run can be continued with resume, and a transient failure is retried once automatically.",
			"Use it for long, independent work that would otherwise fill the parent context,",
			"or to get a second pass from a fresh context. The child cannot ask questions,",
			"so the task must contain everything it needs: goal, scope, constraints, done criteria.",
			"ACP GUI may pin the child's model and reasoning effort in its composer; those picks win over the model argument.",
		].join(" "),
		promptSnippet:
			"Delegate a self-contained task to an isolated child pi and receive its summary",
		promptGuidelines: [
			`Use ${TOOL_NAME} only for tasks that are large enough to keep out of this context; passing a one-line task to it wastes tokens.`,
			`${TOOL_NAME} returns the child's final message and a short run summary, not its transcript.`,
			`When a result says the run failed or was interrupted, continue it with the resume id that result returned instead of repeating the task: finished tool calls are not redone.`,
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
						"Model pattern for the child. Default: the parent's active model, unless ACP GUI pinned one in its composer.",
				}),
			),
			resume: Type.Optional(
				Type.String({
					description:
						"Id of an earlier subagent run to continue. The child keeps its history, so task is the next instruction; pass the same tools as the original call.",
				}),
			),
		}),

		async execute(_toolCallId, params, signal, onUpdate, ctx: ExtensionContext) {
			const input = params as SubagentParams;
			const resumeText = String(input.resume ?? "").trim();
			const resume = resumeText ? parseResumeId(resumeText) : null;
			if (resumeText && !resume) {
				return {
					content: [
						{
							type: "text",
							text: `Unknown subagent id ${JSON.stringify(resumeText)}: pass the id an earlier ${TOOL_NAME} result returned.`,
						},
					],
					details: {},
					isError: true,
				};
			}
			const task = String(input.task ?? "").trim();
			if (!task && !resume) {
				return { content: [{ type: "text", text: "Task is empty." }], details: {}, isError: true };
			}

			const tools = normalizeTools(input.tools);
			// The child inherits the parent's thinking level and model unless the
			// caller asks for another model; report what it actually runs with so
			// the panel can show the child's provider, model and effort. A model or
			// effort pinned in the GUI wins over both: they are the user's settings
			// for every child, and letting a call override them would make the pick
			// unreliable.
			const thinking = requestedThinking(ctx);
			const requestedModel = requestedModelFor(ctx, input.model);
			const childModelInfo = (label: string): ChildModel => ({ thinking, ...splitModel(label) });
			// A tool call means the conversation is live; make sure the continuation
			// watcher runs even if this process missed session_start.
			pollCtx = ctx;
			ensurePolling();
			// Which parent round dispatched this worker, so the Agents row can
			// say where in the conversation it came from.
			const parentTurn = parentTurnOf(ctx);
			const dir = childSessionDir(ctx);

			const baseId = resume ? resume.base : AGENT_ID_PREFIX + randomUUID();
			const attempt = resume ? resume.attempt + 1 : 1;
			// Each run books its own record id, so the Agents panel and the usage
			// ledger keep the first run's tokens apart from a continuation's.
			const id = attempt === 1 ? baseId : `${baseId}.r${attempt}`;
			const title =
				input.title?.trim() || firstLine(task || (resume ? `Resume ${baseId}` : ""), 80) || TOOL_NAME;
			const description = title;
			const panelTask = taskForPanel(task || CONTINUE_PROMPT);
			const startedAt = Date.now();

			if (resume && !childSessionFile(dir, baseId)) {
				return {
					content: [
						{
							type: "text",
							text: `No persisted subagent session ${baseId}: it ran without a session directory, or the app's data directory changed. Start a new ${TOOL_NAME} call instead.`,
						},
					],
					details: {},
					isError: true,
				};
			}

			if (signal?.aborted) {
				announce(id, description, panelTask, "aborted", childModelInfo(requestedModel), parentTurn);
				record(
					id,
					description,
					panelTask,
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

			announce(id, description, panelTask, "started", childModelInfo(requestedModel), parentTurn);
			onUpdate?.({
				content: [
					{
						type: "text",
						text: attempt > 1 ? `Subagent continued: ${title}` : `Subagent started: ${title}`,
					},
				],
				details: { subagentId: id, status: "started", runs: attempt },
			});

			const usage: ChildUsage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0, turns: 0, tokens: 0 };
			const files = new Set<string>();
			// A child without a session cannot be continued; it also has nothing to
			// retry against, so a failure stays a failure.
			const maxRuns = 1 + (dir ? MAX_RESUME_ATTEMPTS : 0);
			let runs = 0;
			let continuing = Boolean(resume);
			let prompt = task || CONTINUE_PROMPT;
			let lastText = "";
			let toolCalls = 0;
			let childModel = requestedModel;
			let exitCode: number | null = null;
			let exitSignal: NodeJS.Signals | null = null;
			let status: "completed" | "failed" | "aborted" = "completed";
			let failure = "";

			while (runs < maxRuns) {
				runs += 1;
				const run = await runChild({
					cwd: ctx.cwd,
					dir,
					sessionId: baseId,
					resume: continuing,
					tools,
					model: requestedModel,
					thinking,
					prompt,
					signal,
					onProgress: (current) => {
						const text = current.lastText.trim();
						onUpdate?.({
							content: [
								{
									type: "text",
									text: text ? truncate(text, MAX_STREAMED_CHARS) : `Subagent running: ${title}`,
								},
							],
							details: {
								subagentId: id,
								status: "started",
								turns: current.usage.turns,
								toolCalls: current.toolCalls,
								runs,
							},
						});
					},
				});

				usage.input += run.usage.input;
				usage.output += run.usage.output;
				usage.cacheRead += run.usage.cacheRead;
				usage.cacheWrite += run.usage.cacheWrite;
				usage.cost += run.usage.cost;
				usage.turns += run.usage.turns;
				usage.tokens += run.usage.tokens;
				toolCalls += run.toolCalls;
				for (const file of run.files) files.add(file);
				if (run.lastText.trim()) lastText = run.lastText;
				if (run.model) childModel = run.model;
				exitCode = run.code;
				exitSignal = run.signal;

				const outcome = runOutcome(run, Boolean(signal?.aborted));
				status = outcome.status;
				failure = outcome.failure;
				if (status === "completed") break;
				// A user cancel wins over continuing: stop where the user stopped and
				// leave the resume hint in the result for a later call.
				if (run.aborted || signal?.aborted) break;
				if (runs >= maxRuns) break;
				if (!childSessionFile(dir, baseId)) break;
				// A bad key, a missing model or empty credits will fail again.
				if (UNRECOVERABLE.test(failure)) break;
				continuing = true;
				prompt = CONTINUE_PROMPT;
				onUpdate?.({
					content: [{ type: "text", text: `Subagent failed, continuing the same child: ${failure}` }],
					details: { subagentId: id, status: "started", runs },
				});
			}

			const durationMs = Date.now() - startedAt;
			const body = lastText.trim() || (status === "completed" ? "(the subagent produced no output)" : "");
			// The child reports the model it actually ran, which can differ from
			// the requested one when the parent left the pick to pi.
			const finalModel = childModelInfo(childModel);
			announce(id, description, panelTask, status, finalModel, parentTurn, usage);
			record(
				id,
				description,
				panelTask,
				status,
				{
					...(body ? { result: truncate(body, MAX_PANEL_RESULT_CHARS) } : {}),
					...(failure ? { error: failure } : {}),
					startedAt,
					completedAt: Date.now(),
				},
				finalModel,
				parentTurn,
				usage,
			);

			const resumable = childSessionFile(dir, baseId) !== null;
			const summary = [
				`[subagent ${status} · ${(durationMs / 1000).toFixed(1)}s · ${usage.turns} turns · ${toolCalls} tool calls` +
					(files.size > 0 ? ` · ${files.size} files` : "") +
					(childModel ? ` · ${childModel}` : "") +
					(runs > 1 ? ` · ${runs} runs` : "") +
					"]",
				failure ? `error: ${failure}` : "",
			]
				.filter(Boolean)
				.join("\n");
			// A failed run that kept its pi session can be continued instead of
			// replayed; the parent only needs the id from this result.
			const resumeHint =
				resumable && status !== "completed"
					? `Resume: ${TOOL_NAME}({"resume":${JSON.stringify(id)},"task":"continue the task","tools":${JSON.stringify(tools.join(","))}})`
					: "";

			const text = truncate([body, summary, resumeHint].filter(Boolean).join("\n\n"), MAX_RESULT_CHARS);
			return {
				content: [{ type: "text", text }],
				details: {
					subagentId: id,
					sessionId: dir ? baseId : "",
					resume: resumable ? id : "",
					status,
					title,
					model: childModel,
					exitCode,
					signal: exitSignal,
					durationMs,
					runs,
					usage,
					toolCalls,
					files: [...files],
				},
				isError: status !== "completed",
			};
		},
	});
}
