// What extensions do while nothing else happens: each task with its last run, and pausing it.

import { h } from '../../core/dom.js'
import { ExtensionService } from '../../gen/extensions.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { toggle } from '../../ui/fields.js'
import { ago, moment, span } from '../../ui/format.js'
import { table } from '../../ui/list.js'
import { empty, outcome, show, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'

/** @typedef {import('../../gen/extensions.js').IdleTaskState} Task */

/** @param {Task} t @returns {[import('../../ui/parts.js').Mark, string]} */
const mark = (t) => (t.paused ? ['off', 'paused'] : !t.registered ? ['off', 'its extension does not run'] : t.status === 'error' ? ['fail', 'failed'] : t.status === 'ok' ? ['ok', 'worked'] : ['on', 'waits for its turn'])

/** @param {string} extension The extension whose tasks to show, empty for every one. */
export function idleTasks(extension) {
  const list = load(() => ExtensionService.IdleTasks({ extension }), { every: 10_000, name: 'The idle tasks' })
  const pause = act('Pause the task', (/** @type {Task} */ t, /** @type {boolean} */ paused) => ExtensionService.PauseIdleTask({ extension: t.extension, task: t.task, paused }), (_, t, paused) => { list.reload(); return did(`${t.task} is ${paused ? 'paused' : 'on again'}.`) })
  return h('div.scroll', h('div.inset.inset-first', outcome(pause), terminalWay(() => [pause.outcome.value?.error])), show(list, (now) => table({
    label: 'Idle tasks', items: () => now().tasks, key: (t) => `${t.extension} ${t.task}`, commands: (t) => [{ title: t.paused ? 'Go on with it' : 'Pause it', key: 'p', run: () => { pause.run(t, !t.paused) } }],
    columns: [
      { title: 'Task', class: 'name', cell: (t) => () => (extension ? t().task : `${t().extension}: ${t().task}`) },
      { title: 'State', width: '190px', cell: (t) => st(() => mark(t())[0], () => mark(t())[1]) },
      { title: 'What it did last', class: 'desc', wide: true, cell: (t) => () => t().error || t().summary || t().about },
      { title: 'Last run', width: '130px', cell: (t) => () => (t().last ? h('span', { title: `${moment(t().last)}, took ${span(t().took * 1000)}` }, ago(t().last)) : 'never') },
      { title: 'Next', wide: true, width: '130px', cell: (t) => () => (t().paused ? '' : t().next ? ago(t().next) : 'not known') },
      { title: 'Runs', right: true, wide: true, width: '60px', cell: (t) => () => t().runs },
      { title: 'On', width: '60px', cell: (t) => toggle({ label: `Run ${t().task}`, bare: true, on: () => !t().paused, run: (on) => { pause.run(t(), !on) }, disabled: () => pause.pending.value }) },
    ],
    empty: () => empty('No idle task', extension ? 'This extension does nothing while the agent rests.' : 'An extension can work while the agent rests, such as sorting what it collected. Its tasks show here once it registered one.'),
  }), { what: 'The idle tasks' }))
}
