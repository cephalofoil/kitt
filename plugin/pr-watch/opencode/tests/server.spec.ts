import { afterEach, beforeEach, expect, type Mock, spyOn, test } from 'bun:test'

import plugin from '../server'

// Only the program is faked, and put back after each test: a mocked module
// would stay for the other test files, whichever of them runs next.
let answer = { exitCode: 0, stdout: '' }
let spawn: Mock<typeof Bun.spawn>

beforeEach(() => {
  spawn = spyOn(Bun, 'spawn').mockImplementation((() => ({
    stdout: new Response(answer.stdout).body,
    stderr: new Response('').body,
    exited: Promise.resolve(answer.exitCode),
  })) as never)
})

afterEach(() => {
  spawn.mockRestore()
})

async function systemOf(times: number): Promise<string[]> {
  const hooks = await plugin.server({ directory: '.' } as never)
  let system: string[] = []

  for (let i = 0; i < times; i++) {
    system = ['base']
    await hooks['experimental.chat.system.transform']?.({} as never, { system })
  }

  return system
}

test("the repo's rules for a lane are in the system prompt, asked for once", async () => {
  answer = { exitCode: 0, stdout: 'run `kitt rules`\n' }

  expect(await systemOf(2)).toEqual(['base', 'run `kitt rules`'])
  expect(spawn.mock.calls.map(([argv]) => argv as unknown)).toEqual([['kitt', 'rules', '--hint']])
})

test('without rules the system prompt stays as it is', async () => {
  answer = { exitCode: 0, stdout: '' }

  expect(await systemOf(1)).toEqual(['base'])
})
