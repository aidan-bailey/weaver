import type { MemoryDeletedFile, MemoryFile } from './memoryTypes'

export type MemoryTreeRow =
  | { kind: 'dir'; path: string; name: string; depth: number }
  | {
      kind: 'file'
      path: string
      name: string
      depth: number
      deleted: boolean
      file?: MemoryFile
      deletedFile?: MemoryDeletedFile
    }

interface Entry {
  path: string
  file?: MemoryFile
  deletedFile?: MemoryDeletedFile
}

interface Node {
  name: string
  path: string
  dirs: Map<string, Node>
  files: Map<string, Entry>
}

function newNode(name: string, path: string): Node {
  return { name, path, dirs: new Map(), files: new Map() }
}

/**
 * Flatten memory paths into depth-first rows sorted by name per level, directories and files
 * interleaved as `ls` does. A directory row precedes its first child; deleted files sit among
 * the live ones. A path that is both live and deleted shows once, as live.
 */
export function buildMemoryTree(files: MemoryFile[], deleted: MemoryDeletedFile[] = []): MemoryTreeRow[] {
  const root = newNode('', '')
  const place = (path: string, entry: Entry) => {
    const segments = path.split('/')
    let node = root
    for (let i = 0; i < segments.length - 1; i++) {
      const dirPath = segments.slice(0, i + 1).join('/')
      let child = node.dirs.get(segments[i])
      if (!child) {
        child = newNode(segments[i], dirPath)
        node.dirs.set(segments[i], child)
      }
      node = child
    }
    node.files.set(segments[segments.length - 1], entry)
  }

  for (const f of files) place(f.path, { path: f.path, file: f })
  const livePaths = new Set(files.map((f) => f.path))
  for (const d of deleted) {
    if (!livePaths.has(d.path)) place(d.path, { path: d.path, deletedFile: d })
  }

  const rows: MemoryTreeRow[] = []
  const walk = (node: Node, depth: number) => {
    const children: ({ name: string; dir: Node } | { name: string; entry: Entry })[] = [
      ...[...node.dirs].map(([name, dir]) => ({ name, dir })),
      ...[...node.files].map(([name, entry]) => ({ name, entry })),
    ]
    children.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
    for (const child of children) {
      if ('dir' in child) {
        rows.push({ kind: 'dir', path: child.dir.path, name: child.name, depth })
        walk(child.dir, depth + 1)
      } else {
        const { entry } = child
        rows.push({
          kind: 'file',
          path: entry.path,
          name: child.name,
          depth,
          deleted: entry.file === undefined,
          file: entry.file,
          deletedFile: entry.deletedFile,
        })
      }
    }
  }
  walk(root, 0)
  return rows
}
