import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpSession } from '../../src/acp/session.js'
import { FakeAgentSideConnection, FakePiRpcProcess, asAgentConn } from '../helpers/fakes.js'

function makeSession(state: unknown, announceFallbackTitle = true) {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess() as any
  proc.getState = async () => state
  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: '/tmp',
    mcpServers: [],
    proc,
    conn: asAgentConn(conn),
    announceFallbackTitle
  })
  return { conn, proc, session }
}

async function flush(session: PiAcpSession) {
  await (session as any).flushEmits()
}

test('PiAcpSession: announces a fallback title from the first prompt', async () => {
  const { conn, session } = makeSession({})
  await session.announceFallbackTitle('修复会话名称', 0)
  await flush(session)

  const info = conn.updates.find(u => (u as any).update?.sessionUpdate === 'session_info_update')
  assert.equal((info as any)?.update?.title, '修复会话名称')

  // Only the first prompt should announce; later prompts must not rename.
  await session.announceFallbackTitle('another prompt', 0)
  await flush(session)
  const infos = conn.updates.filter(u => (u as any).update?.sessionUpdate === 'session_info_update')
  assert.equal(infos.length, 1)
})

test('PiAcpSession: prompt wires the fallback title before running', async () => {
  const { conn, proc, session } = makeSession({})
  void session.prompt('hello from prompt', [])
  await new Promise(resolve => setTimeout(resolve, 10))
  await flush(session)

  const info = conn.updates.find(u => (u as any).update?.title === 'hello from prompt')
  assert.equal((info as any)?.update?.title, 'hello from prompt')
  assert.equal(proc.prompts[0]?.message, 'hello from prompt')
})

test('PiAcpSession: the fallback title comes from the typed command, not from its expansion', async () => {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess() as any
  proc.getState = async () => ({})
  const template = `Summarize the attached notes in full detail:\n${'body '.repeat(60)}$1`
  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: '/tmp',
    mcpServers: [],
    proc,
    conn: asAgentConn(conn),
    fileCommands: [{ name: 'cmd', description: '(user)', content: template, source: '(user)' }],
    announceFallbackTitle: true
  })

  void session.prompt('/cmd args', [])
  await new Promise(resolve => setTimeout(resolve, 10))
  await flush(session)

  // pi gets the expanded template, but the title is what the user typed.
  assert.equal(proc.prompts[0]?.message, template.replace('$1', 'args'))
  const info = conn.updates.find(
    u => (u as any).update?.sessionUpdate === 'session_info_update' && (u as any).update?.title
  )
  assert.equal((info as any)?.update?.title, '/cmd args')
})

test('PiAcpSession: does not overwrite an explicit pi session name', async () => {
  const { conn, session } = makeSession({ sessionName: 'My Session' })
  await session.announceFallbackTitle('修复会话名称', 0)
  await flush(session)

  const info = conn.updates.find(u => (u as any).update?.sessionUpdate === 'session_info_update')
  assert.equal(info, undefined)
})

test('PiAcpSession: restored sessions keep their existing title', async () => {
  const { conn, session } = makeSession({ sessionName: null }, false)
  await session.announceFallbackTitle('继续', 0)
  await flush(session)

  assert.equal(conn.updates.filter(u => (u as any).update?.sessionUpdate === 'session_info_update').length, 0)
})

test('PiAcpSession: image-only prompt announces [Image]', async () => {
  const { conn, session } = makeSession({ sessionName: null })
  await session.announceFallbackTitle('', 1)
  await flush(session)

  const info = conn.updates.find(u => (u as any).update?.sessionUpdate === 'session_info_update')
  assert.equal((info as any)?.update?.title, '[Image]')
})

test('PiAcpSession: state lookup failure leaves the title unannounced for a retry', async () => {
  const { conn, session } = makeSession({})
  ;(session as any).proc.getState = async () => {
    throw new Error('rpc unavailable')
  }

  await session.announceFallbackTitle('first', 0)
  await flush(session)
  assert.equal(conn.updates.filter(u => (u as any).update?.sessionUpdate === 'session_info_update').length, 0)
  ;(session as any).proc.getState = async () => ({})
  await session.announceFallbackTitle('second', 0)
  await flush(session)
  const info = conn.updates.find(u => (u as any).update?.sessionUpdate === 'session_info_update')
  assert.equal((info as any)?.update?.title, 'second')
})
