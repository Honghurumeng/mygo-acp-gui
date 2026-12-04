export function toolResultToText(result: unknown): string {
  if (!result) return ''

  const details = (result as any)?.details

  // pi's edit tool returns a terse success message in content and the full unified diff in details.diff.
  const diff = details?.diff
  if (typeof diff === 'string' && diff.trim()) {
    return diff
  }

  // pi tool results generally look like: { content: [{type:"text", text:"..."}], details: {...} }
  const content = (result as any).content
  if (Array.isArray(content)) {
    const texts = content
      .map((c: any) => (c?.type === 'text' && typeof c.text === 'string' ? c.text : ''))
      .filter(Boolean)
    if (texts.length) return texts.join('')
  }

  // The bash tool frequently returns stdout/stderr in `details` rather than content blocks.
  const stdout =
    (typeof details?.stdout === 'string' ? details.stdout : undefined) ??
    (typeof (result as any)?.stdout === 'string' ? (result as any).stdout : undefined) ??
    (typeof details?.output === 'string' ? details.output : undefined) ??
    (typeof (result as any)?.output === 'string' ? (result as any).output : undefined)

  const stderr =
    (typeof details?.stderr === 'string' ? details.stderr : undefined) ??
    (typeof (result as any)?.stderr === 'string' ? (result as any).stderr : undefined)

  const exitCode =
    (typeof details?.exitCode === 'number' ? details.exitCode : undefined) ??
    (typeof (result as any)?.exitCode === 'number' ? (result as any).exitCode : undefined) ??
    (typeof details?.code === 'number' ? details.code : undefined) ??
    (typeof (result as any)?.code === 'number' ? (result as any).code : undefined)

  if ((typeof stdout === 'string' && stdout.trim()) || (typeof stderr === 'string' && stderr.trim())) {
    const parts: string[] = []
    if (typeof stdout === 'string' && stdout.trim()) parts.push(stdout)
    if (typeof stderr === 'string' && stderr.trim()) parts.push(`stderr:\n${stderr}`)
    if (typeof exitCode === 'number') parts.push(`exit code: ${exitCode}`)
    return parts.join('\n\n').trimEnd()
  }

  try {
    return JSON.stringify(result, null, 2)
  } catch {
    return String(result)
  }
}

function stringField(args: unknown, ...keys: string[]): string | undefined {
  const record = args as Record<string, unknown> | null | undefined
  for (const key of keys) {
    const value = record?.[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return undefined
}

function quoteTitleArg(value: string): string {
  return /\s/.test(value) ? JSON.stringify(value) : value
}

/**
 * Title for a tool call shown by ACP clients.
 *
 * Clients render `title` in the collapsed tool card and keep `rawInput` hidden,
 * so the concrete target (path, pattern, directory) must be part of the title.
 * pi only gives the tool name, which is why `read`/`edit`/`grep` cards otherwise
 * say nothing about what the agent is touching. Bash is handled separately: its
 * title is the command itself (see `emitBashToolCall`).
 *
 * Returns undefined while the streamed args don't contain enough information,
 * so callers keep the plain tool name and can upgrade the title later.
 */
export function toToolCallTitle(toolName: string, args: unknown): string | undefined {
  switch (toolName) {
    case 'read':
    case 'write':
    case 'edit': {
      const path = stringField(args, 'path', 'file_path')
      return path ? `${toolName} ${path}` : undefined
    }
    case 'grep': {
      const pattern = stringField(args, 'pattern')
      if (!pattern) return undefined
      const path = stringField(args, 'path')
      const rendered = quoteTitleArg(pattern)
      return path ? `grep ${rendered} in ${path}` : `grep ${rendered}`
    }
    case 'find': {
      const pattern = stringField(args, 'pattern', 'glob')
      if (!pattern) return undefined
      const path = stringField(args, 'path')
      const rendered = quoteTitleArg(pattern)
      return path ? `find ${rendered} in ${path}` : `find ${rendered}`
    }
    case 'ls': {
      const path = stringField(args, 'path')
      return `ls ${path ?? '.'}`
    }
    default:
      return undefined
  }
}
