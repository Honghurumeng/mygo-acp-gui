import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { listPiSessions } from '../../src/acp/pi-sessions.js'

test('listPiSessions: finds the first user message inside the first 2000 lines of a long file', async () => {
  const root = mkdtempSync(join(tmpdir(), 'pi-acp-title-scan-'))
  const sessionsDir = join(root, 'sessions', '--tmp--long-project--')
  mkdirSync(sessionsDir, { recursive: true })

  const lines = [
    JSON.stringify({
      type: 'session',
      version: 3,
      id: 'sess-long',
      timestamp: '2026-01-01T00:00:00.000Z',
      cwd: '/tmp/long-project'
    })
  ]
  // 1900 filler entries, so the user message is inside the scanned window.
  for (let i = 0; i < 1900; i += 1) {
    lines.push(JSON.stringify({ type: 'custom', id: `f${i}`, customType: 'filler', data: { i } }))
  }
  lines.push(
    JSON.stringify({
      type: 'message',
      id: 'u1',
      parentId: null,
      timestamp: '2026-01-01T00:00:01.000Z',
      message: { role: 'user', content: 'the actual first prompt' }
    })
  )
  // Push the file past the 2000-line cap the head scan scans.
  for (let i = 0; i < 200; i += 1) {
    lines.push(JSON.stringify({ type: 'custom', id: `t${i}`, customType: 'filler', data: { i } }))
  }
  const sessionFile = join(sessionsDir, 's_long.jsonl')
  writeFileSync(sessionFile, lines.join('\n') + '\n', { encoding: 'utf8' })

  const oldEnv = process.env.PI_CODING_AGENT_DIR
  process.env.PI_CODING_AGENT_DIR = root

  try {
    const item = listPiSessions().find(s => s.sessionId === 'sess-long')
    assert.ok(item)
    // The scan must not stop at the first line just because the file is long.
    assert.equal(item?.title, 'the actual first prompt')
  } finally {
    if (oldEnv === undefined) delete process.env.PI_CODING_AGENT_DIR
    else process.env.PI_CODING_AGENT_DIR = oldEnv
    rmSync(root, { recursive: true, force: true })
  }
})

test('listPiSessions: gives up when no user message is in the first 2000 lines', async () => {
  const root = mkdtempSync(join(tmpdir(), 'pi-acp-title-scan-late-'))
  const sessionsDir = join(root, 'sessions', '--tmp--late-project--')
  mkdirSync(sessionsDir, { recursive: true })

  const lines = [
    JSON.stringify({
      type: 'session',
      version: 3,
      id: 'sess-late',
      timestamp: '2026-01-01T00:00:00.000Z',
      cwd: '/tmp/late-project'
    })
  ]
  for (let i = 0; i < 2050; i += 1) {
    lines.push(JSON.stringify({ type: 'custom', id: `f${i}`, customType: 'filler', data: { i } }))
  }
  lines.push(
    JSON.stringify({
      type: 'message',
      id: 'u1',
      parentId: null,
      timestamp: '2026-01-01T00:00:01.000Z',
      message: { role: 'user', content: 'too late to be the title' }
    })
  )
  writeFileSync(join(sessionsDir, 's_late.jsonl'), lines.join('\n') + '\n', { encoding: 'utf8' })

  const oldEnv = process.env.PI_CODING_AGENT_DIR
  process.env.PI_CODING_AGENT_DIR = root

  try {
    const item = listPiSessions().find(s => s.sessionId === 'sess-late')
    assert.ok(item)
    assert.equal(item?.title, null)
  } finally {
    if (oldEnv === undefined) delete process.env.PI_CODING_AGENT_DIR
    else process.env.PI_CODING_AGENT_DIR = oldEnv
    rmSync(root, { recursive: true, force: true })
  }
})
