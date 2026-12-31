// The background processes of the conversation: what runs, what it writes as it writes it, and typing into it.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { ProcessService } from '../../gen/terminal.js'
import { act } from '../../link/act.js'
import { listed, live } from '../../link/live.js'
import { did, failed, note } from '../../link/outcome.js'
import { form, input, toggle } from '../../ui/fields.js'
import { number, span } from '../../ui/format.js'
import { clock } from '../../core/settled.js'
import { button, cmdline, empty, kv, outcome, show, st } from '../../ui/parts.js'
import { output } from '../log/ansi.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/terminal.js').Process} Process */

/** The most of a process's output the page holds. The server keeps the rest for as long as it keeps the process. */
const MOST = 400_000
/** The most lines that are drawn, the newest ones, and how often they are drawn at most, since a process can write without end. */
const LINES = 2000, PACE = 200

/** What became of a process that ended. @param {Process} p @returns {[mark: import('../../ui/parts.js').Mark, words: string]} */
export function fate(p) {
  if (p.status === 'running') return ['run', 'running']
  if (p.completionReason === 'killed') return ['off', 'stopped']
  if (p.completionReason === 'lost') return ['warn', 'lost']
  if (p.completionReason === 'failed_start') return ['fail', 'did not start']
  if (!p.hasExitCode) return ['done', 'ended']
  return p.exitCode ? ['fail', `ended with ${p.exitCode}`] : ['done', 'ended well']
}

/** What it writes, from its oldest line that is kept. @param {Chat} chat @param {string} id */
function writes(chat, id) {
  const source = live(() => ProcessService.Follow({ id, profile: chat.profile }), {
    start: () => ({ text: '', offset: 0, cut: false, over: '' }),
    take: (was, e) => {
      const text = (was.text + (e.output ?? '')).slice(-MOST)
      return { text, offset: e.offset, cut: was.cut || e.truncated || was.text.length + (e.output?.length ?? 0) > MOST, over: e.closed ? 'It ended.' : e.hidden ? 'The agent asked not to show it any more. It goes on.' : '' }
    },
    resume: (was) => ({ offset: was.offset }), complete: (was) => !!was.over, name: 'The output of the process',
  })
  const text = signal('')
  /** @type {any} */
  let due = 0
  effect(() => { void source.value; if (!due) due = setTimeout(() => { due = 0; text.value = untrack(() => source.value?.text ?? '') }, untrack(() => text.value) ? PACE : 0) })
  onCleanup(() => clearTimeout(due))
  const lines = computed(() => text.value.split('\n'))
  /** @type {HTMLElement} */
  let el
  let down = true
  // It follows what is written while the last line is on screen.
  effect(() => { lines.value; if (down) queueMicrotask(() => { if (el) el.scrollTop = el.scrollHeight }) })
  return [show(source, (now) => [() => (now().cut || lines.value.length > LINES ? h('p.help', 'Older output is left out here.') : null),
    h('pre.code.tty', { ref: (/** @type {any} */ x) => { el = x }, tabindex: 0, 'aria-label': 'What it writes', onscroll: () => { down = el.scrollTop + el.clientHeight >= el.scrollHeight - 4 } }, () => (text.value ? output(lines.value.slice(-LINES)) : 'Nothing yet.')),
    () => (now().over ? h('p.help', now().over) : null)], { what: 'The output of the process', loading: () => h('p.help', 'Nothing yet.') })]
}

/** @param {Chat} chat */
function processes(chat) {
  const source = live(() => (chat.id ? ProcessService.Watch({ sessionId: chat.id, profile: chat.profile }) : null), {
    ...listed({ mark: (/** @type {import('../../gen/terminal.js').WatchResponse} */ m) => m.listed === true, item: (m) => /** @type {Process | null} */ (m.started ?? m.ended ?? m.moved), id: (p) => p.id, gone: (m) => m.removed?.id }), name: 'The processes',
  })
  const kill = act('Stop the process', (/** @type {string} */ id) => ProcessService.Kill({ id, profile: chat.profile }), (a) => (a.status === 'killed' ? did() : a.status === 'already_exited' ? note('It had ended already.') : failed(a.error)))
  const all = act('Stop every process', () => ProcessService.Stop({ sessionId: chat.id, profile: chat.profile }), (a) => note(a.killed ? `${number(a.killed)} ${a.killed === 1 ? 'process was' : 'processes were'} stopped.` : 'None was running.'), {
    confirm: () => ({ title: 'Stop every process?', text: 'It stops what this conversation and its subagents run in the background.', yes: 'Stop them', danger: true }) })
  const now = clock(1000)
  /** When each was told of, so its time goes on between two messages. @type {WeakMap<Process, number>} */
  const told = new WeakMap()
  const since = (/** @type {Process} */ p) => { if (!told.has(p)) told.set(p, Date.now()); return p.status === 'running' ? p.uptimeSeconds * 1000 + Math.max(0, now.value - (told.get(p) ?? 0)) : p.uptimeSeconds * 1000 }
  const open = { get value() { return chat.about.value }, set value(v) { chat.about.value = v } }
  const rows = computed(() => [...(source.value?.values() ?? [])].sort((a, b) => Number(b.status === 'running') - Number(a.status === 'running') || a.uptimeSeconds - b.uptimeSeconds))
  return h('div.pad.stack', show(source, () => [
    when(() => rows.value.some((p) => p.status === 'running'), () => h('div.row.apart', h('span.muted', () => `${rows.value.filter((p) => p.status === 'running').length} running`), button({ title: 'Stop all', run: () => { all.run() } }, { small: true, kind: 'no', action: all }))),
    outcome(all), outcome(kill),
    h('div.procs', { 'data-focus': true }, each(() => rows.value, (p) => p.id, (p) => h('section.proc', { class: { open: () => open.value === p.value.id } },
      h('button.proc-line', { type: 'button', 'aria-expanded': () => String(open.value === p.value.id), onclick: () => { open.value = untrack(() => open.value) === p.peek().id ? '' : p.peek().id } }, h('code.clip', () => p.value.command.split('\n')[0]), st(() => fate(p.value)[0], () => fate(p.value)[1]), h('span.num.muted', () => span(since(p.value)))),
      choose(() => open.value === p.value.id, (on) => (on ? detail(chat, p, kill) : null))), () => empty('Nothing runs in the background', 'What the agent starts and leaves running shows here, with what it writes.')))], { what: 'The processes', idle: () => empty('Nothing runs in the background', 'The conversation has not started.') }))
}

/** @param {Chat} chat @param {{ readonly value: Process, peek(): Process }} p @param {import('../../link/act.js').Action<[string], undefined>} kill */
function detail(chat, p, kill) {
  const { id } = p.peek()
  const text = signal(''), enter = signal(true)
  const type = act('Type into the process', (/** @type {boolean} */ end) => ProcessService.Input({ id, profile: chat.profile, text: end ? '' : text.peek(), enter: !end && enter.peek(), end }), (a) => { if (a.status !== 'ok') return failed(a.error || 'It had ended already.'); text.value = ''; return did() })
  return h('div.proc-in', cmdline(() => p.value.command), kv(() => [['In', p.value.cwd], ['Number', p.value.pid ? String(p.value.pid) : ''], ['Ended', p.value.status === 'running' ? '' : `${span(p.value.sinceExitSeconds * 1000)} ago`]]), writes(chat, id),
    when(() => p.value.status === 'running', () => [
      when(() => p.value.interactive, () => form({ action: type, submit: 'Type it', run: () => { type.run(false) } }, input({ label: 'Type into it', value: text, mono: true }), h('div.row.apart', h('span.help', 'Press Enter after it'), toggle({ label: 'Press Enter after it', on: () => enter.value, run: (on) => { enter.value = on }, bare: true })))),
      h('div.row.acts', button({ title: 'Stop it', run: () => { kill.run(id) } }, { kind: 'no', action: kill }), when(() => p.value.interactive, () => button({ title: 'End its input', run: () => { type.run(true) } }, { kind: 'ghost', action: type })))]))
}

/** @type {import('../part.js').Panel} */
export const processesPanel = { title: 'Processes', wide: true, about: 'background commands output', view: processes }
