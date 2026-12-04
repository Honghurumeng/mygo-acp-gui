const MAX_TITLE_RUNES = 80
export const IMAGE_TITLE = '[Image]'

/** Collapse every whitespace run (including newlines) into one space. */
export function singleLineTitle(text: string): string {
  return text.replace(/\s+/g, ' ').trim()
}

/**
 * pi stores prompt images as temp files and prefixes the persisted user
 * message with their absolute paths. A title built from that message would be
 * just `/var/folders/.../pi-clipboard-....png`, which is what the sidebar used
 * to show. Require at least two slashes so slash commands such as `/name` and
 * URLs are not mistaken for files.
 */
function looksLikeAttachmentPath(token: string): boolean {
  if (!token) return false
  if (token.includes('://')) return false
  if (!token.startsWith('/') && !token.startsWith('~/')) return false
  return (token.match(/\//g) ?? []).length >= 2
}

/** Remove leading attachment paths from a persisted user message. */
export function stripLeadingAttachmentPaths(text: string): { text: string; hadPaths: boolean } {
  let rest = text.trim()
  let hadPaths = false

  for (;;) {
    const match = /^(\S+)(?:\s+|$)/.exec(rest)
    if (!match) break
    if (!looksLikeAttachmentPath(match[1])) break
    hadPaths = true
    rest = rest.slice(match[0].length)
  }

  return { text: rest.trim(), hadPaths }
}

/**
 * Build a session title from the first user prompt. Image-only prompts become
 * `[Image]`; prompts that start with attachment paths keep only the text after
 * them. Returns null when there is nothing to show.
 */
export function fallbackTitleFromText(raw: string, hasImages = false): string | null {
  const { text, hadPaths } = stripLeadingAttachmentPaths(singleLineTitle(raw))
  if (text) {
    const runes = Array.from(text)
    return runes.length > MAX_TITLE_RUNES ? runes.slice(0, MAX_TITLE_RUNES).join('') : text
  }
  if (hasImages || hadPaths) return IMAGE_TITLE
  return null
}

/** Same as fallbackTitleFromText, for a persisted pi message `content`. */
export function fallbackTitleFromContent(content: unknown): string | null {
  if (typeof content === 'string') return fallbackTitleFromText(content)
  if (!Array.isArray(content)) return null

  let text = ''
  let hasImages = false
  for (const block of content) {
    if (!block || typeof block !== 'object') continue
    const item = block as { type?: unknown; text?: unknown }
    if (item.type === 'text' && typeof item.text === 'string') {
      text += (text ? ' ' : '') + item.text
    } else if (item.type === 'image' || item.type === 'image_url') {
      hasImages = true
    }
  }
  return fallbackTitleFromText(text, hasImages)
}
