// The goals of every conversation: what the agent goes on for, what has to be true before it stops, and the commands that have to pass.

import { each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { AgentService } from '../gen/plugins_agent.js'
import { act, did, load, ongoing } from '../link/link.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead, placeNav } from '../shell/layout.js'
import { area, form, input, segments } from '../ui/fields.js'
import { ago, moment } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, iconButton, inline, label, meter, note, outcome, show, st } from '../ui/parts.js'
import { attended, conversation, flag, held, linesOf, mayChange, pagesLine, talkLink } from './parts.js'

/** @typedef {import('../gen/plugins_agent.js').Goal} Goal */
/** @typedef {import('../gen/plugins_agent.js').GoalGate} Gate */

/** How a goal stands. @param {Goal} g @returns {[import('../ui/parts.js').Mark, string]} */
const standing = (g) => (g.status === 'active' ? (g.waiting ? ['warn', 'waits'] : ['run', 'goes on']) : g.status === 'paused' ? ['off', 'paused'] : g.status === 'done' ? ['done', 'done'] : ['off', g.status])
/** How a gate stands. @param {Gate} g @returns {[import('../ui/parts.js').Mark, string]} */
const gateState = (g) => (g.exitCode === null ? ['off', 'did not run yet'] : g.exitCode === 0 ? ['done', 'passes'] : ['fail', `fails${g.exitCode > 0 ? ` with exit code ${g.exitCode}` : ''}, ${g.attempts} of ${g.maxRetries} tries`])

/** @param {import('../shell/registry.js').Visit} visit */
export function goalsPage(visit) {
  const tab = visit.param('tab'), all = visit.param('all')
  const list = load(() => { ongoing.value; return AgentService.Goals({ all: all.value === 'yes' }) }, { name: 'The goals', every: 4000 })
  const again = () => list.reload()
  const create = () => setting({ again, done: (id) => visit.go(id, { all: all.value }) })
  const said = (/** @type {{ said: string }} */ a) => { again(); return did(a.said) }
  const pause = act('Pause the goal', (/** @type {string} */ sessionId) => AgentService.PauseGoal({ sessionId }), said), resume = act('Go on with the goal', (/** @type {string} */ sessionId) => AgentService.ResumeGoal({ sessionId }), said), wake = act('Go on now', (/** @type {string} */ sessionId) => AgentService.UnwaitGoal({ sessionId }), said)
  const clear = act('Clear the goal', (/** @type {string} */ sessionId) => AgentService.ClearGoal({ sessionId }), said, { confirm: () => ({ title: 'Clear this goal?', text: 'The agent stops going on by itself. The conversation stays as it is.', yes: 'Clear it', danger: true }) })
  const commands = (/** @type {Goal} */ g) => [
    { title: 'Go on now', when: () => g.status === 'active' && !!g.waiting, run: () => { wake.run(g.sessionId) } }, { title: 'Pause', key: 'p', when: () => g.status === 'active', run: () => { pause.run(g.sessionId) } }, { title: 'Go on', key: 'p', when: () => g.status === 'paused', run: () => { resume.run(g.sessionId) } },
    { title: 'Change it', key: 'e', run: () => setting({ again, goal: g }) }, { title: 'Clear it', key: 'Delete', danger: true, when: () => g.status !== 'cleared', run: () => { clear.run(g.sessionId) } },
  ]
  return layout({
    sideLabel: 'Tasks', side: placeNav(),
    head: [pagesLine(), pageHead({ title: 'Goals', up: [], about: 'What conversations go on for until it is done', actions: [
      segments({ label: 'Goals or their settings', value: tab, options: [{ value: '', title: 'Goals' }, { value: 'settings', title: 'Settings' }] }), segments({ label: 'Which goals', value: all, options: [{ value: '', title: 'Open' }, { value: 'yes', title: 'All' }] }), button({ title: 'New goal', key: 'n', run: create }, { kind: 'go' })] })],
    main: () => (tab.value === 'settings' ? untrack(() => h('div.fullform', settingsForm({ visit }))) : show(list, (now) => browse({
      label: 'Goals', items: () => now().goals, key: (g) => g.sessionId, chosen: visit.item, focus: true, commands,
      row: (g) => [h('b.clip', () => g().text), st(() => standing(g())[0], () => standing(g())[1]), h('span.muted.clip', () => g().sessionTitle || 'Untitled'), h('span.muted.num', () => `${g().turnsUsed}/${g().maxTurns}`)],
      detail: (g) => detail({ g, again, commands, acts: [pause, resume, wake, clear] }),
      empty: () => empty(all.value ? 'No goal was ever set' : 'No conversation has a goal', 'With a goal the agent goes on, turn after turn, until a judge says it is reached and every gate passes.', button({ title: 'New goal', run: create }, { kind: 'go', focus: true })),
    }), { what: 'The goals' })),
  })
}

/** @param {{ g: () => Goal, again: () => void, commands: (g: Goal) => import('../core/keys.js').Command[], acts: import('../link/act.js').Action<any, any>[] }} o */
function detail({ g, again, commands, acts }) {
  const sessionId = untrack(g).sessionId
  const said = (/** @type {{ said: string }} */ a) => { again(); return did(a.said) }
  attended(() => sessionId)
  const sub = signal(''), command = signal(''), frozen = signal('')
  const addSub = act('Add the sub-goal', () => AgentService.AddSubgoal({ sessionId, text: sub.peek().trim() }), (a) => { sub.value = ''; return said(a) })
  const dropSub = act('Remove the sub-goal', (/** @type {number} */ index) => AgentService.RemoveSubgoal({ sessionId, index }), said), noSubs = act('Remove every sub-goal', () => AgentService.ClearSubgoals({ sessionId }), said, { confirm: () => ({ title: 'Remove every sub-goal?', text: 'The goal is done without them then.', yes: 'Remove them', danger: true }) })
  const addGate = act('Add the gate', () => AgentService.AddGate({ sessionId, command: command.peek().trim(), freeze: linesOf(frozen.peek()) }), (a) => { command.value = ''; frozen.value = ''; return said(a) })
  const dropGate = act('Remove the gate', (/** @type {number} */ index) => AgentService.RemoveGate({ sessionId, index }), said), noGates = act('Remove every gate', () => AgentService.ClearGates({ sessionId }), said, { confirm: () => ({ title: 'Remove every gate?', text: 'The goal is done once the judge says so, whatever the commands would say.', yes: 'Remove them', danger: true }) })
  const open = () => g().status === 'active' || g().status === 'paused'
  return [h('div.dh', h('div.row.apart.goaltitle', h('h2', () => g().text), talkLink(() => g().sessionId, 'Open the conversation')), h('p.help', () => g().sessionTitle || 'A conversation without a title', () => held(sessionId))), h('div.padded', commandButtons(() => commands(g()))), acts.map((a) => outcome(a)),
    h('div.scroll.pad', h('div.stack',
      () => (g().waiting ? note('', h('strong', 'It waits'), h('p', inline(g().waiting))) : g().status === 'paused' && g().pausedReason ? note('warn', h('strong', 'Why it is paused'), h('p', inline(g().pausedReason))) : null),
      facts([['State', () => st(...standing(g()))], ['Turns', () => `${g().turnsUsed} of ${g().maxTurns}`], ['Set', h('span', { title: moment(untrack(g).created) }, () => ago(g().created))], ['Last change', () => ago(g().updated)]]), meter(() => [g().maxTurns ? g().turnsUsed / g().maxTurns : 0], () => `${g().turnsUsed} of ${g().maxTurns} turns used`, { small: true }),
      () => (g().lastReason ? h('div', label('What the judge said last'), h('p.prose', inline(g().lastReason))) : null),
      () => (g().contract.length ? h('div', label('When it counts as done'), h('dl.kv', g().contract.flatMap((t) => [h('dt', t.title), h('dd', inline(t.text))]))) : null),
      label('Gates'), h('p.help', 'Commands that have to pass before the goal is done. They run in the folder of the conversation after each reply.'),
      each(() => g().gates.map((gate, i) => ({ gate, i })), ({ gate, i }) => `${i} ${gate.command}`, (x) => h('div.row.apart.line', h('div.clip', h('code', () => x.value.gate.command), h('div.row.wrap', () => st(...gateState(x.value.gate)), () => (x.value.gate.frozen.length ? h('span.muted', `fixed: ${x.value.gate.frozen.join(', ')}`) : null))), iconButton('close', `Remove the gate ${x.peek().gate.command}`, () => { dropGate.run(x.peek().i + 1) }))), outcome(dropGate), outcome(noGates),
      when(open, () => h('form.form.addgate', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); addGate.run() } }, input({ label: 'A command that has to pass', value: command, placeholder: 'go test ./...' }), h('details', h('summary', 'Files that must not change'), area({ label: 'Files or folders', value: frozen, rows: 2, help: 'One on each line, from the folder of the conversation. The gate fails when one of them changes, so the agent cannot rewrite the check.' })), outcome(addGate), h('div.row', button({ title: 'Add the gate', run: () => {} }, { type: 'submit', action: addGate, disabled: () => !command.value.trim() }), when(() => g().gates.length > 1, () => button({ title: 'Remove every gate', run: () => { noGates.run() } }, { kind: 'ghost', action: noGates }))))),
      label('Sub-goals'), each(() => g().subgoals.map((text, i) => ({ text, i })), ({ text, i }) => `${i} ${text}`, (x) => h('div.row.apart.line', h('p', () => inline(x.value.text)), iconButton('close', `Remove the sub-goal ${x.peek().text}`, () => { dropSub.run(x.peek().i + 1) })), () => h('p.help', 'None. The goal is done once these are met as well.')), outcome(dropSub), outcome(noSubs),
      when(open, () => h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); addSub.run() } }, input({ label: 'Something that has to be true as well', value: sub }), outcome(addSub), h('div.row', button({ title: 'Add the sub-goal', run: () => {} }, { type: 'submit', action: addSub, disabled: () => !sub.value.trim() }), when(() => g().subgoals.length > 1, () => button({ title: 'Remove every sub-goal', run: () => { noSubs.run() } }, { kind: 'ghost', action: noSubs })))))))]
}

/** A goal for a conversation, or another one in the place of the one it has. @param {{ again: () => void, goal?: Goal, done?: (sessionId: string) => void }} o */
function setting({ again, goal, done }) {
  const session = signal(goal?.sessionId ?? ''), text = signal(goal?.text ?? ''), draft = signal(false), keep = signal(true)
  const set = act('Set the goal', () => AgentService.SetGoal({ sessionId: session.peek(), text: text.peek().trim(), draft: draft.peek(), keep: keep.peek() }), (a) => { again(); return did(a.said) })
  dialog(goal ? 'Change the goal' : 'New goal', (close) => { attended(() => session.value); return h('div.confirm', form({ action: set, submit: goal ? 'Set it again' : 'Set it and start', cancel: close, ready: () => mayChange(session.value) === true && !!text.value.trim(), run: async () => {
    const o = await set.run()
    if (o.tone === 'bad') return
    const id = session.peek()
    // The page shows the goal by itself.
    close()
    done?.(id)
  } }, goal ? null : conversation({ label: 'Conversation', value: session, help: 'The agent starts on the goal there at once.' }),
  area({ label: 'What should be reached', value: text, rows: 4, focus: !!goal, help: ['A line such as ', h('code', 'verify: go test ./...'), ' says how it is checked.'] }), flag('Write down when it counts as done', 'The judge model drafts it from the goal.', draft), flag('Keep the sub-goals and gates it has', 'They stay with the new goal.', keep))) })
}
