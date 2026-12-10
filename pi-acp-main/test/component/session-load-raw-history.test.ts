import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpAgent } from '../../src/acp/agent.js'
import { PiRpcProcess } from '../../src/pi-rpc/process.js'
import { FakeAgentSideConnection, asAgentConn } from '../helpers/fakes.js'

// Like a real Pi auto-retry: get_messages has omitted the failed attempt
// through context_edit, but the raw branch still contains its partial thought
// and error. The display must not confuse model context with the transcript.
test('PiAcpAgent: loadSession restores omitted failures and pre-compaction messages', async () => {
  const at = 1_700_000_000_000
  const entries = [
    {
      type: 'message',
      id: 'user',
      parentId: null,
      timestamp: new Date(at).toISOString(),
      message: { role: 'user', content: 'question' }
    },
    {
      type: 'message',
      id: 'assistant',
      parentId: 'user',
      message: {
        role: 'assistant',
        content: [
          { type: 'thinking', thinking: 'first thought' },
          { type: 'toolCall', id: 'call-1', name: 'read', arguments: { path: 'a.go' } }
        ]
      }
    },
    {
      type: 'message',
      id: 'result',
      parentId: 'assistant',
      message: {
        role: 'toolResult',
        toolCallId: 'call-1',
        toolName: 'read',
        content: [{ type: 'text', text: 'package a' }]
      }
    },
    {
      type: 'message',
      id: 'failed',
      parentId: 'result',
      message: {
        role: 'assistant',
        content: [
          { type: 'thinking', thinking: 'partial thought' },
          { type: 'text', text: ' ' }
        ],
        stopReason: 'error',
        errorMessage: 'terminated: other side closed (UND_ERR_SOCKET)'
      }
    },
    { type: 'context_edit', id: 'omit', parentId: 'failed', targetId: 'failed', replacement: null },
    {
      type: 'message',
      id: 'failed-502',
      parentId: 'omit',
      message: {
        role: 'assistant',
        content: [],
        stopReason: 'error',
        errorMessage: 'hub API error (502)'
      }
    },
    { type: 'context_edit', id: 'omit-502', parentId: 'failed-502', targetId: 'failed-502', replacement: null },
    {
      type: 'compaction',
      id: 'compact',
      parentId: 'omit-502',
      firstKeptEntryId: 'compact',
      summary: 'context summary'
    },
    {
      type: 'message',
      id: 'answer',
      parentId: 'compact',
      message: {
        role: 'assistant',
        content: [
          { type: 'thinking', thinking: 'after retry' },
          { type: 'text', text: 'answer' }
        ],
        timestamp: at + 1000,
        stopReason: 'stop'
      }
    },
    {
      type: 'message',
      id: 'abandoned',
      parentId: 'user',
      message: {
        role: 'assistant',
        content: [{ type: 'text', text: 'not on this branch' }]
      }
    }
  ]
  const originalSpawn = PiRpcProcess.spawn
  let contextCalls = 0
  ;(PiRpcProcess as any).spawn = async () => ({
    onExit: () => () => {},
    onEvent: () => () => {},
    getEntries: async () => ({ entries, leafId: 'answer' }),
    getMessages: async () => {
      contextCalls++
      return { messages: [entries[8].message] }
    },
    getAvailableModels: async () => ({ models: [] }),
    getState: async () => ({ thinkingLevel: 'medium' })
  })
  try {
    const conn = new FakeAgentSideConnection()
    const agent = new PiAcpAgent(asAgentConn(conn))
    ;(agent as any).store = {
      get: () => ({ sessionId: 's1', cwd: '/tmp/project', sessionFile: '/tmp/s.jsonl' }),
      upsert() {}
    }
    await agent.initialize({ protocolVersion: 1, clientCapabilities: { terminal: false } } as any)
    await agent.loadSession({ sessionId: 's1', cwd: '/tmp/project', mcpServers: [] } as any)

    assert.equal(contextCalls, 0, 'raw history is authoritative for display')
    const updates = conn.updates.map(u => u.update as any).filter(u => u.sessionUpdate !== 'available_commands_update')
    assert.deepEqual(
      updates.map(u => u.sessionUpdate),
      [
        'user_message_chunk',
        'agent_thought_chunk',
        'tool_call',
        'tool_call_update',
        'agent_thought_chunk',
        'agent_message_chunk',
        'agent_message_chunk',
        'agent_message_chunk',
        'agent_thought_chunk',
        'agent_message_chunk'
      ]
    )
    assert.deepEqual(
      updates.filter(u => u.sessionUpdate === 'agent_thought_chunk').map(u => u.content.text),
      ['first thought', 'partial thought', 'after retry']
    )
    const errors = updates.filter(u => u._meta?.piAcp?.notice?.kind === 'turn_error')
    assert.deepEqual(
      errors.map(u => u.content.text),
      ['Turn failed: terminated: other side closed (UND_ERR_SOCKET)', 'Turn failed: hub API error (502)']
    )
    assert.ok(errors.every(u => u._meta.piAcp.notice.level === 'error'))
    const tool = updates.find(u => u.sessionUpdate === 'tool_call')
    assert.equal(tool.toolCallId, 'call-1')
    assert.equal(tool.title, 'read a.go')
    assert.deepEqual(tool.rawInput, { path: 'a.go' })
    const result = updates.find(u => u.sessionUpdate === 'tool_call_update')
    assert.equal(result.toolCallId, tool.toolCallId)
    assert.equal(result.status, 'completed')
    assert.equal(updates[0]._meta.piAcp.replay.key, 'entry-user')
    assert.equal(updates[0]._meta.piAcp.replay.timestamp, at)
    assert.equal(updates.at(-1)._meta.piAcp.replay.timestamp, at + 1000)
    assert.ok(!JSON.stringify(updates).includes('not on this branch'))
  } finally {
    PiRpcProcess.spawn = originalSpawn
  }
})
