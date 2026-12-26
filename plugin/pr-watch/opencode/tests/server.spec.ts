import { afterEach, expect, mock, test } from 'bun:test'

let answer: { exitCode: number; stdout: string; stderr: string } | null = null
const ran: string[] = []

mock.module('../host', () => ({
  TOOL: { commit: 'c', push: 'p', rebase: 'r' },
  runIn: () => async (argv: readonly string[]) => {
    ran.push(argv.join(' '))

    return answer
  },
}))

const { default: plugin } = await import('../server')

afterEach(() => {
  ran.length = 0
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
  answer = { exitCode: 0, stdout: 'run `kitt rules`\n', stderr: '' }

  expect(await systemOf(2)).toEqual(['base', 'run `kitt rules`'])
  expect(ran).toEqual(['kitt rules --hint'])
})

test('without rules the system prompt stays as it is', async () => {
  answer = { exitCode: 0, stdout: '', stderr: '' }

  expect(await systemOf(1)).toEqual(['base'])
})
