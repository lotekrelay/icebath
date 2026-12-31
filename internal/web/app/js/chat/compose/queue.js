// The messages that wait while a reply runs: in short in the column on the right, and in full in the panel, where they are changed.

import { each, h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { enter } from '../../core/rows.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { AgentService, PendingState } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { did } from '../../link/outcome.js'
import { button, empty, note, outcome, st } from '../../ui/parts.js'
import { block } from '../part.js'
import { whereOf } from './where.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/plugins_agent.js').Pending} Pending */
/** @typedef {import('../../core/dom.js').Child} Child */

/** How many show in the column. */
const FEW = 5
/** What a dragged message is known by, so nothing else is taken for one. */
const DRAGGED = 'application/x-icebath-queued'

/** @param {Chat} chat @returns {readonly Pending[]} */
const waiting = (chat) => chat.now.queue.value?.messages ?? []
const steers = (/** @type {Pending} */ p) => p.state === PendingState.STEERING
const isHeld = (/** @type {Pending} */ p) => p.state === PendingState.HELD

/** How a message stands, in a word or two. @param {Pending} p @returns {[import('../../ui/parts.js').Mark, string]} */
function standing(p) {
  if (steers(p)) return ['run', p.subagent ? `steers ${p.subagent}` : 'steers the reply']
  if (isHeld(p)) return ['warn', p.result ? 'background result, held' : 'held']
  return ['off', p.result ? 'background result' : 'queued']
}

/** Why messages are held. The server gives the reason as a part of a sentence. @param {string} reason */
const because = (reason) => `Held because ${reason.replace(/\.$/, '')}.`

/** What goes next, in the column on the right. @param {Chat} chat @returns {Child} */
export function queueBlock(chat) {
  const all = () => waiting(chat), held = () => chat.now.queue.value?.held ?? ''
  const release = releases(chat)
  return when(() => all().length > 0, () => block(() => (chat.busy() ? 'Next, when this reply ends' : 'Next'), () => count(all()),
    when(() => !!held(), () => h('div.qheld', st('warn', () => because(held())), button({ title: 'Send now', run: () => { release.run() } }, { small: true, action: release }), outcome(release))),
    each(() => all().slice(0, FEW), (p) => p.id, (p, i) => h('div.q-item', h('span.muted', () => i.value + 1), h('div', h('p.few', () => p.value.text), () => (steers(p.value) || p.value.result || isHeld(p.value) ? h('div.qstate', st(...standing(p.value))) : null)))),
    h('div.row.acts', button({ title: 'Open the queue', run: () => chat.show('queue', '') }, { small: true, kind: 'ghost', label: () => (all().length > FEW ? `All ${all().length}` : 'Change it') }))))
}

/** @param {readonly Pending[]} all */
function count(all) {
  const held = all.filter(isHeld).length, now = all.filter(steers).length, queued = all.length - held - now
  return [queued && `${queued} queued`, now && `${now} steering`, held && `${held} held`].filter(Boolean).join(', ')
}

/** @param {Chat} chat */
const releases = (chat) => act('Send the held messages', () => AgentService.ReleaseQueue({ sessionId: chat.id, profile: chat.profile }), (a) => did(a.said))

/** @type {import('../part.js').Panel} */
export const queuePanel = { title: 'Queue', key: 'Alt+Q', about: 'waiting messages next steering held', view }

/** @param {Chat} chat @returns {Child} */
function view(chat) {
  /** The order an answer gave, until the stream tells it too. @type {import('../../core/signal.js').Signal<readonly Pending[] | null>} */
  const answered = signal(/** @type {any} */ (null))
  effect(() => { chat.now.queue.value; answered.value = null })
  const all = () => answered.value ?? waiting(chat), held = () => chat.now.queue.value?.held ?? ''
  const at = () => ({ sessionId: chat.id, profile: chat.profile })
  // The list follows the stream, so an answer that only repeats it needs no words.
  const remove = act('Take the message out', (/** @type {string} */ id) => AgentService.RemoveQueued({ ...at(), id }), () => did())
  const move = act('Move the message', (/** @type {string} */ id, /** @type {number} */ to, /** @type {import('./where.js').Where} */ from) => AgentService.MoveQueued({ sessionId: from.id, profile: from.profile, id, to }), (a, _, __, from) => { if (from.shows()) answered.value = a.messages; return did() })
  const steer = act('Steer with the message', (/** @type {string} */ id) => AgentService.SteerQueued({ ...at(), id }), () => did())
  const release = releases(chat)
  const clear = act('Clear the queue', (/** @type {import('./where.js').Where} */ from) => AgentService.ClearQueue({ sessionId: from.id, profile: from.profile }), (a) => did(a.said), {
    confirm: () => ({ title: 'Clear the queue?', text: `${all().length === 1 ? 'The message that waits' : `The ${all().length} messages that wait`} will not be sent.`, yes: 'Clear it', danger: true }) })
  const actions = [remove, move, steer, release, clear]
  /** Only the last thing done says how it went. @param {() => void} f */
  const alone = (f) => { for (const a of actions) a.clear(); f() }

  const chosen = signal(untrack(() => chat.about.value))
  /** The chosen message. The choice stays at its place when its message goes. */
  let place = 0
  const now = computed(() => { const list = all(), i = list.findIndex((p) => p.id === chosen.value); return list.length ? list[i >= 0 ? i : Math.min(place, list.length - 1)] : undefined })
  const order = () => all().filter((p) => !steers(p))
  effect(() => { const p = now.value; if (p) place = all().indexOf(p) })
  /** @type {HTMLElement} */
  let list
  // The focus goes to the neighbor when the message that had it goes.
  let had = false
  effect(() => { const p = now.value; untrack(() => { if (had && p) queueMicrotask(() => { const row = [...(list?.querySelectorAll('[data-row]') ?? [])].find((r) => /** @type {HTMLElement} */ (r).dataset.id === p.id); if (row && (document.activeElement === document.body || !document.activeElement)) enter(/** @type {HTMLElement} */ (row)) }) }) })

  /** @param {Pending} p */
  function edit(p) {
    // On a narrow window the panel lies over the field.
    if (matchMedia('(max-width: 1140px)').matches) chat.hide()
    chat.write(p.text, { queued: p.id })
  }
  /** Moves go one after the other, each from where the one before it left the message. */
  let moves = Promise.resolve()
  /** @param {string} id @param {(ids: string[], from: number) => number} where Its new place among the queued ones, from 0. */
  function moveTo(id, where) {
    const from_ = whereOf(chat)
    chosen.value = id
    moves = moves.then(async () => {
      if (!from_.shows()) return
      const ids = untrack(order).map((p) => p.id), from = ids.indexOf(id), to = where(ids.filter((x) => x !== id), from)
      if (from < 0 || to === from || to < 0 || to >= ids.length) return
      for (const a of actions) a.clear()
      await move.run(id, to + 1, from_)
    })
  }
  /** @param {number} by */
  const step = (by) => () => { const p = now.peek(); if (p) moveTo(p.id, (_, from) => from + by) }
  /** @returns {import('../../core/keys.js').Command[]} */
  const commands = () => {
    const p = now.value
    if (!p) return []
    const i = order().indexOf(p), n = order().length
    return [
      { title: 'Edit', key: 'e', when: () => !p.result, run: () => edit(p) },
      { title: 'Earlier', key: '[', repeats: true, when: () => i > 0, run: step(-1) },
      { title: 'Later', key: ']', repeats: true, when: () => i >= 0 && i < n - 1, run: step(1) },
      { title: 'Steer now', key: 's', when: () => chat.busy() && !steers(p) && !p.result, run: () => alone(() => steer.run(p.id)) },
      { title: 'Take out', key: 'x', danger: true, run: () => alone(() => remove.run(p.id)) },
    ]
  }
  const whole = () => [
    { title: 'Send the held now', key: 'r', when: () => !!held() || all().some(isHeld), run: () => alone(() => release.run()) },
    { title: 'Clear the queue', key: 'X', danger: true, when: () => all().length > 0, run: () => alone(() => clear.run(whereOf(chat))) },
  ]
  useCommands(() => [...commands(), ...whole()].map((c) => ({ ...c, group: 'Queue' })), { shown: chat.active })

  /** Where a dragged message would go: before this one, or behind the last. */
  const target = signal('')
  /** @param {DragEvent} e @param {Pending} p */
  function ondragover(e, p) {
    if (!e.dataTransfer?.types.includes(DRAGGED) || steers(p)) return
    e.preventDefault()
    const r = /** @type {HTMLElement} */ (e.currentTarget).getBoundingClientRect()
    target.value = `${e.clientY > r.top + r.height / 2 ? 'after' : 'before'} ${p.id}`
  }
  /** @param {DragEvent} e */
  function ondrop(e) {
    const id = e.dataTransfer?.getData(DRAGGED), [side, to] = target.value.split(' ')
    target.value = ''
    if (!id || !to) return
    e.preventDefault()
    if (id !== to) moveTo(id, (rest, from) => { const n = rest.indexOf(to); return n < 0 ? from : n + (side === 'after' ? 1 : 0) })
  }

  return h('div.queue', { onfocusin: () => { had = true }, onfocusout: (/** @type {FocusEvent} */ e) => { if (e.relatedTarget && !(/** @type {Element} */ (e.currentTarget)).contains(/** @type {Node} */ (e.relatedTarget))) had = false } },
    when(() => !!held(), () => note('warn', () => because(held()))),
    h('div.qlist', { ref: (/** @type {any} */ x) => { list = x }, 'data-rows': '', role: 'listbox', 'aria-label': 'Waiting messages', 'data-focus': () => all().length > 0, ondragleave: (/** @type {DragEvent} */ e) => { if (!(/** @type {Element} */ (e.currentTarget)).contains(/** @type {Node | null} */ (e.relatedTarget))) target.value = '' }, ondrop },
      each(all, (p) => p.id, (p, i) => h('div.qrow', {
        'data-row': '', 'data-id': p.peek().id, role: 'option', tabIndex: () => (now.value === p.value ? 0 : -1), 'aria-selected': () => String(now.value === p.value), draggable: () => (steers(p.value) ? null : 'true'),
        class: { before: () => target.value === `before ${p.value.id}`, after: () => target.value === `after ${p.value.id}` },
        onfocus: () => { chosen.value = p.peek().id }, onclick: () => { chosen.value = p.peek().id },
        ondblclick: () => { if (!p.peek().result) edit(p.peek()) },
        onkeydown: (/** @type {KeyboardEvent} */ e) => {
          if (e.key === 'Enter' && !p.peek().result) { e.preventDefault(); edit(p.peek()) }
          if (e.key === 'Delete') { e.preventDefault(); alone(() => remove.run(p.peek().id)) }
        },
        ondragstart: (/** @type {DragEvent} */ e) => { e.dataTransfer?.setData(DRAGGED, p.peek().id); if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move' }, ondragend: () => { target.value = '' },
        ondragover: (/** @type {DragEvent} */ e) => ondragover(e, p.peek()),
      }, h('span.muted', () => i.value + 1), h('div', h('p', () => p.value.text), h('div.qstate', () => st(...standing(p.value)), () => (p.value.reached.length ? h('span.muted', `Read by ${p.value.reached.join(' and ')}`) : null)))))),
    when(() => all().length > 0,
      () => [h('div.row.acts', each(() => [...commands(), ...whole()].filter((c) => c.when?.() !== false), (c) => c.title, (c) => button({ title: c.peek().title, key: c.peek().key, run: () => c.peek().run() }, { register: false, small: true, kind: c.peek().danger ? 'no' : '' })))],
      () => empty('Nothing waits', 'A message you send while a reply runs can wait here until the reply is done.', button({ title: 'Write one', run: () => { chat.hide(); chat.field.focus() } }, { focus: true }))),
    actions.map(outcome))
}
