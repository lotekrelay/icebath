// One card beside the board: what it waits for, everything about it, and what happened to it so far. A question of its worker is answered right
// here.

import { each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { draft } from '../core/store.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, failed, load, note as noted } from '../link/link.js'
import { openLine } from '../shell/nav.js'
import { special } from '../shell/registry.js'
import { saveFile } from '../ui/download.js'
import { area, choices, errorOf, file, form, input, select, tabs } from '../ui/fields.js'
import { ago, bytes, moment, short, span } from '../ui/format.js'
import { dialog, menu } from '../ui/overlay.js'
import { markdown } from '../ui/markdown.js'
import { button, code, empty, iconButton, inline, kv, label, note, outcome, show, st } from '../ui/parts.js'
import { wordsOf } from './desk.js'
import { assigning, people, removing, take } from './moves.js'
import { conversation, enterSends, folder, holder, lineButton, linesOf, modelFields, numberOf, objectOf, priority, talkLink } from './parts.js'

/** @typedef {import('../gen/plugins_kanban.js').TaskResponse} TaskResponse */
/** @typedef {import('../gen/plugins_kanban.js').Row} Row */
/** @typedef {import('../gen/plugins_kanban.js').Run} Run */
/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {{ id: string, desk: import('./desk.js').BoardDesk, talk: import('./moves.js').Desk, visit: import('../shell/registry.js').Visit, open: (id: string) => void }} Of */
/** @typedef {Of & { now: () => TaskResponse, again: () => void }} Within */

/** How a card stands, as a mark and a word. @param {Row} t @param {string} name @param {string} [claim] Who holds it by hand. @returns {[import('../ui/parts.js').Mark, string]} */
export function standing(t, name, claim) {
  switch (t.status) {
    case 'blocked': return t.blockKind === 'needs_input' ? ['need', `${name}, needs you`] : ['warn', name]
    case 'running': return t.live ? ['run', name] : claim ? ['on', `${name}, held by ${holder(claim)}`] : ['warn', `${name}, without a worker`]
    case 'done': return ['done', name]
    case 'archived': return ['off', name]
  }
  return ['', name]
}

/** @param {Of} of */
export function cardPanel(of) {
  const { id, desk, visit } = of
  const one = load(() => { desk.turn.value; return desk.slug.value ? KanbanService.Task({ board: desk.slug.value, id }) : null }, { name: 'The card' })
  const again = () => { one.reload(); desk.touch() }
  const close = () => { visit.item.value = ''; queueMicrotask(() => /** @type {HTMLElement | null} */ (document.querySelector('.page:not([hidden]) .board [data-row][tabindex="0"]'))?.focus()) }
  const session = () => desk.worker(id)?.run?.session || one.value?.runs.findLast((r) => r.session)?.session || ''
  return h('aside.drawer.carddrawer', { 'aria-label': 'Task' },
    h('div.ph', h('span.muted.clip', id), () => { const t = one.value?.task; return t ? st(...standing(t, desk.label(t.status), one.value?.runs.find((r) => !r.ended)?.claim)) : null }, h('span.grow'), talkLink(session), iconButton('close', 'Close the card', close)),
    show(one, (now) => inside({ ...of, now, again }), { what: 'This card' }))
}

/** @param {Within} of */
function inside(of) {
  const { id, now, visit, desk } = of
  const tab = visit.param('tab')
  const task = () => /** @type {Row} */ (now().task)
  const swarm = () => !!task().role
  return h('div.cardbody', tabs({ label: 'About the card', value: tab, options: () => [
    { value: '', title: 'Card', view: () => about({ ...of }) },
    { value: 'attempts', title: 'Attempts', count: () => now().runs.length || null, view: () => attempts(of) },
    { value: 'files', title: 'Files', count: () => now().attachments.length || null, view: () => files(of) },
    { value: 'worker', title: 'Worker', view: () => worker(of) },
    { value: 'tell', title: 'Follow', view: () => following(of) },
    ...(swarm() ? [{ value: 'swarm', title: 'Swarm', view: () => blackboard(of) }] : []),
  ] }), when(() => tab.value === '' || tab.value === 'attempts', () => commenting({ id, desk, again: of.again, who: () => task().assignee })))
}

/** The line at the foot that leaves a comment. @param {{ id: string, desk: import('./desk.js').BoardDesk, again: () => void, who: () => string }} o */
function commenting({ id, desk, again, who }) {
  const text = draft(`comment ${id}`, '')
  const say = act('Leave the comment', () => KanbanService.Comment({ board: desk.slug.peek(), id, text: text.peek().trim() }), (a) => { text.value = ''; again(); return did(a.message) })
  return h('form.cardfoot', { onkeydown: enterSends, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (text.peek().trim()) say.run() } },
    h('textarea.in', { rows: 1, value: text, 'aria-label': 'A comment', placeholder: () => (who() ? `Leave a note for @${who()}` : 'Leave a note'), 'data-comment': '', oninput: (/** @type {any} */ e) => { text.value = e.target.value } }),
    button({ title: 'Add', run: () => {} }, { type: 'submit', action: say, disabled: () => !text.value.trim() }), () => (say.outcome.value?.tone === 'bad' ? outcome(say) : null))
}

/** @param {Within} of */
function about(of) {
  const { id, desk, talk, now, again, open } = of
  const task = () => /** @type {Row} */ (now().task)
  const board = () => desk.slug.peek()
  const change = act('Change the card', (/** @type {Record<string, any>} */ fields) => KanbanService.Save({ board: board(), id, ...fields }), (a) => { again(); return did(a.message) })
  const reclaim = act('Stop the worker', () => KanbanService.Reclaim({ board: board(), id }), (a) => { again(); return did(a.message) }, { confirm: () => ({ title: 'Stop its worker?', text: 'The attempt ends and the card goes back to its queue, where the next worker takes it.', yes: 'Stop the worker', danger: true }) })
  const assign = assigning({ ...talk, touch: again }, id)
  const remove = removing({ ...talk, touch: () => { desk.touch(); if (untrack(task).status !== 'archived') again() } })
  const specify = planning('Write it up', (request) => KanbanService.Specify(request)), split = planning('Split it into cards', (request) => KanbanService.Decompose(request))
  /** @param {string} name @param {(request: any) => import('../link/schema.js').Unary<any, import('../gen/plugins_kanban.js').PlanResponse>} call */
  function planning(name, call) {
    return act(name, () => call({ board: board(), id }), (a) => { again(); const bad = a.outcomes.find((o) => !o.ok); return bad ? failed(bad.reason || a.message) : did(a.message) })
  }
  const unlink = act('Remove the dependency', (/** @type {string} */ parent, /** @type {string} */ child) => KanbanService.Unlink({ board: board(), parent, child }), (a) => { again(); return did(a.message) })
  const step = (/** @type {string} */ name, /** @type {string} */ sign, /** @type {number} */ by) => h('button.btn.sm.ghost', { type: 'button', 'aria-label': name, title: name, onclick: () => { change.run({ priority: untrack(task).priority + by }) } }, sign)
  const ways = () => now().moves
  const at = (/** @type {any} */ e) => /** @type {Element} */ (e.currentTarget)
  const move = (/** @type {Element} */ from) => menu(from, () => untrack(ways).map((m) => ({ title: `${m.title}: ${desk.label(m.to)}`, danger: m.to === 'archived', run: () => { take({ ...talk, touch: again }, untrack(task), [m]) } })))
  const links = (/** @type {() => Row[]} */ rows, /** @type {(other: string) => void} */ drop) => h('div.links', each(rows, (r) => r.id, (r) => h('div.row', h('a.clip', { href: of.visit.link(r.peek().id, { board: desk.slug.value }) }, () => r.value.title), h('span.muted.stay', () => desk.label(r.value.status)), iconButton('close', `No longer depend: ${r.peek().title}`, () => drop(r.peek().id)))))
  const place = () => (task().workspaceKind === 'scratch' ? 'A folder of its own, deleted when it is done' : `${task().workspaceKind === 'worktree' ? 'A worktree' : 'The folder'}${task().workspacePath ? ` ${task().workspacePath}` : ''}`)
  const waits = () => (task().status === 'ready' && !task().live ? [...(desk.tasks.value?.waits ?? []), desk.tasks.value?.stuck ?? ''].filter(Boolean) : [])
  const answers = computed(() => task().status === 'blocked')
  return h('div.scroll.cardscroll', { 'data-focus': () => (answers.value ? null : '') },
    h('div.row.apart.cardtitle', h('h2', () => task().title), button({ title: 'Edit', run: () => editing(of) }, { small: true, kind: 'ghost' })),
    when(() => answers.value, () => question(of)),
    () => (waits().length ? note('warn', h('strong', 'Why it waits'), waits().map((w) => h('div', w))) : null),
    when(() => task().status === 'triage', () => h('div.stackish', h('p.help', 'The helper model can write it up, or split it into cards for several profiles.'), h('div.row', button({ title: 'Write it up', run: () => { specify.run() } }, { small: true, action: specify }), button({ title: 'Split it', run: () => { split.run() } }, { small: true, action: split })), outcome(specify), outcome(split))),
    each(() => now().warnings, (w) => `${w.kind} ${w.run}`, (w) => warning(w, of, { reclaim, change })),
    h('dl.kv.cardfacts',
      h('dt', 'Status'), h('dd', h('button.btn.sm', { type: 'button', 'aria-haspopup': 'menu', 'aria-label': () => `Status: ${desk.label(task().status)}. Move it`, onclick: (/** @type {any} */ e) => move(at(e)) }, () => desk.label(task().status), ' ', h('span.muted', 'Move')),
        when(() => task().status === 'running', () => button({ title: 'Stop its worker', run: () => { reclaim.run() } }, { small: true, kind: 'no', action: reclaim }))),
      h('dt', 'Assignee'), h('dd', choices({ label: 'Assignee', value: { get value() { return task().assignee }, set value(v) { if (v !== untrack(task).assignee) assign.run(v, untrack(task).live) } }, options: () => people(desk.assignees(), task().assignee) }), outcome(assign)),
      h('dt', 'Priority'), h('dd', h('div.row', step('Lower the priority', '−', -1), () => priority(task().priority), h('span.num', () => task().priority), step('Raise the priority', '+', 1))),
      h('dt', 'Model'), h('dd', h('button.link', { type: 'button', 'aria-label': 'Change the model', onclick: () => modelDialog(of) }, () => [task().model, task().effort].filter(Boolean).join(', ') || 'What its profile uses')),
      h('dt', 'Works in'), h('dd', h('button.link', { type: 'button', 'aria-label': 'Change where it works', onclick: () => placeDialog(of) }, place), () => (task().branch ? h('div.muted', task().branch) : null)),
      h('dt', 'Waits for'), h('dd', () => (now().parents.length ? null : h('span.muted', 'Nothing')), links(() => now().parents, (p) => { unlink.run(p, id) }), button({ title: 'Wait for another card', run: () => linking(of, true) }, { small: true, kind: 'ghost' })),
      h('dt', 'Holds up'), h('dd', () => (now().children.length ? null : h('span.muted', 'Nothing')), links(() => now().children, (c) => { unlink.run(id, c) }), button({ title: 'Hold up another card', run: () => linking(of, false) }, { small: true, kind: 'ghost' })), outcome(unlink)),
    outcome(change), outcome(reclaim), outcome(remove),
    label('What to do'), () => (task().body ? markdown(task().body) : h('p.help', 'Nobody wrote down more than the title.')),
    () => (task().result ? [label('Result'), markdown(task().result)] : now().latestSummary && !now().comments.some((c) => c.body.includes(now().latestSummary)) ? [label('What the last attempt said'), markdown(now().latestSummary)] : null),
    label('So far'), history(of),
    label('More about it'),
    kv(() => [['Project', task().project], ['Skills', task().skills.join(', ')], ['May also write in', task().writable.join(', ')], ['Goal loop', task().goal ? (task().goalTurns ? `At most ${task().goalTurns} turns` : 'Until the judge says it is done') : ''], ['Counts as done when', task().contract],
      ['An attempt may take', task().maxRuntimeSeconds ? span(task().maxRuntimeSeconds * 1000) : ''], ['Blocked after', `${now().retries} failed ${now().retries === 1 ? 'attempt' : 'attempts'} in a row`], ['Tenant', task().tenant], ['Added by', task().createdBy], ['Added', moment(task().created)], ['Started', moment(task().started)], ['Finished', moment(task().completed)], ['Wakes', moment(task().until)]]),
    h('div.row', talkLink(() => task().session, 'The conversation it came from'), h('span.grow'), button({ title: 'Archive', run: () => { remove.run(untrack(task)) } }, { small: true, kind: 'no', action: remove, label: () => (task().status === 'archived' ? 'Delete it for good' : 'Archive it') })))
}

/** Why a card is blocked, and the answer that lets it go on. @param {Within} of */
function question(of) {
  const { id, desk, now, again } = of
  const task = () => /** @type {Row} */ (now().task)
  const text = draft(`answer ${id}`, '')
  const answer = act('Answer', () => KanbanService.Move({ board: desk.slug.peek(), id, verb: 'unblock', reason: text.peek().trim() }), (a) => { text.value = ''; again(); return did(a.message) })
  const asks = () => task().blockKind === 'needs_input'
  const said = () => desk.reason(id) || now().latestSummary || task().lastError
  const at = () => desk.reasons.value?.get(id)?.at ?? null
  const way = () => now().moves.find((m) => m.verb === 'unblock')
  // An answer meant for one question never goes to another that took its place a moment ago.
  let came = Date.now()
  effect(() => { said(); came = Date.now() })
  const send = () => { if (Date.now() - came > 500 && (text.peek().trim() || (!untrack(asks) && !untrack(way)?.reasonRequired))) answer.run() }
  return h('section.ask.brackets', { role: 'group', 'aria-label': 'Why it is blocked' },
    h('header', h('i.cut'), h('h2', () => (asks() ? `${task().assignee ? `@${task().assignee}` : 'The worker'} asks` : 'Blocked')), h('span.grow'), h('span.muted', () => ago(at()))),
    h('form.question', { onkeydown: enterSends, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } },
      () => markdown(said() || 'It did not say why.'),
      when(() => !!way(), () => [h('textarea.in', { rows: 2, value: text, 'data-focus': '', 'aria-label': 'Your answer', placeholder: () => (asks() ? 'Write an answer' : 'What has changed, for the next worker'), oninput: (/** @type {any} */ e) => { text.value = e.target.value } }),
        h('div.row', button({ title: 'Answer', run: () => {} }, { type: 'submit', kind: 'go', action: answer, label: () => (asks() ? 'Answer and unblock' : 'Unblock'), disabled: () => asks() && !text.value.trim() }), h('span.help', () => `It goes ${way()?.about ?? 'back to work'}.`))]),
      outcome(answer)))
}

/** @param {{ readonly value: import('../gen/plugins_kanban.js').Warning, peek(): import('../gen/plugins_kanban.js').Warning }} w @param {Within} of @param {{ reclaim: import('../link/act.js').Action<any, any>, change: import('../link/act.js').Action<any, any> }} acts */
function warning(w, of, { reclaim }) {
  const run = (/** @type {import('../gen/plugins_kanban.js').Action} */ a) => {
    switch (a.kind) {
      case 'reclaim': return void reclaim.run()
      case 'reassign': return void /** @type {HTMLElement | null} */ (document.querySelector('.carddrawer select[aria-label="Assignee"]'))?.focus()
      case 'comment': return void /** @type {HTMLElement | null} */ (document.querySelector('.carddrawer [data-comment]'))?.focus()
      case 'workspace': return placeDialog(of, a.workspace)
    }
    if (a.slash && openLine(a.slash)) return
    if (/^log\b/.test(a.command)) { of.visit.param('tab').value = 'worker'; return }
    dialog(a.label, () => h('div.confirm', h('p.help', special.console ? 'It opens in a new conversation, where Enter runs it.' : 'Run it in a conversation.'), lineButton(a.slash || `/kanban ${a.command}`)))
  }
  return note(w.peek().severity === 'warning' ? 'warn' : 'need', h('strong', () => w.value.title), h('p', () => inline(w.value.detail)), h('div.row.wrap', () => w.value.actions.map((a) => button({ title: a.label, run: () => run(a) }, { small: true, kind: a.suggested ? '' : 'ghost' }))))
}

/** Comments, attempts and events of a card, the newest first. @param {Within} of */
function history({ id, desk, now }) {
  const events = load(() => { desk.turn.value; return KanbanService.Events({ board: desk.slug.value, task: id, limit: 200 }) }, { name: 'What happened to the card' })
  /** @typedef {{ k: string, at: Date | null, who: string, what: string, said: string, times: number }} Line */
  const lines = computed(() => {
    /** @type {Line[]} */
    const all = []
    const told = new Set((events.value?.events ?? []).map(wordsOf).filter(Boolean))
    // The board keeps the reason of a move as a comment too, such as "BLOCKED: why". The event says it already.
    for (const c of now().comments) if (!told.has(c.body.replace(/^[A-Z][A-Z _-]+: /, ''))) all.push({ k: `c${c.id}`, at: c.at, who: c.author, what: '', said: c.body, times: 1 })
    /** @type {Line | null} */
    let last = null
    for (const e of events.value?.events ?? []) {
      if (e.kind === 'commented') continue
      const what = desk.titleOf(e.kind), said = wordsOf(e)
      // A worker that reports every minute is one line.
      if (last && last.what === what && last.said === said) { last.times++; last.at = e.at; continue }
      last = { k: `e${e.id}`, at: e.at, who: '', what, said, times: 1 }
      all.push(last)
    }
    return all.sort((a, b) => (b.at?.getTime() ?? 0) - (a.at?.getTime() ?? 0))
  })
  const most = signal(20)
  const nowish = clock(30_000)
  return [show(events, () => h('div.log', each(() => lines.value.slice(0, most.value), (l) => l.k, (l) => h('div', { class: { comment: () => !!l.value.who } }, h('time', { title: () => moment(l.value.at) }, () => ago(l.value.at, nowish.value)),
    () => (l.value.who ? h('div', h('b', l.value.who), markdown(l.value.said)) : h('p.pre', h('b', `${l.value.what}${l.value.times > 1 ? `, ${l.value.times} times` : ''} `), inline(l.value.said)))), () => h('p.help', 'Nothing happened yet.'))), { what: 'What happened to the card' }),
  () => (lines.value.length > most.value ? h('button.btn.sm.ghost', { type: 'button', onclick: () => { most.update((n) => n + 100) } }, `${lines.value.length - most.value} earlier`) : null)]
}

/** @param {Within} of */
function editing({ id, desk, now, again }) {
  const t = /** @type {Row} */ (untrack(now).task), ran = untrack(now).runs.findLast((r) => r.outcome === 'completed')
  const name = signal(t.title), body = signal(t.body), rank = signal(String(t.priority)), folders = signal(t.writable.join('\n')), result = signal(t.result), summary = signal(ran?.summary ?? ''), data = signal(ran?.metadata ?? '')
  const isDone = t.status === 'done'
  const save = act('Save the card', () => KanbanService.Save({
    board: desk.slug.peek(), id, ...(name.peek() !== t.title ? { title: name.peek().trim() } : {}), ...(body.peek() !== t.body ? { body: body.peek() } : {}), ...(rank.peek() !== String(t.priority) ? { priority: numberOf(rank.peek()) ?? 0 } : {}),
    ...(folders.peek() !== t.writable.join('\n') ? { writable: { folders: linesOf(folders.peek()) } } : {}),
    ...(isDone && (result.peek() !== t.result || summary.peek() !== (ran?.summary ?? '') || data.peek() !== (ran?.metadata ?? '')) ? { result: result.peek(), summary: summary.peek(), ...(data.peek().trim() ? { metadata: data.peek() } : {}) } : {}),
  }), (a) => { again(); return did(a.message) })
  dialog('Edit the card', (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => !!name.value.trim() && numberOf(rank.value) !== null && (!data.value.trim() || !!objectOf(data.value)), run: async () => { const o = await save.run(); if (o.tone !== 'bad') close() } },
    input({ label: 'Title', value: name, focus: true, error: errorOf(save, 'title') }), area({ label: 'What to do', value: body, rows: 8 }),
    input({ label: 'Priority', value: rank, inputmode: 'numeric', class: 'narrow', help: 'A whole number. Higher goes first.', error: () => (numberOf(rank.value) === null ? 'Write a whole number.' : '') }),
    area({ label: 'Folders it may also write in', value: folders, rows: 2, help: 'One full path on each line, on the server\'s computer. Empty uses those of the board.' }),
    isDone ? [area({ label: 'Result', value: result, rows: 3 }), area({ label: 'Summary', value: summary, rows: 2 }), area({ label: 'Data for other programs', value: data, rows: 2, error: () => (data.value.trim() && !objectOf(data.value) ? 'Write a JSON object, such as {"tests": 12}.' : '') })] : null)))
}

/** @param {Within} of */
function modelDialog({ id, desk, now, again }) {
  const t = /** @type {Row} */ (untrack(now).task)
  const provider = signal(t.provider), model = signal(t.model), effort = signal(t.effort)
  const save = act('Change the model', () => KanbanService.SetModel({ board: desk.slug.peek(), id, model: model.peek(), provider: provider.peek(), effort: effort.peek() }), (a) => { again(); return did(a.message) })
  dialog('The model for its next attempt', (close) => h('div.confirm', form({ action: save, submit: 'Use it', cancel: close, ready: () => !provider.value || !!model.value, run: async () => { const o = await save.run(); if (o.tone !== 'bad') close() } }, modelFields({ provider, model, effort }))))
}

/** The kinds of workspace a card can have. */
export const PLACES = [{ value: 'scratch', title: 'A folder of its own, deleted when it is done' }, { value: 'worktree', title: 'A git worktree' }, { value: 'dir', title: 'A folder that stays' }]

/** Which workspace a card gets, as the server writes it. @param {string} kind @param {string} path */
export const placeOf = (kind, path) => (kind && path.trim() && kind !== 'scratch' ? `${kind}:${path.trim()}` : kind)

/** @param {Within} of @param {string} [first] */
function placeDialog({ id, desk, now, again }, first) {
  const t = /** @type {Row} */ (untrack(now).task)
  const kind = signal(first || t.workspaceKind || 'scratch'), path = signal(t.workspacePath), branch = signal(t.branch)
  const save = act('Change where it works', () => KanbanService.SetWorkspace({ board: desk.slug.peek(), id, workspace: placeOf(kind.peek(), path.peek()), branch: kind.peek() === 'worktree' ? branch.peek().trim() : '' }), (a) => { again(); return did(a.message) })
  dialog('Where its next attempt works', (close) => h('div.confirm', form({ action: save, submit: 'Use it', cancel: close, run: async () => { const o = await save.run(); if (o.tone !== 'bad') close() } },
    select({ label: 'Workspace', value: kind, focus: true, options: () => PLACES }),
    when(() => kind.value !== 'scratch', () => folder({ label: 'Folder', value: path, known: () => [desk.board()?.workdir ?? ''].filter(Boolean), help: () => (kind.value === 'worktree' ? 'The repository, or empty for the one of the board.' : 'A full path on the server\'s computer.') })),
    when(() => kind.value === 'worktree', () => input({ label: 'Branch', value: branch, help: 'Empty names one after the card.' })))))
}

/** Makes a card wait for another one. @param {Within} of @param {boolean} waits Whether this card is the one that waits. */
function linking({ id, desk, now, again }, waits) {
  const other = signal('')
  const link = act('Add the dependency', () => KanbanService.Link({ board: desk.slug.peek(), parent: waits ? other.peek() : id, child: waits ? id : other.peek() }), (a) => { again(); return did(a.message) })
  const taken = new Set([id, ...untrack(now).parents.map((p) => p.id), ...untrack(now).children.map((c) => c.id)])
  dialog(waits ? 'Wait for another card' : 'Hold up another card', (close) => h('div.confirm', form({ action: link, submit: 'Add it', cancel: close, ready: () => !!other.value, run: async () => { const o = await link.run(); if (o.tone !== 'bad') close() } },
    select({ label: waits ? 'It starts once this one is done' : 'This one starts once it is done', value: other, focus: true, options: () => cardsToPick(desk, (t) => !taken.has(t.id)) }))))
}

/** The cards of the board as choices. @param {import('./desk.js').BoardDesk} desk @param {(t: Row) => boolean} fits */
export const cardsToPick = (desk, fits) => [{ value: '', title: 'Choose a card', group: '' }, ...(desk.tasks.value?.tasks ?? []).filter(fits).map((t) => ({ value: t.id, title: t.title, group: desk.label(t.status) }))]

/** The attempts at a card. @param {Within} of */
function attempts(of) {
  const { id, desk, now, again } = of
  const task = () => /** @type {Row} */ (now().task)
  const only = signal('')
  const runs = load(() => { desk.turn.value; return KanbanService.Runs({ board: desk.slug.value, id, outcome: only.value }) }, { name: 'The attempts' })
  const outcomes = () => [...new Set(now().runs.map((r) => r.outcome || 'running'))]
  const beat = signal(''), hours = signal('')
  const claim = act('Take the card yourself', () => KanbanService.Claim({ board: desk.slug.peek(), id, ttlSeconds: Math.round(Number(hours.peek() || 0) * 3600) }), (a) => { again(); return did(a.message, { detail: a.workspace }) })
  const alive = act('Say you are still on it', () => KanbanService.Heartbeat({ board: desk.slug.peek(), id, note: beat.peek().trim() }), (a) => { beat.value = ''; again(); return did(a.message) })
  const mine = () => now().runs.find((r) => !r.ended && r.leaseSeconds > 0)
  return h('div.scroll.cardscroll',
    when(() => (task().status === 'ready' || task().status === 'review') && !task().live, () => h('div.stackish', h('p.help', 'Take it yourself when the work happens outside icebath. No worker starts on it while you hold it.'), h('div.row.bottom', input({ label: 'Hold it for, in hours', value: hours, inputmode: 'decimal', placeholder: 'Usual time' }), button({ title: 'Take it yourself', run: () => { claim.run() } }, { action: claim, disabled: () => !!hours.value.trim() && !(Number(hours.value) > 0) })), outcome(claim))),
    when(() => !!mine(), () => h('div.stackish', h('p', () => `${holder(mine()?.claim)} holds it until ${moment(mine()?.expires)}.`), h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); alive.run() } }, input({ label: 'How it goes', value: beat, placeholder: 'Optional' }), button({ title: 'Still on it', run: () => {} }, { type: 'submit', action: alive })), outcome(alive))),
    when(() => outcomes().length > 1, () => h('div.f.narrow', h('div.flabel', 'Which attempts'), choices({ label: 'Which attempts', value: only, options: () => [{ value: '', title: 'Every attempt' }, ...outcomes().map((o) => ({ value: o, title: o.replace(/_/g, ' ') }))] }))),
    show(runs, (got) => each(() => [...got().runs].reverse(), (r) => r.id, (r) => attempt(r, of), () => h('p.help', 'No worker took it yet.')), { what: 'The attempts' }))
}

/** @param {{ readonly value: Run, peek(): Run }} r @param {Within} of */
function attempt(r, { desk, again }) {
  const run = r.peek().id
  const looking = signal(false)
  const seen = load(() => (looking.value ? KanbanService.Inspect({ board: desk.slug.value, run }) : null), { name: 'The worker', every: 5000 })
  const whole = load(() => (looking.value ? KanbanService.Run({ board: desk.slug.value, run }) : null), { name: 'The attempt' })
  const stop = stopping(desk, again)
  const now = clock()
  return h('section.attempt', h('header.row', h('b', `Attempt ${run}`), st(() => (r.value.ended ? (r.value.outcome === 'completed' || r.value.outcome === 'review' ? 'done' : r.value.error ? 'fail' : 'off') : 'run'), () => (r.value.outcome || 'running').replace(/_/g, ' ')), h('span.muted', () => (r.value.profile ? `@${r.value.profile}` : '')), h('span.grow'), h('span.muted.num', { title: () => moment(r.value.started) }, () => span((r.value.ended?.getTime() ?? now.value) - (r.value.started?.getTime() ?? now.value)))),
    () => (r.value.summary ? markdown(r.value.summary) : null), () => (r.value.error ? h('p.e', r.value.error) : null),
    h('div.row', button({ title: 'More', run: () => { looking.value = !looking.value } }, { small: true, kind: 'ghost', label: () => (looking.value ? 'Less' : 'More') }), talkLink(() => r.value.session, 'Its conversation'), when(() => !r.value.ended, () => button({ title: 'Stop it', run: () => { stop.run(run) } }, { small: true, kind: 'no', action: stop }))), outcome(stop),
    when(() => looking.value, () => [show(whole, (w) => kv(() => { const a = w().run; return a ? [['Started', moment(a.started)], ['Ended', moment(a.ended)], ['Lane', a.lane], ['Turns', String(a.turns || '')], ['Resumed', a.resumes ? `${a.resumes} times` : ''], ['May take', a.maxRuntimeSeconds ? span(a.maxRuntimeSeconds * 1000) : ''], ['Held by', holder(a.claim)]] : [] }), { what: 'The attempt' }),
      () => (whole.value?.run?.metadata ? code(whole.value.run.metadata, { label: 'What it handed over' }) : null),
      () => (r.value.ended ? null : show(seen, (i) => h('p.help', () => (i().alive ? `Its worker is alive${i().heartbeat ? ` and was heard ${span(i().heartbeatAgeSeconds * 1000)} ago` : ''}.` : i().reason)), { what: 'The worker' }))]))
}

/** Stops one attempt. @param {import('./desk.js').BoardDesk} desk @param {() => void} again */
export const stopping = (desk, again) => act('Stop the attempt', (/** @type {number} */ run) => KanbanService.Terminate({ board: desk.slug.peek(), run }), (a) => { again(); return did(a.message) }, { confirm: () => ({ title: 'Stop this attempt?', text: 'Its worker stops and the card goes back to its queue.', yes: 'Stop it', danger: true }) })

/** @param {Within} of */
function files({ id, desk, now, again }) {
  const chosen = signal(/** @type {File | null} */ (null)), path = signal(''), content = signal(/** @type {Uint8Array | null} */ (null))
  const attach = act('Attach the file', (/** @type {Record<string, any>} */ from) => KanbanService.Attach({ board: desk.slug.peek(), id, ...from }), (a) => { again(); chosen.value = null; path.value = ''; content.value = null; return did(a.message) })
  const detach = act('Remove the file', (/** @type {number} */ attachment) => KanbanService.Detach({ board: desk.slug.peek(), attachment }), (a) => { again(); return did(a.message) }, { confirm: () => ({ title: 'Remove this file?', text: 'The copy the board keeps is deleted.', yes: 'Remove', danger: true }) })
  const fetch = act('Save the file', (/** @type {number} */ attachment) => KanbanService.Download({ board: desk.slug.peek(), attachment }), (a) => { if (!a.attachment) return failed(''); saveFile(a.attachment.name, [/** @type {any} */ (a.content)], a.attachment.contentType || undefined); return did(`${a.attachment.name} is on its way to your downloads.`) })
  const send = async () => {
    const f = chosen.peek()
    if (f) await attach.run({ name: f.name, contentType: f.type, content: new Uint8Array(await f.arrayBuffer()) })
    else if (path.peek().trim()) await attach.run({ path: path.peek().trim() })
  }
  return h('div.scroll.cardscroll', each(() => now().attachments, (a) => a.id, (a) => h('div.row.apart.line', h('div', h('b', () => a.value.name), h('div.help', () => `${bytes(a.value.size)}, from ${a.value.by}, ${ago(a.value.at)}`)), h('div.row', button({ title: 'Save', run: () => { fetch.run(a.peek().id) } }, { small: true, action: fetch }), button({ title: 'Remove', run: () => { detach.run(a.peek().id) } }, { small: true, kind: 'no', action: detach }))), () => h('p.help', 'No file yet. Its worker reads what you attach.')), outcome(fetch), outcome(detach),
    h('form.form.addfile', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } }, file({ label: 'A file from this computer', value: chosen }), folder({ label: 'Or one on the server\'s computer', value: path, placeholder: '/home/me/notes.md' }), outcome(attach), h('div.row', button({ title: 'Attach it', run: () => {} }, { type: 'submit', action: attach, disabled: () => !chosen.value && !path.value.trim() }))))
}

/** What the worker is told and what it wrote. @param {Within} of */
function worker({ id, desk }) {
  const whole = signal(false)
  // A card nobody worked has no log, which the server says as a refusal.
  const log = load((call) => {
    desk.turn.value
    return call(KanbanService.Log({ board: desk.slug.value, id, tail: whole.value ? 0 : 16_000 })).then((l) => ({ ...l, none: '' }), (e) => { if (e?.code !== 'not_found') throw e; return { text: '', size: 0, truncated: false, none: String(e.message) } })
  }, { name: 'The log of the worker', every: 5000 })
  const told = signal(false)
  const context = load(() => (told.value ? KanbanService.Context({ board: desk.slug.value, id }) : null), { name: 'What the worker is told' })
  const guess = act('Estimate the card', () => KanbanService.Estimate({ board: desk.slug.peek(), id }), said)
  return h('div.scroll.cardscroll', h('div.row.apart', h('span.help', 'A rough size, from the helper model'), button({ title: 'Estimate it', run: () => { guess.run() } }, { small: true, action: guess })), outcome(guess),
    label('Log'), show(log, (l) => [() => (l().text ? code(l().text, { label: 'The log of the worker' }) : h('p.help', l().none || 'The worker wrote nothing yet.')), () => (l().truncated ? h('div.row', h('span.help', `The end of ${bytes(l().size)}`), button({ title: 'Show all of it', run: () => { whole.value = true } }, { small: true, kind: 'ghost' })) : null)], { what: 'The log' }),
    label('What the worker is told'), when(() => told.value, () => show(context, (c) => () => code(c().text, { label: 'What the worker is told' }), { what: 'What the worker is told' }), () => button({ title: 'Show it', run: () => { told.value = true } }, { small: true })))
}

/** An estimate in words. @param {import('../gen/plugins_kanban.js').EstimateResponse} a */
export const said = (a) => (a.ok ? did(`${a.complexity ? `Size ${a.complexity}, ` : ''}about ${short(a.tokens)} tokens. ${a.rationale}`) : noted(a.reason || 'The helper model gave no estimate.'))

/** Who hears about a card. @param {Within} of */
function following({ id, desk }) {
  const board = () => desk.slug.peek()
  const list = load(() => { desk.turn.value; return KanbanService.Subscriptions({ board: desk.slug.value, id }) }, { name: 'Who follows the card' })
  const homes = load(() => KanbanService.HomeChannels({ board: desk.slug.value, id }), { name: 'The chats of the chat apps' })
  const again = () => { list.reload(); homes.reload() }
  const session = signal(''), mode = signal('notify'), app = signal(''), chat = signal(''), thread = signal('')
  const add = act('Follow the card', () => KanbanService.Subscribe({ board: board(), id, mode: mode.peek(), ...(session.peek() ? { session: session.peek() } : { app: app.peek().trim(), chat: chat.peek().trim(), thread: thread.peek().trim() }) }), (a) => { again(); session.value = ''; chat.value = ''; thread.value = ''; return did(a.message) })
  const drop = act('Stop following', (/** @type {import('../gen/plugins_kanban.js').Subscription} */ s) => KanbanService.Unsubscribe({ board: board(), id, ...(s.app === 'session' ? { session: s.chat } : { app: s.app, chat: s.chat, thread: s.thread }) }), (a) => { again(); return did(a.message) })
  const homeOn = act('Tell the chat', (/** @type {string} */ to) => KanbanService.HomeSubscribe({ board: board(), id, app: to }), (a) => { again(); return did(a.message) })
  const homeOff = act('Tell the chat no more', (/** @type {string} */ to) => KanbanService.HomeUnsubscribe({ board: board(), id, app: to }), (a) => { again(); return did(a.message) })
  const modes = [{ value: 'notify', title: 'Tell it' }, { value: 'notify+wake', title: 'Tell it, and have the agent go on' }, { value: 'wake', title: 'Only have the agent go on' }]
  return h('div.scroll.cardscroll', h('p.help', 'They hear when the card is done or blocked.'),
    show(list, (l) => each(() => l().subscriptions, (s) => `${s.app} ${s.chat} ${s.thread}`, (s) => h('div.row.apart.line', h('div', h('b', () => (s.value.app === 'session' ? 'A conversation' : s.value.app)), h('div.help', () => [s.value.chat, s.value.thread, modes.find((m) => m.value === s.value.mode)?.title].filter(Boolean).join(', ')), () => (s.value.failures ? h('p.e', `The last ${s.value.failures} messages did not get through.`) : null)), h('div.row', talkLink(() => (s.value.app === 'session' ? s.value.chat : ''), 'Open'), button({ title: 'Stop', run: () => { drop.run(s.peek()) } }, { small: true, kind: 'no', action: drop }))), () => h('p.help', 'Nobody yet.')), { what: 'Who follows the card' }), outcome(drop),
    show(homes, (got) => () => (got().channels.length ? [label('Home chats'), each(() => got().channels, (c) => c.app, (c) => flagLine(c))] : null), { what: 'The chats of the chat apps' }), outcome(homeOn), outcome(homeOff),
    label('Add one'), h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); add.run() } }, conversation({ label: 'Conversation', value: session, none: 'A chat instead' }),
      when(() => !session.value, () => h('div.trio', input({ label: 'Chat app', value: app, placeholder: 'telegram' }), input({ label: 'Chat ID', value: chat }), input({ label: 'Thread', value: thread, placeholder: 'Optional' }))),
      select({ label: 'How', value: mode, options: () => modes }), outcome(add), h('div.row', button({ title: 'Add it', run: () => {} }, { type: 'submit', action: add, disabled: () => !session.value && !(app.value.trim() && chat.value.trim()) }))))

  /** @param {{ readonly value: import('../gen/plugins_kanban.js').HomeChannel, peek(): import('../gen/plugins_kanban.js').HomeChannel }} c */
  function flagLine(c) {
    return h('div.row.apart.line', h('div', h('b', () => c.value.appTitle || c.value.app), h('div.help', () => c.value.name)), () => button({ title: c.value.subscribed ? 'Tell it no more' : 'Tell it', run: () => { (c.peek().subscribed ? homeOff : homeOn).run(c.peek().app) } }, { small: true, action: c.value.subscribed ? homeOff : homeOn }))
  }
}

/** What the cards of a swarm told each other. @param {Within} of */
function blackboard({ id, desk, now }) {
  const task = () => /** @type {Row} */ (now().task)
  // The blackboard is on the root of the swarm, which its other cards depend on, directly or through one another.
  const root = load(async (call) => {
    const board = desk.slug.value
    if (task().role === 'swarm_root') return id
    let at = [...now().parents]
    for (let i = 0; i < 4 && at.length; i++) {
      const found = at.find((p) => p.role === 'swarm_root')
      if (found) return found.id
      at = (await Promise.all(at.map((p) => call(KanbanService.Task({ board, id: p.id }))))).flatMap((t) => t.parents)
    }
    return ''
  }, { name: 'The swarm' })
  const list = load(() => { desk.turn.value; return root.value ? KanbanService.Blackboard({ board: desk.slug.value, root: root.value }) : null }, { name: 'The blackboard' })
  const key = signal(''), value = signal('')
  const post = act('Post it', () => KanbanService.Post({ board: desk.slug.peek(), root: root.peek() ?? '', key: key.peek().trim(), value: value.peek() }), (a) => { key.value = ''; value.value = ''; list.reload(); return did(a.message) })
  return h('div.scroll.cardscroll', h('p.help', 'The blackboard is what the cards of a swarm tell each other. Each key keeps the value that was posted last.'),
    show(root, () => [show(list, (l) => each(() => l().entries, (e) => e.key, (e) => h('div.line', h('div.row', h('b', () => e.value.key), h('span.grow'), h('span.muted', () => (e.value.author ? `@${e.value.author}` : ''))), h('pre.posted', () => pretty(e.value.value))), () => h('p.help', 'Nothing is posted yet.')), { what: 'The blackboard', idle: () => h('p.help', 'This card belongs to no swarm that is still on the board.') }),
      when(() => !!root.value, () => [label('Post something'), h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); post.run() } }, input({ label: 'Key', value: key }), area({ label: 'Value', value, rows: 2, help: 'JSON, or plain text.' }), outcome(post), h('div.row', button({ title: 'Post it', run: () => {} }, { type: 'submit', action: post, disabled: () => !key.value.trim() || !value.value.trim() })))])], { what: 'The swarm' }))
}

/** @param {string} json */
function pretty(json) { try { const v = JSON.parse(json); return typeof v === 'string' ? v : JSON.stringify(v, null, 2) } catch { return json } }

