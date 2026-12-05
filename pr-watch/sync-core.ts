import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join, relative } from 'node:path'

// Claude Code installs a mod by copying its one folder, so the mod cannot reach
// `pr-watch/core/` beside it. This renders what the mod needs of it into the
// mod's folder, and the result is committed:
//
//   core/*.ts                           ->  claude/core/*.ts
//   core/types.ts + claude-state.d.ts   ->  claude/types/index.d.ts
//
// The second is the mod's types contract, which Claude Code wants in one file
// with no import. The opencode plugin needs no copy: it imports the core as it is.
//
//   bun pr-watch/sync-core.ts          render
//   bun pr-watch/sync-core.ts --check  exit 1 when a rendered file is not what it would be now

const HERE = import.meta.dir
const FROM = join(HERE, 'core')
const TO = join(HERE, 'claude', 'core')

const head = (from: string): string =>
  `// GENERATED from pr-watch/${from}: do not edit here. Edit there, then run \`bun pr-watch/sync-core.ts\`.\n\n`

const read = (path: string): string => readFileSync(path, 'utf8').replace(/\r\n/g, '\n')

const names = (dir: string): string[] => {
  try {
    return readdirSync(dir).filter(name => name.endsWith('.ts')).sort()
  } catch {
    return []
  }
}

/** Every rendered file by its path, with what it has to hold. */
function wanted(): Map<string, string> {
  const files = new Map<string, string>()

  for (const name of names(FROM)) files.set(join(TO, name), `${head(`core/${name}`)}${read(join(FROM, name))}`)

  // The state's own leading comment explains the source file, not the rendered one.
  const state = read(join(HERE, 'claude-state.d.ts')).replace(/^(\/\/.*\n)+\n/, '')

  files.set(
    join(HERE, 'claude', 'types', 'index.d.ts'),
    `${head('core/types.ts and claude-state.d.ts')}${read(join(FROM, 'types.ts'))}\n${state}`,
  )

  return files
}

/** The rendered files that are not what they would be now, and files in `claude/core/` nothing renders; empty when all agree. */
export function drift(): string[] {
  const files = wanted()
  const isStale = (path: string, content: string): boolean => {
    try {
      return read(path) !== content
    } catch {
      return true
    }
  }
  const stale = [...files].filter(([path, content]) => isStale(path, content)).map(([path]) => path)
  const extra = names(TO).map(name => join(TO, name)).filter(path => !files.has(path))

  return [...stale, ...extra].map(path => relative(HERE, path).replace(/\\/g, '/'))
}

export function render() {
  rmSync(TO, { recursive: true, force: true })
  mkdirSync(TO, { recursive: true })
  for (const [path, content] of wanted()) writeFileSync(path, content)
}

if (import.meta.main) {
  if (process.argv.includes('--check')) {
    const off = drift()

    if (off.length > 0) {
      console.error(`Not what pr-watch/core renders to: ${off.join(', ')}\nRun: bun pr-watch/sync-core.ts`)
      process.exit(1)
    }
  } else {
    render()
    console.log(`rendered ${wanted().size} files into pr-watch/claude`)
  }
}
