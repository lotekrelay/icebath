// A new card. A title is enough: everything else is there for who wants it, and the server says at once why a card would wait.

import { h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { draft } from '../core/store.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { SkillsService } from '../gen/plugins_skills.js'
import { act, did, load, partly, tell } from '../link/link.js'
import { area, errorOf, form, input, segments, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { button, outcome } from '../ui/parts.js'
import { PLACES, cardsToPick, placeOf, said } from './card.js'
import { people } from './moves.js'
import { conversation, flag, folder, linesOf, modelFields, numberOf, several, splitWarning } from './parts.js'

/** @param {{ desk: import('./moves.js').Desk, state: import('./desk.js').BoardDesk, open: (id: string) => void }} o */
export function creating({ desk, state, open }) {
  const title = draft('new card title', ''), body = draft('new card body', ''), who = draft('new card assignee', ''), rank = draft('new card priority', '0'), start = draft('new card start', 'ready')
  const project = signal(''), place = signal(''), path = signal(''), branch = signal(''), provider = signal(''), model = signal(''), effort = signal(''), folders = signal(''), hours = signal(''), tries = signal(''), contract = signal(''), turns = signal(''), tenant = signal(''), key = signal(''), source = signal(''), from = signal('')
  const goal = signal(false), parents = signal(/** @type {string[]} */ ([])), skills = signal(/** @type {string[]} */ ([]))
  let made = ''
  const create = act('Add the card', () => KanbanService.Save({
    board: desk.board(), title: title.peek().trim(), ...(source.peek().trim() ? { bodyPath: source.peek().trim() } : { body: body.peek() }), priority: numberOf(rank.peek()) ?? 0, assignee: who.peek(), triage: start.peek() === 'triage', blocked: start.peek() === 'blocked', parents: parents.peek(), skills: skills.peek(),
    project: project.peek(), workspace: placeOf(place.peek(), path.peek()), branch: place.peek() === 'worktree' ? branch.peek().trim() : '', provider: provider.peek(), model: model.peek(), effort: effort.peek(), maxRuntimeSeconds: Math.round(Number(hours.peek() || 0) * 3600), maxRetries: numberOf(tries.peek()) ?? 0,
    contract: contract.peek().trim(), goal: goal.peek(), goalTurns: goal.peek() ? numberOf(turns.peek()) ?? 0 : 0, tenant: tenant.peek().trim(), key: key.peek().trim(), session: from.peek(), ...(folders.peek().trim() ? { writable: { folders: linesOf(folders.peek()) } } : {}),
  }), (a) => {
    made = a.task?.id ?? ''
    desk.touch()
    const { said: words, warning } = splitWarning(a.message)
    return warning ? partly(words, { detail: warning }) : did(words)
  })
  const guess = act('Estimate the card', () => KanbanService.Estimate({ board: desk.board(), title: title.peek(), body: body.peek() }), said)
  const wrong = (/** @type {string} */ text) => (text.trim() && numberOf(text) === null ? 'Write a whole number.' : '')
  const ready = () => !!title.value.trim() && !wrong(rank.value) && !wrong(tries.value) && !wrong(turns.value) && (!hours.value.trim() || Number(hours.value) >= 0) && (!provider.value || !!model.value)
  dialog('New task', (close) => {
    const known = load(() => SkillsService.List({}), { name: 'The skills' })
    const planned = load(() => KanbanService.Orchestration({}), { name: 'Who takes unassigned cards' })
    return h('div.confirm', form({
    action: create, submit: 'Add the card', cancel: close, ready,
    run: async () => {
      const o = await create.run()
      if (o.tone === 'bad') return
      close()
      title.value = ''; body.value = ''; start.value = 'ready'; rank.value = '0'
      // The card opens, and says itself why it waits.
      if (made) open(made)
      else tell({ tone: o.tone, said: o.said, detail: o.detail })
    },
  },
  input({ label: 'What should be done?', value: title, focus: true, error: errorOf(create, 'title') }),
  area({ label: 'Details', value: body, rows: 4, help: 'What its worker has to know. It starts with nothing else.' }),
  h('div.trio', select({ label: 'Assignee', value: who, options: () => people(desk.assignees(), who.value), help: () => (who.value ? null : planned.value?.defaultAssignee ? `${planned.value.defaultAssignee} takes it, the fallback profile.` : planned.value ? 'Nobody works on it until it has one. There is no fallback profile.' : null) }),
    input({ label: 'Priority', value: rank, inputmode: 'numeric', help: 'Higher goes first.', error: () => wrong(rank.value) }),
    h('div.f', h('div.flabel', 'Begin in'), segments({ label: 'Begin in', value: start, options: () => [{ value: 'ready', title: parents.value.length ? desk.label('todo') : desk.label('ready') }, { value: 'triage', title: desk.label('triage') }, { value: 'blocked', title: desk.label('blocked') }] }))),
  when(() => start.value !== 'ready', () => h('p.help', () => (start.value === 'triage' ? 'The helper model writes it up or splits it before anybody works on it.' : 'It waits until somebody unblocks it.'))),
  h('details', h('summary', 'What it waits for, and what it needs'), h('div.form.inner',
    several({ label: 'Waits for these cards', value: parents, none: 'There is no other card.', options: () => cardsToPick(state, (t) => t.status !== 'archived').slice(1).map((o) => ({ ...o, about: o.group })) }),
    several({ label: 'Skills', value: skills, none: 'No skill is installed.', options: () => (known.value?.skills ?? []).map((s) => ({ value: s.name, title: s.name, about: s.description })) }),
    select({ label: 'Project', value: project, options: () => [{ value: '', title: state.board()?.projectName ? `That of the board: ${state.board()?.projectName}` : 'That of the board, which has none' }, { value: 'none', title: 'No project' }, ...(state.tasks.value?.projects ?? []).map((p) => ({ value: p.id, title: p.name }))] }))),
  h('details', h('summary', 'Where and with which model it works'), h('div.form.inner',
    select({ label: 'Workspace', value: place, options: () => [{ value: '', title: 'What suits the project' }, ...PLACES] }),
    when(() => place.value !== '' && place.value !== 'scratch', () => folder({ label: 'Folder', value: path, known: () => [state.board()?.workdir ?? ''].filter(Boolean), help: 'A full path on the server\'s computer. Empty uses the one of the board.' })),
    when(() => place.value === 'worktree', () => input({ label: 'Branch', value: branch, help: 'Empty names one after the card.' })),
    modelFields({ provider, model, effort }), area({ label: 'Folders it may also write in', value: folders, rows: 2, help: 'One full path on each line.' }))),
  h('details', h('summary', 'Limits, and when it counts as done'), h('div.form.inner',
    h('div.trio', input({ label: 'An attempt may take, in hours', value: hours, inputmode: 'decimal', placeholder: 'No limit' }), input({ label: 'Failures that block it', value: tries, inputmode: 'numeric', placeholder: 'The usual', error: () => wrong(tries.value) })),
    input({ label: 'Counts as done when', value: contract, placeholder: 'local-only', help: 'local-only, OWNER/REPO for a merged pull request there, or the link of one.' }),
    flag('Goal loop', 'Its worker goes on, turn after turn, until a judge says it is done.', goal), when(() => goal.value, () => input({ label: 'At most this many turns', value: turns, inputmode: 'numeric', placeholder: 'No limit', error: () => wrong(turns.value) })),
    h('div.trio', input({ label: 'Tenant', value: tenant, placeholder: 'None' }), input({ label: 'Key', value: key, placeholder: 'None', help: 'A second card with the key of an unfinished one is not added.' })),
    folder({ label: 'Take the details from a text file', value: source, help: 'On the server\'s computer. It takes the place of the details above.', placeholder: '/home/me/task.md' }), conversation({ label: 'Comes from the conversation', value: from, none: 'None' })))),
  h('div.row', button({ title: 'Estimate it', run: () => { guess.run() } }, { small: true, kind: 'ghost', action: guess, disabled: () => !title.value.trim() }), outcome(guess)))
  })
}
