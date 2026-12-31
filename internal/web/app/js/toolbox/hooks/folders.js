// The hook folders: hooks that come with files of their own, in the folder of the profile or in the shared one.

import { h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { signal } from '../../core/signal.js'
import { Approval, HooksService } from '../../gen/plugins_hooks.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did, partly } from '../../link/outcome.js'
import { form, select, toggle } from '../../ui/fields.js'
import { moment, number } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { code, empty, facts, kv, note, show, st } from '../../ui/parts.js'
import { tied } from '../tied.js'
import { markOf, record, results, tested, titleOf } from './shared.js'
import { changed } from './shell.js'

/** @typedef {import('../../gen/plugins_hooks.js').Folder} Folder */

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function folders(visit, list) {
  const chosen = visit.param('folder'), now = () => /** @type {import('./shared.js').Listing} */ (list.value)
  const allow = act('Approve the folder', (/** @type {Folder} */ f) => HooksService.AllowFolder({ name: f.name }), changed, {
    confirm: (/** @type {Folder} */ f) => ({ title: `Let ${f.title} run?`, text: 'Its command runs on the server\'s computer with its permissions, without asking. The approval is for the files as they are now.', yes: 'Approve it', danger: true, body: () => kv([['Folder', f.path], ['Runs', f.command], ['On', f.events.map((e) => titleOf(now(), e)).join(', ')]]) }) })
  const revoke = act('Take the approval back', (/** @type {Folder} */ f) => HooksService.RevokeFolder({ name: f.name }), (a) => (a.runs ? partly(a.said, { detail: 'It still runs, because hooks are approved automatically.' }) : did(a.said)))
  const turn = act('Turn the folder on or off', (/** @type {string} */ name, /** @type {boolean} */ on) => HooksService.SwitchFolder({ name, on }), changed)
  const went = tied([[allow, (f) => f.name], [revoke, (f) => f.name], [turn, (name) => name]])
  const commands = (/** @type {Folder} */ f) => [
    { title: 'Test', key: 't', when: () => !f.problem, run: () => test(f, now) },
    f.approval === Approval.ALLOWED ? { title: 'Take the approval back', run: () => { revoke.run(f) } } : { title: 'Approve', key: 'y', when: () => !f.problem, run: () => { allow.run(f) } },
  ]
  return show(list, () => h('div.w-fill',
    when(() => !now().foldersOn, () => h('div.pad', note('', 'Hook folders are turned off for this profile. ', h('a', { href: address('hooks', '', { tab: 'settings' }) }, 'Go to the settings')))),
    browse({
      label: 'Hook folders', items: () => now().folders, key: (f) => f.name, chosen, focus: true, need: (f) => f.pending, commands,
      row: (f) => [h('b.clip', () => f().title), st(() => markOf(f()), () => f().state), h('span.muted.clip', () => f().events.map((e) => titleOf(now(), e)).join(', '))],
      detail: (f) => [
        h('div.dh', h('div.row.apart', h('div.row', h('h2', () => f().title), st(() => markOf(f()), () => f().state)), h('div.row', commandButtons(() => commands(f())), toggle({ label: `${f().title} is on`, bare: true, on: () => !f().off, run: (to) => { turn.run(f().name, to) }, disabled: () => turn.pending.value }))), h('p.help', () => f().description)),
        went.shown(f().name),
        when(() => f().problem, () => h('div.pad', note('warn', () => f().problem))),
        when(() => f().pending, () => h('div.pad', note('need', 'It does not run until you approve it.'))),
        when(() => f().changed, () => h('div.pad', note('warn', 'Its files changed since you approved them. It does not run until you approve it again.'))),
        when(() => !f().present && !f().problem, () => h('div.pad', note('warn', 'The command it names is not there or cannot be run.'))),
        when(() => f().unfired.length > 0, () => h('div.pad', note('warn', 'Nothing in this icebath sends these events: ', () => f().unfired.join(', '), '.'))),
        when(() => f().last?.failure && f().last?.outcome !== 'ok', () => h('div.pad', note('warn', () => f().last?.failure))),
        () => facts([['Folder', f().path], ['From', f().from === 'shared' ? 'the folder every profile shares' : 'this profile'], ['Runs', f().command], ['May take', `${number(f().timeout)} seconds`], ['On', f().events.map((e) => titleOf(now(), e)).join(', ')], ['Approved', f().approvedAt ? moment(f().approvedAt) : f().unasked ? 'automatically' : f().allowed ? 'yes' : 'no'], ...record(f().last)]),
        () => (f().notes.length ? h('div.pad.stack', f().notes.map((n) => h('p.help', n))) : null),
      ],
      empty: () => empty('No hook folder is there', ['A folder with a ', h('code', 'HOOK.yaml'), ' in one of these is a hook of its own: ', () => now().roots.map((r) => h('div', h('code', r)))]),
    })), { what: 'The hook folders' })
}

/** @param {Folder} f @param {() => import('./shared.js').Listing} now */
function test(f, now) {
  const event = signal(f.events[0] ?? ''), got = signal(/** @type {import('./shared.js').Tested[]} */ ([]))
  const run = act('Test the folder', () => HooksService.TestFolder({ name: f.name, event: event.peek() }), (a) => { if (stayed()) got.value = a.runs; return tested(a.runs) })
  dialog(`Test ${f.title}`, (close) => h('div.confirm', code(f.command, { label: 'Command' }), form({ action: run, submit: 'Run it on a sample', cancel: close, run: () => { got.value = []; return run.run() } },
    select({ label: 'Event', value: event, options: () => f.events.map((e) => ({ value: e, title: titleOf(now(), e) })) })), results(() => got.value)), { wide: true })
}
