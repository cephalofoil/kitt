import { expect, test } from 'bun:test'

import { overall } from '../../core/parse'
import type { PrWatchCheckState, PrWatchSnapshot } from '../../types'

const pr = (states: PrWatchCheckState[], state = 'OPEN') =>
  ({ state, checks: states.map((one, i) => ({ name: `c${i}`, state: one, seconds: null, runId: null, jobId: null })) }) as unknown as PrWatchSnapshot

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
