import type { Ran, Run } from '../core/steps'

// What opencode brings to the shared steps: its names for the tools, and how a
// command is run. The server and the TUI plugin both run on Bun.

export const TOOL = {
  commit: 'pr_watch_commit',
  push: 'pr_watch_push',
  rebase: 'pr_watch_rebase_and_push',
} as const

// Read at each call: what the environment is then counts, not what it was as this file loaded.
const env = () => ({ ...process.env, GIT_TERMINAL_PROMPT: '0', GH_PROMPT_DISABLED: '1' })

/** Runs commands in the directory `cwd` names at the time of the call. */
export function runIn(cwd: () => string): Run {
  return async (argv, timeoutMs = 20_000) => {
    try {
      const child = Bun.spawn([...argv], {
        cwd: cwd(),
        env: env(),
        stdin: 'ignore',
        stdout: 'pipe',
        stderr: 'pipe',
        timeout: timeoutMs,
        windowsHide: true,
      })
      const [stdout, stderr, exitCode] = await Promise.all([
        new Response(child.stdout).text(),
        new Response(child.stderr).text(),
        child.exited,
      ])

      return { exitCode, stdout, stderr }
    } catch {
      return null
    }
  }
}

/** Runs a command that takes its time, handing on the line it last wrote. */
export async function stream(
  cwd: string,
  argv: readonly string[],
  onLine: (line: string) => void,
  timeoutMs: number,
): Promise<Ran | null> {
  try {
    const child = Bun.spawn([...argv], { cwd, env: env(), stdin: 'ignore', stdout: 'pipe', stderr: 'pipe', timeout: timeoutMs, windowsHide: true })
    const errors = new Response(child.stderr).text()
    const decoder = new TextDecoder()
    let stdout = ''

    for await (const piece of child.stdout) {
      stdout = `${stdout}${decoder.decode(piece, { stream: true }).replace(/\x1b\[[0-9;]*[A-Za-z]/g, '')}`.slice(-20_000)
      onLine((stdout.split(/[\r\n]+/).filter(one => one.trim() !== '').pop() ?? '').trim())
    }

    return { exitCode: await child.exited, stdout, stderr: await errors }
  } catch {
    return null
  }
}
