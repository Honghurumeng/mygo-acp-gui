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

test('PiAcpAgent: loadSession replays thinking blocks as agent_thought_chunk', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn([
      {
        role: 'assistant',
        content: [
          { type: 'thinking', thinking: 'let me think', thinkingSignature: 'reasoning_content' },
          { type: 'text', text: 'answer' }
        ]
      }
    ])

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    const chunks = conn.updates
      .map(u => (u as any).update)
      .filter(u => u?.sessionUpdate === 'agent_thought_chunk' || u?.sessionUpdate === 'agent_message_chunk')
      .map(({ _meta, ...update }) => update)

    assert.deepEqual(chunks, [
      { sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: 'let me think' } },
      { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'answer' } }
    ])
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})

test('PiAcpAgent: loadSession skips empty thinking blocks and keeps block order', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn([
      {
        role: 'assistant',
        content: [
          { type: 'text', text: 'first' },
          { type: 'thinking', thinking: '' },
          { type: 'thinking', thinking: 'then think' }
        ]
      }
    ])

  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = new FakeStore()

    await agent.initialize({ protocolVersion: 1, clientCapabilities: {} } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    const chunks = conn.updates
      .map(u => (u as any).update)
      .filter(u => u?.sessionUpdate === 'agent_thought_chunk' || u?.sessionUpdate === 'agent_message_chunk')
      .map(({ _meta, ...update }) => update)

    assert.deepEqual(chunks, [
      { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'first' } },
      { sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: 'then think' } }
    ])
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})
