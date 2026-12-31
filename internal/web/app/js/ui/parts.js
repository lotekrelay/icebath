// The small parts every page is made of. Each draws the classes of css/icebath.css, so a page never writes a color or a size.

import { choose, h } from '../core/dom.js'
import { shownKey, useCommands } from '../core/keys.js'
import { read, signal, untrack } from '../core/signal.js'
import { words } from '../link/outcome.js'
import { icon } from './icons.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../core/keys.js').Command} Command */
/** @typedef {'ok' | 'on' | 'run' | 'done' | 'warn' | 'need' | 'fail' | 'off' | ''} Mark ok: works. on: chosen or attached. run: working. done: finished
 *   well. warn: needs attention. need: waits for the person. fail: failed. off: off or not set up. */

/** @param {string} key */
export const kbd = (key) => h('kbd', shownKey(key))

/**
 * A button. Given a key it also makes the key work while its page shows, so what a button says and what the key does are one thing.
 * @param {Command} command
 * @param {{ kind?: 'go' | 'no' | 'ghost' | '', small?: boolean, action?: import('../link/act.js').Action<any, any>, disabled?: () => boolean,
 *   register?: boolean, inRow?: boolean, label?: Child, class?: string, focus?: boolean, type?: 'button' | 'submit' }} [options] go is the one main action of a page. no removes something.
 *   action shows that it runs and keeps it from being pressed twice. register false leaves the key to someone else. inRow is for the pointer alone, in a row of a
 *   table whose own keys do the same: the Tab key goes from row to row and not through every button.
 */
export function button(command, { kind = '', small, action, disabled, register = true, inRow, label, class: extra = '', focus, type = 'button' } = {}) {
  const busy = () => !!action?.pending.value
  if (command.key && register) useCommands(() => [{ ...command, when: () => !busy() && !disabled?.() && command.when?.() !== false }])
  return h('button.btn', {
    // While its action runs it keeps the focus and does nothing, since a control that is turned off loses the focus.
    type, tabindex: inRow ? -1 : undefined, class: `${kind} ${small ? 'sm' : ''} ${extra}`, 'data-key': command.key, disabled: () => !busy() && !!disabled?.(), 'aria-busy': () => (busy() ? 'true' : null), 'aria-disabled': () => (busy() ? 'true' : null), 'data-focus': focus,
    onclick: (/** @type {Event} */ e) => { if (action?.pending.peek()) return e.preventDefault(); if (type !== 'submit') command.run(e) },
  }, () => (action?.pending.value ? h('span.st.run.bare', 'Working') : null), label ?? command.title, command.key ? kbd(command.key) : null)
}

/** A button that is only an icon. label says what it does. @param {Parameters<typeof icon>[0]} name @param {string} label @param {(e: Event) => void} run @param {import('../core/dom.js').Props} [props] */
export const iconButton = (name, label, run, props = {}) => h('button.icon', { type: 'button', 'aria-label': label, title: label, onclick: run, ...props }, icon(name))

/** A state: a mark and the word for it. A mark never stands alone: bare hides the word from sight and keeps it for a screen reader.
 * @param {Mark | (() => Mark)} mark @param {Child} label @param {{ bare?: boolean }} [options] */
export const st = (mark, label, { bare } = {}) => h('span.st', { class: typeof mark === 'function' ? () => `${mark()} ${bare ? 'bare' : ''}` : `${mark} ${bare ? 'bare' : ''}` }, label)

/** A heading over a group, with a hairline. @param {Child} text @param {{ plain?: boolean }} [options] */
export const label = (text, { plain } = {}) => h('div.label', { class: plain ? 'plain' : '' }, h('span', { role: 'heading', 'aria-level': 2 }, text))

/** @param {Child} text @param {{ ice?: boolean, title?: string }} [options] */
export const tag = (text, { ice, title } = {}) => h('span.tag', { class: ice ? 'ice' : '', title }, text)

/** Names and values in two columns. Rows with an empty value are left out. @param {[string, Child][] | (() => [string, Child][])} rows @param {import('../core/dom.js').Props} [props] */
export const kv = (rows, props = {}) => h('dl.kv', props, () => read(rows).filter(([, v]) => v !== '' && v !== null && v !== undefined).flatMap(([k, v]) => [h('dt', k), h('dd', v)]))

/** Facts side by side, a small title over each. @param {[string, Child][]} all */
export const facts = (all) => h('dl.facts', all.map(([k, v]) => h('div', h('dt', k), h('dd', v))))

/**
 * How full something is. parts are shares from 0 to 1 that meet at the cut.
 * @param {() => number[]} parts @param {string | (() => string)} label @param {{ warn?: () => boolean, small?: boolean }} [options]
 */
export const meter = (parts, label, { warn, small } = {}) => h('div.meter', { class: { sm: !!small, warn: () => !!warn?.() }, role: 'img', 'aria-label': label },
  () => parts().map((p, i) => h('i', { style: { width: `${Math.min(100, Math.max(0, p * 100))}%`, opacity: String([1, 0.66, 0.42][i] ?? 0.3) } })))

/** A sentence with a cut beside it. @param {'' | 'warn' | 'need'} tone @param {...Child} children */
export const note = (tone, ...children) => h('div.note', { class: tone, role: tone ? 'alert' : null }, h('i.cut', { class: tone ? '' : 'ice' }), h('div.grow', ...children))

/** What shows when there is nothing. It offers what fills it. @param {string} title @param {Child} [about] @param {...Child} actions */
export const empty = (title, about, ...actions) => h('div.empty', h('h3', title), about ? h('p.help', about) : null, actions.length ? h('div.row', actions) : null)

/** Lines that stand for what is being read. @param {number} [lines] */
export const skeleton = (lines = 5) => h('div.loading', { role: 'status', 'aria-label': 'Loading' }, Array.from({ length: lines }, (_, i) => h('div.skel', { style: { width: `${[62, 84, 48, 73, 55][i % 5]}%` } })))

/**
 * Shows what a read or a stream has. It draws all of its states: lines while it loads, the error with a way to try again when it is broken,
 * and what was read. When a later read fails, what was read before stays with a note that says so. view is called once with a function that
 * gives the present value, so what it makes stays while the value changes.
 * @template T
 * @param {import('../link/load.js').Source<T>} source
 * @param {(value: () => T) => Child} view
 * @param {{ loading?: () => Child, idle?: () => Child, what?: string }} [options] what names it in the error, such as "The profiles".
 * @returns {Child}
 */
export function show(source, view, { loading = () => skeleton(), idle = () => null, what = '' } = {}) {
  const phase = () => {
    const has = source.value !== undefined
    if (source.state === 'idle') return 'idle'
    if (has) return 'ready'
    return source.state === 'broken' || source.state === 'ended' ? 'broken' : 'loading'
  }
  return [
    choose(() => source.value !== undefined && (source.state === 'broken' || source.state === 'ended') && !source.error?.lost && source.error ? source.error.message : '',
      (message) => (message ? h('div.stale', note('warn', message, ' ', h('button.link', { type: 'button', onclick: () => source.reload() }, 'Try again'))) : null)),
    choose(phase, (now) => {
      switch (now) {
        case 'ready': {
          // The value goes when it is read for another profile, a moment before what shows it. Until then the last one stands.
          let last = /** @type {T} */ (untrack(() => source.value))
          return view(() => (last = source.value ?? last))
        }
        case 'loading': return loading()
        case 'broken': return h('div.empty.broken', { role: 'alert' }, h('h3', st('fail', what ? `${what} could not be read` : 'This could not be read')),
          h('p.help', () => source.error?.message ?? ''), source.state === 'broken' ? button({ title: 'Try again', run: () => source.reload() }) : null)
      }
      return idle()
    }),
  ]
}

/** How an action went last, beside what set it off. Nothing while it has nothing to say. @param {import('../link/act.js').Action<any, any>} action */
export const outcome = (action) => choose(() => action.outcome.value, (o) => (o && words(o) && !o.error?.stopped
  ? h('p.outcome', { class: o.tone, role: o.tone === 'bad' ? 'alert' : 'status' }, st(o.tone === 'bad' ? 'fail' : o.tone === 'warn' ? 'warn' : o.tone === 'good' ? 'done' : 'on', o.tone === 'bad' ? 'Failed' : 'Done', { bare: true }), h('span', words(o)))
  : null))

/** Text with code in \`backticks\`. @param {string} text */
export const inline = (text) => text.split(/(`[^`]+`)/).map((part) => (part.length > 2 && part.startsWith('`') && part.endsWith('`') ? h('code', part.slice(1, -1)) : part))

/** A command line as it is typed. @param {Child} text */
export const cmdline = (text) => h('div.cmdline', text)

/** A block of text or code, with a button that copies it. @param {string} text @param {{ label?: string, class?: string }} [options] */
export function code(text, { label: name = 'Text', class: extra = '' } = {}) {
  return h('div.codebox', h('pre.code', { class: extra, tabindex: 0, 'aria-label': name }, text), copyButton(() => text))
}

/** @param {() => string} text */
export function copyButton(text) {
  const done = signal('')
  return h('button.btn.sm.ghost', { type: 'button', onclick: async () => {
    try { await copy(untrack(text)); done.value = 'Copied' } catch { done.value = 'The browser did not allow it' }
    setTimeout(() => { done.value = '' }, 2000)
  } }, () => done.value || 'Copy')
}

/** @param {string} text */
export async function copy(text) {
  if (navigator.clipboard && isSecureContext) return navigator.clipboard.writeText(text)
  // A page over plain HTTP has no clipboard of its own, so the text is selected and copied the old way.
  const box = h('textarea.sr', { value: text, readonly: true })
  document.body.append(box)
  box.select()
  const ok = document.execCommand('copy')
  box.remove()
  if (!ok) throw new Error('The browser did not copy it.')
}
