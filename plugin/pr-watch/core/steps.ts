import { countBoxes, issueNumber, type Overall, overall, parseChecks, parseLog } from './parse'
import type { PrWatchCheck, PrWatchGit, PrWatchIssue, PrWatchLane, PrWatchLog, PrWatchSnapshot } from '../types'

// The fixed steps of pr-watch, with nothing of a host in them. The Claude Code
// mod and the opencode plugin both run them, as tools the model calls and for
// a key of the band; each hands in how a command is run.

export type Ran = { exitCode: number | null; stdout: string; stderr: string }
export type Run = (argv: readonly string[], timeoutMs?: number) => Promise<Ran | null>

/** `isDone` marks a step that went through: a key reads it, the model never sees it. */
export type Answer = { result: string; isDone?: true } | { deny: string }

/** What a host hands in: how it names its tools, what time it is, and what to do once the branch or the PR moved. */
export type Host = {
  tools: { commit: string }
  now?: () => number | Promise<number>
  onChange?: (what: 'git' | 'all') => void | Promise<void>
}

const FIELDS =
  'number,url,title,body,state,isDraft,headRefOid,headRefName,closingIssuesReferences,statusCheckRollup'
// How much of a diff a model is shown.
export const MOST = 200_000

export const why = (ran: { stderr: string; stdout: string } | null): string =>
  ((ran?.stderr || ran?.stdout) ?? 'git did not answer').trim().split('\n').filter(Boolean).pop() ?? ''

export const tail = (ran: { stderr: string; stdout: string } | null, most: number): string =>
  `${ran?.stdout ?? ''}\n${ran?.stderr ?? ''}`.split(/\r?\n/).filter(line => line.trim() !== '').slice(-most).join('\n')

/**
 * The ticket the band starts with, "" for none. It is the one of the repo's tracker,
 * which kitt names: a GitHub issue the PR mentions is not it in a Linear repo.
 * Without kitt it is the issue the PR closes.
 */
export function ticketOf(lane: PrWatchLane | null, pr: PrWatchSnapshot | null): string {
  if (lane !== null) return lane.ticket?.id ?? ''

  return pr === null || pr.issue === null ? '' : `#${pr.issue.number}`
}

/** The pages the ticket and the PR open at, where the repo's tracker is; "" when not known. */
export function pagesOf(lane: PrWatchLane | null, pr: PrWatchSnapshot | null): { ticket: string; pr: string } {
  const issue = pr === null || pr.issue === null ? '' : pr.url.replace(/\/pull\/\d+$/, `/issues/${pr.issue.number}`)

  return {
    ticket: lane === null ? issue : (lane.ticket?.url ?? ''),
    pr: pr === null ? '' : lane?.pulls ? `${lane.pulls}${pr.number}` : pr.url,
  }
}

export type Stage = 'ticket' | Overall

/**
 * Where the work stands, as one thing: the ticket's state until there is a PR, then
 * the PR's checks, then merged. Each takes the place of the one before.
 */
export function stageOf(lane: PrWatchLane | null, pr: PrWatchSnapshot | null): { stage: Stage; text: string } {
  if (pr === null) return { stage: 'ticket', text: lane?.ticket?.state ?? '' }

  const stage = overall(pr)
  const ran = pr.checks.filter(check => check.state !== 'skipped')
  const ended = ran.filter(check => check.state === 'pass' || check.state === 'fail').length
  const text = {
    failed: 'checks failing',
    running: `checks running ${ended}/${ran.length}`,
    green: 'checks green',
    none: 'no checks yet',
    skipped: 'checks skipped',
    merged: 'merged',
    closed: 'closed',
  }[stage]

  return { stage, text: pr.isDraft && pr.state === 'OPEN' ? `draft, ${text}` : text }
}

/** The files a rebase would likely stop at, by name, the first few. */
export const namesOf = (files: readonly string[]): string =>
  files.slice(0, 3).map(path => path.split('/').pop()).join(', ') + (files.length > 3 ? ', …' : '')

/** What the steps remember between calls: kept apart from them, so a host may make the steps anew for each call. */
export function createState() {
  return {
    base: null as string | null,
    tried: null as { key: string; conflicts: string[] | null } | null,
    issue: null as (PrWatchIssue & { at: number }) | null,
    // The remote head the model was shown when a push was refused: a forced push is
    // leased to exactly that commit, so it cannot overwrite anything newer.
    shown: null as { branch: string; sha: string } | null,
    logs: new Map<string, PrWatchLog>(),
  }
}

export function createSteps(run: Run, host: Host, state = createState()) {
  const onChange = async (what: 'git' | 'all') => void (await host.onChange?.(what))

  async function text(argv: readonly string[]): Promise<string | null> {
    const ran = await run(argv)

    return ran === null || ran.exitCode !== 0 ? null : ran.stdout.trim()
  }

  // --- The branch: what is uncommitted, unpushed, behind ----------------------

  /** The remote's default branch (`origin/main`), asked once: origin's HEAD, else main, else master. */
  async function findBase(): Promise<string | null> {
    if (state.base !== null) return state.base

    const head = await text(['git', 'symbolic-ref', '--short', 'refs/remotes/origin/HEAD'])

    if (head !== null && head !== '') {
      state.base = head

      return state.base
    }
    for (const name of ['origin/main', 'origin/master']) {
      if ((await text(['git', 'rev-parse', '--verify', '--quiet', name])) !== null) {
        state.base = name

        return state.base
      }
    }

    return null
  }

  async function loadGit(): Promise<PrWatchGit | null> {
    const branch = await text(['git', 'branch', '--show-current'])

    if (branch === null || branch === '') return null

    const onto = await findBase()
    const status = (await run(['git', 'status', '--porcelain']))?.stdout.split(/\r?\n/).filter(Boolean) ?? []
    const untracked = status.filter(line => line.startsWith('??')).length
    const counts =
      (onto === null ? null : await text(['git', 'rev-list', '--left-right', '--count', `HEAD...${onto}`])) ?? '0 0'
    const [ahead = 0, behind = 0] = counts.split(/\s+/).map(Number)
    const unpushed = await text(['git', 'rev-list', '--count', '@{upstream}..HEAD'])
    const baseSha = (onto === null ? null : await text(['git', 'rev-parse', onto])) ?? ''
    const head = (await text(['git', 'rev-parse', 'HEAD'])) ?? ''
    const key = `${head}:${baseSha}`

    if (behind === 0) state.tried = { key, conflicts: [] }
    if (onto !== null && behind > 0 && state.tried?.key !== key) {
      // Merges the two tips in memory: nothing in the work tree or the index moves.
      const merged = await run(['git', 'merge-tree', '--write-tree', '--name-only', 'HEAD', onto])
      const names = merged?.stdout.split(/\r?\n\r?\n/)[0]?.split(/\r?\n/).slice(1).filter(Boolean) ?? []

      state.tried = {
        key,
        conflicts: merged === null || (merged.exitCode ?? 2) > 1 ? null : merged.exitCode === 0 ? [] : names,
      }
    }

    return {
      branch,
      head,
      modified: status.length - untracked,
      untracked,
      behind,
      ahead,
      unpushed: unpushed === null ? null : Number(unpushed),
      conflicts: state.tried?.conflicts ?? null,
      base: onto ?? '',
      baseSha,
    }
  }

  /** Brings the default branch's remote tip up to date, so "behind" is true. */
  async function fetchBase() {
    if (state.base !== null) await run(['git', 'fetch', '--quiet', 'origin', state.base.replace(/^origin\//, '')], 30_000)
  }

  // --- The pull request: checks, failing log, issue ---------------------------

  async function loadIssue(number: number, now: number) {
    if (state.issue !== null && state.issue.number === number && now - state.issue.at < 300_000) return state.issue

    const ran = await text(['gh', 'issue', 'view', String(number), '--json', 'title,body'])

    if (ran === null) return state.issue?.number === number ? state.issue : null

    const data = JSON.parse(ran) as { title?: string; body?: string }
    state.issue = { number, title: data.title ?? '', ...countBoxes(data.body ?? ''), at: now }

    return state.issue
  }

  async function loadLog(check: PrWatchCheck) {
    if (check.jobId === null) return null

    const kept = state.logs.get(check.jobId)

    if (kept !== undefined) return kept

    const ran = await run(['gh', 'run', 'view', '--job', check.jobId, '--log-failed'], 45_000)

    // gh has no log until the whole run is over: ask again at the next poll.
    if (ran === null || ran.exitCode !== 0 || ran.stdout.trim() === '') return null

    const log = { jobId: check.jobId, ...parseLog(ran.stdout) }
    state.logs.set(check.jobId, log)

    return log
  }

  async function loadPr(): Promise<PrWatchSnapshot | null> {
    const ran = await text(['gh', 'pr', 'view', '--json', FIELDS])

    if (ran === null) return null

    const data = JSON.parse(ran) as {
      number: number
      url?: string
      title: string
      body?: string
      state: PrWatchSnapshot['state']
      isDraft?: boolean
      headRefOid: string
      headRefName: string
      closingIssuesReferences?: { number?: number }[]
      statusCheckRollup?: Parameters<typeof parseChecks>[0]
    }
    const now = await (host.now?.() ?? Date.now())
    const checks = parseChecks(data.statusCheckRollup ?? [], now)
    const found = issueNumber(data.closingIssuesReferences, data.title, data.body ?? '')
    const failed: PrWatchLog[] = []

    for (const check of checks.filter(one => one.state === 'fail')) {
      const log = await loadLog(check)

      if (log !== null) failed.push(log)
    }

    return {
      number: data.number,
      url: data.url ?? '',
      title: data.title,
      state: data.state,
      isDraft: data.isDraft === true,
      headSha: data.headRefOid,
      branch: data.headRefName,
      issue: found === null ? null : await loadIssue(found, now),
      checks,
      logs: failed,
    }
  }

  /** Restarts the failed jobs of a PR; answers with one line per run. */
  async function retry(pr: PrWatchSnapshot): Promise<string[]> {
    const failed = pr.checks.filter(check => check.state === 'fail')
    const runs = [...new Set(failed.map(check => check.runId).filter((id): id is string => id !== null))]
    const said: string[] = []

    for (const id of runs) {
      const ran = await run(['gh', 'run', 'rerun', id, '--failed'], 30_000)

      said.push(
        ran?.exitCode === 0
          ? `PR #${pr.number}: failed jobs restarted`
          : `Retry refused: ${(ran?.stderr ?? 'gh did not answer').trim().split('\n')[0]}`,
      )
    }
    for (const check of failed) if (check.jobId !== null) state.logs.delete(check.jobId)

    return said
  }

  // --- The steps: fixed, with an answer the model reads -------------------------

  /** The default branch is never committed to, pushed or rebased by a step. */
  async function branchFor(): Promise<PrWatchGit | { deny: string }> {
    const git = await loadGit()

    if (git === null) return { deny: 'This directory is not on a git branch.' }
    if (`origin/${git.branch}` === git.base) {
      return { deny: `${git.branch} is the default branch. Create a branch first (git switch -c <type>/<name>), then call the tool again.` }
    }

    return git
  }

  async function commit(input: { subject?: unknown; body?: unknown; paths?: unknown }): Promise<Answer> {
    const git = await branchFor()

    if ('deny' in git) return git

    const subject = typeof input.subject === 'string' ? input.subject.trim() : ''
    const body = typeof input.body === 'string' ? input.body.trim() : ''
    const paths = Array.isArray(input.paths) ? input.paths.filter((path): path is string => typeof path === 'string') : []

    if (subject === '') return { deny: 'A commit needs a subject.' }

    const added = await run(paths.length > 0 ? ['git', 'add', '--', ...paths] : ['git', 'add', '-A'], 60_000)

    if (added?.exitCode !== 0) return { result: `git add failed: ${why(added)}\nNothing was committed.` }

    const staged = await run(['git', 'diff', '--cached', '--quiet'])

    if (staged?.exitCode === 0) return { result: 'There is nothing to commit for these paths.' }

    // A repo's commit hooks run here and may take their time.
    const committed = await run(['git', 'commit', '-m', subject, ...(body === '' ? [] : ['-m', body])], 300_000)

    if (committed?.exitCode !== 0) {
      return { result: `git refused the commit.\nThe changes stay staged. Output:\n${tail(committed, 30)}` }
    }

    const sha = (await text(['git', 'rev-parse', '--short', 'HEAD'])) ?? ''
    const left = (await run(['git', 'status', '--porcelain']))?.stdout.split(/\r?\n/).filter(Boolean).length ?? 0

    await onChange('git')

    return {
      result: `Committed ${sha} ${subject}. ${left === 0 ? 'Nothing is left uncommitted.' : `${left} files are still uncommitted.`} Not pushed.`,
      isDone: true,
    }
  }

  async function push(input: { force_with_lease?: unknown }): Promise<Answer> {
    const git = await branchFor()

    if ('deny' in git) return git

    const isForced = input.force_with_lease === true
    const upstream = await text(['git', 'rev-parse', '--abbrev-ref', '@{upstream}'])
    const lease = state.shown !== null && state.shown.branch === git.branch ? `--force-with-lease=${git.branch}:${state.shown.sha}` : '--force-with-lease'
    const argv = isForced
      ? ['git', 'push', lease, 'origin', git.branch]
      : upstream === null
        ? ['git', 'push', '--set-upstream', 'origin', git.branch]
        : ['git', 'push']
    const pushed = await run(argv, 180_000)

    if (pushed?.exitCode === 0) {
      state.shown = null
      await onChange('all')

      return { result: `Pushed ${git.branch} to origin${isForced ? ' with --force-with-lease' : ''}.`, isDone: true }
    }
    if (isForced || !/rejected|non-fast-forward|fetch first|stale info/.test(`${pushed?.stderr}`)) {
      return { result: `The push failed: ${why(pushed)}` }
    }

    // Refused: show what the remote holds that the local branch lacks.
    await run(['git', 'fetch', '--quiet', 'origin', git.branch], 30_000)

    const sha = (await text(['git', 'rev-parse', `origin/${git.branch}`])) ?? ''
    const theirs = (await text(['git', 'log', '--format=%h %an: %s', '-10', `HEAD..origin/${git.branch}`])) ?? ''

    state.shown = { branch: git.branch, sha }

    return {
      result:
        `The remote branch has commits this one lacks.\norigin/${git.branch} holds:\n${theirs}\n` +
        `If these are this branch's own commits from before a rebase, call the tool again with force_with_lease: true. ` +
        `If any is someone else's work, do not force: stop and tell the person.`,
    }
  }

  async function rebase(): Promise<Answer> {
    const git = await branchFor()

    if ('deny' in git) return git
    if (git.modified + git.untracked > 0) {
      return { deny: `There are uncommitted changes. Commit them first (${host.tools.commit}), then call this tool again.` }
    }

    const onto = git.base.replace(/^origin\//, '')

    await run(['git', 'fetch', '--quiet', 'origin', onto], 30_000)

    const behind = await text(['git', 'rev-list', '--count', `HEAD..${git.base}`])
    const isRebased = behind !== '0'
    const rebased = isRebased ? await run(['git', 'rebase', git.base], 180_000) : null

    if (isRebased && rebased?.exitCode !== 0) {
      const files = (await text(['git', 'diff', '--name-only', '--diff-filter=U'])) ?? ''

      // Back to exactly where the branch was: nothing half-done is left behind.
      await run(['git', 'rebase', '--abort'])
      // Merging the two tips can be clean where replaying commit by commit is not: what the rebase hit is what is known now.
      state.tried = { key: `${git.head}:${(await text(['git', 'rev-parse', git.base])) ?? ''}`, conflicts: files.split(/\r?\n/).filter(Boolean) }
      await onChange('git')

      return {
        result:
          `The rebase onto ${git.base} has conflicts.\nIt was undone and the branch is as before.\n` +
          (files === '' ? `git said: ${why(rebased)}` : `Conflicts in:\n${files}`),
      }
    }

    // The branch itself is pushed, to its own remote branch: a first push sets the
    // upstream, a later one is leased, so it refuses when the remote branch moved
    // since it was last seen.
    const upstream = await text(['git', 'rev-parse', '--abbrev-ref', '@{upstream}'])
    const pushed = await run(
      upstream === null ? ['git', 'push', '--set-upstream', 'origin', git.branch] : ['git', 'push', '--force-with-lease'],
      180_000,
    )
    const did = isRebased ? `Rebased ${git.branch} onto ${git.base}` : `${git.branch} was already on top of ${git.base}`
    const outcome =
      pushed?.exitCode === 0
        ? `${did} and pushed it to origin/${git.branch}${isRebased && upstream !== null ? ' with --force-with-lease; its commits have new ids' : ''}. A PR can be opened from it now.`
        : `The push was refused: ${why(pushed)}\n${did}; only the push is missing.`

    await onChange('all')

    return pushed?.exitCode === 0 ? { result: outcome, isDone: true } : { result: outcome }
  }

  /**
   * The uncommitted work as text: every changed file by name and size of change,
   * then the diff, new files whole. A long diff is cut and says so: the list of
   * files stays complete, and the fork knows from the session what was done.
   */
  async function changes(): Promise<{ shown: string; files: number }> {
    const status = ((await text(['git', 'status', '--porcelain'])) ?? '').split(/\r?\n/).filter(Boolean)
    const log = (await text(['git', 'log', '-8', '--format=%s'])) ?? ''
    const stat = (await text(['git', 'diff', 'HEAD', '--stat'])) ?? ''
    const diff = (await run(['git', 'diff', 'HEAD']))?.stdout ?? ''
    const fresh = ((await text(['git', 'ls-files', '--others', '--exclude-standard'])) ?? '').split(/\r?\n/).filter(Boolean)
    let all = diff

    for (const path of fresh) {
      if (all.length > MOST) break

      all = `${all}\n${(await run(['git', 'diff', '--no-index', '--', '/dev/null', path]))?.stdout ?? ''}`
    }

    return {
      files: status.length,
      shown:
        `Last subjects:\n${log}\n\ngit status --porcelain:\n${status.join('\n')}\n\nNew files:\n${fresh.join('\n')}\n\n` +
        `git diff --stat:\n${stat}\n\nDiff:\n${all.slice(0, MOST)}` +
        (all.length > MOST ? '\n(The diff is cut here. The lists above name every changed file.)' : ''),
    }
  }

  // --- The lane: what kitt knows to open --------------------------------------

  /** The lane as kitt sees it; null in a repo kitt does not know, without kitt, or with one too old to say. */
  async function loadLane(): Promise<PrWatchLane | null> {
    const said = await text(['kitt', 'status', '--json'])

    if (said === null || !said.startsWith('{')) return null

    try {
      const lane = JSON.parse(said) as PrWatchLane & { v?: number }

      return lane.v === 1 ? { tracker: lane.tracker, pulls: lane.pulls, ticket: lane.ticket, proof: lane.proof } : null
    } catch {
      return null
    }
  }

  /** Whether the repo opens its pull requests as drafts (`[ship] draft`); false without kitt, or with one too old to say. */
  async function opensDraft(): Promise<boolean> {
    try {
      return (JSON.parse((await text(['kitt', 'status', '--json'])) ?? '{}') as { pulls_draft?: boolean }).pulls_draft === true
    } catch {
      return false
    }
  }

  /** The last line a kitt command wrote: what it opened, or why not. */
  const line = (ran: Ran | null): string => why(ran).replace(/^kitt: /, '')

  /** The sentence that points the agent to the repo's rules for a lane; null without rules, or outside a lane. */
  async function rulesHint(): Promise<string | null> {
    return (await text(['kitt', 'rules', '--hint'])) || null
  }

  /** Opens the lane's proof; kitt decides what and where. Answers with kitt's own line. */
  async function openProof(): Promise<string> {
    return line(await run(['kitt', 'proof', 'open'], 30_000))
  }

  /** Opens what the head line's number names: the lane's ticket, or without kitt the issue the PR closes. */
  async function openTicket(id: string): Promise<string> {
    const ran = await run(['kitt', 'open', '--ticket'], 30_000)

    if (ran?.exitCode === 0 || !id.startsWith('#')) return line(ran)

    const gh = await run(['gh', 'issue', 'view', id.slice(1), '--web'])

    return gh?.exitCode === 0 ? `opened issue ${id} on GitHub` : why(gh)
  }

  /** Opens the PR where the repo's tracker is, which kitt knows; in a repo without kitt, on GitHub. */
  async function openPr(number: number): Promise<string> {
    const ran = await run(['kitt', 'open', '--pr', String(number)], 30_000)

    if (ran?.exitCode === 0) return line(ran)

    const gh = await run(['gh', 'pr', 'view', String(number), '--web'])

    return gh?.exitCode === 0 ? `opened PR #${number} on GitHub` : why(gh)
  }

  return { text, loadGit, loadPr, loadLane, rulesHint, openProof, openTicket, openPr, opensDraft, fetchBase, retry, branchFor, commit, push, rebase, changes }
}

export type Steps = ReturnType<typeof createSteps>
