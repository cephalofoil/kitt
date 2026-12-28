import { expect, test } from 'bun:test'

import { overall, parseChecks } from '../../core/parse'
import type { PrWatchCheckState, PrWatchSnapshot } from '../../types'

const pr = (states: PrWatchCheckState[], state = 'OPEN') =>
  ({ state, checks: states.map((one, i) => ({ name: `c${i}`, state: one, seconds: null, runId: null, jobId: null })) }) as unknown as PrWatchSnapshot

test('only the newest run of a check counts', () => {
  const run = (workflowName: string, conclusion: string, startedAt?: string) =>
    ({ __typename: 'CheckRun', workflowName, name: 'test', status: conclusion === '' ? 'QUEUED' : 'COMPLETED', conclusion, startedAt })
  const states = (...runs: ReturnType<typeof run>[]) => parseChecks(runs, 0).map(check => check.state)
  const early = '2026-12-28T01:51:27Z'
  const late = '2026-12-28T01:51:49Z'

  expect(states(run('A', 'CANCELLED', early), run('A', 'SUCCESS', late))).toEqual(['pass'])
  expect(states(run('A', 'SUCCESS', late), run('A', 'CANCELLED', early))).toEqual(['pass'])
  expect(states(run('A', 'SUCCESS', early), run('A', 'CANCELLED', late))).toEqual(['fail'])
  expect(states(run('A', 'FAILURE', early), run('A', '', '0001-01-01T00:00:00Z'))).toEqual(['queued'])
  // The same job name in two workflows: two checks.
  expect(states(run('A', 'FAILURE', early), run('B', 'SUCCESS', late))).toEqual(['fail', 'pass'])
})

test('green needs a check that passed', () => {
  expect(overall(pr([]))).toBe('none')
  expect(overall(pr(['skipped', 'skipped']))).toBe('skipped')
  expect(overall(pr(['pass']))).toBe('green')
  expect(overall(pr(['pass', 'skipped']))).toBe('green')
  expect(overall(pr(['skipped', 'queued']))).toBe('running')
  expect(overall(pr(['pass', 'running', 'fail']))).toBe('failed')
  expect(overall(pr([], 'MERGED'))).toBe('merged')
  expect(overall(pr([], 'CLOSED'))).toBe('closed')
})
