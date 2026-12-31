// The people who may message the agent in chat apps: who asks to, who may, who is blocked, and the accounts a relay connector links.

import { choose, each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { AccessService, Origin } from '../gen/gateway_access.js'
import { ConnectorService } from '../gen/plugins_connector.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, partly } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { settingLink } from '../shell/nav.js'
import { settingsForm } from '../settingsform/form.js'
import { form, input, search, select, tabs } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, code as text, empty, facts, kv, label, note, outcome, show, st, tag } from '../ui/parts.js'
import { access, grants } from './access.js'
import { brief, refusalOf } from './forms.js'
import { linked } from './prose.js'

/** @typedef {import('../gen/gateway_access.js').ListResponse} Access */
/** @typedef {import('../gen/gateway_access.js').Pairing} Pairing */
/** @typedef {import('../gen/gateway_access.js').Person} Person */
/** @typedef {import('../link/load.js').Source<Access>} Source */

/** The section of the settings this page shows. */
export const SECTIONS = ['gateway.access']

/** What a person is called. @param {{ name: string, user: string }} p */
const called = (p) => p.name || p.user
/** @param {Access} now @param {string} platform */
const appOf = (now, platform) => now.apps.find((a) => a.name === platform)
/** @param {Access} now @param {string} platform */
const titleOf = (now, platform) => (platform ? appOf(now, platform)?.title || platform : 'Every chat app')

/** @param {import('../shell/registry.js').Visit} visit */
export function peoplePage(visit) {
  const list = access()
  list.reload()
  const tab = visit.param('tab', 'waiting')
  return layout({
    head: pageHead({ title: 'People', about: 'Who may message the agent in chat apps', actions: [button({ title: 'Block somebody', run: () => adding(list, true) }), button({ title: 'Add somebody', key: 'n', run: () => adding(list, false) }, { kind: 'go' })] }),
    main: show(list, (now) => [
      () => now().problems.map((/** @type {string} */ p) => note('warn', p)),
      tabs({ label: 'People', value: tab, options: () => [
        { value: 'waiting', title: 'Asking', count: () => now().pending.length || null, view: () => waiting(now, list) },
        { value: 'allowed', title: 'Allowed', count: () => now().approved.length || null, view: () => allowed(now, list, visit) },
        { value: 'blocked', title: 'Blocked', count: () => now().blocked.length || null, view: () => blocked(now, list) },
        { value: 'linked', title: 'Shared bots', view: connector },
        { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
      ] }),
    ], { what: 'Who has access' }),
  })
}

/** @param {() => Access} now @param {Source} list */
function waiting(now, list) {
  const time = clock()
  const approve = act('Allow the person', (/** @type {Pairing} */ p) => AccessService.Approve({ platform: p.platform, id: p.id }), (a, p) => { list.reload(); return did(`${called(a.person ?? p)} may message the agent in ${titleOf(untrack(now), p.platform)}.`) }, {
    confirm: (p) => ({ title: `Allow ${called(p)}?`, text: grants(titleOf(untrack(now), p.platform), p.user), yes: 'Allow' }) })
  const deny = act('Refuse the person', (/** @type {Pairing} */ p, /** @type {boolean} */ block) => AccessService.Deny({ platform: p.platform, id: p.id, block }), (a, p, block) => { list.reload(); return did(block ? `${called(p)} is blocked in ${titleOf(untrack(now), p.platform)}.` : `The request of ${called(p)} is refused.`) }, {
    confirm: (p, block) => (block ? { title: `Block ${called(p)}?`, text: 'The agent ignores them from then on, even where another rule lets them in. You can unblock them under Blocked.', yes: 'Block', danger: true } : { title: `Refuse ${called(p)}?`, text: 'Their code stops working. They may ask again later.', yes: 'Refuse', danger: true }) })
  const clear = act('Refuse everybody', () => AccessService.Clear({}), (a) => { list.reload(); return did(`${a.cleared} ${a.cleared === 1 ? 'request is' : 'requests are'} gone.`) }, {
    confirm: () => ({ title: 'Refuse everybody who asks?', text: 'Every code that waits stops working. They may ask again later.', yes: 'Refuse all', danger: true }) })
  const code = signal('')
  const redeem = act('Allow with the code', () => AccessService.Approve({ code: code.peek().trim() }), (a) => { code.value = ''; list.reload(); return did(a.person ? `${called(a.person)} may message the agent in ${titleOf(untrack(now), a.person.platform)}.` : '') })
  const ready = computed(() => now().apps.filter((a) => a.on))
  return h('div.pad.stack.wide-stack',
    outcome(approve), outcome(deny), outcome(clear),
    each(() => now().pending, (p) => `${p.platform} ${p.id}`, (p) => h('section.ask.brackets', { 'aria-label': `${called(p.peek())} asks for access` },
      h('header', h('i.cut'), h('h2', () => called(p.value)), tag(() => titleOf(now(), p.value.platform)), h('span.grow'), h('span.muted', () => (p.value.expires ? (p.value.expires.getTime() > time.value ? `runs out in ${span(p.value.expires.getTime() - time.value)}` : 'ran out') : ''))),
      h('p.why', () => `${called(p.value)} messaged the agent in ${titleOf(now(), p.value.platform)} and got a pairing code.`),
      h('div.where', h('span', 'ID ', h('b', () => p.value.user)), () => (p.value.aliases.length ? h('span', 'Also ', h('b', p.value.aliases.join(', '))) : null), h('span', { title: () => moment(p.value.asked) }, 'Asked ', h('b', () => ago(p.value.asked, time.value))), h('span', 'Now ', h('b', () => appOf(now(), p.value.platform)?.summary ?? ''))),
      h('div.acts', button({ title: 'Allow', run: () => { approve.run(p.peek()) } }, { kind: 'go', action: approve }), button({ title: 'Refuse', run: () => { deny.run(p.peek(), false) } }, { action: deny }), button({ title: 'Refuse and block', run: () => { deny.run(p.peek(), true) } }, { kind: 'no', action: deny }))),
    () => h('div.none-asks', h('h3', 'Nobody asks for access'), h('p.help', 'Somebody the agent does not know who messages it gets a code, and shows up here.'))),
    when(() => now().pending.length > 1, () => h('div.row', button({ title: 'Refuse everybody', run: () => { clear.run() } }, { kind: 'no', action: clear }))),
    h('div.part', label('Somebody gave you their code'), h('form.row.bottom.narrow-form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (code.peek().trim()) redeem.run() } },
      input({ label: 'Pairing code', value: { get value() { return code.value }, set value(v) { code.value = v; redeem.clear() } }, error: refusalOf(redeem), help: () => `A code works for ${span(now().lifetime * 1000)} after it was sent.` }), button({ title: 'Allow them', run: () => {} }, { type: 'submit', action: redeem, disabled: () => !code.value.trim() })),
    () => (redeem.outcome.value?.tone === 'bad' ? null : outcome(redeem))),
    h('div.part', label('What happens to others'), each(() => ready.value, (a) => a.name, (a) => h('div.row.apart.line', h('b', () => a.value.title), h('span.help', () => a.value.summary)), () => h('p.help', 'No chat app is turned on yet.'))))
}

const origins = /** @type {Record<string, [string, string]>} */ ({
  [Origin.APPROVED]: ['you approved them', 'Approved from a pairing request.'], [Origin.LISTED]: ['listed for the app', 'In the list of allowed people of the chat app\'s settings.'],
  [Origin.SHARED]: ['listed for every app', 'In the list of allowed people for every chat app.'], [Origin.ADDED]: ['you added them', 'Added by their ID, without a code.'],
  [Origin.LINKED]: ['linked by the app', 'Linked by a chat app that keeps its own record.'],
})

/** @param {Person} p */
const keyOf = (p) => `${p.platform} ${p.user} ${p.origin} ${p.through}`

/** @param {() => Person[]} all @param {() => Access} now @param {import('../core/signal.js').Signal<string>} query */
const filtered = (all, now, query) => computed(() => { const q = query.value.trim().toLowerCase(); return all().filter((p) => !q || [p.name, p.user, ...p.aliases, titleOf(now(), p.platform)].join(' ').toLowerCase().includes(q)) })

/** @param {() => Access} now @param {Source} list @param {import('../shell/registry.js').Visit} visit */
function allowed(now, list, visit) {
  const query = signal('')
  const some = filtered(() => now().approved, now, query)
  const revoke = act('Remove the access', (/** @type {Person} */ p) => AccessService.Revoke({ platform: p.platform, user: p.user }), (a, p) => {
    list.reload()
    const detail = [a.settings.length ? `Taken out of ${a.settings.join(', ')}.` : '', a.links.length ? `Unlinked in ${a.links.join(', ')}.` : '', ...a.problems]
    return a.still || a.problems.length ? partly(a.still || `Not every link of ${called(p)} may be gone.`, { detail }) : did(`${called(p)} has no access any more.`, { detail })
  }, { confirm: (p) => ({ title: `Remove the access of ${called(p)}?`, text: `The agent stops answering them in ${titleOf(untrack(now), p.platform)}. They may ask again.`, yes: 'Remove', danger: true }) })
  const block = blocking(now, list)
  return [h('div.set-h', search({ value: query, label: 'Search the people' }), h('span.grow')), outcome(revoke), outcome(block), h('div.scroll', table({
    label: 'Allowed people', items: () => some.value, key: keyOf,
    commands: (p) => [...(p.platform ? [{ title: 'Remove the access', key: 'Delete', danger: true, run: () => { revoke.run(p) } }, { title: 'Block', key: 'b', danger: true, run: () => { block.run(p) } }] : [])],
    columns: [
      { title: 'Person', class: 'name', cell: (p) => () => called(p()) }, { title: 'ID', wide: true, cell: (p) => () => [p().user, ...p().aliases].filter((x) => x !== called(p())).join(', ') },
      { title: 'Chat app', cell: (p) => () => titleOf(now(), p().platform) }, { title: 'Why', wide: true, cell: (p) => h('span', { title: () => origins[p().origin]?.[1] ?? '' }, () => (p().through ? `linked by ${titleOf(now(), p().through)}` : origins[p().origin]?.[0] ?? '')) },
      { title: 'Since', wide: true, cell: (p) => h('span', { title: () => moment(p().at) }, () => ago(p().at)) },
      { title: '', right: true, cell: (p) => () => (p().platform ? button({ title: `Remove ${called(p())}`, run: () => { revoke.run(untrack(p)) } }, { small: true, kind: 'ghost', label: brief('Remove', called(untrack(p))) }) : button({ title: 'Change the list', run: () => visit.go('', { tab: 'settings' }) }, { small: true, kind: 'ghost' })) },
    ],
    empty: () => (query.peek() ? h('p.help', 'Nobody here has that in their name or ID.') : empty('Nobody is allowed yet', 'People get in by asking with a code, or when you add them by their ID.', button({ title: 'Add somebody', run: () => adding(list, false) }))),
  }))]
}

/** @param {() => Access} now @param {Source} list */
const blocking = (now, list) => act('Block the person', (/** @type {Person} */ p) => AccessService.Block({ platform: p.platform, user: p.user, name: p.name }), (_, p) => { list.reload(); return did(`${called(p)} is blocked in ${titleOf(untrack(now), p.platform)}.`) }, {
  confirm: (p) => ({ title: `Block ${called(p)}?`, text: `The agent ignores them in ${titleOf(untrack(now), p.platform)}, even where another rule lets them in.`, yes: 'Block', danger: true }) })

/** @param {() => Access} now @param {Source} list */
function blocked(now, list) {
  const unblock = act('Unblock the person', (/** @type {Person} */ p) => AccessService.Unblock({ platform: p.platform, user: p.user }), (_, p) => { list.reload(); return did(`${called(p)} is no longer blocked.`) }, {
    confirm: (p) => ({ title: `Unblock ${called(p)}?`, text: `The rules of ${titleOf(untrack(now), p.platform)} count for them again: ${appOf(untrack(now), p.platform)?.summary ?? ''}`, yes: 'Unblock' }) })
  return [outcome(unblock), h('div.scroll', table({
    label: 'Blocked people', items: () => now().blocked, key: keyOf, commands: (p) => [{ title: 'Unblock', key: 'u', run: () => { unblock.run(p) } }],
    columns: [{ title: 'Person', class: 'name', cell: (p) => () => called(p()) }, { title: 'ID', wide: true, cell: (p) => () => p().user }, { title: 'Chat app', cell: (p) => () => titleOf(now(), p().platform) },
      { title: 'Since', wide: true, cell: (p) => h('span', { title: () => moment(p().at) }, () => ago(p().at)) }, { title: '', right: true, cell: (p) => button({ title: `Unblock ${called(untrack(p))}`, run: () => { unblock.run(untrack(p)) } }, { small: true, label: brief('Unblock', called(untrack(p))) }) }],
    empty: () => empty('Nobody is blocked', 'A blocked person is ignored, even where another rule lets them in.', button({ title: 'Block somebody', run: () => adding(list, true) })),
  }))]
}

/** Adds or blocks a person by their ID. @param {Source} list @param {boolean} block */
function adding(list, block) {
  const app = signal(''), user = signal(''), name = signal('')
  const apps = () => { const all = list.value?.apps ?? []; return [...all.filter((a) => a.on), ...all.filter((a) => !a.on)] }
  app.value = untrack(apps)[0]?.name ?? ''
  const summary = () => apps().find((a) => a.name === app.value)?.summary ?? ''
  const title = () => apps().find((a) => a.name === app.peek())?.title ?? app.peek()
  const send = act(block ? 'Block the person' : 'Add the person', () => (block ? AccessService.Block({ platform: app.peek(), user: user.peek().trim(), name: name.peek().trim() }) : AccessService.Add({ platform: app.peek(), user: user.peek().trim(), name: name.peek().trim() })), (a) => {
    list.reload()
    const who = a.person ? called(a.person) : user.peek()
    return did(block ? `${who} is blocked in ${title()}.` : `${who} may message the agent in ${title()}.`)
  })
  dialog(block ? 'Block somebody' : 'Add somebody', (close) => h('div.confirm', form({ action: send, submit: block ? 'Block them' : 'Let them in', danger: block, cancel: close, ready: () => !!app.value && !!user.value.trim(), run: async () => {
    const o = await send.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said })
  } }, h('p.help', block ? 'The agent ignores them from then on, even where another rule lets them in.' : 'They can message the agent at once, without a code, and it answers them until you remove them.'),
  select({ label: 'Chat app', value: app, options: () => apps().map((a) => ({ value: a.name, title: a.title, group: a.on ? 'Turned on' : 'Turned off' })), help: summary }),
  input({ label: 'Their ID there', value: user, focus: true, help: 'The ID the chat app has for them, not the name it shows.' }), input({ label: 'Name', value: name, help: 'What this list calls them. It may stay empty.' }))))
}

/** The bots a relay connector shares among several agents, and the accounts linked to this one. */
function connector() {
  const status = load(() => ConnectorService.Status({}), { name: 'The relay connector', every: 20_000 })
  return h('div.scroll', show(status, (now) => choose(() => now().configured, (on) => (!on
    ? h('div', empty('No relay connector is set up', 'A relay connector lets several agents answer through one shared bot. Each person links their account to one agent with a code.', h('a.btn', { href: settingLink('gateway.connector') }, 'Set it up')), () => (now().problem ? h('p.help', now().problem) : null))
    : h('div.pad.stack', h('div.row', st(() => (now().revoked ? 'fail' : now().connected ? 'ok' : now().pending ? 'warn' : 'off'), () => (now().revoked ? 'its access was taken back' : now().connected ? 'connected' : now().pending ? 'waiting for its credentials' : 'not connected')), () => (now().exclusive ? tag('carries every chat') : null)),
      () => (now().problem ? note('warn', now().problem) : null), () => (now().exclusive ? h('p.help', 'The connector carries every chat of this profile, so other chat apps stay off.') : null),
      facts([['Accounts are kept by', () => now().managedBy || 'Not known']]),
      each(() => now().apps, (a) => a.platform, (a) => sharedBot(() => a.value, () => status.reload()), () => h('p.help', 'It fronts no chat app yet. The chat apps show once it answered.'))))), { what: 'The relay connector' }))
}

/** @param {() => import('../gen/plugins_connector.js').App} a @param {() => void} again */
function sharedBot(a, again) {
  const { platform } = untrack(a)
  const code = signal(/** @type {import('../gen/plugins_connector.js').RequestLinkResponse | null} */ (null))
  const time = clock()
  const make = act('Make a link code', () => ConnectorService.RequestLink({ platform }), (r) => { if (stayed()) code.value = r; return did() }, {
    confirm: () => ({ title: 'Make a link code?', text: 'The account that sends it to the shared bot is linked to this agent and can message it.', yes: 'Make it' }) })
  const state = load(() => (code.value ? ConnectorService.LinkState({ code: code.value.code }) : null), { name: 'The link code', every: 3000 })
  const revoke = act('Unlink the account', (/** @type {string} */ user) => AccessService.Revoke({ platform, user }), (r) => { again(); return r.still || r.problems.length ? partly(r.still || 'It may still be linked.', { detail: r.problems }) : did('The account is unlinked.') }, {
    confirm: (user) => ({ title: 'Unlink the account?', text: `${user} reaches this agent through the shared bot no more.`, yes: 'Unlink', danger: true }) })
  const can = () => [a().drafts || a().edits ? 'shows a reply as it is written' : '', a().threads ? 'opens threads' : '', a().context ? 'reads what was said around a message in groups' : '', a().inChannel ? 'posts job results in the chat' : '', a().blocks ? 'formats with blocks' : '', a().piiSafe ? 'hides personal details from the agent' : ''].filter(Boolean)
  return h('section.sharedbot', label(() => a().label || platform),
    kv(() => [['Bot', a().botUrl ? linked(a().botUrl) : ''], ['Longest message', a().limit ? `${a().limit} ${a().unit}` : ''], ['Text format', a().dialect], ['It', can().join(', ')], ['Actions', a().ops.join(', ')], ['Tells the agent', a().hint]]),
    each(() => a().accounts, (x) => x.userId, (x) => h('div.row.apart.line', h('div', h('b', () => x.value.name || x.value.userId), h('div.help', () => [x.value.name ? x.value.userId : '', x.value.linkedAt ? `linked ${ago(x.value.linkedAt)}` : ''].filter(Boolean).join(', '))), button({ title: 'Unlink', run: () => { revoke.run(x.peek().userId) } }, { small: true, kind: 'no', action: revoke })), () => h('p.help', 'No account is linked yet.')),
    outcome(revoke),
    h('div.row', button({ title: 'Link an account', run: () => { make.run() } }, { action: make })), outcome(make),
    choose(() => code.value, (c) => (c ? h('div.ask.brackets.ice', h('header', h('i.cut.ice'), h('h2', 'Send this to the bot'), h('span.grow'), h('span.muted', () => (c.expiresAt ? (c.expiresAt.getTime() > time.value ? `runs out in ${span(c.expiresAt.getTime() - time.value)}` : 'ran out') : ''))),
      h('div.pad.stack', text(c.command || c.code, { label: 'The message to send' }), c.botUrl ? h('p.help', 'Open the bot: ', linked(c.botUrl)) : null,
        () => { const s = state.value; if (!s) return state.error ? h('p.e', state.error.message) : null; if (s.state === 'inactive') untrack(again); return s.state === 'refused' ? st('fail', s.reason || 'refused') : s.state === 'pending' ? st('run', 'waits for the message') : st('done', 'used or run out') })) : null)))
}
