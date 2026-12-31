// One change to many cards. Each card takes it on its own, and what one refused is said for that card, which stays chosen.

import { h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, partly, failed, tell } from '../link/link.js'
import { area, form, input, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { flag, modelFields, numberOf, objectOf } from './parts.js'

/** @typedef {import('../gen/plugins_kanban.js').Row} Row */
/** @typedef {import('../core/signal.js').Signal<Set<string>>} Picked */

/** What became of each card. @param {import('../gen/plugins_kanban.js').BulkResponse} a @param {Row[]} rows @param {Picked} picked */
function each(a, rows, picked) {
  const bad = a.results.filter((r) => !r.ok)
  picked.value = new Set(bad.map((r) => r.id))
  const detail = bad.map((r) => `${rows.find((t) => t.id === r.id)?.title ?? r.id}: ${r.error}`)
  return !bad.length ? did(a.message) : bad.length === a.results.length ? failed(a.message, { detail }) : partly(a.message, { detail })
}

/** @param {import('./moves.js').Desk} talk @param {Picked} picked */
export const archiveAll = (talk, picked) => act('Archive the cards', (/** @type {Row[]} */ rows) => KanbanService.Bulk({ board: talk.board(), ids: rows.map((t) => t.id), archive: true }), (a, rows) => { talk.touch(); return each(a, rows, picked) }, {
  confirm: (rows) => ({ title: `Archive ${rows.length} ${rows.length === 1 ? 'card' : 'cards'}?`, text: `${rows.some((t) => t.live) ? 'The workers on them are stopped. ' : ''}They leave the board, and each can be reopened from the archive.`, yes: 'Archive', danger: true }),
})

/** @param {import('./desk.js').BoardDesk} desk @param {import('./moves.js').Desk} talk @param {Row[]} rows @param {Picked} picked */
export function bulkDialog(desk, talk, rows, picked) {
  const KEEP = '=', NOBODY = 'none'
  const status = signal(KEEP), who = signal(KEEP), rank = signal(''), summary = signal(''), result = signal(''), data = signal('')
  const remodel = signal(false), provider = signal(''), model = signal(''), effort = signal(''), reclaim = signal(false)
  const ends = () => status.value === 'done' || status.value === 'review'
  const save = act('Change the cards', () => KanbanService.Bulk({
    board: talk.board(), ids: rows.map((t) => t.id), ...(status.peek() !== KEEP ? { status: status.peek() } : {}), ...(who.peek() !== KEEP ? { assignee: who.peek(), reclaim: reclaim.peek() } : {}), ...(rank.peek().trim() ? { priority: numberOf(rank.peek()) ?? 0 } : {}),
    ...(remodel.peek() ? { model: model.peek(), provider: provider.peek(), effort: effort.peek() } : {}),
    ...(untrack(ends) && summary.peek().trim() ? { summary: summary.peek() } : {}), ...(status.peek() === 'done' && result.peek().trim() ? { result: result.peek() } : {}), ...(status.peek() === 'done' && data.peek().trim() ? { metadata: data.peek() } : {}),
  }), (a) => { talk.touch(); return each(a, rows, picked) })
  const ready = () => (status.value !== KEEP || who.value !== KEEP || !!rank.value.trim() || remodel.value) && !(rank.value.trim() && numberOf(rank.value) === null) && !(data.value.trim() && !objectOf(data.value)) && !(remodel.value && provider.value && !model.value)
  // A column can be reached when some move of the board leads there. The server says for each card whether it can.
  const reached = () => (desk.tasks.value?.columns ?? []).filter((c) => rows.some((t) => t.moves.some((m) => m.to === c.key)))
  dialog(`Change ${rows.length} ${rows.length === 1 ? 'card' : 'cards'}`, (close) => h('div.confirm', h('details', h('summary', 'Which cards'), h('ul.names', rows.map((t) => h('li', t.title)))), form({ action: save, submit: 'Change them', cancel: close, ready, run: async () => {
    const o = await save.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said, detail: o.detail })
  } },
  select({ label: 'Move to', value: status, focus: true, options: () => [{ value: KEEP, title: 'Leave each where it is' }, ...reached().map((c) => ({ value: c.key, title: c.label }))] }),
  when(ends, () => area({ label: 'Summary', value: summary, rows: 2 })), when(() => status.value === 'done', () => [area({ label: 'Result', value: result, rows: 2 }), h('details', h('summary', 'Data for other programs'), area({ label: 'JSON object', value: data, rows: 2, error: () => (data.value.trim() && !objectOf(data.value) ? 'Write a JSON object, such as {"tests": 12}.' : '') }))]),
  select({ label: 'Assignee', value: who, options: () => [{ value: KEEP, title: 'Leave it as it is' }, { value: NOBODY, title: 'Nobody' }, ...talk.assignees().map((a) => ({ value: a, title: a }))] }),
  when(() => who.value !== KEEP && rows.some((t) => t.live), () => flag('Stop the workers on them first', 'A card with a worker keeps its assignee otherwise.', reclaim)),
  input({ label: 'Priority', value: rank, inputmode: 'numeric', placeholder: 'Leave it as it is', error: () => (rank.value.trim() && numberOf(rank.value) === null ? 'Write a whole number.' : '') }),
  flag('Change the model', 'For the next attempt at each of them.', remodel), when(() => remodel.value, () => modelFields({ provider, model, effort })))))
}
