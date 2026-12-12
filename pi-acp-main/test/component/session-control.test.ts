import test from 'node:test'
import assert from 'node:assert/strict'

import { PiAcpAgent } from '../../src/acp/agent.js'
import { PiAcpSession, SessionManager } from '../../src/acp/session.js'
import { PiRpcCommandError, type PiRpcSessionSwitch } from '../../src/pi-rpc/process.js'
import { FakeAgentSideConnection, FakePiRpcProcess, asAgentConn } from '../helpers/fakes.js'

type SwitchKind = 'new' | 'fork' | 'clone'

function makeAgent(opts: { busy?: boolean; cancelled?: boolean; kind?: SwitchKind; commandError?: string } = {}) {
  const conn = new FakeAgentSideConnection()
  const agent = new PiAcpAgent(asAgentConn(conn))

  const rekeyCalls: Array<{ previous: string; next: string; same: boolean }> = []
  const upserts: Array<{ sessionId: string; cwd: string; sessionFile: string }> = []
  const adoptCalls: Array<{ sessionId: string; resetTitle?: boolean }> = []
  const seedCursorCalls: string[] = []
  const switches: Array<{ kind: SwitchKind; arg?: string }> = []
  let switching = false

  const session = {
    sessionId: 'old',
    cwd: '/tmp/project',
    isBusy: () => Boolean(opts.busy),
    isSwitching: () => switching,
    beginSessionSwitch: () => {
      if (switching || opts.busy) {
        const err: any = new Error('busy')
        err.code = -32600
        err.data = { reason: 'busy' }
        throw err
      }
      switching = true
    },
    endSessionSwitch: () => {
      switching = false
    },
    adoptSessionId: (sessionId: string, o: { resetTitle?: boolean } = {}) => {
      adoptCalls.push({ sessionId, ...o })
      session.sessionId = sessionId
    },
    async seedEntryCursor() {
      seedCursorCalls.push(session.sessionId)
    },
    proc: {
      async newSession(parentSession?: string): Promise<PiRpcSessionSwitch> {
        switches.push({ kind: 'new', arg: parentSession })
        if (opts.commandError) throw new PiRpcCommandError(opts.commandError)
        return { cancelled: Boolean(opts.cancelled) }
      },
      async fork(entryId: string): Promise<PiRpcSessionSwitch> {
        switches.push({ kind: 'fork', arg: entryId })
        if (opts.commandError) throw new PiRpcCommandError(opts.commandError)
        return { cancelled: Boolean(opts.cancelled), text: 'original prompt' }
      },
      async clone(): Promise<PiRpcSessionSwitch> {
        switches.push({ kind: 'clone' })
        if (opts.commandError) throw new PiRpcCommandError(opts.commandError)
        return { cancelled: Boolean(opts.cancelled) }
      },
      async getState() {
        return { sessionId: 'new', sessionFile: '/tmp/project/sessions/0001_new.jsonl' }
      },
      async getForkMessages() {
        if (opts.commandError) throw new PiRpcCommandError(opts.commandError)
        return [
          { entryId: 'entry-1', text: 'first prompt' },
          { entryId: 'entry-2', text: 'second prompt' }
        ]
      }
    }
  }

  const sessions = {
    maybeGet(sessionId: string) {
      return sessionId === session.sessionId ? session : undefined
    },
    rekey(previous: string, s: typeof session, next: string) {
      rekeyCalls.push({ previous, next, same: s === session })
    }
  }

  ;(agent as any).sessions = sessions
  ;(agent as any).store = {
    upsert: (entry: { sessionId: string; cwd: string; sessionFile: string }) => upserts.push(entry),
    get: () => null,
    delete: () => {}
  }

  return { agent, conn, session, switches, rekeyCalls, upserts, adoptCalls, seedCursorCalls }
}

function updates(conn: FakeAgentSideConnection) {
  return conn.updates as any[]
}

test('piAcp/session/new: re-keys the ACP session onto the new pi session id', async () => {
  const { agent, conn, session, rekeyCalls, upserts, adoptCalls } = makeAgent()

  const res = await agent.extMethod('piAcp/session/new', { sessionId: session.sessionId })

  assert.equal(res.kind, 'new')
  assert.equal(res.cancelled, false)
  assert.equal(res.sessionId, 'new')
  assert.equal(res.previousSessionId, 'old')
  assert.equal(res.sessionFile, '/tmp/project/sessions/0001_new.jsonl')

  assert.deepEqual(rekeyCalls, [{ previous: 'old', next: 'new', same: true }])
  assert.deepEqual(upserts, [
    { sessionId: 'new', cwd: '/tmp/project', sessionFile: '/tmp/project/sessions/0001_new.jsonl' }
  ])
  assert.deepEqual(adoptCalls, [{ sessionId: 'new', resetTitle: true }])

  // Announcement uses the id the client already knows, so it can re-key before
  // updates arrive under the new id.
  const rekeyUpdate = updates(conn).find(u => u.update?._meta?.piAcp?.rekey)
  assert.equal(rekeyUpdate.sessionId, 'old')
  assert.deepEqual(rekeyUpdate.update._meta.piAcp.rekey, {
    kind: 'new',
    sessionId: 'new',
    previousSessionId: 'old',
    sessionFile: '/tmp/project/sessions/0001_new.jsonl'
  })

  // The previous branch's plan/agents list is cleared on the new id.
  const cleared = updates(conn).find(u => u.sessionId === 'new' && u.update?.sessionUpdate === 'plan')
  assert.deepEqual(cleared.update.entries, [])
})

test('piAcp/session/new: forwards parentSession to pi', async () => {
  const { agent, session, switches } = makeAgent()
  await agent.extMethod('piAcp/session/new', {
    sessionId: session.sessionId,
    parentSession: '/tmp/parent.jsonl'
  })
  assert.deepEqual(switches, [{ kind: 'new', arg: '/tmp/parent.jsonl' }])
})

test('piAcp/session/fork: passes entryId and returns the forked message text', async () => {
  const { agent, session, switches, adoptCalls, seedCursorCalls } = makeAgent()

  const res = await agent.extMethod('piAcp/session/fork', {
    sessionId: session.sessionId,
    entryId: 'entry-1'
  })

  assert.deepEqual(switches, [{ kind: 'fork', arg: 'entry-1' }])
  assert.equal(res.sessionId, 'new')
  assert.equal(res.message, 'original prompt')
  // fork/clone keep pi's copied session name; only new_session resets the title.
  assert.deepEqual(adoptCalls, [{ sessionId: 'new' }])
  // The copy already holds a branch, so the per-turn entry cursor is re-seeded
  // before the next prompt asks where its own user message is.
  assert.deepEqual(seedCursorCalls, ['new'])
})

test('piAcp/session/fork-messages: lists the entry ids fork accepts', async () => {
  const { agent, session } = makeAgent()
  const res = await agent.extMethod('piAcp/session/fork-messages', { sessionId: session.sessionId })
  assert.deepEqual(res.messages, [
    { entryId: 'entry-1', text: 'first prompt' },
    { entryId: 'entry-2', text: 'second prompt' }
  ])
})

test('piAcp/session/clone: duplicates the branch in the same pi process', async () => {
  const { agent, session, switches } = makeAgent()

  const res = await agent.extMethod('piAcp/session/clone', { sessionId: session.sessionId })

  assert.deepEqual(switches, [{ kind: 'clone' }])
  assert.equal(res.cancelled, false)
  assert.equal(res.sessionId, 'new')
  assert.equal('message' in res, false)
})

test('session control: a cancelled switch keeps the current session id', async () => {
  const { agent, conn, session, rekeyCalls, upserts, adoptCalls } = makeAgent({ cancelled: true })

  const res = await agent.extMethod('piAcp/session/new', { sessionId: session.sessionId })

  assert.equal(res.cancelled, true)
  assert.equal(res.sessionId, 'old')
  assert.equal('previousSessionId' in res, false)
  assert.deepEqual(rekeyCalls, [])
  assert.deepEqual(upserts, [])
  assert.deepEqual(adoptCalls, [])
  assert.equal(updates(conn).length, 0)
})

test('session control: rejects a busy session without touching pi', async () => {
  const { agent, session, switches } = makeAgent({ busy: true })

  await assert.rejects(
    () => agent.extMethod('piAcp/session/new', { sessionId: session.sessionId }),
    (err: any) => err.code === -32600 && err.data?.reason === 'busy'
  )
  assert.deepEqual(switches, [])
})

test('session control: a prompt is refused while a switch is in progress', async () => {
  const { agent, session } = makeAgent()
  ;(session as any).isSwitching = () => true

  await assert.rejects(
    () => agent.prompt({ sessionId: session.sessionId, prompt: [{ type: 'text', text: 'hi' }] } as any),
    (err: any) => err.code === -32600 && err.data?.reason === 'switching'
  )
})

test('session control: a pi command rejection maps to -32600, not an internal error', async () => {
  const { agent, session, rekeyCalls } = makeAgent({
    commandError: 'This session has not been saved yet. Send a message before cloning or forking it.'
  })

  await assert.rejects(
    () => agent.extMethod('piAcp/session/clone', { sessionId: session.sessionId }),
    (err: any) => err.code === -32600 && /not been saved yet/.test(err.message)
  )
  assert.deepEqual(rekeyCalls, [])
})

test('session control: unknown session and unknown method use JSON-RPC codes', async () => {
  const { agent, session } = makeAgent()

  await assert.rejects(
    () => agent.extMethod('piAcp/session/new', { sessionId: 'missing' }),
    (err: any) => err.code === -32602
  )
  await assert.rejects(
    () => agent.extMethod('piAcp/unknown', {}),
    (err: any) => err.code === -32601
  )
  await assert.rejects(
    () => agent.extMethod('piAcp/session/fork', { sessionId: session.sessionId }),
    (err: any) => err.code === -32602
  )
})

test('SessionManager.rekey: registers the session under the new id and drops the old key', () => {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess() as any
  const session = new PiAcpSession({
    sessionId: 'old',
    cwd: '/tmp',
    mcpServers: [],
    proc,
    conn: asAgentConn(conn)
  })
  const manager = new SessionManager()
  ;(manager as any).sessions.set('old', session)

  manager.rekey('old', session, 'new')

  assert.equal(manager.maybeGet('old'), undefined)
  assert.equal(manager.maybeGet('new'), session)
})

test('PiAcpSession.adoptSessionId: a pi new_session re-arms fallback titles', () => {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess() as any
  const session = new PiAcpSession({
    sessionId: 'old',
    cwd: '/tmp',
    mcpServers: [],
    proc,
    conn: asAgentConn(conn),
    announceFallbackTitle: false
  })
  ;(session as any).titleAnnounced = true

  session.adoptSessionId('new', { resetTitle: true })

  assert.equal(session.sessionId, 'new')
  assert.equal((session as any).titleAnnounced, false)
  assert.equal((session as any).announceFallbackTitles, true)
})

test('PiAcpSession: updates enqueued before a rekey keep the old session id', async () => {
  let release!: () => void
  const gate = new Promise<void>(resolve => {
    release = resolve
  })
  // Hold the first delivery, so the second update is enqueued behind a rekey.
  let delivered = 0
  const seen: string[] = []
  const conn = {
    async sessionUpdate(msg: { sessionId: string }) {
      delivered += 1
      if (delivered === 1) await gate
      seen.push(msg.sessionId)
    }
  } as any
  const proc = new FakePiRpcProcess() as any
  const session = new PiAcpSession({
    sessionId: 'old',
    cwd: '/tmp',
    mcpServers: [],
    proc,
    conn,
    fileCommands: []
  })

  const emit = (text: string) =>
    (session as any).emit({
      sessionUpdate: 'agent_message_chunk',
      content: { type: 'text', text }
    })

  emit('before the switch')
  session.adoptSessionId('new')
  emit('after the switch')
  release()
  await (session as any).flushEmits()

  // The update was composed for `old`; a rekey must not rename it after the fact.
  assert.deepEqual(seen, ['old', 'new'])
})
