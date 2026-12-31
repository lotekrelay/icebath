// The column on the left: a new conversation, the search, and every conversation with what it is doing.

import { h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { draft } from '../../core/store.js'
import { drawer } from '../../shell/layout.js'
import { search, toggle } from '../../ui/fields.js'
import { intoList } from '../../ui/list.js'
import { dialog, menu } from '../../ui/overlay.js'
import { number } from '../../ui/format.js'
import { button, iconButton, st } from '../../ui/parts.js'
import { adopting, importing } from './bring.js'
import { shownIn } from './deeds.js'
import { conditionFields, filtering } from './filter.js'
import { closing } from './leaving.js'
import { notices } from './notices.js'
import { roll } from './roll.js'
import { rows } from './rows.js'

const NONE = { children: false, jobs: false }

/**
 * The column on the left: a new conversation, the search, and every conversation with what it is doing.
 * @param {{ visit: import('../../shell/registry.js').Visit, current: () => import('../chat.js').Chat, open: (to: { id: string, profile: string, message?: number }) => void, beside: (to: { id: string, profile: string }) => void }} o
 *   current is the active conversation.
 * @returns {import('../../core/dom.js').Child}
 */
export function chatList({ current, open: go, beside: besides }) {
  notices()
  const query = signal(''), alone = signal(false), now = clock(30_000)
  const values = draft('chat filter', /** @type {Record<string, string>} */ ({})), extra = draft('chat filter more', NONE)
  const filter = filtering(values)
  const narrowed = () => filter.on() || extra.value.children || extra.value.jobs
  const clear = () => { filter.clear(); extra.value = NONE }
  // On a narrow window the column is a drawer, which is done once a conversation is chosen.
  const open = (/** @type {{ id: string, profile: string, message?: number }} */ to) => { drawer.value = ''; go(to) }
  const beside = (/** @type {{ id: string, profile: string }} */ to) => { drawer.value = ''; besides(to) }
  const all = roll({ query: () => query.value, filter: filter.filter, extra: () => extra.value, alone: () => alone.value, now: () => now.value })
  effect(() => { if (!all.without()) alone.value = false })
  /** @type {HTMLElement} */
  let list
  const line = (/** @type {'children' | 'jobs'} */ k, /** @type {string} */ title, /** @type {string} */ about) =>
    h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, bare: true, on: () => extra.value[k], run: (on) => { extra.value = { ...extra.peek(), [k]: on } } }))
  const narrow = () => dialog('Filter the conversations', (close) => h('div.confirm',
    conditionFields(filter, values, { focus: true }),
    h('div.switches', line('children', 'With subagents', 'The conversations the agent started for a part of its work.'), line('jobs', 'With scheduled jobs', 'What a schedule started.')),
    h('p.help', { role: 'status' }, () => filter.summary()),
    h('div.row.acts', button({ title: 'Show them', run: close }, { kind: 'go' }), button({ title: 'Clear the filter', run: clear }, { kind: 'ghost' }))), { wide: true })
  const more = () => [
    { title: 'Filter', run: narrow },
    { title: 'Select several', run: () => current().show('chats', '') },
    { title: 'Import an export', run: importing },
    { title: 'Take over from another agent', run: () => adopting({ open, shows: () => shownIn(current()) }) },
    { title: 'Before you close this window', run: closing },
  ]
  return h('div.chatside',
    h('div.sidetop',
      h('div.row', button({ title: 'New conversation', key: 'n', group: 'Conversations', hidden: true, run: () => open({ id: '', profile: '' }) }, { class: 'new' }),
        iconButton('more', 'Filter, import and more', (e) => menu(/** @type {Element} */ (e.currentTarget), more), { 'aria-haspopup': 'menu' })),
      search({ value: query, label: 'Find a conversation', ondown: () => intoList(list) }),
      when(narrowed, () => h('div.row.apart.narrowed', h('button.link.clip', { type: 'button', title: 'Change the filter', onclick: narrow }, () => [filter.summary(), extra.value.children ? 'with subagents' : '', extra.value.jobs ? 'with scheduled jobs' : ''].filter(Boolean).join(', ') || 'The filter needs a look'),
        h('button.link', { type: 'button', onclick: clear }, 'Clear'))),
      when(() => all.without() > 0, () => h('button.alone', { type: 'button', 'aria-pressed': () => String(alone.value), title: 'They work or wait, and no window has them open', onclick: () => { alone.value = !untrack(() => alone.value) } },
        st('run', () => `${number(all.without())} without a window`), h('span.muted', () => (alone.value ? 'Show all' : 'Show'))))),
    rows({ all, now: () => now.value, current, open, beside, narrowed, ref: (el) => { list = el } }))
}
