// How the board plans by itself: who splits rough cards, who takes the ones without an assignee, and what starts next. A swarm is a plan of its
// own: several cards at once, a verifier behind them and one that puts the results together.

import { each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, failed, load, note as noted, partly, tell } from '../link/link.js'
import { area, choices, field, form, input, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { button, iconButton, kv, label, outcome, show } from '../ui/parts.js'
import { PLACES, placeOf } from './card.js'
import { folder, numberOf, switchLine } from './parts.js'

/** @typedef {import('./moves.js').Desk} Desk */

/** @param {Desk} talk */
export function planning(talk) {
  const plan = load(() => KanbanService.Orchestration({}), { name: 'How the board plans' })
  const start = load(() => KanbanService.InitBoard({ board: talk.board() }), { name: 'Who can take cards' })
  const save = act('Change how the board plans', (/** @type {Record<string, any>} */ to) => KanbanService.Orchestration(to), () => { plan.reload(); start.reload(); talk.touch(); return did() })
  const limit = signal('')
  const dispatch = act('Start ready cards', (/** @type {boolean} */ dryRun) => KanbanService.Dispatch({ board: talk.board(), dryRun, max: numberOf(limit.peek()) ?? 0 }), (a) => {
    if (!a.dryRun) talk.touch()
    const detail = [...a.started.map((s) => `${a.dryRun ? 'Would start' : 'Started'} ${s.task} with ${s.assignee}`), ...a.capped.map((c) => `${c.task} waits: ${c.assignee} runs ${c.running} already`), ...a.guarded.map((g) => `${g.task} is held back: ${g.reason.replace(/_/g, ' ')}`), ...a.unassigned.map((t) => `${t} has no assignee`), ...a.nonspawnable.map((t) => `The assignee of ${t} cannot run workers`), a.pressure ? `Memory is short: ${a.pressure}` : '', a.stuck]
    return (a.stuck || a.unassigned.length || a.nonspawnable.length ? partly : a.started.length ? did : noted)(a.message, { detail })
  })
  const names = () => start.value?.profiles ?? []
  const choose = (/** @type {string} */ title, /** @type {string} */ help, /** @type {() => string} */ value, /** @type {string} */ none, /** @type {(v: string) => void} */ run, focus = false) => field({ label: title, help, class: 'narrow' }, (tied) => choices({ tied, focus, value: { get value() { return value() }, set value(v) { run(v) } }, options: () => [{ value: '', title: none }, ...[...new Set([...names(), ...(value() ? [value()] : [])])].map((n) => ({ value: n, title: n }))] }))
  return h('div.scroll.pad', h('div.stack', show(plan, (now) => [
    choose('Cards without an assignee go to', 'The fallback profile. Without one they wait in Ready.', () => now().defaultAssignee, 'Nobody: they wait', (v) => { save.run({ defaultAssignee: v }) }, true),
    choose('Rough cards are split by', 'The planner profile.', () => now().planner, `The profile in use: ${now().resolvedPlanner}`, (v) => { save.run({ planner: v }) }),
    h('div.switches', switchLine({ title: 'Split rough cards by itself', about: 'The helper model turns a card in Triage into cards with assignees.', on: () => now().autoDecompose, run: (on) => { save.run({ autoDecompose: on }) }, disabled: () => save.pending.value }),
      switchLine({ title: 'Start the parts at once', about: 'The cards it makes go on to Ready by themselves.', on: () => now().autoPromote, run: (on) => { save.run({ autoPromote: on }) }, disabled: () => save.pending.value })), outcome(save),
  ], { what: 'How the board plans' }),
  label('What starts next'), show(start, (now) => kv(() => [['Starts cards by itself', now().dispatching ? `Yes, it looks every ${now().interval}` : 'No'], ['Profiles that can take cards', now().profiles.join(', ')], ['Why cards would wait', now().waits.join(' ')]]), { what: 'Who can take cards' }),
  h('div.row.bottom', h('div.narrow', input({ label: 'At most this many', value: limit, inputmode: 'numeric', placeholder: 'What the settings allow' })), button({ title: 'See what would start', run: () => { dispatch.run(true) } }, { action: dispatch }), button({ title: 'Start them now', run: () => { dispatch.run(false) } }, { action: dispatch })), outcome(dispatch)))
}

/** Has the helper model go over every rough card. @param {Desk} talk */
export function planDialog(talk) {
  const tenant = signal('')
  const sum = (/** @type {import('../gen/plugins_kanban.js').PlanResponse} */ a) => {
    talk.touch()
    const bad = a.outcomes.filter((o) => !o.ok), detail = [...bad.map((o) => `${o.task}: ${o.reason}`), ...a.parked.map((t) => `${t} was left alone: its workspace is on another computer`)]
    return !a.outcomes.length ? noted(a.message, { detail }) : bad.length === a.outcomes.length ? failed(a.message, { detail }) : (bad.length ? partly : did)(a.message, { detail })
  }
  const request = () => ({ board: talk.board(), all: true, tenant: tenant.peek().trim() })
  const specify = act('Write up the cards', () => KanbanService.Specify(request()), sum), split = act('Split the cards', () => KanbanService.Decompose(request()), sum)
  dialog(`Plan the cards in ${talk.label('triage')}`, () => h('div.confirm', h('p.prose', 'The helper model goes over every card there. It can write each one up, or split it into cards for several profiles.'),
    input({ label: 'Only those of the tenant', value: tenant, placeholder: 'Every card' }),
    h('div.row.acts', button({ title: 'Write them up', run: () => { specify.run() } }, { kind: 'go', action: specify }), button({ title: 'Split them', run: () => { split.run() } }, { action: split })), outcome(specify), outcome(split)))
}

/** @param {Desk} talk @param {(id: string) => void} open */
export function swarmDialog(talk, open) {
  let last = 0
  const blank = () => ({ id: ++last, profile: signal(untrack(talk.assignees)[0] ?? ''), title: signal(''), body: signal('') })
  const workers = signal([blank(), blank()])
  const goal = signal(''), title = signal(''), verifier = signal(untrack(talk.assignees)[0] ?? ''), synthesizer = signal(untrack(talk.assignees)[0] ?? ''), rank = signal('0'), place = signal(''), path = signal(''), branch = signal('')
  const who = () => talk.assignees().map((a) => ({ value: a, title: a }))
  let root = ''
  const make = act('Start the swarm', () => KanbanService.Swarm({
    board: talk.board(), goal: goal.peek().trim(), title: title.peek().trim(), verifier: verifier.peek(), synthesizer: synthesizer.peek(), priority: numberOf(rank.peek()) ?? 0, workspace: placeOf(place.peek(), path.peek()), branch: place.peek() === 'worktree' ? branch.peek().trim() : '',
    workers: workers.peek().filter((w) => w.title.peek().trim()).map((w) => ({ profile: w.profile.peek(), title: w.title.peek().trim(), body: w.body.peek() })),
  }), (a) => { root = a.root; talk.touch(); return did(a.message) })
  dialog('New swarm', (close) => h('div.confirm', h('p.help', 'Its workers start at once, side by side. The verifier checks what they did, and the last card puts it together.'), form({ action: make, submit: 'Start it', cancel: close, ready: () => !!goal.value.trim() && workers.value.some((w) => !!w.title.value.trim()) && numberOf(rank.value) !== null, run: async () => {
    const o = await make.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said })
    if (root) open(root)
  } },
  area({ label: 'What it should achieve', value: goal, rows: 2, focus: true }),
  h('div.f', h('div.flabel', 'Workers'), h('div.swarmers', each(workers, (w) => w.id, (w) => { const { id, profile, title: name, body } = w.peek(); return h('div.swarmer', select({ label: 'Profile', value: profile, options: who }), input({ label: 'What it does', value: name }), input({ label: 'Details', value: body, placeholder: 'Optional' }), iconButton('close', 'Leave this worker out', () => workers.update((all) => all.filter((x) => x.id !== id)))) })),
    button({ title: 'Another worker', run: () => workers.update((all) => [...all, blank()]) }, { small: true, kind: 'ghost' })),
  h('div.trio', select({ label: 'Verifier', value: verifier, options: who }), select({ label: 'Puts it together', value: synthesizer, options: who }), input({ label: 'Priority', value: rank, inputmode: 'numeric' })),
  h('details', h('summary', 'More choices'), h('div.form.inner', input({ label: 'Title of the first card', value: title, placeholder: 'Taken from what it should achieve' }), select({ label: 'Workspace of every card', value: place, options: () => [{ value: '', title: 'What suits the project' }, ...PLACES] }),
    when(() => place.value !== '' && place.value !== 'scratch', () => folder({ label: 'Folder', value: path })), when(() => place.value === 'worktree', () => input({ label: 'Branch', value: branch })))))))
}
