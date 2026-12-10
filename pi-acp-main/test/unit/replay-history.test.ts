import test from 'node:test'
import assert from 'node:assert/strict'
import { activeBranchEntries, loadReplayHistory } from '../../src/acp/replay-history.js'

const message = (id: string, parentId: string | null, text: string) => ({
  type: 'message',
  id,
  parentId,
  timestamp: '2026-12-10T13:24:44.603Z',
  message: { role: 'user', content: text }
})

test('loadReplayHistory: uses raw branch history, not context edits or compaction', async () => {
  const first = message('user', null, 'original prompt')
  const failed = {
    type: 'message',
    id: 'failed',
    parentId: 'user',
    message: { role: 'assistant', content: [{ type: 'thinking', thinking: 'partial thought' }], stopReason: 'error' }
  }
  const entries = [
    first,
    failed,
    { type: 'context_edit', id: 'omit', parentId: 'failed', targetId: 'failed', replacement: null },
    {
      type: 'context_edit',
      id: 'replace',
      parentId: 'omit',
      targetId: 'user',
      replacement: { content: 'model-only replacement' }
    },
    { type: 'compaction', id: 'compact', parentId: 'replace', firstKeptEntryId: 'compact', summary: 'summary' },
    message('tail', 'compact', 'continue'),
    message('abandoned', 'user', 'off branch')
  ]
  let contextCalls = 0
  const history = await loadReplayHistory({
    getEntries: async () => ({ entries, leafId: 'tail' }),
    getMessages: async () => {
      contextCalls++
      return { messages: [] }
    }
  })
  assert.equal(contextCalls, 0)
  assert.deepEqual(
    history.map(h => h.key),
    ['entry-user', 'entry-failed', 'entry-tail']
  )
  assert.equal(history[0].message, first.message, 'raw content and identity must be preserved')
  assert.equal(history[1].message, failed.message, 'partial failure must not disappear')
  assert.equal(history[0].timestamp, Date.parse(first.timestamp))
  assert.equal(first.message.content, 'original prompt', 'do not rewrite session entries')
})

test('loadReplayHistory: falls back safely for old Pi or an unknown leaf', async () => {
  const context = { role: 'assistant', content: [{ type: 'text', text: 'legacy answer' }] }
  for (const getEntries of [
    undefined,
    async () => {
      throw new Error('Unknown command: get_entries')
    },
    async () => ({ entries: [message('branch-1', null, 'one'), message('branch-2', null, 'two')], leafId: 'missing' }),
    async () => ({ entries: [message('branch-1', null, 'one')], leafId: null })
  ]) {
    const history = await loadReplayHistory({ getEntries, getMessages: async () => ({ messages: [context] }) })
    assert.deepEqual(history, [{ message: context, key: 'replay-0' }])
  }
})

test('loadReplayHistory: an empty raw session remains empty', async () => {
  assert.deepEqual(
    await loadReplayHistory({
      getEntries: async () => ({ entries: [], leafId: null }),
      getMessages: async () => {
        throw new Error('must not fetch context')
      }
    }),
    []
  )
})

test('activeBranchEntries: cycles do not duplicate messages or loop forever', () => {
  const entries = [message('a', 'b', 'one'), message('b', 'a', 'two')]
  assert.deepEqual(
    activeBranchEntries(entries, 'b').map(e => e.id),
    ['a', 'b']
  )
})
