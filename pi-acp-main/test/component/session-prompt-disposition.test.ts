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

function settle(proc: FakePiRpcProcess) {
  proc.emit({ type: 'agent_start' })
  proc.emit({ type: 'turn_end' })
  proc.emit({ type: 'agent_end' })
  proc.emit({ type: 'agent_settled' })
}

/** Wait for `promise` but fail the test instead of hanging when it never settles. */
async function within<T>(promise: Promise<T>, ms: number, what: string): Promise<T> {
  let timer: NodeJS.Timeout | undefined
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(`${what} did not settle within ${ms}ms`)), ms)
  })
  try {
    return await Promise.race([promise, timeout])
  } finally {
    if (timer) clearTimeout(timer)
  }
}

function userEntry(id: string) {
  return { type: 'message', id, parentId: null, message: { role: 'user', content: [{ type: 'text', text: id }] } }
}

test('PiAcpSession: a handled prompt settles end_turn without waiting for agent_settled', async () => {
  const { proc, session } = newSession()
  // pi consumed `/ping` in an extension command: it starts no run, so no
  // `agent_settled` event will ever arrive.
  proc.promptDisposition = 'handled'

  const reason = await within(session.prompt('/ping'), 200, 'a handled prompt')

  assert.equal(reason, 'end_turn')
  assert.equal(session.isBusy(), false)
  // A handled prompt created no user message.
  assert.equal(session.consumeTurnUserEntry(), undefined)
})

test('PiAcpSession: a handled prompt starts the queued prompt and settles each turn once', async () => {
  const { proc, session } = newSession()
  proc.promptDispositions.push('handled', 'started')

  const first = session.prompt('/ping')
  const second = session.prompt('two')

  assert.equal(await within(first, 200, 'the handled turn'), 'end_turn')
  // The queued prompt took over: the handled turn must not have ended the session.
  assert.equal(proc.prompts.length, 2)
  assert.equal(proc.prompts[1]!.message, 'two')
  assert.equal(session.isBusy(), true)

  // Give a hypothetical second settlement of the handled turn a chance to run.
  await new Promise(resolve => setTimeout(resolve, 0))
  assert.equal(session.isBusy(), true)

  proc.emit({ type: 'turn_end', message: { usage: { input: 10, output: 5 } } })
  settle(proc)

  assert.equal(await second, 'end_turn')
  assert.equal(session.isBusy(), false)
  // Exactly two settlements happened: the handled turn reported no usage, the
  // run reported its own, and nothing was settled a second time.
  assert.equal(session.consumeTurnUsage(), undefined)
  assert.equal(session.consumeTurnUsage()?.totalTokens, 15)
  assert.equal(session.consumeTurnUsage(), undefined)
})

test('PiAcpSession: a handled turn does not claim the next queued turn\u2019s user entry', async () => {
  const { proc, session } = newSession()
  proc.promptDispositions.push('handled', 'started')
  // pi wrote no user message for the handled prompt. It appends one only when
  // it starts the queued prompt, which happens before the handled turn's
  // `prompt()` continuation looks entries up.
  proc.onPrompt = message => {
    if (message === 'two') proc.entries = [userEntry('uB')]
    if (message === 'three') proc.entries.push(userEntry('uC'))
  }

  const first = session.prompt('/ping')
  const second = session.prompt('two')

  assert.equal(await within(first, 200, 'the handled turn'), 'end_turn')
  assert.equal(proc.prompts.length, 2)
  settle(proc)
  assert.equal(await within(second, 200, 'the queued turn'), 'end_turn')

  // The handled turn created no user message: it reports none and leaves the
  // cursor where it was, so the prompt it started still owns its own entry.
  assert.equal(session.consumeTurnUserEntry(), undefined)
  assert.equal(session.consumeTurnUserEntry(), 'uB')

  // The cursor is not left behind: the following turn is exact.
  const third = session.prompt('three')
  settle(proc)
  assert.equal(await within(third, 200, 'the following turn'), 'end_turn')
  assert.equal(session.consumeTurnUserEntry(), 'uC')
})

test('PiAcpSession: a crash hands the running turn its usage, not the queued prompt', async () => {
  const { proc, session } = newSession()

  const first = session.prompt('one')
  const second = session.prompt('two')
  assert.equal(proc.prompts.length, 1)

  // The running turn reports its usage, then pi dies before `agent_settled`
  // settles it. Both prompts settle in the same tick.
  proc.emit({ type: 'agent_start' })
  proc.emit({ type: 'turn_end', message: { usage: { input: 100, output: 50 } } })
  proc.emitExit({ code: 1, signal: null })

  // The client consumes the two settled prompts in ACP response order: the
  // prompt that never started is answered first.
  assert.equal(await within(second, 200, 'the queued turn'), 'error')
  assert.equal(await within(first, 200, 'the running turn'), 'error')

  // Usage follows its own turn, and both entry slots stay aligned with it.
  assert.equal(session.consumeTurnUsage(), undefined)
  assert.equal(session.consumeTurnUsage()?.totalTokens, 150)
  assert.equal(session.consumeTurnUsage(), undefined)
  assert.equal(session.consumeTurnUserEntry(), undefined)
  assert.equal(session.consumeTurnUserEntry(), undefined)
})

test('PiAcpSession: a queued disposition keeps the turn waiting for agent_settled', async () => {
  const { proc, session } = newSession()
  // pi-acp serializes prompts, so this should not happen; if it does, the turn
  // must stay open rather than settle on a queued prompt.
  proc.promptDisposition = 'queued'

  let settled = false
  const pending = session.prompt('hello').then(reason => {
    settled = true
    return reason
  })

  await new Promise(resolve => setTimeout(resolve, 10))
  assert.equal(settled, false)
  assert.equal(session.isBusy(), true)

  proc.promptDisposition = 'started'
  settle(proc)
  assert.equal(await pending, 'end_turn')
})

test('PiAcpSession: a failed prompt drains the queue instead of hanging it', async () => {
  const { proc, session } = newSession()
  proc.promptError = new Error('pi prompt failed: provider exploded')

  const first = session.prompt('one')
  const second = session.prompt('two')
  const third = session.prompt('three')
  assert.equal(proc.prompts.length, 1)

  assert.equal(await within(first, 200, 'the failed turn'), 'error')
  assert.equal(await within(second, 200, 'the first queued turn'), 'error')
  assert.equal(await within(third, 200, 'the second queued turn'), 'error')
  assert.equal(session.isBusy(), false)

  // Nothing was started behind the failed prompt: pi may be unhealthy.
  await new Promise(resolve => setTimeout(resolve, 0))
  assert.equal(proc.prompts.length, 1)

  // The session still accepts prompts afterwards.
  const next = session.prompt('again')
  assert.equal(proc.prompts.length, 2)
  settle(proc)
  assert.equal(await next, 'end_turn')
})

test('PiAcpSession: an auth failure rejects the queued prompts too', async () => {
  const { proc, session } = newSession()
  proc.promptError = new Error('pi prompt failed: no API key configured for provider')

  const first = session.prompt('one')
  const second = session.prompt('two')

  await assert.rejects(within(first, 200, 'the unauthenticated turn'), /API key/)
  await assert.rejects(within(second, 200, 'the queued turn'), /API key/)
  assert.equal(session.isBusy(), false)
  assert.equal(proc.prompts.length, 1)
})

test('PiAcpSession: a late prompt rejection does not settle the next turn', async () => {
  const { proc, session } = newSession()
  // The RPC response for `one` arrives after its run already settled.
  let release!: () => void
  proc.promptGate = new Promise<void>(resolve => {
    release = resolve
  })
  proc.promptError = new Error('pi prompt failed: boom')

  const first = session.prompt('one')
  const second = session.prompt('two')

  // pi reports the run as settled before answering the prompt command.
  settle(proc)
  assert.equal(await within(first, 200, 'the settled turn'), 'end_turn')
  // The queued prompt is now the running turn.
  assert.equal(proc.prompts.length, 2)
  assert.equal(session.isBusy(), true)

  // The late rejection belongs to the previous turn and must not touch this one.
  release()
  await new Promise(resolve => setTimeout(resolve, 10))
  assert.equal(session.isBusy(), true)

  settle(proc)
  assert.equal(await second, 'end_turn')
  assert.equal(session.isBusy(), false)
})
