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

test('PiAcpAgent: loadSession replays user images as user_message_chunk blocks', async () => {
  const originalSpawn = PiRpcProcess.spawn
  ;(PiRpcProcess as any).spawn = async () =>
    fakeSpawn([
      {
        role: 'user',
        content: [
          { type: 'text', text: 'look' },
          { type: 'image', data: 'aGVsbG8=', mimeType: 'image/png' }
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
      .filter(u => u?.sessionUpdate === 'user_message_chunk')
      .map(({ _meta, ...update }) => update)

    assert.deepEqual(chunks, [
      { sessionUpdate: 'user_message_chunk', content: { type: 'text', text: 'look' } },
      { sessionUpdate: 'user_message_chunk', content: { type: 'image', mimeType: 'image/png', data: 'aGVsbG8=' } }
    ])
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})
