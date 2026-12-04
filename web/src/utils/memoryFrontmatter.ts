// Reads a memory file's leading YAML frontmatter the way the server's
// memoryFrontmatter and memoryScalar do (api/internal/service/memory_rules.go),
// so the page shows the same name and description the generated index uses.

export type Frontmatter =
  | { status: 'none' }
  | { status: 'malformed' }
  | { status: 'ok'; fields: { key: string; value: string }[]; name: string; description: string }

const FIELD = /^([A-Za-z0-9_.-]+):\s*(.*)$/

function memoryScalar(raw: string): string {
  let v = raw.trim()
  if (['>', '|', '>-', '|-', '>+', '|+'].includes(v)) return ''
  if (v.length >= 2 && (v[0] === '"' || v[0] === "'") && v[v.length - 1] === v[0]) {
    v = v.slice(1, -1)
  }
  return v.trim()
}

/** What a new file starts with: the frontmatter block the index reads, with the fields empty. */
export const NEW_MEMORY_TEMPLATE = '---\nname: \ndescription: \n---\n\n'

export function splitMemory(content: string): { frontmatter: Frontmatter; body: string } {
  const text = content.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n')
  const lines = text.split('\n')
  if (lines[0].trim() !== '---') return { frontmatter: { status: 'none' }, body: content }

  const fields: { key: string; value: string }[] = []
  // The scalar rules read only what follows the colon on the key's own line,
  // so a block scalar's continuation lines never reach name or description.
  const inline = new Map<string, string>()
  let closedAt = -1
  for (let i = 1; i < lines.length; i++) {
    const line = lines[i]
    if (line.trim() === '---') {
      closedAt = i
      break
    }
    const m = FIELD.exec(line)
    if (m) {
      fields.push({ key: m[1], value: m[2] })
      inline.set(m[1], m[2])
    } else if (fields.length > 0 && /^[ \t]/.test(line)) {
      fields[fields.length - 1].value += '\n' + line
    }
  }
  if (closedAt < 0) return { frontmatter: { status: 'malformed' }, body: content }

  const body = lines
    .slice(closedAt + 1)
    .join('\n')
    .replace(/^[ \t]*\n/, '')
  return {
    frontmatter: {
      status: 'ok',
      fields,
      name: memoryScalar(inline.get('name') ?? ''),
      description: memoryScalar(inline.get('description') ?? ''),
    },
    body,
  }
}
