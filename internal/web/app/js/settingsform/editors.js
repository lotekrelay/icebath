// The editors: one for each shape a value has. An editor gets a live setting and saves by the one rule of the form: a choice saves at once, and
// text saves with Enter or when the person leaves the field. Esc puts back what was there. A value the server refuses stays in the field with
// the server's sentence under it, and the last saved value stays in use.

import { each, h, when } from '../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../core/signal.js'
import { settled } from '../core/settled.js'
import { ConfigService, Kind, PathKind } from '../gen/config.js'
import { editorOf, serviceOf } from '../shell/registry.js'
import { address } from '../core/router.js'
import { tell } from '../link/desk.js'
import { actIn, here, press } from '../link/here.js'
import { load } from '../link/load.js'
import { leftBehind } from '../link/outcome.js'
import { Detail } from '../link/refusal.js'
import { choices, segments, toggle } from '../ui/fields.js'
import { icon } from '../ui/icons.js'
import { button, iconButton, inline, show, st } from '../ui/parts.js'
import { clearing, inVariable, restore, saving, schema, sure, toDefault, typed, typedValue } from './schema.js'
import { tableEditor } from './table.js'
import { parseValue, writeValue } from './yaml.js'

/** @typedef {import('./schema.js').Setting} Setting */
/** @typedef {import('./schema.js').Change} Change */
/** @typedef {import('../core/dom.js').Child} Child */
/**
 * @typedef {object} Use
 * @property {() => Setting} setting
 * @property {(changes: Change[], options?: { undo?: Change[] | null }) => Promise<import('../link/outcome.js').Outcome>} save
 * @property {import('../core/signal.js').Signal<string>} problem What is wrong with what is typed, or with what was saved last.
 * @property {() => boolean} pending
 * @property {() => Promise<void>} idle Resolves once no save runs, for a key that acts on what the setting is then.
 * @property {() => Promise<import('../link/outcome.js').Outcome>} reset Takes the setting back to its default.
 * @property {(setting: () => Setting) => Use} [inner] How a field of an entry saves, for a table a feature manages itself.
 * @property {(from: string, to: string) => Promise<import('../link/outcome.js').Outcome>} [rename] How an entry gets another name there.
 */

/** What saves one setting, and what was wrong with it last. @param {() => Setting} setting @param {{ table?: string, inner?: boolean }} [options] table is the table an entry's field is in, whose old value undoes a change. inner is a field of an entry. @returns {Use} */
export function use(setting, { table, inner = false } = {}) {
  const action = saving(), clear = clearing()
  const problem = signal('')
  // The editor shows a refusal at its field, so it is a notice only once the editor is gone.
  effect(() => { action.outcome.value; clear.outcome.value })
  const idle = async () => { while (action.running || clear.running) await (action.running ?? clear.running) }
  const title = untrack(setting)?.title ?? ''
  /** Says that a change that waited for another one was not made. @param {import('../link/here.js').At} at */
  const behind = (at) => { const o = leftBehind(at, title); tell({ tone: o.tone, said: o.said }); return o }
  return {
    setting, problem, idle, pending: () => action.pending.value || clear.pending.value,
    async save(changes, { undo } = {}) {
      problem.value = ''
      // One change goes after the other, so none is lost to the one before it.
      const by = press(), { at } = by
      await idle()
      if (at !== here.at) return behind(at)
      const back = undo !== undefined ? undo : restore(table ? [table] : changes.map((c) => c.key))
      const outcome = await actIn(by, () => action.run(changes, { title: setting().title, undo: back }))
      if (outcome.tone === 'bad') problem.value = outcome.said
      return outcome
    },
    async reset() {
      const by = press(), { at } = by
      await idle()
      if (at !== here.at) return behind(at)
      const now = setting()
      if (inner || !inVariable(now)) return this.save(toDefault(now), now.secret ? { undo: null } : {})
      problem.value = ''
      const outcome = await actIn(by, () => clear.run(now.key, now.title))
      if (outcome.tone === 'bad') problem.value = outcome.said
      else tell({ tone: outcome.tone, said: outcome.said, detail: outcome.detail })
      return outcome
    },
  }
}

/** The value of a setting as JavaScript, null when it cannot be read. @param {Setting} s @returns {any} */
export function valueOf(s) {
  try { return parseValue(s.value || 'null') } catch (error) { console.error(error); return null }
}

/** @param {Use} u @returns {Child} */
export function editor(u) {
  const s = untrack(u.setting)
  if (s.custom) return managedEditor(s)?.(u) || elsewhere(s)
  if (s.locked) return h('div.locked', st('off', 'Locked'), h('p.help', inline(s.locked)))
  if (s.secret && s.kind !== Kind.LIST && s.kind !== Kind.TABLE) return secret(u)
  switch (s.kind) {
    case Kind.TOGGLE: return toggleEditor(u)
    case Kind.TABLE: return tableEditor(u)
    case Kind.LIST: return s.entry?.fields.length ? tableEditor(u) : list(u)
    case Kind.CHOICE: return s.picker || !s.options.length ? picker(u) : choice(u)
  }
  return s.picker || (s.options.length && !typed(s)) ? picker(u) : typedEditor(u)
}

/** The editor a place registered for a setting that a feature manages itself. @param {Setting} s */
export const managedEditor = (s) => (s.custom && s.domain ? editorOf(s.domain.domain) : null)

/** A setting that a feature manages itself. @param {Setting} s */
function elsewhere(s) {
  const page = s.domain ? serviceOf(s.domain.service) : null
  return h('div.row', h('span.help', page ? `${s.domain?.label || s.title}: this is set up on its own page.` : 'The feature it belongs to changes this itself.'),
    page ? h('a.btn.sm', { href: address(page.id) }, `Open ${page.title}`) : s.slash ? h('span.help', 'Send ', h('code', `/${s.slash}`), ' in a conversation to change it.') : null)
}

/** The error of an editor, under the field. @param {Use} u */
export const problemLine = (u) => h('div', { 'aria-live': 'polite' }, () => (u.problem.value ? h('p.e', { role: 'alert' }, st('fail', 'Not saved', { bare: true }), h('span', u.problem.value)) : null))

/** Turns a switch. The server says when that needs a yes first. @param {Use} u @param {boolean} on */
export const turn = (u, on) => u.save([{ key: u.setting().key, value: String(on) }])

/** Takes a setting back to its default. It asks first when that removes a saved secret or the entries of a table. @param {Use} u */
export async function takeBack(u) {
  const s = u.setting()
  const { length } = s.kind === Kind.TABLE || s.entry?.fields.length ? Object.keys(valueOf(s) ?? {}) : []
  if (!s.secret && !length) return void u.reset()
  const by = await sure(s.key, 'null', s.secret ? { title: `Remove ${s.title}?`, text: 'The saved value is gone then. It cannot be shown or brought back.', yes: 'Remove', danger: true }
    : { title: `Put ${s.title} back to its default?`, text: length === 1 ? 'The entry in it is removed.' : `The ${length} entries in it are removed.`, yes: 'Put it back', danger: true })
  if (by) actIn(by, () => { u.reset() })
}

/** @param {Use} u */
const toggleEditor = (u) => [toggle({ label: u.setting().title, on: () => valueOf(u.setting()) === true, run: (on) => { turn(u, on) }, disabled: u.pending }), problemLine(u)]

/** @param {Use} u */
function choice(u) {
  const s = untrack(u.setting)
  const now = () => { const v = valueOf(u.setting()); return v === null ? '' : String(v) }
  const pick = (/** @type {string} */ value) => { if (value !== untrack(now)) u.save([{ key: s.key, value: writeValue(value) }]) }
  const options = s.options.filter((o) => !o.unavailable || o.value === untrack(now))
  if (options.some((o) => o.description)) return [optionRows(s.title, () => u.setting().options, now, pick), problemLine(u)]
  const at = { get value() { return now() }, set value(v) { pick(v) } }
  if (options.length > 7 || options.reduce((n, o) => n + (o.title || o.value).length + 3, 0) > 62) return [h('div.narrow', choices({ label: s.title, value: at, options: () => u.setting().options.map(asOption) })), problemLine(u)]
  return [segments({ label: s.title, value: at, options: () => u.setting().options.map(asOption) }), problemLine(u)]
}

/** @param {import('../gen/config.js').Option} o @returns {import('../ui/fields.js').Option} */
const asOption = (o) => ({ value: o.value, title: o.title || o.value || 'Automatic', about: o.description, group: o.group, badge: o.badge, off: o.unavailable })

/** Choices one under the other, each with what it does. @param {string} label @param {() => import('../gen/config.js').Option[]} options @param {() => string} now @param {(value: string) => void} pick */
const optionRows = (label, options, now, pick) => h('div.opts', { role: 'radiogroup', 'aria-label': label, 'data-rows': '' }, each(options, (o) => o.value, (o) => h('button', {
  type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(now() === o.value.value), disabled: () => o.value.unavailable, onclick: () => pick(o.peek().value),
}, h('span', () => o.value.title || o.value.value || 'Automatic', () => (o.value.badge ? h('span.muted', ` ${o.value.badge}`) : null)), h('span.help', () => o.value.description))))

/**
 * A field whose text is saved with Enter or when the person leaves it. It checks what is typed with the server as the person pauses.
 * @param {Use} u @param {{ text: () => string, change: (text: string) => Change[], label: string }} by @param {(field: import('../core/dom.js').Props, tools: { text: import('../core/signal.js').Signal<string>, commit: () => void }) => Child} draw
 */
function textField(u, by, draw) {
  const text = signal(untrack(by.text))
  let base = text.peek()
  effect(() => { const now = by.text(); untrack(() => { if (text.peek() === base) text.value = now; base = now }) })
  const dirty = () => text.value !== by.text()
  const resting = settled(() => text.value, 350)
  const checked = load(() => {
    const t = resting.value
    if (t === undefined || t === untrack(by.text)) return null
    const [change] = untrack(() => by.change(t))
    return ConfigService.Validate({ key: change.key, value: change.value, tag: change.tag ?? '' })
  }, { name: 'The check of the value' })
  // Consent is asked for when it is saved, and what a feature manages is checked by the feature.
  effect(() => { const v = checked.value; if (v && untrack(dirty)) u.problem.value = v.refusal === Detail.CONSENT || v.refusal === Detail.CUSTOM ? '' : v.problem })
  /** What is on its way to the server, so leaving the field right after Enter does not save the same text twice. */
  let sent = /** @type {string | null} */ (null)
  const { at } = here
  const commit = () => {
    const now = text.peek()
    // What was typed for one profile never goes to the one the window moved to.
    if (!untrack(dirty) || now === sent || at !== here.at) return
    sent = now
    u.save(by.change(now)).then((o) => {
      if (sent === now) sent = null
      // A no to the question keeps the old value, in the field too. Leaving the field with the new text in it would ask again.
      if (o.error?.stopped && text.peek() === now) text.value = by.text()
    })
  }
  onCleanup(() => { if (at !== here.at && untrack(dirty) && sent === null) tell({ tone: 'warn', said: leftBehind(at, by.label).said }) })
  return h('div.textfield', { onfocusout: (/** @type {FocusEvent} */ e) => { if (!(/** @type {Element} */ (e.currentTarget)).contains(/** @type {Node | null} */ (e.relatedTarget))) commit() } },
    draw({
      value: text, 'aria-label': by.label, class: () => (u.problem.value ? 'bad' : ''), 'aria-invalid': () => (u.problem.value ? 'true' : null), autocomplete: 'off', spellcheck: false, 'data-focus': true,
      oninput: (/** @type {any} */ e) => { text.value = e.target.value; u.problem.value = '' },
      onkeydown: (/** @type {KeyboardEvent} */ e) => {
        if (e.key === 'Enter' && !(e.shiftKey && e.target instanceof HTMLTextAreaElement)) { e.preventDefault(); commit() }
        else if (e.key === 'Escape' && dirty()) { e.preventDefault(); text.value = by.text(); u.problem.value = '' }
      },
    }, { text, commit }),
    problemLine(u),
    () => (dirty() && !u.problem.value ? h('p.hint', checked.value && !checked.value.problem && checked.value.shown && checked.value.shown !== text.value ? `Saves as ${checked.value.shown}. ` : '', 'Enter saves, Esc puts it back.') : null))
}

const paths = { [PathKind.FILE]: 'A file on the server\'s computer', [PathKind.FOLDER]: 'A folder on the server\'s computer', [PathKind.PROGRAM]: 'A program on the server\'s computer, by its path or its name' }

/** Text, a number or a duration. @param {Use} u */
function typedEditor(u) {
  const s = untrack(u.setting)
  const counted = typed(s)
  const text = () => {
    const now = u.setting()
    if (counted) return now.input
    const v = valueOf(now)
    return v === null ? '' : String(v)
  }
  return textField(u, { text, label: s.title, change: (t) => [{ key: s.key, ...typedValue(u.setting(), t) }] }, (props, { text: typedText }) => {
    if (!counted) {
      const hint = s.path ? paths[/** @type {keyof typeof paths} */ (s.path.kind)] ?? 'A path on the server\'s computer' : s.zero
      if (untrack(text).includes('\n')) return h('textarea.in', { ...props, rows: 5, placeholder: hint })
      const list = s.names.length ? `names-${s.key}` : null
      return [h('input.in', { ...props, type: 'text', placeholder: hint, list }), list ? h('datalist', { id: list }, s.names.map((n) => h('option', { value: n.value }, n.title))) : null]
    }
    const step = (/** @type {number} */ by) => {
      const [, number, rest] = /^\s*(-?\d*\.?\d*)(.*)$/.exec(typedText.peek()) ?? ['', '', '']
      const least = s.least === '' ? -Infinity : Number(s.least), n = (Number(number) || 0) + by
      // Bounds are in the setting's own unit, so they hold for a bare number alone.
      typedText.value = `${rest.trim() || Number.isNaN(least) ? n : Math.max(least, n)}${rest}`
      u.problem.value = ''
    }
    // A duration such as 5m names its unit itself.
    const unit = () => (s.kind === Kind.DURATION && /[a-z]/i.test(typedText.value) ? '' : u.setting().inputTag || s.counts || s.unit)
    return h('div.unit', h('input.in.num', { ...props, type: 'text', inputmode: 'decimal', placeholder: s.zero }),
      h('button', { type: 'button', 'aria-label': 'Less', tabindex: -1, onclick: () => step(-1) }, '−'), h('button', { type: 'button', 'aria-label': 'More', tabindex: -1, onclick: () => step(1) }, '+'),
      () => (unit() ? h('span', unit()) : null))
  })
}

/** A password or a key: it is never shown and never filled in. @param {Use} u */
function secret(u) {
  const s = untrack(u.setting)
  const text = signal('')
  const isSet = () => u.setting().value !== '' && valueOf(u.setting()) !== ''  && valueOf(u.setting()) !== null
  const replace = async () => {
    if (!text.peek()) return
    const o = await u.save([{ key: s.key, value: writeValue(text.peek()) }], { undo: null })
    if (o.tone !== 'bad') text.value = ''
  }
  return h('form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); replace() } },
    h('div.row', h('input.in.secret', { type: 'password', autocomplete: 'new-password', 'aria-label': s.title, 'data-focus': true, value: text, class: () => (u.problem.value ? 'bad' : ''),
      placeholder: () => (isSet() ? 'Set. Type to replace it' : s.zero || 'Not set'), oninput: (/** @type {any} */ e) => { text.value = e.target.value; u.problem.value = '' } }),
    button({ title: 'Save', run: () => {} }, { type: 'submit', label: () => (isSet() ? 'Replace' : 'Save'), disabled: () => !text.value || u.pending() }),
    when(isSet, () => button({ title: 'Remove', run: () => { takeBack(u) } }, { kind: 'ghost', disabled: u.pending }))), problemLine(u))
}

/**
 * The choices of a picker, with a search when there are many. Arrows move, Enter chooses.
 * @param {{ key: string, label: string, chosen: () => string[], pick: (option: import('../gen/config.js').Option) => void, clear?: () => void, zero?: string, placeholder?: string }} o
 */
export function optionPicker({ key, label, chosen, pick, clear, zero, placeholder }) {
  const query = signal('')
  const asked = settled(() => query.value.trim(), 180)
  const options = load(() => ConfigService.Options({ key, query: asked.value ?? '' }), { name: `The choices for ${label}` })
  const at = signal(0)
  const id = `p${++count}`
  const rows = computed(() => {
    const answer = options.value
    const q = query.value.trim()
    const all = [...(answer?.options ?? [])]
    if (clear && !q) all.unshift(/** @type {any} */ ({ value: '', title: zero || 'Not set', description: '', group: '', badge: '', sets: {}, unavailable: false, clear: true }))
    if (answer?.allowCustom && q && !all.some((o) => o.value === q)) all.push(/** @type {any} */ ({ value: q, title: `Use ${q}`, description: 'It is not on the list.', group: '', badge: '', sets: {}, unavailable: false }))
    return all
  })
  const choose_ = (/** @type {any} */ o) => { if (!o || o.unavailable) return; if (o.clear) clear?.(); else pick(o); query.value = '' }
  /** Rows with the heading of their group. */
  const lines = computed(() => {
    let last = ''
    return rows.value.flatMap((o, i) => {
      const line = { k: `o ${i} ${o.value}`, o, i }
      if (!o.group || o.group === last) return [line]
      last = o.group
      return [{ k: `g ${i} ${o.group}`, head: o.group }, line]
    })
  })
  effect(() => { asked.value; untrack(() => { at.value = Math.max(0, rows.value.findIndex((o) => chosen().includes(o.value))) }) })
  return h('div.models', h('div.search', icon('search'), h('input.in', {
    type: 'text', role: 'combobox', 'aria-expanded': 'true', 'aria-controls': id, 'aria-label': label, 'aria-activedescendant': () => (rows.value.length ? `${id}-${at.value}` : null), value: query, placeholder: placeholder ?? 'Search', autocomplete: 'off', spellcheck: false, 'data-focus': true,
    oninput: (/** @type {any} */ e) => { query.value = e.target.value; at.value = 0 },
    onkeydown: (/** @type {KeyboardEvent} */ e) => {
      const step = /** @type {Record<string, number>} */ ({ ArrowDown: 1, ArrowUp: -1, PageDown: 8, PageUp: -8 })[e.key]
      if (step) { e.preventDefault(); at.value = Math.max(0, Math.min(rows.value.length - 1, at.peek() + step)); document.getElementById(`${id}-${at.peek()}`)?.scrollIntoView({ block: 'nearest' }) }
      else if (e.key === 'Enter') { e.preventDefault(); choose_(rows.value[at.peek()]) }
      else if (e.key === 'Escape' && query.peek()) { e.preventDefault(); query.value = '' }
    },
  })), h('div.mlist', { id, role: 'listbox', 'aria-label': label },
    show(options, () => each(() => lines.value, (l) => l.k, (l) => {
      const { head, o, i } = /** @type {any} */ (l.peek())
      if (head) return h('div.label.plain', head)
      return h('div.m', { id: `${id}-${i}`, role: 'option', class: { at: () => at.value === i, off: o.unavailable }, 'aria-selected': () => String(chosen().includes(o.value)), 'aria-disabled': o.unavailable ? 'true' : null, onclick: () => choose_(o) },
        st(() => (chosen().includes(o.value) ? 'on' : 'off'), '', { bare: true }), h('span.clip', o.title || o.value), o.description ? h('span.help.clip', o.description) : null, o.badge ? h('span.r', o.badge) : null)
    }, () => h('p.help.none', () => (query.value ? `Nothing on the list has “${query.value}” in it.` : 'There is nothing to choose from.'))), { what: 'The choices' })),
  () => (options.value?.note ? h('p.help.none', inline(options.value.note)) : null))
}
let count = 0

/** The changes a choice makes: its own value and what the picker sets beside it. @param {string} key @param {import('../gen/config.js').Option} o @returns {Change[]} */
const chosenChanges = (key, o) => [{ key, value: writeValue(o.value) }, ...Object.entries(o.sets).map(([k, value]) => ({ key: k, value }))]

/** One choice of a picker. @param {Use} u */
function picker(u) {
  const s = untrack(u.setting)
  const now = () => { const v = valueOf(u.setting()); return v === null || v === '' ? [] : [String(v)] }
  const beside = s.picker?.beside ?? []
  return [optionPicker({
    key: s.key, label: s.title, chosen: () => (now().length ? now() : ['']), zero: s.zero, placeholder: s.picker?.allowCustom ? 'Search, or type one that is not listed' : 'Search',
    pick: (o) => { u.save(chosenChanges(s.key, o)) },
    clear: s.kind === Kind.TEXT ? () => { u.save([s.key, ...beside].map((key) => ({ key, value: 'null' }))) } : undefined,
  }), problemLine(u)]
}

/** A list of text: listed items are switched on and off, and other items are added, moved and removed. @param {Use} u */
function list(u) {
  const s = untrack(u.setting)
  const items = () => { const v = valueOf(u.setting()); return /** @type {any[]} */ (Array.isArray(v) ? v : v === null || v === '' ? [] : [v]) }
  const set = (/** @type {any[]} */ next) => u.save([{ key: s.key, value: writeValue(next) }])
  if (s.options.length && !s.ordered) {
    const on = (/** @type {string} */ v) => items().some((x) => String(x) === v)
    // Items the server does not list stay, so switching one listed item never drops them.
    const extra = () => items().filter((x) => !u.setting().options.some((o) => o.value === String(x))).map((x) => ({ value: String(x), title: String(x), description: '', badge: '', unavailable: false }))
    return [h('div.opts', { role: 'group', 'aria-label': s.title, 'data-rows': '' }, each(() => [...u.setting().options, .../** @type {any[]} */ (extra())], (o) => o.value, (o) => h('button', {
      type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(on(o.value.value)), disabled: () => o.value.unavailable && !on(o.value.value),
      onclick: () => { const v = o.peek().value; set(on(v) ? items().filter((x) => String(x) !== v) : [...items(), v]) },
    }, h('span', () => o.value.title || o.value.value), h('span.help', () => o.value.description)))), problemLine(u)]
  }
  const noun = s.entry?.noun || 'value'
  const move = (/** @type {number} */ from, /** @type {number} */ to) => {
    const next = [...items()]
    if (to < 0 || to >= next.length || from === to) return
    next.splice(to, 0, ...next.splice(from, 1))
    set(next).then(() => queueMicrotask(() => { if (box.contains(document.activeElement) || document.activeElement === document.body) /** @type {HTMLElement | undefined} */ (box.querySelectorAll('.li')[to])?.focus() }))
  }
  const add = (/** @type {string} */ value) => { if (value.trim() && !items().some((x) => String(x) === value.trim())) return set([...items(), value.trim()]) }
  const text = signal('')
  let dragged = -1
  const box = h('div.items', { 'data-rows': '', role: 'list', 'aria-label': s.title }, each(() => items().map((v, i) => ({ v, i })), ({ v, i }) => `${typeof v === 'object' ? JSON.stringify(v) : v} ${items().slice(0, i).filter((x) => x === v).length}`, (it) => h('div.li', {
    role: 'listitem', 'data-row': '', tabindex: -1, draggable: s.ordered, 'aria-keyshortcuts': s.ordered ? 'Alt+ArrowUp Alt+ArrowDown Delete' : 'Delete',
    ondragstart: () => { dragged = it.peek().i }, ondragover: (/** @type {DragEvent} */ e) => { if (dragged >= 0) e.preventDefault() }, ondrop: (/** @type {DragEvent} */ e) => { e.preventDefault(); const from = dragged; dragged = -1; move(from, it.peek().i) }, ondragend: () => { dragged = -1 },
    onkeydown: (/** @type {KeyboardEvent} */ e) => {
      const { i } = it.peek()
      if (e.altKey && s.ordered && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) { e.preventDefault(); e.stopPropagation(); move(i, i + (e.key === 'ArrowUp' ? -1 : 1)) }
      if (e.key === 'Delete' && e.target === e.currentTarget) { e.preventDefault(); e.stopPropagation(); set(items().filter((_, at) => at !== i)) }
    },
  }, h('span', { class: s.ordered ? 'grip' : 'muted', 'aria-hidden': 'true' }, () => (s.ordered ? '⠿' : it.value.i + 1)), h('span.clip', () => shownItem(it.value.v)),
  h('span.row', () => (s.ordered && items().length > 1 ? h('span.muted.place', it.value.i === 0 ? 'first' : it.value.i === items().length - 1 ? 'last' : 'then') : null),
    iconButton('close', 'Remove', () => { const { i } = it.peek(); set(items().filter((_, at) => at !== i)) }, { tabindex: -1 }))), () => h('p.help.none', s.zero || 'Nothing yet.')))
  return [box, s.picker || s.options.length
    ? h('details.adder', { open: untrack(() => !items().length) }, h('summary', `Add a ${noun}`), optionPicker({ key: s.key, label: `Choose a ${noun}`, chosen: () => items().map(String), pick: (o) => { add(o.value) } }))
    : h('form.row.adder', { onsubmit: async (/** @type {Event} */ e) => { e.preventDefault(); const o = await add(text.peek()); if (o && o.tone !== 'bad') text.value = '' } },
      h('input.in', { type: 'text', value: text, 'aria-label': `Add a ${noun}`, placeholder: `Add a ${noun}`, autocomplete: 'off', spellcheck: false, 'data-focus': true, oninput: (/** @type {any} */ e) => { text.value = e.target.value; u.problem.value = '' } }),
      button({ title: 'Add', run: () => {} }, { type: 'submit', disabled: () => !text.value.trim() || u.pending() })),
  s.ordered ? h('p.hint', 'Alt with ↑ or ↓ moves the one you are on.') : null, problemLine(u)]
}

/** What a setting has, in words. The server names the variable a secret is kept in, which says nothing to a person. @param {Setting} s */
export const shownValue = (s) => (s.secret && s.value !== '' && valueOf(s) !== null && valueOf(s) !== '' && s.kind !== Kind.TABLE ? `${untrack(schema().mask) || '••••••••'} set` : s.shown)

/** @param {any} v */
export const shownItem = (v) => (v !== null && typeof v === 'object' ? String(v.name ?? v.title ?? Object.values(v)[0] ?? '') : String(v ?? ''))
