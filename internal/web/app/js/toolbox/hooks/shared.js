// What the parts of the Hooks page share: how a hook stands, what a run of it gave, and choosing events and tools.

import { choose, each, h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { Approval, HooksService } from '../../gen/plugins_hooks.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { input } from '../../ui/fields.js'
import { ago, number, span } from '../../ui/format.js'
import { code, st, tag } from '../../ui/parts.js'

/** @typedef {import('../../gen/plugins_hooks.js').ListResponse} Listing */
/** @typedef {import('../../gen/plugins_hooks.js').Point} Point */
/** @typedef {import('../../gen/plugins_hooks.js').Run} Run */
/** @typedef {import('../../gen/plugins_hooks.js').Tested} Tested */
/** @typedef {import('../../gen/plugins_hooks.js').LastRun} LastRun */
/** @typedef {import('../../ui/parts.js').Mark} Mark */
/** @typedef {import('../../link/load.js').Source<Listing>} Source */

/** The title of an event. @param {Listing} now @param {string} event */
export const titleOf = (now, event) => now.described.find((p) => p.name === event)?.title || event

/** Whether a hook or a folder may run, as a mark. The word is the server's. @param {{ approval: string, failing: boolean, unrunnable?: string, present?: boolean }} x @returns {Mark} */
export function markOf(x) {
  if (x.unrunnable || x.present === false || x.approval === Approval.UNREADABLE) return 'fail'
  if (x.approval === Approval.NOT_ALLOWED) return 'need'
  if (x.approval === Approval.OFF) return 'off'
  if (x.failing) return 'fail'
  return x.approval === Approval.CHANGED ? 'warn' : 'ok'
}

/** How the last run went, as a mark and its words. @param {LastRun | null} last @returns {{ mark: Mark, word: string }} */
export function lastOf(last) {
  if (!last?.at) return { mark: 'off', word: 'has not run yet' }
  const [mark, word] = /** @type {Record<string, [Mark, string]>} */ ({ ok: ['done', 'worked'], failed: ['fail', 'failed'], timed_out: ['fail', 'ran out of time'] })[last.outcome] ?? ['', last.outcome]
  return { mark, word: `${word} ${ago(last.at)}` }
}

/** The record of a hook, for facts. @param {LastRun | null} last @returns {[string, any][]} */
export const record = (last) => (last?.at ? [['Last run', st(lastOf(last).mark, lastOf(last).word)], ['Took', span(last.took ?? 0)], ['Runs', number(last.runs)], ...(last.failures ? [/** @type {[string, any]} */ (['Failed in a row', number(last.failures)])] : [])] : [['Last run', st('off', 'has not run yet')]])

/** Whether a run went well. Only a command that started, ended by itself and gave 0 did. @param {Run | null} run */
export const went = (run) => !!run && !run.error && !run.timedOut && run.exited && run.exitCode === 0

/** How a run ended, in words. @param {Run} run */
export const ending = (run) => (run.error ? 'It did not start' : run.timedOut ? 'It ran out of time' : !run.exited ? 'It was ended from outside' : `Exit code ${run.exitCode}`)

/** How a test went. A hook that failed is never told as one that worked. @param {Tested[]} runs */
export function tested(runs) {
  const ran = runs.filter((r) => r.run), bad = ran.filter((r) => !went(r.run)), skipped = runs.length - ran.length
  if (!runs.length) return failed('No hook ran, because none is on this event.')
  if (bad.length) return failed(ran.length === 1 && bad[0].run ? `The hook failed. ${ending(bad[0].run)}.` : `${number(bad.length)} of ${number(ran.length)} hooks failed.`)
  if (!ran.length) return failed(runs[0].skipped || 'The hook did not run.')
  return skipped ? partly(`${number(ran.length)} ran and ended well. ${number(skipped)} did not run.`) : did(ran.length === 1 ? 'The hook ran and ended well.' : `All ${number(ran.length)} hooks ran and ended well.`)
}

/** What each hook of a test gave. @param {() => Tested[]} runs */
export const results = (runs) => each(runs, (r, i) => `${i} ${r.command}`, (r) => {
  const { command, run, tool, skipped } = r.peek()
  return h('section.w-result', h('div.row.apart', h('code.clip', command), run ? st(went(run) ? 'done' : 'fail', ending(run)) : st('off', 'did not run')), skipped ? h('p.help', skipped) : null, run ? output(run, tool) : null)
})

/** Everything a run gave: how it ended, its output, and what it told the agent. @param {Run} run @param {string} [tool] */
export const output = (run, tool = '') => h('div.stack',
  h('p.help', `It took ${span(run.took ?? 0)}${tool ? `, with a call of ${tool}` : ''}.`), run.error ? h('p.e', run.error) : null,
  run.stdout ? [h('div.flabel', 'Output'), code(run.stdout, { label: 'Output' })] : null, run.stderr ? [h('div.flabel', 'Errors it wrote'), code(run.stderr, { label: 'Errors it wrote' })] : null,
  run.directive ? [h('div.flabel', 'What it tells icebath to do'), code(run.directive, { label: 'Directive' })] : run.stdout || run.stderr || run.error ? null : h('p.help', 'It wrote nothing.'), run.truncated ? h('p.help', 'The output was longer than what is kept.') : null)

/** The tools a hook is for, with what the pattern covers read from the server while it is typed. @param {{ value: { value: string }, event: () => string, error?: () => string }} o */
export function matcher({ value, event, error }) {
  const typed = settled(() => value.value.trim(), 250)
  const found = load(() => HooksService.Match({ event: event(), matcher: typed.value ?? '' }), { name: 'The tools of the pattern' })
  // What the server said is about the pattern as it stands, not about the one before it.
  const fresh = () => !found.busy && !!found.value && (typed.value ?? '') === value.value.trim()
  const covered = () => (found.value?.tools ?? []).filter((t) => t.named || t.covered)
  return h('div', input({ label: 'For these tools', value, placeholder: 'every tool', error: () => error?.() || (fresh() && !found.value?.valid ? found.value?.problem ?? '' : ''), help: 'Tool names with a | between, or a pattern a whole name fits. Empty is every tool.' }),
    when(() => found.error, () => h('p.e', () => found.error?.message)),
    when(() => fresh() && found.value?.valid && value.value.trim(), () => h('div.w-covers', h('p.help', () => `This is ${found.value?.words}.`), () => { const none = (found.value?.named ?? []).filter((n) => /^\w+$/.test(n) && !found.value?.tools.some((t) => t.name === n)); return none.length ? h('p.e', `No tool is called ${none.join(' or ')}.`) : null }, () => (covered().length ? h('div.row.w-cats', covered().slice(0, 12).map((t) => tag(t.title, { title: t.name })), covered().length > 12 ? h('span.muted', `and ${number(covered().length - 12)} more`) : null) : h('p.e', 'It covers no tool of this profile.')))))
}

/** Several events to pick from, grouped the way the server groups them. @param {{ points: () => Point[], picked: { value: string[] }, error?: () => string }} o */
export const events = ({ points, picked, error = () => '' }) => h('div.f', h('div.flabel', 'Events'), h('div.opts.events', { 'data-rows': '', role: 'group', 'aria-label': 'Events' }, () => points().map((p) => h('button', {
  type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(picked.value.includes(p.name)), onclick: () => { const all = picked.value; picked.value = all.includes(p.name) ? all.filter((e) => e !== p.name) : [...all, p.name] },
}, h('span', p.title), h('span.help', p.about)))), choose(error, (e) => (e ? h('p.e', e) : null)))
