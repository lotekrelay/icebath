// The picker of one control: what holds and why, a filter over the choices, and how far the choice goes. It opens where the control stands, and as
// a dialog when the control is not on screen.

import { choose, h, when } from '../../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { GuardAnswer } from '../../gen/provider.js'
import { dismiss, tell } from '../../link/desk.js'
import { segments } from '../../ui/fields.js'
import { number, when as clock } from '../../ui/format.js'
import { dialog, overlay } from '../../ui/overlay.js'
import { button, iconButton, note, outcome, show, st } from '../../ui/parts.js'
import { changer } from './change.js'
import { accounts, back, holds, models, offered, projects, reaches } from './choices.js'
import { chooser } from './chooser.js'
import { capital, factsOf, titled } from './facts.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./facts.js').Facts} Facts */
/** @typedef {import('./facts.js').Knob} Knob */
/** @typedef {import('./choices.js').Choice} Choice */
/** @typedef {import('./change.js').Reach} Reach */

/** Notes where the control of a knob stands, for as long as the component lives. @param {Facts} f @param {Knob} k @returns {(el: HTMLElement) => void} */
export const standsAt = (f, k) => (el) => {
  f.places.set(k, [...(f.places.get(k) ?? []), el])
  onCleanup(() => { f.places.set(k, (f.places.get(k) ?? []).filter((x) => x !== el)) })
}

/** Whether a person can see it where it is. @param {HTMLElement} el */
export function inSight(el) {
  if (!el.isConnected || !el.checkVisibility({ visibilityProperty: true })) return false
  const r = el.getBoundingClientRect()
  return r.width > 0 && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth
}

let open = ''
/** The notice of the change before, which the next one takes the place of. */
let told = 0

/** Opens the picker of a control. @param {Chat} chat @param {Facts} f @param {Knob} k */
export function openPicker(chat, f, k) {
  if (open === k) return
  const at = [...(k === 'edits' ? f.places.get('approvals') ?? [] : []), ...(f.places.get(k) ?? [])].filter(inSight).at(-1), name = untrack(() => f.title(k)[0])
  open = k
  const onclose = () => { open = '' }
  const inside = (/** @type {() => void} */ close) => picker(chat, k, close)
  if (!at) return void dialog(name, (close) => h('div.picker', inside(close)), { onclose })
  overlay((close) => h('div.pop.picker', { role: 'dialog', 'aria-label': name, ref: (/** @type {HTMLElement} */ el) => queueMicrotask(() => place(el, at)) },
    h('header', h('b', name), iconButton('close', 'Close', close)), inside(close)), { kind: 'pop', at, onclose })
}

/** Puts a popover on the side of its control that has more room. @param {HTMLElement} el @param {HTMLElement} at */
function place(el, at) {
  if (innerWidth <= 700) return
  const r = at.getBoundingClientRect(), below = innerHeight - r.bottom, up = below < r.top && below < 460
  el.style.top = up ? 'auto' : `${r.bottom + 6}px`
  el.style.bottom = up ? `${innerHeight - r.top + 6}px` : 'auto'
  el.style.maxHeight = `${(up ? r.top : below) - 18}px`
}

/** What holds for a control, and why. @param {Chat} chat @param {Facts} f @param {Knob} k @param {boolean} [beside] The value stands beside it already. */
export function standing(chat, f, k, beside) {
  const c = chat.knobs.value, said = beside ? `${capital(f.source(k))}.` : `${f.words(k)}, ${f.source(k)}.`
  if (k === 'model' && c?.modelOnce) return `${c.modelOnce} for the next reply only, then ${c.model}.`
  if (k === 'speed') return `${said} ${pace(chat)}`.trim()
  if (k === 'approvals') {
    const pinned = f.rules.value?.pinnedMode
    if (f.rules.value?.launched) return 'icebath was started without approval requests, so no conversation asks.'
    return pinned ? `${said} Your administrator allows nothing that asks less than ${titled(f.setting(k), pinned)}.` : said
  }
  return said
}

/** What the chosen speed comes to right now, nothing for the normal one or a faster tier in use. @param {Chat} chat */
export function pace(chat) {
  const c = chat.knobs.value
  if (c?.fastUntil) return `It answers fast until ${clock(c.fastUntil)}.`
  if (!c || c.tier || !c.speed || c.speed === 'normal') return ''
  return c.speed === 'auto' || c.speed === 'cold' ? 'It answers at normal speed outside the fast window.' : 'This model has no faster tier, so it answers at normal speed.'
}

/** Why a control has no choices. @type {Partial<Record<Knob, string>>} */
const NOTHING = {
  model: 'No connected provider lists a model. Connect a provider first.', effort: 'This model does not reason, so there is no effort to choose.',
  approvals: 'icebath was started without approval requests, so no conversation has a mode of its own until it restarts.', project: 'This profile has no project yet.',
}

/** @param {Chat} chat @param {Knob} k @param {() => void} close */
function picker(chat, k, close) {
  const f = factsOf(chat), change = changer(chat, f)
  /** @type {HTMLElement} */
  let el
  /** The conversation the picker is about. */
  const from = { id: chat.id, profile: chat.profile }
  // It goes with its conversation. One that begins or goes on under another ID stays the same one while a choice is on its way.
  effect(() => { const { id, profile } = chat; if ((from.id && id !== from.id) || profile !== from.profile) untrack(() => { if (!change.pending()) queueMicrotask(close) }) })
  const query = signal(''), to = signal(/** @type {Reach} */ ('here')), anew = signal(false)
  /** @type {import('../../link/load.js').Source<import('./choices.js').Shelf> | null} */
  const shelf = k === 'model' ? models(chat, () => anew.value) : k === 'account' || k === 'limit' ? accounts(chat, k) : k === 'project' ? projects(chat) : null
  const held = () => reaches(chat, f, k).find((r) => r.value === to.value)?.now ?? ''
  const inForce = (/** @type {Choice} */ c) => {
    if (c.pick.clear || c.group === 'Shortcuts') return false
    if (k === 'project') return c.pick.value === shelf?.value?.here
    if (c.pick.knob !== k) return c.pick.value === f.now(c.pick.knob)
    return c.pick.value === held() && (k !== 'model' || to.value === 'once' || c.pick.provider === chat.knobs.value?.provider)
  }
  /** When the agent asks is one menu: before commands, then before edits. */
  const asking = () => /** @type {const} */ (['approvals', 'edits']).flatMap((of) => {
    const clear = back(chat, f, of), group = f.title(of)[0]
    return [...offered(chat, f, of, 'here'), ...(clear ? [clear] : [])].map((c) => ({ ...c, group }))
  })
  const found = computed(() => {
    const words = query.value.toLowerCase().split(/\s+/).filter(Boolean)
    const all = (shelf ? shelf.value?.choices ?? [] : k === 'approvals' ? asking() : offered(chat, f, k, to.value)).filter((c) => holds(c, words))
    const clear = back(chat, f, k, to.value)
    if (clear && holds(clear, words)) all.push(clear)
    // A provider can take a model its list does not name.
    const name = query.value.trim(), using = chat.knobs.value
    if (k === 'model' && using?.provider && name && !/\s/.test(name) && shelf?.value && !all.some((c) => c.title === name)) {
      all.push({ group: 'Not in a list', title: name, about: `Try it on ${using.providerTitle}`, end: '', words: '', off: '', pick: { knob: 'model', provider: using.provider, value: name } })
    }
    return all
  })
  /** @param {{ holds: boolean, said: import('../../link/outcome.js').Outcome | null }} went */
  const settle = ({ holds: did, said }) => {
    if (!did) return
    dismiss(told)
    if (said?.said || said?.detail) told = tell({ tone: said.tone, title: from.id && chat.id !== from.id ? 'The conversation before' : '', said: said.said || said.detail, detail: said.said ? said.detail : '' })
    close()
  }
  const take = async (/** @type {Choice | undefined} */ c) => {
    if (!c || c.off || untrack(change.pending)) return
    // What is asked first opens as a dialog only while nobody types, so the focus waits beside the filter.
    if (c.pick.ask) el.focus({ preventScroll: true })
    settle(await change.run({ ...c.pick, reach: c.pick.clear ? c.pick.reach : to.peek(), at: { id: from.id || chat.id, profile: from.profile } }))
    if (c.pick.ask && el.isConnected) /** @type {HTMLElement | null} */ (el.querySelector('[data-focus]'))?.focus()
  }
  // What holds is read again after a change, and until then the choices are those of before it.
  const ready = () => !chat.knobs.busy && (shelf ? shelf.value !== undefined && shelf.state === 'ready' : !!f.settings.value && (k !== 'approvals' || (!!f.rules.value && f.rules.state !== 'broken')))
  const chosen = chooser({ name: f.title(k)[0], items: () => found.value, inForce, take, query, ready, busy: change.pending, nothing: NOTHING[k], plain: k === 'approvals' })

  const body = () => [
    h('p.help.now', () => standing(chat, f, k), k === 'approvals' ? ` Before edits: ${standing(chat, f, 'edits')}` : ''),
    chosen.filter,
    shelf ? show(shelf, chosen.list, { what: f.title(k)[0] }) : k === 'approvals' ? show(f.rules, chosen.list, { what: 'When the agent asks' }) : show(f.settings, chosen.list, { what: 'The choices' }),
    h('div.below',
      when(() => reaches(chat, f, k).length > 1, () => h('div.reach', h('span.muted', 'Applies to'), segments({ label: 'Applies to', value: /** @type {any} */ (to), options: () => reaches(chat, f, k) }))),
      outcome(/** @type {any} */ (change.shown)),
      () => (shelf?.value?.troubles ?? []).map((t) => h('p.help', st('warn', 'Attention', { bare: true }), ' ', t)),
      k === 'model' ? h('div.row', button({ title: 'Read the lists again', run: () => { if (anew.peek()) shelf?.reload(); else anew.value = true } }, { small: true, kind: 'ghost' }),
        button({ title: 'Connect a provider', run: () => { close(); if (!chat.go('providers')) chat.say('/providers') } }, { small: true, kind: 'ghost' }),
        () => (shelf?.value?.closed ? h('span.muted', `${number(shelf.value.closed)} not connected`) : null)) : null,
      k === 'project' ? h('div.row', button({ title: 'All projects', run: () => { close(); if (!chat.go('projects')) chat.say('/project') } }, { small: true, kind: 'ghost' })) : null),
  ]

  /** What the server says about a model before it is used, with the answers it takes. */
  const warning = () => {
    const { answer } = /** @type {import('./change.js').Warning} */ (change.warned.peek())
    /** @type {Record<string, [string, () => void]>} */
    const does = {
      [GuardAnswer.ONCE]: ['Use it', async () => settle(await change.confirm(false))],
      [GuardAnswer.ALWAYS]: ['Use it and stop asking', async () => settle(await change.confirm(true))],
      [GuardAnswer.OTHER]: ['Pick another model', () => { change.clear(); query.value = '' }],
    }
    return h('div.guard', { role: 'alert' }, note('warn', h('b', answer.title), h('p.pre', answer.text)), outcome(/** @type {any} */ (change.shown)),
      h('div.row.acts', answer.answers.filter((a) => does[a]).map((a) => button({ title: does[a][0], run: () => { if (!untrack(change.pending)) does[a][1]() } }, { focus: a === GuardAnswer.OTHER }))))
  }
  let first = true
  return h('div.picker-in', { tabindex: -1, ref: (/** @type {HTMLElement} */ x) => { el = x } }, choose(() => !!change.warned.value, (warned) => {
    // The person chose a model, so the focus goes on to what the server asks about it, and back after that.
    if (first) first = false
    else queueMicrotask(() => /** @type {HTMLElement | null} */ (el.querySelector('[data-focus]'))?.focus())
    return warned ? warning() : body()
  }))
}
