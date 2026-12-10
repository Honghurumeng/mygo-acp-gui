export type PiUserBlock = { kind: 'text'; text: string } | { kind: 'image'; mimeType: string; data: string }

/**
 * Split a persisted user message into text and image blocks in their original
 * order. pi stores prompt images as `{ type: 'image', data, mimeType }`, so
 * replaying only text silently loses screenshots from restored history.
 */
export function normalizePiUserBlocks(content: unknown): PiUserBlock[] {
  if (typeof content === 'string') return content ? [{ kind: 'text', text: content }] : []
  if (!Array.isArray(content)) return []
  const blocks: PiUserBlock[] = []
  for (const c of content as any[]) {
    if (c?.type === 'text' && typeof c.text === 'string' && c.text) {
      blocks.push({ kind: 'text', text: c.text })
      continue
    }
    if (c?.type === 'image' && typeof c.data === 'string' && c.data) {
      const mimeType = typeof c.mimeType === 'string' && c.mimeType ? c.mimeType : 'image/png'
      blocks.push({ kind: 'image', mimeType, data: c.data })
    }
  }
  return blocks
}

export function normalizePiMessageText(content: unknown): string {
  return normalizePiUserBlocks(content)
    .filter(b => b.kind === 'text')
    .map(b => b.text)
    .join('')
}

/**
 * Explain a failed/aborted assistant attempt, even if it produced partial
 * thinking or text. Replay keeps the partial content as well as this notice;
 * live streaming emits the final failure only after Pi has settled, so a
 * successful automatic retry does not look like a failed whole turn.
 */
export function failedTurnNotice(message: unknown): { text: string; level: 'error' | 'warning' } | null {
  const m = message as any
  const stopReason = String(m?.stopReason ?? '')
  if (stopReason !== 'error' && stopReason !== 'aborted') return null

  const errorMessage = typeof m?.errorMessage === 'string' ? m.errorMessage.trim() : ''
  if (stopReason === 'aborted') return { text: 'Turn aborted.', level: 'warning' }
  return { text: errorMessage ? `Turn failed: ${errorMessage}` : 'Turn failed.', level: 'error' }
}

export function normalizePiAssistantText(content: unknown): string {
  // Assistant content is typically an array of blocks; only replay text blocks for MVP.
  return normalizePiAssistantBlocks(content)
    .filter(b => b.kind === 'text')
    .map(b => b.text)
    .join('')
}

export type PiAssistantBlock = { kind: 'text' | 'thought'; text: string }

/**
 * Split a persisted assistant message into ordered text / thinking blocks, so a
 * replay can emit `agent_thought_chunk` for reasoning instead of dropping it.
 * pi stores reasoning as `{ type: 'thinking', thinking: '...' }`.
 */
export function normalizePiAssistantBlocks(content: unknown): PiAssistantBlock[] {
  if (!Array.isArray(content)) return []
  const blocks: PiAssistantBlock[] = []
  for (const c of content as any[]) {
    if (c?.type === 'text' && typeof c.text === 'string' && c.text) {
      blocks.push({ kind: 'text', text: c.text })
      continue
    }
    if (c?.type === 'thinking' && typeof c.thinking === 'string' && c.thinking) {
      blocks.push({ kind: 'thought', text: c.thinking })
    }
  }
  return blocks
}
