// The git worktrees of a repository on the server's computer: checkouts of their own that conversations and workers use, what each one holds, and
// what settling it would do. The server allows this only to a client on its own computer, and the page says so to every other one.

import { choose, each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { choice } from '../core/store.js'
import { ProjectService } from '../gen/plugins_projects.js'
import { WorktreeService } from '../gen/plugins_worktrees.js'
import { stayed } from '../link/here.js'
import { act, did, failed, load, note as noted, partly, tell } from '../link/link.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead, placeNav } from '../shell/layout.js'
import { errorOf, form, input, segments } from '../ui/fields.js'
import { ago, bytes, moment } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, kv, label, note, outcome, show, st, tag } from '../ui/parts.js'
import { conversation, flag, folder, fromTerminal, pagesLine, talkLink } from './parts.js'

/** @typedef {import('../gen/plugins_worktrees.js').Tree} Tree */
/** @typedef {import('../gen/plugins_worktrees.js').TreeRecord} TreeRecord */
/** @typedef {import('../gen/plugins_worktrees.js').Settled} Settled */

/** What settling a worktree can do. The first applies the server's own rule. */
const CHOICES = [
  { value: '', title: 'By the rule', about: 'Removes it when nothing is lost: no uncommitted changes, every commit pushed, and nobody else in it. It stays otherwise.' },
  { value: 'keep', title: 'Keep it', about: 'It stays, whatever it holds.' },
  { value: 'archive', title: 'Archive it', about: 'Saves its work, new files included, and removes it. It can be brought back. It stays while a program works in it.' },
  { value: 'discard', title: 'Discard it', about: 'Removes it with its changes and its branch. They cannot be brought back.' },
]

/** What the server says it did, without the marks it puts before its lines. @param {string[]} lines */
const told = (lines) => lines.map((l) => l.replace(/^[✓⚠✕✗]\s*/, '')).join('\n')

/** What became of a worktree, in the server's words. @param {Settled | null} s @returns {[import('../ui/parts.js').Mark, string]} */
function became(s) {
  if (!s) return ['', '']
  return [s.outcome === 'kept' ? 'on' : s.outcome === 'discarded' ? 'off' : 'done', [s.outcome, s.reason].filter(Boolean).join(': ')]
}

/** @param {import('../shell/registry.js').Visit} visit */
export function worktreesPage(visit) {
  const tab = visit.param('tab'), asked = visit.param('folder'), last = choice('worktree folder', '')
  const projects = load(() => ProjectService.List({}), { name: 'The projects', topics: ['projects'] })
  const known = () => (projects.value?.projects ?? []).flatMap((p) => p.folders.map((f) => f.path))
  const active = () => projects.value?.projects.find((p) => p.id === projects.value?.active)?.folders[0]?.path
  const at = () => asked.value || last.value || active() || known()[0] || ''
  const age = signal('')
  const audit = load(() => (at() ? WorktreeService.Audit({ directory: at(), ...(age.value.trim() && Number(age.value) >= 0 ? { olderThan: Number(age.value) } : {}) }) : null), { name: 'The worktrees' })
  // Without a folder nothing is asked, so a browser that may not see worktrees is told before it types one.
  const allowed = load(() => WorktreeService.Status({ directory: at() || '/' }), { name: 'Whether worktrees can be used here' })
  const refused = () => allowed.error?.code === 'permission_denied'
  const again = () => audit.reload()
  const where = signal('')
  const go = (/** @type {string} */ f) => { last.value = f; visit.go('', { folder: f, tab: tab.value }) }
  const create = () => creating({ directory: at(), again, done: (name) => visit.go(name, { folder: at() }) })
  const chosenFolder = () => h('form.row.bottom.folderpick', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (where.peek().trim()) { go(where.peek().trim()); where.value = '' } } }, folder({ label: 'Repository', value: where, known, placeholder: untrack(at) || '/home/me/project', help: () => (audit.value ? ['Shows ', h('code', audit.value.repo)] : 'A folder inside a git repository on the server\'s computer.') }), button({ title: 'Show it', run: () => {} }, { type: 'submit', disabled: () => !where.value.trim() }))
  return layout({
    sideLabel: 'Tasks', side: placeNav(),
    head: [pagesLine(), pageHead({ title: 'Worktrees', up: [], about: 'Checkouts of their own that conversations and workers use', actions: () => (refused() ? null : [
      h('span.viewseg', segments({ label: 'What to show', value: tab, options: [{ value: '', title: 'Worktrees', count: () => audit.value?.trees.length || null }, { value: 'talks', title: 'By conversation' }, { value: 'archives', title: 'Archives', count: () => audit.value?.archives.length || null }, { value: 'branches', title: 'Branches' }, { value: 'elsewhere', title: 'Elsewhere', count: () => audit.value?.external.length || null }, { value: 'settings', title: 'Settings' }] })),
      button({ title: 'Clean up', run: () => pruning(at(), again) }, { disabled: () => !audit.value }), button({ title: 'New worktree', key: 'n', run: create }, { kind: 'go', disabled: () => !audit.value })]) })],
    main: choose(() => (refused() ? 'refused' : tab.value), (now) => {
      switch (now) {
        case 'refused': return h('div.pad.stack.refused', { role: 'alert' }, h('h3', st('warn', 'This browser may not see the worktrees')), h('p.prose', () => allowed.error?.message ?? ''), fromTerminal(() => allowed.error), h('div.row', button({ title: 'Try again', run: () => allowed.reload() }, { focus: true })))
        case 'settings': return h('div.fullform', settingsForm({ visit }))
        case 'talks': return byTalk(visit, again)
      }
      return h('div.treespage', h('div.padded.repo', chosenFolder()), when(() => !at(), () => empty('Which repository?', 'Name a folder inside a git repository, or make a project of it so it is offered here.')),
        show(audit, (a) => (now === 'archives' ? archives(a, at, again) : now === 'branches' ? branches(a, at, again) : now === 'elsewhere' ? elsewhere(a, at) : trees({ a, at, again, visit, create, age })), { what: 'The worktrees' }))
    }),
  })
}

/** @typedef {() => import('../gen/plugins_worktrees.js').AuditResponse} Audited */

/** What the audit would do with a worktree, as a mark and a word. @param {TreeRecord} t @returns {[import('../ui/parts.js').Mark, string]} */
const verdictOf = (t) => (t.verdict === 'keep' ? ['on', 'stays'] : t.verdict === 'reap-archive' ? ['warn', 'can be archived'] : ['off', 'can go'])

/** @param {{ a: Audited, at: () => string, again: () => void, visit: import('../shell/registry.js').Visit, create: () => void, age: import('../core/signal.js').Signal<string> }} o */
function trees({ a, again, visit, create, age }) {
  const none = () => empty('No worktree here', 'A worktree is a second checkout on a branch of its own, so an agent works without touching your files.', button({ title: 'New worktree', run: create }, { kind: 'go', focus: true }))
  const tree = (/** @type {TreeRecord} */ t) => ({ path: t.path, branch: t.branch, repo: untrack(a).repo })
  const commands = (/** @type {TreeRecord} */ t) => [{ title: 'Settle it', key: 's', run: () => settling(tree(t), t.name, again) }, { title: 'Move a conversation into it', run: () => entering(tree(t), again) }]
  return when(() => a().trees.length > 0, () => browse({
    label: 'Worktrees', items: () => a().trees, key: (t) => t.name, chosen: visit.item, focus: true, commands,
    row: (t) => [h('b.clip', () => t().name), st(() => verdictOf(t())[0], () => verdictOf(t())[1]), h('span.muted.clip', () => t().branch || 'no branch'), h('span.muted.num', () => (t().sizeMb === null ? '' : bytes((t().sizeMb ?? 0) * 1e6)))],
    detail: (t) => {
      const state = load(() => WorktreeService.State({ tree: tree(t()) }), { name: 'The state of the worktree' })
      const days = () => Math.floor(t().ageDays)
      return [h('div.dh', h('h2', () => t().name), h('p.help', h('code', () => t().path))), h('div.padded', commandButtons(() => commands(t()), { go: true })),
        h('div.padded.stackish', note('', h('strong', () => `If it were cleaned up now: ${verdictOf(t())[1]}`), h('p', () => t().reason)),
          show(state, (s) => () => h('div.row.wrap', s().state === 'dirty' ? st('warn', 'uncommitted changes') : s().state === 'unpushed' ? st('warn', 'commits not pushed') : st('ok', 'nothing in it would be lost'), s().inUse ? st('run', 'something works in it') : null), { what: 'The state of the worktree', loading: () => h('p.help', st('run', 'Looking at it')) }),
          kv(() => [['Branch', t().branch], ['Last worked in', days() < 1 ? 'Today' : `${days()} ${days() === 1 ? 'day' : 'days'} ago`], ['Size', t().sizeMb === null ? '' : bytes((t().sizeMb ?? 0) * 1e6)], ['Made for', [t().kind, t().owner].filter(Boolean).join(', ')], ['Looked after', t().managed ? 'By its owner, so a cleanup leaves it' : '']]),
          () => (t().untracked.length ? h('details', h('summary', `${t().untracked.length} new files git does not know`), h('ul.names', t().untracked.map((f) => h('li', f)))) : null)), h('div.padded', h('div.f.narrow', input({ label: 'Judge as if a worktree were old after, in days', value: age, inputmode: 'decimal', placeholder: 'What the settings say' })))]
    },
  }), none)
}

/** @param {Tree} tree @param {string} name @param {() => void} again @param {string} [session] */
function settling(tree, name, again, session = '') {
  const how = signal('')
  const settle = act('Settle the worktree', () => WorktreeService.Settle({ tree, choice: how.peek(), sessionId: session }), (a) => {
    again()
    // Gone is what was asked for here, and not a failure as in other answers.
    const { gone, settled } = a
    return !gone && how.peek() !== 'keep' ? partly(told(a.lines) || `It stays: ${settled?.reason}.`) : did(told(a.lines) || (gone ? 'It is gone.' : 'It stays.'))
  }, { confirm: () => (how.peek() === 'discard' ? { title: `Discard ${name}?`, text: 'Its changes and its branch go with it. They cannot be brought back.', yes: 'Discard it', danger: true } : null) })
  dialog(`Settle ${name}`, (close) => {
    const state = load(() => WorktreeService.State({ tree, sessionId: session }), { name: 'The state of the worktree' })
    return h('div.confirm', show(state, (s) => () => h('div.row.wrap', s().state === 'dirty' ? st('warn', 'It has uncommitted changes') : s().state === 'unpushed' ? st('warn', 'It has commits that are not pushed') : st('ok', 'Nothing in it would be lost'), s().inUse ? st('warn', 'Something works in it now') : null), { what: 'The state of the worktree', loading: () => h('p.help', st('run', 'Looking at it')) }),
      form({ action: settle, submit: 'Settle it', cancel: close, run: async () => { const o = await settle.run(); if (o.tone === 'bad' || o.error) return; close(); tell({ tone: o.tone, said: o.said }) } }, howRows(how)))
  })
}

/** @param {import('../core/signal.js').Signal<string>} how */
const howRows = (how) => h('div.opts.how', { role: 'radiogroup', 'aria-label': 'What to do with it', 'data-rows': '' }, CHOICES.map((c, i) => h('button', { type: 'button', 'data-focus': i === 0, role: 'radio', 'data-row': '', tabindex: c.value ? -1 : 0, 'aria-checked': () => String(how.value === c.value), onclick: () => { how.value = c.value } }, h('span', c.title), h('span.help', c.about))))

/** @param {Tree} tree @param {() => void} again */
function entering(tree, again) {
  const session = signal('')
  const enter = act('Move the conversation', () => WorktreeService.Enter({ sessionId: session.peek(), tree }), (a) => { again(); return did(told(a.lines)) })
  dialog('Move a conversation into it', (close) => h('div.confirm', form({ action: enter, submit: 'Move it', cancel: close, ready: () => !!session.value, run: async () => { const o = await enter.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } }, conversation({ label: 'Conversation', value: session, help: 'Its commands and its files are in the worktree from then on, and the worktree is settled when it ends.' }))))
}

/** @param {{ directory: string, again: () => void, done: (name: string) => void }} o */
function creating({ directory, again, done }) {
  const name = signal(''), session = signal('')
  let made = ''
  const seen = (/** @type {Tree | null} */ t, /** @type {string[]} */ lines) => { made = t?.path.split(/[\\/]/).at(-1) ?? ''; again(); return did(told(lines)) }
  const create = act('Make the worktree', () => WorktreeService.Create({ directory, name: name.peek().trim() }), (a) => seen(a.tree, a.lines))
  const open = act('Make the worktree', () => WorktreeService.Open({ sessionId: session.peek(), name: name.peek().trim() }), (a) => seen(a.tree, a.lines))
  dialog('New worktree', (close) => h('div.confirm', form({ action: create, submit: 'Make it', cancel: close, run: async () => {
    const o = await (session.peek() ? open : create).run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said })
    if (made) done(made)
  } }, input({ label: 'Name', value: name, focus: true, placeholder: 'Made up for you', error: errorOf(create, 'name'), help: 'Its branch and its folder are named after it.' }),
  conversation({ label: 'Conversation that works in it', value: session, none: 'None yet', help: () => (session.value ? 'The worktree is made from the folder the conversation works in, and the conversation moves into it.' : ['It is made from ', h('code', directory), '.']) }), outcome(open))))
}

/** What a cleanup would do, first as a plan. @param {string} directory @param {() => void} again */
function pruning(directory, again) {
  const what = signal('both'), sweep = signal(false), days = signal('')
  const request = () => ({ directory, treesOnly: what.peek() === 'trees', branchesOnly: what.peek() === 'branches', sweep: sweep.peek(), ...(days.peek().trim() ? { olderThan: Number(days.peek()) } : {}) })
  const plan = signal(/** @type {import('../gen/plugins_worktrees.js').PruneResponse | null} */ (null))
  const look = act('Plan the cleanup', () => WorktreeService.Prune({ ...request(), dryRun: true }), (a) => { if (stayed()) plan.value = a; return did() })
  const prune = act('Clean up', () => WorktreeService.Prune(request()), (a) => { again(); return a.actions.length ? did(a.actions.join('\n')) : noted('Nothing had to go.') })
  const wrong = () => (days.value.trim() && !(Number(days.value) >= 0) ? 'Write a number of days.' : '')
  dialog('Clean up', (close) => h('div.confirm', form({ action: look, submit: 'Show what would go', cancel: close, ready: () => !wrong(), run: () => look.run() },
    segments({ label: 'What to clean up', value: what, options: [{ value: 'both', title: 'Worktrees and branches' }, { value: 'trees', title: 'Worktrees' }, { value: 'branches', title: 'Branches' }], onpick: () => { plan.value = null } }),
    when(() => what.value !== 'trees', () => note('warn', 'Local branches whose work is merged are deleted too.')), input({ label: 'Only worktrees idle for this many days', value: days, inputmode: 'decimal', placeholder: 'What the settings say', error: wrong }),
    flag('Archive idle worktrees too', 'Saves the work in them first, as the server does by itself from time to time. Old archives go as well when the settings say so.', sweep)),
  () => { const p = plan.value; return p ? h('div.stackish', label(`In ${p.repo}`), p.actions.length || p.sweep.length ? h('ul.names', p.sweep.map((d) => h('li', `${d.name}: ${d.action.replace(/-/g, ' ')}, ${d.reason}`)), p.actions.map((x) => h('li', x))) : h('p.help', 'Nothing would go.'),
    p.preserved.length ? h('details', h('summary', `${p.preserved.length} stay because of work in them`), h('ul.names', p.preserved.map((t) => h('li', `${t.name}: ${t.reason}`)))) : null,
    h('div.row', button({ title: 'Clean up now', run: async () => { const o = await prune.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } }, { kind: 'no', action: prune, disabled: () => !p.actions.length && !p.sweep.length })), outcome(prune)) : null }))
}

/** @param {Audited} a @param {() => string} at @param {() => void} again */
function archives(a, at, again) {
  return h('div.scroll', { 'data-focus': '' }, table({
    label: 'Archives', items: () => a().archives, key: (x) => x.ref, open: (x) => restoring(at(), x, again),
    columns: [{ title: 'Name', class: 'name', cell: (x) => () => x().name }, { title: 'Branch', wide: true, cell: (x) => () => x().branch }, { title: 'Why', class: 'desc', wide: true, cell: (x) => () => x().reason }, { title: 'Made', cell: (x) => h('span', { title: () => moment(x().created) }, () => ago(x().created)) },
      { title: '', right: true, cell: (x) => button({ title: 'Bring it back', run: () => restoring(at(), untrack(x), again) }, { small: true }) }],
    empty: () => empty('No archive', 'When a worktree with unsaved work is archived, its work waits here.'),
  }))
}

/** @param {string} directory @param {import('../gen/plugins_worktrees.js').Archive} x @param {() => void} again */
function restoring(directory, x, again) {
  const path = signal('')
  const back = act('Bring the worktree back', () => WorktreeService.Restore({ directory, name: x.name, path: path.peek().trim() }), (a) => {
    if (a.error) return failed(a.error)
    again()
    const detail = [a.detached ? 'It is on no branch, because the branch moved on or is in use elsewhere.' : '', ...a.skipped.map((s) => `${s.path} was too large for the archive and is not back.`)]
    return (a.detached || a.skipped.length ? partly : did)(`It is back in ${a.path}.`, { detail })
  })
  dialog(`Bring ${x.name} back`, (close) => h('div.confirm', kv([['Branch', x.branch], ['Archived', moment(x.created)], ['Because', x.reason], ['Commit', x.sha.slice(0, 12)]]), x.skipped.length ? note('warn', `${x.skipped.length} large files are not in the archive: ${x.skipped.map((s) => `${s.path} (${bytes(s.bytes)})`).join(', ')}`) : null,
    form({ action: back, submit: 'Bring it back', cancel: close, run: async () => { const o = await back.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said, detail: o.detail }) } } }, folder({ label: 'Folder', value: path, focus: true, placeholder: x.path, help: 'Empty puts it where it was.' }))))
}

/** @param {Audited} a @param {() => string} at @param {() => void} again */
function branches(a, at, again) {
  const gone = () => a().branches.filter((b) => b.verdict === 'delete').length
  const prune = act('Delete the merged branches', () => WorktreeService.Prune({ directory: at(), branchesOnly: true }), (r) => { again(); return r.actions.length ? did(r.actions.join('\n')) : noted('Nothing had to go.') }, { confirm: () => ({ title: `Delete ${untrack(gone)} merged branches?`, text: 'Their work is merged, so it stays in the repository.', yes: 'Delete them', danger: true }) })
  return h('div.scroll', { 'data-focus': '' }, when(() => gone() > 0, () => h('div.row.apart.padded.viewhead', h('p.help', () => `${gone()} branches are merged and can go.`), button({ title: 'Delete them', run: () => { prune.run() } }, { small: true, kind: 'no', action: prune }))), h('div.padded', outcome(prune)), table({
    label: 'Branches', items: () => a().branches, key: (b) => b.name, columns: [{ title: 'Branch', class: 'name', cell: (b) => () => b().name }, { title: 'In a cleanup', width: '150px', cell: (b) => st(() => (b().verdict === 'keep' ? 'on' : 'off'), () => (b().verdict === 'keep' ? 'stays' : 'can go')) }, { title: 'Why', class: 'desc', cell: (b) => () => b().reason }], empty: () => empty('No local branch'),
  }))
}

/** Every worktree git knows, with the ones outside the folder icebath keeps its own in. @param {Audited} a @param {() => string} at */
function elsewhere(a, at) {
  const lines = load(() => { a(); return WorktreeService.List({ directory: at() }) }, { name: 'The list of git' })
  return h('div.scroll', { 'data-focus': '' }, table({
    label: 'Worktrees elsewhere', items: () => a().external, key: (t) => t.path, columns: [{ title: 'Folder', class: 'name', cell: (t) => () => t().path }, { title: 'Branch', cell: (t) => () => t().branch || 'none' }, { title: '', cell: (t) => () => [t().locked ? tag('locked') : null, t().missing ? st('fail', 'the folder is gone') : null] }],
    empty: () => empty('None outside its own folder', 'icebath keeps its worktrees under .worktrees in the repository. A cleanup never touches others.'),
  }), h('div.pad', label('As git lists them'), show(lines, (l) => h('ul.names.mono', each(() => l().lines, (x) => x, (x) => h('li', x.peek()))), { what: 'The list of git' })))
}

/** The worktrees of one conversation. @param {import('../shell/registry.js').Visit} visit @param {() => void} again */
function byTalk(visit, again) {
  const session = visit.param('session')
  const owned = load(() => (session.value ? WorktreeService.Owned({ sessionId: session.value }) : null), { name: 'The worktrees of the conversation' })
  const reread = () => { owned.reload(); again() }
  const back = act('Make the worktree again', () => WorktreeService.Recreate({ sessionId: session.value }), (a) => { reread(); return a.path ? did(`It is back in ${a.path}.`) : noted('No worktree of it had to be made again.') })
  const open = act('Make a worktree for it', () => WorktreeService.Open({ sessionId: session.value }), (a) => { reread(); return did(told(a.lines)) })
  return h('div.scroll.pad', h('div.stack', conversation({ label: 'Conversation', value: /** @type {any} */ (session), help: 'The server settles its worktrees by itself when it ends.' }),
    when(() => !!session.value, () => [h('div.row.wrap', button({ title: 'Make one and move it there', run: () => { open.run() } }, { action: open }), button({ title: 'Settle all of them', run: () => finishing(session.value, () => owned.value?.trees ?? [], reread) }, { disabled: () => !owned.value?.trees.some((t) => t.present) }), talkLink(() => session.value)), outcome(open), outcome(back),
      show(owned, (o) => each(() => o().trees, (t) => t.tree?.path ?? '', (t) => h('div.row.apart.line', h('div.clip', h('div.row.wrap', h('b', () => t.value.tree?.path.split(/[\\/]/).at(-1) ?? ''), () => (t.value.started ? tag('it started here') : null), () => (t.value.present ? (t.value.state === 'dirty' ? st('warn', 'uncommitted changes') : t.value.state === 'unpushed' ? st('warn', 'commits not pushed') : st('ok', 'nothing would be lost')) : st('off', 'removed'))), h('div.help', () => [t.value.tree?.branch, t.value.base ? `from ${t.value.base}` : '', t.value.made ? `made ${ago(t.value.made)}` : ''].filter(Boolean).join(', ')), () => { const [mark, word] = became(t.value.settled); return word ? h('div.row', st(mark, word), h('span.muted', ago(t.value.settled?.at))) : null }),
        () => (t.value.present ? button({ title: 'Settle it', run: () => { const tree = t.peek().tree; if (tree) settling(tree, tree.path.split(/[\\/]/).at(-1) ?? '', reread, session.value) } }, { small: true }) : button({ title: 'Make it again', run: () => { back.run() } }, { small: true, action: back }))), () => h('p.help', 'It owns no worktree.')), { what: 'The worktrees of the conversation' })])))
}

/** @param {string} sessionId @param {() => import('../gen/plugins_worktrees.js').OwnedTree[]} trees @param {() => void} again */
function finishing(sessionId, trees, again) {
  const how = signal(''), each_ = new Map(untrack(trees).filter((t) => t.present && t.tree).map((t) => [t.tree?.path ?? '', signal('=')]))
  const finish = act('Settle the worktrees', () => WorktreeService.Finish({ sessionId, choice: how.peek(), choices: Object.fromEntries([...each_].filter(([, s]) => s.peek() !== '=').map(([p, s]) => [p, s.peek()])) }), (a) => {
    again()
    const waits = a.trees.filter((t) => t.pending)
    return waits.length ? partly(told(a.lines), { next: `${waits.length} ${waits.length === 1 ? 'stays because it holds' : 'stay because they hold'} work. Choose what happens to ${waits.length === 1 ? 'it' : 'them'} and settle again.` }) : did(told(a.lines))
  }, { confirm: () => (how.peek() === 'discard' || [...each_.values()].some((s) => s.peek() === 'discard') ? { title: 'Discard work?', text: 'What you chose to discard goes with its changes and its branch. It cannot be brought back.', yes: 'Go on', danger: true } : null) })
  dialog('Settle its worktrees', (close) => h('div.confirm', form({ action: finish, submit: 'Settle them', cancel: close, run: async () => { const o = await finish.run(); if (o.tone === 'good') { close(); tell({ tone: o.tone, said: o.said }) } } }, howRows(how),
    each_.size > 1 ? h('details', h('summary', 'A choice for each'), h('div.form.inner', [...each_].map(([path, s]) => h('div.f', h('div.flabel', path.split(/[\\/]/).at(-1)), segments({ label: `What to do with ${path}`, value: s, options: [{ value: '=', title: 'As above' }, ...CHOICES.slice(1).map((c) => ({ value: c.value, title: c.title }))] }))))) : null)), { wide: true })
}

