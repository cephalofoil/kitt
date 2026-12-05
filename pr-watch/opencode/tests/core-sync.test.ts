import { expect, test } from 'bun:test'

import { drift } from '../../sync-core'

// Claude Code ships a rendered copy of the core. An edit to one that misses the other fails here.
test('claude/core is what core renders to', () => {
  expect(drift()).toEqual([])
})
