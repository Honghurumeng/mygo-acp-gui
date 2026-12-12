import type {
  AgentSideConnection,
  ClientCapabilities,
  ContentBlock,
  McpServer,
  PermissionOption,
  SessionUpdate,
  ToolCallContent,
  ToolCallLocation,
  ToolKind,
  Usage
} from '@agentclientprotocol/sdk'
import { RequestError } from '@agentclientprotocol/sdk'
import { readFileSync } from 'node:fs'
import { isAbsolute, resolve as resolvePath } from 'node:path'
import { PiRpcProcess, PiRpcSpawnError, type PiRpcEvent } from '../pi-rpc/process.js'
import { maybeAuthRequiredError } from './auth-required.js'
import { SessionStore } from './session-store.js'
import { expandSlashCommand, type FileSlashCommand } from './slash-commands.js'
import { fallbackTitleFromText } from './fallback-title.js'
import {
  bashCommand,
  bashExitCode,
  bashOutputDelta,
  bashResultText,
  bashTerminalContent,
  bashTerminalExitMeta,
  bashTerminalInfoMeta,
  bashTerminalOutputMeta,
  isBashTool
} from './translate/bash.js'
import { toolResultToText, toToolCallTitle } from './translate/pi-tools.js'
import { failedTurnNotice } from './translate/pi-messages.js'
import { activeBranchEntries } from './replay-history.js'
import { getPiAcpDebug } from './pi-acp-settings.js'
import {
  SUBAGENT_PLAN_CUSTOM_TYPE,
  SUBAGENT_RECORD_CUSTOM_TYPE,
  mergeSubagent,
  parseSubagentEntry,
  parseSubagentRecord,
  statusRank,
  toPlanEntries,
  type BridgeSubagent
} from './subagent-plan.js'
import {
  PLAN_CUSTOM_TYPE,
  applyPlanEntry,
  newPlanState,
  parsePlanEntry,
  toPlanEntries as toCribPlanEntries
} from './plan-bridge.js'

type PiAcpNoticeKind = 'queue' | 'auto_retry' | 'auto_compaction' | 'unsupported' | 'turn_error'

type SessionCreateParams = {
  cwd: string
  mcpServers: McpServer[]
  conn: AgentSideConnection
  fileCommands?: import('./slash-commands.js').FileSlashCommand[]
  piCommand?: string
  /** ACP additionalDirectories: extra workspace roots beyond cwd (absolute paths). */
  additionalDirectories?: string[]
  /** Path to the generated MCP config temp file, passed to pi via `--mcp-config`. */
  mcpConfigPath?: string
  /** Extra environment for the pi child (see `combinerEnvFor`). */
  env?: Record<string, string>
  /** Cleanup for the generated MCP config temp file, invoked when the session is closed. */
  mcpConfigCleanup?: () => void
  /** Full ACP client capabilities from initialize, used to gate wire features (terminals, plan, fs). */
  clientCapabilities?: ClientCapabilities
  /** Per-request pi RPC timeout (ms); falls back to the process default when unset. */
  rpcTimeoutMs?: number
  /** Announce a fallback title from the first prompt. Only new sessions set this. */
  announceFallbackTitle?: boolean
}

export type StopReason = 'end_turn' | 'cancelled' | 'error'

type QueuedTurn = {
  message: string
  images: unknown[]
  /**
   * Whether this prompt ever became the running turn. A prompt cancelled while
   * still queued never appended a user message, so it must not claim one.
   */
  started: boolean
  /**
   * Whether pi consumed this prompt without starting a run (an extension
   * command or an input hook). Such a prompt wrote no user message, even
   * though it was the running turn, so it must not claim one either.
   */
  handled: boolean
  /** Usage pi reported for this turn, set when it settles. */
  usage?: Usage
  resolve: (reason: StopReason) => void
  reject: (err: unknown) => void
}

/**
 * The running turn. A queued prompt becomes the pending turn itself (not a
 * copy), so the usage it settles with lands on the object its `prompt()`
 * continuation reads.
 */
type PendingTurn = QueuedTurn

type PermissionResponse = Awaited<ReturnType<AgentSideConnection['requestPermission']>>

const CONFIRM_PERMISSION_OPTIONS: PermissionOption[] = [
  { optionId: 'yes', name: 'Yes', kind: 'allow_once' },
  { optionId: 'no', name: 'No', kind: 'reject_once' }
]
const EXTENSION_UI_RAW_INPUT_KEYS = ['title', 'message', 'options', 'placeholder', 'prefill'] as const
const CHOICE_OPTION_PREFIX = 'choice-'

function tokenCount(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? Math.trunc(value) : 0
}

/**
 * Map pi's `Usage` (input/output/cache/reasoning/totalTokens) to ACP's
 * per-turn `Usage`. Returns undefined when pi has not reported any tokens yet
 * (providers often report zeros until the response completes).
 */
function toAcpUsage(raw: unknown): Usage | undefined {
  if (!raw || typeof raw !== 'object') return undefined

  const pi = raw as {
    input?: unknown
    output?: unknown
    cacheRead?: unknown
    cacheWrite?: unknown
    reasoning?: unknown
    totalTokens?: unknown
  }

  const inputTokens = tokenCount(pi.input)
  const outputTokens = tokenCount(pi.output)
  const cachedReadTokens = tokenCount(pi.cacheRead)
  const cachedWriteTokens = tokenCount(pi.cacheWrite)
  const thoughtTokens = tokenCount(pi.reasoning)
  const totalTokens = tokenCount(pi.totalTokens) || inputTokens + outputTokens + cachedReadTokens + cachedWriteTokens

  if (totalTokens === 0) return undefined

  return {
    totalTokens,
    inputTokens,
    outputTokens,
    ...(thoughtTokens > 0 ? { thoughtTokens } : {}),
    ...(cachedReadTokens > 0 ? { cachedReadTokens } : {}),
    ...(cachedWriteTokens > 0 ? { cachedWriteTokens } : {})
  }
}

/** Adds two optional token counters, keeping zero absent. */
function addOptionalTokens(a: number | null | undefined, b: number | null | undefined): number | undefined {
  const sum = (a ?? 0) + (b ?? 0)
  return sum > 0 ? sum : undefined
}

/**
 * Session-wide token totals from pi's `get_session_stats`. They are
 * authoritative: pi sums every persisted usage entry, including turns run
 * before this ACP session and tool-loop responses. Missing or zero totals
 * return undefined so clients fall back to their own accumulation.
 */
function toSessionTokens(raw: unknown): Record<string, number> | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const stats = raw as {
    input?: unknown
    output?: unknown
    cacheRead?: unknown
    cacheWrite?: unknown
    total?: unknown
  }
  const inputTokens = tokenCount(stats.input)
  const outputTokens = tokenCount(stats.output)
  const cachedReadTokens = tokenCount(stats.cacheRead)
  const cachedWriteTokens = tokenCount(stats.cacheWrite)
  const totalTokens = tokenCount(stats.total) || inputTokens + outputTokens + cachedReadTokens + cachedWriteTokens
  if (totalTokens === 0) return undefined
  return {
    totalTokens,
    inputTokens,
    outputTokens,
    ...(cachedReadTokens > 0 ? { cachedReadTokens } : {}),
    ...(cachedWriteTokens > 0 ? { cachedWriteTokens } : {})
  }
}

function findUniqueLineNumber(text: string, needle: string): number | undefined {
  if (!needle) return undefined

  const first = text.indexOf(needle)
  if (first < 0) return undefined

  const second = text.indexOf(needle, first + needle.length)
  if (second >= 0) return undefined

  let line = 1
  for (let i = 0; i < first; i += 1) {
    if (text.charCodeAt(i) === 10) line += 1
  }
  return line
}

function getToolPath(args: unknown): string | undefined {
  const record = args as { path?: unknown; file_path?: unknown } | null | undefined
  if (typeof record?.path === 'string') return record.path
  if (typeof record?.file_path === 'string') return record.file_path
  return undefined
}

// Match pi's current edit schema: { path, edits: [{ oldText, newText }] }, with
// legacy top-level oldText/newText still accepted. Pi also normalizes stringified edits.
// https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/src/core/tools/edit.ts
function getParsedEdits(args: unknown): Array<{ oldText: string; newText: string }> {
  const record = args as { oldText?: unknown; newText?: unknown; edits?: unknown } | null | undefined
  const parsed: Array<{ oldText: string; newText: string }> = []

  if (typeof record?.oldText === 'string' && typeof record?.newText === 'string') {
    parsed.push({ oldText: record.oldText, newText: record.newText })
  }

  let edits = record?.edits
  if (typeof edits === 'string') {
    try {
      edits = JSON.parse(edits) as unknown
    } catch {
      edits = undefined
    }
  }

  if (Array.isArray(edits)) {
    for (const edit of edits) {
      const item = edit as { oldText?: unknown; newText?: unknown } | null | undefined
      if (typeof item?.oldText === 'string' && typeof item?.newText === 'string') {
        parsed.push({ oldText: item.oldText, newText: item.newText })
      }
    }
  }

  return parsed
}

function getEditOldTexts(args: unknown): string[] {
  const record = args as { oldText?: unknown; edits?: unknown } | null | undefined
  const oldTexts = getParsedEdits(args).map(edit => edit.oldText)

  if (typeof record?.oldText === 'string' && !oldTexts.includes(record.oldText)) oldTexts.push(record.oldText)

  let edits = record?.edits
  if (typeof edits === 'string') {
    try {
      edits = JSON.parse(edits) as unknown
    } catch {
      edits = undefined
    }
  }

  if (Array.isArray(edits)) {
    for (const edit of edits) {
      const oldText = (edit as { oldText?: unknown } | null | undefined)?.oldText
      if (typeof oldText === 'string' && !oldTexts.includes(oldText)) oldTexts.push(oldText)
    }
  }

  return oldTexts
}

function toToolCallLocations(args: unknown, cwd: string, line?: number): ToolCallLocation[] | undefined {
  const path = getToolPath(args)
  if (!path) return undefined

  const resolvedPath = isAbsolute(path) ? path : resolvePath(cwd, path)
  return [{ path: resolvedPath, ...(typeof line === 'number' ? { line } : {}) }]
}

export class SessionManager {
  private sessions = new Map<string, PiAcpSession>()
  private readonly store = new SessionStore()

  /** Dispose all sessions and their underlying pi subprocesses. */
  disposeAll(): void {
    for (const [id] of this.sessions) this.close(id)
  }

  /** Get a registered session if it exists (no throw). */
  maybeGet(sessionId: string): PiAcpSession | undefined {
    return this.sessions.get(sessionId)
  }

  /**
   * Dispose a session's underlying pi process and remove it from the manager.
   * Used when clients explicitly reload a session and we want a fresh pi subprocess.
   */
  close(sessionId: string): void {
    const s = this.sessions.get(sessionId)
    if (!s) return
    try {
      s.proc.dispose?.()
    } catch {
      // ignore
    }
    try {
      s.mcpConfigCleanup?.()
    } catch {
      // ignore
    }
    this.sessions.delete(sessionId)
  }

  /** Snapshot of currently-registered session ids (used to make close-others concurrency-safe). */
  sessionIds(): string[] {
    return [...this.sessions.keys()]
  }

  /**
   * Close all sessions except `keepSessionId`. Pass `among` (a snapshot of ids taken before this
   * operation began) to close only those, so a session created concurrently — e.g. a second
   * `newSession` still initializing — is never disposed out from under its own request.
   */
  closeAllExcept(keepSessionId: string, among?: readonly string[]): void {
    const ids = among ?? [...this.sessions.keys()]
    for (const id of ids) {
      if (id === keepSessionId) continue
      this.close(id)
    }
  }

  /**
   * Re-key a live session after pi switched its own session id (`new_session`,
   * `fork`, `clone`). The pi subprocess and MCP config stay untouched.
   */
  rekey(previousSessionId: string, session: PiAcpSession, nextSessionId: string): void {
    if (this.sessions.get(previousSessionId) === session) this.sessions.delete(previousSessionId)
    this.sessions.set(nextSessionId, session)
  }

  async create(params: SessionCreateParams): Promise<PiAcpSession> {
    // Let pi manage session persistence in its default location (~/.pi/agent/sessions/...)
    // so sessions are visible to the regular `pi` CLI.
    let proc: PiRpcProcess
    try {
      proc = await PiRpcProcess.spawn({
        cwd: params.cwd,
        piCommand: params.piCommand,
        additionalDirectories: params.additionalDirectories,
        mcpConfigPath: params.mcpConfigPath,
        env: params.env,
        rpcTimeoutMs: params.rpcTimeoutMs
      })
    } catch (e) {
      if (e instanceof PiRpcSpawnError) {
        throw RequestError.internalError({ code: e.code }, e.message)
      }
      throw e
    }

    let state: any = null
    try {
      state = (await proc.getState()) as any
    } catch {
      state = null
    }

    const sessionId = typeof state?.sessionId === 'string' ? state.sessionId : crypto.randomUUID()
    const sessionFile = typeof state?.sessionFile === 'string' ? state.sessionFile : null

    if (sessionFile) {
      this.store.upsert({ sessionId, cwd: params.cwd, sessionFile })
    }

    const session = new PiAcpSession({
      sessionId,
      cwd: params.cwd,
      mcpServers: params.mcpServers,
      proc,
      conn: params.conn,
      fileCommands: params.fileCommands ?? [],
      additionalDirectories: params.additionalDirectories ?? [],
      mcpConfigCleanup: params.mcpConfigCleanup,
      clientCapabilities: params.clientCapabilities,
      announceFallbackTitle: true
    })

    this.sessions.set(sessionId, session)
    return session
  }

  get(sessionId: string): PiAcpSession {
    const s = this.sessions.get(sessionId)
    if (!s) throw RequestError.invalidParams(`Unknown sessionId: ${sessionId}`)
    return s
  }

  /**
   * Used by session/load: create a session object bound to an existing sessionId/proc
   * if it isn't already registered.
   */
  getOrCreate(sessionId: string, params: SessionCreateParams & { proc: PiRpcProcess }): PiAcpSession {
    const existing = this.sessions.get(sessionId)
    if (existing) return existing

    const session = new PiAcpSession({
      sessionId,
      cwd: params.cwd,
      mcpServers: params.mcpServers,
      proc: params.proc,
      conn: params.conn,
      fileCommands: params.fileCommands ?? [],
      additionalDirectories: params.additionalDirectories ?? [],
      mcpConfigCleanup: params.mcpConfigCleanup,
      clientCapabilities: params.clientCapabilities,
      announceFallbackTitle: params.announceFallbackTitle ?? false
    })

    this.sessions.set(sessionId, session)
    return session
  }
}

export class PiAcpSession {
  sessionId: string
  readonly cwd: string
  readonly mcpServers: McpServer[]
  readonly additionalDirectories: string[]
  readonly mcpConfigCleanup?: () => void
  private readonly clientCapabilities?: ClientCapabilities

  private startupInfo: string | null = null
  private startupInfoSent = false
  // The first prompt announces a fallback title when pi has no explicit
  // session name, so clients can persist it before session/list is called.
  // Only new sessions opt in: a restored session already has a first message,
  // and a later "continue" prompt would be a worse title.
  private titleAnnounced = false
  private announceFallbackTitles: boolean

  readonly proc: PiRpcProcess
  private readonly conn: AgentSideConnection
  private readonly fileCommands: FileSlashCommand[]

  // Used to map abort semantics to ACP stopReason.
  // Applies to the currently running turn.
  private cancelRequested = false
  // Set while `piAcp/session/*` rekeys this session; prompts are refused so
  // their updates cannot arrive under the old id after the switch.
  private switching = false

  // Current in-flight turn (if any). Additional prompts are queued.
  private pendingTurn: PendingTurn | null = null
  private readonly turnQueue: QueuedTurn[] = []
  // Track tool call statuses and ensure they are monotonic (pending -> in_progress -> completed).
  // Some pi events can arrive out of order (e.g. late toolcall_* deltas after execution starts),
  // and clients may hide progress if we ever downgrade back to `pending`.
  private currentToolCalls = new Map<string, 'pending' | 'in_progress'>()

  // Accumulated pi-subagents fleet (from `acp:subagents` custom entries), keyed by agent id.
  private subagentFleet = new Map<string, BridgeSubagent>()
  private planState = newPlanState()

  // For ACP diff support: capture file contents before edit/write mutations,
  // then emit ToolCallContent {type:"diff"}. Compatible structured edit/write
  // events may need to be implemented in pi in the future.
  private fileSnapshots = new Map<string, { path: string; oldText: string | null }>()
  private fileMutationToolCallIds = new Set<string>()
  private bashToolCallIds = new Set<string>()
  private bashOutputSnapshots = new Map<string, string>()

  // Ensure `session/update` notifications are sent in order and can be awaited
  // before completing a `session/prompt` request.
  private lastEmit: Promise<void> = Promise.resolve()

  // Usage of the newest assistant response. `message_update` carries the
  // cumulative usage of the current response, so keep the newest non-empty
  // report as the fallback when pi sends no `turn_end` usage.
  private turnUsage: Usage | undefined
  // Failed/aborted final assistant message of the current turn, if any. pi
  // persists request failures with empty content, so without this notice the
  // live turn settles with nothing visible. Reset on every `startTurn` and by
  // a later successful `message_end` (auto-retry).
  private turnFailure: { text: string; level: 'error' | 'warning' } | null = null
  // Sum of every assistant response completed in the current ACP turn.
  // `turn_end` is pi's per-response boundary, so a prompt with tool loops
  // accumulates each response instead of keeping only the last one. This is
  // the prompt's share of what pi's /session totals report.
  private promptUsage: Usage | undefined
  // Last authoritative context report. `turn_end`, prompt completion and
  // compaction can all trigger a refresh; the key keeps identical reports
  // from being sent twice.
  private lastContextUsageKey = ''
  // Serialize `get_session_stats` queries and coalesce bursts (turn_end plus
  // the prompt result) into one trailing refresh. Without this an older
  // response could overwrite a newer report.
  private contextUsageRefresh: Promise<void> | null = null
  private contextUsageRefreshPending = false
  // Completed prompt usage, in prompt resolution order. The caller consumes one
  // entry after each prompt resolves; a queue keeps usage correct even when the
  // next queued prompt starts before the previous caller resumes.
  private readonly settledTurnUsage: Array<Usage | undefined> = []
  // Newest pi session entry this adapter has already seen. `get_entries` takes
  // it as a cursor, which is how a settled turn finds the user message pi
  // appended for it: pi reports the prompt as accepted before the message
  // exists, carries no entry id on the response, and sends no user-message
  // event. Undefined means "unknown", so the lookup reads the whole list once.
  private lastEntryId: string | undefined
  // Set when the cursor above cannot be trusted any more (a failed
  // `get_entries`, or a session file we no longer hold a cursor for). One full
  // listing re-seeds it; the turn that re-seeds reports no entry instead of
  // mislabelling an older user message as its own.
  private cursorLost = false
  // pi entry id of the user message each settled prompt created, in resolution
  // order. Undefined entries are prompts that created no user message: an
  // extension command or an input hook handled the prompt without a run.
  private readonly settledUserEntries: Array<string | undefined> = []

  constructor(opts: {
    sessionId: string
    cwd: string
    mcpServers: McpServer[]
    proc: PiRpcProcess
    conn: AgentSideConnection
    fileCommands?: FileSlashCommand[]
    additionalDirectories?: string[]
    mcpConfigCleanup?: () => void
    clientCapabilities?: ClientCapabilities
    announceFallbackTitle?: boolean
  }) {
    this.sessionId = opts.sessionId
    this.cwd = opts.cwd
    this.mcpServers = opts.mcpServers
    this.additionalDirectories = opts.additionalDirectories ?? []
    this.mcpConfigCleanup = opts.mcpConfigCleanup
    this.proc = opts.proc
    this.conn = opts.conn
    this.fileCommands = opts.fileCommands ?? []
    this.clientCapabilities = opts.clientCapabilities
    this.announceFallbackTitles = opts.announceFallbackTitle ?? false

    this.proc.onEvent(ev => this.handlePiEvent(ev))
    this.proc.onExit(() => this.handleProcExit())
  }

  /**
   * pi died (crash, kill, or shutdown). Any in-flight or queued turn will never receive
   * `agent_settled`, so settle them now instead of leaving the ACP `session/prompt` request hanging.
   */
  private handleProcExit(): void {
    const reason: StopReason = this.cancelRequested ? 'cancelled' : 'error'
    const pending = this.pendingTurn
    const queued = this.turnQueue.splice(0, this.turnQueue.length)
    this.pendingTurn = null
    if (!pending && queued.length === 0) return

    void this.flushEmits().finally(() => {
      const usage = this.takePromptUsage()
      if (pending) this.settleTurn(pending, reason, usage)
      for (const t of queued) this.settleTurn(t, reason, undefined)
    })
  }

  /**
   * Returns the usage of the prompt that just settled and clears the
   * per-prompt counters. The accumulated `turn_end` sum wins; the last
   * `message_update` report is the fallback for providers/events that never
   * send a `turn_end` usage block.
   */
  private takePromptUsage(): Usage | undefined {
    const usage = this.promptUsage ?? this.turnUsage
    this.promptUsage = undefined
    this.turnUsage = undefined
    return usage
  }

  /** Folds one completed assistant response into the current prompt total. */
  private addPromptUsage(raw: unknown): void {
    const usage = toAcpUsage(raw)
    if (!usage) return
    const total = this.promptUsage
    if (!total) {
      this.promptUsage = { ...usage }
      return
    }
    total.totalTokens += usage.totalTokens
    total.inputTokens += usage.inputTokens
    total.outputTokens += usage.outputTokens
    total.thoughtTokens = addOptionalTokens(total.thoughtTokens, usage.thoughtTokens)
    total.cachedReadTokens = addOptionalTokens(total.cachedReadTokens, usage.cachedReadTokens)
    total.cachedWriteTokens = addOptionalTokens(total.cachedWriteTokens, usage.cachedWriteTokens)
  }

  setStartupInfo(text: string) {
    this.startupInfo = text
    this.startupInfoSent = false
  }

  /**
   * Best-effort attempt to send startup info outside of a prompt turn.
   * Some clients (e.g. Zed) may only render agent messages once the UI is ready;
   * callers can invoke this shortly after session/new returns.
   */
  sendStartupInfoIfPending(): void {
    if (this.startupInfoSent || !this.startupInfo) return
    this.startupInfoSent = true

    this.emit({
      sessionUpdate: 'agent_message_chunk',
      content: { type: 'text', text: this.startupInfo },
      // Mark the synthetic startup prelude so clients can show it outside the
      // assistant message (or ignore it when they already read _meta.startupInfo).
      _meta: { piAcp: { startupInfo: true } }
    })
  }

  /** Surface adapter status text without mixing it into the model's answer. */
  private emitNotice(text: string, kind: PiAcpNoticeKind, level: 'info' | 'warning' | 'error' = 'info'): void {
    this.emit({
      sessionUpdate: 'agent_message_chunk',
      content: { type: 'text', text } satisfies ContentBlock,
      _meta: { piAcp: { notice: { kind, level } } }
    })
  }

  /**
   * Announce a title derived from the first user prompt when pi has no
   * explicit name. ACP only carries titles through session_info_update;
   * session/list fallbacks are not events, so without this an unnamed
   * session would stay untitled in the client's local archive until the
   * next list sync.
   */
  async announceFallbackTitle(message: string, imageCount: number): Promise<void> {
    if (!this.announceFallbackTitles || this.titleAnnounced) return
    this.titleAnnounced = true

    try {
      const state = (await this.proc.getState()) as any
      const existing = typeof state?.sessionName === 'string' ? state.sessionName.trim() : ''
      // Never replace a name the user set through /name (or pi --name).
      if (existing) return
    } catch {
      // If pi cannot report state, retry on the next prompt instead of risking
      // an overwrite of an explicit name.
      this.titleAnnounced = false
      return
    }

    const title = fallbackTitleFromText(message, imageCount > 0)
    if (!title) return

    this.emit({
      sessionUpdate: 'session_info_update',
      title,
      updatedAt: new Date().toISOString()
    })
  }

  async prompt(message: string, images: unknown[] = []): Promise<StopReason> {
    // pi RPC mode disables slash command expansion, so we do it here.
    const expandedMessage = expandSlashCommand(message, this.fileCommands)
    // Fire-and-forget: awaiting the title lookup would make prompt() yield before
    // startTurn(), so a cancel or process exit arriving right after the prompt
    // would race a turn that has not started yet.
    // The title comes from what the user typed: a file-based slash command can
    // expand to a whole template, which is not a title.
    void this.announceFallbackTitle(message, images.length).catch(() => {})

    let queuedTurn!: QueuedTurn
    const turnPromise = new Promise<StopReason>((resolve, reject) => {
      const queued: QueuedTurn = { message: expandedMessage, images, started: false, handled: false, resolve, reject }
      // The executor runs synchronously, so the turn exists by the time the
      // promise is awaited below.
      queuedTurn = queued

      // If a turn is already running, enqueue.
      if (this.pendingTurn) {
        this.turnQueue.push(queued)

        // Best-effort: notify client that a prompt was queued.
        // This doesn't work in Zed yet, needs to be revisited
        this.emitNotice(`Queued message (position ${this.turnQueue.length}).`, 'queue')

        // Also publish queue depth via session info metadata.
        // This also not visible in the client
        this.emit({
          sessionUpdate: 'session_info_update',
          _meta: { piAcp: { queueDepth: this.turnQueue.length, running: true } }
        })

        return
      }

      // No turn is running; start immediately.
      this.startTurn(queued)
    })

    const stopReason = await turnPromise
    // Resolve the id after the turn settles: pi appends the user message when
    // the run starts, and a queued prompt only gets its message then. A prompt
    // cancelled while still queued never ran, so it appended nothing and must
    // not advance (or reset) the cursor: the running turn's entry may still be
    // ahead of it.
    //
    // A handled prompt is `started` (it was the running turn) but wrote no user
    // message, and the next queued prompt has already started by now: querying
    // entries here would claim that turn's message and leave it with none.
    const entry = queuedTurn.started && !queuedTurn.handled ? await this.resolveTurnUserEntry() : undefined
    // Enqueue in this same continuation, immediately before the response is
    // returned, so both queues follow the order in which `session/prompt`
    // responses reach the client. A crash settles the running and the queued
    // turns together, and their responses are not consumed in settlement order,
    // so a shared usage queue would hand the running turn's usage to a prompt
    // that never ran.
    this.settledTurnUsage.push(queuedTurn.usage)
    this.settledUserEntries.push(entry)
    return stopReason
  }

  /** Usage for the most recently settled prompt (undefined when pi did not report it). */
  consumeTurnUsage(): Usage | undefined {
    return this.settledTurnUsage.shift()
  }

  /**
   * pi entry id of the user message the most recently settled prompt created,
   * or undefined when that prompt created none. The value rides back to the
   * client on `session/prompt._meta`, where it names a durable fork point:
   * forking at the next prompt's user message copies the branch up to here.
   */
  consumeTurnUserEntry(): string | undefined {
    return this.settledUserEntries.shift()
  }

  /**
   * Look up the pi entry id of the user message this turn appended.
   *
   * The entry cursor keeps the query to the entries pi wrote since the last
   * prompt. Prompts settle in order, so the first user message among them is
   * this turn's: an earlier one was already resolved by the turn that created
   * it. Failures (an older pi without `get_entries`, or a cursor from a session
   * file this process no longer has) invalidate the cursor and resolve to
   * undefined; the fork action then simply stays unavailable for that turn.
   */
  private async resolveTurnUserEntry(): Promise<string | undefined> {
    // An invalidated cursor makes a full listing ambiguous: the first user
    // message in it may belong to any earlier turn. Re-seed from the newest
    // entry so the *next* turn is exact, and report nothing for this one.
    if (this.cursorLost) {
      await this.seedEntryCursor()
      return undefined
    }

    try {
      const data = await this.proc.getEntries(this.lastEntryId)
      const entries: unknown[] = Array.isArray(data?.entries) ? data.entries : []
      let found: string | undefined
      let newest: string | undefined
      for (const raw of entries) {
        const entry = raw as { id?: unknown; type?: unknown; message?: { role?: unknown } } | null
        const id = typeof entry?.id === 'string' ? entry.id : ''
        if (!id) continue
        newest = id
        if (!found && entry?.type === 'message' && entry.message?.role === 'user') found = id
      }
      // Stop the cursor at the user message this turn created. A prompt pi
      // started while this one settled is then still ahead of the cursor and
      // belongs to its own turn's lookup instead of being skipped here.
      this.lastEntryId = found ?? newest ?? this.lastEntryId
      return found
    } catch {
      // Forget the cursor instead of starting over from a stale one: the next
      // lookup re-seeds before it reports an entry again.
      this.lastEntryId = undefined
      this.cursorLost = true
      return undefined
    }
  }

  /**
   * Re-seed the entry cursor from a full listing.
   *
   * Used after pi switched sessions behind this ACP session
   * (`piAcp/session/{fork,clone}`), where the new session file already holds
   * the copied branch and an unknown cursor would make the next settled turn
   * report the first copied user message instead of the one it appended, and
   * to recover from an invalidated cursor.
   */
  async seedEntryCursor(): Promise<void> {
    this.lastEntryId = undefined
    try {
      const data = await this.proc.getEntries()
      const entries: unknown[] = Array.isArray(data?.entries) ? data.entries : []
      const newest = entries.length > 0 ? (entries[entries.length - 1] as { id?: unknown } | null)?.id : undefined
      if (typeof newest === 'string' && newest) this.lastEntryId = newest
      // The listing is the new reference point, even when it is empty.
      this.cursorLost = false
    } catch {
      // Without entries every lookup starts over and resolves to undefined,
      // which only costs the fork action on that turn.
      this.lastEntryId = undefined
      this.cursorLost = true
    }
  }

  private settleTurn(turn: PendingTurn, reason: StopReason, usage: Usage | undefined): void {
    // Usage rides with its own turn: the queues are filled by the `prompt()`
    // continuations, in the order the ACP responses are returned.
    turn.usage = usage
    turn.resolve(reason)
  }

  /**
   * Emit the current context-window usage. pi exposes this via
   * `get_session_stats`; it is optional, so failures are swallowed.
   *
   * The first call starts a query; calls while it is running join it and ask
   * for one more trailing query. That keeps a `turn_end` refresh from racing
   * the final refresh after `agent_settled`.
   */
  emitContextUsage(): Promise<void> {
    if (this.contextUsageRefresh) {
      this.contextUsageRefreshPending = true
      return this.contextUsageRefresh
    }

    const refresh = (async () => {
      try {
        do {
          this.contextUsageRefreshPending = false
          await this.queryContextUsage()
        } while (this.contextUsageRefreshPending)
      } finally {
        this.contextUsageRefresh = null
      }
    })()
    this.contextUsageRefresh = refresh
    return refresh
  }

  private async queryContextUsage(): Promise<void> {
    try {
      const stats = (await this.proc.getSessionStats()) as {
        contextUsage?: { tokens?: number | null; contextWindow?: number | null } | null
        cost?: number | null
        tokens?: unknown
      } | null

      const used = stats?.contextUsage?.tokens
      const size = stats?.contextUsage?.contextWindow
      if (
        typeof used !== 'number' ||
        typeof size !== 'number' ||
        !Number.isFinite(used) ||
        !Number.isFinite(size) ||
        used < 0 ||
        size <= 0
      ) {
        return
      }

      const cost = stats?.cost
      const hasCost = typeof cost === 'number' && Number.isFinite(cost) && cost > 0
      const nextCost = hasCost ? { amount: cost, currency: 'USD' } : undefined
      const sessionTokens = toSessionTokens(stats?.tokens)
      const tokenKey = sessionTokens
        ? `${sessionTokens.totalTokens}|${sessionTokens.inputTokens}|${sessionTokens.outputTokens}|${sessionTokens.cachedReadTokens ?? 0}|${sessionTokens.cachedWriteTokens ?? 0}`
        : ''
      const key = `${Math.trunc(used)}|${Math.trunc(size)}|${nextCost?.amount ?? ''}|${nextCost?.currency ?? ''}|${tokenKey}`
      if (key === this.lastContextUsageKey) return
      this.lastContextUsageKey = key

      this.emit({
        sessionUpdate: 'usage_update',
        used: Math.trunc(used),
        size: Math.trunc(size),
        ...(nextCost ? { cost: nextCost } : {}),
        ...(sessionTokens ? { _meta: { piAcp: { sessionTokens } } } : {})
      })
      await this.flushEmits()
    } catch {
      // Stats are optional; a failed query must not fail or delay the turn.
    }
  }

  async cancel(): Promise<void> {
    // Cancel current and clear any queued prompts.
    this.cancelRequested = true

    if (this.turnQueue.length) {
      const queued = this.turnQueue.splice(0, this.turnQueue.length)
      for (const t of queued) this.settleTurn(t, 'cancelled', undefined)

      this.emitNotice('Cleared queued prompts.', 'queue')
      this.emit({
        sessionUpdate: 'session_info_update',
        _meta: { piAcp: { queueDepth: 0, running: Boolean(this.pendingTurn) } }
      })
    }

    // Abort the currently running turn (if any). If nothing is running, this is a no-op.
    await this.proc.abort()
  }

  wasCancelRequested(): boolean {
    return this.cancelRequested
  }

  /** True while a prompt turn is in flight or queued behind one. */
  isBusy(): boolean {
    return this.pendingTurn !== null || this.turnQueue.length > 0
  }

  /** True while a pi-side session switch (`piAcp/session/*`) is in progress. */
  isSwitching(): boolean {
    return this.switching
  }

  /**
   * Claim this session for a pi-side switch so a second switch or a prompt
   * cannot interleave with the rekey. Callers must call `endSessionSwitch()`
   * in a `finally`.
   */
  beginSessionSwitch(): void {
    if (this.switching || this.isBusy()) {
      throw RequestError.invalidRequest(
        { reason: 'busy' },
        'cancel or wait for the running turn before switching the pi session'
      )
    }
    this.switching = true
  }

  endSessionSwitch(): void {
    this.switching = false
  }

  /**
   * Move this ACP session onto a different pi session after pi's own
   * `new_session` / `fork` / `clone`. The pi subprocess is reused, so nothing is
   * disposed; only identity and conversation-scoped caches move.
   */
  adoptSessionId(sessionId: string, opts: { resetTitle?: boolean } = {}): void {
    if (sessionId === this.sessionId) return
    this.sessionId = sessionId
    this.cancelRequested = false
    // Conversation-scoped state belongs to the previous branch.
    this.currentToolCalls.clear()
    this.fileSnapshots.clear()
    this.fileMutationToolCallIds.clear()
    this.bashToolCallIds.clear()
    this.bashOutputSnapshots.clear()
    this.subagentFleet.clear()
    this.planState = newPlanState()
    this.turnUsage = undefined
    this.promptUsage = undefined
    this.settledTurnUsage.length = 0
    this.settledUserEntries.length = 0
    // Entry ids belong to the session file we left, so the cursor cannot be
    // reused: the next turn reads the new file's entries once. A `new_session`
    // starts an empty file, so its first turn must resolve normally.
    this.lastEntryId = undefined
    this.cursorLost = false
    this.lastContextUsageKey = ''
    this.contextUsageRefreshPending = false
    if (opts.resetTitle) {
      this.titleAnnounced = false
      // A pi-side `new_session` is a genuinely new conversation, so the first
      // prompt should derive a fallback title even if this ACP session was
      // originally loaded from disk.
      this.announceFallbackTitles = true
    }
  }

  private emit(update: SessionUpdate): void {
    // Capture the id now: a rekey between enqueue and delivery must not send an
    // update about the previous conversation under the new session id.
    const sessionId = this.sessionId
    // Serialize update delivery.
    this.lastEmit = this.lastEmit
      .then(() =>
        this.conn.sessionUpdate({
          sessionId,
          update
        })
      )
      .catch(() => {
        // Ignore notification errors (client may have gone away). We still want
        // prompt completion.
      })
  }

  private async flushEmits(): Promise<void> {
    await this.lastEmit
  }

  /**
   * Whether this client can render ACP terminals. Bash tool calls use the terminal `_meta`
   * channel (terminal_output/terminal_exit) only when true; otherwise output is folded into a
   * plain `content` text block so terminal-less clients (e.g. CodeCompanion) still render bash
   * results instead of an empty shell.
   */
  private clientSupportsTerminal(): boolean {
    return this.clientCapabilities?.terminal === true
  }

  private emitBashToolCall(params: {
    sessionUpdate: 'tool_call' | 'tool_call_update'
    toolCallId: string
    toolName: string
    args: unknown
    status: 'pending' | 'in_progress'
    locations?: ToolCallLocation[]
    includeTerminal: boolean
  }): void {
    this.bashToolCallIds.add(params.toolCallId)
    const useTerminal = params.includeTerminal && this.clientSupportsTerminal()
    this.emit({
      sessionUpdate: params.sessionUpdate,
      toolCallId: params.toolCallId,
      title: bashCommand(params.args) ?? params.toolName,
      kind: 'execute',
      status: params.status,
      locations: params.locations,
      // Terminal-capable clients render the embedded terminal; terminal-less clients get the raw
      // command as structured input so it renders as a proper tool call, not loose text.
      ...(useTerminal
        ? {
            content: bashTerminalContent(params.toolCallId),
            _meta: bashTerminalInfoMeta(params.toolCallId, this.cwd)
          }
        : { rawInput: params.args })
    })
  }

  private emitBashOutputUpdate(params: {
    toolCallId: string
    status: 'in_progress' | 'completed' | 'failed'
    result: unknown
    isError?: boolean
  }): void {
    const text = bashResultText(params.result)
    const previous = this.bashOutputSnapshots.get(params.toolCallId) ?? ''
    const delta = bashOutputDelta(previous, text)
    this.bashOutputSnapshots.set(params.toolCallId, text)

    const isDone = params.status === 'completed' || params.status === 'failed'

    // Terminal-less clients can't read the terminal `_meta` channel, so emit the accumulated
    // output as a plain `content` text block. Content blocks replace rather than append, so we
    // send the full text (not the delta), plus the exit code on a non-zero completion.
    if (!this.clientSupportsTerminal()) {
      const exitCode = bashExitCode(params.result, Boolean(params.isError))
      const body = isDone && exitCode !== 0 ? `${text}\n\nexit code: ${exitCode}` : text
      // Mirror the generic tool path: a content text block plus structured rawOutput, so clients
      // render (and can collapse) this as a proper tool call rather than a free-floating text block.
      this.emit({
        sessionUpdate: 'tool_call_update',
        toolCallId: params.toolCallId,
        status: params.status,
        content: body
          ? ([{ type: 'content', content: { type: 'text', text: body } }] satisfies ToolCallContent[])
          : undefined,
        rawOutput: params.result
      })
      return
    }

    this.emit({
      sessionUpdate: 'tool_call_update',
      toolCallId: params.toolCallId,
      status: params.status,
      _meta: {
        ...(delta ? bashTerminalOutputMeta(params.toolCallId, delta) : {}),
        ...(isDone ? bashTerminalExitMeta(params.toolCallId, bashExitCode(params.result, Boolean(params.isError))) : {})
      }
    })
  }

  private cleanupToolCall(toolCallId: string): void {
    this.currentToolCalls.delete(toolCallId)
    this.fileSnapshots.delete(toolCallId)
    this.fileMutationToolCallIds.delete(toolCallId)
    this.bashToolCallIds.delete(toolCallId)
    this.bashOutputSnapshots.delete(toolCallId)
  }

  private startTurn(t: QueuedTurn): void {
    this.cancelRequested = false
    this.turnUsage = undefined
    this.promptUsage = undefined
    this.turnFailure = null

    t.started = true
    // Identity of the turn this prompt belongs to: a late response or rejection
    // must never settle the turn that replaced it.
    const pending: PendingTurn = t
    this.pendingTurn = pending

    // Publish queue depth (0 because we're starting the turn now).
    this.emit({
      sessionUpdate: 'session_info_update',
      _meta: { piAcp: { queueDepth: this.turnQueue.length, running: true } }
    })

    // Kick off pi, but completion is determined by pi events, not the RPC response.
    // The prompt RPC only acknowledges acceptance; retry, compaction, or queued
    // continuations may emit multiple `agent_end` events before `agent_settled`.
    this.proc.prompt(t.message, t.images).then(
      disposition => {
        // `handled`: an extension command or input hook consumed the prompt. pi
        // starts no run, so no `agent_settled` will ever arrive and waiting for
        // it would leave `session/prompt` hanging forever. The turn is over as
        // soon as pi's updates are flushed.
        if (disposition !== 'handled') return
        void this.flushEmits().finally(() => {
          if (this.pendingTurn !== pending) return
          const reason: StopReason = this.cancelRequested ? 'cancelled' : 'end_turn'
          // Mark before settling: the `prompt()` continuation reads the flag to
          // skip the entry lookup.
          t.handled = true
          this.settleTurn(pending, reason, this.takePromptUsage())
          this.pendingTurn = null
          this.startNextQueuedOrIdle()
        })
      },
      err => {
        // If the subprocess errors before we get `agent_settled`, treat as error unless cancelled.
        // Also ensure we flush any already-enqueued updates first.
        void this.flushEmits().finally(() => {
          // A turn that already settled (cancel, `handled`, process exit) owns
          // its outcome; a late rejection must not touch the next turn.
          if (this.pendingTurn !== pending) return

          // If this looks like an auth/config issue, surface AUTH_REQUIRED so clients can offer terminal login.
          const authErr = maybeAuthRequiredError(err)
          const usage = this.takePromptUsage()
          // The queue cannot make progress behind a failed prompt: pi may be
          // unhealthy (no credentials, provider down), so settle every queued
          // prompt instead of leaving its `session/prompt` pending forever.
          const queued = this.turnQueue.splice(0, this.turnQueue.length)
          if (authErr) {
            pending.reject(authErr)
            for (const q of queued) q.reject(authErr)
          } else {
            const reason: StopReason = this.cancelRequested ? 'cancelled' : 'error'
            this.settleTurn(pending, reason, usage)
            for (const q of queued) this.settleTurn(q, reason, undefined)
          }

          this.pendingTurn = null

          // If the prompt failed, do not automatically proceed—pi may be unhealthy.
          // The drain above emptied the queue, so report it as idle.
          this.emit({
            sessionUpdate: 'session_info_update',
            _meta: { piAcp: { queueDepth: 0, running: false } }
          })
        })
      }
    )
  }

  /** Start the next queued prompt, or report the session as idle. */
  private startNextQueuedOrIdle(): void {
    const next = this.turnQueue.shift()
    if (next) {
      this.emitNotice(`Starting queued message. (${this.turnQueue.length} remaining)`, 'queue')
      this.startTurn(next)
      return
    }

    this.emit({
      sessionUpdate: 'session_info_update',
      _meta: { piAcp: { queueDepth: 0, running: false } }
    })
  }

  private handlePiEvent(ev: PiRpcEvent) {
    const type = String((ev as any).type ?? '')

    switch (type) {
      case 'message_update': {
        const usage = toAcpUsage((ev as any).usage)
        if (usage) this.turnUsage = usage

        const ame = (ev as any).assistantMessageEvent

        // Stream assistant text.
        if (ame?.type === 'text_delta' && typeof ame.delta === 'string') {
          this.emit({
            sessionUpdate: 'agent_message_chunk',
            content: { type: 'text', text: ame.delta } satisfies ContentBlock
          })
          break
        }

        if (ame?.type === 'thinking_delta' && typeof ame.delta === 'string') {
          this.emit({
            sessionUpdate: 'agent_thought_chunk',
            content: { type: 'text', text: ame.delta } satisfies ContentBlock
          })
          break
        }

        // Surface tool calls ASAP so clients (e.g. Zed) can show a tool-in-use/loading UI
        // while the model is still streaming tool call args.
        if (ame?.type === 'toolcall_start' || ame?.type === 'toolcall_delta' || ame?.type === 'toolcall_end') {
          const toolCall =
            // pi sometimes includes the tool call directly on the event
            (ame as any)?.toolCall ??
            // ...and always includes it in the partial assistant message at contentIndex
            (ame as any)?.partial?.content?.[(ame as any)?.contentIndex ?? 0]

          const toolCallId = String((toolCall as any)?.id ?? '')
          const toolName = String((toolCall as any)?.name ?? 'tool')

          if (toolCallId) {
            const rawInput =
              (toolCall as any)?.arguments && typeof (toolCall as any).arguments === 'object'
                ? (toolCall as any).arguments
                : (() => {
                    const s = String((toolCall as any)?.partialArgs ?? '')
                    if (!s) return undefined
                    try {
                      return JSON.parse(s)
                    } catch {
                      return { partialArgs: s }
                    }
                  })()

            const locations = toToolCallLocations(rawInput, this.cwd)
            const existingStatus = this.currentToolCalls.get(toolCallId)
            // IMPORTANT: never downgrade status (e.g. if we already marked in_progress via tool_execution_start).
            const status = existingStatus ?? 'pending'

            if (isBashTool(toolName)) {
              if (!existingStatus) this.currentToolCalls.set(toolCallId, 'pending')
              this.emitBashToolCall({
                sessionUpdate: existingStatus ? 'tool_call_update' : 'tool_call',
                toolCallId,
                toolName,
                args: rawInput,
                status,
                locations,
                includeTerminal: !existingStatus
              })
            } else if (!existingStatus) {
              this.currentToolCalls.set(toolCallId, 'pending')
              this.emit({
                sessionUpdate: 'tool_call',
                toolCallId,
                // Clients collapse tool cards to the title; keep the target in it.
                title: toToolCallTitle(toolName, rawInput) ?? toolName,
                kind: toToolKind(toolName),
                status,
                locations,
                rawInput
              })
            } else {
              // Best-effort: keep rawInput updated while args are streaming.
              // Keep the existing status (pending or in_progress).
              const title = toToolCallTitle(toolName, rawInput)
              this.emit({
                sessionUpdate: 'tool_call_update',
                toolCallId,
                status,
                // Upgrade a title that was created before the args streamed in.
                ...(title ? { title } : {}),
                locations,
                rawInput
              })
            }
          }

          break
        }

        // Ignore other delta/event types for now.
        break
      }

      case 'tool_execution_start': {
        const toolCallId = String((ev as any).toolCallId ?? crypto.randomUUID())
        const toolName = String((ev as any).toolName ?? 'tool')
        const args = (ev as any).args
        let line: number | undefined

        if (isBashTool(toolName)) {
          const locations = toToolCallLocations(args, this.cwd)
          const existingStatus = this.currentToolCalls.get(toolCallId)
          this.currentToolCalls.set(toolCallId, 'in_progress')
          this.emitBashToolCall({
            sessionUpdate: existingStatus ? 'tool_call_update' : 'tool_call',
            toolCallId,
            toolName,
            args,
            status: 'in_progress',
            locations,
            includeTerminal: !existingStatus
          })
          break
        }

        // Capture pre-mutation file contents so we can emit a structured ACP diff.
        const isFileMutation = toolName === 'edit' || toolName === 'write'
        let snapshotOldText: string | null | undefined
        if (isFileMutation) {
          this.fileMutationToolCallIds.add(toolCallId)
          const p = getToolPath(args)
          if (p) {
            try {
              const abs = isAbsolute(p) ? p : resolvePath(this.cwd, p)
              snapshotOldText = readFileSync(abs, 'utf8')
              this.fileSnapshots.set(toolCallId, { path: p, oldText: snapshotOldText })

              if (toolName === 'edit') {
                for (const needle of getEditOldTexts(args)) {
                  line = findUniqueLineNumber(snapshotOldText, needle)
                  if (typeof line === 'number') break
                }
              }
            } catch {
              snapshotOldText = null
              this.fileSnapshots.set(toolCallId, { path: p, oldText: null })
            }
          }
        }

        const locations = toToolCallLocations(args, this.cwd, line)

        // If we already surfaced the tool call while the model streamed it, just transition.
        if (!this.currentToolCalls.has(toolCallId)) {
          this.currentToolCalls.set(toolCallId, 'in_progress')
          this.emit({
            sessionUpdate: 'tool_call',
            toolCallId,
            title: toToolCallTitle(toolName, args) ?? toolName,
            kind: toToolKind(toolName),
            status: 'in_progress',
            locations,
            rawInput: args
          })
        } else {
          this.currentToolCalls.set(toolCallId, 'in_progress')
          const title = toToolCallTitle(toolName, args)
          this.emit({
            sessionUpdate: 'tool_call_update',
            toolCallId,
            status: 'in_progress',
            ...(title ? { title } : {}),
            locations,
            rawInput: args
          })
        }

        break
      }

      case 'tool_execution_update': {
        const toolCallId = String((ev as any).toolCallId ?? '')
        if (!toolCallId) break

        const partial = (ev as any).partialResult
        if (this.bashToolCallIds.has(toolCallId)) {
          this.emitBashOutputUpdate({ toolCallId, status: 'in_progress', result: partial })
          break
        }

        const text = this.fileMutationToolCallIds.has(toolCallId) ? '' : toolResultToText(partial)

        this.emit({
          sessionUpdate: 'tool_call_update',
          toolCallId,
          status: 'in_progress',
          content: text
            ? ([{ type: 'content', content: { type: 'text', text } }] satisfies ToolCallContent[])
            : undefined,
          ...(this.fileMutationToolCallIds.has(toolCallId) ? {} : { rawOutput: partial })
        })
        break
      }

      case 'tool_execution_end': {
        const toolCallId = String((ev as any).toolCallId ?? '')
        if (!toolCallId) break

        const result = (ev as any).result
        const isError = Boolean((ev as any).isError)
        if (this.bashToolCallIds.has(toolCallId)) {
          this.emitBashOutputUpdate({
            toolCallId,
            status: isError ? 'failed' : 'completed',
            result,
            isError
          })
          this.cleanupToolCall(toolCallId)
          break
        }

        const text = toolResultToText(result)

        const snapshot = this.fileSnapshots.get(toolCallId)
        let content: ToolCallContent[] | undefined
        let hasStructuredDiff = false

        if (!isError && snapshot) {
          try {
            const abs = isAbsolute(snapshot.path) ? snapshot.path : resolvePath(this.cwd, snapshot.path)
            const newText = readFileSync(abs, 'utf8')
            if (snapshot.oldText === null || newText !== snapshot.oldText) {
              hasStructuredDiff = true
              content = [
                {
                  type: 'diff',
                  path: snapshot.path,
                  oldText: snapshot.oldText,
                  newText
                }
              ]
            }
          } catch {
            // ignore; fall back to text only
          }
        }

        if (!content && !hasStructuredDiff && text) {
          content = [{ type: 'content', content: { type: 'text', text } }] satisfies ToolCallContent[]
        }

        this.emit({
          sessionUpdate: 'tool_call_update',
          toolCallId,
          status: isError ? 'failed' : 'completed',
          content,
          ...(hasStructuredDiff ? {} : { rawOutput: result })
        })

        this.cleanupToolCall(toolCallId)
        break
      }

      case 'extension_ui_request': {
        void this.handleExtensionUiRequest(ev).catch(() => {
          const id = stringProp(ev, 'id')
          if (!id) {
            return
          }

          void this.proc.sendExtensionUiResponse({ id, cancelled: true }).catch(() => {})
        })
        break
      }

      case 'auto_retry_start': {
        this.emitNotice(formatAutoRetryMessage(ev), 'auto_retry', 'warning')
        break
      }

      case 'auto_retry_end': {
        // Same notice kind as the start event: clients can replace the status
        // line instead of appending a second one to the conversation.
        this.emitNotice('Retry finished, resuming.', 'auto_retry')
        break
      }

      case 'auto_compaction_start': {
        this.emitNotice('Context nearing limit, running automatic compaction...', 'auto_compaction', 'warning')
        break
      }

      case 'auto_compaction_end': {
        this.emitNotice(
          'Automatic compaction finished; context was summarized to continue the session.',
          'auto_compaction'
        )
        // Compaction changes the context window immediately; do not wait for
        // the next assistant turn to refresh the ring.
        void this.emitContextUsage()
        break
      }

      case 'entry_appended': {
        this.handleSubagentEntry((ev as any).entry)
        break
      }

      case 'agent_start': {
        // No adapter state to update; ACP turn completion is driven by `agent_settled`.
        break
      }

      case 'turn_end': {
        // pi uses `turn_end` for sub-steps (e.g. tool_use) and will often start another turn.
        // Do NOT resolve the ACP `session/prompt` here; wait for `agent_settled`.
        // Each turn adds a persisted assistant message: sum its usage for the
        // prompt report, and refresh the context ring now instead of waiting
        // for the whole prompt to settle.
        this.addPromptUsage((ev as any).message?.usage)
        void this.emitContextUsage()
        break
      }

      case 'message_end': {
        // The authoritative final message. Keep the last assistant outcome of
        // this turn: a failed/aborted one becomes a visible notice at
        // `agent_settled` even with partial content; success clears an earlier retry
        // failure.
        const message = (ev as any)?.message
        if (message?.role === 'assistant') {
          this.turnFailure = failedTurnNotice(message)
        }
        break
      }

      case 'agent_end': {
        // One low-level run ended. Pi may still retry, compact, or process a queued
        // continuation, so keep the ACP turn open until `agent_settled`.
        break
      }

      case 'agent_settled': {
        // Surface a failed final assistant message before the prompt settles, so
        // clients receive the reason while the turn is still current. Emitting
        // inside the flush keeps it ordered ahead of the `session/prompt` result.
        if (this.turnFailure) {
          const { text, level } = this.turnFailure
          this.turnFailure = null
          this.emitNotice(text, 'turn_error', level)
        }
        // Ensure all updates derived from pi events are delivered before we resolve
        // the ACP `session/prompt` request.
        void this.flushEmits().finally(() => {
          const reason: StopReason = this.cancelRequested ? 'cancelled' : 'end_turn'
          const usage = this.takePromptUsage()
          if (this.pendingTurn) this.settleTurn(this.pendingTurn, reason, usage)
          this.pendingTurn = null

          // Start next queued prompt, if any.
          this.startNextQueuedOrIdle()
        })
        break
      }

      default:
        break
    }
  }

  private async handleExtensionUiRequest(ev: PiRpcEvent): Promise<void> {
    const id = stringProp(ev, 'id')
    const method = stringProp(ev, 'method')
    if (!id) {
      return
    }

    if (method === 'select') {
      await this.handleExtensionSelect(ev, id)
      return
    }

    if (method === 'confirm') {
      await this.handleExtensionConfirm(ev, id)
      return
    }

    if (method === 'input' || method === 'editor') {
      this.emitNotice(`Pi ${method} UI request is not supported in ACP yet; cancelling it.`, 'unsupported', 'warning')
      await this.proc.sendExtensionUiResponse({ id, cancelled: true })
      return
    }

    if (method === 'notify') {
      this.emit({
        sessionUpdate: 'agent_message_chunk',
        content: { type: 'text', text: stringProp(ev, 'message') ?? 'Pi notification' } satisfies ContentBlock,
        _meta: { piAcp: { notify: { level: stringProp(ev, 'notifyType') ?? 'info' } } }
      })
      await this.proc.sendExtensionUiResponse({ id, cancelled: true })
      return
    }

    await this.proc.sendExtensionUiResponse({ id, cancelled: true })
  }

  /**
   * Rebuild the plan and subagent fleet from the persisted session's active branch. `session/load`
   * only replays messages, so without this a reloaded (or woken) conversation loses its Agents
   * panel even though the custom entries are still in the session file.
   *
   * Clear records are skipped: both producers append them on session shutdown, so replaying one at
   * the end of history would erase exactly what we are restoring. A lifecycle record without its
   * final record means the child was interrupted when the old process exited; it is restored as
   * `aborted` instead of a zombie `in_progress` row.
   */
  async hydrateFromHistory(): Promise<void> {
    let entries: unknown[]
    let leafId: string | null
    try {
      const proc = this.proc as { getEntries?: () => Promise<{ entries: unknown[]; leafId: string | null }> }
      if (typeof proc.getEntries !== 'function') return
      const data = await proc.getEntries()
      entries = Array.isArray(data?.entries) ? data.entries : []
      leafId = typeof data?.leafId === 'string' ? data.leafId : null
    } catch {
      // Older pi builds have no get_entries; restoring plan state is optional.
      return
    }
    // Seed the per-turn entry cursor. `get_entries` appends in order, so the
    // last entry here is the newest one this adapter has seen; the next
    // settled prompt asks only for what pi wrote after it.
    const newest = entries.length > 0 ? (entries[entries.length - 1] as { id?: unknown } | null)?.id : undefined
    this.lastEntryId = typeof newest === 'string' && newest ? newest : (leafId ?? undefined)
    // The full listing is the new reference point, even when it is empty.
    this.cursorLost = false
    if (entries.length === 0) return

    let changed = false
    for (const entry of activeBranchEntries(entries, leafId)) {
      changed = this.handleSubagentEntry(entry, { history: true, quiet: true }) || changed
    }

    let interrupted = false
    for (const [id, agent] of this.subagentFleet) {
      if (statusRank(agent.status) < 2) {
        this.subagentFleet.set(id, { ...agent, status: 'aborted' })
        interrupted = true
      }
    }

    if (changed || interrupted) {
      if (getPiAcpDebug()) {
        const fleet = Array.from(this.subagentFleet.values(), a => `${a.id.slice(0, 8)}=${a.status ?? '?'}`).join(', ')
        process.stderr.write(`[pi-acp] restore -> plan:${toCribPlanEntries(this.planState).length} fleet:[${fleet}]\n`)
      }
      this.emitPlan()
    }
  }

  /**
   * Accumulate plan + subagent state from custom entries forwarded over RPC as `entry_appended`,
   * and emit a single combined ACP `plan`. Three sources feed it:
   *  - `acp:subagents` (our bundled extension): live subagent lifecycle records, or `{ clear: true }`.
   *  - `subagents:record` (pi-subagents' own): the final subagent status + result/error + timing.
   *  - `acp:plan` (our bundled extension): cribsheet-style plan snapshots/updates (see plan-bridge.ts).
   * The emitted plan lists the cribsheet plan first, then the live subagent fleet.
   *
   * `history` makes a clear record a no-op (see hydrateFromHistory); `quiet` skips the per-entry
   * emit so a restore can send one plan update instead of one per persisted entry.
   */
  private handleSubagentEntry(entry: unknown, opts: { history?: boolean; quiet?: boolean } = {}): boolean {
    const e = entry as { type?: unknown; customType?: unknown; data?: unknown } | null
    if (e?.type !== 'custom') return false

    let changed = false

    if (e.customType === SUBAGENT_PLAN_CUSTOM_TYPE) {
      const parsed = parseSubagentEntry(e.data)
      if (!parsed) return false
      if ('clear' in parsed) {
        if (opts.history) return false
        this.subagentFleet.clear()
      } else {
        // mergeSubagent is monotonic + field-preserving (pi can emit `started` before `created`).
        this.subagentFleet.set(parsed.agent.id, mergeSubagent(this.subagentFleet.get(parsed.agent.id), parsed.agent))
      }
      changed = true
    } else if (e.customType === SUBAGENT_RECORD_CUSTOM_TYPE) {
      const rec = parseSubagentRecord(e.data)
      if (!rec) return false
      // Final record enriches the existing live entry (same monotonic + field-preserving merge).
      this.subagentFleet.set(rec.id, mergeSubagent(this.subagentFleet.get(rec.id), rec))
      changed = true
    } else if (e.customType === PLAN_CUSTOM_TYPE) {
      const op = parsePlanEntry(e.data)
      if (!op) return false
      if (opts.history && op.op === 'clear') return false
      changed = applyPlanEntry(this.planState, op)
    }

    if (changed && !opts.quiet) {
      if (getPiAcpDebug()) {
        const fleet = Array.from(this.subagentFleet.values(), a => `${a.id.slice(0, 8)}=${a.status ?? '?'}`).join(', ')
        const planCount = toCribPlanEntries(this.planState).length
        process.stderr.write(`[pi-acp] entry (${String(e.customType)}) -> plan:${planCount} fleet:[${fleet}]\n`)
      }
      this.emitPlan()
    }
    return changed
  }

  /** One ACP plan surfaces both sources: the cribsheet plan first, then the subagent fleet. */
  private emitPlan(): void {
    this.emit({
      sessionUpdate: 'plan',
      entries: [...toCribPlanEntries(this.planState), ...toPlanEntries(this.subagentFleet.values())]
    })
  }

  private async handleExtensionSelect(ev: PiRpcEvent, id: string): Promise<void> {
    const rawOptions = ev.options
    const options = Array.isArray(rawOptions) ? rawOptions.map(option => String(option)) : []
    if (!options.length) {
      await this.proc.sendExtensionUiResponse({ id, cancelled: true })
      return
    }

    const permissionOptions: PermissionOption[] = options.map((name, index) => ({
      optionId: `${CHOICE_OPTION_PREFIX}${index}`,
      name,
      kind: 'allow_once'
    }))

    const selected = await this.requestExtensionPermission(id, ev, permissionOptions)
    if (selected === null) {
      return
    }

    const selectedOptionId = selected.outcome.outcome === 'selected' ? selected.outcome.optionId : null
    const index = selectedOptionId === null ? null : optionIndex(selectedOptionId)
    const value = index === null ? null : (options.at(index) ?? null)
    await this.proc.sendExtensionUiResponse(value === null ? { id, cancelled: true } : { id, value })
  }

  private async handleExtensionConfirm(ev: PiRpcEvent, id: string): Promise<void> {
    const selected = await this.requestExtensionPermission(id, ev, CONFIRM_PERMISSION_OPTIONS)
    if (selected === null) {
      return
    }

    if (selected.outcome.outcome === 'cancelled') {
      await this.proc.sendExtensionUiResponse({ id, cancelled: true })
      return
    }

    await this.proc.sendExtensionUiResponse({ id, confirmed: selected.outcome.optionId === 'yes' })
  }

  private async requestExtensionPermission(
    id: string,
    ev: PiRpcEvent,
    options: PermissionOption[]
  ): Promise<PermissionResponse | null> {
    try {
      return await this.conn.requestPermission({
        sessionId: this.sessionId,
        toolCall: extensionUiToolCall(id, ev),
        options
      })
    } catch {
      await this.proc.sendExtensionUiResponse({ id, cancelled: true })
      return null
    }
  }
}

function extensionUiToolCall(id: string, ev: PiRpcEvent) {
  const method = stringProp(ev, 'method') ?? 'ui'
  const title = stringProp(ev, 'title') ?? `Pi ${method}`
  const rawInput: Record<string, unknown> = { method }

  for (const key of EXTENSION_UI_RAW_INPUT_KEYS) {
    if (Object.hasOwn(ev, key)) rawInput[key] = ev[key]
  }

  return {
    toolCallId: `pi-ui-${id}`,
    title,
    kind: 'other' as const,
    status: 'pending' as const,
    rawInput
  }
}

function stringProp(source: Record<string, unknown>, key: string): string | null {
  const value = source[key]
  return typeof value === 'string' ? value : null
}

function optionIndex(optionId: string): number | null {
  if (!optionId.startsWith(CHOICE_OPTION_PREFIX)) {
    return null
  }

  const rawIndex = optionId.slice(CHOICE_OPTION_PREFIX.length)
  if (!rawIndex) {
    return null
  }

  const index = Number(rawIndex)
  return Number.isSafeInteger(index) && index >= 0 && String(index) === rawIndex ? index : null
}

function formatAutoRetryMessage(ev: PiRpcEvent): string {
  const attempt = Number((ev as any).attempt)
  const maxAttempts = Number((ev as any).maxAttempts)
  const delayMs = Number((ev as any).delayMs)

  if (!Number.isFinite(attempt) || !Number.isFinite(maxAttempts) || !Number.isFinite(delayMs)) {
    return 'Retrying...'
  }

  let delaySeconds = Math.round(delayMs / 1000)
  if (delayMs > 0 && delaySeconds === 0) delaySeconds = 1

  return `Retrying (attempt ${attempt}/${maxAttempts}, waiting ${delaySeconds}s)...`
}

function toToolKind(toolName: string): ToolKind {
  switch (toolName) {
    case 'read':
      return 'read'
    case 'write':
    case 'edit':
      return 'edit'
    case 'bash':
      return 'execute'
    default:
      return 'other'
  }
}
