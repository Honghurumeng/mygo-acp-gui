import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import * as readline from 'node:readline'
import { getPiCommand, shouldUseShellForPiCommand } from './command.js'

export class PiRpcSpawnError extends Error {
  /** Underlying spawn error code, e.g. ENOENT, EACCES */
  code?: string

  constructor(message: string, opts?: { code?: string; cause?: unknown }) {
    super(message)
    this.name = 'PiRpcSpawnError'
    this.code = opts?.code
    ;(this as any).cause = opts?.cause
  }
}

const ESC = String.fromCharCode(0x1b)
const CSI = String.fromCharCode(0x9b)

const ANSI_ESCAPE_REGEX = new RegExp(
  `[${ESC}${CSI}][[\\]()#;?]*(?:[0-9]{1,4}(?:;[0-9]{0,4})*)?[0-9A-ORZcf-nqry=><]`,
  'g'
)

function stripAnsi(s: string): string {
  // Basic ANSI escape stripping (colors, cursor movement, etc.)
  return s.replace(ANSI_ESCAPE_REGEX, '')
}

type PiRpcCommand =
  | { type: 'prompt'; id?: string; message: string; images?: unknown[] }
  | { type: 'abort'; id?: string }
  | { type: 'get_state'; id?: string }
  // Model
  | { type: 'get_available_models'; id?: string }
  | { type: 'set_model'; id?: string; provider: string; modelId: string }
  // Thinking
  | { type: 'get_available_thinking_levels'; id?: string }
  | {
      type: 'set_thinking_level'
      id?: string
      level: 'off' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
    }
  // Modes
  | { type: 'set_follow_up_mode'; id?: string; mode: 'all' | 'one-at-a-time' }
  | { type: 'set_steering_mode'; id?: string; mode: 'all' | 'one-at-a-time' }
  // Compaction
  | { type: 'compact'; id?: string; customInstructions?: string }
  | { type: 'set_auto_compaction'; id?: string; enabled: boolean }
  // Session
  | { type: 'get_session_stats'; id?: string }
  | { type: 'set_session_name'; id?: string; name: string }
  | { type: 'export_html'; id?: string; outputPath?: string }
  | { type: 'switch_session'; id?: string; sessionPath: string }
  | { type: 'new_session'; id?: string; parentSession?: string }
  | { type: 'fork'; id?: string; entryId: string }
  | { type: 'clone'; id?: string }
  | { type: 'get_fork_messages'; id?: string }
  // Messages
  | { type: 'get_messages'; id?: string }
  // Session entries (messages + custom entries) and the active branch leaf
  | { type: 'get_entries'; id?: string; since?: string }
  // Commands
  | { type: 'get_commands'; id?: string }

type PiRpcResponse = {
  type: 'response'
  id?: string
  command: string
  success: boolean
  data?: unknown
  error?: string
}

type PiExtensionUiResponse =
  | { id: string; value: string }
  | { id: string; confirmed: boolean }
  | { id: string; cancelled: true }

export type PiRpcEvent = Record<string, unknown>

/** Result of a pi-side session transition (`new_session` / `fork` / `clone`). */
export type PiRpcSessionSwitch = {
  /** An extension handler cancelled the switch; the active session is unchanged. */
  cancelled: boolean
  /** `fork` only: text of the user message being forked from. */
  text?: string
}

/**
 * pi rejected a command (`success: false`). This is a normal command-level
 * refusal (e.g. forking an unsaved session), not a transport failure, so
 * callers can map it to `-32600` instead of an internal error.
 */
export class PiRpcCommandError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'PiRpcCommandError'
  }
}

type SpawnParams = {
  cwd: string
  /** Optional override for `pi` executable name/path */
  piCommand?: string
  /** If set, pi will persist the session to this exact file (via `--session <path>`). */
  sessionPath?: string
  /**
   * Additional workspace roots (ACP `additionalDirectories`). Communicated to pi via
   * `--append-system-prompt` since pi has no native multi-root workspace support.
   */
  additionalDirectories?: readonly string[]
  /**
   * Path to a generated MCP config passed to pi-mcp-adapter via `--mcp-config`, which the adapter
   * reads as its pi-global config source — so we never write into pi's own `<cwd>/.pi/` config
   * namespace. Only set when the adapter is installed: see the spawn note below.
   */
  mcpConfigPath?: string
  /** Extra environment for the pi child (e.g. the client's combiner session URL). */
  env?: Record<string, string>
  /** Per-request RPC timeout (ms). Falls back to {@link DEFAULT_RPC_TIMEOUT_MS} when unset. */
  rpcTimeoutMs?: number
}

/**
 * Build the system-prompt text describing the session's workspace root set.
 * pi appends this to its system prompt so the model treats the additional
 * directories as part of the user's workspace.
 */
export function buildWorkspaceRootsPrompt(cwd: string, dirs: readonly string[]): string {
  return [
    '<workspace_roots>',
    `Primary working directory: ${cwd}`,
    "Additional workspace roots (also part of the user's workspace):",
    ...dirs.map(dir => `- ${dir}`),
    '</workspace_roots>',
    "The user's workspace spans the primary working directory and the additional workspace roots listed above. Treat files under the additional roots as part of the workspace: read, search, and edit them using absolute paths. Relative paths still resolve against the primary working directory."
  ].join('\n')
}

export type PiRpcExitInfo = { code: number | null; signal: NodeJS.Signals | null }

/**
 * What pi did with a `prompt` command (see pi's `docs/rpc-commands.md`).
 *
 * `success: true` only means the prompt was accepted, queued, or handled; the
 * disposition is what tells the adapter whether a run started and therefore
 * whether an `agent_settled` event will follow.
 */
export type PiPromptDisposition = 'started' | 'queued' | 'handled'

/** Default per-request timeout (ms). Generous so legitimately slow commands (e.g. compaction) finish. */
const DEFAULT_RPC_TIMEOUT_MS = 120_000

const MAX_STDERR_TAIL = 4096

export class PiRpcProcess {
  private readonly child: ChildProcessWithoutNullStreams
  private readonly pending = new Map<
    string,
    { resolve: (v: PiRpcResponse) => void; reject: (e: unknown) => void; timer?: NodeJS.Timeout }
  >()
  private eventHandlers: Array<(ev: PiRpcEvent) => void> = []
  private exitHandlers: Array<(info: PiRpcExitInfo) => void> = []
  private readonly preludeLines: string[] = []
  private readonly rpcTimeoutMs: number
  private stderrTail = ''
  private exitError: Error | null = null

  private constructor(child: ChildProcessWithoutNullStreams, rpcTimeoutMs?: number) {
    this.child = child

    this.rpcTimeoutMs =
      typeof rpcTimeoutMs === 'number' && Number.isFinite(rpcTimeoutMs) && rpcTimeoutMs > 0
        ? rpcTimeoutMs
        : DEFAULT_RPC_TIMEOUT_MS

    const rl = readline.createInterface({ input: child.stdout })
    rl.on('line', line => {
      if (!line.trim()) return
      let msg: any
      try {
        msg = JSON.parse(line)
      } catch {
        // pi may emit a human-readable prelude on stdout before NDJSON starts.
        // Capture it so the ACP adapter can surface it on session start.
        const cleaned = stripAnsi(String(line)).trimEnd()
        if (cleaned) this.preludeLines.push(cleaned)
        return
      }

      if (msg?.type === 'response') {
        const id = typeof msg.id === 'string' ? msg.id : undefined
        if (id) {
          const pending = this.pending.get(id)
          if (pending) {
            this.pending.delete(id)
            if (pending.timer) clearTimeout(pending.timer)
            pending.resolve(msg as PiRpcResponse)
            return
          }
        }
      }

      for (const h of this.eventHandlers) h(msg as PiRpcEvent)
    })

    // Kept so an early exit (e.g. pi rejecting a CLI flag) reports pi's own message instead of a
    // downstream "write after a stream was destroyed".
    child.stderr.on('data', (chunk: Buffer) => {
      this.stderrTail = (this.stderrTail + chunk.toString('utf-8')).slice(-MAX_STDERR_TAIL)
    })

    child.on('exit', (code, signal) => {
      const stderr = stripAnsi(this.stderrTail).trim()
      const err = new Error(`pi process exited (code=${code}, signal=${signal})${stderr ? `: ${stderr}` : ''}`)
      this.exitError = err
      this.rejectAllPending(err)
      // Notify higher layers (e.g. PiAcpSession) so an in-flight turn awaiting `agent_settled`
      // doesn't hang forever when pi dies mid-turn.
      const handlers = this.exitHandlers.slice()
      for (const h of handlers) {
        try {
          h({ code: code ?? null, signal: signal ?? null })
        } catch {
          // best effort
        }
      }
    })

    child.on('error', err => {
      this.rejectAllPending(err)
    })
  }

  private rejectAllPending(err: unknown): void {
    for (const [, p] of this.pending) {
      if (p.timer) clearTimeout(p.timer)
      p.reject(err)
    }
    this.pending.clear()
  }

  static async spawn(params: SpawnParams): Promise<PiRpcProcess> {
    // On Windows, npm commonly creates pi.cmd / pi.bat launcher scripts.
    const cmd = getPiCommand(params.piCommand)

    // Speed/robustness for ACP:
    // - themes are irrelevant in rpc mode and can be noisy/slow to load.
    // Keep extensions + prompt templates enabled because ACP users may rely on them
    // (e.g. MCP extensions, prompt templates for workflows).
    const args = ['--mode', 'rpc', '--no-themes']
    if (params.sessionPath) args.push('--session', params.sessionPath)
    // `--mcp-config` is pi-mcp-adapter's registered flag. pi matches leftover `--` flags against the
    // flags of loaded extensions and exits (all modes) on any unmatched one, so callers must only
    // pass this when the adapter is installed (writeMcpConfigForPi).
    if (params.mcpConfigPath) args.push('--mcp-config', params.mcpConfigPath)

    // Workspace roots go through `--append-system-prompt`, which pi resolves from a
    // file when the argument is an existing path. Using a temp file (instead of inline
    // text) sidesteps shell-quoting issues for long multi-line text, which matters
    // because pi.cmd on Windows must be spawned with shell mode.
    let workspaceRootsDir: string | null = null
    if (params.additionalDirectories && params.additionalDirectories.length > 0) {
      workspaceRootsDir = mkdtempSync(join(tmpdir(), 'pi-acp-'))
      const promptFile = join(workspaceRootsDir, 'workspace-roots.txt')
      writeFileSync(promptFile, buildWorkspaceRootsPrompt(params.cwd, params.additionalDirectories), 'utf-8')
      args.push('--append-system-prompt', shouldUseShellForPiCommand(cmd) ? `"${promptFile}"` : promptFile)
    }

    const removeWorkspaceRootsDir = () => {
      if (!workspaceRootsDir) return
      try {
        rmSync(workspaceRootsDir, { recursive: true, force: true })
      } catch {
        // best effort; the file lives in the OS temp dir
      }
      workspaceRootsDir = null
    }

    const child = spawn(cmd, args, {
      cwd: params.cwd,
      stdio: 'pipe',
      // Mark the spawned pi as running under the ACP adapter so the bundled pi extension
      // (subagent → plan bridge) activates here but stays inert in a normal terminal `pi`.
      env: { ...process.env, ...params.env, PI_ACP: '1' },
      shell: shouldUseShellForPiCommand(cmd)
    })

    // Remove the temp file when the subprocess goes away; pi may re-read it on
    // resource reloads, so it must live exactly as long as the process.
    child.on('exit', removeWorkspaceRootsDir)
    child.on('error', removeWorkspaceRootsDir)

    // Ensure spawn failures (e.g. ENOENT when pi isn't installed) are surfaced as a
    // deterministic error instead of later EPIPE/internal-error noise.
    try {
      await new Promise<void>((resolve, reject) => {
        const onSpawn = () => {
          cleanup()
          resolve()
        }
        const onError = (err: any) => {
          cleanup()
          reject(err)
        }
        const cleanup = () => {
          child.off('spawn', onSpawn)
          child.off('error', onError)
        }

        child.once('spawn', onSpawn)
        child.once('error', onError)
      })
    } catch (e: any) {
      removeWorkspaceRootsDir()
      const code = typeof e?.code === 'string' ? e.code : undefined
      if (code === 'ENOENT') {
        throw new PiRpcSpawnError(
          `Could not start pi: executable not found (command: ${cmd}). Pi needs to be installed before it can run in ACP clients. Install it via \`npm install -g @earendil-works/pi-coding-agent\` or ensure \`pi\` is on your PATH. Then try again.`,
          { code, cause: e }
        )
      }

      if (code === 'EACCES') {
        throw new PiRpcSpawnError(`Could not start pi: permission denied (command: ${cmd}).`, { code, cause: e })
      }

      throw new PiRpcSpawnError(`Could not start pi (command: ${cmd}).`, { code, cause: e })
    }

    const proc = new PiRpcProcess(child, params.rpcTimeoutMs)

    // Best-effort handshake.
    // Important: pi may emit a get_state response pointing at a sessionFile in a directory
    // that is created lazily. Create the parent dir up-front to avoid later parse errors
    // when we call commands like export_html.
    try {
      const state = (await proc.getState()) as any
      const sessionFile = typeof state?.sessionFile === 'string' ? state.sessionFile : null
      if (sessionFile) {
        const { mkdirSync } = await import('node:fs')
        const { dirname } = await import('node:path')
        mkdirSync(dirname(sessionFile), { recursive: true })
      }
    } catch {
      // ignore for now
    }

    return proc
  }

  onEvent(handler: (ev: PiRpcEvent) => void): () => void {
    this.eventHandlers.push(handler)
    return () => {
      this.eventHandlers = this.eventHandlers.filter(h => h !== handler)
    }
  }

  /** Subscribe to pi process exit. Fires once when the subprocess exits (crash, kill, or normal). */
  onExit(handler: (info: PiRpcExitInfo) => void): () => void {
    this.exitHandlers.push(handler)
    return () => {
      this.exitHandlers = this.exitHandlers.filter(h => h !== handler)
    }
  }

  dispose(signal: NodeJS.Signals | number = 'SIGTERM'): void {
    if (this.child.killed) return
    try {
      this.child.kill(signal as any)
    } catch {
      // ignore
    }
  }

  /**
   * Human-readable stdout lines emitted before RPC NDJSON begins (e.g. Context/Skills/Extensions info).
   * Themes are typically noisy/less useful for ACP, so callers can filter as needed.
   */
  consumePreludeLines(): string[] {
    const lines = this.preludeLines.splice(0, this.preludeLines.length)
    return lines
  }

  async prompt(message: string, images: unknown[] = []): Promise<PiPromptDisposition | undefined> {
    const res = await this.request({ type: 'prompt', message, images })
    if (!res.success) throw new Error(`pi prompt failed: ${res.error ?? JSON.stringify(res.data)}`)
    const disposition = (res.data as { disposition?: unknown } | null | undefined)?.disposition
    // Unknown or missing dispositions are treated as "no information": the
    // caller keeps waiting for the events instead of guessing a settlement.
    return disposition === 'started' || disposition === 'queued' || disposition === 'handled' ? disposition : undefined
  }

  async abort(): Promise<void> {
    const res = await this.request({ type: 'abort' })
    if (!res.success) throw new Error(`pi abort failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async getState(): Promise<unknown> {
    const res = await this.request({ type: 'get_state' })
    if (!res.success) throw new Error(`pi get_state failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async getAvailableModels(): Promise<unknown> {
    const res = await this.request({ type: 'get_available_models' })
    if (!res.success) throw new Error(`pi get_available_models failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async setModel(provider: string, modelId: string): Promise<unknown> {
    const res = await this.request({ type: 'set_model', provider, modelId })
    if (!res.success) throw new Error(`pi set_model failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async getAvailableThinkingLevels(): Promise<unknown> {
    const res = await this.request({ type: 'get_available_thinking_levels' })
    if (!res.success) {
      throw new Error(`pi get_available_thinking_levels failed: ${res.error ?? JSON.stringify(res.data)}`)
    }
    return res.data
  }

  async setThinkingLevel(level: 'off' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'): Promise<void> {
    const res = await this.request({ type: 'set_thinking_level', level })
    if (!res.success) throw new Error(`pi set_thinking_level failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async setFollowUpMode(mode: 'all' | 'one-at-a-time'): Promise<void> {
    const res = await this.request({ type: 'set_follow_up_mode', mode })
    if (!res.success) throw new Error(`pi set_follow_up_mode failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async setSteeringMode(mode: 'all' | 'one-at-a-time'): Promise<void> {
    const res = await this.request({ type: 'set_steering_mode', mode })
    if (!res.success) throw new Error(`pi set_steering_mode failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async compact(customInstructions?: string): Promise<unknown> {
    const res = await this.request({ type: 'compact', customInstructions })
    if (!res.success) throw new Error(`pi compact failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async setAutoCompaction(enabled: boolean): Promise<void> {
    const res = await this.request({ type: 'set_auto_compaction', enabled })
    if (!res.success) throw new Error(`pi set_auto_compaction failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async getSessionStats(): Promise<unknown> {
    const res = await this.request({ type: 'get_session_stats' })
    if (!res.success) throw new Error(`pi get_session_stats failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async setSessionName(name: string): Promise<void> {
    const res = await this.request({ type: 'set_session_name', name })
    if (!res.success) throw new Error(`pi set_session_name failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  async exportHtml(outputPath?: string): Promise<{ path: string }> {
    const res = await this.request({ type: 'export_html', outputPath })
    if (!res.success) throw new Error(`pi export_html failed: ${res.error ?? JSON.stringify(res.data)}`)
    const data: any = res.data
    return { path: String(data?.path ?? '') }
  }

  async switchSession(sessionPath: string): Promise<void> {
    const res = await this.request({ type: 'switch_session', sessionPath })
    if (!res.success) throw new Error(`pi switch_session failed: ${res.error ?? JSON.stringify(res.data)}`)
  }

  /**
   * Start a fresh session inside this pi process. The active pi session id changes;
   * callers must re-read `get_state` and re-key the ACP session.
   */
  async newSession(parentSession?: string): Promise<PiRpcSessionSwitch> {
    const res = await this.request({ type: 'new_session', ...(parentSession ? { parentSession } : {}) })
    if (!res.success) throw new PiRpcCommandError(`pi new_session failed: ${res.error ?? JSON.stringify(res.data)}`)
    const data = res.data as { cancelled?: unknown } | null | undefined
    return { cancelled: Boolean(data?.cancelled) }
  }

  /** Fork a new session from an earlier user message on the active branch. */
  async fork(entryId: string): Promise<PiRpcSessionSwitch> {
    const res = await this.request({ type: 'fork', entryId })
    if (!res.success) throw new PiRpcCommandError(`pi fork failed: ${res.error ?? JSON.stringify(res.data)}`)
    const data = res.data as { cancelled?: unknown; text?: unknown } | null | undefined
    return {
      cancelled: Boolean(data?.cancelled),
      ...(typeof data?.text === 'string' ? { text: data.text } : {})
    }
  }

  /** User messages available to `fork`, each with the stable pi entry id. */
  async getForkMessages(): Promise<Array<{ entryId: string; text: string }>> {
    const res = await this.request({ type: 'get_fork_messages' })
    if (!res.success) {
      throw new PiRpcCommandError(`pi get_fork_messages failed: ${res.error ?? JSON.stringify(res.data)}`)
    }
    const data = res.data as { messages?: unknown } | null | undefined
    const raw = Array.isArray(data?.messages) ? data.messages : []
    const messages: Array<{ entryId: string; text: string }> = []
    for (const item of raw) {
      const rec = item as { entryId?: unknown; text?: unknown } | null | undefined
      if (typeof rec?.entryId !== 'string' || !rec.entryId) continue
      messages.push({ entryId: rec.entryId, text: typeof rec.text === 'string' ? rec.text : '' })
    }
    return messages
  }

  /** Duplicate the active branch into a new session at the current position. */
  async clone(): Promise<PiRpcSessionSwitch> {
    const res = await this.request({ type: 'clone' })
    if (!res.success) throw new PiRpcCommandError(`pi clone failed: ${res.error ?? JSON.stringify(res.data)}`)
    const data = res.data as { cancelled?: unknown } | null | undefined
    return { cancelled: Boolean(data?.cancelled) }
  }

  async getMessages(): Promise<unknown> {
    const res = await this.request({ type: 'get_messages' })
    if (!res.success) throw new Error(`pi get_messages failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  /**
   * All persisted session entries plus the active branch's leaf id. Custom entries
   * (`acp:subagents`, `subagents:record`, `acp:plan`) are only discoverable here: pi does not
   * re-emit them as `entry_appended` when a session is restored.
   */
  async getEntries(since?: string): Promise<{ entries: unknown[]; leafId: string | null }> {
    // `since` is a durable cursor: pi returns only the entries appended after
    // that id, so a per-turn lookup costs one small response instead of the
    // whole session file.
    const res = await this.request({ type: 'get_entries', ...(since ? { since } : {}) })
    if (!res.success) throw new Error(`pi get_entries failed: ${res.error ?? JSON.stringify(res.data)}`)
    const data = res.data as { entries?: unknown; leafId?: unknown } | null | undefined
    return {
      entries: Array.isArray(data?.entries) ? data.entries : [],
      leafId: typeof data?.leafId === 'string' ? data.leafId : null
    }
  }

  async getCommands(): Promise<unknown> {
    const res = await this.request({ type: 'get_commands' })
    if (!res.success) throw new Error(`pi get_commands failed: ${res.error ?? JSON.stringify(res.data)}`)
    return res.data
  }

  async sendExtensionUiResponse(response: PiExtensionUiResponse): Promise<void> {
    await this.writeLine(`${JSON.stringify({ type: 'extension_ui_response', ...response })}\n`)
  }

  private request(cmd: PiRpcCommand): Promise<PiRpcResponse> {
    const id = crypto.randomUUID()
    const withId = { ...cmd, id }

    const line = `${JSON.stringify(withId)}\n`

    return new Promise<PiRpcResponse>((resolve, reject) => {
      // Guard against a request that never gets a correlated response (e.g. pi emits an
      // uncorrelated parse error with no id). Without this the awaiting handler hangs and the
      // pending entry leaks. Settles on response id or child exit before this ever fires.
      const timer = setTimeout(() => {
        if (this.pending.delete(id)) {
          reject(new Error(`pi RPC request timed out after ${this.rpcTimeoutMs}ms (command: ${cmd.type})`))
        }
      }, this.rpcTimeoutMs)
      if (typeof timer.unref === 'function') timer.unref()

      this.pending.set(id, { resolve, reject, timer })

      void this.writeLine(line).catch(error => {
        const entry = this.pending.get(id)
        if (entry?.timer) clearTimeout(entry.timer)
        this.pending.delete(id)
        reject(error)
      })
    })
  }

  private writeLine(line: string): Promise<void> {
    return new Promise<void>((resolve, reject) => {
      if (this.exitError) {
        reject(this.exitError)
        return
      }
      try {
        this.child.stdin.write(line, error => {
          if (error) {
            reject(error)
            return
          }

          resolve()
        })
      } catch (error: unknown) {
        reject(error)
      }
    })
  }
}
