// One setting on one line, and its editor under it when the line is open.

import { h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { Apply, Kind, Source } from '../gen/config.js'
import { toggle } from '../ui/fields.js'
import { actIn, here, press } from '../link/here.js'
import { icon } from '../ui/icons.js'
import { inline, kv, st } from '../ui/parts.js'
import { editor, shownValue, takeBack, turn, use, valueOf } from './editors.js'
import { settingLink } from '../shell/nav.js'
import { pageOf } from '../shell/registry.js'
import { homeOf } from './home.js'
import { schema } from './schema.js'

/** @typedef {import('./schema.js').Setting} Setting */

const applies = { [Apply.NEXT_MESSAGE]: 'From the next message', [Apply.NEW_SESSIONS]: 'In new conversations', [Apply.RESTART]: 'After the server restarts' }
const sources = { [Source.FILE]: 'The settings file', [Source.ENVIRONMENT]: 'An environment variable', [Source.MANAGED]: 'An administrator' }

/**
 * @param {() => Setting} setting
 * @param {{ open?: { value: boolean }, query?: () => string, inner?: boolean, use?: import('./editors.js').Use }} [options] open says whether the editor shows. inner is a
 *   field of a table's entry.
 */
export function settingRow(setting, { open = signal(false), query = () => '', inner = false, use: given } = {}) {
  const u = given ?? use(setting)
  const s = setting()
  const key = s.key
  const plainToggle = s.kind === Kind.TOGGLE && !s.secret && !s.custom
  // A save that still runs decides what the setting is, so a key pressed right after it waits for it.
  const back = async () => { const by = press(); await u.idle(); if (by.at !== here.at) return; const now = untrack(setting); if (now.changed && !now.locked && !now.custom) actIn(by, () => takeBack(u)) }
  return h('div.set', { data: { key }, class: { chg: () => setting().changed, open: () => open.value, err: () => !!u.problem.value || setting().invalid } },
    h('div.l', {
      role: 'button', 'data-row': '', tabindex: -1, 'aria-expanded': () => String(open.value), 'aria-label': () => `${setting().title}: ${shownValue(setting())}`,
      onclick: (/** @type {Event} */ e) => { if (!(/** @type {Element} */ (e.target)).closest('.sw')) open.value = !open.value },
      onkeydown: (/** @type {KeyboardEvent} */ e) => {
        if (e.target !== e.currentTarget) return
        if (e.key === 'Enter') { e.preventDefault(); open.value = !open.value; const row = /** @type {Element} */ (e.currentTarget).parentElement; if (open.value) queueMicrotask(() => /** @type {HTMLElement | null} */ (row?.querySelector('.ed [data-focus],.ed input,.ed button'))?.focus()) }
        else if (e.key === ' ' && plainToggle && !setting().locked) { e.preventDefault(); const by = press(); u.idle().then(() => { if (by.at === here.at) actIn(by, () => turn(u, valueOf(untrack(setting)) !== true)) }) }
        else if (e.key === 'Delete') { e.preventDefault(); back() }
      },
    }, h('span.ti.clip', () => found(setting().title, query())),
    h('span.va', plainToggle ? toggle({ label: s.title, tab: false, on: () => valueOf(setting()) === true, run: (on) => { turn(u, on) }, disabled: () => !!setting().locked || u.pending() })
      : () => (setting().invalid ? st('fail', setting().shown) : h('span.clip', shownValue(setting())))),
    h('span.de.clip', () => found(setting().description, query())), h('span.tg', icon('right'))),
    when(() => open.value, () => h('div.ed', {
      // Esc leaves the editor for its line first. An editor with something typed takes the first Esc for itself.
      onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); const row = /** @type {HTMLElement} */ (/** @type {Element} */ (e.currentTarget).previousElementSibling); open.value = false; row.focus() } },
    }, h('div', editor(u), () => (setting().invalid ? h('p.e', st('fail', 'Not valid', { bare: true }), h('span', 'The saved value is not valid, so the default is in use.')) : null), () => (setting().help ? h('p.help.about', inline(setting().help)) : null)),
    kv(() => {
      const now = setting(), scope = schema().source.value?.scopes.find((/** @type {any} */ x) => x.scope === now.scope)
      return [
        inner ? ['', ''] : ['Key', now.key],
        ['Default', now.defaultShown || now.changed ? [now.defaultShown || (now.secret ? 'Not set' : now.zero), now.changed && !now.locked && !now.custom ? h('button.link.use', { type: 'button', onclick: back }, 'Use it') : null] : ''],
        ['Takes', now.bounds || (now.starts.length ? `Text that starts with ${now.starts.join(' or ')}` : '')],
        ['Applies', applies[/** @type {keyof typeof applies} */ (now.apply)] ?? 'At once'],
        ['Reaches', inner || !scope ? '' : h('span', { title: scope.description }, scope.title)],
        ['Set by', sources[/** @type {keyof typeof sources} */ (now.source)] && now.source !== Source.FILE ? sources[/** @type {keyof typeof sources} */ (now.source)] : ''],
        [now.source === Source.ENVIRONMENT || !now.variable ? 'Variable' : 'Missing', now.variable || now.env.join(', ')],
        ['Follows', now.from && !now.changed ? (now.from === 'computer' ? 'The server\'s computer' : now.from) : ''],
        ['Command', now.slash ? `/${now.slash}` : ''],
        ['Skill', now.skill],
      ]
    }))))
}

/**
 * A setting that is at home on another page, in a list over all of them: what it is and has, as a link to where it is changed.
 * @param {() => Setting} setting @param {{ query?: () => string }} [options]
 */
export function awayRow(setting, { query = () => '' } = {}) {
  const { key } = setting()
  const page = homeOf(key), place = page && pageOf(page.id)?.place
  const where = !page ? '' : !place || place.title === page.title ? page.title : `${place.title} / ${page.title}`
  return h('div.set.away', { data: { away: key }, class: { chg: () => setting().changed, err: () => setting().invalid } },
    h('a.l', { href: () => settingLink(key), 'data-row': '', tabindex: -1, 'aria-label': () => `${setting().title}: ${shownValue(setting())}. Open it in ${where}` },
      h('span.ti.clip', () => found(setting().title, query())), h('span.va', () => (setting().invalid ? st('fail', setting().shown) : h('span.clip', shownValue(setting())))),
      h('span.de.clip', h('span.tag', where), ' ', () => found(setting().description, query())), h('span.tg', icon('right'))))
}

/** Text with the words that were searched for marked. @param {string} text @param {string} query */
export function found(text, query) {
  const words = query.toLowerCase().split(/\s+/).filter((w) => w.length > 1)
  if (!words.length) return text
  const at = new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})`, 'ig')
  return text.split(at).map((part, i) => (i % 2 ? h('mark', part) : part))
}
