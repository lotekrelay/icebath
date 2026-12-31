// Sharing the providers with other apps: the relay, where each app has a key and a limit of its own, and the sign-in proxy, one local address that
// sends what an app asks with the person's own sign-in.

import { each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { RelayService } from '../gen/plugins_relay.js'
import { SignInProxyService } from '../gen/proxy.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { errorOf, form, input, search, tabs, toggle } from '../ui/fields.js'
import { ago, moment, number, short } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from './sheet.js'
import { button, code, copyButton, empty, kv, note, outcome, show, st } from '../ui/parts.js'
import { connectProvider } from './connect.js'
import { side } from './side.js'
import { dollars } from './spend.js'

/** @typedef {import('../gen/plugins_relay.js').StatusResponse} Relay */
/** @typedef {import('../gen/plugins_relay.js').Client} Client */

/** The settings that turn sharing on, as the services name them. The server asks for consent in its own words before it turns one on. */
const RELAY = 'relay.enabled', PROXY = 'signin_proxy.enabled', UPSTREAM = 'signin_proxy.upstream'

/** The most requests a minute the server can hold. */
const MOST = 2 ** 31 - 1

/** @param {import('../shell/registry.js').Visit} visit */
export function sharingPage(visit) {
  const tab = visit.param('tab', 'relay')
  return layout({
    sideLabel: 'Models', side: side(visit.page.id), head: pageHead({ title: 'Share with other apps', about: 'Other programs use your providers through icebath' }),
    main: tabs({ label: 'Ways to share', value: tab, options: () => [
      { value: 'relay', title: 'Relay', view: () => relay(visit) }, { value: 'proxy', title: 'Sign-in proxy', view: () => proxy() },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }] }),
  })
}

/** Writes one of the settings that turn sharing on or say how. @param {string} name @param {() => void} [done] */
const switching = (name, done = () => {}) => act(name, (/** @type {string} */ key, /** @type {string} */ value) => ConfigService.Set({ key, value }), (a) => { done(); return did(a.note) })

/** How something that listens for other programs does. @param {{ enabled: boolean, listening: boolean, starting?: boolean }} s @returns {[any, string]} */
const listening = (s) => (!s.enabled ? ['off', 'off'] : s.listening ? ['ok', 'on'] : s.starting ? ['run', 'starting'] : ['fail', 'on, and it does not listen'])

/** @param {import('../shell/registry.js').Visit} visit */
function relay(visit) {
  const now = live(() => RelayService.Watch({}), { name: 'The relay' })
  const save = switching('Turn the relay on or off')
  const renew = act('Give a new key', (/** @type {string} */ name) => RelayService.RenewClient({ name }), (a, name) => { keySheet(name, a.key, untrack(() => now.value?.baseUrl ?? '')); return did() }, {
    confirm: (name) => ({ title: `Give ${name} a new key?`, text: 'The key it has stops working at once. The new one is shown once.', yes: 'Give a new key', danger: true }) })
  const remove = act('Remove the app', (/** @type {string} */ name) => RelayService.RemoveClient({ name }), () => did(), {
    confirm: (name) => ({ title: `Remove ${name}?`, text: 'Its key stops working at once, and what it used is no longer counted here.', yes: 'Remove', danger: true }) })
  return show(now, (r) => {
    const titles = (/** @type {string[]} */ names) => names.map((n) => r().providers.find((p) => p.name === n)?.title || n).join(', ')
    const commands = (/** @type {Client} */ c) => [
      { title: 'Change what it may use', key: 'e', run: () => clientSheet(r, c) }, { title: 'Give it a new key', run: () => { renew.run(c.name) } }, { title: 'Remove', key: 'Delete', danger: true, run: () => { remove.run(c.name) } }]
    return h('div.fill', h('div.serverbar',
      h('div.row.apart', h('span.row', toggle({ label: 'Relay', on: () => r().enabled, run: (on) => { save.run(RELAY, String(on)) }, disabled: () => save.pending.value, bare: true }), h('b', 'Relay'), st(() => listening(r())[0], () => listening(r())[1])),
        h('div.row.acts', button({ title: 'Models it offers', key: 'v', run: modelsSheet }, { kind: 'ghost' }), button({ title: 'Add an app', key: 'n', run: () => clientSheet(r) }, { kind: 'go' }))),
      h('div.row.linkline', h('span.help', 'Address for the apps'), h('code.clip', () => r().baseUrl), copyButton(() => r().baseUrl)),
      () => (r().problem ? note('need', r().problem) : !r().enabled && r().clients.length ? note('warn', 'The relay is off, so no app reaches it.') : null),
      () => (r().enabled && !r().loopback ? h('p.help', 'It listens beyond this computer, so other computers on the network reach it too.') : null), outcome(save)),
    browse({
      label: 'Apps', items: () => r().clients, key: (c) => c.name, chosen: visit.item, focus: true, commands,
      row: (c) => [h('b.clip', () => c().name), h('span.muted', () => (c().limit ? `${number(c().limit)} a minute` : 'no limit')), h('span.muted.clip', () => (c().last ? `used ${ago(c().last)}` : 'never used'))],
      detail: (c) => h('div.scroll', h('div.dh', h('h2', () => c().name), h('p.help', () => `Added ${moment(c().made)}`)), h('div.pad', commandButtons(() => commands(c()))), outcome(renew), outcome(remove), h('div.pad', kv(() => [
        ['Limit', c().limit ? `${number(c().limit)} requests a minute` : 'none'], ['Providers it may use', c().providers.length ? titles(c().providers) : 'every one the relay offers'], ['Requests', number(c().requests)], ['Refused', c().refused ? `${number(c().refused)}, by its limit or by a provider` : 'none'],
        ['Tokens', `${short(c().input)} read, ${short(c().output)} written${c().cacheRead ? `, ${short(c().cacheRead)} from the cache` : ''}${c().reasoning ? `, ${short(c().reasoning)} on reasoning` : ''}`], ['Estimated cost', dollars(c().cost)], ['Last request', c().last ? moment(c().last) : 'none yet']]))),
      empty: () => empty('No app has a key yet', 'An app that speaks the OpenAI or the Anthropic API reaches your providers through the relay, with a key and a limit of its own that you can take back.', button({ title: 'Add an app', run: () => clientSheet(r) }, { focus: true })),
    }), h('p.help.pad.slim', () => r().notice))
  }, { what: 'The relay' })
}

/** The limit a person typed. Nothing is no limit, and only a whole number above zero is one: anything else is refused, and never read as no limit. @param {string} text @returns {number | null} */
export function perMinute(text) {
  const t = text.trim()
  if (t === '') return 0
  return /^\d+$/.test(t) && Number(t) > 0 && Number(t) <= MOST ? Number(t) : null
}
const REFUSED = 'Give a whole number above zero, such as 60. Leave it empty for no limit.'

/** Adds an app, or changes what one may use. @param {() => Relay} r @param {Client} [c] */
function clientSheet(r, c) {
  const name = signal(''), limit = signal(c?.limit ? String(c.limit) : ''), chosen = signal(/** @type {string[]} */ (c?.providers ?? [])), wrong = signal('')
  const add = act('Add the app', (/** @type {number} */ n) => RelayService.AddClient({ name: name.peek().trim(), limit: n, providers: chosen.peek() }), (a) => { made = a.key; return did() })
  const change = act('Change the app', (/** @type {number} */ n) => RelayService.UpdateClient({ name: c?.name ?? '', limit: n, replaceProviders: true, providers: chosen.peek() }), () => did())
  const action = c ? change : add
  let made = ''
  dialog(c ? `What ${c.name} may use` : 'Add an app', (close) => h('div.confirm', form({
    action, submit: c ? 'Save' : 'Add it', cancel: close, ready: () => !!c || !!name.value.trim(), run: async () => {
      const n = perMinute(limit.peek())
      if (n === null) { wrong.value = REFUSED; return }
      const o = await (c ? change.run(n) : add.run(n))
      if (o.tone === 'bad') return
      close()
      if (made) keySheet(name.peek().trim(), made, untrack(r).baseUrl)
    } },
  c ? null : input({ label: 'Name of the app', value: name, focus: true, placeholder: 'editor', help: 'Letters, digits, dots, dashes and underscores.', error: errorOf(add, 'name') }),
  input({ label: 'Requests a minute', value: { get value() { return limit.value }, set value(v) { limit.value = v; wrong.value = '' } }, focus: !!c, inputmode: 'numeric', placeholder: 'No limit', error: () => wrong.value }),
  h('fieldset.checks', h('legend', 'Providers it may use'), h('p.help', () => (chosen.value.length ? `${chosen.value.length} of them.` : 'None marked is every one the relay offers.')),
    h('div.opts', { 'data-rows': '' }, each(() => r().providers, (p) => p.name, (p) => h('button', { type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(chosen.value.includes(p.value.name)), onclick: () => { const { name: n } = p.peek(); chosen.update((all) => (all.includes(n) ? all.filter((x) => x !== n) : [...all, n])) } },
      h('span.clip', () => p.value.title || p.value.name), h('span.help', () => (p.value.offered ? '' : 'The relay does not offer it now'))), () => h('p.help.none', 'No provider is connected yet.')))))))
}

/** The key of an app, which the server shows this one time. @param {string} name @param {string} key @param {string} address */
function keySheet(name, key, address) {
  dialog(`The key of ${name}`, (close) => h('div.confirm', note('warn', 'Copy it now. The server keeps no copy, so this is the only time it shows.'), code(key, { label: 'Key', class: 'key' }), kv([['Address', address]]),
    h('div.row.acts', button({ title: 'I have it', run: close }, { kind: 'go', focus: true }))), { focus: 'first' })
}

/** The names of models an app sends. */
function modelsSheet() {
  const list = load(() => RelayService.Models({}), { name: 'The models of the relay' })
  const query = signal('')
  dialog('Models an app can name', () => h('div.confirm', show(list, (now) => [
    when(() => now().models.length > 10, () => search({ value: query, label: 'Search the names', focus: true })),
    () => { const all = now().models.filter((m) => m.toLowerCase().includes(query.value.trim().toLowerCase())); return all.length ? h('ul.names', all.slice(0, 300).map((m) => h('li.row.apart', h('code.clip', m), copyButton(() => m)))) : now().models.length ? h('p.help', 'No name has that in it.') : empty('No model yet', 'Connect a provider, and the relay offers its models.') }], { what: 'The models of the relay' })), { wide: true })
}

function proxy() {
  const reveal = signal(false)
  const now = load(() => SignInProxyService.Status({ reveal: reveal.value }), { topics: ['readiness'], every: 5000, name: 'The sign-in proxy' })
  const save = switching('Turn the sign-in proxy on or off', () => now.reload()), pick = switching('Choose the sign-in', () => now.reload())
  return h('div.scroll', show(now, (p) => [h('div.serverbar',
    h('div.row.apart', h('span.row', toggle({ label: 'Sign-in proxy', on: () => p().enabled, run: (on) => { save.run(PROXY, String(on)) }, disabled: () => save.pending.value, bare: true }), h('b', 'Sign-in proxy'), st(() => listening(p())[0], () => listening(p())[1])),
      () => (p().upstream && p().offers.some((o) => o.ready && o.upstream?.name === p().upstream?.name) ? h('span.help', `It sends with ${p().upstream?.title}`) : null)),
    h('p.prose', 'One address that takes any key and sends each request with your own provider sign-in. Only give it to programs you trust with that sign-in.'),
    h('div.row.linkline', h('span.help', 'Address for the apps'), h('code.clip', () => p().baseUrl || p().address), copyButton(() => p().baseUrl || p().address)),
    () => (p().problem ? note(p().enabled ? 'need' : 'warn', p().problem) : null), outcome(save), outcome(pick),
    when(() => p().keyed, () => h('div.row', h('span.help', () => `It listens beyond this computer, so an app needs the access key${p().keyVariable ? ` in ${p().keyVariable}` : ''}.`), () => (p().key ? [h('code', p().key), copyButton(() => p().key), button({ title: 'Hide it', run: () => { reveal.value = false } }, { small: true, kind: 'ghost' })] : button({ title: 'Show the access key', run: () => { reveal.value = true } }, { small: true }))))),
  h('div.pad', h('div.ladder', { role: 'group', 'aria-label': 'Sign-ins it can use' }, () => p().offers.map((o) => {
    const used = () => p().upstream?.name === o.upstream?.name
    return h('div.rung', h('div.row.apart', h('span.row', h('b', o.label || o.upstream?.title), st(!o.ready ? (used() ? 'warn' : 'off') : used() ? 'on' : 'ok', !o.ready ? 'not signed in' : used() ? 'in use' : 'signed in'), o.expires ? h('span.muted', `until ${moment(o.expires)}`) : null),
      o.ready && !used() ? button({ title: `Use ${o.label || o.upstream?.title}`, run: () => { pick.run(UPSTREAM, JSON.stringify(o.upstream?.name ?? '')) } }, { small: true, action: pick }) : !o.ready && o.upstream?.provider ? button({ title: `Sign in to ${o.label || o.upstream.title}`, run: () => connectProvider({ spec: o.upstream?.provider, done: () => now.reload() }) }, { small: true }) : null), h('p.help', o.ready ? o.upstream?.about : o.remedy || o.upstream?.about))
  })), h('p.help.notice', () => p().notice))], { what: 'The sign-in proxy' }))
}

