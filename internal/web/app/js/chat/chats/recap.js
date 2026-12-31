// What happened in the conversation, every prompt of it, and what it works with.

import { each, h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { computed, signal } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { SessionService } from '../../gen/sessions.js'
import { SURFACE } from '../../link/host.js'
import { load } from '../../link/load.js'
import { search, tabs } from '../../ui/fields.js'
import { ago, moment, number, when as whenOf } from '../../ui/format.js'
import { growing } from '../../ui/list.js'
import { button, empty, kv, label, show, st } from '../../ui/parts.js'
import { reaching } from './reach.js'
import { begins, wordsOf } from '../log/turns.js'
import { factsOf, fresh } from './store.js'
import { count, oneLine } from './words.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */

/** @param {Chat} chat @returns {Child} */
export function recapView(chat) {
  const tab = { get value() { return chat.about.value || 'recap' }, set value(v) { chat.about.value = v === 'recap' ? '' : v } }
  return h('div.recap', { 'data-focus': () => chat.about.value !== 'timeline' }, tabs({ label: 'Recap', value: tab, options: () => [
    { value: 'recap', title: 'What happened', view: () => happened(chat) },
    { value: 'timeline', title: 'Timeline', view: () => timeline(chat) },
    { value: 'inventory', title: 'Works with', view: () => inventory(chat) },
  ] }))
}

const mine = (/** @type {Chat} */ chat) => (/** @type {string[]} */ ids) => !ids.length || ids.includes(chat.id)
const none = () => h('div.pad', h('p.help', 'Nothing was said here yet.'))
const part = (/** @type {string} */ title, /** @type {Child[]} */ ...children) => h('section.rpart', label(title), children)

/** What the person wrote last. The server's recap also takes what icebath itself put in, such as that a subagent finished. @param {Chat} chat */
function asked(chat) {
  const last = chat.now.entries.value.findLast((e) => begins(e.message) && !e.message?.once)?.message
  return last ? oneLine(wordsOf(last)) : ''
}

/** @param {Chat} chat */
function happened(chat) {
  const now = clock(30_000)
  const since = () => factsOf(chat)?.since() ?? 0
  const at = () => ({ sessionId: chat.id, profile: chat.profile })
  const lately = fresh(load(() => (chat.id && since() ? AgentService.Visit({ ...at(), since: new Date(since()) }) : null), { name: 'What happened since' }), mine(chat))
  const all = fresh(load(() => (chat.id ? AgentService.Visit(at()) : null), { name: 'What happened' }), mine(chat))
  const recap = fresh(load(() => (chat.id ? SessionService.Recap({ id: chat.id, profile: chat.profile }) : null), { name: 'The recap' }), mine(chat))
  // The server writes each line as a name and a value. The title and the ID stand over the conversation already.
  const lines = (/** @type {import('../../gen/plugins_agent.js').VisitResponse} */ v) => kv(v.lines.map((l) => { const i = l.indexOf(': '); return /** @type {[string, Child]} */ (i < 0 ? ['', l] : [l.slice(0, i), l.slice(i + 2)]) }).filter(([, value]) => value !== v.sessionId && value !== v.title))
  return when(() => !!chat.id, () => h('div.pad.rparts',
    when(() => since() > 0, () => part('Since you were here', h('p.help', () => ago(new Date(since()), now.value)), show(lately, (v) => h('div', () => (v().messages ? lines(v()) : h('p.help', 'Nothing new.'))), { what: 'What happened since' }))),
    part('Said last', show(recap, (r) => h('div', () => {
      const { lastReply } = r()
      const lastAsk = asked(chat)
      return lastAsk || lastReply ? kv([['You', lastAsk], ['The agent', lastReply]]) : h('p.help', 'Nothing yet.')
    }), { what: 'The recap' })),
    part('The whole conversation', show(all, (v) => h('div', () => lines(v())), { what: 'What happened' })),
    () => { const r = recap.value; return r?.tools.length ? part('Tools lately', kv(r.tools.map((t) => [t.name, count(t.calls, 'call')]))) : null },
    () => { const r = recap.value; return r?.files.length ? part('Files lately', h('ul.files-lately', r.files.map((f) => h('li', f)))) : null }), none)
}

/** @param {Chat} chat */
function timeline(chat) {
  const query = signal('')
  const read = fresh(load(async (call) => {
    if (!chat.id) return { entries: [], total: 0 }
    const { id, profile } = chat
    const entries = []
    let after = 0, total = 0
    do {
      const page = await call(SessionService.Timeline({ id, profile, after }))
      entries.push(...page.entries)
      total = page.total
      after = page.more ? page.next : 0
    } while (after)
    return { entries, total }
  }, { name: 'The timeline' }), mine(chat))
  /** @type {HTMLElement} */
  let el
  return when(() => !!chat.id, () => show(read, (now) => {
    const found = computed(() => { const w = query.value.toLowerCase().split(/\s+/).filter(Boolean); return now().entries.filter((/** @type {import('../../gen/sessions.js').TimelineEntry} */ e) => w.every((x) => e.preview.toLowerCase().includes(x))) })
    const { some, end, more } = growing(() => found.value)
    return h('div', h('div.pad', search({ value: query, label: 'Find a prompt', focus: true, ondown: () => /** @type {HTMLElement | null} */ (el.querySelector('[data-row]'))?.focus() }), h('p.help', () => `${count(now().total, 'prompt')}. Enter shows one in the conversation.`)),
      h('div.crows', { 'data-rows': '', onfocusin: reaching(more), role: 'group', 'aria-label': 'Prompts', ref: (/** @type {any} */ x) => { el = x } }, each(some, (e) => e.slot, (e) => h('button.crow.moment', { type: 'button', 'data-row': '', tabindex: -1, onclick: () => chat.open({ id: chat.id, profile: chat.profile, message: e.peek().message }) },
        h('span.what', () => (e.value.summary ? [h('span.tag', 'summary'), ' '] : null), () => e.value.preview || 'A message without text'), h('span.muted', { title: () => moment(e.value.time) }, () => whenOf(e.value.time))), () => h('p.help.pad', () => (query.value ? 'No prompt has these words.' : 'Nothing was asked here yet.'))), end))
  }, { what: 'The timeline' }), none)
}

/** The marks for the states of an MCP server. @type {Record<string, 'ok' | 'run' | 'fail' | 'off'>} */
const SERVERS = { connected: 'ok', connecting: 'run', failed: 'fail' }

/** @param {Chat} chat */
function inventory(chat) {
  const read = load(() => SessionService.Inventory({ id: chat.id, profile: chat.profile, ...(chat.id ? {} : { directory: chat.start.value.directory, platform: SURFACE }) }), { topics: ['skills'], name: 'What the conversation works with' })
  const groups = (/** @type {string} */ title, /** @type {readonly import('../../gen/sessions.js').InventoryGroup[]} */ all) => {
    const n = all.reduce((sum, g) => sum + g.items.length, 0)
    return n ? h('details', h('summary', `${title}, ${number(n)}`), kv(all.map((g) => [g.name || 'Others', g.items.join(', ')]))) : null
  }
  return show(read, (now) => h('div.pad.rparts', () => {
    const i = now()
    return [
      part('It runs on', kv([['Model', i.model], ['Provider', i.provider], ['Context window', i.contextLength ? `${number(i.contextLength)} tokens` : ''], ['Folder', i.directory], ['Branch', i.branch], ['Project', i.project?.name ?? ''], ['icebath', [i.version, i.releaseDate].filter(Boolean).join(', ')]]),
        i.updateBehind ? h('p.help', st('warn', `${count(i.updateBehind, 'release')} behind`), i.updateCommand ? [' ', h('code', i.updateCommand)] : null) : null),
      i.mcpServers.length ? part('MCP servers', i.mcpServers.map((s) => h('div.line.row.apart', h('b', s.name), st(SERVERS[s.status] ?? 'off', `${s.status}, ${count(s.tools, 'tool')}`), s.error ? h('p.help', s.error) : null))) : null,
      i.unknownToolsets.map((t) => h('p.help', st('warn', `Nothing provides the toolset ${t}, which the settings name.`))),
      part('It can use', groups('Tools', i.tools) ?? h('p.help', 'No tools.'), groups('Skills', i.skills), i.warnings.length ? h('details', h('summary', `Warnings, ${number(i.warnings.length)}`), i.warnings.map((w) => h('p.help', st('warn', w)))) : null,
        i.systemPrompt ? h('details', h('summary', 'Instructions to the model'), h('pre.code', { tabindex: 0, 'aria-label': 'Instructions to the model' }, i.systemPrompt)) : null),
    ]
  }), { what: 'What the conversation works with', idle: () => empty('Nothing to show') })
}
