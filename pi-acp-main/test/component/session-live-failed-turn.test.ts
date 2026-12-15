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

function failureNotices(conn: FakeAgentSideConnection) {
  return conn.updates
    .map(entry => entry.update as any)
    .filter(update => update.sessionUpdate === 'agent_message_chunk' && update._meta?.piAcp?.notice)
}

test('PiAcpSession: live failed turn becomes a turn_error notice', async () => {
  const { conn, proc, session } = newSession()

  const p = session.prompt('hello')
  proc.emit({
    type: 'message_start',
    message: { role: 'assistant', content: [], stopReason: 'pending' }
  })
  proc.emit({
    type: 'message_end',
    message: {
      role: 'assistant',
      content: [],
      stopReason: 'error',
      errorMessage: '403: {"type":"permission_error","message":"Subscription ended."}'
    }
  })
  proc.emit({ type: 'agent_end', willRetry: false })
  proc.emit({ type: 'agent_settled' })
  const reason = await p

  assert.equal(reason, 'end_turn')
  const notices = failureNotices(conn)
  assert.equal(notices.length, 1)
  assert.equal(notices[0].content.text, 'Turn failed: 403: {"type":"permission_error","message":"Subscription ended."}')
  assert.deepEqual(notices[0]._meta, { piAcp: { notice: { kind: 'turn_error', level: 'error' } } })
})

test('PiAcpSession: a successful retry keeps the earlier failed attempt', async () => {
  const { conn, proc, session } = newSession()

  const p = session.prompt('hello')
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error', errorMessage: 'ECONNRESET' }
  })
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [{ type: 'text', text: 'answer' }], stopReason: 'stop' }
  })
  proc.emit({ type: 'agent_settled' })
  const reason = await p

  assert.equal(reason, 'end_turn')
  const notices = failureNotices(conn)
  assert.equal(notices.length, 1)
  assert.equal(notices[0].content.text, 'Turn failed: ECONNRESET')
})

test('PiAcpSession: every failed retry attempt emits its own notice in order', async () => {
  const { conn, proc, session } = newSession()

  const p = session.prompt('hello')
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error', errorMessage: 'UND_ERR_SOCKET' }
  })
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error', errorMessage: 'ECONNRESET' }
  })
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error', errorMessage: 'UND_ERR_SOCKET' }
  })
  proc.emit({ type: 'agent_settled' })
  await p

  assert.deepEqual(
    failureNotices(conn).map(n => n.content.text),
    ['Turn failed: UND_ERR_SOCKET', 'Turn failed: ECONNRESET', 'Turn failed: UND_ERR_SOCKET']
  )
})

test('PiAcpSession: aborted turn without content becomes a warning notice', async () => {
  const { conn, proc, session } = newSession()

  const p = session.prompt('hello')
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'aborted', errorMessage: 'Operation aborted' }
  })
  proc.emit({ type: 'agent_settled' })
  const reason = await p

  assert.equal(reason, 'end_turn')
  const notices = failureNotices(conn)
  assert.equal(notices.length, 1)
  assert.equal(notices[0].content.text, 'Turn aborted.')
  assert.deepEqual(notices[0]._meta, { piAcp: { notice: { kind: 'turn_error', level: 'warning' } } })
})

test('PiAcpSession: aborted turn keeps streamed content and explains the interruption', async () => {
  const { conn, proc, session } = newSession()

  const p = session.prompt('hello')
  proc.emit({ type: 'message_update', assistantMessageEvent: { type: 'text_delta', delta: 'partial' } })
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [{ type: 'text', text: 'partial' }], stopReason: 'aborted' }
  })
  proc.emit({ type: 'agent_settled' })
  await p

  assert.equal(failureNotices(conn)[0].content.text, 'Turn aborted.')
  assert.ok(conn.updates.some(u => (u.update as any).content?.text === 'partial'))
})

test('PiAcpSession: partial thinking does not hide a terminal provider failure', async () => {
  const { conn, proc, session } = newSession()
  const p = session.prompt('hello')
  proc.emit({ type: 'message_update', assistantMessageEvent: { type: 'thinking_delta', delta: 'partial thought' } })
  proc.emit({
    type: 'message_end',
    message: {
      role: 'assistant',
      content: [{ type: 'thinking', thinking: 'partial thought' }],
      stopReason: 'error',
      errorMessage: 'UND_ERR_SOCKET'
    }
  })
  proc.emit({ type: 'agent_settled' })
  await p
  assert.equal(failureNotices(conn)[0].content.text, 'Turn failed: UND_ERR_SOCKET')
  assert.ok(conn.updates.some(u => (u.update as any).content?.text === 'partial thought'))
})

test('PiAcpSession: a failure does not leak into the next turn', async () => {
  const { conn, proc, session } = newSession()

  const first = session.prompt('hello')
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error', errorMessage: 'ECONNRESET' }
  })
  proc.emit({ type: 'agent_settled' })
  await first
  assert.equal(failureNotices(conn).length, 1)

  const second = session.prompt('hello again')
  await new Promise(r => setTimeout(r, 0))
  proc.emit({
    type: 'message_end',
    message: { role: 'assistant', content: [{ type: 'text', text: 'ok' }], stopReason: 'stop' }
  })
  proc.emit({ type: 'agent_settled' })
  await second

  assert.equal(failureNotices(conn).length, 1)
})
