// What drives the conversation by itself: the standing goal with its terms, criteria and checks, and the loops and heartbeats.
//
// An automation changes through Control with the revision the person saw, so an action never lands on one that changed since. The goal and its
// parts change through their own calls: each turn of a working goal makes a new revision, which would refuse nearly every one of them, and what
// matters is that the goal and the part are still the ones the person meant, which is read just before.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { clock } from '../../core/settled.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { Action, act } from '../../link/act.js'
import { requestId, send } from '../../link/call.js'
import { ask } from '../../link/desk.js'
import { load } from '../../link/load.js'
import { did, failed, note, partly, worked } from '../../link/outcome.js'
import { refused } from '../../link/refusal.js'
import { area, form, input, select, toggle } from '../../ui/fields.js'
import { ago, number, span, when as clockTime } from '../../ui/format.js'
import { button, empty, label, meter, outcome, show, st } from '../../ui/parts.js'
import { block, taking } from '../part.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/plugins_agent.js').Goal} Goal */
/** @typedef {import('../../gen/plugins_agent.js').SessionControl} Control */
/** @typedef {import('../../gen/plugins_agent.js').Automation} Automation */
/** @typedef {import('../../ui/parts.js').Mark} Mark */

/** The stream tells of a change at once, but only while the server runs the session, so it is also read this often while the panel shows. */
const EVERY = 5000
/** The terms of a goal, as the lines of its text begin. The titles are the server's. */
const TERMS = [
  { value: 'verification', title: 'Verification', about: 'what proves it' }, { value: 'outcome', title: 'Outcome', about: 'what is true in the end' }, { value: 'constraints', title: 'Constraints', about: 'what must not change' },
  { value: 'boundaries', title: 'Boundaries', about: 'what the agent may work on' }, { value: 'stop when', title: 'Stop when blocked', about: 'when it stops and asks' },
]
/** What the judge last said. @type {Record<string, string>} */
const VERDICTS = { done: 'reached', blocked: 'blocked', continue: 'not reached yet', wait: 'has to wait' }

/** @param {number} n @param {string} one */
const count = (n, one) => `${number(n)} ${one}${n === 1 ? '' : 's'}`
/** @param {string} s */
const flat = (s) => s.replace(/\s+/g, ' ').trim()
/** @param {string} s */
const capital = (s) => s.charAt(0).toUpperCase() + s.slice(1)
/** @param {string} s */
const plain = (s) => s.trim().replace(/\.$/, '')

/** How a goal stands. @param {Goal} g @param {import('../../gen/plugins_agent.js').WaitBarrier | null} wait @returns {[Mark, string]} */
function stand(g, wait) {
  if (g.status === 'paused') return ['warn', g.pausedReason ? `paused: ${plain(g.pausedReason)}` : 'paused']
  if (wait || g.waiting) {
    const what = wait?.type === 'until' ? `until ${clockTime(wait.until)}` : wait?.type === 'process' ? `for the process ${wait.target} to end` : `for ${plain(g.waiting)}`
    return ['off', `waits ${what}${wait?.reason ? `: ${plain(wait.reason)}` : ''}`]
  }
  return g.status === 'active' ? ['run', 'works on it'] : [g.status === 'done' ? 'done' : 'off', g.status === 'done' ? 'reached' : g.status]
}

/** How a check last went. @param {import('../../gen/plugins_agent.js').GoalGate} g @returns {[Mark, string]} */
function checked(g) {
  if (g.exitCode === null || g.exitCode === undefined) return ['off', 'has not run yet']
  if (g.exitCode === 0) return ['done', 'passed when it last ran']
  const how = g.exitCode > 0 ? `failed with exit code ${g.exitCode}` : g.frozen.length ? 'something it keeps as it is changed, or it could not run to its end' : 'could not run to its end'
  return ['fail', g.attempts > g.maxRetries ? `${how}, and it has no attempts left` : `${how}, attempt ${number(g.attempts)} of ${number(g.maxRetries)}`]
}

/** What drives the conversation: what was told or read last. @param {Chat} chat @param {number} [every] */
function control(chat, every) {
  // After each change the stream told, and at the end of each reply, it is read too.
  const read = load(() => { void [chat.now.control.value?.revision, chat.now.busy.value]; return chat.id ? AgentService.Controls({ sessionId: chat.id, profile: chat.profile }) : null }, { every, name: 'The goal' })
  /** @type {{ told: Control | null | undefined, read: any, last: Control | null }} */
  const was = { told: undefined, read: undefined, last: null }
  const now = computed(() => {
    const told = chat.now.control.value, got = read.value
    // One can be on its way while the other arrives, so the older one never takes the place of the newer one.
    const newer = (/** @type {Control | null} */ c) => !c?.updated || !was.last?.updated || c.updated.getTime() >= was.last.updated.getTime()
    if (told !== was.told) { was.told = told; if (told && newer(told)) was.last = told }
    if (got !== was.read) { was.read = got; if (got && newer(got.control)) was.last = got.control }
    return was.last
  })
  return { read, now }
}

/** An action of more than one call. @template {any[]} A @param {string} name @param {(...args: A) => Promise<import('../../link/outcome.js').Outcome>} perform @returns {Action<A, undefined>} */
const steps = (name, perform) => new Action(name, (args) => perform(...args))

/** What sets the agent to work on the goal again. The page shows that itself, so only what the server adds is said, which is why it could not begin. @param {string} said */
const went = (said) => { const at = said.indexOf('\n\n'); return at < 0 ? did() : partly(said.slice(at + 2)) }

/** Everything that changes a goal. @param {Chat} chat @param {() => void} again */
function changes(chat, again) {
  const at = () => ({ sessionId: chat.id, profile: chat.profile })
  /** The goal of a conversation now. An action of several calls keeps the conversation it began in, whatever the window shows by then. @param {ReturnType<typeof at>} on */
  const goal = async (on) => (await send(AgentService.Controls(on))).control?.goal ?? null
  const id = () => ({ requestId: requestId() })
  const GONE = () => { again(); return note('It was removed already.') }
  /** The place of a part among all, 0 when it is gone. The one the person saw counts when two say the same. @param {string[]} all @param {string} text @param {number} i */
  const place = (all, text, i) => (all[i] === text ? i + 1 : all.indexOf(text) + 1)
  return {
    pause: act('Pause the goal', () => AgentService.PauseGoal(at()), () => { again(); return did() }),
    resume: act('Resume the goal', () => AgentService.ResumeGoal(at()), (a) => { again(); return went(a.said) }),
    unwait: act('Go on now', () => AgentService.UnwaitGoal(at()), (a) => { again(); return went(a.said) }),
    clear: steps('Clear the goal', async (/** @type {string} */ text) => {
      const on = at()
      if (!(await ask({ title: 'Clear this goal?', text: `“${text}” ends here, with its terms, criteria and checks. A reply that runs goes on to its end, and the agent does not go on by itself after it.`, yes: 'Clear it', danger: true }))) return did()
      const g = await goal(on)
      if (g && g.text !== text) { again(); return failed('Another goal took the place of this one in the meantime, so nothing was cleared.') }
      await send(AgentService.ClearGoal(on))
      again()
      return did()
    }),
    dropCriterion: steps('Remove the criterion', async (/** @type {string} */ text, /** @type {number} */ i) => {
      const on = at()
      const n = place((await goal(on))?.subgoals ?? [], text, i)
      if (!n) return GONE()
      await send(AgentService.RemoveSubgoal({ ...on, index: n, ...id() }))
      again()
      return did()
    }),
    dropCheck: steps('Remove the check', async (/** @type {string} */ command, /** @type {number} */ i) => {
      const on = at()
      const n = place(((await goal(on))?.gates ?? []).map((g) => g.command), command, i)
      if (!n) return GONE()
      await send(AgentService.RemoveGate({ ...on, index: n, ...id() }))
      again()
      return did()
    }),
    noCriteria: act('Remove every criterion', (/** @type {number} */ _n) => AgentService.ClearSubgoals(at()), () => { again(); return did() }, { confirm: (n) => ({ title: 'Remove every criterion?', text: `The goal no longer needs any of the ${number(n)} criteria it has.`, yes: 'Remove them', danger: true }) }),
    noChecks: act('Remove every check', (/** @type {number} */ _n) => AgentService.ClearGates(at()), () => { again(); return did() }, { confirm: (n) => ({ title: 'Remove every check?', text: `The goal can then be reached without any of the ${number(n)} commands that must pass now.`, yes: 'Remove them', danger: true }) }),
    // No call takes a term off alone, so the goal is set again without it, and its criteria and checks are added again. It is paused meanwhile,
    // so it can never be found reached before its checks are back.
    dropTerm: steps('Remove the term', async (/** @type {string} */ title) => {
      const on = at()
      if (!(await ask({ title: `Remove the term “${title}”?`, text: 'The goal starts again without it, with all its turns and with its criteria and checks. Files that a check keeps as they are count from how they are now.', yes: 'Remove it' }))) return did()
      const g = await goal(on)
      if (!g?.contract.some((t) => t.title === title)) return GONE()
      const text = g.text + g.contract.filter((t) => t.title !== title).map((t) => `\n${TERMS.find((k) => k.title === t.title)?.value ?? t.title.toLowerCase()}: ${flat(t.text)}`).join('')
      await send(AgentService.SetGoal({ ...on, text, ...id() }))
      /** @type {string[]} */
      const lost = []
      const tries = async (/** @type {() => Promise<any>} */ f, /** @type {string} */ what) => { try { await f() } catch (error) { lost.push(`${what}${refused(error).message}`) } }
      await tries(() => send(AgentService.PauseGoal(on)), '')
      for (const c of g.subgoals) await tries(() => send(AgentService.AddSubgoal({ ...on, text: c, ...id() })), `The criterion “${c}” is missing: `)
      for (const c of g.gates) await tries(() => send(AgentService.AddGate({ ...on, command: c.command, freeze: c.frozen, ...id() })), `The check “${c.command}” is missing: `)
      again()
      if (lost.length) return partly('The term is gone, but the goal is not complete, so it stays paused.', { detail: lost, next: 'Add what is missing and resume the goal.' })
      if (g.status !== 'paused') await send(AgentService.ResumeGoal({ ...on, ...id() }))
      again()
      return did()
    }),
    change: act('Change it', (/** @type {Automation} */ a, /** @type {string} */ action, /** @type {string} */ revision) => AgentService.Control({ ...at(), action: `${a.kind}.${action}`, expectedRevision: revision }), () => { again(); return did() }, {
      confirm: (a, action) => (action === 'remove' ? { title: `Remove this ${a.kind}?`, text: 'It is deleted with its prompt and its runs. Stop keeps it, so it can be resumed.', yes: 'Remove it', danger: true } : null) }),
  }
}

/** The form for a goal. In a conversation that has not started, the goal starts it. @param {Chat} chat @param {Goal | null} has @param {() => void} over @param {() => void} again */
function setting(chat, has, over, again) {
  const text = signal(''), writes = signal(false), keep = signal(!!has)
  const set = act('Set the goal', (/** @type {string} */ session) => AgentService.SetGoal({ sessionId: session, profile: chat.profile, text: text.peek().trim(), draft: writes.peek(), keep: keep.peek() }), (a) => {
    again()
    over()
    // It says the goal again first, and what comes of it last.
    return did(a.said.slice(a.said.lastIndexOf('\n\n') + 1).trim())
  })
  return [h('p.help', has ? `It takes the place of “${flat(has.text)}” and starts with all its turns.` : 'The agent goes on by itself until the goal is reached.'), outcome(chat.begins),
    taking(form({ action: set, submit: 'Set the goal', cancel: over, ready: () => !!text.value.trim() && !chat.begins.pending.value, run: () => { chat.begin((id) => { set.run(id) }) } },
      area({ label: 'What the agent achieves', help: 'A line such as "verify: go test ./..." becomes a term.', value: text, rows: 4, focus: true }),
      h('label.row', toggle({ bare: true, label: 'Have the model write the terms from this', on: () => writes.value, run: (on) => { writes.value = on } }), 'Have the model write the terms from this'),
      has ? h('label.row', toggle({ bare: true, label: 'Keep the terms, criteria and checks there are', on: () => keep.value, run: (on) => { keep.value = on } }), 'Keep the terms, criteria and checks there are') : null))]
}

/** The forms for a part of the goal. @param {Chat} chat @param {string} kind @param {() => void} over @param {() => void} again */
function adding(chat, kind, over, again) {
  const at = () => ({ sessionId: chat.id, profile: chat.profile })
  const text = signal(''), freeze = signal(''), term = signal('verification')
  const add = steps(kind === 'term' ? 'Add the term' : kind === 'check' ? 'Add the check' : 'Add the criterion', async () => {
    const on = at()
    if (kind === 'criterion') await send(AgentService.AddSubgoal({ ...on, text: text.peek().trim(), requestId: requestId() }))
    else if (kind === 'check') await send(AgentService.AddGate({ ...on, command: text.peek().trim(), freeze: freeze.peek().split('\n').map((l) => l.trim()).filter(Boolean), requestId: requestId() }))
    else {
      // The terms are part of the goal's text, so the goal is set again with everything else it has.
      const g = (await send(AgentService.Controls(on))).control?.goal
      if (!g) return failed('The goal ended in the meantime, so there is nothing to add this to.')
      await send(AgentService.SetGoal({ ...on, keep: true, text: `${g.text}\n${term.peek()}: ${flat(text.peek())}`, requestId: requestId() }))
    }
    again()
    over()
    return did()
  })
  const run = () => { add.run() }, ready = () => !!text.value.trim()
  if (kind === 'criterion') return taking(form({ action: add, submit: 'Add it', cancel: over, run, ready }, input({ label: 'What else has to be true', value: text, focus: true })))
  if (kind === 'check') return taking(form({ action: add, submit: 'Add it', cancel: over, run, ready }, input({ label: 'Command', help: 'It runs in the folder of this conversation. The goal is reached only once it passes.', placeholder: 'go test ./...', value: text, focus: true }),
    area({ label: 'Files and folders that must stay as they are', help: 'One on each line, from the folder of this conversation. The check fails when one changes.', value: freeze, rows: 2 })))
  return taking(form({ action: add, submit: 'Add it', cancel: over, run, ready }, h('p.help', 'The goal starts again with this term, and with everything else it has.'), select({ label: 'Kind', value: term, options: () => TERMS.map((t) => ({ value: t.value, title: `${t.title}: ${t.about}` })) }),
    input({ label: 'Term', help: 'It takes the place of a term of the same kind.', placeholder: 'go test ./... passes', value: text, focus: true })))
}

/** How an automation stands, one thing per line. @param {Automation} a @param {number} now @returns {{ mark: Mark, words: string, lines: string[] }} */
function repeats(a, now) {
  const status = a.running ? 'runs now' : a.status === 'done' ? 'stopped' : a.status
  const reason = plain(a.reason)
  const next = a.deferredByGoal ? 'It rests while the agent works on the goal.' : a.next ? (a.next.getTime() > now ? `Next run in ${span(Math.ceil((a.next.getTime() - now) / 1000) * 1000)}.` : 'The next run is due.') : a.status === 'active' && !a.running ? 'The next run comes once the conversation is idle.' : ''
  return { mark: a.running ? 'run' : a.status === 'active' ? 'ok' : a.status === 'paused' ? 'warn' : 'off', words: !reason ? status : reason.toLowerCase().startsWith(status) ? reason : `${status}: ${reason}`,
    lines: [`${capital(a.cadence)}, ${count(a.runs, 'run')}${a.times ? ` of ${number(a.times)}${a.budget ? ', then it pauses' : ''}` : ''}.`, [next, a.last ? `Last run ${ago(a.last, now)}.` : ''].filter(Boolean).join(' '), a.until ? `Until ${a.until}` : '', a.quiet ? 'A linked chat gets its final reply alone.' : ''].filter(Boolean) }
}

/** The goal in the column on the right, nothing while there is none. @param {Chat} chat @returns {import('../../core/dom.js').Child} */
export function goalBlock(chat) {
  const { read, now } = control(chat)
  effect(() => { read.states.value })
  const goal = () => now.value?.goal ?? null, repeated = () => now.value?.automations.filter((a) => a.status !== 'done') ?? []
  const shown = computed(() => { const g = goal(); return !!g && g.status !== 'cleared' })
  return [when(() => shown.value, () => block('Goal', h('button.link', { type: 'button', onclick: () => chat.show('goal', '') }, 'Open'), h('p.goal-text', () => goal()?.text ?? ''), h('p', st(() => { const g = goal(); return g ? stand(g, now.value?.wait ?? null)[0] : 'off' }, () => { const g = goal(); return g ? stand(g, now.value?.wait ?? null)[1] : '' })),
    meter(() => { const g = goal(); return [g ? g.turnsUsed / Math.max(1, g.maxTurns) : 0] }, () => { const g = goal(); return g ? `${number(g.turnsUsed)} of ${number(g.maxTurns)} turns used` : '' }, { small: true }), h('p.help.num', () => { const g = goal(); return g ? `${number(g.turnsUsed)} of ${count(g.maxTurns, 'turn')} used` : '' }))),
  when(() => repeated().length > 0, () => block('Repeats', h('button.link', { type: 'button', onclick: () => chat.show('goal', '') }, 'Open'), each(repeated, (a) => a.kind + a.created?.getTime(), (a) => h('p.clip', { title: () => a.value.prompt }, st(() => repeats(a.value, Date.now()).mark, () => capital(a.value.kind)), ' ', () => a.value.prompt))))]
}

/** The goals of the other conversations. @param {Chat} chat */
function others(chat) {
  const every = signal(false)
  const goals = load(() => { void chat.now.control.value?.revision; return AgentService.Goals({ profile: chat.profile, all: every.value }) }, { name: 'The goals of other conversations' })
  const rest = computed(() => (goals.value?.goals ?? []).filter((g) => g.sessionId !== chat.id))
  return [label('In other conversations'), h('label.row', toggle({ bare: true, label: 'Also those that ended', on: () => every.value, run: (on) => { every.value = on } }), 'Also those that ended'),
    show(goals, () => h('div', each(() => rest.value, (g) => g.sessionId, (g) => h('button.agent', { type: 'button', onclick: () => chat.open({ id: g.peek().sessionId, profile: chat.profile }) }, h('span.goal', st(() => stand(g.value, null)[0], () => stand(g.value, null)[1], { bare: true }), h('span.clip', () => g.value.text)), h('span.num.muted', () => `${g.value.turnsUsed} of ${g.value.maxTurns}`), h('span.clip.muted.does', () => g.value.sessionTitle || 'Untitled')),
      () => h('p.help', 'No other conversation has one.'))), { what: 'The goals of other conversations' })]
}

/** @param {Chat} chat */
function goals(chat) {
  const { read, now } = control(chat, EVERY)
  const again = () => read.reload()
  const c = changes(chat, again)
  /** The form that is open: goal, term, criterion or check. */
  const open = signal('')
  const over = () => { open.value = '' }
  const time = clock()
  const goal = computed(() => { const g = now.value?.goal; return g && g.status !== 'cleared' ? g : null })
  const add = (/** @type {string} */ kind) => when(() => open.value === kind, () => adding(chat, kind, over, again), () => h('div.row', button({ title: kind === 'term' ? 'Add a term' : kind === 'check' ? 'Add a check' : 'Add a criterion', run: () => { open.value = kind } }, { small: true, kind: 'ghost' })))
  const drop = (/** @type {string} */ what, /** @type {() => void} */ run, /** @type {Action<any, any>} */ action) => button({ title: 'Remove', run }, { small: true, kind: 'ghost', label: `Remove ${what}`, disabled: () => action.pending.value })
  const body = () => [
    when(() => open.value === 'goal', () => setting(chat, untrack(() => goal.value), over, again)),
    choose(() => (goal.value ? 'goal' : 'none'), (what) => (what === 'none'
      ? when(() => open.value !== 'goal', () => empty('No goal is set', 'With a goal, the agent goes on by itself, turn after turn, until it is reached, its checks pass, or its turns are used up.', button({ title: 'Set a goal', run: () => { open.value = 'goal' } }, { kind: 'go', focus: true })))
      : [
        h('p.goal-text', () => goal.value?.text ?? ''), h('p', st(() => (goal.value ? stand(goal.value, now.value?.wait ?? null)[0] : 'off'), () => (goal.value ? stand(goal.value, now.value?.wait ?? null)[1] : ''))),
        meter(() => [goal.value ? goal.value.turnsUsed / Math.max(1, goal.value.maxTurns) : 0], () => `${number(goal.value?.turnsUsed ?? 0)} of ${number(goal.value?.maxTurns ?? 0)} turns used`), h('p.help.num', () => `${number(goal.value?.turnsUsed ?? 0)} of ${count(goal.value?.maxTurns ?? 0, 'turn')} used`),
        () => { const g = goal.value; return g && (g.lastVerdict || g.lastReason) ? h('p.help', `Last verdict: ${VERDICTS[g.lastVerdict] ?? g.lastVerdict}. ${g.lastReason}`) : null },
        h('div.row.acts', { 'data-focus': true, tabindex: -1 },
          when(() => goal.value?.status === 'paused', () => button({ title: `Resume with ${count(untrack(() => goal.value?.maxTurns ?? 0), 'turn')}`, run: () => { c.resume.run() } }, { kind: 'go', small: true, action: c.resume })),
          when(() => goal.value?.status === 'active' && !!(now.value?.wait || goal.value.waiting), () => button({ title: 'Go on now', run: () => { c.unwait.run() } }, { small: true, action: c.unwait })),
          when(() => goal.value?.status === 'active', () => button({ title: 'Pause', run: () => { c.pause.run() } }, { small: true, action: c.pause })),
          when(() => open.value !== 'goal', () => button({ title: 'Set another goal', run: () => { open.value = 'goal' } }, { small: true, kind: 'ghost' })),
          button({ title: 'Clear it', run: () => { const g = goal.peek(); if (g) c.clear.run(g.text) } }, { small: true, kind: 'no', action: c.clear })),
        outcome(c.pause), outcome(c.resume), outcome(c.unwait), outcome(c.clear),
        label('Terms'), h('div', each(() => goal.value?.contract ?? [], (t) => t.title, (t) => h('div.line.goal-part', h('span.grow.whole', h('b', () => t.value.title), ' ', () => t.value.text), drop('the term', () => { c.dropTerm.run(t.peek().title) }, c.dropTerm)))), outcome(c.dropTerm), add('term'),
        label('Criteria'), h('div', each(() => (goal.value?.subgoals ?? []).map((text, i) => ({ text, i })), (x) => `${x.i} ${x.text}`, (x) => h('div.line.goal-part', h('span.grow.whole', () => `${x.value.i + 1}. ${x.value.text}`), drop('the criterion', () => { c.dropCriterion.run(x.peek().text, x.peek().i) }, c.dropCriterion)))), outcome(c.dropCriterion), outcome(c.noCriteria), add('criterion'),
        when(() => (goal.value?.subgoals.length ?? 0) > 1, () => h('div.row', button({ title: 'Remove every criterion', run: () => { c.noCriteria.run(goal.peek()?.subgoals.length ?? 0) } }, { small: true, kind: 'ghost', action: c.noCriteria }))),
        label('Checks'), h('div', each(() => (goal.value?.gates ?? []).map((g, i) => ({ g, i })), (x) => `${x.i} ${x.g.command}`, (x) => h('div.line.goal-part', h('div.grow', h('code.whole', () => x.value.g.command), h('p', st(() => checked(x.value.g)[0], () => checked(x.value.g)[1])), () => (x.value.g.frozen.length ? h('p.help', `Fails when one of these changes: ${x.value.g.frozen.join(', ')}`) : null)), drop('the check', () => { c.dropCheck.run(x.peek().g.command, x.peek().i) }, c.dropCheck)))), outcome(c.dropCheck), outcome(c.noChecks), add('check'),
        when(() => (goal.value?.gates.length ?? 0) > 1, () => h('div.row', button({ title: 'Remove every check', run: () => { c.noChecks.run(goal.peek()?.gates.length ?? 0) } }, { small: true, kind: 'ghost', action: c.noChecks }))),
      ])),
    when(() => (now.value?.automations.length ?? 0) > 0, () => [label('Repeats in this conversation'), h('div', each(() => now.value?.automations ?? [], (a) => a.kind + a.created?.getTime(), (a) => h('div.line', h('p.whole', h('b', () => capital(a.value.kind)), ' ', () => a.value.prompt), h('p', st(() => repeats(a.value, time.value).mark, () => repeats(a.value, time.value).words)), () => repeats(a.value, time.value).lines.map((l) => h('p.help', l)),
      h('div.row.acts', each(() => a.value.actions, (x) => x, (x) => button({ title: capital(x.peek()), run: () => { c.change.run(a.peek(), x.peek(), now.peek()?.revision ?? '').then((o) => { if (!worked(o)) again() }) } }, { small: true, kind: x.peek() === 'remove' ? 'no' : '', action: c.change })))))), outcome(c.change)]),
    others(chat),
  ]
  return h('div.pad.stack', choose(() => (chat.id ? 'has' : 'new'), (what) => (what === 'has' ? show(read, body, { what: 'The goal' }) : body())))
}

/** @type {import('../part.js').Panel} */
export const goalPanel = { title: 'Goal', about: 'loop heartbeat criteria checks verify repeat automation', view: goals }
