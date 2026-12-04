import test from 'node:test'
import assert from 'node:assert/strict'
import type { PlanEntry } from '@agentclientprotocol/sdk'

import { PiAcpAgent } from '../../src/acp/agent.js'
import { FakeAgentSideConnection, asAgentConn } from '../helpers/fakes.js'
import { PiRpcProcess } from '../../src/pi-rpc/process.js'

class FakeStore {
  get(_sessionId: string) {
    return { sessionId: 's1', cwd: '/tmp/project', sessionFile: '/tmp/s.jsonl', updatedAt: new Date().toISOString() }
  }
  upsert() {}
}

function fakeSpawn(opts: { entries?: unknown[]; leafId?: string | null; failEntries?: boolean }) {
  return {
    onExit: () => () => {},
    onEvent: () => () => {},
    getMessages: async () => ({ messages: [] }),
    getAvailableModels: async () => ({ models: [] }),
    getState: async () => ({ thinkingLevel: 'medium' }),
    getEntries: async () => {
      if (opts.failEntries) throw new Error('Unknown command: get_entries')
      return { entries: opts.entries ?? [], leafId: opts.leafId ?? null }
    }
  } as any
}

function planUpdates(conn: FakeAgentSideConnection): PlanEntry[][] {
  return conn.updates
    .map(u => u.update)
    .filter((u): u is { sessionUpdate: 'plan'; entries: PlanEntry[] } => (u as any).sessionUpdate === 'plan')
    .map(u => u.entries)
}

const subagentEntry = (id: string, parentId: string | null, data: Record<string, unknown>) => ({
  type: 'custom',
  id,
  parentId,
  customType: 'acp:subagents',
  timestamp: '2026-01-01T00:00:00.000Z',
  data
})

test('PiAcpAgent: session/load restores the subagent fleet from the active branch', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn({
      leafId: 'plan',
      entries: [
        subagentEntry('root', null, {
          id: 'gui-1',
          type: 'subagent',
          description: 'audit docs',
          status: 'started',
          task: 'read the docs and report',
          provider: 'deepseek',
          model: 'deepseek-v4',
          thinking: 'max',
          parentTurn: 2
        }),
        subagentEntry('done', 'root', {
          id: 'gui-1',
          type: 'subagent',
          description: 'audit docs',
          status: 'completed',
          task: 'read the docs and report',
          provider: 'deepseek',
          model: 'deepseek-v4',
          thinking: 'max',
          parentTurn: 2,
          tokens: 1200,
          inputTokens: 1100,
          outputTokens: 100
        }),
        {
          type: 'custom',
          id: 'rec',
          parentId: 'done',
          customType: 'subagents:record',
          timestamp: '2026-01-01T00:00:00.000Z',
          data: {
            id: 'gui-1',
            type: 'subagent',
            description: 'audit docs',
            status: 'completed',
            task: 'read the docs and report',
            result: 'all good',
            startedAt: 1000,
            completedAt: 2400,
            provider: 'deepseek',
            model: 'deepseek-v4',
            thinking: 'max',
            parentTurn: 2,
            tokens: 1200,
            inputTokens: 1100,
            outputTokens: 100
          }
        },
        // Appended by pi's session_shutdown hook: a runtime reset, not history.
        subagentEntry('clear', 'rec', { clear: true }),
        // Started but never finished: the old process exited mid-run.
        subagentEntry('zombie', 'clear', {
          id: 'gui-3',
          type: 'subagent',
          description: 'killed mid-run',
          status: 'started'
        }),
        {
          type: 'custom',
          id: 'plan',
          parentId: 'zombie',
          customType: 'acp:plan',
          timestamp: '2026-01-01T00:00:00.000Z',
          data: { op: 'snapshot', ns: 'default', items: [{ id: 'p1', title: 'step one', status: 'done' }] }
        },
        // Abandoned branch: must not appear in the restored plan.
        subagentEntry('abandoned', 'root', {
          id: 'gui-2',
          type: 'subagent',
          description: 'abandoned branch',
          status: 'completed'
        })
      ]
    })

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    const plans = planUpdates(conn)
    assert.equal(plans.length, 1, 'restore emits one plan update, not one per entry')
    const entries = plans[0]
    assert.equal(entries.length, 3, 'crib plan first, then the two on-branch agents')
    assert.equal(entries[0].content, 'step one')
    assert.equal(entries[0].status, 'completed')

    const piAcp = (entry: PlanEntry) => (entry._meta as any)?.piAcp
    const first = entries[1]
    assert.equal(first.status, 'completed')
    assert.equal(piAcp(first)?.section, 'agents')
    const agent1 = piAcp(first)?.subagent as Record<string, unknown>
    assert.equal(agent1.id, 'gui-1')
    assert.equal(agent1.task, 'read the docs and report')
    assert.equal(agent1.result, 'all good')
    assert.equal(agent1.durationMs, 1400)
    assert.equal(agent1.parentTurn, 2)
    assert.equal(agent1.provider, 'deepseek')
    assert.equal(agent1.model, 'deepseek-v4')
    assert.equal(agent1.thinking, 'max')
    assert.equal(agent1.tokens, 1200)

    const second = entries[2]
    assert.equal(second.status, 'completed', 'a restored in_progress row must not look live')
    assert.match(second.content, /\(aborted\)$/)
    assert.equal(piAcp(second)?.subagent.id, 'gui-3')

    assert.ok(
      !entries.some(e => piAcp(e)?.subagent?.id === 'gui-2'),
      'off-branch agents are excluded'
    )
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})

test('PiAcpAgent: session/load still works when get_entries is unsupported', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () => fakeSpawn({ failEntries: true })

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    assert.equal(planUpdates(conn).length, 0)
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})
