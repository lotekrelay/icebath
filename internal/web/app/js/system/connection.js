// Connection: how this browser reached the server, the web client and the browsers signed in to it, how other computers reach the server, what
// keeps it running, and what belongs to the terminal alone.

import { each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { clock } from '../core/settled.js'
import { MachineService } from '../gen/machine.js'
import { ServerService } from '../gen/server.js'
import { ShellPathService } from '../gen/shellpath.js'
import { SignIn, State, WebappService } from '../gen/webapp.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { signOut } from '../link/server.js'
import { settingsForm } from '../settingsform/form.js'
import { webapp } from '../shell/arrival.js'
import { settingLink } from '../shell/nav.js'
import { agent } from '../shell/windows.js'
import { toggle } from '../ui/fields.js'
import { moment, number, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, copyButton, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { block, frame, inRow, once, reveal, sheet, since, terminalWay, thisBrowser, views } from './common.js'
import { servicePart } from './daemon.js'
import { savedPart } from './saved.js'

/** @typedef {import('../gen/webapp.js').Browser} Browser */

export const CONNECTION = ['server', 'webapp']
const watched = once(() => webapp())
/** @type {Record<string, import('./common.js').Mark>} */
const states = { good: 'ok', warn: 'warn', bad: 'fail', note: 'on' }

/** @param {import('../shell/registry.js').Visit} visit */
export const connectionPage = (visit) => frame({
  title: 'Connection',
  main: views('Connection', visit, () => [
    { value: 'here', title: 'This browser', view: herePart },
    { value: 'web', title: 'Web client', count: () => watched().value?.browsers.length || null, view: webPart },
    { value: 'share', title: 'Other computers', view: sharePart },
    { value: 'saved', title: 'Another server', view: savedPart },
    { value: 'service', title: 'Background service', view: servicePart },
    { value: 'terminal', title: 'The terminal\'s own', view: terminalPart },
    { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
  ]),
})

/** Where a slash command of the server leads. @param {string} argument @param {string} target */
export const openConnection = (argument, target) => ({ more: { tab: /** @type {Record<string, string>} */ ({ service: 'service', path: 'terminal', webapp: 'web', server: argument.startsWith('link') ? 'share' : argument ? 'saved' : '' })[target] ?? '' } })

/** How this browser got here. */
function herePart() {
  const mine = thisBrowser()
  const busy = load(() => ServerService.Busy({}), { every: 5000, name: 'What the server works on' })
  const machine = load(() => MachineService.Facts({}), { name: 'The computer of the server' })
  const now = clock(1000)
  const plain = () => location.protocol === 'http:' && !['localhost', '127.0.0.1', '[::1]'].includes(location.hostname)
  const gpu = (/** @type {import('../gen/machine.js').FactsResponse} */ m) => ({ nvidia: 'NVIDIA', amd: 'AMD', intel: 'Intel', apple_silicon: 'Apple silicon', none: 'none' })[m.machine?.gpuClass ?? ''] ?? ''
  return sheet(
    h('div.sys-route', { role: 'group', 'aria-label': 'The way from this browser to the server' },
      h('div', h('span.muted', 'This browser'), h('b', agent(navigator.userAgent)), h('span.help', () => { const b = mine(); return b ? (b.signIn === SignIn.LINK ? `Opened from the terminal, ${b.signedIn ? moment(b.signedIn) : ''}` : `Signed in with the password from ${b.from}`) : '' })),
      h('i.cut.ice'), h('div', h('span.muted', 'The way'), h('b', location.host), h('span.help', () => (plain() ? 'Plain HTTP over the network' : location.protocol === 'https:' ? 'HTTPS' : 'Inside this computer'))),
      h('i.cut.ice'), h('div', h('span.muted', 'The server'), h('b', () => here.hello.value?.health?.address || 'no address of its own'), h('span.help', () => { const at = here.hello.value?.health?.since; return at ? `Up for ${span(now.value - at.getTime())}` : '' }))),
    when(plain, () => note('warn', 'What this browser sends, the password included, can be read on the network between it and the server. Put a proxy with HTTPS in front of the server, or use an SSH tunnel.')),
    when(() => mine()?.signIn === SignIn.PASSWORD, () => note('', 'The server treats a browser that signed in with the password as another computer, wherever it is. Worktrees, the background service, memory dumps, updates and a few more need a browser opened from the terminal with ', h('code', 'Alt+K'), '.')),
    block('What this browser may do', button({ title: 'Sign out this browser', run: () => signOut() }, { small: true }), when(() => !!mine()?.note, () => h('p.prose.pad', () => mine()?.note)), facts([
      ['Profiles', () => (mine()?.everyProfile ? 'every profile' : `only ${mine()?.profile ?? here.profile.value}`)], ['Counts as', () => (mine()?.signIn === SignIn.LINK ? 'the server\'s own computer' : 'another computer')], ['Signed in until', () => moment(mine()?.expires)], ['This window', h('code', here.window.slice(0, 8))]])),
    block('What the server works on', null, show(busy, (b) => [h('p.prose.pad', () => b().summary || 'Nothing. It can be stopped or left without cutting anything off.'),
      when(() => b().workingSessions + b().waitingSessions + b().runningSubagents > 0, () => facts([['Working', () => number(b().workingSessions)], ['Waiting for a person', () => number(b().waitingSessions)], ['Subagents', () => number(b().runningSubagents)]])),
      when(() => !!b().profileBusy, () => h('p.help.pad', () => b().profileBusy))], { what: 'What the server works on' })),
    block('The computer it runs on', null, show(machine, (m) => facts([['System', () => [m().machine?.osFamily, m().machine?.osRelease].filter(Boolean).join(' ')], ['Processor', () => m().machine?.cpuModel || m().machine?.vendor || 'not measured'], ['Architecture', () => m().machine?.nativeArch ?? ''],
      ['Memory', () => (m().machine?.ramGb ? `${number(m().machine?.ramGb ?? 0)} GB` : 'not measured')], ['Graphics', () => gpu(m()) || 'not known'], ['Runs in', () => (m().machine?.wsl ? 'Windows Subsystem for Linux' : m().machine?.container ? 'a container' : 'the system itself')], ['Language', () => m().locale || 'none set']]), { what: 'The computer of the server' })))
}

/** The web client: on or off, and who is signed in to it. */
function webPart() {
  const state = watched()
  const turn = act('Change the web client', (/** @type {boolean} */ on) => WebappService.Turn({ on }), (a) => did(a.note), { confirm: (on) => (on
    ? { title: 'Keep the web client on?', text: 'It then stays on with the server. Whoever has the server\'s password can sign in from any computer that reaches the server, and may do what you may.', yes: 'Keep it on', danger: true }
    : { title: 'Turn the web client off?', text: 'Every browser is signed out at once, this one included. What the server works on goes on.', yes: 'Turn it off', danger: true, body: () => h('ul.sys-plain', (state.peek()?.browsers ?? []).map((b) => h('li', h('b', nameOf(b)), h('span', b.current ? 'this browser' : `from ${b.from}`)))) }) })
  const out = act('Sign the browser out', (/** @type {Browser} */ b) => WebappService.SignOut({ id: b.id }), (a, b) => (a.signedOut ? did(`${nameOf(b)} is signed out.`) : nothing('It was signed out already.')), {
    confirm: (b) => ({ title: `Sign out ${nameOf(b)}?`, text: `It signed in from ${b.from}, ${moment(b.signedIn)}. ${b.note}\n\nWhat it shows closes at once, and it has to sign in again. What the server works on goes on.`, yes: 'Sign it out', danger: true }) })
  const all = act('Sign every browser out', () => WebappService.SignOut({ all: true }), (a) => did(`${number(a.signedOut)} browsers are signed out.`), {
    confirm: () => ({ title: 'Sign every browser out?', text: 'All of these, this one included. Each has to sign in again.', yes: 'Sign them all out', danger: true, body: () => h('ul.sys-plain', (state.peek()?.browsers ?? []).map((b) => h('li', h('b', nameOf(b)), h('span', b.current ? 'this browser' : `from ${b.from}`)))) }) })
  const link = signal('')
  const invite = act('Make a link', () => WebappService.Launch({}), (a) => { link.value = a.url; return did() })
  const signOutOf = (/** @type {Browser} */ b) => { if (b.current) signOut(); else out.run(b) }
  return sheet(show(state, (s) => [
    block('The web client', toggle({ label: 'Keep the web client on', on: () => s().state === State.ON, run: (on) => { turn.run(on) }, disabled: () => turn.pending.value || !s().available }),
      h('p.prose.pad', () => (s().state === State.ON ? 'It stays on with the server.' : s().state === State.SESSION ? `It is on for this visit. It turns off once the terminal that opened it has closed and no browser did anything for ${span(s().idleSeconds * 1000)}.` : 'It is off.')),
      outcome(turn), when(() => !!s().problem, () => note('need', () => s().problem)),
      facts([['On the server\'s computer', () => (s().address ? h('span.row', h('code', s().address), copyButton(() => s().address)) : 'It listens on no address')], ['From another computer', () => (s().remoteAddress ? h('span.row', h('code', s().remoteAddress), copyButton(() => s().remoteAddress)) : 'not reachable')]]),
      when(() => !!s().remoteProblem, () => h('p.help.pad', () => s().remoteProblem))),
    block('Browsers signed in', [button({ title: 'Open in another browser', key: 'n', run: () => { invite.run() } }, { small: true, action: invite }), button({ title: 'Sign them all out', key: 'X', run: () => { all.run() } }, { small: true, kind: 'no', action: all })],
      outcome(out), outcome(all), outcome(invite), terminalWay([invite], 'Another browser can also sign in with the password at the address above.'),
      when(() => !!link.value, () => h('div.pad', h('p.help', 'Open this in the other browser, on the server\'s computer. It signs in one browser, within a minute.'), h('div.sys-secret', h('code', link), copyButton(() => link.value)))),
      table({ label: 'Browsers', items: () => s().browsers, key: (b) => b.id, commands: (b) => [{ title: 'Sign it out', key: 'Delete', danger: true, run: () => signOutOf(b) }], columns: [
        { title: 'Browser', class: 'name', cell: (b) => [() => agent(b().userAgent), when(() => !!b().userAgent, () => h('div.help.sys-ua', { title: () => b().userAgent }, () => reveal(b().userAgent)))] },
        { title: 'State', cell: (b) => st(() => (b().current ? 'on' : b().connected ? 'ok' : 'off'), () => (b().current ? 'this one' : b().connected ? 'open' : 'not open')) },
        { title: 'Signed in', wide: true, cell: (b) => [() => moment(b().signedIn), h('div.help.sys-note', () => [b().note, b().window ? 'You opened it from this window.' : ''].filter(Boolean).join(' '))] }, { title: 'From', wide: true, cell: (b) => () => b().from },
        { title: 'Profile', wide: true, cell: (b) => () => (b().everyProfile ? 'every one' : b().profile) }, { title: 'Last active', right: true, wide: true, cell: (b) => since(() => b().lastActive) },
        { title: '', right: true, cell: (b) => inRow(button({ title: 'Sign out', key: 'Delete', run: () => signOutOf(b()) }, { small: true, kind: 'no', action: out, register: false })) }],
      empty: () => empty('No browser is signed in', 'A browser signs in with a link from the terminal, or with the password.') })),
  ], { what: 'The web client' }))
}
/** @param {Browser} b */
const nameOf = (b) => agent(b.userAgent)

/** How another computer reaches this server. */
function sharePart() {
  const link = load(() => ServerService.Link({}), { name: 'The connection link' })
  const shown = signal(false)
  const masked = (/** @type {import('../gen/server.js').LinkResponse} */ l) => (l.password ? l.url.replace(encodeURIComponent(l.password), '••••••••').replace(l.password, '••••••••') : l.url)
  return sheet(block('The connection link', button({ title: 'Look again', run: () => link.reload() }, { small: true }), show(link, (l) => when(() => !l().problem, () => [
    h('p.prose.pad', 'Another icebath takes this whole, as the server it uses. It carries the server\'s password, which reaches every profile, so give it only to your own computers.'),
    h('div.pad', h('div.sys-secret', h('code', () => (shown.value ? l().url : masked(l()))), button({ title: 'Show', run: () => { shown.value = !shown.peek() } }, { small: true, kind: 'ghost', label: () => (shown.value ? 'Hide' : 'Show') }), copyButton(() => l().url))),
    facts([['Address', h('code', () => l().address)], ['Password', () => (l().hasPassword ? h('span.row', h('code', () => (shown.value ? l().password : '••••••••')), copyButton(() => l().password)) : 'none')]]),
    h('p.help.pad', 'In a terminal on the other computer: ', h('code', '/server connect'), ' and then the link. In a browser there: the address with ', h('code', '/webapp/'), ', and the password.')],
  () => empty('No other computer reaches this server', () => l().problem, settingLink('server.address') ? h('a.btn', { href: settingLink('server.address') }, 'Open the address in the settings') : null)), { what: 'The connection link' })))
}

/** What concerns the computer of the terminal, which a browser neither has nor changes. */
function terminalPart() {
  const report = load(() => ShellPathService.Report({}), { name: 'How shells find icebath' })
  const groups = () => [...new Set(report.value?.items.map((i) => i.group) ?? [])]
  return sheet(
    h('div.pad', note('', 'These belong to the computer the terminal runs on. The terminal changes them, and this page shows what the server knows of them.')),
    block('How shells find icebath', button({ title: 'Look again', run: () => report.reload() }, { small: true }), h('p.help.pad', 'To repair it, open ', h('b', 'System, Connection'), ' in the terminal on the server\'s computer, or run ', h('code', '/path'), ' there.'),
      show(report, (r) => [when(() => !!r().settling, () => h('p.pad', st('run', () => `The server is still ${r().settling}`))),
        each(groups, (_, i) => i, (g) => h('section.sys-part', h('h3', () => g.value), h('div.sys-lines', each(() => r().items.filter((i) => i.group === g.value), (i) => i.key, (i) => h('div.sys-line', h('span.k', () => i.value.title), h('div.v', st(() => states[i.value.state] ?? 'off', () => reveal(i.value.value)),
          when(() => ['warn', 'bad'].includes(i.value.state), () => h('p.help', () => i.value.detail)), when(() => !!i.value.fix, () => h('p.help', () => i.value.fix)))))))),
        when(() => !!r().running, () => h('p.help.pad', () => r().running))], { what: 'How shells find icebath' })),
    block('The agent on your own computer', null, h('p.prose.pad', 'A terminal that works on a server elsewhere can let that server\'s agent run commands on the terminal\'s computer: never, after asking, or always. The choice stays on that computer, and no server and no browser can set it. It is in ', h('b', 'System, Connection'), ' of the terminal.')))
}
