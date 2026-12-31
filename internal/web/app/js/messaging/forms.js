// What the forms and the lists of this place share.

import { h } from '../core/dom.js'
import { effect, signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { Detail } from '../link/refusal.js'
import { did, failed } from '../link/outcome.js'
import { toggle } from '../ui/fields.js'

/** @typedef {import('../link/act.js').Action<any, any>} Action */
/** @typedef {{ field: string, call: Parameters<typeof ConfigService.Validate>[0], after?: boolean }} Check after leaves it out once something before it was refused. */

/**
 * Has the server look at every value of a form before the form is sent, so each sentence stands at the field it is about. It writes nothing.
 * said gives the sentence of a field, and run gives whether every value may go.
 */
export function checking() {
  const problems = signal(/** @type {Record<string, string>} */ ({}))
  const check = act('Check the value', (/** @type {Check} */ c) => ConfigService.Validate(c.call), (a, c) => (a.problem && a.refusal !== Detail.CONSENT ? failed(a.problem, { field: c.field }) : did()))
  // What only needs a yes is asked for when the form is sent.
  // Each sentence shows at its field, so none of them is a notice.
  effect(() => { check.outcome.value })
  return {
    pending: check.pending,
    /** @param {string} field */
    said: (field) => () => problems.value[field] ?? '',
    /** @param {string} field */
    edited: (field) => { if (problems.peek()[field]) problems.update(({ [field]: _, ...rest }) => rest) },
    /** Puts a sentence at a field. @param {string} field @param {string} said */
    put: (field, said) => { problems.value = { ...problems.peek(), [field]: said } },
    /** @param {Check[]} all */
    async run(all) {
      problems.value = {}
      /** @type {Record<string, string>} */
      const found = {}
      for (const c of all) {
        // What is wrong with one field already is not said again at the next.
        if (c.after && Object.keys(found).length) continue
        const o = await check.run(c)
        if (o.tone === 'bad') found[c.field] = o.said
      }
      problems.value = found
      return !Object.keys(found).length
    },
  }
}

/** Puts the focus on the first field of a form the server refused. @param {() => Element | null | undefined} form */
export const toRefused = (form) => queueMicrotask(() => /** @type {HTMLElement | null | undefined} */ (form()?.querySelector('[aria-invalid="true"]'))?.focus())

/** Shows a refusal of an action of one field at that field. @param {Action} action */
export const refusalOf = (action) => () => (action.outcome.value?.tone === 'bad' ? action.outcome.value.said : '')

/** A switch with what it is about beside it. @param {string} title @param {any} about @param {() => boolean} on @param {(on: boolean) => void} run @param {() => boolean} [disabled] @param {() => string} [error] */
export const switchLine = (title, about, on, run, disabled, error) => h('div.row.apart.switchline', h('div', h('b', title), about ? h('div.help', about) : null, () => (error?.() ? h('div.e', { role: 'alert' }, error()) : null)), toggle({ label: title, on, run, disabled, bare: true }))

/** Boxes to pick any number from. @param {{ label: string, options: () => { value: string, title: string, about?: string }[], chosen: import('../core/signal.js').Signal<string[]> }} o */
export const picks = ({ label, options, chosen }) => h('div.opts', { role: 'group', 'aria-label': label, 'data-rows': '' }, () => options().map((o) => h('button', {
  type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(chosen.value.includes(o.value)),
  onclick: () => { chosen.value = chosen.peek().includes(o.value) ? chosen.peek().filter((v) => v !== o.value) : [...chosen.peek(), o.value] },
}, h('span', o.title), h('span.help', o.about ?? ''))))

/** The words on a button of a row: a short one to see, and what it is about for a screen reader. @param {string} word @param {string} about */
export const brief = (word, about) => [word, h('span.sr', ` ${about}`)]

/**
 * Which field of a form the server refused, when the server says so. PeersService.Save names none yet, so its sentence stands above the buttons.
 * Once a refusal carries the field, it is read here and nowhere else.
 * @param {import('../link/outcome.js').Outcome} o @returns {string}
 */
export const refusedField = (o) => o.field
