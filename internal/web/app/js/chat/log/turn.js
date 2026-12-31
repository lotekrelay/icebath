// One turn of the transcript: the question, which stays in view while its reply scrolls, the work, which folds to one line once it is done, and
// the answer.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { short, when as when_ } from '../../ui/format.js'
import { icon } from '../../ui/icons.js'
import { st } from '../../ui/parts.js'
import { elapsed } from './call.js'
import { doneOf, onOneLine, plural } from './content.js'
import { taskTree } from './result.js'
import { rowView } from './rows.js'
import { callOf, counted, resultOf, rowsOf, wordsOf } from './turns.js'

/** @typedef {import('./turns.js').Turn} Turn */
/** @typedef {import('./turns.js').Row} Row */
/** @typedef {import('../../core/dom.js').Child} Child */

/**
 * What the turns share.
 * @typedef {object} Page
 * @property {import('./rows.js').Desk} desk
 * @property {{ readonly value: Turn | undefined }} running The turn a reply runs in.
 * @property {{ readonly value: string }} current The key of the turn the person is at.
 * @property {(entry: import('./turns.js').Entry) => string} keyOf
 * @property {() => string} draftKey
 * @property {{ readonly value: boolean }} writes
 * @property {{ readonly value: boolean }} thinks
 * @property {() => ReadonlyMap<string, import('./turns.js').SideResult[]>} sides By turn.
 * @property {() => ReadonlySet<string>} working The delegations with a subagent at work.
 * @property {(e: import('./turns.js').Entry, newest: boolean) => boolean} told
 * @property {() => string} newest The key of the last turn.
 * @property {(key: string) => boolean} reading Whether folding the work of a turn would move what the person reads or holds.
 * @property {{ readonly value: boolean }} brief Every turn stands on two lines, for a look over a long conversation.
 * @property {(key: string) => void} goTo Leaves that look and goes to a turn.
 * @property {() => boolean} waits A request waits for the person.
 * @property {(t: () => Turn) => Child} bar
 */

/** @param {Page} page @param {{ readonly value: Turn, peek(): Turn }} t */
export function turnView(page, t) {
  const { desk } = page, { chat } = desk, key = t.peek().key
  const running = computed(() => page.running.value === t.value)
  const flip = desk.flip(`turn ${key}`)
  let ran = false, stays = false
  // Work that was being watched stays open while the person reads in it, and folds once they are done.
  const usual = computed(() => {
    if (running.value) return (ran = true)
    if (ran || stays) { ran = false; stays = page.reading(key) }
    return stays
  })
  const holds = computed(() => t.value.entries.some((e) => desk.marks(e.message)))
  const open = computed(() => flip.value ?? (usual.value || holds.value))
  const sides = computed(() => page.sides().get(key) ?? NONE)
  const loud = (/** @type {Row} */ r) => { const id = callOf(r)?.id ?? '', back = resultOf(r)?.result?.delegation?.delegationId ?? ''; return desk.chat.now.risks.value.has(id) || page.working().has(id) || (!!back && page.working().has(back)) }
  /** The pointer came by, so what can be done with the turn is offered. A long conversation has no room for the buttons of every turn. */
  const near = signal(false)
  const rows = computed(() => rowsOf(t.value, { open: open.value, running: running.value, keyOf: page.keyOf, draft: running.value ? page.draftKey() : '', writes: running.value && page.writes.value, thinks: running.value && page.thinks.value,
    sides: sides.value, told: (e) => page.told(e, page.newest() === key), loud, marked: holds.value ? t.value.entries.find((e) => desk.marks(e.message))?.message?.id ?? 0 : 0 }))
  const reply = computed(() => rows.value.reply)
  const fold = (/** @type {{ readonly value: Row }} */ r) => h('button.workline.l-fold', { type: 'button', 'aria-expanded': () => String(open.value), onclick: () => desk.keep(() => { flip.value = !open.peek() }) }, icon('right'), h('span', () => r.value.text))
  return h('section.tn', { tabindex: -1, onpointerenter: () => { near.value = true }, 'data-row': '', data: { key }, hidden: () => !rows.value.asked.length && !reply.value.length && !running.value, 'aria-label': () => (t.value.asked ? `You: ${(t.value.asked.shown || t.value.asked.text).slice(0, 120)}` : 'Before the first message'), class: { bare: () => !rows.value.asked.some((r) => r.kind === 'asked'), at: () => page.current.value === key, running: () => running.value } },
    choose(() => page.brief.value && !running.value && !!t.value.asked, (brief) => (brief ? inShort() : whole())))

  /** The turn on two lines: the question with what it took, and how the answer begins. */
  function inShort() {
    const asked = () => t.value.asked, answer = () => (t.value.answer >= 0 ? t.value.entries[t.value.answer].message?.text ?? '' : '')
    return h('button.turn', { type: 'button', 'aria-expanded': 'false', onclick: () => page.goTo(key) }, icon('right'), h('span.q.clip', () => { const m = asked(); return m ? wordsOf(m).split('\n')[0] : '' }),
      h('time', () => [when_(asked()?.time), t.value.ended ? t.value.ended.summary : counted(t.value)].filter(Boolean).join(' · ')), h('span.a.clip', () => onOneLine(answer()).slice(0, 240)))
  }
  function whole() {
    return [each(() => rows.value.asked, (r) => r.key, (r) => rowView(desk, r)),
      when(() => reply.value.length > 0 || running.value, () => h('div.reply', h('i.cut', { class: { work: () => running.value, still: () => !running.value } }), h('div',
        each(reply, (r) => r.key, (r) => (r.peek().kind === 'fold' ? fold(r) : rowView(desk, r))),
        when(() => running.value, () => liveLine(page, t))))),
      when(() => !running.value && !!t.value.asked, () => h('div.deeds', when(() => near.value || page.current.value === key, () => page.bar(() => t.value)), h('span.grow'), h('span.l-sum', () => (t.value.steps ? '' : t.value.ended ? t.value.ended.summary : counted(t.value)))))]
  }
}
/** @type {any} */
const NONE = Object.freeze([])

/** What goes on right now, at the end of a reply that runs. @param {Page} page @param {{ readonly value: Turn }} t */
function liveLine({ desk, waits }, t) {
  const { now } = desk.chat
  const mixture = () => {
    const m = now.mixture.value
    if (!m) return null
    const line = m.kind === 'acting' ? `${m.label} answers with the advice of ${plural(m.count, 'model')}` : m.kind === 'asking' ? `asks ${plural(m.count, 'model')} for advice` : `${m.done} of ${m.count} advised`
    return h('div.mixing', h('p', st('run', `${m.preset || 'Mixture'}: ${line}`)), m.kind === 'reference' && m.text ? h('p.words-of', { class: m.failed ? 'bad' : '' }, h('b', m.label), ' ', m.text.replace(/\s+/g, ' ').slice(0, 280)) : null)
  }
  const left = computed(() => { const all = now.todos.value?.todos ?? []; return all.some((x) => x.status === 'in_progress' || x.status === 'pending') ? all : null })
  return [mixture,
    when(() => !!left.value, () => h('div.l-doing', h('header', h('b', 'To do'), h('span', () => doneOf(left.value ?? []))), () => taskTree(left.value ?? []))),
    h('p.going-on', st(() => (waits() ? 'need' : 'run'), () => (waits() ? 'Waits for you' : now.activity.value || 'Working')), h('span', elapsed(() => t.value.asked?.time)), () => { const n = now.state.value?.replyOutput ?? 0; return n ? h('span', `${short(n)} tokens written`) : null })]
}
