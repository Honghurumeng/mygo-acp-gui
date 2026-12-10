import test from 'node:test'
import assert from 'node:assert/strict'
import {
  failedTurnNotice,
  normalizePiAssistantBlocks,
  normalizePiAssistantText,
  normalizePiMessageText,
  normalizePiUserBlocks
} from '../../src/acp/translate/pi-messages.js'

test('normalizePiMessageText: supports string', () => {
  assert.equal(normalizePiMessageText('hello'), 'hello')
})

test('normalizePiMessageText: joins text blocks', () => {
  assert.equal(
    normalizePiMessageText([
      { type: 'text', text: 'a' },
      { type: 'text', text: 'b' },
      { type: 'not_text', x: 1 }
    ]),
    'ab'
  )
})

test('normalizePiAssistantText: joins only text blocks', () => {
  assert.equal(
    normalizePiAssistantText([
      { type: 'text', text: 'hi' },
      { type: 'thinking', thinking: 'reasoning' },
      { type: 'text', text: '!' }
    ]),
    'hi!'
  )
})

test('normalizePiAssistantBlocks: keeps text and thinking in order', () => {
  assert.deepEqual(
    normalizePiAssistantBlocks([
      { type: 'thinking', thinking: 'hmm' },
      { type: 'toolCall', id: 'c1', name: 'bash' },
      { type: 'text', text: 'done' },
      { type: 'thinking', thinking: '' }
    ]),
    [
      { kind: 'thought', text: 'hmm' },
      { kind: 'text', text: 'done' }
    ]
  )
})

test('normalizePiAssistantBlocks: accepts a string-free payload', () => {
  assert.deepEqual(normalizePiAssistantBlocks('plain'), [])
  assert.deepEqual(normalizePiAssistantBlocks(undefined), [])
})

test('normalizePiUserBlocks: keeps text and images in order', () => {
  assert.deepEqual(
    normalizePiUserBlocks([
      { type: 'text', text: 'look at this' },
      { type: 'image', data: 'aGVsbG8=', mimeType: 'image/png' },
      { type: 'image', data: '', mimeType: 'image/png' },
      { type: 'toolCall', id: 'c1' },
      { type: 'text', text: ' please' }
    ]),
    [
      { kind: 'text', text: 'look at this' },
      { kind: 'image', mimeType: 'image/png', data: 'aGVsbG8=' },
      { kind: 'text', text: ' please' }
    ]
  )
})

test('failedTurnNotice: partial or whitespace content cannot hide an error or abort', () => {
  for (const content of [
    [],
    [{ type: 'text', text: ' ' }],
    [{ type: 'thinking', thinking: 'partial' }],
    [{ type: 'text', text: 'unfinished reply' }]
  ]) {
    assert.deepEqual(failedTurnNotice({ stopReason: 'error', errorMessage: ' UND_ERR_SOCKET ', content }), {
      text: 'Turn failed: UND_ERR_SOCKET',
      level: 'error'
    })
    assert.deepEqual(failedTurnNotice({ stopReason: 'aborted', content }), { text: 'Turn aborted.', level: 'warning' })
    assert.equal(failedTurnNotice({ stopReason: 'stop', content }), null)
  }
})

test('normalizePiUserBlocks: defaults an image MIME type', () => {
  assert.deepEqual(normalizePiUserBlocks([{ type: 'image', data: 'aGVsbG8=' }]), [
    { kind: 'image', mimeType: 'image/png', data: 'aGVsbG8=' }
  ])
  assert.deepEqual(normalizePiUserBlocks('plain'), [{ kind: 'text', text: 'plain' }])
  assert.deepEqual(normalizePiUserBlocks(undefined), [])
})
