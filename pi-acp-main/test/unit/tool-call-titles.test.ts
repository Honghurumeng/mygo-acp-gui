import test from 'node:test'
import assert from 'node:assert/strict'
import { PiAcpSession } from '../../src/acp/session.js'
import { toToolCallTitle } from '../../src/acp/translate/pi-tools.js'
import { FakeAgentSideConnection, FakePiRpcProcess, asAgentConn } from '../helpers/fakes.js'

test('toToolCallTitle: names the file for read/write/edit', () => {
  assert.equal(toToolCallTitle('read', { path: 'AGENTS.md' }), 'read AGENTS.md')
  assert.equal(toToolCallTitle('write', { path: 'notes/todo.md', content: 'x' }), 'write notes/todo.md')
  assert.equal(toToolCallTitle('edit', { path: 'internal/ui/app.go', edits: [] }), 'edit internal/ui/app.go')
  assert.equal(toToolCallTitle('read', { file_path: 'legacy.txt' }), 'read legacy.txt')
})

test('toToolCallTitle: quotes patterns that contain whitespace', () => {
  assert.equal(toToolCallTitle('grep', { pattern: 'tool_call' }), 'grep tool_call')
  assert.equal(toToolCallTitle('grep', { pattern: 'foo bar', path: 'src' }), 'grep "foo bar" in src')
  assert.equal(toToolCallTitle('find', { pattern: '*.go' }), 'find *.go')
  assert.equal(toToolCallTitle('find', { pattern: '*.go', path: 'internal' }), 'find *.go in internal')
  assert.equal(toToolCallTitle('ls', {}), 'ls .')
  assert.equal(toToolCallTitle('ls', { path: 'docs' }), 'ls docs')
})

test('toToolCallTitle: leaves unknown tools and incomplete args alone', () => {
  assert.equal(toToolCallTitle('mcp__server__tool', { path: 'x' }), undefined)
  assert.equal(toToolCallTitle('read', undefined), undefined)
  assert.equal(toToolCallTitle('read', { partialArgs: '{"pa' }), undefined)
  assert.equal(toToolCallTitle('grep', {}), undefined)
})

function makeSession() {
  const conn = new FakeAgentSideConnection()
  const proc = new FakePiRpcProcess()
  const session = new PiAcpSession({
    sessionId: 's1',
    cwd: '/tmp',
    mcpServers: [],
    proc: proc as any,
    conn: asAgentConn(conn)
  })
  return { conn, proc, session }
}

function toolTitles(conn: FakeAgentSideConnection): Array<string | undefined> {
  return conn.updates
    .map(u => (u as any).update)
    .filter(u => u?.sessionUpdate === 'tool_call' || u?.sessionUpdate === 'tool_call_update')
    .map(u => u.title)
}

test('session: tool_execution_start adds the target the streamed args lacked', async () => {
  const { conn, proc, session } = makeSession()
  proc.emit({
    type: 'message_update',
    assistantMessageEvent: {
      type: 'toolcall_start',
      partial: { content: [{ id: 'c1', name: 'read', partialArgs: '{"pa' }] },
      contentIndex: 0
    }
  } as any)
  proc.emit({ type: 'tool_execution_start', toolCallId: 'c1', toolName: 'read', args: { path: 'AGENTS.md' } } as any)
  await (session as any).flushEmits()

  assert.deepEqual(toolTitles(conn), ['read', 'read AGENTS.md'])
})

test('session: a tool call seen only at execution start is titled with its target', async () => {
  const { conn, proc, session } = makeSession()
  proc.emit({
    type: 'tool_execution_start',
    toolCallId: 'c2',
    toolName: 'grep',
    args: { pattern: 'tool_call', path: 'internal' }
  } as any)
  await (session as any).flushEmits()

  assert.deepEqual(toolTitles(conn), ['grep tool_call in internal'])
})
