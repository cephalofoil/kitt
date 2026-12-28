import { expect, test } from 'claude-code/testing'

import { countBoxes, headline, parseChecks, parseLog } from '../pr-watch/core/parse'

const RUN = 'https://github.com/o/r/actions/runs/11/job/'
const ROLLUP = [
  { __typename: 'CheckRun', name: 'Mobile — Lint', status: 'COMPLETED', conclusion: 'SUCCESS', startedAt: '2026-10-03T20:00:00Z', completedAt: '2026-10-03T20:03:12Z', detailsUrl: `${RUN}1` },
  { __typename: 'CheckRun', name: 'API — Tests', status: 'COMPLETED', conclusion: 'FAILURE', startedAt: '2026-10-03T20:00:00Z', completedAt: '2026-10-03T20:01:04Z', detailsUrl: `${RUN}2` },
  { __typename: 'CheckRun', name: 'Supabase', status: 'IN_PROGRESS', conclusion: '', startedAt: '2026-10-03T20:00:00Z', detailsUrl: `${RUN}3` },
  { __typename: 'CheckRun', name: 'Web — Lint', status: 'COMPLETED', conclusion: 'SKIPPED', startedAt: '2026-10-03T20:00:00Z', completedAt: '2026-10-03T20:00:00Z', detailsUrl: `${RUN}4` },
]
const LOG = [
  'API — Tests\tRun tests\t2026-10-03T20:01:00.0000000Z ##[group]Run pytest',
  'API — Tests\tRun tests\t2026-10-03T20:01:01.0000000Z FAILED tests/test_db_boundary.py::test_service_db_usage - AssertionError',
  'API — Tests\tRun tests\t2026-10-03T20:01:02.0000000Z ##[error]Process completed with exit code 1.',
].join('\n')
const CONFLICTS = ['tree', 'apps/mobile/src/a.tsx', 'apps/api/app/b.py', 'c.md', '', 'CONFLICT (content)'].join('\n')

const world = (argv: readonly string[]): { exitCode: number; stdout: string } => {
  const line = argv.join(' ')
  const ok = (stdout: string) => ({ exitCode: 0, stdout })

  if (line.startsWith('gh pr view --json')) {
    return ok(
      JSON.stringify({
        number: 375,
        url: 'https://github.com/acme/app/pull/375',
        title: 'fix(mobile): long step descriptions (#317)',
        body: '',
        state: 'OPEN',
        isDraft: false,
        headRefOid: 'abc',
        headRefName: 'agent/feature',
        closingIssuesReferences: [{ number: 317 }],
        statusCheckRollup: ROLLUP,
      }),
    )
  }
  if (line.startsWith('gh issue view')) {
    return ok(JSON.stringify({ title: 'Long step descriptions', body: '- [x] a\n- [ ] b' }))
  }
  if (line.startsWith('gh run view')) return ok(LOG)
  if (line.startsWith('git symbolic-ref')) return ok('origin/main\n')
  if (line === 'git branch --show-current') return ok('agent/feature\n')
  if (line === 'git status --porcelain') return ok(' M a.ts\n M b.ts\n?? c.ts\n')
  if (line.startsWith('git rev-list --left-right')) return ok('2\t3\n')
  if (line.startsWith('git rev-list --count')) return ok('1\n')
  if (line.startsWith('git rev-parse')) return ok('f00\n')
  if (line.startsWith('git merge-tree')) return { exitCode: 1, stdout: CONFLICTS }
  if (line === 'git diff --cached --quiet') return { exitCode: 1, stdout: '' }

  return ok('')
}

// The same branch with nothing uncommitted and a rebase that merges clean.
const clean = (argv: readonly string[]): { exitCode: number; stdout: string } => {
  const line = argv.join(' ')

  if (line === 'git status --porcelain') return { exitCode: 0, stdout: '' }
  if (line.startsWith('git rev-parse')) return { exitCode: 0, stdout: 'b0b\n' }
  if (line.startsWith('git merge-tree')) return { exitCode: 0, stdout: 'tree\n' }

  return world(argv)
}

// The clean branch before its PR exists.
const unopened = (argv: readonly string[]): { exitCode: number; stdout: string } => {
  const line = argv.join(' ')

  if (line.startsWith('gh pr view')) return { exitCode: 1, stdout: '' }
  if (line.startsWith('gh pr create')) return { exitCode: 0, stdout: 'https://github.com/o/r/pull/376\n' }
  if (line.startsWith('git rev-parse')) return { exitCode: 0, stdout: 'c0c\n' }

  return clean(argv)
}

const PROMPT = { model: 'm', promptModel: 'm', surfaces: [], tools: [], outputStyle: null, traits: [] }

test("the repo's rules for a lane are in the system prompt, asked for once", async ($, on) => {
  let asked = 0

  on('process.run', (_, e) => {
    const isHint = e.argv.join(' ') === 'kitt rules --hint'
    if (isHint) asked += 1

    return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, exitCode: 0, stdout: isHint ? 'run `kitt rules`\n' : '' } }
  })
  on('prompt.compose', () => ({ sections: [{ id: 'intro', text: 'hello', scope: 'shared' as const }] }))

  await $.prompt.compose(PROMPT)
  const { sections } = await $.prompt.compose(PROMPT)

  expect(sections.map(one => one.id)).toEqual(['intro', 'kitt:rules'])
  expect(sections[1]?.text).toBe('run `kitt rules`')
  expect(asked).toBe(1)
})

test('without rules, or with a kitt too old to say, the system prompt stays as it is', async ($, on) => {
  on('process.run', () => ({ value: { stderr: 'unknown command', isStdoutTruncated: false, isStderrTruncated: false, exitCode: 2, stdout: '' } }))
  on('prompt.compose', () => ({ sections: [{ id: 'intro', text: 'hello', scope: 'shared' as const }] }))

  expect((await $.prompt.compose(PROMPT)).sections.map(one => one.id)).toEqual(['intro'])
})

test('checks are read from the rollup', async () => {
  const checks = parseChecks(ROLLUP, Date.parse('2026-10-03T20:00:41Z'))

  expect(checks.map(check => check.state)).toEqual(['pass', 'fail', 'running', 'skipped'])
  expect(checks[0]?.seconds).toBe(192)
  expect(checks[2]?.seconds).toBe(41)
  expect(checks[1]?.jobId).toBe('2')
})

test('a failed log keeps the telling line and its step', async () => {
  const log = parseLog(LOG)

  expect(log.step).toBe('Run tests')
  expect(headline(log.lines, 3)).toEqual([
    'FAILED tests/test_db_boundary.py::test_service_db_usage - AssertionError',
  ])
  expect(countBoxes('- [x] a\n- [ ] b\n* [X] c')).toEqual({ done: 2, total: 3 })
})

test('with nothing to decide, Push and Rebase run git themselves and send no prompt', async ($, on) => {
  const ran: string[] = []
  const sent: string[] = []

  on('process.run', (_, e) => {
    ran.push(e.argv.join(' '))

    return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, ...clean(e.argv) } }
  })
  on('ui.open', () => ({ value: { isPlaced: true as const } }))
  on('ui.log', () => ({ value: undefined }) as never)
  on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
  on('ui.render', () => h('Box', {}) as never)
  on('prompt.submit', (_, e) => {
    sent.push(e.text)

    return { text: e.text } as never
  })
  on('tool.call', () => ({ result: '' }) as never)

  await $.command.run({ command: 'pr-watch' } as never)
  await $.tool.call({ tool: 'Bash', command: 'git status' } as never)

  const band = await $.ui.mount({
    plugin: 'kitt',
    surface: 'terminal',
    component: 'AbovePrompt',
    props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
  })

  expect(await band.find({ type: 'Text', text: /3 behind main/ })).toBeDefined()
  expect(await band.find({ type: 'Text', text: /conflicts/ })).toBeUndefined()

  await band.press({ key: 'push' })
  expect(ran).toContain('git push')

  await band.press({ key: 'rebase' })
  expect(ran).toContain('git rebase origin/main')
  expect(ran).toContain('git push --force-with-lease')
  expect(sent).toEqual([])
  await band.unmount()
})

test('a rebase that conflicts where the check saw none is remembered: the band names the files', async ($, on) => {
  on('process.run', (_, e) => {
    const line = e.argv.join(' ')
    const out =
      line === 'git rebase origin/main'
        ? { exitCode: 1, stdout: '' }
        : line.startsWith('git diff --name-only --diff-filter=U')
          ? { exitCode: 0, stdout: 'src/a.tsx\nsrc/b.py\n' }
          : clean(e.argv)

    return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, ...out } }
  })
  on('ui.open', () => ({ value: { isPlaced: true as const } }))
  on('ui.log', () => ({ value: undefined }) as never)
  on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
  on('ui.render', () => h('Box', {}) as never)
  on('tool.call', () => ({ result: '' }) as never)

  await $.command.run({ command: 'pr-watch' } as never)
  await $.tool.call({ tool: 'Bash', command: 'git status' } as never)

  const band = await $.ui.mount({
    plugin: 'kitt',
    surface: 'terminal',
    component: 'AbovePrompt',
    props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
  })

  expect(await band.find({ type: 'Text', text: /3 behind main/ })).toBeDefined()
  expect(await band.find({ type: 'Text', text: /conflicts/ })).toBeUndefined()

  await band.press({ key: 'rebase' })

  expect(await band.find({ type: 'Text', text: /Rebase & push failed/ })).toBeDefined()
  expect(await band.find({ type: 'Text', text: /conflicts in 2 files/ })).toBeDefined()
  await band.unmount()
})

test('Push & open PR runs the checks, pushes and opens the PR a fork wrote', async ($, on) => {
  const ran: string[] = []
  const sent: string[] = []
  let hasKitt = true
  let isDraft = false

  on('process.run', (_, e) => {
    ran.push(e.argv.join(' '))
    if (isDraft && e.argv.join(' ') === 'kitt status --json') {
      const stdout = JSON.stringify({ v: 1, tracker: 'github', pulls: '', pulls_draft: true, ticket: null, proof: null })

      return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, exitCode: 0, stdout } }
    }

    return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, ...unopened(e.argv) } }
  })
  on('ui.open', () => ({ value: { isPlaced: true as const } }))
  on('ui.log', () => ({ value: undefined }) as never)
  on('ui.toast', () => ({ value: undefined }) as never)
  on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
  on('ui.render', () => h('Box', {}) as never)
  on('fs.read', () => (hasKitt ? { value: '' } : { deny: 'ENOENT: no such file' }) as never)
  on('process.spawn', async function* (_, e) {
    ran.push(e.argv.join(' '))
    yield { stream: 'stdout' as const, text: 'lint ok\n' }

    return { value: { code: 0, signal: null } }
  } as never)
  on('model.fork', () => ({ value: { isAnswered: true, text: 'fix(mobile): wrap long steps\n\nCloses #317' } }) as never)
  on('prompt.submit', (_, e) => {
    sent.push(e.text)

    return { text: e.text } as never
  })
  on('tool.call', () => ({ result: '' }) as never)

  await $.command.run({ command: 'pr-watch' } as never)
  await $.tool.call({ tool: 'Bash', command: 'git status' } as never)

  const band = await $.ui.mount({
    plugin: 'kitt',
    surface: 'terminal',
    component: 'AbovePrompt',
    props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
  })

  expect(await band.find({ type: 'Button', text: /Push & open PR/ })).toBeDefined()

  await band.press({ key: 'push' })
  expect(ran).toContain('kitt check')
  expect(ran).toContain('git rebase origin/main')
  expect(ran).toContain('gh pr create --base main --head agent/feature --title fix(mobile): wrap long steps --body Closes #317')
  expect(ran.indexOf('kitt check')).toBeLessThan(ran.indexOf('git rebase origin/main'))
  expect(sent).toEqual([])

  // A repo without a kitt.toml has no checks a key could run: the PR is opened all the same.
  hasKitt = false
  await band.press({ key: 'push' })
  expect(ran.filter(one => one === 'kitt check')).toHaveLength(1)
  expect(ran.filter(one => one.startsWith('gh pr create'))).toHaveLength(2)
  expect(ran.some(one => one.includes('--draft'))).toBe(false)
  expect(sent).toEqual([])

  // [ship] draft = true: the same key opens a draft.
  isDraft = true
  await band.press({ key: 'push' })
  expect(ran.filter(one => one.startsWith('gh pr create') && one.endsWith(' --draft'))).toHaveLength(1)
  await band.unmount()
})

for (const surface of ['terminal', 'desktop'] as const) {
  test(`${surface}: the band shows the PR, uncommitted work and the rebase, each with its key`, async ($, on) => {
    const ran: string[] = []
    const sent: string[] = []
    let written = 'fix(mobile): wrap long steps'
    let hasAnswered = true

    on('process.run', (_, e) => {
      ran.push(e.argv.join(' '))

      return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, ...world(e.argv) } }
    })
    on('ui.toast', () => ({ value: undefined }) as never)
    on('model.fork', () =>
      ({ value: hasAnswered ? { isAnswered: true, text: written } : { isAnswered: false, reason: 'nothing-to-fork' } }) as never,
    )
    on('model.complete', () => ({ value: { isAnswered: true, text: 'docs: first words' } }) as never)
    on('fs.read', () => ({ value: 'Subjects are conventional commits.' }) as never)
    on('ui.open', () => ({ value: { isPlaced: true as const } }))
    on('ui.log', () => ({ value: undefined }) as never)
    on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
    on('ui.render', () => h('Box', {}) as never)
    on('prompt.submit', (_, e) => {
      sent.push(e.text)

      return { text: e.text } as never
    })
    on('tool.call', () => ({ result: '' }) as never)

    // A command going by is one of the moments the mod reads the branch again.
    await $.command.run({ command: 'pr-watch' } as never)
    await $.tool.call({ tool: 'Bash', command: 'git commit -m x' } as never)

    const band = await $.ui.mount({
      plugin: 'kitt',
      surface,
      component: 'AbovePrompt',
      props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
    })

    expect(await band.find({ type: 'Text', text: /PR #375/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /Long step descriptions/ })).toBeUndefined()
    expect(await band.find({ type: 'Text', text: /✗ .*checks failing/ })).toBeDefined()
    expect((await band.find({ type: 'Link', text: '#317' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/issues/317' })
    expect((await band.find({ type: 'Link', text: 'PR #375' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/pull/375' })
    expect(await band.find({ type: 'Text', text: /API — Tests › Run tests/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /test_service_db_usage/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /3 uncommitted/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /3 uncommitted, 1 not pushed/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /3 behind main/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /conflicts in 3 files/ })).toBeDefined()

    await band.press({ key: 'retry' })
    expect(ran).toContain('gh run rerun 11 --failed')

    // The message comes from a fork of the session; no turn is started for it.
    await band.press({ key: 'commit' })
    expect(ran).toContain('git commit -m fix(mobile): wrap long steps')
    expect(sent).toEqual([])

    // A session that has not answered yet has nothing to fork: a model on its own writes the message.
    hasAnswered = false
    await band.press({ key: 'commit' })
    expect(ran).toContain('git commit -m docs: first words')
    expect(sent).toEqual([])
    hasAnswered = true

    // A fork that finds something to decide stops the key: the band says so in one line, and nothing is sent.
    written = 'ASK: a.ts and c.ts are unrelated changes'
    await band.press({ key: 'commit' })
    expect(await band.find({ type: 'Text', text: /Commit failed/ })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /a\.ts and c\.ts are unrelated changes/ })).toBeDefined()
    expect(sent).toEqual([])

    // The pane keeps the reason whole, with the same two keys.
    const stop = await $.ui.mount({
      plugin: 'kitt',
      surface,
      component: 'Pane',
      requestId: 'pr-watch',
      props: { title: 'Commit failed', isFocused: true, bodyColumns: 80, placement: 'inline' } as never,
    })

    expect(await stop.find({ type: 'Text', text: 'a.ts and c.ts are unrelated changes' })).toBeDefined()
    expect(await stop.find({ type: 'Button', key: 'resolve' })).toBeDefined()
    await stop.unmount()

    // Cancel takes the line away and sends nothing.
    await band.press({ key: 'cancel' })
    expect(await band.find({ type: 'Text', text: /Commit failed/ })).toBeUndefined()
    expect(sent).toEqual([])

    // Resolve with Claude sends the key's own few words; the reason rides along unseen.
    await band.press({ key: 'commit' })
    await band.press({ key: 'resolve' })
    expect(sent).toEqual(['Commit my changes.'])
    expect(await band.find({ type: 'Text', text: /Commit failed/ })).toBeUndefined()

    await band.press({ key: 'rebase' })
    expect(sent.at(-1)).toBe('Rebase this branch onto main and push the branch.')

    await band.press({ key: 'hide-pr' })
    await band.press({ key: 'hide-rebase' })
    expect(await band.find({ type: 'Text', text: /API — Tests › Run tests/ })).toBeUndefined()
    expect(await band.find({ type: 'Link', text: 'PR #375' })).toBeDefined()
    expect(await band.find({ type: 'Text', text: /behind main/ })).toBeUndefined()
    expect(await band.find({ type: 'Text', text: /3 uncommitted/ })).toBeDefined()
    await band.unmount()

    const pane = await $.ui.mount({
      plugin: 'kitt',
      surface,
      component: 'Pane',
      requestId: 'pr-watch',
      props: { title: 'PR #375', isFocused: true, bodyColumns: 80, placement: 'inline' } as never,
    })

    expect(await pane.find({ type: 'Text', text: /1 skipped by path filter: Web/ })).toBeDefined()
    expect(await pane.find({ type: 'Text', text: /3 behind main/ })).toBeDefined()
    expect(await pane.find({ type: 'Text', text: /conflicts likely in a\.tsx, b\.py, c\.md/ })).toBeDefined()
    await pane.unmount()
  })
}

// --- The lane: what kitt knows to open ---------------------------------------

type Lane = { tracker: string; pulls?: string; ticket: { id: string; on: string; title?: string; state?: string; kind?: string; url?: string } | null; proof: Record<string, unknown> | null }

const LINEAR: Lane = {
  tracker: 'linear',
  pulls: 'https://linear.review/acme/app/pull/',
  ticket: { id: 'ENG-12', on: 'linear', title: 'Log in once', state: 'in progress', kind: 'progress', url: 'https://linear.app/acme/issue/ENG-12' },
  proof: { status: 'pass', stale: false, shots: 3, sheet: 2, sheet_old: true },
}
const GITHUB: Lane = {
  tracker: 'github',
  pulls: 'https://github.com/acme/app/pull/',
  ticket: { id: '#412', on: 'github', url: 'https://github.com/acme/app/issues/412' },
  proof: { status: 'fail', stale: false, shots: 3, sheet: 0, sheet_old: false },
}

/** Mounts the band in a world where kitt says `lane`; null is a repo kitt does not know. */
async function laneBand($: any, on: any, lane: Lane | null, base: typeof world = world) {
  const ran: string[] = []
  const toasts: string[] = []
  const opened: string[] = []

  on('process.run', (_: unknown, e: { argv: readonly string[] }) => {
    const line = e.argv.join(' ')
    const value = { exitCode: 0, stdout: '', stderr: '', isStdoutTruncated: false, isStderrTruncated: false }

    ran.push(line)
    if (e.argv[0] !== 'kitt') return { value: { ...value, ...base(e.argv) } }
    if (lane === null) return { value: { ...value, exitCode: 1, stderr: 'kitt: this directory is not in a registered repo' } }
    if (line === 'kitt status --json') return { value: { ...value, stdout: JSON.stringify({ v: 1, repo: 'r', lane: 'one', ...lane }) } }

    return { value: { ...value, stdout: `opened by ${line}\n` } }
  })
  on('ui.toast', (_: unknown, e: { text?: string; message?: string }) => {
    toasts.push(JSON.stringify(e))

    return { value: undefined } as never
  })
  on('ui.open', (_: unknown, e: { id: string }) => {
    opened.push(e.id)

    return { value: { isPlaced: true as const } }
  })
  on('ui.log', () => ({ value: undefined }) as never)
  on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
  on('ui.render', () => h('Box', {}) as never)
  on('tool.call', () => ({ result: '' }) as never)

  await $.command.run({ command: 'pr-watch' } as never)
  await $.tool.call({ tool: 'Bash', command: 'git status' } as never)

  const band = await $.ui.mount({
    plugin: 'kitt',
    surface: 'terminal',
    component: 'AbovePrompt',
    props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
  })

  return { band, ran, toasts, opened }
}

test('a Linear lane: ticket and PR are hyperlinks to Linear in one line, without the title', async ($, on) => {
  const { band, ran, toasts, opened } = await laneBand($, on, LINEAR)

  expect(await band.find({ type: 'Text', text: /Log in once|Long step/ })).toBeUndefined()
  // One status: with a PR it is the PR's, and the ticket's is gone.
  expect(await band.find({ type: 'Text', text: /in progress/ })).toBeUndefined()
  expect(await band.find({ type: 'Text', text: /✗ .*checks failing/ })).toBeDefined()
  expect((await band.find({ type: 'Button', key: 'proof' }))?.props).toMatchObject({ hotkey: 'v', label: 'proof ✓' })
  // Hyperlinks and no buttons: a button lights up under the pointer.
  expect((await band.find({ type: 'Link', text: 'ENG-12' }))?.props).toMatchObject({ href: 'https://linear.app/acme/issue/ENG-12' })
  expect((await band.find({ type: 'Link', text: 'PR #375' }))?.props).toMatchObject({ href: 'https://linear.review/acme/app/pull/375' })
  for (const key of ['ticket', 'pr']) expect(await band.find({ type: 'Button', key })).toBeUndefined()

  // The full view is one click away, what /pr-watch opens.
  const before = opened.length
  expect((await band.find({ type: 'Button', key: 'open' }))?.props).toMatchObject({ label: 'Open' })
  await band.press({ key: 'open' })
  expect(opened.slice(before)).toEqual(['pr-watch'])

  // Hiding takes the checks; the ticket and the PR stay.
  await band.press({ key: 'hide-pr' })
  expect(await band.find({ type: 'Button', key: 'hide-pr' })).toBeUndefined()
  expect(await band.find({ type: 'Link', text: 'PR #375' })).toBeDefined()

  await band.press({ key: 'proof' })
  expect(ran).toContain('kitt proof open')
  expect(toasts.join('\n')).toContain('opened by kitt proof open')
  await band.unmount()
})

test('a GitHub lane looks the same', async ($, on) => {
  const { band } = await laneBand($, on, GITHUB)

  expect(await band.find({ type: 'Text', text: /#412/ })).toBeDefined()
  expect((await band.find({ type: 'Button', key: 'proof' }))?.props).toMatchObject({ label: 'proof ✗' })
  expect((await band.find({ type: 'Link', text: '#412' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/issues/412' })
  expect((await band.find({ type: 'Link', text: 'PR #375' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/pull/375' })
  await band.unmount()
})

test('a lane whose PR the tracker has no ticket for says so, and names no other issue', async ($, on) => {
  const { band } = await laneBand($, on, { ...LINEAR, ticket: null, proof: null })

  expect(await band.find({ type: 'Text', text: /no ticket/ })).toBeDefined()
  expect(await band.find({ type: 'Text', text: /#317/ })).toBeUndefined()
  expect(await band.find({ type: 'Link', text: 'PR #375' })).toBeDefined()
  await band.unmount()
})

test('a kitt that names no pages yet: the ticket is plain text, the PR links to GitHub', async ($, on) => {
  const { band } = await laneBand($, on, { tracker: 'linear', ticket: { id: 'ENG-12', on: 'linear' }, proof: null })

  expect(await band.find({ type: 'Text', text: /ENG-12/ })).toBeDefined()
  expect(await band.find({ type: 'Link', text: 'ENG-12' })).toBeUndefined()
  expect((await band.find({ type: 'Link', text: 'PR #375' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/pull/375' })
  await band.unmount()
})

test('without kitt the PR and the issue it closes link to GitHub', async ($, on) => {
  const { band } = await laneBand($, on, null)

  expect(await band.find({ type: 'Button', key: 'proof' })).toBeUndefined()

  expect((await band.find({ type: 'Link', text: '#317' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/issues/317' })
  expect((await band.find({ type: 'Link', text: 'PR #375' }))?.props).toMatchObject({ href: 'https://github.com/acme/app/pull/375' })
  await band.unmount()
})

// Nothing uncommitted, unpushed or behind, and no PR.
const quiet = (argv: readonly string[]): { exitCode: number; stdout: string } => {
  const line = argv.join(' ')

  if (line.startsWith('gh pr view')) return { exitCode: 1, stdout: '' }
  if (line.startsWith('git rev-list --left-right')) return { exitCode: 0, stdout: '0\t0\n' }
  if (line.startsWith('git rev-list --count')) return { exitCode: 0, stdout: '0\n' }
  if (line.startsWith('git rev-parse')) return { exitCode: 0, stdout: 'd0d\n' }

  return clean(argv)
}

// The PR is merged and nothing came after it.
const merged = (argv: readonly string[]): { exitCode: number; stdout: string } =>
  argv.join(' ').startsWith('gh pr view --json')
    ? { exitCode: 0, stdout: JSON.stringify({ ...JSON.parse(world(argv).stdout), state: 'MERGED', headRefOid: 'd0d' }) }
    : quiet(argv)

test('a merged PR is said once, in the same line, with the key back to the default branch', async ($, on) => {
  const done = { ...LINEAR, proof: null, ticket: { ...LINEAR.ticket!, state: 'done', kind: 'done' } }
  const { band, ran } = await laneBand($, on, done, merged)

  // The number and the word are one text in one colour.
  expect((await band.find({ type: 'Text', text: /✓ .*merged/ }))?.props).toMatchObject({ color: 'magenta' })
  expect(await band.find({ type: 'Text', text: /done/ })).toBeUndefined()
  expect((await band.find({ type: 'Button', key: 'switch' }))?.props).toMatchObject({ hotkey: 'm', label: 'Switch to main' })
  for (const key of ['commit', 'push', 'rebase', 'retry']) expect(await band.find({ type: 'Button', key })).toBeUndefined()

  await band.press({ key: 'switch' })
  expect(ran).toContain('git switch main')
  await band.unmount()
})

test('a lane shows its ticket and proof without a PR', async ($, on) => {
  const { band } = await laneBand($, on, LINEAR, quiet)

  expect(await band.find({ type: 'Text', text: 'in progress' })).toBeDefined()
  expect(await band.find({ type: 'Button', key: 'proof' })).toBeDefined()
  expect(await band.find({ type: 'Link', text: /PR #/ })).toBeUndefined()
  await band.unmount()
})

test('a ticket alone is enough for the band, and /pr-watch has it too', async ($, on) => {
  const { band } = await laneBand($, on, { ...LINEAR, proof: null }, quiet)

  expect(await band.find({ type: 'Link', text: 'ENG-12' })).toBeDefined()
  expect(await band.find({ type: 'Link', text: /PR #/ })).toBeUndefined()
  await band.unmount()

  const pane = await $.ui.mount({
    plugin: 'kitt',
    surface: 'terminal',
    component: 'Pane',
    requestId: 'pr-watch',
    props: { title: 'pr-watch', isFocused: true, bodyColumns: 80, placement: 'inline' } as never,
  })

  expect(await pane.find({ type: 'Text', text: /ENG-12/ })).toBeDefined()
  expect(await pane.find({ type: 'Link', text: 'ENG-12' })).toBeDefined()
  await pane.unmount()
})

test('without a check that passed the band is not green', async ($, on) => {
  let rollup: unknown[] = []

  on('process.run', (_, e) => {
    const ran = clean(e.argv)
    const out = e.argv.join(' ').startsWith('gh pr view --json')
      ? { ...ran, stdout: JSON.stringify({ ...JSON.parse(ran.stdout), statusCheckRollup: rollup }) }
      : ran

    return { value: { stderr: '', isStdoutTruncated: false, isStderrTruncated: false, ...out } }
  })
  on('ui.open', () => ({ value: { isPlaced: true as const } }))
  on('ui.log', () => ({ value: undefined }) as never)
  on('ui.toast', () => ({ value: undefined }) as never)
  on('clock.now', () => ({ value: Date.parse('2026-10-03T20:05:00Z') }) as never)
  on('ui.render', () => h('Box', {}) as never)
  on('tool.call', () => ({ result: '' }) as never)

  for (const [checks, word] of [
    [[], /no checks yet/],
    [[ROLLUP[3]], /checks skipped/],
    [[ROLLUP[0]], /checks green/],
  ] as const) {
    rollup = [...checks]
    await $.command.run({ command: 'pr-watch' } as never)
    await $.tool.call({ tool: 'Bash', command: 'git status' } as never)

    const band = await $.ui.mount({
      plugin: 'kitt',
      surface: 'terminal',
      component: 'AbovePrompt',
      props: { hasSurvey: false, isWorking: false, maxRows: 12, bodyColumns: 120 } as never,
    })

    expect(await band.find({ type: 'Text', text: word })).toBeDefined()
    if (checks[0] !== ROLLUP[0]) expect(await band.find({ type: 'Text', text: /checks green/ })).toBeUndefined()
    await band.unmount()
  }
})
