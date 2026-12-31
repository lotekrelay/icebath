// Fields and forms. A field takes a signal that holds what is typed and writes into it. Its error stands under it and is read out.

import { choose, each, h, when } from '../core/dom.js'
import { useCommands } from '../core/keys.js'
import { alongside } from '../core/rows.js'
import { effect, read, untrack } from '../core/signal.js'
import { button, kbd, outcome } from './parts.js'
import { icon } from './icons.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @template T @typedef {{ value: T }} Signal What a control reads and writes: a signal, or a part of the address such as visit.param('q'). */
/** @typedef {{ label: string, help?: Child, error?: () => string, class?: string }} About */
/** @typedef {{ value: string, title: string, about?: string, group?: string, badge?: string, off?: boolean }} Option */

let count = 0

/**
 * A control with its label, its help and its error. control gets the attributes that tie them together.
 * @param {About} about @param {(tied: import('../core/dom.js').Props) => Child} control
 */
export function field({ label, help, error = () => '', class: extra = '' }, control) {
  const id = `f${++count}`
  return h('div.f', { class: extra },
    h('label', { htmlFor: id }, label),
    control({ id, 'aria-describedby': `${id}h ${id}e`, 'aria-invalid': () => (error() ? 'true' : null) }),
    h('div', { id: `${id}e`, 'aria-live': 'polite' }, () => (error() ? h('p.e', error()) : null)),
    help ? h('p.help', { id: `${id}h` }, help) : null)
}

/**
 * A line of text.
 * @param {About & { value: Signal<string>, placeholder?: string, type?: 'text' | 'password' | 'email' | 'url' | 'search', focus?: boolean, mono?: boolean,
 *   complete?: string, inputmode?: string, required?: boolean, disabled?: () => boolean }} o
 */
export const input = (o) => field(o, (tied) => h('input.in', {
  ...tied, type: o.type ?? 'text', value: o.value, placeholder: o.placeholder, autocomplete: o.complete ?? 'off', spellcheck: false, inputmode: o.inputmode,
  'data-focus': o.focus, required: o.required, disabled: o.disabled, class: () => (o.error?.() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { o.value.value = e.target.value },
}))

/** Several lines of text. It grows with what is in it. @param {About & { value: Signal<string>, placeholder?: string, rows?: number, focus?: boolean }} o */
export const area = (o) => field(o, (tied) => h('textarea.in', {
  ...tied, value: o.value, placeholder: o.placeholder, rows: o.rows ?? 4, spellcheck: false, 'data-focus': o.focus,
  class: () => (o.error?.() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { o.value.value = e.target.value },
}))

/** One of a few choices from a list the browser draws. @param {About & { value: Signal<string>, options: () => Option[], focus?: boolean, disabled?: () => boolean }} o */
export const select = (o) => field(o, (tied) => choices({ ...o, tied }))

/** The list alone, for a place that names it another way. @param {{ value: Signal<string>, options: () => Option[], tied?: any, focus?: boolean, label?: string, disabled?: () => boolean, onpick?: (value: string) => void }} o */
export function choices({ value, options, tied = {}, focus, label, disabled, onpick }) {
  const el = h('select.sel', {
    ...tied, 'data-focus': focus, 'aria-label': tied.id ? null : label, disabled,
    onchange: (/** @type {any} */ e) => { value.value = e.target.value; onpick?.(e.target.value) },
  }, () => {
    const all = options()
    const now = untrack(() => value.value)
    /** @type {Map<string, Option[]>} */
    const groups = new Map()
    for (const o of all) groups.set(o.group ?? '', [...(groups.get(o.group ?? '') ?? []), o])
    const one = (/** @type {Option} */ o) => h('option', { value: o.value, disabled: !!o.off, selected: o.value === now }, o.badge ? `${o.title} (${o.badge})` : o.title)
    return [...groups].map(([name, list]) => (name ? h('optgroup', { label: name }, list.map(one)) : list.map(one)))
  })
  // The value is set again whenever it or the options change, since a list without the value shows its first line.
  const sync = h('span', { hidden: true }, () => { options(); const v = value.value; queueMicrotask(() => { if (el.value !== v) el.value = v }); return null })
  return [el, sync]
}

/**
 * A switch. run gets the new state. It moves once the server took the change, because on follows what the server says.
 * @param {{ label: string, on: () => boolean, run: (on: boolean) => void, disabled?: () => boolean, bare?: boolean, tab?: boolean }} o bare leaves the word beside it out.
 */
export const toggle = ({ label, on, run, disabled, bare, tab = true }) => {
  const el = h('button.sw', { type: 'button', role: 'switch', 'aria-checked': () => String(on()), 'aria-label': label, tabindex: tab ? null : -1,
    // It keeps the focus while it cannot be turned, such as while the change before is saved.
    'aria-disabled': () => (disabled?.() ? 'true' : null), onclick: (/** @type {Event} */ e) => { e.stopPropagation(); if (!disabled?.()) run(!on()) } })
  return bare ? el : h('span.row', el, h('span', () => (on() ? 'On' : 'Off')))
}

/** Keeps the chosen part of a strip in sight where the strip is wider than the window. @param {any} strip @param {() => any} chosen */
function inSight(strip, chosen) {
  effect(() => { chosen(); requestAnimationFrame(() => alongside(strip, strip.querySelector('[aria-checked="true"],[aria-selected="true"]'))) })
  return strip
}

/** A few choices side by side, moved with the arrows. @param {{ label: string, value: Signal<string>, options: { value: string, title: string, count?: () => Child, bad?: boolean }[] | (() => { value: string, title: string, count?: () => Child, bad?: boolean }[]), onpick?: (value: string) => void }} o */
export const segments = ({ label, value, options, onpick }) => inSight(h('div.seg', { role: 'radiogroup', 'aria-label': label, 'data-rows': 'x' },
  each(() => read(options), (o) => o.value, (o) => h('button', {
    type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(value.value === o.value.value),
    onclick: () => { value.value = o.peek().value; onpick?.(o.peek().value) },
  }, () => o.value.title, () => { const n = o.value.count?.(); return n ? h('b', { class: o.value.bad ? 'bad' : '' }, n) : null }))), () => value.value)

/** Tabs over the parts of one thing. The part under them is made once for each tab. @param {{ label: string, value: Signal<string>, options: () => { value: string, title: string, count?: () => Child, view: () => Child }[] }} o */
export function tabs({ label, value, options }) {
  const now = () => options().find((o) => o.value === value.value) ?? options()[0]
  return [
    inSight(h('div.tabs', { role: 'tablist', 'aria-label': label, 'data-rows': 'x' }, each(options, (o) => o.value, (o) => h('button', {
      type: 'button', role: 'tab', 'data-row': '', tabindex: -1, 'aria-selected': () => String(now()?.value === o.value.value), onclick: () => { value.value = o.peek().value },
    }, () => o.value.title, () => { const n = o.value.count?.(); return n ? h('span', n) : null }))), () => now()?.value),
    h('div.tabbody', { role: 'tabpanel' }, choose(() => now()?.value, () => untrack(() => now()?.view()))),
  ]
}

/**
 * A field that narrows a list. The key / reaches it, and Esc empties it before it does anything else.
 * @param {{ value: Signal<string>, label: string, placeholder?: string, focus?: boolean, ondown?: () => void }} o ondown goes into the list below.
 */
export function search({ value, label, placeholder, focus, ondown }) {
  /** @type {HTMLInputElement} */
  let el
  useCommands(() => [{ title: label, key: '/', group: 'In a list', hidden: true, run: () => { el.focus(); el.select() } }])
  return h('div.search', icon('search'), h('input.in', {
    ref: (/** @type {any} */ x) => { el = x }, type: 'text', value, 'aria-label': label, placeholder: placeholder ?? label, spellcheck: false, autocomplete: 'off', 'data-focus': focus,
    oninput: (/** @type {any} */ e) => { value.value = e.target.value },
    onkeydown: (/** @type {KeyboardEvent} */ e) => {
      if (e.key === 'Escape' && value.value) { e.preventDefault(); value.value = '' }
      if (e.key === 'ArrowDown' && ondown) { e.preventDefault(); ondown() }
    },
  }), kbd('/'))
}

/**
 * A form. Enter sends it, and it stays with everything the person typed until the server took it. An outcome with a field shows on that field
 * (see errorOf), and any other outcome shows above the buttons.
 * @param {{ action: import('../link/act.js').Action<any, any>, run: () => any, submit: string, cancel?: () => void, danger?: boolean, ready?: () => boolean, onedit?: () => void }} o
 * @param {...Child} fields
 */
export function form({ action, run, submit, cancel, danger, ready = () => true }, ...fields) {
  return h('form.form', {
    novalidate: true,
    onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (untrack(ready) && !action.pending.peek()) run() },
    oninput: () => { if (action.outcome.peek()?.tone === 'bad') action.clear() },
  }, fields, when(() => !action.outcome.value?.field, () => outcome(action)),
  h('div.row.acts', button({ title: submit, run: () => {} }, { kind: danger ? 'no' : 'go', type: 'submit', action, disabled: () => !ready() }),
    cancel ? button({ title: 'Cancel', run: cancel }, { kind: 'ghost' }) : null))
}

/** The error of one field of a form. @param {import('../link/act.js').Action<any, any>} action @param {string} name */
export const errorOf = (action, name) => () => (action.outcome.value?.field === name ? action.outcome.value.said : '')

/** A file of the person's computer. @param {About & { value: Signal<File | null>, accept?: string }} o */
export const file = (o) => field(o, (tied) => h('input.in.file-in', { ...tied, type: 'file', accept: o.accept, onchange: (/** @type {any} */ e) => { o.value.value = e.target.files[0] ?? null } }))

