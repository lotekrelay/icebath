// Loops: conversations that go on by themselves. A loop sends its message again and again, and a heartbeat sends it once the conversation was
// quiet for a while.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { LoopsService } from '../gen/plugins_loops.js'
import { WorkspaceService } from '../gen/plugins_workspace.js'
import { RunnerService } from '../gen/runner.js'
import { SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { area, form, input, segments } from '../ui/fields.js'
import { number, span } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, code, empty, facts, iconButton, kv, note, outcome, show, st } from '../ui/parts.js'
import { conversation } from './fields.js'
import { runs } from './feed.js'
import { away, linesOf, markOf, openMade, runTime, switchLine, time, toConversation, typedSeconds, views, wordOf } from './parts.js'
import { opened } from './record.js'

/** @typedef {import('../gen/plugins_loops.js').Loop} Loop */
/** @typedef {import('../core/keys.js').Command} Command */

/** @param {Loop} l */
const keyOf = (l) => `${l.kind}:${l.session}`
/** What a loop is called: the conversation it is in. @param {Loop} l */
const nameOf = (l) => l.title || l.prompt.split('\n')[0] || l.session
const kinds = { loop: 'Loop', heartbeat: 'Heartbeat' }
/** @param {Loop} l */
const kindOf = (l) => kinds[/** @type {keyof typeof kinds} */ (l.kind)] ?? l.kind
/** @param {Loop} l @returns {[import('../ui/parts.js').Mark, string]} */
const standing = (l) => (l.running ? ['run', 'running'] : l.deferred ? ['warn', 'waits for the goal'] : [markOf(l.state), l.state === 'active' ? 'waiting' : wordOf(l.state)])
/** @param {Loop} l */
const rounds = (l) => (l.times ? `${number(l.runs)} of ${number(l.times)}` : number(l.runs))

/** @param {import('../shell/registry.js').Visit} visit */
export function loopsPage(visit) {
  const source = live(() => LoopsService.Watch({}), { name: 'The loops' })
  const all = () => source.value?.loops ?? []
  const add = (/** @type {Loop | null} */ from = null) => loopDialog({ from, all, done: (key) => openMade(visit, key) })
  const asked = visit.param('new')
  effect(() => { if (asked.value && source.value) untrack(() => { const session = asked.value; asked.value = ''; queueMicrotask(() => loopDialog({ from: null, all, session: session === '1' ? '' : session, done: (key) => openMade(visit, key) })) }) })
  return layout({
    head: pageHead({ title: 'Loops', about: 'Conversations that go on by themselves', actions: button({ title: 'New loop', key: 'n', run: () => add() }, { kind: 'go' }) }),
    main: views('Loops', visit, () => [
      { value: 'loops', title: 'Loops', count: () => all().filter((l) => l.state === 'active').length || null, view: () => list(source, visit, add) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ]),
  })
}

/** @param {import('../link/load.js').Source<import('../gen/plugins_loops.js').ListResponse>} source @param {import('../shell/registry.js').Visit} visit @param {(from?: Loop | null) => void} add */
function list(source, visit, add) {
  const told = (/** @type {import('../gen/plugins_loops.js').ChangeResponse} */ a) => did(a.message)
  const of = (/** @type {Loop} */ l) => ({ session: l.session, kind: l.kind })
  const pause = act('Pause it', (/** @type {Loop} */ l) => LoopsService.Pause(of(l)), told)
  const resume = act('Resume it', (/** @type {Loop} */ l) => LoopsService.Resume(of(l)), told)
  const stop = act('Stop it', (/** @type {Loop} */ l) => LoopsService.Stop(of(l)), told)
  const remove = act('Remove it', (/** @type {Loop} */ l) => LoopsService.Remove(of(l)), told, { confirm: (l) => ({ title: `Remove the ${l.kind} of ${nameOf(l)}?`, text: `${l.running ? 'The round that goes on now is stopped. ' : ''}The conversation stays with everything in it.`, yes: 'Remove', danger: true }) })
  const all = [pause, resume, stop, remove]
  /** @param {Loop} l @returns {Command[]} */
  const commands = (l) => {
    const can = (/** @type {string} */ a) => l.actions.includes(a)
    return [
      { title: 'Open the conversation', key: 'o', run: () => toConversation(l.session) },
      { title: 'Pause', key: 'p', when: () => can('pause'), run: () => { pause.run(l) } }, { title: 'Resume', key: 'p', when: () => can('resume'), run: () => { resume.run(l) } },
      { title: 'Stop', key: 'x', danger: true, when: () => can('stop'), run: () => { stop.run(l) } },
    ]
  }
  /** @param {Loop} l @returns {Command[]} */
  const more = (l) => {
    const can = (/** @type {string} */ a) => l.actions.includes(a)
    return [
      { title: 'Change', key: 'e', run: () => add(l) }, { title: 'Folders it may change', key: 'f', when: () => can('writable'), run: () => folders(l) }, { title: 'Remove', key: 'Delete', danger: true, when: () => can('remove'), run: () => { remove.run(l) } },
    ]
  }
  // The word a command line gives may be the conversation alone.
  const chosen = { get value() { const v = visit.item.value, now = source.value?.loops ?? []; return now.some((l) => keyOf(l) === v) ? v : now.filter((l) => l.session === v).map(keyOf)[0] ?? v }, set value(v) { visit.item.value = v } }
  return show(source, (now) => [
    () => (now().problem ? note('warn', now().problem) : null),
    browse({
      label: 'Loops', items: () => [...now().loops].sort((a, b) => order(a) - order(b)), key: keyOf, chosen, focus: true, commands: (l) => [...commands(l), ...more(l)],
      row: (l) => [h('b.clip', () => nameOf(l())), st(() => standing(l())[0], () => standing(l())[1]), h('span.muted.clip', () => `${kindOf(l())}, ${l().cadence}`), h('span.muted', () => (l().next ? away(() => l().next) : ''))],
      detail: (l) => [
        h('div.dh', h('div.row.apart', h('h2', () => nameOf(l()), ' ', st(() => standing(l())[0], () => standing(l())[1])), h('div.row', commandButtons(() => commands(l())), iconButton('more', 'More for this loop', (e) => menu(/** @type {Element} */ (e.currentTarget), () => more(untrack(l)))))), h('p.help', () => `${kindOf(l())}, ${l().cadence}`)),
        all.map(outcome),
        h('div.scroll', when(() => !!l().reason, () => h('div.why', note(untrack(l).state === 'done' ? '' : 'warn', h('strong', () => (l().state === 'done' ? 'It ended. ' : 'It is paused. ')), () => l().reason))),
          facts([['Next round', () => (l().next ? h('span', time(() => l().next)) : l().running ? 'One goes on now' : l().state === 'active' ? 'Once the conversation is quiet' : 'None')], ['Last round', () => (l().last ? h('span', time(() => l().last)) : 'None yet')], ['Rounds', () => rounds(l())], ['Ends when', () => l().until || (l().times ? (l().budget ? `It pauses after ${number(l().times)} rounds` : `After ${number(l().times)} rounds`) : 'You stop it')]]),
          h('section.part', h('div.label', 'What it sends'), () => code(l().prompt, { label: 'What it sends', class: 'answer' })),
          h('section.part', kv(() => [['Started', l().created ? runTime(/** @type {Date} */ (l().created)) : ''], ['Set by', l().setBy], ['Waits now', l().mode === 'paced' ? `${span(l().delaySeconds * 1000)}, longer while the answers stay the same` : ''], ['Says to a linked chat', l().quiet ? 'Only its last answer of a round' : ''], ['May change without asking', l().writable.join(', ')]]), described(l)),
          h('section.part', h('div.label', 'Its rounds'), history(l))),
      ],
      empty: () => empty('No conversation goes on by itself', 'A loop sends a message to a conversation again and again, such as "look at the build and fix what fails", until it is done or you stop it.', button({ title: 'New loop', run: () => add() }, { kind: 'go' })),
    })], { what: 'The loops' })
}

/** Those that run come first, then those that wait. @param {Loop} l */
const order = (l) => (l.running ? 0 : l.state === 'active' ? 1 : l.state === 'paused' ? 2 : 3)

/** What the server says about it in its own words. @param {() => Loop} l */
function described(l) {
  const status = load(() => { l(); return LoopsService.Status({ session: untrack(l).session, kind: untrack(l).kind }) }, { name: 'The state of the loop' })
  return show(status, (now) => h('p.help.pre', () => now().message), { loading: () => null, what: 'What the server says about it' })
}

/** @param {() => Loop} l */
function history(l) {
  const { kind, session } = untrack(l)
  // The record of a round is closed a moment after the round, which no stream tells.
  const list = load(() => { runs.value; l(); return RunnerService.Attempts({ source: kind, origin: session, kind: 'run', limit: 200 }) }, { name: 'The rounds', every: 5000 })
  return show(list, (now) => table({
    label: 'Its rounds', items: () => now().attempts, key: (a) => a.id, open: opened,
    columns: [
      { title: 'When', width: '180px', cell: (a) => () => { const at = a().started ?? a().claimed; return at ? runTime(at) : '' } }, { title: 'How it went', width: '140px', cell: (a) => st(() => markOf(a().status), () => wordOf(a().status)) },
      { title: 'About it', class: 'desc', cell: (a) => () => a().error }, { title: 'Took', right: true, wide: true, cell: (a) => () => (a().started && a().finished ? span(/** @type {Date} */ (a().finished).getTime() - /** @type {Date} */ (a().started).getTime()) : '') },
    ],
    empty: () => h('p.help.none', 'It has had no round yet.'),
  }), { what: 'The rounds' })
}

/** The folders its rounds may change. Everything else about it stays. @param {Loop} l */
function folders(l) {
  const text = signal(l.writable.join('\n'))
  const save = act('Change the folders', () => LoopsService.SetWritable({ session: l.session, kind: l.kind, writable: linesOf(text.peek()) }), (a) => did(a.message))
  dialog('Folders it may change without asking', (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, run: async () => { const o = await save.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } },
    area({ label: 'Folders', value: text, rows: 4, focus: true, help: 'One on each line, as whole paths, besides the folder of the conversation. Empty follows the settings.' }))))
}

/**
 * @param {{ from: Loop | null, all: () => Loop[], session?: string, done: (key: string) => void }} o from is the one that is changed. The server replaces it, so its
 *   rounds are counted anew.
 */
function loopDialog({ from, all, session: given = '', done }) {
  const kind = signal(from?.kind ?? 'loop'), session = signal(from?.session ?? given), prompt = signal(from?.prompt ?? '')
  const every = signal(from && from.mode !== 'paced' ? typedSeconds(from.intervalSeconds) : from ? '' : '10m'), paced = signal(from?.mode === 'paced')
  const times = signal(from?.times && !from.budget ? String(from.times) : ''), until = signal(from?.until ?? ''), writable = signal((from?.writable ?? []).join('\n')), later = signal(false), forever = signal(!!from && from.kind === 'loop' && !from.times)
  let made = ''
  const where = act('Find the folder', () => WorkspaceService.Where({ scope: {} }), (a) => ({ ...did(), subject: a.folder }))
  const create = act('Start a conversation', (/** @type {string} */ directory) => SessionService.Create({ directory, title: prompt.peek().trim().split('\n')[0].slice(0, 60) }), (a) => { made = a.session?.id ?? ''; return made ? did() : failed('') })
  const setLoop = act('Start the loop', () => LoopsService.SetLoop({ session: session.peek() || made, every: paced.peek() ? '' : every.peek().trim(), prompt: prompt.peek(), times: Number(times.peek()) || 0, until: until.peek().trim(), writable: linesOf(writable.peek()), later: later.peek(), forever: forever.peek() }), (a) => did(a.message))
  const setBeat = act('Start the heartbeat', () => LoopsService.SetHeartbeat({ session: session.peek() || made, every: every.peek().trim(), prompt: prompt.peek(), writable: linesOf(writable.peek()) }), (a) => did(a.message))
  const save = () => (kind.value === 'loop' ? setLoop : setBeat)
  const there = () => all().find((l) => l.session === session.value && l.kind === kind.value && l.state !== 'done' && l !== from && session.value !== '')
  const whole = () => (/^\d*$/.test(times.value.trim()) ? '' : 'Give a whole number.')
  // Both forms are one: the fields stay while the kind changes.
  const both = /** @type {any} */ ({ pending: { get value() { return setLoop.pending.value || setBeat.pending.value || create.pending.value || where.pending.value }, peek: () => setLoop.pending.peek() || setBeat.pending.peek() || create.pending.peek() || where.pending.peek() },
    outcome: { get value() { return create.outcome.value?.tone === 'bad' ? create.outcome.value : where.outcome.value?.tone === 'bad' ? where.outcome.value : save().outcome.value }, peek: () => save().outcome.peek() }, clear() { create.clear(); where.clear(); setLoop.clear(); setBeat.clear() } })
  dialog(from ? `Change the ${from.kind}` : 'New loop', (close) => h('div.confirm', form({
    action: both, submit: from ? 'Replace it' : 'Start it', cancel: close, ready: () => !!prompt.value.trim() && (kind.value === 'loop' && paced.value || !!every.value.trim()) && !whole(),
    run: async () => {
      both.clear()
      if (!session.peek() && !made) {
        const folder = await where.run()
        if (folder.tone === 'bad' || (await create.run(folder.subject)).tone === 'bad') return
      }
      const action = untrack(save), o = await action.run()
      if (o.tone === 'bad') return
      const key = `${kind.peek()}:${session.peek() || made}`
      close()
      tell({ tone: o.tone, said: o.said })
      done(key)
    },
  },
  from ? note('', 'What is there now is replaced, and its rounds are counted anew.') : h('div.f', h('div.flabel', 'What it is'), segments({ label: 'What it is', value: kind, options: [{ value: 'loop', title: 'A loop' }, { value: 'heartbeat', title: 'A heartbeat' }] }),
    h('p.help', () => (kind.value === 'loop' ? 'It sends the message again and again.' : 'It sends the message each time the conversation was quiet for a while.'))),
  from ? null : conversation({ label: 'Conversation', value: session, fresh: 'A new conversation' }),
  () => (there() ? note('warn', `This conversation has a ${kind.value} already. It is replaced.`) : null),
  area({ label: 'What it sends', value: prompt, rows: 4, focus: true, placeholder: 'Look at the build and fix what fails.' }),
  when(() => kind.value === 'loop', () => switchLine('It finds its own pace', 'It waits longer while its answers stay the same.', () => paced.value, (on) => { paced.value = on })),
  when(() => kind.value !== 'loop' || !paced.value, () => input({ label: 'How often', value: every, placeholder: '10m', help: () => (kind.value === 'loop' ? 'The time between two rounds, such as 5m or 1h.' : 'How long the conversation is quiet first, such as 10m.') })),
  when(() => kind.value === 'loop', () => h('details', { open: untrack(() => !!(times.value || until.value || forever.value)) }, h('summary', 'When it ends'), h('div.inner',
    input({ label: 'It ends when', value: until, placeholder: 'every test passes', help: 'In plain words. It is checked after each round.' }),
    input({ label: 'Rounds', value: times, inputmode: 'numeric', placeholder: 'As the settings say', error: whole }),
    switchLine('No limit', 'It goes on until it ends by itself or you stop it.', () => forever.value, (on) => { forever.value = on }), switchLine('Wait before the first round', 'Off starts as soon as the conversation is quiet.', () => later.value, (on) => { later.value = on })))),
  h('details', { open: untrack(() => !!writable.value) }, h('summary', 'Folders it may change without asking'), h('div.inner', area({ label: 'Folders', value: writable, rows: 2, help: 'One on each line, as whole paths, besides the folder of the conversation.' }))))))
}
