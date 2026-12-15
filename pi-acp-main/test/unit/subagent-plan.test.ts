import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  parseSubagentEntry,
  parseSubagentRecord,
  mergeSubagent,
  toPlanEntries,
  SUBAGENT_PLAN_CUSTOM_TYPE,
  SUBAGENT_RECORD_CUSTOM_TYPE,
  type BridgeSubagent
} from '../../src/acp/subagent-plan.js'

test('SUBAGENT_PLAN_CUSTOM_TYPE is the agreed custom entry type', () => {
  assert.equal(SUBAGENT_PLAN_CUSTOM_TYPE, 'acp:subagents')
})

test('parseSubagentEntry: single agent record', () => {
  const parsed = parseSubagentEntry({
    id: 'a',
    type: 'Explore',
    description: 'find',
    status: 'started',
    task: 'Inspect the auth flow.',
    provider: 'anthropic',
    model: 'claude-sonnet-4-5',
    thinking: 'high',
    tokens: 4200,
    inputTokens: 3000,
    outputTokens: 700,
    cacheReadTokens: 500,
    parentTurn: 3
  })
  assert.deepEqual(parsed, {
    agent: {
      id: 'a',
      type: 'Explore',
      description: 'find',
      status: 'started',
      task: 'Inspect the auth flow.',
      provider: 'anthropic',
      model: 'claude-sonnet-4-5',
      thinking: 'high',
      tokens: 4200,
      inputTokens: 3000,
      outputTokens: 700,
      cacheReadTokens: 500,
      cacheWriteTokens: undefined,
      parentTurn: 3
    }
  })
})

test('parseSubagentEntry: clear signal', () => {
  assert.deepEqual(parseSubagentEntry({ clear: true }), { clear: true })
})

test('parseSubagentEntry: missing/blank id → null', () => {
  assert.equal(parseSubagentEntry({ status: 'started' }), null)
  assert.equal(parseSubagentEntry({ id: '', status: 'started' }), null)
})

test('parseSubagentEntry: non-object → null', () => {
  assert.equal(parseSubagentEntry(undefined), null)
  assert.equal(parseSubagentEntry('nope'), null)
})

test('parseSubagentEntry: coerces non-string optional fields to undefined', () => {
  const parsed = parseSubagentEntry({
    id: 'a',
    type: 5,
    description: null,
    status: 42,
    task: {},
    provider: 1,
    model: null,
    thinking: [],
    tokens: 'lots',
    inputTokens: -5,
    outputTokens: Number.NaN,
    parentTurn: 2.7
  })
  assert.deepEqual(parsed, {
    agent: {
      id: 'a',
      type: undefined,
      description: undefined,
      status: undefined,
      task: undefined,
      provider: undefined,
      model: undefined,
      thinking: undefined,
      tokens: undefined,
      inputTokens: undefined,
      outputTokens: undefined,
      cacheReadTokens: undefined,
      cacheWriteTokens: undefined,
      parentTurn: 2 // counters are truncated, not rounded
    }
  })
})

test('toPlanEntries: status mapping', () => {
  const fleet: BridgeSubagent[] = [
    { id: '1', description: 'a', status: 'created' },
    { id: '2', description: 'b', status: 'started' },
    { id: '3', description: 'c', status: 'steered' },
    { id: '4', description: 'd', status: 'compacted' },
    { id: '5', description: 'e', status: 'completed' },
    { id: '6', description: 'f', status: 'failed' },
    { id: '7', description: 'g', status: 'aborted' }
  ]
  assert.deepEqual(
    toPlanEntries(fleet).map(e => e.status),
    ['pending', 'in_progress', 'in_progress', 'in_progress', 'completed', 'completed', 'completed']
  )
})

test('SUBAGENT_RECORD_CUSTOM_TYPE is pi-subagents own entry type', () => {
  assert.equal(SUBAGENT_RECORD_CUSTOM_TYPE, 'subagents:record')
})

test('parseSubagentRecord: final record with result + duration from timestamps', () => {
  const rec = parseSubagentRecord({
    id: 'a',
    type: 'Explore',
    description: 'find',
    status: 'completed',
    task: 'Inspect the auth flow.',
    result: 'found 3 files',
    startedAt: 1000,
    completedAt: 4200,
    provider: 'anthropic',
    model: 'claude-sonnet-4-5',
    thinking: 'high',
    tokens: 4200,
    parentTurn: 3
  })
  assert.deepEqual(rec, {
    id: 'a',
    type: 'Explore',
    description: 'find',
    status: 'completed',
    task: 'Inspect the auth flow.',
    result: 'found 3 files',
    error: undefined,
    durationMs: 3200,
    provider: 'anthropic',
    model: 'claude-sonnet-4-5',
    thinking: 'high',
    tokens: 4200,
    inputTokens: undefined,
    outputTokens: undefined,
    cacheReadTokens: undefined,
    cacheWriteTokens: undefined,
    parentTurn: 3
  })
})

test('parseSubagentRecord: missing id → null', () => {
  assert.equal(parseSubagentRecord({ status: 'completed', result: 'x' }), null)
})

test('toPlanEntries: id/description/task/result/error/duration surface in entry _meta', () => {
  const big = 'x'.repeat(9000)
  const bigTask = 't'.repeat(9000)
  const bigError = 'e'.repeat(9000)
  const entries = toPlanEntries([
    {
      id: '1',
      type: 'Explore',
      description: 'a',
      status: 'completed',
      task: bigTask,
      result: big,
      durationMs: 1234,
      provider: 'anthropic',
      model: 'claude-sonnet-4-5',
      thinking: 'high',
      tokens: 4200,
      inputTokens: 3000,
      outputTokens: 700,
      cacheReadTokens: 400,
      cacheWriteTokens: 100,
      parentTurn: 3
    },
    { id: '2', description: 'b', status: 'error', error: bigError },
    { id: '3', description: 'c', status: 'started' }
  ] as BridgeSubagent[])

  const meta0 = entries[0]._meta as {
    piAcp: {
      subagent: {
        id: string
        description: string
        task: string
        result: string
        durationMs: number
        provider: string
        model: string
        thinking: string
        tokens: number
        inputTokens: number
        outputTokens: number
        cacheReadTokens: number
        cacheWriteTokens: number
        parentTurn: number
      }
    }
  }
  assert.equal(meta0.piAcp.subagent.id, '1')
  assert.equal(meta0.piAcp.subagent.description, 'a')
  assert.equal(meta0.piAcp.subagent.durationMs, 1234)
  assert.equal(meta0.piAcp.subagent.provider, 'anthropic')
  assert.equal(meta0.piAcp.subagent.model, 'claude-sonnet-4-5')
  assert.equal(meta0.piAcp.subagent.thinking, 'high')
  assert.equal(meta0.piAcp.subagent.tokens, 4200)
  assert.equal(meta0.piAcp.subagent.inputTokens, 3000)
  assert.equal(meta0.piAcp.subagent.outputTokens, 700)
  assert.equal(meta0.piAcp.subagent.cacheReadTokens, 400)
  assert.equal(meta0.piAcp.subagent.cacheWriteTokens, 100)
  assert.equal(meta0.piAcp.subagent.parentTurn, 3)
  assert.equal(meta0.piAcp.subagent.task, bigTask) // task crosses whole, no preview
  assert.equal(meta0.piAcp.subagent.result, big) // result crosses whole, no preview

  const meta1 = entries[1]._meta as { piAcp: { subagent: { error: string } } }
  assert.equal(meta1.piAcp.subagent.error, bigError) // error crosses whole, no preview

  assert.deepEqual(entries[2]._meta, { piAcp: { section: 'agents', subagent: { id: '3', description: 'c' } } })
})

test('toPlanEntries: content formatting + failed annotation + accepts a Map iterator', () => {
  const fleet = new Map<string, BridgeSubagent>()
  fleet.set('1', { id: '1', type: 'Explore', description: 'find auth', status: 'started' })
  fleet.set('2', { id: '2', description: 'no type', status: 'started' })
  fleet.set('3', { id: '3', type: 'Agent', description: 'broke', status: 'failed' })
  fleet.set('agent-42', { id: 'agent-42', status: 'created' })

  const [typed, untyped, failed, idOnly] = toPlanEntries(fleet.values())
  assert.equal(typed.content, '[Explore] find auth')
  assert.equal(untyped.content, 'no type')
  assert.equal(failed.content, '[Agent] broke (failed)')
  assert.equal(idOnly.content, 'agent-42') // falls back to id when no description
  assert.equal(typed.priority, 'medium')
})

test('toPlanEntries: terminal statuses map to completed but keep a distinct annotation', () => {
  const fleet = new Map<string, BridgeSubagent>()
  fleet.set('a', { id: 'a', description: 'x', status: 'aborted' })
  fleet.set('e', { id: 'e', description: 'x', status: 'error' })
  fleet.set('s', { id: 's', description: 'x', status: 'stopped' })

  const [aborted, errored, stopped] = toPlanEntries(fleet.values())
  // ACP has only pending/in_progress/completed, so all render as completed…
  assert.equal(aborted.status, 'completed')
  assert.equal(errored.status, 'completed')
  assert.equal(stopped.status, 'completed')
  // …but the raw terminal state is preserved in the content.
  assert.equal(aborted.content, 'x (aborted)')
  assert.equal(errored.content, 'x (errored)')
  assert.equal(stopped.content, 'x (stopped)')
})

test('mergeSubagent: keeps the task when a later record omits it', () => {
  let a = mergeSubagent(undefined, { id: '1', status: 'started', task: 'Inspect the auth flow.' })
  a = mergeSubagent(a, { id: '1', status: 'completed', result: 'done' })
  assert.equal(a.task, 'Inspect the auth flow.')
})

test('mergeSubagent: keeps the child model when a later record omits it', () => {
  // The lifecycle records carry the model, pi-subagents' final record may not.
  let a = mergeSubagent(undefined, {
    id: '1',
    status: 'started',
    provider: 'anthropic',
    model: 'claude-sonnet-4-5',
    thinking: 'high'
  })
  a = mergeSubagent(a, { id: '1', status: 'completed', result: 'done' })
  assert.equal(a.provider, 'anthropic')
  assert.equal(a.model, 'claude-sonnet-4-5')
  assert.equal(a.thinking, 'high')
})

test('mergeSubagent: keeps the token counters and parent turn when a later record omits them', () => {
  // The live lifecycle entries carry the counters; a terminal record may not.
  let a = mergeSubagent(undefined, { id: '1', status: 'started', tokens: 4200, inputTokens: 3000, parentTurn: 3 })
  a = mergeSubagent(a, { id: '1', status: 'completed', result: 'done' })
  assert.equal(a.tokens, 4200)
  assert.equal(a.inputTokens, 3000)
  assert.equal(a.parentTurn, 3)

  // A later record with real counters wins.
  a = mergeSubagent(a, { id: '1', status: 'completed', tokens: 5000, parentTurn: 4 })
  assert.equal(a.tokens, 5000)
  assert.equal(a.parentTurn, 4)
})

test('mergeSubagent: a specific terminal reason is not clobbered by the generic `failed`', () => {
  // Specific record status arrives first, then the extension's generic `failed` event.
  let a = mergeSubagent(undefined, { id: '1', status: 'error' })
  a = mergeSubagent(a, { id: '1', status: 'failed' })
  assert.equal(a.status, 'error', 'generic failed must not overwrite the specific error')

  // And the reverse arrival order also keeps the specific reason.
  let b = mergeSubagent(undefined, { id: '2', status: 'failed' })
  b = mergeSubagent(b, { id: '2', status: 'aborted' })
  assert.equal(b.status, 'aborted')
})
