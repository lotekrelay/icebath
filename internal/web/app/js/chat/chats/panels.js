// The panels about conversations: all of them for work on many at once, and the recap of the one that shows.

import { each, h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { clock } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { FilterUse, SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { actIn, here, press } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, note as noted, worked } from '../../link/outcome.js'
import { form, input, search } from '../../ui/fields.js'
import { moment, number } from '../../ui/format.js'
import { growing, intoList } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, note, outcome, show, st } from '../../ui/parts.js'
import { adopting, importing } from './bring.js'
import { shownIn } from './deeds.js'
import { exporting } from './export.js'
import { conditionFields, filtering } from './filter.js'
import { reachingFurther } from './reach.js'
import { recapView } from './recap.js'
import { roll } from './roll.js'
import { rowDeeds } from './rows.js'
import { changed } from './store.js'
import { age, count, fullOf, marks, named, placeOf } from './words.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */
/** @typedef {import('./roll.js').Row} Row */
/** @typedef {ReturnType<typeof rowDeeds>['does']} Does */

/** @type {import('../part.js').Panel} */
export const chatsPanel = { title: 'Conversations', key: 'Alt+L', wide: true, about: 'sessions resume search find select archive delete export import', view: chatsView }
/** @type {import('../part.js').Panel} */
export const recapPanel = { title: 'Recap', about: 'timeline summary since', view: recapView }

/** @param {import('../chat.js').Chat} chat */
function chatsView(chat) {
  const now = clock(30_000)
  const values = signal(/** @type {Record<string, string>} */ ({})), extra = signal({ children: false, jobs: false }), filters = signal(false)
  const filter = filtering(values)
  const all = roll({ query: () => chat.about.value, filter: filter.filter, extra: () => extra.value, now: () => now.value })
  /** The chosen conversations by their ID, also those a search leaves out. */
  const chosen = signal(/** @type {Map<string, Session>} */ (new Map()))
  const at = signal('')
  /** @type {HTMLElement} */
  let list
  const { does, show: open, commands } = rowDeeds({ open: chat.open, beside: chat.beside, current: () => chat, rename: (r) => renaming(r.s, does) })
  // What was deleted meanwhile is not chosen any more, and what changed is taken as it is now.
  effect(() => {
    const rows = all.rows.value
    untrack(() => {
      const next = new Map(chosen.peek())
      let moved = false
      for (const r of rows) if (next.has(r.s.id) && next.get(r.s.id) !== r.s) { next.set(r.s.id, r.s); moved = true }
      if (moved) chosen.value = next
    })
  })
  const turn = (/** @type {Session} */ s) => { const next = new Map(chosen.peek()); if (!next.delete(s.id)) next.set(s.id, s); chosen.value = next }
  const listed = () => all.rows.value
  const every = () => { const next = new Map(chosen.peek()); for (const r of listed()) next.set(r.s.id, r.s); chosen.value = next }
  const none = () => { chosen.value = new Map() }
  /** What was done with is not chosen any more. What the person chose meanwhile is. @param {Session[]} done */
  const drop = (done) => { const next = new Map(chosen.peek()); for (const s of done) next.delete(s.id); chosen.value = next }
  // Another profile has other conversations.
  let of_ = here.at
  effect(() => { here.profile.value; if (of_ !== here.at) { of_ = here.at; none() } })
  const picked = () => [...untrack(() => chosen.value).values()]
  const { some, end, more } = growing(listed)
  const further = reachingFurther({ some, more }, listed, all.grow)
  const present = () => listed().find((r) => r.key === at.value)
  useCommands(() => { const r = present(); return r ? [...commands(r), { title: 'Choose', key: 'Space', group: 'A conversation in the list', hidden: true, run: () => turn(r.s) }] : [] })
  const mixed = (/** @type {string} */ what) => tell({ tone: 'warn', said: `The chosen conversations are in several profiles, and ${what} is of one. Choose those of one profile.` })
  const lone = () => { const p = new Set(picked().map((s) => s.profile)); return p.size < 2 }
  return h('div.chats',
    h('div.pad.chats-top', h('div.row', h('div.grow', search({ value: chat.about, label: 'Find a conversation or what was said', focus: true, ondown: () => intoList(list) })),
      button({ title: 'Filter', run: () => { filters.value = !untrack(() => filters.value) } }, { small: true, class: 'filterer' })),
    when(() => filters.value, () => h('div.filterbox', conditionFields(filter, values), h('div.row.acts', h('span.help.grow', { role: 'status' }, () => filter.summary()), button({ title: 'Clear the filter', run: filter.clear }, { small: true, kind: 'ghost', disabled: () => !filter.on() })))),
    h('div.row.chooser', h('span.help', { role: 'status' }, () => (chosen.value.size ? `${number(chosen.value.size)} chosen` : `${number(listed().length)}${all.more() ? ' or more' : ''} here. Space chooses one.`)), h('span.grow'),
      button({ title: 'Choose all', run: every }, { small: true, kind: 'ghost', disabled: () => !listed().length }), button({ title: 'Choose none', run: none }, { small: true, kind: 'ghost', disabled: () => !chosen.value.size })),
    when(() => chosen.value.size > 0, () => h('div.row.acts',
      button({ title: 'Archive', run: () => { const all_ = picked(); if (lone()) archiving(all_, () => drop(all_)); else mixed('an archive') } }, { small: true }),
      button({ title: 'Export', run: () => { if (lone()) exporting(picked()); else mixed('an export') } }, { small: true }),
      button({ title: 'Delete', run: () => { const all_ = picked(); deleting(all_, does, () => drop(all_)) } }, { small: true, kind: 'no' })))),
    () => { const e = all.searched() ? all.titles.error ?? all.texts.error : null; return e ? note('warn', h('strong', 'Not everything could be searched.'), ' ', e.message) : null },
    show(all.list, () => h('div.crows', { 'data-rows': '', onfocusin: further, role: 'listbox', 'aria-multiselectable': 'true', 'aria-label': 'All conversations', ref: (/** @type {any} */ x) => { list = x },
      onfocusout: (/** @type {FocusEvent} */ e) => { if (e.relatedTarget && !list.contains(/** @type {Node} */ (e.relatedTarget)) && !(/** @type {Element} */ (e.relatedTarget)).closest('.scrim,.popbox')) at.value = '' } },
    each(some, (r) => r.key, (r) => h('div.crow.choose', {
      'data-row': '', tabindex: -1, role: 'option', 'aria-selected': () => String(chosen.value.has(r.value.s.id)), title: () => fullOf(r.value.s), onfocusin: () => { at.value = r.peek().key },
      onclick: (/** @type {MouseEvent} */ e) => { if (/** @type {Element} */ (e.target).closest('.check')) turn(r.peek().s); else open(r.peek()) },
      onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter' && !e.ctrlKey && !e.altKey) { e.preventDefault(); if (e.shiftKey) chat.beside({ id: r.peek().s.id, profile: r.peek().s.profile }); else open(r.peek()) } },
    }, h('span.check', { 'aria-hidden': 'true', class: () => (chosen.value.has(r.value.s.id) ? 'on' : '') }),
    h('span.clip', () => { const { what, s, hit } = r.value; return [h('b', named(s)), what.word ? [' ', st(what.mark || 'off', what.word)] : null, s.pinned ? h('span.tag', 'pinned') : null, s.archived ? h('span.tag', 'archived') : null, hit ? h('span.saidhit', marks(hit.snippet).map((p) => (p.match ? h('mark', p.text) : p.text))) : null] }),
    h('span.muted.clip.place', () => placeOf(r.value.s)), h('span.muted.num', () => (r.value.s.messages ? count(r.value.s.messages, 'message') : '')), h('span.muted.num', { title: () => moment(r.value.hit?.time ?? r.value.s.updated) }, () => age(r.value.hit?.time ?? r.value.s.updated, now.value))),
    () => () => (all.searching() ? h('p.help.pad', st('run', 'Searching')) : all.searched() && (all.titles.error || all.texts.error) ? null : empty(all.searched() || filter.on() ? 'Nothing found' : 'No conversations', all.searched() ? 'No conversation has these words, in its title or in what was said.' : filter.on() ? 'No conversation meets all the conditions.' : 'Each one you start is kept here. An export or another coding agent can bring some.'))),
    end), { what: 'The conversations' }),
    () => (all.more() ? h('div.pad', button({ title: 'Show earlier ones', run: all.grow }, { small: true, kind: 'ghost' })) : null),
    outcome(does.mark), outcome(does.branch),
    h('div.row.acts.pad.chats-end', button({ title: 'Archive old ones', run: () => sweeping() }, { small: true }), button({ title: 'Import an export', run: importing }, { small: true }), button({ title: 'Take over from another agent', run: () => adopting({ open: chat.open, shows: () => shownIn(chat) }) }, { small: true })))
}

/** Asks for a new name. @param {Session} s @param {Does} does */
function renaming(s, does) {
  const name = signal(s.title)
  does.rename.clear()
  dialog('Rename the conversation', (close) => h('div.confirm', form({ action: does.rename, submit: 'Rename', cancel: close, ready: () => !!name.value.trim(), run: async () => { if (worked(await does.rename.run(s, name.peek().trim()))) close() } }, input({ label: 'Name', value: name, focus: true }))))
}

/** The conversations of a dry run. @param {readonly Session[]} all */
const listOf = (all) => h('div.taken', { tabindex: 0, role: 'region', 'aria-label': 'The conversations' }, all.map((s) => h('div.row.apart', h('span.clip', named(s)), h('span.muted', age(s.updated, Date.now())))))
/** What stays as it is, and why. @param {import('../../gen/sessions.js').ArchiveResponse} a */
const stays = (a) => [a.pinned ? count(a.pinned, 'pinned conversation stays.', 'pinned conversations stay.') : '', a.owned ? count(a.owned, 'conversation that is in use stays.', 'conversations that are in use stay.') : ''].filter(Boolean).join(' ')

/** @param {() => import('../../gen/sessions.js').Filter | null} filter @param {() => boolean} every @param {() => void} done */
function archive(filter, every, done) {
  return act('Archive the conversations', () => SessionService.Archive({ filter: /** @type {any} */ (filter()), every: every() }), (a) => {
    changed(a.sessions.map((s) => s.id))
    done()
    return a.archived ? did(`${count(a.archived, 'conversation is', 'conversations are')} archived.`, { detail: stays(a) }) : noted('Nothing was archived.', { detail: stays(a) })
  })
}

/** Shows what an archive of the chosen ones takes, and archives them. @param {Session[]} all @param {() => void} done */
function archiving(all, done) {
  // Those in use are among them because the person chose them, one by one.
  const filter = /** @type {any} */ ({ ids: all.map((s) => s.id), profile: all[0].profile, includeOwned: true, includeChildren: true, includeEmpty: true })
  trying(filter, 'Archive the chosen conversations', done)
}

/** @param {any} filter @param {string} title @param {() => void} done */
function trying(filter, title, done) {
  dialog(title, (close) => {
    const run = archive(() => filter, () => false, () => { close(); done() })
    const trial = load(() => SessionService.Archive({ filter, dryRun: true }))
    return h('div.confirm', show(trial, (t) => h('div.stack', h('p.prose', () => (t().sessions.length ? `${count(t().sessions.length, 'conversation goes', 'conversations go')} into the archive. ${stays(t())}` : `Nothing can be archived. ${stays(t())}`)), () => listOf(t().sessions)), { what: 'What would be archived' }),
      h('p.help', 'An archived conversation is out of the list and can be taken back at any time.'), outcome(run),
      h('div.row.acts', button({ title: 'Archive them', run: () => { run.run() } }, { kind: 'go', action: run, disabled: () => !trial.value?.sessions.length }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
  })
}

/** Archives what meets conditions, such as what nobody used for a while. */
function sweeping() {
  dialog('Archive old conversations', (close) => {
    const values = signal(/** @type {Record<string, string>} */ ({}))
    const filter = filtering(values, () => FilterUse.ARCHIVE, { shown: true })
    // The conditions start with what the server suggests for an archive.
    let begun = false
    effect(() => { const c = filter.kinds.value; if (c && !begun) { begun = true; values.value = Object.fromEntries(c.conditions.filter((x) => x.value && x.value !== 'false').map((x) => [x.key, x.value])) } })
    // The server asks for a condition besides the idle time, or for the word that every idle one is meant. Seeing them all listed is that.
    const every = computed(() => !filter.parsed.value?.narrowed)
    const trial = load(() => { const f = filter.filter(); return f ? SessionService.Archive({ filter: f, every: every.value, dryRun: true }) : null })
    const run = archive(filter.filter, () => every.peek(), close)
    return h('div.confirm', conditionFields(filter, values, { focus: true }), h('p.help', { role: 'status' }, () => filter.summary()),
      show(trial, (t) => h('div.stack', h('p.prose', () => (t().sessions.length ? `${count(t().sessions.length, 'conversation goes', 'conversations go')} into the archive. ${stays(t())}` : `Nothing meets these conditions. ${stays(t())}`)), () => listOf(t().sessions)), { what: 'What would be archived', idle: () => h('p.help', 'Set a condition to see what it takes.') }),
      outcome(run), h('div.row.acts', button({ title: 'Archive them', run: () => { run.run() } }, { kind: 'go', action: run, disabled: () => !trial.value?.sessions.length || trial.busy || !filter.ready() }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
  }, { wide: true })
}

/** Deletes the chosen ones one after the other, so that one that is refused says why and keeps none of the others. @param {Session[]} all @param {Does} does @param {() => void} done */
function deleting(all, does, done) {
  dialog(`Delete ${count(all.length, 'conversation')}?`, (close) => {
    const gone = signal(0), running = signal(false), stop = signal(false), wrong = signal(/** @type {{ s: Session, why: string }[]} */ ([]))
    // Each refusal shows in the list below.
    effect(() => { does.removeOne.outcome.value })
    const go = async () => {
      const by = press()
      running.value = true
      wrong.value = []
      for (const s of all) {
        if (stop.peek()) break
        const o = await actIn(by, () => does.removeOne.run(s))
        if (worked(o)) gone.update((n) => n + 1)
        else wrong.update((w) => [...w, { s, why: o.said }])
      }
      running.value = false
      done()
      if (wrong.peek().length) return
      close()
      tell({ tone: 'good', said: `${count(gone.peek(), 'conversation is', 'conversations are')} deleted.` })
    }
    return h('div.confirm', when(() => !running.value && !wrong.value.length, () => [h('p.prose', 'They go for good, each with everything it continued in and its subagents. Export them first to keep a copy.'), listOf(all)]),
      when(() => running.value, () => h('p.help', { role: 'status' }, st('run', () => `${number(gone.value)} of ${number(all.length)} deleted`))),
      when(() => !running.value && wrong.value.length > 0, () => [note('warn', () => `${number(gone.value)} deleted. ${count(wrong.value.length, 'conversation stays', 'conversations stay')}.`), h('div.taken', () => wrong.value.map((w) => h('div', h('b', named(w.s)), h('p.help', w.why))))]),
      h('div.row.acts', when(() => !wrong.value.length, () => button({ title: 'Delete them', run: () => { if (!running.peek()) go() } }, { kind: 'no', disabled: () => running.value })),
        button({ title: 'Cancel', run: () => { if (running.peek()) stop.value = true; else close() } }, { kind: 'ghost', focus: true, label: () => (running.value ? 'Stop' : wrong.value.length ? 'Close' : 'Cancel') })))
  }, { mark: 'red' })
}
