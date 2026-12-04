import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpSession } from '../../src/acp/session.js'
import { FakeAgentSideConnection, FakePiRpcProcess, asAgentConn } from '../helpers/fakes.js'

function newSession() {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess()
  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: process.cwd(),
    mcpServers: [],
    proc: proc as any,
    conn: asAgentConn(conn),
    fileCommands: []
  })
  return { conn, proc, session }
}

function usageUpdates(conn: FakeAgentSideConnection) {
  return conn.updates.filter(entry => entry.update.sessionUpdate === 'usage_update')
}

async function waitFor(cond: () => boolean, timeoutMs = 1000): Promise<void> {
  const started = Date.now()
  while (!cond()) {
    if (Date.now() - started > timeoutMs) throw new Error('timed out waiting for condition')
    await new Promise(resolve => setTimeout(resolve, 1))
  }
}

test('PiAcpSession: turn_end refreshes context usage before the prompt settles', async () => {
  const { conn, proc } = newSession()
  proc.sessionStats = { contextUsage: { tokens: 1000, contextWindow: 10000 }, cost: 0.1 }

  proc.emit({ type: 'turn_end', message: { role: 'assistant' }, toolResults: [] })
  await waitFor(() => usageUpdates(conn).length === 1)
  assert.deepEqual(usageUpdates(conn)[0].update, {
    sessionUpdate: 'usage_update',
    used: 1000,
    size: 10000,
    cost: { amount: 0.1, currency: 'USD' }
  })

  proc.sessionStats = { contextUsage: { tokens: 2500, contextWindow: 10000 }, cost: 0.2 }
  proc.emit({ type: 'turn_end', message: { role: 'assistant' }, toolResults: [] })
  await waitFor(() => usageUpdates(conn).length === 2)
  assert.equal((usageUpdates(conn)[1].update as any).used, 2500)
})

test('PiAcpSession: auto compaction end refreshes context usage', async () => {
  const { conn, proc } = newSession()
  proc.sessionStats = { contextUsage: { tokens: 300, contextWindow: 10000 } }

  proc.emit({ type: 'auto_compaction_end', aborted: false, willRetry: false })
  await waitFor(() => usageUpdates(conn).length === 1)
  assert.equal((usageUpdates(conn)[0].update as any).used, 300)
})

test('PiAcpSession: concurrent context refreshes serialize and coalesce', async () => {
  const { conn, proc, session } = newSession()
  proc.sessionStats = { contextUsage: { tokens: 1000, contextWindow: 10000 } }

  await Promise.all([session.emitContextUsage(), session.emitContextUsage(), session.emitContextUsage()])

  // The first query runs; the other calls request one trailing refresh.
  assert.equal(proc.getSessionStatsCount, 2)
  assert.equal(usageUpdates(conn).length, 1)
})

test('PiAcpSession: usage_update carries authoritative session tokens', async () => {
  const { conn, proc } = newSession()
  proc.sessionStats = {
    contextUsage: { tokens: 3000, contextWindow: 10000 },
    cost: 0.3,
    tokens: { input: 2000, output: 300, cacheRead: 1000, cacheWrite: 50, total: 3350 }
  }

  proc.emit({ type: 'turn_end', message: { role: 'assistant' }, toolResults: [] })
  await waitFor(() => usageUpdates(conn).length === 1)
  assert.deepEqual(usageUpdates(conn)[0].update, {
    sessionUpdate: 'usage_update',
    used: 3000,
    size: 10000,
    cost: { amount: 0.3, currency: 'USD' },
    _meta: {
      piAcp: {
        sessionTokens: {
          totalTokens: 3350,
          inputTokens: 2000,
          outputTokens: 300,
          cachedReadTokens: 1000,
          cachedWriteTokens: 50
        }
      }
    }
  })
})

test('PiAcpSession: token total changes emit even when context usage is unchanged', async () => {
  const { conn, proc } = newSession()
  proc.sessionStats = {
    contextUsage: { tokens: 1000, contextWindow: 10000 },
    tokens: { input: 800, output: 200, total: 1000 }
  }

  proc.emit({ type: 'turn_end', message: { role: 'assistant' }, toolResults: [] })
  await waitFor(() => usageUpdates(conn).length === 1)

  proc.sessionStats = {
    contextUsage: { tokens: 1000, contextWindow: 10000 },
    tokens: { input: 1800, output: 400, total: 2200 }
  }
  proc.emit({ type: 'turn_end', message: { role: 'assistant' }, toolResults: [] })
  await waitFor(() => usageUpdates(conn).length === 2)
  assert.equal((usageUpdates(conn)[1].update as any)._meta.piAcp.sessionTokens.totalTokens, 2200)
})
