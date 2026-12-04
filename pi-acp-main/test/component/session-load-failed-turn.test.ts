import test from 'node:test'
import assert from 'node:assert/strict'

import { PiAcpAgent } from '../../src/acp/agent.js'
import { FakeAgentSideConnection, asAgentConn } from '../helpers/fakes.js'
import { PiRpcProcess } from '../../src/pi-rpc/process.js'

class FakeStore {
  get(_sessionId: string) {
    return { sessionId: 's1', cwd: '/tmp/project', sessionFile: '/tmp/s.jsonl', updatedAt: new Date().toISOString() }
  }
  upsert() {}
}

function fakeSpawn(messages: unknown[]) {
  return {
    onExit: () => () => {},
    onEvent: () => () => {},
    getMessages: async () => ({ messages }),
    getAvailableModels: async () => ({ models: [] }),
    getState: async () => ({ thinkingLevel: 'medium' })
  } as any
}

test('PiAcpAgent: loadSession keeps failed turns and message boundaries', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn([
      { role: 'user', content: [{ type: 'text', text: 'first' }], timestamp: 1_700_000_000_000 },
      {
        role: 'assistant',
        content: [],
        stopReason: 'error',
        errorMessage: 'Connection error.: read ECONNRESET',
        timestamp: 1_700_000_001_000
      },
      { role: 'user', content: [{ type: 'text', text: 'second' }], timestamp: 1_700_000_002_000 },
      {
        role: 'assistant',
        content: [{ type: 'text', text: 'answer' }],
        stopReason: 'stop',
        timestamp: 1_700_000_003_000
      }
    ])

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    const updates = conn.updates
      .map(u => (u as any).update)
      .filter(u => u && u.sessionUpdate !== 'available_commands_update')

    assert.deepEqual(
      updates.map(u => u.sessionUpdate),
      ['user_message_chunk', 'agent_message_chunk', 'user_message_chunk', 'agent_message_chunk']
    )

    const [first, failed, second, answer] = updates
    assert.equal(first.content.text, 'first')
    assert.equal(first._meta.piAcp.replay.timestamp, 1_700_000_000_000)
    assert.equal(failed.content.text, 'Turn failed: Connection error.: read ECONNRESET')
    assert.equal(failed._meta.piAcp.notice.kind, 'turn_error')
    assert.equal(failed._meta.piAcp.notice.level, 'error')
    assert.equal(second.content.text, 'second')
    assert.equal(answer.content.text, 'answer')

    const keys = [first, failed, second, answer].map(u => u._meta.piAcp.replay.key)
    assert.equal(new Set(keys).size, 4, 'each persisted message needs its own key')
    assert.equal(answer._meta.piAcp.replay.timestamp, 1_700_000_003_000)
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})

test('PiAcpAgent: loadSession keeps an empty user message countable', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn([
      { role: 'user', content: [], timestamp: 1_700_000_000_000 },
      { role: 'assistant', content: [{ type: 'text', text: 'answer' }], timestamp: 1_700_000_001_000 }
    ])

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    const user = conn.updates.map(u => (u as any).update).find(u => u?.sessionUpdate === 'user_message_chunk')
    assert.ok(user, 'empty user message must still produce a replay chunk')
    assert.equal(user.content.text, '')
    assert.equal(user._meta.piAcp.replay.timestamp, 1_700_000_000_000)
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})
