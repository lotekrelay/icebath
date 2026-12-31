// The shell hooks: commands that run when something happens in the agent's work.

import { choose, h, when } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { Approval, HooksService } from '../../gen/plugins_hooks.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did, failed, partly } from '../../link/outcome.js'
import { area, errorOf, form, input, select, toggle } from '../../ui/fields.js'
import { moment, number } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, code, empty, facts, label, note, outcome, show, st } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { tied } from '../tied.js'
import { ending, markOf, matcher, output, record, results, tested, titleOf, went } from './shared.js'

/** @typedef {import('../../gen/plugins_hooks.js').Hook} Hook */
/** @typedef {import('../../gen/plugins_hooks.js').ChangeResponse} Changed */
/** @typedef {import('./shared.js').Listing} Listing */
/** @typedef {Hook & { key: string }} Row */

/** How a change went. An approval that only lasts until the server restarts is said. @param {Changed} a */
export const changed = (a) => (a.unsaved ? partly(a.said, { detail: 'The approval could not be written down, so it holds until the server restarts.' }) : did(a.said))

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function shell(visit, list) {
  // Two hooks may be the same command on the same event, for other tools.
  const rows = computed(() => { const seen = new Map(); return (list.value?.hooks ?? []).map((/** @type {Hook} */ x) => { const at = `${x.event} ${x.command}`, n = (seen.get(at) ?? 0) + 1; seen.set(at, n); return /** @type {Row} */ ({ ...x, key: n > 1 ? `${at} ${n}` : at }) }) })
  const now = () => /** @type {Listing} */ (list.value)
  const allow = act('Approve the hook', (/** @type {Hook} */ x) => HooksService.Allow({ event: x.event, command: x.command }), changed, {
    confirm: (/** @type {Hook} */ x) => ({ title: 'Let this command run?', text: `It runs on the server's computer with its permissions, without asking, each time: ${titleOf(now(), x.event)}.`, yes: 'Approve it', danger: true, body: () => [code(x.command, { label: 'Command' }), x.changed ? h('p.help', `Its script changed since you approved it${x.changedWas ? `: it was from ${moment(x.changedWas)}` : ''}${x.changedNow ? ` and is now from ${moment(x.changedNow)}` : ''}.`) : null] }) })
  const revoke = act('Take the approval back', (/** @type {Hook} */ x) => HooksService.Revoke({ event: x.event, command: x.command }), (a) => (a.runs ? partly(a.said, { detail: 'It still runs, because hooks are approved automatically.' }) : did(a.said)))
  const remove = act('Remove the hook', (/** @type {Hook} */ x) => HooksService.Remove({ event: x.event, command: x.command }), (a) => did(a.said), { confirm: (/** @type {Hook} */ x) => ({ title: 'Remove this hook?', text: `It no longer runs on ${titleOf(now(), x.event)}. The files it uses stay.`, yes: 'Remove', danger: true, body: () => code(x.command, { label: 'Command' }) }) })
  const at = (/** @type {Hook} */ x) => `${x.event} ${x.command}`, told = tied([[allow, at], [revoke, at], [remove, at]])
  const edit = (/** @type {Hook | undefined} */ x) => editHook({ now, hook: x, done: (event, command) => { const key = `${event} ${command}`; visit.go(key); onto(() => rows.peek().some((r) => r.key === key)) } })
  const commands = (/** @type {Row} */ x) => [
    { title: 'Test', key: 't', run: () => testHook({ now, event: x.event, command: x.command, tool: x.tool }) },
    { title: 'Change', key: 'e', run: () => edit(x) },
    x.approval === Approval.ALLOWED ? { title: 'Take the approval back', run: () => { revoke.run(x) } } : { title: 'Approve', key: 'y', run: () => { allow.run(x) } },
    { title: 'Remove', key: 'Delete', danger: true, run: () => { remove.run(x) } },
  ]
  return { edit, view: () => show(list, () => h('div.w-fill',
    when(() => now().ignored.length > 0, () => h('div.pad', note('warn', 'These settings hold hooks that never run: ', () => now().ignored.join(', '), '.'))),
    browse({
      label: 'Hooks', items: () => rows.value, key: (x) => x.key, chosen: visit.item, focus: true, need: (x) => x.pending, commands,
      row: (x) => [h('b.clip', () => x().command), st(() => markOf(x()), () => (x().unrunnable ? 'cannot start' : x().state)), h('span.muted.clip', () => titleOf(now(), x().event))],
      detail: (x) => [
        h('div.dh', h('div.row', h('h2.command', () => x().command), st(() => markOf(x()), () => x().state)), h('p.help', () => now().described.find((p) => p.name === x().event)?.about), commandButtons(() => commands(x()))),
        told.shown(at(x())),
        when(() => x().unrunnable, () => h('div.pad', note('warn', () => x().unrunnable))),
        when(() => x().pending, () => h('div.pad', note('need', 'It does not run until you approve it.'))),
        when(() => x().changed, () => h('div.pad', note('warn', 'Its script changed since you approved it. It still runs. Approve it again once you have looked at it.'))),
        when(() => x().unfired, () => h('div.pad', note('warn', 'Nothing in this icebath sends this event, so the hook never runs.'))),
        when(() => x().last?.failure && x().last?.outcome !== 'ok', () => h('div.pad', note('warn', () => x().last?.failure))),
        () => facts([['Event', `${titleOf(now(), x().event)} (${x().event})`], ...(x().tool ? [/** @type {[string, any]} */ (['For', x().matcherWords])] : []), ['May take', `${number(x().timeout)} seconds`], ...(x().blocking ? [/** @type {[string, any]} */ (['When it fails', x().failClosed ? 'the call is blocked' : 'the call goes on'])] : []),
          ['Approved', x().approvedAt ? moment(x().approvedAt) : x().unasked ? 'automatically' : x().allowed ? 'yes' : 'no'], ...record(x().last)]),
        choose(() => x().event, (event) => about(now, event)),
      ],
      empty: () => empty('No hook yet', 'A hook is a command of yours that runs when something happens, such as before a tool runs. It can also say no.', button({ title: 'Add a hook', run: () => edit(undefined) }, { kind: 'go' })),
    })), { what: 'The hooks' }) }
}

/** What an event sends and what a hook can answer. @param {() => Listing} now @param {string} event */
export const about = (now, event) => {
  const p = now().described.find((x) => x.name === event)
  return p ? h('div.pad.stack', label('What the event is'), p.sites.map((s) => h('p.help', h('b', s.by), `, ${s.when}`)),
    p.example ? h('details', h('summary', 'What the hook gets'), code(p.example, { label: 'What the hook gets' })) : null,
    p.answers.length ? h('details', h('summary', 'What the hook can answer'), p.answers.map((a) => code(a, { label: 'An answer' }))) : h('p.help', 'A hook hears of it and cannot answer.')) : null
}

/** Adds a hook, or changes one. @param {{ now: () => Listing, hook?: Hook, done: (event: string, command: string) => void }} o */
function editHook({ now, hook, done }) {
  const event = signal(hook?.event ?? now().events[0] ?? ''), command = signal(hook?.command ?? ''), tools = signal(hook?.matcher ?? ''), wait = signal(hook ? String(hook.timeout) : ''), block = signal(hook?.failClosed ?? false), approve = signal(false)
  const point = () => now().described.find((p) => p.name === event.value)
  const say = (/** @type {Changed} */ a) => changed(a)
  const seconds = () => Number(wait.peek()) || 0
  const save = hook ? act('Change the hook', () => {
    const fields = [command.peek().trim() !== hook.command && 'command', tools.peek().trim() !== hook.matcher && 'matcher', seconds() !== hook.timeout && 'timeout', block.peek() !== hook.failClosed && 'fail_closed'].filter((x) => typeof x === 'string')
    return HooksService.Edit({ event: hook.event, command: hook.command, fields, to: command.peek().trim(), matcher: tools.peek().trim(), timeout: seconds(), failClosed: block.peek(), eventTo: event.peek() === hook.event ? '' : event.peek() })
  }, say) : act('Add the hook', () => HooksService.Add({ event: event.peek(), command: command.peek().trim(), matcher: point()?.tool ? tools.peek().trim() : '', timeout: seconds(), failClosed: block.peek(), allow: approve.peek() }), say)
  dialog(hook ? 'Change the hook' : 'Add a hook', (close) => h('div.confirm', form({
    action: save, submit: hook ? 'Save it' : 'Add it', cancel: close, ready: () => !!command.value.trim() && !!event.value,
    run: async () => { if ((await save.run()).tone !== 'bad') { close(); done(event.peek(), command.peek().trim()) } },
  },
  select({ label: 'When it runs', value: event, focus: !hook, options: () => now().described.filter((p) => p.shell).map((p) => ({ value: p.name, title: p.title, group: p.group })), help: () => point()?.about }),
  when(() => point() && !point()?.sites.length, () => note('warn', 'Nothing in this icebath sends this event.')),
  input({ label: 'Command', value: command, focus: !!hook, error: errorOf(save, 'command'), help: 'It runs on the server\'s computer. The event comes to it as JSON on its standard input.' }),
  when(() => point()?.tool, () => matcher({ value: tools, event: () => event.value })),
  input({ label: 'Seconds it may take', value: wait, inputmode: 'numeric', placeholder: 'the usual time' }),
  when(() => point()?.blocking, () => h('div.row', toggle({ label: 'Block when it fails', bare: true, on: () => block.value, run: (to) => { block.value = to } }), h('span', 'Block what it guards when the command fails or runs out of time'))),
  hook ? h('p.help', 'A changed command has to be approved again.') : h('div.row', toggle({ label: 'Approve it now', bare: true, on: () => approve.value, run: (to) => { approve.value = to } }), h('span', () => (approve.value ? 'Approved: the command above runs without asking each time' : 'Approve it now, so it runs without asking')))),
  () => choose(() => event.value, (e) => about(now, e))))
}

/** Runs the hooks of an event on a sample. It shows how each ended and all it wrote. @param {{ now: () => Listing, event: string, command?: string, tool?: boolean }} o */
export function testHook({ now, event: on, command = '', tool: takes = false }) {
  const event = signal(on), tool = signal(''), payload = signal(''), got = signal(/** @type {import('./shared.js').Tested[]} */ ([]))
  const run = act('Test the hook', () => HooksService.Test({ event: event.peek(), command, tool: tool.peek().trim(), payload: payload.peek().trim() }), (a) => { if (stayed()) got.value = a.runs; return tested(a.runs) })
  dialog(command ? 'Test the hook' : 'Test the hooks of an event', (close) => h('div.confirm', command ? code(command, { label: 'Command' }) : null,
    form({ action: run, submit: 'Run it on a sample', cancel: close, run: () => { got.value = []; return run.run() } },
      command ? null : select({ label: 'Event', value: event, options: () => now().described.filter((p) => p.shell).map((p) => ({ value: p.name, title: p.title, group: p.group })) }),
      when(() => takes || now().described.find((p) => p.name === event.value)?.tool, () => input({ label: 'Tool of the sample call', value: tool, placeholder: 'one the hook is for' })),
      h('details', h('summary', 'Fields of the sample to replace'), area({ label: 'As a JSON object', value: payload, rows: 4 }))),
    results(() => got.value)), { wide: true })
}

/** Checks one hook or every hook: whether it can start, is approved, is unchanged and answers well. @param {{ now: () => Listing }} o */
export function checkHooks({ now }) {
  const got = signal(/** @type {import('../../gen/plugins_hooks.js').Checked[] | null} */ (null))
  const check = act('Check the hooks', () => HooksService.Check({}), (a) => {
    if (stayed()) got.value = a.checks
    const bad = a.checks.filter((c) => c.problems || (c.run && !went(c.run)))
    return !a.checks.length ? failed('There is no hook to check.') : bad.length ? failed(`${number(bad.length)} of ${number(a.checks.length)} hooks have a problem.`) : did(`${number(a.checks.length)} hooks were run on a sample and nothing is wrong.`)
  })
  dialog('Check every hook', (close) => {
    check.run()
    return h('div.confirm', h('p.help', 'Each approved hook runs once on a sample of its event.'), when(() => check.pending.value, () => st('run', 'Checking')), outcome(check),
      () => (got.value ?? []).map((c) => h('section.w-result', h('div.row.apart', h('code.clip', c.command), st(c.problems || (c.run && !went(c.run)) ? 'fail' : 'done', c.problems ? `${number(c.problems)} ${c.problems === 1 ? 'problem' : 'problems'}` : c.run ? ending(c.run) : 'fine')), h('p.help', titleOf(now(), c.event)),
        c.unrunnable ? h('p.e', c.unrunnable) : null, c.allowed ? null : h('p.help', 'It is not approved, so it was not run.'), c.changed ? h('p.e', `Its script changed since you approved it${c.changedNow ? `, on ${moment(c.changedNow)}` : ''}.`) : c.allowed && !c.compared ? h('p.help', 'Nobody recorded what its script was when it was approved, so a change cannot be seen.') : null,
        c.allowed && !c.listed ? h('p.help', 'It runs by automatic approval, or until the server restarts.') : null, c.output === 'invalid' ? h('p.e', 'What it wrote is not JSON the server understands.') : null, c.run ? output(c.run) : null)),
      h('div.row.acts', button({ title: 'Check again', run: () => { check.run() } }, { action: check }), button({ title: 'Close', run: close }, { kind: 'ghost' })))
  }, { wide: true })
}
