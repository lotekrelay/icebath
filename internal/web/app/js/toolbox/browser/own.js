// The person's own browser: attaching the agent to it, and the browsers and profiles on the server's computer.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { BrowserService } from '../../gen/plugins_browser.js'
import { act, task } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { form, input } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { button, empty, label, note, outcome, show, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'

export function own() {
  const status = load(() => BrowserService.Status({}), { name: 'The connection to your browser' })
  const installed = load(() => BrowserService.Installed({}), { name: 'The browsers on the server\'s computer' })
  const address = signal('')
  const connect = task('Connect your browser', () => BrowserService.Connect({ url: address.peek() }), {
    progress: (/** @type {import('../../gen/plugins_browser.js').Progress[] | undefined} */ seen, m) => (m.progress ? [...(seen ?? []), m.progress] : seen),
    outcome: (m) => (m.connected ? (m.connected.connected ? did(m.connected.note) : failed(m.connected.note)) : null),
    confirm: () => ({ title: 'Connect the agent to your browser?', text: 'The agent browses in it as you. It can use every site that browser is signed in to, this page included.', yes: 'Connect' }),
  })
  const leave = act('Disconnect your browser', () => BrowserService.Disconnect({}), (a) => { status.reload(); return a.held ? partly(a.note) : did(a.note) })
  const close = act('Close the browser', (/** @type {string} */ browser, /** @type {string} */ _) => BrowserService.CloseProfile({ browser }), (a) => (a.closed ? did(a.message) : failed(a.message)), {
    confirm: (_, title) => ({ title: `Close ${title}?`, text: 'Every window of it on the server\'s computer closes, so that its profile and its sign-ins can be copied for the agent.', yes: 'Close it', danger: true }),
  })
  /** The steps so far stay on the page once the connection failed, since they say why. @type {import('../../core/signal.js').Signal<import('../../gen/plugins_browser.js').Progress[]>} */
  const steps = signal(/** @type {any[]} */ ([]))
  const run = async () => {
    steps.value = []
    const o = await connect.run()
    steps.value = connect.progress.peek() ?? []
    status.reload()
    if (o.tone === 'good') address.value = ''
  }
  return h('div.pad.o-parts', terminalWay(() => [installed.error, close.outcome.value?.error, connect.outcome.value?.error]),
    h('section.o-part', label('Browse in your own browser'),
      show(status, (now) => h('div.stack',
        h('div.row.apart', st(() => (now().connected ? 'ok' : 'off'), () => (now().connected ? 'Connected' : 'Not connected')),
          when(() => now().connected, () => button({ title: 'Disconnect', key: 'd', run: () => { leave.run() } }, { action: leave }))),
        when(() => now().connected, () => h('p.help', 'The agent browses at ', h('code', () => now().url), '.')),
        when(() => !!now().variable, () => note('warn', 'The address comes from the variable ', h('code', () => now().variable), ' where the server was started. It wins over an address given here for as long as it is set.')),
        when(() => !now().connected, () => h('p.help', 'The agent opens pages in a browser of its own. Connect it to yours to have it work where you are signed in.')),
        outcome(leave),
        form({ action: connect, submit: 'Connect', run }, input({ label: 'Address', value: address, type: 'text', inputmode: 'url', placeholder: 'The debugging port on the server\'s computer',
          help: 'Where the browser takes remote debugging. Left empty, icebath looks at the usual port and starts a browser there when none runs.' })),
        () => { const all = connect.pending.value ? connect.progress.value ?? [] : steps.value; return all.length ? h('ol.o-log-lines', { 'aria-label': 'The steps', role: 'log' }, all.map((s) => h('li', { class: s.level === 'error' ? 'bad' : '' }, s.message))) : null },
      ), { what: 'The connection to your browser' })),
    h('section.o-part', label('Browsers on the server\'s computer'),
      show(installed, (now) => [
        table({
          label: 'Browsers', items: () => now().programs, key: (p) => p.path,
          columns: [{ title: 'Browser', class: 'name', cell: (p) => () => p().title }, { title: 'Program', wide: true, cell: (p) => h('code', () => p().path) },
            { title: '', right: true, cell: (p) => button({ title: 'Close it', run: () => { close.run(p().key, p().title) } }, { small: true, kind: 'ghost', action: close, label: () => `Close ${p().title}` }) }],
          empty: () => empty('No browser was found', 'icebath looks for Chrome, Chromium, Brave and Edge on the server\'s computer.'),
        }), outcome(close),
        when(() => now().profiles.length > 0, () => [h('p.help', () => `Profiles in ${now().browser || 'the default browser'}. `, 'The agent can work with a copy of one: ', h('a', { href: settingLink('browser.use_real_profile') }, 'use your own profile'), '.'), table({
          label: 'Profiles', items: () => now().profiles, key: (p) => p.folder,
          columns: [{ title: 'Profile', class: 'name', cell: (p) => () => p().name || p().folder }, { title: 'Folder', cell: (p) => h('code', () => p().folder) }, { title: '', cell: (p) => () => (p().last ? st('on', 'used last') : null) }],
        })]),
      ], { what: 'The browsers on the server\'s computer' })),
  )
}
