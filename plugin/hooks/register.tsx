import type { Register } from 'claude-code'

// Every rule lives in the use-profile program; this mod only asks, shows and passes choices on.
async function run($: any, args: string[], cwd?: string) {
  return $.process.run([await program($), ...args], cwd ? { cwd } : undefined)
}

// The program that started this session names itself; a session started without it falls back to where it is installed.
async function program($: any): Promise<string> {
  const own = await $.env.get('USE_PROFILE_BIN')
  if (own) return own
  return `${await $.env.get('HOME')}/.use-profile/bin/use-profile`
}

type Current = { profile: string; label: string; color: string; email: string; signedIn?: boolean }
type NewTabs = { folder: string; profile: string; label: string; why: string; loggedIn: boolean }
type Profile = { name: string; label: string }

const parse = <T,>(r: { exitCode: number; stdout: string }): T | null => {
  if (r.exitCode !== 0) return null
  try {
    return JSON.parse(r.stdout) as T
  } catch {
    return null
  }
}

// This tab's account (fixed when it started). `newTabs` is set only after a switch made in this tab, until new tabs match it again.
let current: Current | null = null
let newTabs: NewTabs | null = null

// Always redraws: a redraw asked while a VS Code tab is still opening can be lost, so the band would stay empty.
async function refresh($: any) {
  current = parse<Current>(await run($, ['current', '--json'])) ?? current
  if (newTabs !== null) {
    const now = parse<NewTabs>(await run($, ['use', '--json'], await $.session.root())) ?? newTabs
    newTabs = now.profile === current?.profile ? null : now
  }
  $.ui.invalidate('ui.render')
}

// VS Code maps these theme names to its own colours, but not for bold text, which then draws plain white.
const BOLD_SAFE: Record<string, string> = { merged: 'magenta', autoAccept: 'magenta', bashBorder: 'magenta', remember: 'suggestion', planMode: 'suggestion' }

const loginNote = (t: NewTabs) =>
  t.loggedIn ? '' : ` ${t.label} isn't logged in yet: the next new tab will ask you to sign in. Use the ${t.label} email and org.`

async function showStatus($: any, extra: string[]) {
  const r = await run($, ['status', ...extra], await $.session.root())
  return { text: '```\n' + (r.stdout + r.stderr).trim() + '\n```', isTextDisplayOnly: true as const }
}

export const register: Register = on => {

  on('session.start', async ($, e, next) => {
    current = parse<Current>(await run($, ['current', '--json']))
    $.ui.invalidate('ui.render')
    await $.command.register({
      name: 'use-profile',
      description: 'Switch the profile for new tabs in this folder',
      argumentHint: '[<profile>|default|list|add|folder|rename|color]',
    })
    await $.command.register({ name: 'use-profile-status', description: "This tab's profile: connectors and tool logins" })
    await $.command.register({ name: 'use-profile-status-all', description: 'Every profile: connectors and tool logins' })
    const started = await next(e)
    await refresh($)
    for (const ms of [1000, 3000, 8000]) $.clock.after(ms, () => void refresh($))
    $.clock.every(15000, () => void refresh($))
    return started
  })

  on('prompt.submit', async ($, e, next) => {
    void refresh($)
    return next(e)
  })

  on('command.run', { command: 'use-profile-status' }, async $ => showStatus($, []))
  on('command.run', { command: 'use-profile-status-all' }, async $ => showStatus($, ['all']))

  on('command.run', { command: 'use-profile' }, async ($, e) => {
    const cwd = await $.session.root()
    const args = ((e.args ?? '').match(/"[^"]*"|\S+/g) ?? []).map((a: string) => a.replace(/"/g, ''))
    const say = (text: string) => ({ text, isTextDisplayOnly: true as const })
    const thisTab = current ? `This tab: ${current.label}.` : ''

    if (args[0]?.toLowerCase() === 'status') return showStatus($, args.slice(1))

    const [verb, ...rest] = args
    if (verb === 'login' && rest[0]?.toLowerCase() === 'claude') return say('Open a new tab on that profile and sign in there. Or in a terminal, run: use-profile login claude')
    if (verb === 'login' || verb === 'logout') return say(`Keys never go through the chat. In a terminal, run: use-profile ${args.join(' ')}`)
    if (['install', 'uninstall', 'update', 'remove', 'doctor', 'find', 'guide'].includes(verb)) return say(`Run this one in a terminal: use-profile ${args.join(' ')}`)
    if (['add', 'folder', 'color', 'rename', 'list'].includes(verb)) {
      const r = await run($, [verb, ...rest], cwd)
      await refresh($)
      const said = (r.stdout + r.stderr).trim()
      return say(verb === 'list' ? '```\n' + said + '\n```' : said)
    }

    let choice = args[0]?.toLowerCase() ?? ''
    if (choice === '') {
      const profiles = parse<Profile[]>(await run($, ['profiles', '--json'])) ?? []
      if (profiles.length === 1) return say(`${thisTab} It is your only profile. To create another: /use-profile add work`.trim())
      const now = parse<NewTabs>(await run($, ['use', '--json'], cwd))
      const where = now ? `New tabs in ${now.folder}: ${now.label} (${now.why}).` : ''
      if (profiles.length > 3) {
        return say(`${thisTab} ${where} Type /use-profile <${profiles.map(p => p.name).join('|')}|default>.`.trim())
      }
      const byLabel: Record<string, string> = Object.fromEntries(profiles.map(p => [p.label, p.name]))
      byLabel.Default = 'default'
      try {
        const picked = await $.ui.ask(`${thisTab} ${where} Switch new tabs to?`.trim(), {
          options: Object.keys(byLabel),
          header: 'Profile',
        })
        choice = byLabel[picked] ?? picked.trim() // Claude adds "Other", where people type anything
        if (choice === '') return say('No change.')
      } catch {
        return say('No change.')
      }
    }

    const done = await run($, ['use', choice, '--json'], cwd)
    const after = parse<NewTabs>(done)
    if (!after) return say(((done.stdout ?? '') + (done.stderr ?? '')).trim().replace(': use-profile add ', ': /use-profile add '))
    newTabs = after.profile === current?.profile ? null : after
    $.ui.invalidate('ui.render')
    const stays = current ? ` This tab stays on ${current.label}.` : ''
    return say(`New tabs in ${after.folder}: ${after.label} (${after.why}).${stays}${loginNote(after)}`)
  })

  on('ui.render', { component: 'AbovePrompt' }, ($, e, next) => {
    if (current === null) return next(e)
    const { Box, Text } = $.ui.resolve(e)
    const signedOut = current.email !== '' && current.signedIn === false
    const color = current.email === '' || signedOut ? 'warning' : BOLD_SAFE[current.color] ?? current.color
    return (
      <Box gap="sm">
        <Text color={color} weight="bold">{current.label}</Text>
        <Text>{current.email || 'not logged in'}</Text>
        {signedOut ? <Text color="warning">· signed out, sign in to continue</Text> : null}
        {newTabs !== null ? <Text color="warning">· new tabs: {newTabs.label}</Text> : null}
      </Box>
    )
  })
}
