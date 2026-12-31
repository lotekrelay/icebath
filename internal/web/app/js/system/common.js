// What the pages of System share: the shape of a page, text of the outside made safe to read, the lines of a run, and the way on for a browser
// the server treats as another computer.

import { choose, each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, effect, root, signal, untrack } from '../core/signal.js'
import { SignIn } from '../gen/webapp.js'
import { here, stayed } from '../link/here.js'
import { webapp } from '../shell/arrival.js'
import { layout, pageHead } from '../shell/layout.js'
import { tabs } from '../ui/fields.js'
import { ago, moment } from '../ui/format.js'
import { button, meter, note, outcome, st } from '../ui/parts.js'
import { reveal } from '../ui/reveal.js'

export { reveal }

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../ui/parts.js').Mark} Mark */
/** @typedef {import('../shell/registry.js').Visit} Visit */
/** @typedef {import('../link/act.js').Action<any, any>} Action */
/** @typedef {{ text: string, tone?: Mark }} Line */

/** The shape of every page of the place. @param {{ title: string, about?: Child, actions?: Child, main: Child }} o */
export const frame = ({ title, about, actions, main }) => layout({ head: pageHead({ title, about, actions }), main: h('div.sys', main) })

/**
 * The parts of a page over the whole of it. The settings links of the shell lead to ?tab=settings.
 * @param {string} label @param {Visit} visit @param {() => { value: string, title: string, count?: () => Child, view: () => Child }[]} options
 */
export function views(label, visit, options) {
  const value = visit.param('tab', untrack(options)[0].value), el = h('div.sys-views', tabs({ label, value, options }))
  // On a narrow window the tabs scroll, and the one that shows is kept in sight.
  effect(() => { value.value; if (visit.shown.value) requestAnimationFrame(() => el.querySelector('.tabs [aria-selected=true]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })) })
  return el
}

/** A part that scrolls as a whole. @param {...Child} children */
export const sheet = (...children) => h('div.sys-sheet', children)

/** A heading with what stands under it, with its actions on the heading's line. @param {Child} title @param {Child} actions @param {...Child} children */
export const block = (title, actions, ...children) => h('section.sys-block', h('header', h('h2', title), h('span.grow'), actions), children)

/** Text of the outside on one line, with what hides in it written out. @param {string} text */
export const oneLine = (text) => reveal(text.trim().replace(/\s*\n\s*/g, ' '))

/** Whether the server refused one of these because of who asks. @param {(import('../link/load.js').Source<any> | Action)[]} of */
export const refusedHere = (of) => of.some((x) => ('outcome' in x ? x.outcome.value?.error?.code : x.error?.code) === 'permission_denied')

/** The browser that shows this page, once the server said which it is. */
export function thisBrowser() {
  const state = webapp()
  return () => state.value?.browsers.find((b) => b.current)
}

/**
 * The way on once the server refused something to a browser that signed in with the password, which it treats as another computer.
 * @param {(import('../link/load.js').Source<any> | Action)[]} of @param {string} [other] Another way there is.
 */
export const terminalWay = (of, other = '') => when(() => refusedHere(of), () => {
  const mine = thisBrowser()
  return when(() => mine()?.signIn === SignIn.PASSWORD, () => note('warn', 'This browser signed in with the password, so the server treats it as another computer. Open this page from the terminal on the server\'s computer with ',
    h('code', 'Alt+K'), ' or ', h('code', '/webapp open'), ', and it may do this.', other ? ` ${other}` : ''))
})

/** How far away a time is, moving on by itself, with the whole time as its title. @param {() => Date | null | undefined} at @param {string} [none] */
export function since(at, none = '') {
  const now = clock(15_000)
  return () => (at() ? h('span', { title: moment(at()) }, ago(at(), now.value)) : none)
}

/** The lines of something that runs. It stays at its end while the person has not scrolled away from it.
 * @param {() => readonly Line[]} lines @param {string} label */
export function feed(lines, label) {
  /** @type {HTMLElement} */
  let el
  let end = true
  const some = computed(() => { const all = lines(), from = Math.max(0, all.length - 400); return all.slice(from).map((l, i) => ({ ...l, n: from + i })) })
  effect(() => { some.value; if (end) queueMicrotask(() => { if (el) el.scrollTop = el.scrollHeight }) })
  return h('div.sys-feed', { ref: (/** @type {any} */ x) => { el = x }, tabindex: 0, role: 'log', 'aria-label': label, onscroll: () => { end = el.scrollHeight - el.scrollTop - el.clientHeight < 24 } },
    each(some, (l) => l.n, (l) => h('div', { class: () => l.value.tone ?? '' }, () => reveal(l.value.text))))
}

/** @typedef {{ lines: Line[], status: string, share: number | null }} Going What a run shows: its lines, what it does now and how far it is from 0 to 1. */
/** @returns {Going} */
export const nothingYet = () => ({ lines: [], status: '', share: null })
/** @param {Going | undefined} going @param {string} text @param {Mark} [tone] @returns {Going} */
export const said = (going = nothingYet(), text, tone = '') => (text.trim() ? { ...going, lines: [...going.lines, { text, tone }] } : going)

/**
 * A run on the page: what it does, how far it is, what it said, a way to stop it, and how it ended.
 * @param {import('../link/act.js').Action<any, Going>} run @param {{ label: string, stop?: boolean, after?: Child }} o
 */
export const runView = (run, { label, stop = true, after }) => when(() => run.pending.value || !!run.outcome.value && !(run.outcome.value.error?.stopped && !run.outcome.value.said), () => h('div.sys-run', { role: 'group', 'aria-label': label },
  when(() => run.pending.value, () => h('div.row.apart', st('run', () => run.progress.value?.status || label), stop ? button({ title: 'Stop', run: () => run.stop() }, { small: true }) : null)),
  when(() => run.pending.value && run.progress.value?.share !== null && run.progress.value?.share !== undefined, () => meter(() => [run.progress.value?.share ?? 0], () => run.progress.value?.status || label, { small: true })),
  when(() => !!run.progress.value?.lines.length, () => feed(() => run.progress.value?.lines ?? [], label)),
  outcome(run), when(() => !!run.outcome.value?.error?.stopped, () => h('p.help', 'It was stopped. What it did before that stays.')), after))

/** A switch on a line of its own, with what it does under its name. @param {string} title @param {Child} about @param {{ value: boolean }} on */
export const check = (title, about, on) => h('div.row.apart.sys-check', h('div', h('b', title), about ? h('div.help', about) : null),
  h('button.sw', { type: 'button', role: 'switch', 'aria-label': title, 'aria-checked': () => String(on.value), onclick: () => { on.value = !on.value } }))

/** Several of a list, each with a switch. @param {string} label @param {() => { value: string, title: string }[]} all @param {{ value: string[] }} chosen */
export const several = (label, all, chosen) => h('div.sys-several', { role: 'group', 'aria-label': label }, each(all, (o) => o.value, (o) => {
  const on = () => chosen.value.includes(o.value.value)
  return h('button.sys-pick', { type: 'button', role: 'checkbox', 'aria-checked': () => String(on()), onclick: () => { const v = o.peek().value; chosen.value = on() ? chosen.value.filter((x) => x !== v) : [...chosen.value, v] } }, () => o.value.title)
}))

/** A value from the address or the first of a list. @param {() => string} first */
export function firstOf(first) {
  const own = signal('')
  return { get value() { return own.value || first() }, set value(v) { own.value = v } }
}

/** A button inside a row of a table. The row is the stop of the Tab key and has the button's key, so the button is for the pointer. @param {HTMLElement} el */
export const inRow = (el) => { el.tabIndex = -1; return el }

/** Shares of one amount as bars under each other, compared with the largest. @param {() => { name: string, key: string, size: number, shown: Child, about?: Child, href?: string }[]} rows href makes the name a link. */
export const bars = (rows) => h('div.sys-bars', each(rows, (r) => r.key, (r) => {
  const most = () => Math.max(1, ...rows().map((x) => x.size))
  return h('div', h('span.name', r.peek().href ? h('a', { href: () => r.value.href }, () => r.value.name) : () => r.value.name), meter(() => [r.value.size / most()], () => r.value.key), h('b.num', () => r.value.shown), h('span.help.clip', () => r.value.about ?? ''))
}))

/** Chooses what shows by a key and draws nothing for an empty one. @param {() => string} key @param {(key: string) => Child} make */
export const whenKey = (key, make) => choose(key, (k) => (k ? make(k) : null))

/**
 * What an action found, for as long as the window stays in the profile it asked for. An answer that comes for the profile before is not kept.
 * @template T @param {T} initial
 */
export function ofProfile(initial) {
  const held = signal(initial)
  effect(() => { here.profile.value; untrack(() => { held.value = initial }) })
  return { get value() { return held.value }, set value(v) { if (stayed()) held.value = v }, peek: () => held.peek() }
}

/** Something the window follows from the first time anything asks for it, such as for a number beside a page. @template T @param {() => T} make @returns {() => T} */
export function once(make) {
  /** @type {T | undefined} */
  let made
  return () => (made ??= untrack(() => root(() => make())))
}
