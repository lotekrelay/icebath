// Upkeep: the curator, which looks after the skills the agent wrote. What it did, what it would do, what it knows of each skill, every change
// that can be taken back, and the copies it makes first.

import { choose, h, when } from '../../core/dom.js'
import { computed, signal, untrack } from '../../core/signal.js'
import { CuratorService } from '../../gen/plugins_curator.js'
import { act, task } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { choices, form, input, segments, toggle } from '../../ui/fields.js'
import { ago, bytes, moment, span } from '../../ui/format.js'
import { browse, commandButtons, table } from '../../ui/list.js'
import { dialog, menu } from '../../ui/overlay.js'
import { button, empty, facts, iconButton, kv, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { terminalWay, written } from '../parts.js'
import { changesOf, fileDiff, skillActions } from './detail.js'
import { known, log, some } from './shared.js'

/** @typedef {import('../../gen/plugins_curator.js').Run} Run */
/** @typedef {import('../../gen/plugins_curator.js').Snapshot} Snapshot */
/** @typedef {import('../../gen/plugins_curator.js').StateResponse} State */
/** @typedef {{ lines: import('./shared.js').Line[], status: string, done: Run | null }} Going */

/** @param {import('../../shell/registry.js').Visit} visit */
export function upkeep(visit) {
  const see = visit.param('see', 'runs'), chosen = visit.param('run')
  const state = load(() => CuratorService.State({}), { topics: ['skills'], every: 15_000, name: 'The curator' })
  const again = () => { state.reload(); known().reload() }
  /** @type {import('../../link/act.js').Action<[boolean], Going>} */
  const run = task('Run the curator', (/** @type {boolean} */ preview) => CuratorService.Run({ preview }), {
    background: true,
    progress: (/** @type {Going | undefined} */ held, m) => ({ lines: m.line ? [...(held?.lines ?? []), m.line] : held?.lines ?? [], status: m.status ?? held?.status ?? '', done: m.done ?? null }),
    outcome: (m) => {
      if (!m.done) return null
      again()
      if (stayed()) chosen.value = m.done.id
      return m.done.failure ? (m.done.summary && m.done.summary !== m.done.failure ? partly(m.done.summary, { detail: m.done.failure }) : failed(m.done.failure)) : did(m.done.summary)
    } })
  const stop = act('Stop the curator', () => CuratorService.Stop({}), (a) => { again(); return said(a.message) })
  const pause = act('Pause the curator', (/** @type {boolean} */ paused) => CuratorService.Pause({ paused }), (a) => { again(); return did(a.message) })
  const undo = act('Take the run back', (/** @type {string} */ id) => CuratorService.Undo({ id }), (a) => { again(); return did(a.message) }, { confirm: () => ({ title: 'Take everything back this run did?', text: 'Every file it changed goes back to how it was before the run.', yes: 'Take it back' }) })
  const busy = () => run.pending.value || !!state.value?.running
  return h('div.tabfill', show(state, (now) => [
    h('div.dh.slim', h('div.row', st(() => (busy() ? 'run' : !now().enabled ? 'off' : now().paused ? 'warn' : 'ok'), () => (busy() ? run.progress.value?.status || 'The curator works' : !now().enabled ? 'It runs only when you start it' : now().paused ? 'It is paused' : 'It runs by itself')), h('span.grow'),
      when(busy, () => button({ title: 'Stop', run: () => { stop.run() } }, { action: stop }), () => [button({ title: 'Show what it would do', key: 'v', run: () => { run.run(true) } }), button({ title: 'Run it now', key: 'r', run: () => { run.run(false) } }, { kind: 'go' })]),
      iconButton('more', 'More for the curator', (e) => menu(/** @type {Element} */ (e.currentTarget), () => [
        { title: now().paused ? 'Let it run by itself again' : 'Pause it', run: () => { pause.run(!now().paused) } }, { title: 'Archive what is not used', run: () => clearOut(false, now, again) }, { title: 'Empty the archive', danger: true, run: () => clearOut(true, now, again) }]), { 'aria-haspopup': 'menu' })),
    h('p.help', 'It marks skills nobody uses, archives them later, and can merge skills that say the same. Only skills the agent wrote are touched, and every run can be taken back.')),
    facts([['Last run', () => (now().lastRun ? h('span', { title: moment(now().lastRun) }, ago(now().lastRun)) : 'never')], ['Next run', () => (!now().enabled || now().paused ? 'not planned' : now().nextRun ? h('span', { title: moment(now().nextRun) }, ago(now().nextRun)) : 'soon')], ['Runs so far', () => now().runs],
      ['Archives after', () => some(now().archiveAfter, 'idle day')], ['Deletes from the archive after', () => (now().archiveTtl ? some(now().archiveTtl, 'day') : 'never')], ['Merges', () => (now().consolidate ? 'yes, with a model' : 'no')]]),
    when(() => run.pending.value || run.outcome.value, () => h('div.inset', when(() => (run.progress.value?.lines.length ?? 0) > 0, () => log(() => run.progress.value?.lines ?? [], 'What the curator does')), outcome(run))),
    h('div.inset', outcome(stop), outcome(pause), outcome(undo), terminalWay(() => [run.outcome.value?.error, undo.outcome.value?.error, stop.outcome.value?.error]), () => (now().logged ? null : note('warn', 'Changes are not recorded, so a run cannot be taken back. ', h('a', { href: settingLink('skills.ledger') ?? '' }, 'Record them')))),
    h('div.set-h', segments({ label: 'What to see', value: see, options: () => [{ value: 'runs', title: 'Runs', count: () => now().history.length || null }, { value: 'skills', title: 'Skills', count: () => now().skills.length || null }, { value: 'changes', title: 'Changes' }, { value: 'copies', title: 'Copies' }, { value: 'locks', title: 'Locks' }] })),
    choose(() => see.value, (at) => (at === 'skills' ? h('div.scroll', tended(now, again)) : at === 'changes' ? h('div.scroll', changesOf('', again)) : at === 'copies' ? copies(visit, again) : at === 'locks' ? locks(now) : runs(now, chosen, undo, () => { run.run(true) }, visit))),
  ], { what: 'The curator' }))
}

/** @param {Run} r */
const runMark = (r) => /** @type {[import('../../ui/parts.js').Mark, string]} */ (r.failure ? ['fail', 'failed'] : r.undone ? ['off', 'taken back'] : r.preview ? ['on', 'preview'] : ['done', 'done'])

/** @param {() => State} now @param {{ value: string }} chosen @param {import('../../link/act.js').Action<[string], any>} undo @param {() => void} preview @param {import('../../shell/registry.js').Visit} visit */
function runs(now, chosen, undo, preview, visit) {
  const commands = (/** @type {Run} */ r) => [{ title: 'Take it back', key: 'z', when: () => !r.preview && !r.undone && touched(r) > 0, run: () => { undo.run(r.id) } }]
  const names = (/** @type {string[]} */ all) => all.join(', ')
  return browse({
    label: 'Runs', items: () => now().history, key: (r) => r.id, chosen, commands,
    row: (r) => [h('b', () => moment(r().started)), st(() => runMark(r())[0], () => runMark(r())[1]), h('span.muted.clip', () => r().summary)],
    detail: (r) => h('div.scroll', h('div.dh', h('div.row', h('h2', () => (r().preview ? 'What it would do' : 'What it did')), st(() => runMark(r())[0], () => runMark(r())[1])), h('p.help', () => r().summary)),
      facts([['Started', () => moment(r().started)], ['Took', () => (r().ended && r().started ? span(/** @type {Date} */ (r().ended).getTime() - /** @type {Date} */ (r().started).getTime()) : 'it did not end')]]),
      h('div.inset', () => (r().failure && r().failure !== r().summary ? note('need', r().failure) : null), commandButtons(() => commands(r())),
        when(() => r().snapshot, () => h('p.help', h('a', { href: visit.link('', { tab: 'upkeep', see: 'copies', copy: r().snapshot }) }, 'The copy it made first')))),
      h('div.pad.stack', kv(() => [['Marked stale', names(r().stale)], ['In use again', names(r().revived)], ['Archived', names(r().archived)], ['Deleted from the archive', names(r().deleted)], ['Merged', r().merges.map((m) => `${m.from} into ${m.into}`).join(', ')], ['Made', names(r().created)], ['Changed', names(r().changed)]]),
        when(() => r().words, () => [label('What the merge pass says'), written(() => r().words)]))),
    empty: () => empty('It has not run yet', 'Look at what it would do first. A preview changes nothing.', button({ title: 'Show what it would do', run: preview })) })
}
/** @param {Run} r */
const touched = (r) => r.stale.length + r.revived.length + r.archived.length + r.deleted.length + r.merges.length + r.created.length + r.changed.length

/** @param {() => State} now @param {() => void} again */
function tended(now, again) {
  const do_ = skillActions(again)
  const only = signal('')
  const items = computed(() => now().skills.filter((s) => (only.value === 'tended' ? s.tended : only.value ? s.state === only.value : true)))
  const mark = (/** @type {string} */ s) => /** @type {import('../../ui/parts.js').Mark} */ (s === 'active' ? 'ok' : s === 'stale' ? 'warn' : 'off')
  const each_ = (/** @type {import('../../gen/plugins_curator.js').Skill} */ s) => [
    { title: s.state === 'archived' ? 'Restore' : 'Archive', key: 'x', when: () => s.eligible && (s.state === 'archived' || !s.needed), run: () => { if (s.state === 'archived') do_.restore.run(s.name); else do_.archive.run(s.name) } },
    { title: 'Let the curator look after it', key: 'c', when: () => s.eligible && !s.tended, run: () => { do_.adopt.run(s.name) } }]
  return [h('div.set-h.filters', choices({ value: only, label: 'Which skills', options: () => [{ value: '', title: 'Every skill' }, { value: 'tended', title: 'The ones it looks after' }, ...[...new Set(now().skills.map((s) => s.state))].filter(Boolean).map((s) => ({ value: s, title: `Only ${s}` }))] })),
    h('div.inset', outcome(do_.pin), outcome(do_.lock), outcome(do_.adopt), outcome(do_.archive), outcome(do_.restore), terminalWay(() => Object.values(do_).map((a) => a.outcome.value?.error))),
    table({
      label: 'What the curator knows', items: () => items.value, key: (s) => s.name, commands: each_,
      columns: [
        { title: 'Skill', class: 'name', cell: (s) => () => [s().name, s().tended ? [' ', tag('looked after', { ice: true })] : null, s().needed ? [' ', tag('needed', { title: 'A schedule, a bundle or a conversation names it, so it is neither archived nor merged.' })] : null] },
        { title: 'State', width: '100px', cell: (s) => st(() => mark(s().state), () => s().state) },
        { title: 'Used', right: true, width: '70px', cell: (s) => () => s().uses },
        { title: 'Read', right: true, wide: true, width: '70px', cell: (s) => () => s().views },
        { title: 'Changed', right: true, wide: true, width: '80px', cell: (s) => () => s().patches },
        { title: 'Last touched', wide: true, width: '130px', cell: (s) => () => (s().lastActive ? ago(s().lastActive) : 'never') },
        { title: 'Pinned', width: '70px', cell: (s) => () => (s().eligible ? toggle({ label: `Pin ${s().name}`, bare: true, on: () => s().pinned, run: (on) => { do_.pin.run(s().name, on) }, disabled: () => do_.pin.pending.value }) : null) },
        { title: 'Locked', width: '70px', cell: (s) => toggle({ label: `Lock ${s().name}`, bare: true, on: () => s().locked, run: (on) => { do_.lock.run(s().name, on) }, disabled: () => do_.lock.pending.value }) },
        { title: '', right: true, width: '100px', cell: (s) => () => { const c = each_(s()).find((x) => x.when()); return c ? button({ title: c.title, run: c.run }, { small: true, kind: 'ghost', label: c.title.startsWith('Let') ? 'Hand over' : c.title }) : null } },
      ],
      empty: () => empty('No skill like that') })]
}

/** @param {() => State} now */
const locks = (now) => h('div.scroll.pad.stack', h('p.prose', 'A locked skill is one the agent may not change. What keeps its commands from writing the files anyway depends on this computer.'),
  () => { const l = now().lockHold; return l ? [st(l.enforced ? 'ok' : 'warn', l.enforced ? 'The operating system holds it' : 'Nothing outside icebath holds it'), l.text ? h('p.help', l.text) : null, l.why ? note('warn', l.why) : null, l.limits.length ? h('ul.filelist', l.limits.map((x) => h('li.help', x))) : null] : null },
  h('p', h('a', { href: settingLink('skills.lock_hold') ?? '' }, 'Change what is held')))

/** The copies of all skills, made before a run or by hand. @param {import('../../shell/registry.js').Visit} visit @param {() => void} again */
function copies(visit, again) {
  const chosen = visit.param('copy')
  const list = load(() => CuratorService.Snapshots({}), { name: 'The copies' })
  const changed = () => { list.reload(); again() }
  const back = act('Put the copy back', (/** @type {string} */ id, /** @type {string} */ folder) => CuratorService.RestoreSnapshot({ id, folder }), (a) => { changed(); return did(a.message) }, {
    confirm: (_, folder) => (folder ? { title: `Put ${folder} back as it was then?`, text: 'What it holds now is replaced.', yes: 'Put it back', danger: true } : { title: 'Put every skill back as it was then?', text: 'Skills made since then go, and every change since then is undone. A copy of how they are now is made first.', yes: 'Put them back', danger: true }) })
  const remove = act('Delete the copy', (/** @type {string} */ id) => CuratorService.RemoveSnapshot({ id }), (a) => { changed(); return did(a.message) }, { confirm: () => ({ title: 'Delete this copy?', text: 'The skills stay as they are. They can no longer go back to how they were then.', yes: 'Delete', danger: true }) })
  const why = signal('')
  const take = act('Make a copy', () => CuratorService.TakeSnapshot({ reason: why.peek().trim() }), (a) => { changed(); return did(a.message) })
  const make = () => { why.value = ''; take.clear(); dialog('Make a copy of every skill', (close) => h('div.confirm', form({ action: take, submit: 'Make it', cancel: close, run: async () => { if ((await take.run()).tone !== 'bad') close() } }, input({ label: 'What it is for', value: why, focus: true, help: 'It stands beside the copy. Leave it empty if you like.' })))) }
  const commands = (/** @type {Snapshot} */ s) => [{ title: 'Put every skill back', key: 'z', run: () => { back.run(s.id, '') } }, { title: 'Delete', key: 'Delete', danger: true, run: () => { remove.run(s.id) } }]
  return h('div.tabfill', h('div.set-h.filters', h('span.help.grow', () => (list.value ? (list.value.enabled ? `Each run makes a copy first. The newest ${list.value.keep} are kept.` : 'Runs make no copy first.') : '')), button({ title: 'Make a copy', key: 'm', run: make }, { small: true })),
    h('div.inset', outcome(back), outcome(remove), terminalWay(() => [back.outcome.value?.error, remove.outcome.value?.error])),
    show(list, (now) => browse({
      label: 'Copies', items: () => now().snapshots, key: (s) => s.id, chosen, commands,
      row: (s) => [h('b', () => moment(s().created)), h('span.muted', () => bytes(s().bytes)), h('span.muted.clip', () => s().reason)],
      detail: (s) => {
        // Its ID never changes, and a copy that was deleted is not asked for again.
        const id = untrack(s).id
        const found = load(() => CuratorService.SnapshotDiff({ id }), { name: 'What changed since' })
        return h('div.scroll', h('div.dh', h('h2', () => moment(s().created)), h('p.help', () => s().reason)), facts([['Skill files', () => s().skillFiles], ['Size', () => bytes(s().bytes)], ['Name', () => s().id]]), h('div.inset', commandButtons(() => commands(s()))),
          h('div.pad.stack.wide-stack', show(found, (d) => [label(() => (d().against ? `What changed until ${d().against}` : 'What changed since then')),
            () => (d().skills.length ? h('div.row.wrap', h('span.help', 'Put one back:'), d().skills.map((f) => button({ title: f, run: () => { back.run(s().id, f) } }, { small: true }))) : null),
            () => (d().changes.length ? d().changes.map((c) => fileDiff(c.path, c.kind, c.diff)) : h('p.help', 'Nothing changed.'))], { what: 'What changed since' })))
      },
      empty: () => empty('No copy yet', 'A copy holds every skill as it is now, so you can go back to it.', button({ title: 'Make a copy', run: make })),
    }), { what: 'The copies' }))
}

/** Archives skills nobody used, or empties the archive, after showing which ones. @param {boolean} purge @param {() => State} now @param {() => void} again */
function clearOut(purge, now, again) {
  const days = signal(String((purge ? now().archiveTtl : now().archiveAfter) || 90))
  const found = signal(/** @type {{ names: string[], days: string } | null} */ (null))
  const ask = (/** @type {boolean} */ dryRun) => ({ days: Number(days.peek()), dryRun })
  const look = act('Look which ones', () => (purge ? CuratorService.Purge(ask(true)) : CuratorService.Prune(ask(true))), (a) => { found.value = { names: a.names, days: days.peek() }; return said(a.message) })
  const work = act(purge ? 'Empty the archive' : 'Archive them', () => (purge ? CuratorService.Purge(ask(false)) : CuratorService.Prune(ask(false))), (a) => { again(); found.value = null; return did(a.message) }, {
    confirm: () => (purge ? { title: `Delete ${some(found.peek()?.names.length ?? 0, 'skill')} for good?`, text: `They leave the archive and cannot be restored:\n${found.peek()?.names.join(', ')}`, yes: 'Delete', danger: true } : null) })
  const fresh = () => !!found.value && found.value.days === days.value
  dialog(purge ? 'Empty the archive' : 'Archive what is not used', (close) => h('div.confirm', form({ action: look, submit: 'Show which ones', cancel: close, ready: () => /^[1-9]\d*$/.test(days.value.trim()), run: () => look.run() },
    input({ label: purge ? 'In the archive for at least, in days' : 'Not used for at least, in days', value: days, inputmode: 'numeric', focus: true })),
  when(() => fresh() && !!found.value?.names.length, () => [h('ul.filelist', found.peek()?.names.map((n) => h('li', n))), h('div.row.acts', button({ title: purge ? 'Delete these for good' : 'Archive these', run: () => { work.run() } }, { kind: purge ? 'no' : 'go', action: work }))]),
  outcome(work), terminalWay(() => [work.outcome.value?.error, look.outcome.value?.error])))
}
