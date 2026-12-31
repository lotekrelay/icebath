// The bots: agents that people and other agents message by a handle, here and on other icebaths. And the bots of this agent in the chat apps,
// which are made at the app's vendor and set up on the Chat apps page.

import { choose, each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { draft } from '../core/store.js'
import { BotsService } from '../gen/plugins_bots.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { stayed } from '../link/here.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { openChat, openPage } from '../shell/nav.js'
import { settingsForm } from '../settingsform/form.js'
import { form, input, segments, select, tabs } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { browse, table } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, empty, facts, iconButton, kv, label, note, outcome, show, st, tag } from '../ui/parts.js'
import { address } from '../core/router.js'
import { gateway, markOf, setups, turning } from './chatapps.js'
import { reveal } from '../ui/reveal.js'
import { prose } from './prose.js'
import { field } from './writing.js'

/** @typedef {import('../gen/plugins_bots.js').Bot} Bot */
/** @typedef {import('../gen/plugins_bots.js').Message} Message */
/** @typedef {import('../gen/plugins_bots.js').WatchResponse} Watched */

export const SECTIONS = ['bots']

/** The marks of the states the server documents. */
const states = /** @type {Record<string, import('../ui/parts.js').Mark>} */ ({ idle: 'ok', working: 'run', waiting_approval: 'need', waiting_clarify: 'need', paused: 'warn',
  queued: 'off', claimed: 'on', waiting_on_you: 'need', running: 'run', settled: 'done', failed: 'fail', cancelled: 'off', refused: 'fail', ambiguous: 'warn' })
const spoken = /** @type {Record<string, string>} */ ({ waiting_approval: 'waits for an approval', waiting_clarify: 'waits for an answer', waiting_on_you: 'waits for you', settled: 'answered', ambiguous: 'not known if it arrived' })
/** @param {string} s */
const words = (s) => spoken[s] ?? s.replace(/_/g, ' ')
/** Whether a message still is on its way. @param {Message} m */
const open = (m) => m.status === 'queued' || m.status === 'running'

/** @param {import('../shell/registry.js').Visit} visit */
export function botsPage(visit) {
  const view = visit.param('view', 'bots')
  const roster = live(() => BotsService.Watch({}), { name: 'The bots' })
  const now = () => roster.value?.roster
  return layout({
    head: pageHead({ title: 'Bots', about: 'Agents people and other agents message by their handle', actions: button({ title: 'Add a bot', key: 'n', run: () => adding(now()?.others ?? [], (bot) => visit.go(bot)) }, { kind: 'go' }) }),
    main: [
      h('div.set-h', segments({ label: 'Which bots', value: view, options: [{ value: 'bots', title: 'Agents' }, { value: 'apps', title: 'In chat apps' }, { value: 'settings', title: 'Settings' }] })),
      choose(() => view.value, (part) => (part === 'apps' ? inApps() : part === 'settings' ? settingsForm({ visit }) : show(roster, () => [
        () => (now()?.unreached ?? []).map((u) => note('warn', `${u.peer} did not give its bots. ${u.why}`)),
        browse({
          label: 'Bots', items: () => now()?.bots ?? [], key: (b) => b.handle, chosen: visit.item, focus: true, need: (b) => !!b.standing?.paused,
          row: (b) => [h('b', () => `@${b().handle}`), st(() => states[b().chat?.state ?? ''] ?? (b().online === false ? 'off' : 'ok'), () => (b().standing?.paused ? 'paused' : b().online === false ? 'away' : b().chat ? words(b().chat?.state ?? '') : b().peer || b().link ? 'elsewhere' : 'ready')),
            h('span.muted.clip', () => b().role || b().name), h('span.muted', () => { const n = (b().standing?.queued ?? 0) + (b().standing?.running ?? 0); return n ? `${n} open` : b().self ? 'this one' : '' })],
          detail: (b) => botDetail(b, visit),
          empty: () => empty('No bot yet', 'A bot is an agent of this icebath, with its own settings and memory, that others message by its handle.', button({ title: 'Add a bot', run: () => adding(now()?.others ?? [], (bot) => visit.go(bot)) }, { kind: 'go' })),
        })], { what: 'The bots' }))),
    ],
  })
}

/** @param {() => Bot} listed @param {import('../shell/registry.js').Visit} visit */
function botDetail(listed, visit) {
  const { handle } = untrack(listed)
  const watched = live(() => BotsService.Watch({ bot: handle }), { name: `The bot ${handle}`, start: () => /** @type {Watched | undefined} */ (undefined), take: (held, m) => (m.bot ? m : held ?? m), final: ['not_found'] })
  const bot = () => watched.value?.bot?.bot ?? listed()
  const here = !untrack(listed).peer && !untrack(listed).link
  const time = clock(5000)
  const send = act('Send the message', (/** @type {string} */ text) => BotsService.Send({ bot: handle, text }), (a) => (a.existed ? nothing('It was sent already.') : did()))
  const chat = act('Open its conversation', () => BotsService.Chat({ bot: handle }), (a) => { openChat({ session: a.session, profile: a.profile }); return did() })
  const fresh = act('Start it afresh', () => BotsService.Fresh({ bot: handle }), (a) => (a.existed ? did('Its next message starts a new conversation. The old one is in the archive.') : nothing('It has no conversation yet.')), {
    confirm: () => ({ title: `Start @${handle} afresh?`, text: 'Its conversation goes to the archive, and it remembers nothing of it in the next one.', yes: 'Start afresh' }) })
  const unpause = act('Let messages in', () => BotsService.Unpause({ bot: handle }), (a) => (a.paused ? did('Messages of other bots reach it again.') : nothing('It was not paused any more.')))
  const remove = act('Remove the bot', () => BotsService.Remove({ bot: handle }), () => { visit.item.value = ''; return did(`@${handle} is no bot any more. Its profile and its conversation stay.`) }, {
    confirm: () => ({ title: `Remove @${handle}?`, text: 'Nobody can message it by its handle then. Its profile and its conversation stay, and you can add it again.', yes: 'Remove', danger: true }) })
  /** Messages before the ones the stream carries. @type {import('../core/signal.js').Signal<Message[]>} */
  const older = signal(/** @type {Message[]} */ ([]))
  const over = signal(false)
  const all = computed(() => { const newest = watched.value?.bot?.messages ?? [], known = new Set(newest.map((m) => m.id)); return [...newest, ...older.value.filter((m) => !known.has(m.id))] })
  const more = act('Read older messages', () => BotsService.Messages({ bot: handle, limit: 30, before: all.peek().at(-1)?.created ?? undefined }), (a) => { if (!stayed()) return did(); older.update((o) => [...o, ...a.messages.filter((m) => !o.some((x) => x.id === m.id))]); over.value = a.messages.length < 30; return did() })
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', `@${handle}`), () => (bot().self ? tag('this profile', { ice: true }) : null), () => (bot().peer ? tag(`on ${bot().peer}`) : bot().link ? tag(bot().linkLabel || bot().link) : null)), h('div.row',
      here ? [button({ title: 'Open its conversation', key: 'o', run: () => { chat.run() } }, { action: chat }), iconButton('more', `More for ${handle}`, (e) => menu(/** @type {Element} */ (e.currentTarget), () => [{ title: 'Change its title', run: () => titling(untrack(bot)) }, { title: 'Start it afresh', run: () => { fresh.run() } }, { title: 'Remove the bot', danger: true, run: () => { remove.run() } }]))] : null)),
    h('p.help', () => bot().description || bot().role || 'It has no description yet.')),
    outcome(chat), outcome(fresh), outcome(remove), outcome(unpause),
    when(() => !!bot().standing?.paused, () => note('warn', h('div.row.apart', h('span', () => `Bots kept answering each other, so messages of other bots are refused until ${moment(bot().standing?.paused)}.`), button({ title: 'Let messages in now', run: () => { unpause.run() } }, { small: true, action: unpause })))),
    () => (watched.state === 'ended' && watched.error ? note('warn', watched.error.message) : null),
    here ? facts([['Is', () => (bot().chat ? words(bot().chat?.state || 'idle') : 'ready')], ['Waiting messages', () => String(bot().standing?.queued ?? 0)], ['Title', () => bot().title || 'None'], ['Works on', () => bot().standing?.working || 'Nothing else'], ['Knows its team', () => (bot().teammate ? 'Yes' : 'No')]]) : null,
    tabs({ label: `About ${handle}`, value: visit.param('tab', 'messages'), options: () => [
      { value: 'messages', title: 'Messages', view: () => h('div.talkcol',
        h('div.scroll.pad', show(watched, () => h('div.msgs', each(() => all.value, (m) => m.id, (m) => letter(() => m.value, visit), () => h('p.help', `Nobody messaged @${handle} yet.`)),
          when(() => all.value.length >= 20 && !over.value, () => h('div.row', button({ title: 'Older messages', run: () => { more.run() } }, { small: true, action: more }))), outcome(more)), { what: 'The messages' })),
        field({ text: draft(`bot ${handle}`, ''), label: `Message @${handle}`, action: send, send: (text) => send.run(text) })) },
      ...(here ? [{ value: 'team', title: 'Its open messages', view: () => deliveries(handle, time) }] : []),
    ] }),
  ]
}

/** One message and what came of it. @param {() => Message} m @param {import('../shell/registry.js').Visit} visit */
function letter(m, visit) {
  const { id } = untrack(m)
  const stop = act('Stop the message', () => BotsService.Stop({ id }), (a) => did(a.message ? `It is ${words(a.message.status)}.` : ''))
  const again = act('Send it again', () => BotsService.Resend({ id }), () => did('It is sent again, as a new message.'))
  return h('article.msg', h('header.row.apart', h('div.row', h('b', () => (m().fromKind === 'person' ? m().from : `@${m().from}`)), h('span.muted', () => `to @${m().to}`), st(() => states[m().status] ?? 'on', () => (open(m()) && m().state ? words(m().state) : m().silent ? 'read, no reply' : words(m().status))), h('time.muted', { title: () => moment(m().created) }, () => ago(m().created))),
    h('div.row', when(() => open(m()), () => button({ title: 'Stop', run: () => { stop.run() } }, { small: true, kind: 'no', action: stop })), when(() => ['failed', 'refused', 'cancelled'].includes(m().status) && m().reason !== 'unknown_outcome', () => button({ title: 'Send again', run: () => { again.run() } }, { small: true, action: again })), button({ title: 'Details', run: () => about(id) }, { small: true, kind: 'ghost' }))),
  h('div.asked', () => reveal(m().text)), () => (m().reply ? h('div.answer', prose(m().reply)) : null),
  () => (m().reasonWords || m().error ? h('p.outcome', { class: m().status === 'cancelled' ? '' : 'bad' }, st(m().status === 'cancelled' ? 'on' : 'fail', 'Why', { bare: true }), h('span', [m().reasonWords, m().error].filter((x, i, all) => x && all.indexOf(x) === i).join(' '))) : null), outcome(stop), outcome(again))
}

/** Everything the server keeps of a message. It is read again until the message ended. @param {string} id */
function about(id) {
  dialog('About this message', () => {
    const one = load(() => BotsService.Message({ id }), { name: 'The message', every: 2000 })
    return h('div.confirm', show(one, (now) => {
      const m = () => /** @type {Message} */ (now().message)
      return [h('div.row', st(() => states[m().status] ?? 'on', () => words(m().status))), kv(() => [['From', m().from], ['Sent by', m().fromKind], ['To', `@${m().to}`], ['Kind', m().category], ['Written', moment(m().created)], ['Started', moment(m().started)], ['Ended', moment(m().ended)],
        ['Took', m().started && m().ended ? span(/** @type {Date} */ (m().ended).getTime() - /** @type {Date} */ (m().started).getTime()) : ''], ['Runs out', open(m()) ? moment(m().until) : ''], ['Tries', m().tries ? String(m().tries) : ''], ['Stopped because', m().stop], ['Why', m().reasonWords || m().error], ['Message ID', h('code', m().id)],
        ['Conversation', m().session && m().target ? h('button.link', { type: 'button', onclick: () => openChat({ session: m().session, profile: m().target }) }, 'Open it') : '']])]
    }, { what: 'The message' }))
  })
}

/** What the teammates of a bot do with what it sent them. @param {string} handle @param {{ value: number }} time */
function deliveries(handle, time) {
  const list = load(() => BotsService.Deliveries({ bot: handle }), { name: 'What it waits for', every: 4000 })
  return h('div.scroll', show(list, (now) => table({
    label: 'Messages without an answer', items: () => now().deliveries, key: (d) => d.id, open: (d) => about(d.id),
    columns: [{ title: 'To', class: 'name', cell: (d) => () => `@${d().targetHandle || d().target}` }, { title: 'State', cell: (d) => st(() => states[d().state] ?? 'on', () => (d().waitingOn === 'approval' ? 'waits for your approval' : d().waitingOn === 'clarify' ? 'waits for your answer' : words(d().state))) },
      { title: 'Message', class: 'desc', wide: true, cell: (d) => h('span.clip', () => d().reasonWords || d().error || d().preview) }, { title: 'Since', right: true, cell: (d) => () => ago(d().since, time.value) }],
    empty: () => h('p.help', `Everything @${handle} asked its teammates is answered.`),
  }), { what: 'What it waits for' }))
}

/** @param {string[]} others @param {(handle: string) => void} done */
function adding(others, done) {
  const name = signal(others[0] ?? ''), title = signal('')
  let handle = ''
  const add = act('Add the bot', () => BotsService.Add({ name: name.peek(), title: title.peek().trim() }), (a) => { handle = a.bot?.handle ?? ''; return did(a.existed ? `@${handle} was a bot already. Its title is saved.` : `@${handle} can be messaged now.`) })
  dialog('Add a bot', (close) => (others.length ? h('div.confirm', form({ action: add, submit: 'Add it', cancel: close, ready: () => !!name.value, run: async () => {
    const o = await add.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said })
    done(handle)
  } }, h('p.help', 'A bot is one of this icebath\'s profiles, with its own settings, keys and memory. Others message it by its handle.'),
  select({ label: 'Profile', value: name, focus: true, options: () => others.map((p) => ({ value: p, title: p })) }), input({ label: 'Title', value: title, help: 'What people see beside the handle. It may stay empty.' })))
    : h('div.confirm', h('p.prose', 'Every profile of this icebath is a bot already. Make a profile first: it gets its own settings, keys and memory.'), h('div.row.acts', button({ title: 'Make a profile', run: () => { close(); openPage('profiles') } }, { kind: 'go' }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))))
}

/** @param {Bot} bot */
function titling(bot) {
  const title = signal(bot.title)
  const save = act('Change the title', () => BotsService.Add({ name: bot.profile, title: title.peek().trim() }), (a) => did(a.bot?.title ? `It is shown as ${a.bot.title}.` : 'It has no title any more.'))
  dialog(`The title of @${bot.handle}`, (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => title.value.trim() !== bot.title, run: async () => { const o = await save.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } },
    input({ label: 'Title', value: title, focus: true, help: 'Empty takes it away.' }))))
}

/** The bots this agent has in the chat apps, one for each app whose vendor wants one made. */
function inApps() {
  const apps = setups(), links = gateway(), turn = turning()
  return [outcome(turn), h('div.scroll', show(apps, (now) => {
    const all = () => now().apps.filter((a) => a.material)
    const link = (/** @type {string} */ name) => links.value?.apps.find((a) => a.name === name)
    return table({
      label: 'Bots in chat apps', items: all, key: (a) => a.name, open: (a) => openPage('chat-apps', a.name, { tab: 'setup' }),
      columns: [{ title: 'Chat app', class: 'name', cell: (a) => () => a().title }, { title: 'State', cell: (a) => st(() => markOf(link(a().name)), () => link(a().name)?.standing ?? '') }, { title: 'Account', wide: true, cell: (a) => () => link(a().name)?.account ?? '' },
        { title: 'What is missing', class: 'desc', wide: true, cell: (a) => () => a().missing }, { title: '', right: true, cell: (a) => h('a.btn.sm', { href: address('chat-apps', untrack(a).name, { tab: 'setup' }), 'aria-label': `${untrack(a).title}: set up its bot` }, () => (a().ready ? 'Open' : 'Create it')) }],
      empty: () => empty('No chat app here needs a bot of its own'),
    })
  }, { what: 'The chat apps' }))]
}
