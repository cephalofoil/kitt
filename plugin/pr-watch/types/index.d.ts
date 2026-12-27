export type PrWatchCheckState = 'pass' | 'fail' | 'running' | 'queued' | 'skipped'

export type PrWatchCheck = {
  name: string
  state: PrWatchCheckState
  seconds: number | null
  runId: string | null
  jobId: string | null
}

export type PrWatchLog = { jobId: string; step: string; lines: string[] }

export type PrWatchIssue = { number: number; title: string; done: number; total: number }

export type PrWatchSnapshot = {
  number: number
  /** Its page on GitHub. */
  url: string
  title: string
  state: 'OPEN' | 'MERGED' | 'CLOSED'
  isDraft: boolean
  headSha: string
  branch: string
  issue: PrWatchIssue | null
  checks: PrWatchCheck[]
  logs: PrWatchLog[]
}

export type PrWatchGit = {
  branch: string
  head: string
  modified: number
  untracked: number
  /** Commits the branch lacks from the remote's default branch, and has on top of it. */
  behind: number
  ahead: number
  /** Commits not on the branch's upstream yet; null when it has none. */
  unpushed: number | null
  /** Files a rebase would likely conflict in; null when it could not be tried. */
  conflicts: string[] | null
  /** The remote's default branch, as `origin/main`; empty when none was found. */
  base: string
  baseSha: string
}

/** What `kitt status --json` says of the lane (docs/contract.md): where its PR opens, its ticket, its proof. */
export type PrWatchLane = {
  tracker: 'github' | 'linear'
  /** A PR's number behind it is its page where the tracker is; missing or empty when kitt does not know. */
  pulls?: string
  /** Title, state (the tracker's word) and kind are missing or empty while the tracker has not answered. */
  ticket: { id: string; on: 'github' | 'linear'; title?: string; state?: string; kind?: string; url?: string } | null
  proof: {
    /** The last run's: empty when the ticket has only a sheet. */
    status: 'pass' | 'fail' | 'running' | ''
    stale: boolean
    shots: number
    /** The version of the ticket's newest proof sheet; 0 without one. */
    sheet: number
    /** A proof ran after the sheet was drawn. */
    sheet_old: boolean
  } | null
}

declare module 'claude-code' {
  interface PluginState {
    kitt: {
      snapshot: PrWatchSnapshot | null
      git: PrWatchGit | null
      /** The kitt lane; null outside one, or without kitt. */
      lane: PrWatchLane | null
      hiddenPr: string | null
      hiddenRebase: string | null
      isLoaded: boolean
      /** What a key is doing right now, as the band shows it; null when none is. */
      doing: string | null
      /** The key whose steps failed, why, and the few words Claude is sent when the person has it resolved. */
      halted: { key: string; why: string; text: string } | null
    }
  }
}
