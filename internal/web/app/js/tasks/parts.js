// What the pages of Tasks share: the line of pages at the top, priorities, pickers for a conversation, a model and a folder, and the way on for a
// browser the server refuses because it is not on the server's computer.

import { each, h, when } from '../core/dom.js'
import { typesIn } from '../core/focus.js'
import { address } from '../core/router.js'
import { settled } from '../core/settled.js'
import { computed, effect, inject, onCleanup, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { ProviderService } from '../gen/provider.js'
import { SessionService } from '../gen/sessions.js'
import { follow, load, tell, writing } from '../link/link.js'
import { VISIT } from '../shell/layout.js'
import { openChat } from '../shell/nav.js'
import { pageOf, special } from '../shell/registry.js'
import { choices, field, select, toggle } from '../ui/fields.js'
import { ago } from '../ui/format.js'
import { button, copyButton, note } from '../ui/parts.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @template T @typedef {import('../core/signal.js').Signal<T>} Signal */

/** Whether a media query holds, as a live value. @param {string} query */
export function media(query) {
  const found = matchMedia(query)
  const now = signal(found.matches)
  const heard = () => { now.value = found.matches }
  found.addEventListener('change', heard)
  onCleanup(() => found.removeEventListener('change', heard))
  return now
}

/** The pages of the place side by side. They stand over every page of it, so the board keeps the whole width. */
export function pagesLine() {
  /** @type {import('../shell/registry.js').Visit} */
  const visit = inject(VISIT)
  return h('nav.pages', { 'aria-label': 'Tasks' }, (pageOf(visit.page.id)?.place.pages ?? []).map((p) => h('a', { href: address(p.id), 'aria-current': p.id === visit.page.id ? 'page' : null }, p.title,
    () => { const c = p.count?.(); return c?.n ? h('b', { class: c.need ? 'need' : '' }, c.n) : null })))
}

/** The four cuts of a priority. A number past them is written out. @param {number} n */
export const priority = (n) => h('span.pri', { role: 'img', title: `Priority ${n}. Higher goes first.`, 'aria-label': `Priority ${n}` }, n > 4 || n < 0 ? h('span.over', `P${n}`) : [1, 2, 3, 4].map((i) => h('i', { class: i <= n ? 'on' : '' })))

/** Text with one entry on each line. @param {string} text */
export const linesOf = (text) => text.split('\n').map((l) => l.trim()).filter(Boolean)

/** A whole number a person typed, null for none. @param {string} text */
export const numberOf = (text) => (/^\s*-?\d+\s*$/.test(text) ? Number(text) : null)

/** A switch with a sentence about it. @param {{ title: string, about?: Child, on: () => boolean, run: (on: boolean) => void, disabled?: () => boolean }} o */
export const switchLine = ({ title, about, on, run, disabled }) => h('div.row.apart.switchline', h('div', h('b', title), about ? h('div.help', about) : null), toggle({ label: title, on, run, disabled, bare: true }))

/** A choice held in a signal as a switch. @param {string} title @param {Child} about @param {Signal<boolean>} held */
export const flag = (title, about, held) => switchLine({ title, about, on: () => held.value, run: (on) => { held.value = on } })

/** The link to a conversation, once the client has the page for one. @param {() => string} session @param {string} [title] @param {() => string} [profile] */
export const talkLink = (session, title = 'Open its conversation', profile = () => '') => () => (session() && special.console
  ? h('a.btn.sm.ghost', { href: address(special.console.id, session(), { profile: profile() }) }, title) : null)

/** Puts a command line into the message field of a conversation, or shows it where there is no page for one. @param {string} line */
export const lineButton = (line) => (special.console ? button({ title: line, run: () => { openChat({ text: line }) } }, { small: true, kind: 'ghost' }) : h('span.row', h('code', line), copyButton(() => line)))

/** Follows a conversation while a part of the page is about it. The server lets a window change one that another window holds only while it does.
 * @param {() => string} session */
export function attended(session) { effect(() => { const id = session(); if (id) untrack(() => follow('', id)) }) }

/** Whether this window may change a conversation, undefined until the server said. @param {string} session */
export const mayChange = (session) => (session ? writing(session).can : undefined)

/** What stands beside a conversation another window holds. @param {string} session @returns {Child} */
export const held = (session) => (mayChange(session) === false ? h('span.t2', ' Another window holds this conversation, so it changes only there. It is free once that window closes.') : null)

/**
 * A conversation of the profile, found by its title. The window follows the one that is chosen, so it may be changed.
 * @param {{ value: Signal<string>, label: string, help?: Child, error?: () => string, none?: string }} o none is the choice of no conversation.
 */
export function conversation({ value, label, help, error, none }) {
  const query = signal('')
  const asked = settled(() => query.value.trim(), 180)
  const found = load(() => SessionService.List({ filter: { limit: 40, search: asked.value ?? '', picker: true } }), { name: 'The conversations' })
  const options = computed(() => {
    const all = (found.value?.sessions ?? []).map((s) => ({ value: s.id, title: `${s.title || s.preview || 'Untitled'} · ${ago(s.updated)}` }))
    // One that was chosen stays chosen while the search shows others.
    if (value.value && !all.some((o) => o.value === value.value)) all.unshift({ value: value.value, title: value.value })
    return [{ value: '', title: none ?? (found.state === 'loading' ? 'Reading the conversations' : all.length ? 'Choose a conversation' : 'No conversation found') }, ...all]
  })
  attended(() => value.value)
  return field({ label, help: [help ?? null, () => (found.state === 'broken' ? found.error?.message : null), () => (value.value ? held(value.value) : null)], error }, (tied) => h('div.pickone',
    h('input.in', { type: 'text', value: query, placeholder: 'Search by title', 'aria-label': `Search for ${label.toLowerCase()}`, autocomplete: 'off', spellcheck: false, oninput: (/** @type {any} */ e) => { query.value = e.target.value } }),
    choices({ value, tied, options: () => options.value })))
}

let lists = 0

/** A folder on the server's computer: typed, or one of those the client knows. @param {{ value: Signal<string>, label: string, known?: () => string[], help?: Child, error?: () => string, focus?: boolean, placeholder?: string }} o */
export function folder({ value, label, known = () => [], help, error, focus, placeholder = '/home/me/project' }) {
  const id = `folders-${++lists}`
  return field({ label, help, error }, (tied) => [h('input.in', { ...tied, type: 'text', value, list: id, placeholder, autocomplete: 'off', spellcheck: false, 'data-focus': focus, class: () => (error?.() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { value.value = e.target.value } }),
    h('datalist', { id }, each(() => [...new Set(known())], (f) => f, (f) => h('option', { value: f.peek() })))])
}

/**
 * A model of one of the connected providers, with the efforts it has. All three are empty for what the profile uses.
 * @param {{ provider: Signal<string>, model: Signal<string>, effort: Signal<string>, error?: () => string }} o
 */
export function modelFields({ provider, model, effort, error }) {
  const providers = load(() => ProviderService.List({}), { name: 'The providers' })
  const models = load(() => (provider.value ? ProviderService.Models({ provider: provider.value, cached: true }) : null), { name: 'The models' })
  const efforts = load(() => ConfigService.Options({ key: 'agent.reasoning_effort' }), { name: 'The reasoning efforts' })
  const own = 'What the profile uses'
  const chosen = () => models.value?.details.find((m) => m.id === model.value)
  return h('div.trio',
    select({ label: 'Provider', value: { get value() { return provider.value }, set value(v) { provider.value = v; model.value = '' } }, options: () => [{ value: '', title: own }, ...(providers.value?.providers ?? []).map((p) => ({ value: p.name, title: p.displayName || p.name }))], error }),
    select({ label: 'Model', value: model, disabled: () => !provider.value, options: () => [{ value: '', title: provider.value ? 'Choose a model' : own }, ...(models.value?.details ?? []).map((m) => ({ value: m.id, title: m.title || m.id, badge: m.note })), ...(model.value && models.value && !chosen() ? [{ value: model.value, title: model.value }] : [])] }),
    select({ label: 'Reasoning effort', value: effort, options: () => {
      const only = chosen()?.efforts ?? []
      return [{ value: '', title: own }, ...(efforts.value?.options ?? []).filter((o) => o.value && (!only.length || only.includes(o.value))).map((o) => ({ value: o.value, title: o.title || o.value }))]
    } }))
}

/**
 * The way on for a browser the server refuses because it is not on the server's computer. A browser the terminal there opened may do it.
 * @param {() => import('../link/refusal.js').Refusal | null | undefined} error
 */
export const fromTerminal = (error) => when(() => error()?.code === 'permission_denied', () => note('', h('strong', 'Open this page from the terminal'), h('p', 'Start ', h('code', 'icebath'), ' on the server\'s computer and enter ', h('code', '/web'), ', or choose “Open in browser” on this page there. The browser it opens may do this.')))

/** Sends a form with Enter in a field of several lines. Shift+Enter starts a new line. @param {KeyboardEvent} e */
export function enterSends(e) {
  if (e.key !== 'Enter' || e.shiftKey || e.isComposing || !(e.target instanceof HTMLTextAreaElement)) return
  e.preventDefault()
  e.target.form?.requestSubmit()
}

/** Whether the focus is free to be put back on what the person was on: nothing has it. */
export const focusIsFree = () => document.activeElement === document.body || !document.activeElement || !typesIn(document.activeElement) && !document.activeElement.isConnected

/** Reads a value without following it. @template T @param {() => T} f */
export const now = (f) => untrack(f)

/** JSON as an object, null when it is none. @param {string} text @returns {Record<string, any> | null} */
export function objectOf(text) {
  try { const v = JSON.parse(text); return v && typeof v === 'object' && !Array.isArray(v) ? v : null } catch { return null }
}

/**
 * Several of a list, with a search when it is long. The order they were chosen in stays.
 * @param {{ label: string, value: Signal<string[]>, options: () => import('../ui/fields.js').Option[], none: string, help?: Child }} o
 */
export function several({ label, value, options, none, help }) {
  const query = signal('')
  const toggled = (/** @type {string} */ v) => value.update((all) => (all.includes(v) ? all.filter((x) => x !== v) : [...all, v]))
  const shown = () => { const q = query.value.trim().toLowerCase(); return options().filter((o) => value.value.includes(o.value) || !q || `${o.title} ${o.about ?? ''}`.toLowerCase().includes(q)).slice(0, 60) }
  return h('div.f', h('div.flabel', label, () => (value.value.length ? h('span.muted', `, ${value.value.length} chosen`) : null)),
    when(() => options().length > 8, () => h('input.in', { type: 'text', value: query, 'aria-label': `Search: ${label}`, placeholder: 'Search', autocomplete: 'off', oninput: (/** @type {any} */ e) => { query.value = e.target.value } })),
    h('div.opts.several', { role: 'group', 'aria-label': label, 'data-rows': '' }, each(shown, (o) => o.value, (o) => h('button', { type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(value.value.includes(o.value.value)), onclick: () => toggled(o.peek().value) },
      h('span', () => o.value.title), h('span.help.clip', () => o.value.about ?? '')), () => h('p.help.none', none))), help ? h('p.help', help) : null)
}

/** What an answer said, split into its sentence and what it warns of. The board marks a warning in its messages with a sign. @param {string} message @returns {{ said: string, warning: string }} */
export function splitWarning(message) {
  const [said, ...rest] = message.split(/\n*⚠\s*/)
  return { said: said.trim(), warning: rest.join('\n').trim() }
}

/**
 * Runs an action whose good end the page shows by itself, so it is not told as a notice too. Anything else it says is told.
 * @param {import('../link/act.js').Action<any, any>} action @param {() => Promise<import('../link/outcome.js').Outcome>} run
 */
export async function quietly(action, run) {
  const stop = effect(() => { action.outcome.value })
  try {
    const o = await run()
    if ((o.tone !== 'good' || o.detail) && !o.error?.stopped && o.said) tell({ tone: o.tone, title: o.tone === 'bad' ? action.name : '', said: o.said, detail: o.detail, next: o.next })
    return o
  } finally { stop() }
}

/** Who holds a card by hand. The server names the profile, the computer and the program, as in hand:default@host:42. @param {string | undefined} claim */
export function holder(claim) {
  const who = /^hand:([^@]+)@/.exec(claim ?? '')?.[1] ?? claim ?? ''
  return who && `@${who}`
}
