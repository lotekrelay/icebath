// Moving a card. The server says which moves a card can take and what each one asks for, and this draws that: the same dialog opens after a
// drag, after the keys, and from the card itself, so all three end the same way.

import { choose, each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, failed, note as noted, partly, tell } from '../link/link.js'
import { area, errorOf, field, form, segments, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { button, inline, note, outcome } from '../ui/parts.js'
import { enterSends, objectOf, quietly, splitWarning } from './parts.js'

/** @typedef {import('../gen/plugins_kanban.js').Move} Move */
/** @typedef {import('../gen/plugins_kanban.js').Row} Row */
/** @typedef {import('../gen/plugins_kanban.js').TaskResponse} TaskResponse */
/** @typedef {{ board: () => string, label: (status: string) => string, touch: () => void, assignees: () => string[] }} Desk What a dialog about a card needs of the board. */

/** Whether a move asks for something, or stops a worker, before it happens. @param {Move} m */
const asksFirst = (m) => m.asks || m.until || m.kinds.length > 0 || m.reviewer || m.result || m.metadata || m.dryRun || m.stops

/** @param {Desk} desk @param {string} id */
const moving = (desk, id) => act('Move the card', (/** @type {Move} */ m, /** @type {Record<string, any>} */ fields) => KanbanService.Move({ board: desk.board(), id, verb: m.verb, ...fields }), (a, m, fields) => {
  if (fields.dryRun) return noted(a.message || `${m.title} would work.`)
  desk.touch()
  const { said, warning } = splitWarning(a.message)
  return warning ? partly(said, { detail: warning }) : did(said)
})

/** Takes one of several moves of a card. One that asks for nothing happens at once. @param {Desk} desk @param {Row} task @param {Move[]} moves @param {() => void} [done] */
export async function take(desk, task, moves, done = () => {}) {
  if (moves.length === 1 && !asksFirst(moves[0])) {
    const run = moving(desk, task.id), o = await quietly(run, () => run.run(moves[0], {}))
    if (o.tone !== 'bad') done()
    return
  }
  moveDialog(desk, task, moves, done)
}

/** A change the board shows by itself needs no notice. One with something else to say gets it. @param {import('../link/outcome.js').Outcome} o */
const tellMore = (o) => { if (o.tone !== 'good' || o.detail) tell({ tone: o.tone, said: o.said, detail: o.detail }) }

/** A time as the field for one writes it, in the time zone of this browser. @param {Date} at */
const local = (at) => new Date(at.getTime() - at.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)

/** @param {Desk} desk @param {Row} task @param {Move[]} moves @param {() => void} done */
function moveDialog(desk, task, moves, done) {
  const verb = signal(moves[0].verb)
  const move = () => moves.find((m) => m.verb === verb.value) ?? moves[0]
  const reason = signal(''), until = signal(''), kind = signal(''), reviewer = signal(''), result = signal(''), metadata = signal('')
  const run = moving(desk, task.id)
  const check = moving(desk, task.id)
  const fields = () => {
    const m = move()
    return {
      ...(m.asks ? { reason: reason.peek().trim() } : {}), ...(m.until && until.peek() ? { until: new Date(until.peek()) } : {}), ...(m.kinds.length && kind.peek() ? { kind: kind.peek() } : {}),
      ...(m.reviewer && reviewer.peek() ? { reviewer: reviewer.peek() } : {}), ...(m.result && result.peek().trim() ? { result: result.peek() } : {}), ...(m.metadata && metadata.peek().trim() ? { metadata: metadata.peek() } : {}),
    }
  }
  const wrongTime = () => (until.value && new Date(until.value).getTime() <= Date.now() ? 'Choose a time that has not passed yet.' : '')
  const wrongData = () => (metadata.value.trim() && !objectOf(metadata.value) ? 'Write a JSON object, such as {"tests": 12}.' : '')
  const ready = () => (!move().reasonRequired || !!reason.value.trim()) && !(move().until && wrongTime()) && !(move().metadata && wrongData())
  const soon = (/** @type {string} */ title, /** @type {() => Date} */ at) => button({ title, run: () => { until.value = local(at()) } }, { small: true })
  const tomorrow = () => { const d = new Date(); d.setDate(d.getDate() + 1); d.setHours(9, 0, 0, 0); return d }
  dialog(moves.length > 1 ? `Move to ${desk.label(moves[0].to)}` : moves[0].title, (close) => h('div.confirm', { onkeydown: enterSends },
    h('p.prose', h('strong', task.title)),
    moves.length > 1 ? segments({ label: 'How', value: verb, options: moves.map((m) => ({ value: m.verb, title: m.title })) }) : null,
    h('p.help', () => sentence(move().about)),
    when(() => move().stops, () => note('warn', h('strong', 'A worker is on this card.'), ' This move stops it.')),
    form({
      action: run, submit: 'Move it', cancel: close, danger: false, ready,
      run: async () => {
        const o = await run.run(move(), fields())
        if (o.tone === 'bad' || o.error) return
        close()
        tellMore(o)
        done()
      },
    },
    when(() => move().kinds.length > 0, () => h('div.f', h('div.flabel', 'What it waits for'), h('div.opts', { role: 'radiogroup', 'aria-label': 'What it waits for', 'data-rows': '' }, each(() => move().kinds, (k) => k.value, (k) => h('button', {
      type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(kind.value === k.value.value), onclick: () => { kind.value = kind.peek() === k.peek().value ? '' : k.peek().value },
    }, h('span', () => k.value.title), h('span.help', () => k.value.about)))))),
    when(() => move().until, () => [field({ label: 'Wakes at', error: () => wrongTime() || errorOf(run, 'until')(), help: 'In the time of this browser. Without a time it waits until somebody unblocks it.' }, (tied) => h('input.in.time', {
      ...tied, type: 'datetime-local', value: until, 'data-focus': true, min: local(new Date()), oninput: (/** @type {any} */ e) => { until.value = e.target.value },
    })), h('div.row.quick', soon('In an hour', () => new Date(Date.now() + 3_600_000)), soon('Tomorrow at 9', tomorrow), soon('In a week', () => new Date(Date.now() + 7 * 86_400_000)))]),
    choose(() => (move().asks ? move().reason || 'Why' : ''), (label) => (label ? area({ label, value: reason, rows: 2, focus: !moves[0].until, help: () => (move().reasonRequired ? 'This move needs it. It is kept as a comment on the card.' : 'It is kept as a comment on the card.') }) : null)),
    when(() => move().reviewer, () => select({ label: 'Reviewer', value: reviewer, options: () => [{ value: '', title: 'Whoever reviewed it last' }, ...desk.assignees().map((a) => ({ value: a, title: a }))] })),
    when(() => move().result, () => area({ label: 'Result', value: result, rows: 3, help: 'What came out of it. The cards that wait for this one read it.' })),
    when(() => move().metadata, () => h('details', h('summary', 'Data for other programs'), area({ label: 'JSON object', value: metadata, rows: 3, error: wrongData })))),
    when(() => move().dryRun, () => h('div.row', button({ title: 'Only check whether it can', run: () => { check.run(move(), { ...fields(), dryRun: true }) } }, { small: true, action: check }), outcome(check)))))
}

/** Words of the server as a sentence. @param {string} text */
export const sentence = (text) => (text ? inline(text[0].toUpperCase() + text.slice(1) + (/[.!?]$/.test(text) ? '' : '.')) : null)

/** Gives a card to a profile. A running worker is stopped first when the person says so. @param {Desk} desk @param {string} id */
export const assigning = (desk, id) => act('Assign the card', (/** @type {string} */ assignee, /** @type {boolean} */ reclaim) => KanbanService.Assign({ board: desk.board(), id, assignee, reclaim }), (a) => { desk.touch(); return did(a.message) }, {
  confirm: (assignee, reclaim) => (reclaim ? { title: assignee ? `Give it to ${assignee}?` : 'Take it from its worker?', text: 'A worker is on this card. It is stopped first, and the next attempt starts with the new assignee.', yes: 'Stop it and assign', danger: true } : null),
})

/** @param {Desk} desk @param {Row} task */
export function assignDialog(desk, task) {
  const who = signal(task.assignee)
  const assign = assigning(desk, task.id)
  dialog('Who works on it', (close) => h('div.confirm', h('p.prose', h('strong', task.title)), form({ action: assign, submit: 'Assign it', cancel: close, ready: () => who.value !== task.assignee, run: async () => {
    const o = await quietly(assign, () => assign.run(who.peek(), task.live))
    if (o.tone === 'bad' || o.error) return
    close()
  } }, select({ label: 'Assignee', value: who, focus: true, options: () => people(desk.assignees(), task.assignee), error: errorOf(assign, 'assignee') }))))
}

/** The assignees to choose from, with nobody first. @param {string[]} all @param {string} [now] */
export const people = (all, now = '') => [{ value: '', title: 'Nobody yet' }, ...[...new Set([...all, ...(now ? [now] : [])])].map((a) => ({ value: a, title: a }))]

/** Takes a card off the board, or deletes one that is archived already. @param {Desk} desk */
export const removing = (desk) => act('Remove the card', (/** @type {Row} */ task) => KanbanService.Remove({ board: desk.board(), id: task.id, delete: task.status === 'archived' }), (a) => { desk.touch(); return a.message ? did(a.message, { detail: a.stopped ? 'Its worker was stopped.' : '' }) : failed('') }, {
  confirm: (task) => (task.status === 'archived' ? { title: 'Delete this card for good?', text: `“${task.title}” goes with its comments, attempts and files. It cannot be brought back.`, yes: 'Delete', danger: true }
    : task.live ? { title: 'Archive this card?', text: `A worker is on “${task.title}”. It is stopped. The card can be reopened from the archive.`, yes: 'Stop it and archive', danger: true } : null),
})
