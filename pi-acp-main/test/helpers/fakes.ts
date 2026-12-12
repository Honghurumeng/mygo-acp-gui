import type { AgentSideConnection } from '@agentclientprotocol/sdk'
import type { PiRpcEvent } from '../../src/pi-rpc/process.js'

type SessionUpdateMsg = Parameters<AgentSideConnection['sessionUpdate']>[0]

export class FakeAgentSideConnection {
  readonly updates: SessionUpdateMsg[] = []
  readonly permissionRequests: unknown[] = []
  nextPermissionResponse: { outcome: { outcome: 'selected'; optionId: string } | { outcome: 'cancelled' } } = {
    outcome: { outcome: 'selected', optionId: 'allow' }
  }

  async sessionUpdate(msg: SessionUpdateMsg): Promise<void> {
    this.updates.push(msg)
  }

  async requestPermission(
    params: unknown
  ): Promise<{ outcome: { outcome: 'selected'; optionId: string } | { outcome: 'cancelled' } }> {
    this.permissionRequests.push(params)
    return this.nextPermissionResponse
  }
}

export class FakePiRpcProcess {
  private handlers: Array<(ev: PiRpcEvent) => void> = []

  // spies
  readonly prompts: Array<{ message: string; attachments: unknown[] }> = []
  readonly extensionUiResponses: unknown[] = []
  abortCount = 0
  // What pi reports for a prompt: `started` (a run follows, `agent_settled`
  // will arrive), `queued`, or `handled` (an extension command consumed it, so
  // no run and no `agent_settled`).
  promptDisposition: 'started' | 'queued' | 'handled' | undefined = 'started'
  // Per-call dispositions, consumed in prompt order; when empty the constant
  // `promptDisposition` above applies. Needed to script a queue whose turns
  // report different dispositions.
  readonly promptDispositions: Array<'started' | 'queued' | 'handled' | undefined> = []
  // Reject the next prompt the way pi does when it refuses the command.
  promptError: Error | null = null
  // When set, the next prompt() call waits for this before reporting its
  // response, so a test can deliver it after the turn already settled.
  promptGate: Promise<void> | null = null
  // Called synchronously once a prompt reaches pi, so a test can simulate pi
  // appending the user entry as the run starts.
  onPrompt: ((message: string) => void) | null = null
  sessionStats: unknown = { contextUsage: { tokens: 0, contextWindow: 200000 } }
  getSessionStatsCount = 0

  private exitHandlers: Array<(info: { code: number | null; signal: NodeJS.Signals | null }) => void> = []

  onEvent(handler: (ev: PiRpcEvent) => void): () => void {
    this.handlers.push(handler)
    return () => {
      this.handlers = this.handlers.filter(h => h !== handler)
    }
  }

  onExit(handler: (info: { code: number | null; signal: NodeJS.Signals | null }) => void): () => void {
    this.exitHandlers.push(handler)
    return () => {
      this.exitHandlers = this.exitHandlers.filter(h => h !== handler)
    }
  }

  emit(ev: PiRpcEvent) {
    for (const h of this.handlers) h(ev)
  }

  emitExit(info: { code: number | null; signal: NodeJS.Signals | null } = { code: 0, signal: null }) {
    for (const h of this.exitHandlers) h(info)
  }

  async prompt(message: string, attachments: unknown[] = []): Promise<'started' | 'queued' | 'handled' | undefined> {
    const error = this.promptError
    // One-shot: the next prompt call gets the failure, later ones do not.
    this.promptError = null
    const gate = this.promptGate
    this.promptGate = null
    const disposition = this.promptDispositions.length ? this.promptDispositions.shift() : this.promptDisposition
    this.prompts.push({ message, attachments })
    this.onPrompt?.(message)
    if (gate) await gate
    if (error) throw error
    return disposition
  }

  async abort(): Promise<void> {
    this.abortCount += 1
  }

  async sendExtensionUiResponse(response: unknown): Promise<void> {
    this.extensionUiResponses.push(response)
  }

  async getState(): Promise<any> {
    return {}
  }

  async getAvailableModels(): Promise<any> {
    return { models: [{ provider: 'test', id: 'model', name: 'model' }] }
  }

  async getMessages(): Promise<any> {
    return { messages: [] }
  }

  entries: unknown[] = []
  leafId: string | null = null
  // entrySince records the cursor each getEntries call used, so a test can
  // assert the adapter asked only for what pi appended since the last turn.
  readonly entrySince: Array<string | undefined> = []
  failGetEntries = false

  async getEntries(since?: string): Promise<any> {
    this.entrySince.push(since)
    if (this.failGetEntries) throw new Error('pi get_entries failed')
    if (!since) return { entries: this.entries, leafId: this.leafId }
    const index = this.entries.findIndex(entry => (entry as any)?.id === since)
    if (index < 0) throw new Error(`pi get_entries failed: Entry not found: ${since}`)
    return { entries: this.entries.slice(index + 1), leafId: this.leafId }
  }

  async getSessionStats(): Promise<any> {
    this.getSessionStatsCount += 1
    return this.sessionStats
  }
}

export function asAgentConn(conn: FakeAgentSideConnection): AgentSideConnection {
  // We only implement the method(s) used by PiAcpSession in tests.
  return conn as unknown as AgentSideConnection
}
