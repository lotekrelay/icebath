// Chat apps: every app the agent can be reached through, how each stands in the server's words, setting it up, and where its messages go.

import { choose, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { ExtensionService } from '../gen/extensions.js'
import { GatewayService } from '../gen/gateway.js'
import { ChatAppsService } from '../gen/setup.js'
import { SignInService, State as Account } from '../gen/signin.js'
import { act } from '../link/act.js'
import { ask, tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { did, partly } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { openPage } from '../shell/nav.js'
import { sendOn, settingList, settingsForm } from '../settingsform/form.js'
import { settingsOf } from '../settingsform/home.js'
import { schema } from '../settingsform/schema.js'
import { search, segments, tabs, toggle } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { browse, intoList } from '../ui/list.js'
import { menu } from '../ui/overlay.js'
import { button, copyButton, empty, facts, iconButton, kv, note, outcome, show, st, tag } from '../ui/parts.js'
import { access } from './access.js'
import { AppAction, State, can, fixing, gateway, markOf, pausing, reconnecting, setups, switchOf, turning } from './chatapps.js'
import { chats } from './chats.js'
import { linked } from './prose.js'
import { sending } from './sending.js'
import { setup } from './setup.js'
import { signInTo } from './signin.js'

/** @typedef {import('./chatapps.js').App} App */
/** @typedef {import('./chatapps.js').ChatApp} ChatApp */
/** @typedef {import('./chatapps.js').CatalogApp} CatalogApp */
/** @typedef {{ key: string, title: string, app?: App, setup?: ChatApp, offer?: CatalogApp }} Item One line of the list: an app of this profile, or one the catalog offers. */

/** The section of the settings this page shows, with a section for each app under it. */
export const SECTIONS = ['gateway']

/** Where the page shows a setting: on the app its section belongs to, else with the settings of all apps. @param {string} key @returns {{ item?: string, more?: Record<string, string> }} */
export function settingAt(key) {
  for (let k = key; k.includes('.'); k = k.slice(0, k.lastIndexOf('.'))) {
    const app = gateway().peek()?.apps.find((a) => a.section === k)
    if (app) return { item: app.name, more: { tab: 'settings', setting: key } }
  }
  return { more: { view: 'settings', setting: key } }
}

/** What the slash command opens: an app by its name, or the set-up of one. @param {string} argument @returns {{ item?: string, more?: Record<string, string> }} */
export function openedAt(argument) {
  const [verb = '', app = ''] = argument.trim().split(/\s+/)
  return verb === 'setup' && app ? { item: app, more: { tab: 'setup' } } : { item: verb === 'catalog' ? '' : verb }
}

/** @param {import('../shell/registry.js').Visit} visit */
export function appsPage(visit) {
  const links = gateway(), lacks = setups()
  access()
  // The list of set-ups is silent about a catalog that could not be read, so the catalog itself is asked when it offers nothing.
  const bare = computed(() => !!lacks.value && !lacks.value.catalog.length)
  const shelf = load(() => (bare.value ? ExtensionService.Catalog({}) : null), { name: 'The catalog' })
  const query = visit.param('q'), view = visit.param('view', 'apps')
  /** @type {HTMLElement} */
  let el
  const items = computed(() => {
    const made = new Map((lacks.value?.apps ?? []).map((a) => [a.name, a]))
    /** @type {Item[]} */
    const all = [...(links.value?.apps ?? []).map((app) => ({ key: app.name, title: app.title, app, setup: made.get(app.name) })), ...(lacks.value?.catalog ?? []).map((offer) => ({ key: `add/${offer.name}`, title: offer.title, offer }))]
    const q = query.value.trim().toLowerCase()
    return q ? all.filter((i) => `${i.title} ${i.app?.about ?? ''} ${i.app?.standing ?? ''} ${i.offer?.summary ?? ''}`.toLowerCase().includes(q)) : all
  })
  return layout({
    head: pageHead({ title: 'Chat apps', about: () => { const l = links.value; return l ? `${l.connected} connected, ${l.enabled} turned on` : 'Where people can reach the agent' } }),
    main: [
      h('div.set-h', segments({ label: 'What to show', value: view, options: [{ value: 'apps', title: 'Apps' }, { value: 'settings', title: 'Settings of all apps' }] }),
        when(() => view.value === 'apps', () => search({ value: query, label: 'Search the chat apps', ondown: () => intoList(el) }))),
      choose(() => view.value, (now) => (now === 'settings' ? shared(visit) : [
        () => [...new Set(lacks.value?.notices ?? [])].filter((n) => !(links.value?.apps ?? []).some((a) => a.note && n.includes(a.note.replace(/[.\s]+$/, '')))).map((n) => note('warn', linked(n))),
        h('div.fill', { ref: (/** @type {any} */ x) => { el = x } }, show(links, () => browse({
          label: 'Chat apps', items: () => items.value, key: (i) => i.key, chosen: visit.item, focus: true, need: (i) => !!i.app?.waits,
          row: (i) => [h('b', () => i().title), st(() => (i().app ? markOf(i().app) : 'off'), () => i().app?.standing ?? (i().offer?.installed ? 'turned off' : 'can be added')), h('span.muted.clip.about', () => i().app?.account || i().app?.about || i().offer?.summary || '')],
          detail: (i) => (untrack(i).offer ? offered(() => /** @type {CatalogApp} */ (i().offer), visit, () => lacks.reload()) : connected(() => /** @type {App} */ (i().app), () => i().setup, visit)),
          empty: () => (untrack(() => query.value) ? empty(`No chat app has “${untrack(() => query.value)}” in it`, null, button({ title: 'Clear the search', run: () => { query.value = '' } })) : empty('This server has no chat apps', 'Extensions bring more of them.', button({ title: 'Extensions', run: () => { openPage('extensions') } }))),
        }), { what: 'The chat apps' })),
        () => (shelf.value?.error ? note('warn', h('details', h('summary', 'The catalog of more chat apps could not be read.'), h('p', shelf.value.error)), h('button.link', { type: 'button', onclick: () => shelf.reload() }, 'Try again')) : null),
        () => (lacks.state === 'broken' && lacks.error ? note('warn', `What the apps still lack could not be read. ${lacks.error.message} `, h('button.link', { type: 'button', onclick: () => lacks.reload() }, 'Try again')) : null),
      ])),
    ],
  })
}

/** The settings every chat app shares. Those of one app are with the app. @param {import('../shell/registry.js').Visit} visit */
function shared(visit) {
  const { source } = schema()
  return show(source, () => {
    sendOn(visit)
    const mine = computed(() => settingsOf(visit.page).filter((s) => s.place === SECTIONS[0]))
    return h('div.setform', settingList({ page: visit.page, settings: () => mine.value, target: visit.param('setting') }).view)
  }, { what: 'The settings' })
}

/** An app of this profile. @param {() => App} a @param {() => ChatApp | undefined} made @param {import('../shell/registry.js').Visit} visit */
function connected(a, made, visit) {
  const { name, title } = untrack(a)
  const turn = turning(), again = reconnecting(), pause = pausing(), fix = fixing()
  const time = clock()
  const { all, source } = schema()
  /** What somebody set for the app, its secrets included. Its switch is not part of it: a removed app stays off, where the default may be on. */
  const filled = () => all.value.filter((s) => s.section === a().section && s.changed && !s.custom && !s.locked && s.key !== switchOf(a())).map((s) => s.key)
  const unset = act('Remove a setting', (/** @type {string} */ key) => ConfigService.Unset({ key }), (r) => (r.found ? did() : partly('A value of it comes from the environment of the server and stays.', { detail: r.note })), { worded: () => ({ title: 'Delete this too?', yes: 'Delete' }) })
  const off = act('Turn the chat app off', () => GatewayService.Turn({ app: name, on: false }), () => did())
  const remove = async () => {
    if (!(await ask({ title: `Remove ${title} from this profile?`, text: 'The agent stops answering there, and everything you filled in for it is deleted, its tokens and passwords too. The conversations stay. At the vendor the bot stays as it is.', yes: 'Remove', danger: true }))) return
    // Off first, so nobody gets in while its rules go. Where a removal takes a protection away the server asks, and a no ends it there.
    if ((await off.run()).tone === 'bad') return
    for (const key of untrack(filled)) {
      const { tone } = await unset.run(key)
      if (tone === 'note') tell({ tone: 'warn', title: `${title} is not removed`, said: `${title} is off. What was not deleted yet is still under its settings.` })
      if (tone === 'note' || tone === 'bad') break
    }
    source.reload()
  }
  const on = () => can(a(), AppAction.TURN_OFF)
  const failed = () => a().state === State.FAILED
  const tab = visit.param('tab', untrack(made)?.ready || untrack(on) && untrack(a).state !== State.INCOMPLETE ? 'chats' : 'setup')
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', title), st(() => markOf(a()), () => a().standing)), h('div.row',
      when(() => failed(), () => button({ title: 'Stop trying', run: () => { pause.run(untrack(a), !untrack(a).paused) } }, { action: pause, kind: 'ghost', label: () => (a().paused ? 'Try again by itself' : 'Stop trying') })),
      when(() => can(a(), AppAction.RECONNECT), () => button({ title: 'Reconnect', key: 'r', run: () => { again.run(untrack(a)) } }, { action: again })),
      when(() => can(a(), AppAction.FIX), () => button({ title: 'Fix it', key: 'f', run: () => { fix.run(untrack(a)) } }, { action: fix, kind: 'go' })),
      toggle({ label: `${title} is on`, bare: true, on, run: (to) => { turn.run(untrack(a), to) }, disabled: () => turn.pending.value }),
      when(() => filled().length > 0, () => iconButton('more', `More for ${title}`, (/** @type {any} */ e) => menu(e.currentTarget, () => [{ title: 'Remove it from this profile', danger: true, run: remove }]))))),
    h('p.help', () => a().about)),
    outcome(turn), outcome(again), outcome(pause), outcome(fix), outcome(off), outcome(unset),
    () => (fix.pending.value ? h('div.pad', h('pre.code', { tabindex: 0, 'aria-label': 'What it does' }, (fix.progress.value ?? []).join('\n') || 'It starts.')) : null),
    choose(() => (a().state === State.OFF ? '' : a().note), (text) => (text ? h('div.pad', h('section.ask.brackets', { 'aria-label': `${title} needs you` }, h('header', h('i.cut'), h('h2', `${title} needs you`)), h('p.why.asks-you', linked(text)), h('div.acts', copyButton(() => text)))) : null)),
    choose(() => (failed() ? a().problem : ''), (why) => (why ? note('warn', h('strong', () => (a().attention ? 'It has not connected for a while. ' : '')), linked(why)) : null)),
    facts([
      ['Account', () => a().account || 'None yet'], ['Since', h('span', { title: () => moment(a().since) }, () => (a().since ? ago(a().since, time.value) : 'Not known'))],
    ]),
    () => (failed() || a().webhook ? h('div.pad.tight', kv(() => [['Tries', failed() ? String(a().attempts) : ''], ['Failing since', failed() ? moment(a().failing) : ''], ['Next try', failed() ? (a().paused ? 'Not by itself' : a().next ? (/** @type {Date} */ (a().next).getTime() > time.value ? `in ${span(/** @type {Date} */ (a().next).getTime() - time.value)}` : 'now') : '') : ''],
      ['Webhook address', a().webhook ? h('div.row', h('code', a().webhook), copyButton(() => a().webhook)) : '']])) : null),
    tabs({ label: `About ${title}`, value: tab, options: () => [
      { value: 'setup', title: 'Set up', view: () => setup(a, made, () => { turn.run(untrack(a), true) }) },
      { value: 'chats', title: 'Chats', view: () => chats(a) },
      { value: 'send', title: 'Send', view: () => sending(a) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ sections: [untrack(a).section], visit }) },
    ] }),
  ]
}

/** An app the catalog has and this profile does not. @param {() => CatalogApp} o @param {import('../shell/registry.js').Visit} visit @param {() => void} again */
function offered(o, visit, again) {
  const { name, title, installed } = untrack(o)
  const mine = load(() => SignInService.List({ subject: { kind: 'extension' } }), { name: 'What signs in' })
  const add = act('Add the chat app', () => ChatAppsService.Install({ name }), (a) => {
    again()
    if (a.apps[0]) visit.go(a.apps[0], { tab: 'setup' })
    account(a.extension)
    return a.warnings.length ? partly(a.said, { detail: a.warnings }) : did(a.said)
  }, { confirm: () => (installed ? null : { title: `Add ${title}?`, text: `${o().disclosure || o().summary} The server downloads it and runs it.`, yes: 'Add it' }) })
  /** An app that signs in to its service has that sign-in with the server. @param {string} extension */
  const account = (extension) => { const s = mine.peek()?.signIns.find((x) => x.subject?.name.startsWith(`${extension}:`) && x.state === Account.SIGNED_OUT); if (s?.subject) signInTo({ kind: s.subject.kind, name: s.subject.name }, s.about) }
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', title), tag(() => o().badge)), button({ title: installed ? 'Turn it on' : 'Add it', key: 'a', run: () => { add.run() } }, { kind: 'go', action: add, disabled: () => !!o().blocked })), h('p.help', () => o().summary)),
    outcome(add), () => (o().blocked ? note('warn', o().blocked) : null),
    h('div.pad.stack', () => (o().disclosure ? h('p.prose', o().disclosure) : null), kv(() => [['Reads its keys from', o().needs.length ? h('code', o().needs.join(', ')) : ''], ['About it', o().docs ? linked(o().docs) : ''], ['Command', h('code', o().install)]])),
  ]
}
