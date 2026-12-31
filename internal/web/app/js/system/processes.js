// The processes the agent's commands started and that still run, or ended a short while ago: what each says, a way to type into it, to stop it,
// and the conversation it belongs to.

import { h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ProcessService } from '../gen/terminal.js'
import { act } from '../link/act.js'
import { live, listed } from '../link/live.js'
import { did, failed, note as nothing } from '../link/outcome.js'
import { ongoing } from '../link/sessions.js'
import { clock } from '../core/settled.js'
import { openChat } from '../shell/nav.js'
import { search, segments } from '../ui/fields.js'
import { number, span } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { button, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { oneLine, reveal } from './common.js'

/** @typedef {import('../gen/terminal.js').Process} Process */
/** The end of an output the page keeps, in characters. */
const KEEP = 400_000

/** What a terminal would show of a line that was written over: its last state. @param {string} text */
const settledLines = (text) => text.replace(/\r+\n/g, '\n').split('\n').map((l) => (l.includes('\r') ? l.split('\r').filter(Boolean).at(-1) ?? '' : l)).join('\n')

/** @param {Process} p */
const runs = (p) => p.status === 'running'
/** How a process ended, with its mark. A process somebody stopped did not fail. @param {Process} p @returns {[import('./common.js').Mark, string]} */
export function ending(p) {
  if (runs(p)) return ['run', 'running']
  switch (p.completionReason) {
    case 'killed': return ['off', 'stopped']
    case 'lost': return ['warn', 'lost']
    case 'failed_start': return ['fail', 'did not start']
  }
  return p.hasExitCode && p.exitCode ? ['fail', `ended with ${p.exitCode}`] : ['done', 'ended']
}
/** The name of a conversation, as far as this window knows it. @param {string} session */
const talk = (session) => { const s = ongoing.value?.sessions.find((x) => x.sessionId === session); return s?.title || s?.preview || session }

/** @param {import('../shell/registry.js').Visit} visit */
export function processesPart(visit) {
  const all = live(() => ProcessService.Watch({}), { ...listed({ mark: (m) => m.listed === true, item: (m) => m.started ?? m.moved ?? m.ended ?? m.hidden, id: (p) => p.id, gone: (m) => m.removed?.id }), name: 'The processes' })
  const which = signal(''), query = signal('')
  const items = computed(() => { const q = query.value.trim().toLowerCase(); return [...(all.value?.values() ?? [])].reverse().sort((a, b) => Number(runs(b)) - Number(runs(a))).filter((p) => (!which.value || (which.value === 'running') === runs(p)) && (!q || `${p.command} ${p.id} ${p.cwd} ${talk(p.sessionId)}`.toLowerCase().includes(q))) })
  const stop = act('Stop the process', (/** @type {Process} */ p) => ProcessService.Kill({ id: p.id }), (a) => (a.status === 'killed' ? did('It is stopped.') : a.status === 'already_exited' ? nothing(a.error || 'It had ended already.') : failed(a.error)), {
    confirm: (p) => ({ title: 'Stop this process?', text: 'It ends at once, with everything it started.', yes: 'Stop it', danger: true, body: () => h('pre.sys-command', reveal(p.command)) }) })
  const mates = (/** @type {Process} */ p) => [...(all.peek()?.values() ?? [])].filter((x) => runs(x) && x.sessionId === p.sessionId)
  const stopAll = act('Stop the processes of the conversation', (/** @type {Process} */ p) => ProcessService.Stop({ sessionId: p.sessionId }), (a) => (a.killed ? did(`${number(a.killed)} ${a.killed === 1 ? 'process is' : 'processes are'} stopped.`) : nothing('Nothing ran any more.')), {
    confirm: (p) => ({ title: p.sessionId ? 'Stop everything this conversation runs?' : 'Stop everything that belongs to no conversation?', text: p.sessionId ? 'With the processes of the conversations it continues and of its subagents.' : '', yes: 'Stop them', danger: true, body: () => h('ul.sys-plain', mates(p).map((x) => h('li', h('code', oneLine(x.command))))) }) })
  const commands = (/** @type {Process} */ p) => [
    { title: 'Stop', key: 'x', danger: true, when: () => runs(p), run: () => { stop.run(p) } },
    { title: p.sessionId ? 'Stop all of the conversation' : 'Stop all of these', key: 'X', danger: true, when: () => runs(p) && mates(p).length > 1, run: () => { stopAll.run(p) } },
    { title: 'Open the conversation', key: 'o', when: () => !!p.sessionId, run: () => { openChat({ session: p.sessionId, profile: p.profile }) } },
  ]
  return [
    h('div.set-h', segments({ label: 'Which processes', value: which, options: () => [{ value: '', title: 'All' }, { value: 'running', title: 'Running', count: () => [...(all.value?.values() ?? [])].filter(runs).length || null }, { value: 'ended', title: 'Ended' }] }), h('span.grow'), search({ value: query, label: 'Filter the processes' })),
    h('div.sys-fill', show(all, () => browse({
      label: 'Processes', items: () => items.value, key: (p) => p.id, chosen: visit.param('process'), focus: true, commands,
      row: (p) => [h('b.clip', () => oneLine(p().command)), st(() => ending(p())[0], () => ending(p())[1]), h('span.muted.clip', () => (p().sessionId ? talk(p().sessionId) : 'no conversation')), h('span.muted.num', lasting(p))],
      detail: (p) => detail(p, { commands, stop, stopAll }),
      empty: () => (query.value || which.value ? empty('No process fits', null, button({ title: 'Show all of them', run: () => { query.value = ''; which.value = '' } })) : empty('The agent runs nothing in the background', 'A command it starts and leaves running, such as a development server, shows here with what it says.', button({ title: 'Open a conversation', run: () => { openChat({}) } }))),
    }), { what: 'The processes' })),
  ]
}

/** How long a process has run, moving on by itself. @param {() => Process} p */
function lasting(p) {
  const now = clock(1000)
  /** @type {{ id: string, seconds: number, at: number }} */
  let from = { id: '', seconds: -1, at: 0 }
  return () => {
    const one = p()
    if (from.id !== one.id || from.seconds !== one.uptimeSeconds) from = { id: one.id, seconds: one.uptimeSeconds, at: Date.now() }
    return span((one.uptimeSeconds * 1000) + (runs(one) ? Math.max(0, now.value - from.at) : 0))
  }
}

/** @param {() => Process} p @param {{ commands: (p: Process) => import('../core/keys.js').Command[], stop: import('../link/act.js').Action<any, any>, stopAll: import('../link/act.js').Action<any, any> }} o */
function detail(p, { commands, stop, stopAll }) {
  const { id } = untrack(p), find = signal('')
  const out = live(() => ProcessService.Follow({ id }), {
    name: 'What the process says', start: () => ({ text: '', offset: 0, cut: false, hidden: false, over: false }),
    take: (held, m) => { const text = held.text + (m.output ?? ''); return { text: text.length > KEEP ? text.slice(-KEEP) : text, offset: m.offset, cut: held.cut || m.truncated || text.length > KEEP, hidden: !!m.hidden, over: !!m.closed } },
    resume: (held) => ({ offset: held.offset }), complete: (held) => held.over || held.hidden,
  })
  const text = computed(() => { const q = find.value.trim().toLowerCase(), all = settledLines(out.value?.text ?? ''); return q ? all.split('\n').filter((l) => l.toLowerCase().includes(q)).join('\n') : all })
  /** @type {HTMLElement} */
  let box
  let end = true
  effect(() => { text.value; if (end) queueMicrotask(() => { if (box) box.scrollTop = box.scrollHeight }) })
  const words = signal('')
  const type = act('Type into the process', (/** @type {boolean} */ last) => ProcessService.Input({ id, text: words.peek(), enter: !last, end: last }), (a) => {
    if (a.status !== 'ok') return failed(a.error || (a.status === 'already_exited' ? 'It has ended.' : 'The process did not take it.'))
    words.value = ''
    return did()
  })
  return h('div.sys-process',
    h('div.dh', h('pre.sys-command', { tabindex: 0, 'aria-label': 'The command' }, () => reveal(p().command)), h('p.help', st(() => ending(p())[0], () => ending(p())[1]))),
    commandButtons(() => commands(p())), outcome(stop), outcome(stopAll),
    facts([['Conversation', () => (p().sessionId ? talk(p().sessionId) : 'none')], [runs(untrack(p)) ? 'Runs for' : 'Ran for', lasting(p)], ['Folder', h('code', () => p().cwd || 'not said')], ['Process', () => (p().pid ? String(p().pid) : 'none')], ['ID', h('code', id)]]),
    h('div.set-h.flat', h('b', 'What it says'), h('span.grow'), h('input.in.sys-find', { type: 'text', value: find, 'aria-label': 'Only lines with', placeholder: 'Only lines with', spellcheck: false, autocomplete: 'off', oninput: (/** @type {any} */ e) => { find.value = e.target.value } })),
    when(() => !!out.value?.cut, () => note('', 'The beginning is no longer kept.')),
    h('div.sys-out', { ref: (/** @type {any} */ el) => { box = el }, tabindex: 0, role: 'log', 'aria-label': 'Output', onscroll: () => { end = box.scrollHeight - box.scrollTop - box.clientHeight < 30 } },
      show(out, () => [h('pre', () => reveal(text.value)), when(() => !text.value, () => h('p.help', () => (find.value ? 'No line has these words.' : runs(p()) ? 'It has said nothing yet.' : 'It said nothing.')))], { what: 'What the process says' })),
    when(() => !!out.value?.hidden, () => h('div.pad.row', h('span.help', 'The agent asked to stop showing this. The process goes on.'), button({ title: 'Show it again', run: () => out.reload() }, { small: true }))),
    when(() => runs(p()) && p().interactive, () => h('form.sys-input', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); type.run(false) } },
      h('span.ice', { 'aria-hidden': 'true' }, '>'), h('input.in', { type: 'text', value: words, 'aria-label': 'Type into the process', placeholder: 'Type into the process, Enter sends the line', spellcheck: false, autocomplete: 'off', oninput: (/** @type {any} */ e) => { words.value = e.target.value } }),
      button({ title: 'Send', run: () => {} }, { type: 'submit', small: true, action: type }), button({ title: 'End its input', run: () => { type.run(true) } }, { small: true, kind: 'ghost', action: type }))), outcome(type))
}
