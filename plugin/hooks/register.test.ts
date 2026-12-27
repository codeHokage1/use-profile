import { expect, mock, test } from 'claude-code/testing'

const CLIENTS = '/Users/sam/code/Clients'
const PROFILES = [
  { name: 'personal', label: 'Personal' },
  { name: 'acme', label: 'Acme' },
  { name: 'studio', label: 'Studio' },
]
const LABELS: Record<string, string> = { personal: 'Personal', acme: 'Acme', studio: 'Studio' }

// Stands in for the use-profile script. `state.newTabs` is what new tabs in Clients get.
type Tabs = { newTabs: string; why: string; color?: string; signedIn?: boolean }

let env: Record<string, string> = { HOME: '/Users/me' }
let programs: string[] = []

function fakeScript(on: any, ran: string[][], state: Tabs = { newTabs: 'acme', why: 'default' }, profiles = PROFILES, realClock = false) {
  on('session.root', () => ({ value: CLIENTS }))
  if (!realClock) {
    on('clock.every', () => ({ value: undefined }))
    on('clock.after', () => ({ value: undefined }))
  }
  on('command.register', (_: any, e: any) => ({ value: { command: e.name } }))
  on('env.get', (_: any, e: any) => ({ value: env[e.name] }))
  on('process.run', (_: any, e: any) => {
    programs.push(e.argv[0])
    const args: string[] = e.argv.slice(1).filter((a: string) => a !== '--json')
    const ok = (stdout: string) => ({ value: { exitCode: 0, stdout, stderr: '' } })
    const tabs = () => ok(JSON.stringify({ folder: 'Clients', profile: state.newTabs, label: LABELS[state.newTabs] ?? state.newTabs,
      why: state.why, loggedIn: state.newTabs !== 'studio' }))
    if (args[0] === 'current') return ok(JSON.stringify({ profile: 'acme', label: 'Acme', color: state.color ?? 'suggestion', email: 'sam@acme.test', signedIn: state.signedIn ?? true }))
    if (args[0] === 'profiles') return ok(JSON.stringify(profiles))
    if (args[0] === 'use' && args.length === 1) return tabs()
    ran.push(args)
    expect(e.init?.cwd).toBe(CLIENTS)
    if (args[0] === 'status') return ok('Acme  (sam@acme.test, org Acme)\n')
    if (['add', 'folder', 'color'].includes(args[0])) return ok(`did ${args.join('|')}\n`)
    const want = args[1] ?? ''
    if (![...profiles.map(p => p.name), 'default'].includes(want)) {
      return { value: { exitCode: 1, stdout: '', stderr: 'Usage: use-profile [personal|acme|studio|default]\n' } }
    }
    state.newTabs = want === 'default' ? 'acme' : want
    state.why = want === 'default' ? 'default' : 'switched'
    return tabs()
  })
}

async function start($: any, on: any) {
  on('session.start', (_: any, e: any) => ({ cwd: e.cwd }))
  await $.session.start({ source: 'startup', cwd: CLIENTS } as any)
}

function answerPicker(on: any, label: string, seen: { question?: string; options?: string[] }) {
  on('tool.call', { tool: 'AskUserQuestion' }, (_: any, e: any) => {
    const q = e.questions[0]
    seen.question = q.question
    seen.options = q.options.map((o: any) => o.label)
    return { result: { questions: e.questions, answers: { [q.question]: label } } }
  })
}

test('typed choice switches new tabs, says this tab stays, and warns about a missing login', async ($, on) => {
  const ran: string[][] = []
  fakeScript(on, ran)
  await start($, on)
  const out = await $.command.run({ command: 'use-profile', args: 'Studio' } as any)
  expect(ran).toEqual([['use', 'studio']])
  expect(out.text).toBe("New tabs in Clients: Studio (switched). This tab stays on Acme. Studio isn't logged in yet: the next new tab will ask you to sign in. Use the Studio email and org.")
  expect(out.isTextDisplayOnly).toBe(true)
})

test('picker names this tab and new tabs, offers every profile plus Default', async ($, on) => {
  const ran: string[][] = []
  const seen: { question?: string; options?: string[] } = {}
  fakeScript(on, ran, { newTabs: 'studio', why: 'switched' })
  answerPicker(on, 'Default', seen)
  await start($, on)
  const out = await $.command.run({ command: 'use-profile' } as any)
  expect(seen.question).toBe('This tab: Acme. New tabs in Clients: Studio (switched). Switch new tabs to?')
  expect(seen.options).toEqual(['Personal', 'Acme', 'Studio', 'Default'])
  expect(ran).toEqual([['use', 'default']])
  expect(out.text).toBe('New tabs in Clients: Acme (default). This tab stays on Acme.')
})

test('more than three profiles asks to type the name instead', async ($, on) => {
  fakeScript(on, [], undefined, [...PROFILES, { name: 'clients', label: 'Clients' }])
  const out = await $.command.run({ command: 'use-profile' } as any)
  expect(out.text).toContain('Type /use-profile <personal|acme|studio|clients|default>.')
})

test('a typo changes nothing and says how to use it', async ($, on) => {
  fakeScript(on, [])
  const out = await $.command.run({ command: 'use-profile', args: 'persnal' } as any)
  expect(out.text).toBe('Usage: use-profile [personal|acme|studio|default]')
})

test('status shows the script output, for the person only', async ($, on) => {
  const ran: string[][] = []
  fakeScript(on, ran)
  const out = await $.command.run({ command: 'use-profile', args: 'status all' } as any)
  expect(ran).toEqual([['status', 'all']])
  expect(out.text).toContain('Acme  (sam@acme.test')
  expect(out.isTextDisplayOnly).toBe(true)
})

test('band shows this tab, and new tabs only when they differ', async ($, on) => {
  fakeScript(on, [])
  await start($, on)
  for (const surface of ['terminal', 'vscode'] as const) {
    const ui = await $.ui.mount({ plugin: 'use-profile', surface, component: 'AbovePrompt', props: {} as any })
    expect(await ui.find({ type: 'Text', text: 'Acme' })).toBeDefined()
    expect(await ui.find({ type: 'Text', text: 'sam@acme.test' })).toBeDefined()
    expect(await ui.find({ type: 'Text', text: '· new tabs: Studio' })).toBeUndefined()
    await ui.unmount()
  }
  await $.command.run({ command: 'use-profile', args: 'studio' } as any)
  const ui = await $.ui.mount({ plugin: 'use-profile', surface: 'vscode', component: 'AbovePrompt', props: {} as any })
  expect(await ui.find({ type: 'Text', text: '· new tabs: Studio' })).toBeDefined()
  await ui.unmount()
})

test('asks for a redraw at start and on every check, even when nothing changed', async ($, on) => {
  fakeScript(on, [], undefined, undefined, true)
  const clock = mock.clock(on)
  let redraws = 0
  on('ui.invalidate', () => (redraws++, { value: undefined }))
  await start($, on)
  expect(redraws).toBeGreaterThanOrEqual(2)
  await clock.advance(8000)
  const early = redraws
  await clock.advance(15000)
  expect(redraws).toBeGreaterThan(early)
})

test('purple profile name stays purple in bold, where VS Code skips its own colour alias', async ($, on) => {
  fakeScript(on, [], { newTabs: 'acme', why: 'default', color: 'merged' })
  await start($, on)
  for (const surface of ['terminal', 'vscode'] as const) {
    const ui = await $.ui.mount({ plugin: 'use-profile', surface, component: 'AbovePrompt', props: {} as any })
    const name: any = await ui.find({ type: 'Text', text: 'Acme' })
    expect(name?.props?.color).toBe('magenta')
    await ui.unmount()
  }
})

test('the two status commands show this tab and every profile', async ($, on) => {
  const ran: string[][] = []
  fakeScript(on, ran)
  await start($, on)
  const one = await $.command.run({ command: 'use-profile-status', args: '' } as any)
  const all = await $.command.run({ command: 'use-profile-status-all', args: '' } as any)
  expect(ran).toEqual([['status'], ['status', 'all']])
  expect(one.text).toContain('Acme')
  expect(all.isTextDisplayOnly).toBe(true)
})

const bandText = async ($: any, text: string) => {
  const ui = await $.ui.mount({ plugin: 'use-profile', surface: 'vscode', component: 'AbovePrompt', props: {} as any })
  const found = await ui.find({ type: 'Text', text })
  await ui.unmount()
  return found !== undefined
}

test('a switch made in another tab does not show here, and the note goes once new tabs match again', async ($, on) => {
  const state: Tabs = { newTabs: 'studio', why: 'switched' }
  fakeScript(on, [], state, undefined, true)
  const clock = mock.clock(on)
  await start($, on)
  await clock.advance(15000)
  expect(await bandText($, '· new tabs: Studio')).toBe(false)
  await $.command.run({ command: 'use-profile', args: 'studio' } as any)
  expect(await bandText($, '· new tabs: Studio')).toBe(true)
  state.newTabs = 'acme'
  await clock.advance(15000)
  expect(await bandText($, '· new tabs: Studio')).toBe(false)
  state.newTabs = 'studio'
  await clock.advance(15000)
  expect(await bandText($, '· new tabs: Studio')).toBe(false)
})

test('band warns when the account is signed out, and clears after signing in', async ($, on) => {
  const state: Tabs = { newTabs: 'acme', why: 'default', signedIn: false }
  fakeScript(on, [], state, undefined, true)
  const clock = mock.clock(on)
  await start($, on)
  expect(await bandText($, '· signed out, sign in to continue')).toBe(true)
  state.signedIn = true
  await clock.advance(15000)
  expect(await bandText($, '· signed out, sign in to continue')).toBe(false)
  expect(await bandText($, 'sam@acme.test')).toBe(true)
})

test('finds the program on Mac and Windows, and prefers the one that started this session', async ($, on) => {
  fakeScript(on, [], undefined, undefined, true)
  mock.clock(on) // holds the band's own checks still
  await start($, on)
  const cases: Array<[Record<string, string>, string]> = [
    [{ HOME: '/Users/me' }, '/Users/me/.use-profile/bin/use-profile'],
    [{ USERPROFILE: 'C:\\Users\\me' }, 'C:\\Users\\me\\.use-profile\\bin\\use-profile.exe'],
    [{ HOME: '/Users/me', USE_PROFILE_BIN: '/opt/pm' }, '/opt/pm'],
  ]
  for (const [vars, want] of cases) {
    env = vars
    programs = []
    await $.command.run({ command: 'use-profile-status', args: '' } as any)
    expect(programs).toEqual([want])
  }
  env = { HOME: '/Users/me' }
})

test('add, folder and color run in this folder; keys and removals are sent to a terminal', async ($, on) => {
  const ran: string[][] = []
  fakeScript(on, ran)
  await start($, on)
  const type = async (args: string) => (await $.command.run({ command: 'use-profile', args } as any)).text
  expect(await type('add "Side Project" --color cyan')).toBe('did add|Side Project|--color|cyan')
  expect(await type('folder acme')).toBe('did folder|acme')
  expect(await type('color acme purple')).toBe('did color|acme|purple')
  expect(ran.length).toBe(3)
  expect(await type('login github')).toBe('Keys never go through the chat. In a terminal, run: use-profile login github')
  expect(await type('remove acme --delete')).toBe('Run this one in a terminal: use-profile remove acme --delete')
  expect(ran.length).toBe(3)
})
