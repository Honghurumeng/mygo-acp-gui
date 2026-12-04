import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpAgent } from '../../src/acp/agent.js'
import { PiAcpSession } from '../../src/acp/session.js'
import { FakeAgentSideConnection, FakePiRpcProcess, asAgentConn } from '../helpers/fakes.js'

class FakeSessions {
  constructor(private readonly session: PiAcpSession) {}
  maybeGet(_id: string) {
    return this.session
  }
  get(_id: string) {
    return this.session
  }
}

test('PiAcpAgent: prompt returns turn usage and emits context usage', async () => {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess()
  proc.sessionStats = {
    contextUsage: { tokens: 4200, contextWindow: 200000, percent: 2.1 },
    cost: 0.0123
  }

  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: process.cwd(),
    mcpServers: [],
    proc: proc as any,
    conn: asAgentConn(conn),
    fileCommands: []
  })

  const agent = new PiAcpAgent(asAgentConn(conn))
  ;(agent as any).sessions = new FakeSessions(session) as any

  const pending = agent.prompt({
    sessionId: 's1',
    prompt: [{ type: 'text', text: 'hello' }]
  } as any)

  await new Promise(r => setTimeout(r, 0))
  proc.emit({
    type: 'message_update',
    usage: { input: 1200, output: 100, cacheRead: 900, cacheWrite: 0, reasoning: 40, totalTokens: 2200 },
    assistantMessageEvent: { type: 'text_delta', delta: 'hi' }
  })
  proc.emit({ type: 'agent_settled' })

  const res = await pending

  assert.equal(res.stopReason, 'end_turn')
  assert.deepEqual(res.usage, {
    totalTokens: 2200,
    inputTokens: 1200,
    outputTokens: 100,
    thoughtTokens: 40,
    cachedReadTokens: 900
  })
  assert.deepEqual(
    conn.updates.find(entry => entry.update.sessionUpdate === 'usage_update')?.update,
    {
      sessionUpdate: 'usage_update',
      used: 4200,
      size: 200000,
      cost: { amount: 0.0123, currency: 'USD' }
    }
  )
  assert.equal(proc.getSessionStatsCount, 1)
})

test('PiAcpAgent: omits usage when pi reports no tokens', async () => {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess()
  proc.sessionStats = { contextUsage: { tokens: 10, contextWindow: 1000 } }

  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: process.cwd(),
    mcpServers: [],
    proc: proc as any,
    conn: asAgentConn(conn),
    fileCommands: []
  })

  const agent = new PiAcpAgent(asAgentConn(conn))
  ;(agent as any).sessions = new FakeSessions(session) as any

  const pending = agent.prompt({
    sessionId: 's1',
    prompt: [{ type: 'text', text: 'hello' }]
  } as any)

  await new Promise(r => setTimeout(r, 0))
  proc.emit({ type: 'message_update', assistantMessageEvent: { type: 'text_delta', delta: 'hi' } })
  proc.emit({ type: 'agent_settled' })

  const res = await pending
  assert.equal(res.usage, undefined)
})
