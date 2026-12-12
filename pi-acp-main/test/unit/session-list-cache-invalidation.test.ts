import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { PiAcpAgent } from '../../src/acp/agent.js'
import { FakeAgentSideConnection, asAgentConn } from '../helpers/fakes.js'

class FakeSessions {
  readonly closed: string[] = []

  constructor(private readonly session: any) {}

  async create() {
    return this.session
  }

  maybeGet(sessionId: string) {
    if (sessionId !== this.session.sessionId) return undefined
    return this.session
  }

  get(sessionId: string) {
    if (sessionId !== this.session.sessionId) throw new Error(`Unknown sessionId: ${sessionId}`)
    return this.session
  }

  sessionIds() {
    return [this.session.sessionId]
  }

  close(sessionId: string) {
    this.closed.push(sessionId)
  }

  closeAllExcept() {}
}

function fakeSession() {
  return {
    sessionId: 's1',
    cwd: process.cwd(),
    proc: {
      async getAvailableModels() {
        return { models: [{ provider: 'test', id: 'model', name: 'Model' }] }
      },
      async getState() {
        return { thinkingLevel: 'low', model: { provider: 'test', id: 'model' } }
      },
      async getAvailableThinkingLevels() {
        return { levels: ['low'] }
      }
    },
    setStartupInfo() {},
    sendStartupInfoIfPending() {}
  }
}

/** A warm session/list cache, as if a client had just listed sessions. */
function warmCache(agent: PiAcpAgent) {
  const cache = { items: [], expires: Date.now() + 10_000 }
  ;(agent as any).sessionListCache = cache
  return cache
}

test('PiAcpAgent: newSession drops the session/list cache', async () => {
  const realSetTimeout = globalThis.setTimeout
  ;(globalThis as any).setTimeout = () => 0 as any

  try {
    const agent = new PiAcpAgent(asAgentConn(new FakeAgentSideConnection()), {} as any)
    ;(agent as any).sessions = new FakeSessions(fakeSession()) as any
    const cache = warmCache(agent)

    await agent.newSession({ cwd: process.cwd(), mcpServers: [] } as any)

    // A new session file changes what session/list reports.
    assert.notEqual((agent as any).sessionListCache, cache)
    assert.equal((agent as any).sessionListCache, null)
  } finally {
    globalThis.setTimeout = realSetTimeout
  }
})

test('PiAcpAgent: closeSession drops the session/list cache', async () => {
  const agent = new PiAcpAgent(asAgentConn(new FakeAgentSideConnection()), {} as any)
  const sessions = new FakeSessions(fakeSession())
  ;(agent as any).sessions = sessions as any
  const cache = warmCache(agent)

  await agent.closeSession({ sessionId: 's1' } as any)

  assert.deepEqual(sessions.closed, ['s1'])
  assert.notEqual((agent as any).sessionListCache, cache)
  assert.equal((agent as any).sessionListCache, null)
})

test('PiAcpAgent: deleteSession drops the session/list cache', async () => {
  // `deleteSession` also looks the session up in pi's session directory; point
  // it at an empty temp dir so the test neither scans the real one nor depends
  // on it.
  const root = mkdtempSync(join(tmpdir(), 'pi-acp-delete-cache-'))
  const oldEnv = process.env.PI_CODING_AGENT_DIR
  process.env.PI_CODING_AGENT_DIR = root

  try {
    const agent = new PiAcpAgent(asAgentConn(new FakeAgentSideConnection()), {} as any)
    ;(agent as any).sessions = new FakeSessions({ ...fakeSession(), sessionId: 'stored-session' }) as any
    const deleted: string[] = []
    ;(agent as any).store = {
      get(sessionId: string) {
        if (sessionId !== 'stored-session') return null
        return { sessionId, cwd: '/tmp/project', updatedAt: new Date().toISOString() }
      },
      delete(sessionId: string) {
        deleted.push(sessionId)
      },
      upsert() {}
    }
    const cache = warmCache(agent)

    await agent.deleteSession({ sessionId: 'stored-session' } as any)

    assert.deepEqual(deleted, ['stored-session'])
    assert.notEqual((agent as any).sessionListCache, cache)
    assert.equal((agent as any).sessionListCache, null)
  } finally {
    if (oldEnv === undefined) delete process.env.PI_CODING_AGENT_DIR
    else process.env.PI_CODING_AGENT_DIR = oldEnv
    rmSync(root, { recursive: true, force: true })
  }
})
