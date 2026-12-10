export type ReplayMessage = {
  message: unknown
  key: string
  /** Entry time is a fallback when the nested message has no timestamp. */
  timestamp?: number
}

type HistorySource = {
  getEntries?: () => Promise<{ entries: unknown[]; leafId: string | null }>
  getMessages: () => Promise<unknown>
}

/**
 * Raw entries on the active branch, from root to leaf. Context edits and
 * compaction affect future model input, not the persisted conversation shown
 * to the user. Walking parent links also excludes abandoned branches.
 * Plan hydration keeps its legacy file-order fallback when no leaf is known;
 * transcript replay below requires a known leaf before using raw entries.
 */
export function activeBranchEntries(entries: unknown[], leafId: string | null): Record<string, unknown>[] {
  const records = entries.filter((e): e is Record<string, unknown> => e != null && typeof e === 'object')
  const byId = new Map<string, Record<string, unknown>>()
  for (const entry of records) {
    if (typeof entry.id === 'string' && entry.id !== '') byId.set(entry.id, entry)
  }

  const branch: Record<string, unknown>[] = []
  const seen = new Set<string>()
  let current = leafId ? byId.get(leafId) : undefined
  while (current) {
    const id = typeof current.id === 'string' ? current.id : ''
    if (id === '' || seen.has(id)) break
    seen.add(id)
    branch.push(current)
    const parentId = typeof current.parentId === 'string' ? current.parentId : ''
    current = parentId === '' ? undefined : byId.get(parentId)
  }
  return branch.length > 0 ? branch.reverse() : records
}

/**
 * Prefer the raw transcript over get_messages, which is Pi's model-context
 * projection and can omit failed attempts (context_edit) or old prompts
 * (compaction). This is display-only: it never repairs or writes model context.
 * Older Pi builds without get_entries retain the previous get_messages path.
 */
export async function loadReplayHistory(proc: HistorySource): Promise<ReplayMessage[]> {
  if (typeof proc.getEntries === 'function') {
    try {
      const data = await proc.getEntries()
      const entries = Array.isArray(data?.entries) ? data.entries : null
      const leafId = data?.leafId
      if (entries?.length === 0 && leafId === null) return []
      // An unknown leaf must not replay every branch as a single conversation.
      if (
        entries &&
        typeof leafId === 'string' &&
        leafId !== '' &&
        entries.some(e => e != null && typeof e === 'object' && (e as any).id === leafId)
      ) {
        return activeBranchEntries(entries, leafId)
          .filter(entry => entry.type === 'message' && entry.message != null)
          .map(entry => {
            const timestamp = typeof entry.timestamp === 'string' ? Date.parse(entry.timestamp) : NaN
            return {
              message: entry.message,
              key: `entry-${entry.id}`,
              ...(Number.isFinite(timestamp) ? { timestamp } : {})
            }
          })
      }
    } catch {
      // Optional RPC on older Pi versions, or unavailable history metadata.
    }
  }
  const data = (await proc.getMessages()) as { messages?: unknown } | null
  const messages = Array.isArray(data?.messages) ? data.messages : []
  return messages.map((message, index) => ({ message, key: `replay-${index}` }))
}
