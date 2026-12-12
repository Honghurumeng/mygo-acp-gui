import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpAgent } from '../../src/acp/agent.js'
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

/** Settle the turn the test just started, the way pi reports a finished run. */
function settle(proc: FakePiRpcProcess) {
  proc.emit({ type: 'agent_start' })
  proc.emit({ type: 'turn_end' })
  proc.emit({ type: 'agent_end' })
  proc.emit({ type: 'agent_settled' })
}

function userEntry(id: string) {
  return { type: 'message', id, parentId: null, message: { role: 'user', content: [{ type: 'text', text: id }] } }
}

function assistantEntry(id: string, parentId: string) {
  return { type: 'message', id, parentId, message: { role: 'assistant', content: [{ type: 'text', text: 'ok' }] } }
}

test('PiAcpSession: a settled prompt reports the user entry pi appended for it', async () => {
  const { proc, session } = newSession()

  const pending = session.prompt('hello')
  await new Promise(r => setTimeout(r, 0))
  // pi appends the user message when the run starts, before the turn settles.
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  settle(proc)

  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u1')
  // The cursor stops at that user message, so a prompt pi already started
  // while this one settled still belongs to its own turn's lookup.
  assert.deepEqual(proc.entrySince, [undefined])

  const next = session.prompt('again')
  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(userEntry('u2'), assistantEntry('a2', 'u2'))
  settle(proc)

  assert.equal(await next, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
  assert.deepEqual(proc.entrySince, [undefined, 'u1'])
})

test('PiAcpSession: a prompt that created no user message reports no entry', async () => {
  const { proc, session } = newSession()
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  // Hydrate first, so the cursor exists and the lookup returns nothing new.
  await session.hydrateFromHistory()

  const pending = session.prompt('/handled-by-extension')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)

  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), undefined)
})

test('PiAcpSession: an unreadable entry list invalidates the cursor instead of mislabeling a turn', async () => {
  const { proc, session } = newSession()
  proc.failGetEntries = true

  const pending = session.prompt('hello')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)

  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), undefined)

  // The next turn cannot tell its own user message from the history it never
  // read, so it re-seeds the cursor and reports nothing rather than pointing at
  // the first user message of the session.
  proc.failGetEntries = false
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  const next = session.prompt('again')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)

  assert.equal(await next, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), undefined)
  // One failed incremental query, then one full listing to re-seed.
  assert.deepEqual(proc.entrySince, [undefined, undefined])

  // The cursor now sits at the newest entry, so the following turn is exact.
  const third = session.prompt('and again')
  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(userEntry('u2'), assistantEntry('a2', 'u2'))
  settle(proc)

  assert.equal(await third, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
  assert.deepEqual(proc.entrySince, [undefined, undefined, 'a1'])
})

test('PiAcpSession: a failed cursor re-seed keeps the cursor lost for the next turn', async () => {
  const { proc, session } = newSession()
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  proc.failGetEntries = true

  const pending = session.prompt('hello')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)
  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), undefined)

  // The re-seed fails as well: the following turn must try again, not fall back
  // to the first user message in the list.
  const next = session.prompt('again')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)
  assert.equal(await next, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), undefined)

  proc.failGetEntries = false
  const third = session.prompt('and again')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)
  assert.equal(await third, 'end_turn')
  // This turn re-seeded successfully and therefore reports no entry either.
  assert.equal(session.consumeTurnUserEntry(), undefined)

  proc.entries.push(userEntry('u2'), assistantEntry('a2', 'u2'))
  const fourth = session.prompt('once more')
  await new Promise(r => setTimeout(r, 0))
  settle(proc)
  assert.equal(await fourth, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
})

test('PiAcpSession: restoring a session seeds the cursor from the newest entry', async () => {
  const { proc, session } = newSession()
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  proc.leafId = 'a1'

  await session.hydrateFromHistory()
  assert.deepEqual(proc.entrySince, [undefined])

  const pending = session.prompt('hello')
  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(userEntry('u2'), assistantEntry('a2', 'u2'))
  settle(proc)

  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
  assert.deepEqual(proc.entrySince, [undefined, 'a1'])
})

test('PiAcpSession: a fork re-seeds the cursor so the copied prompt is not reported', async () => {
  const { proc, session } = newSession()
  // A fork copies the branch into a new file: the copied user message is the
  // first entry in it and must never be reported as the next prompt's id.
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  await session.seedEntryCursor()
  assert.deepEqual(proc.entrySince, [undefined])

  const pending = session.prompt('after the fork')
  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(userEntry('u2'), assistantEntry('a2', 'u2'))
  settle(proc)

  assert.equal(await pending, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
  assert.deepEqual(proc.entrySince, [undefined, 'a1'])
})

test('PiAcpSession: queued prompts report their own user entries in order', async () => {
  const { proc, session } = newSession()

  const first = session.prompt('one')
  const second = session.prompt('two')
  await new Promise(r => setTimeout(r, 0))
  proc.entries = [userEntry('u1')]
  settle(proc)
  assert.equal(await first, 'end_turn')

  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(assistantEntry('a1', 'u1'), userEntry('u2'))
  settle(proc)
  assert.equal(await second, 'end_turn')

  assert.equal(session.consumeTurnUserEntry(), 'u1')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
})

test("PiAcpSession: a cancelled queued prompt never claims the running turn's entry", async () => {
  const { proc, session } = newSession()

  const first = session.prompt('one')
  const second = session.prompt('two')
  assert.equal(proc.prompts.length, 1)

  // pi appended the running turn's user message before the cancel arrived.
  await new Promise(r => setTimeout(r, 0))
  proc.entries = [userEntry('u1')]
  await session.cancel()

  // The queued prompt never started, so it created no entry and must not move
  // the cursor onto the running turn's message.
  assert.equal(await second, 'cancelled')
  assert.equal(session.consumeTurnUserEntry(), undefined)

  settle(proc)
  assert.equal(await first, 'cancelled')
  assert.equal(session.consumeTurnUserEntry(), 'u1')

  // A later prompt still finds its own message.
  const third = session.prompt('three')
  await new Promise(r => setTimeout(r, 0))
  proc.entries.push(assistantEntry('a1', 'u1'), userEntry('u2'))
  settle(proc)
  assert.equal(await third, 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'u2')
  assert.deepEqual(proc.entrySince, [undefined, 'u1'])
})

test('PiAcpAgent: session/prompt returns the user entry id in _meta', async () => {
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
  ;(agent as any).sessions = { maybeGet: () => session, get: () => session } as any

  const pending = agent.prompt({ sessionId: 's1', prompt: [{ type: 'text', text: 'hello' }] } as any)
  await new Promise(r => setTimeout(r, 0))
  proc.entries = [userEntry('u1'), assistantEntry('a1', 'u1')]
  settle(proc)

  const res = await pending
  assert.equal(res.stopReason, 'end_turn')
  assert.deepEqual(res._meta, { piAcp: { entryId: 'u1' } })
})
