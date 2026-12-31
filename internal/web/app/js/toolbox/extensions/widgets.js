// The widgets of the profile: what each shows and takes, and the one that is open. A widget opens because the person asked, here or with its command.

import { choose, h, when } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { WidgetService } from '../../gen/extensions.js'
import { Mode } from '../../gen/extensions_protocol.js'
import { act } from '../../link/act.js'
import { did, failed, note as said } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { form, input } from '../../ui/fields.js'
import { span } from '../../ui/format.js'
import { browse } from '../../ui/list.js'
import { button, empty, facts, note, show, st } from '../../ui/parts.js'
import { goOn, stays } from '../skills/shared.js'
import { known, widgetKey, widgets } from './shared.js'
import { widgetStage } from './widget.js'

/** @typedef {import('../../gen/extensions.js').Widget} Widget */
/** @typedef {import('../../gen/extensions_protocol.js').WidgetState} State */

/** @param {import('../../shell/registry.js').Visit} visit @param {() => void} look Leads to the catalog. */
export function widgetsPart(visit, look) {
  const list = widgets(), argument = visit.param('open'), picked = visit.param('widget')
  /** The widget that is open, which is what the address names. */
  const open = () => (visit.item.value.includes('/') ? visit.item.value : '')
  /** Why the last one closed, by its key. */
  const ended = signal({ key: '', why: '' })
  /** An address that opened a widget names no part of the page, so the part is kept when the widget goes. */
  const leave = () => { visit.param('tab').value = 'widgets'; argument.value = ''; visit.item.value = '' }
  const close = (/** @type {string} */ key, /** @type {string} */ why) => { ended.value = { key, why }; picked.value = key; leave() }
  const chosen = { get value() { return open() || picked.value }, set value(key) { if (open() && key !== open()) leave(); picked.value = key; ended.value = { key: '', why: '' } } }
  const listed = computed(() => new Map((list.value?.widgets ?? []).map((w) => [widgetKey(w), w])))
  const mode = computed(() => listed.value.get(open())?.spec?.mode ?? '')
  // One that leaves the list, or takes keys in another way than before, is closed.
  let was = { key: '', mode: '' }
  effect(() => {
    const now = { key: open(), mode: mode.value }
    if (now.key && now.key === was.key && was.mode && now.mode !== was.mode) untrack(() => close(now.key, now.mode ? 'It changed the way it takes keys, so it was closed. Open it again.' : 'Its extension was turned off, stopped or removed.'))
    was = now
  })
  const start = (/** @type {Widget} */ w, /** @type {string} */ text) => { ended.value = { key: '', why: '' }; visit.go(widgetKey(w), { tab: 'widgets', ...(text ? { open: text } : {}) }) }
  return h('div.tabfill', show(list, (now) => [
    when(() => !!open() && !listed.value.has(open()), () => h('div.inset.inset-first', note('warn', h('strong', () => `${open()} is not there. `), 'Its extension may still be starting, and it opens once it is. It may also be turned off or removed.'))),
    () => (!open() && ended.value.key && !listed.value.has(ended.value.key) ? h('div.inset.inset-first', note('warn', h('strong', `${ended.value.key} was closed. `), ended.value.why)) : null),
    browse({
      label: 'Widgets', items: () => now().widgets, key: widgetKey, chosen, focus: /** @type {any} */ (() => !open()), commands: (w) => (open() === widgetKey(w) ? [] : [{ title: 'Open it', key: 'w', run: () => start(w, typedFor(w).value.trim()) }]),
      row: (w) => [h('b.clip', () => `/${w().spec?.id}`), st(() => (open() === widgetKey(w()) ? 'on' : 'off'), () => (open() === widgetKey(w()) ? 'open' : 'closed')), h('span.muted.clip', () => w().spec?.help)],
      detail: (w) => choose(() => (open() === widgetKey(w()) ? `open ${argument.value}` : ''), (at) => (at ? opening(untrack(w), untrack(() => argument.value), (why) => close(widgetKey(untrack(w)), why), (text) => start(untrack(w), text)) : card(w, () => (ended.value.key === widgetKey(w()) ? ended.value.why : ''), (text) => start(untrack(w), text)))),
      empty: () => empty('No widget', known().value?.safe ? 'Extensions do not run in safe mode.' : 'A widget is a small live view that an extension brings.', button({ title: 'Look in the catalog', run: look })),
    })], { what: 'The widgets' }))
}

/** What was typed for a widget, kept while the page is there. @type {Map<string, import('../../core/signal.js').Signal<string>>} */
const typed = new Map()
/** @param {Widget} w */
const typedFor = (w) => { const key = widgetKey(w), s = typed.get(key) ?? signal(''); typed.set(key, s); return s }

/** A widget that is closed: what it shows, what it takes, and opening it. @param {() => Widget} w @param {() => string} why @param {(text: string) => void} start */
function card(w, why, start) {
  const spec = () => /** @type {NonNullable<Widget['spec']>} */ (w().spec), text = typedFor(untrack(w))
  return h('div.scroll', h('div.dh', h('h2', () => `/${spec().id}`), h('p.help', () => spec().help)),
    facts([['From', () => (w().extension === 'icebath' ? 'icebath itself' : w().extension)], ['Takes', () => spec().usage || 'nothing'], ['Keys', () => (spec().mode === Mode.MODAL ? 'takes every key while you are in it' : spec().input ? 'takes keys' : 'takes none')], ['Draws again', () => (spec().refresh ? `every ${span(spec().refresh ?? 0)}` : spec().input ? 'after each key' : 'when its size changes')]]),
    h('div.pad.stack', () => (why() ? note('', why()) : null),
      h('form.form', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); start(text.peek().trim()) } }, when(() => !!spec().usage, () => input({ label: spec().usage, value: text, help: () => `What you would write after /${spec().id}.` })), h('div.row.acts', button({ title: 'Open it', run: () => {} }, { kind: 'go', type: 'submit' }))),
      () => (w().extension === 'icebath' ? h('p.help', h('a', { href: settingLink(`widgets.${w().key}`) ?? settingLink('widgets') ?? '' }, 'Its settings')) : null)))
}

/** Opens a widget and shows it. What it refuses comes back as a field with what it takes. @param {Widget} w @param {string} argument @param {(why: string) => void} close @param {(text: string) => void} again */
function opening(w, argument, close, again) {
  const state = signal(/** @type {State | null} */ (null)), text = signal(argument), usage = signal('')
  const open = act(`Open /${w.spec?.id}`, () => WidgetService.Open({ extension: w.extension, id: w.key, argument }), (a) => {
    if (!a.state?.open) { usage.value = a.usage; return a.usage ? said('') : failed('It closed at once and did not say why.') }
    state.value = a.state
    return did()
  })
  // What a widget holds belongs to the profile it was opened in.
  stays(() => close('The window moved to another profile, so it was closed.'))
  queueMicrotask(() => open.run())
  /** @type {HTMLElement} */
  let box
  goOn(() => box, () => [state.value, open.outcome.value])
  return h('div.opening', { ref: (/** @type {any} */ x) => { box = x } }, () => {
    const now = state.value
    if (now) return untrack(() => widgetStage({ widget: w, state: now, close }))
    const o = open.outcome.value
    if (!o) return h('div.pad', st('run', 'Opening it'))
    return h('div.pad.stack', o.tone === 'bad' ? note('warn', h('strong', 'It did not open. '), h('span.pre', o.said)) : note('', usage.value),
      form({ action: open, submit: 'Open it', cancel: () => close(''), run: () => (text.peek().trim() === argument ? open.run() : again(text.peek().trim())) }, input({ label: w.spec?.usage || 'What to open it with', value: text, focus: true })))
  })
}
