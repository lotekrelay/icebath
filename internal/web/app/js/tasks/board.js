// The board the agent works from. Every column always shows: one with cards has its place, and an empty or a quiet one is folded to a labelled
// spine. A card moves with the pointer or with the keys, and both ask the same question. A card opens beside the columns.

import { choose, each, h, when } from '../core/dom.js'
import { nameOf, useCommands } from '../core/keys.js'
import { enter } from '../core/rows.js'
import { computed, effect, onCleanup, signal, untrack } from '../core/signal.js'
import { choice } from '../core/store.js'
import { tell } from '../link/link.js'
import { layout, placeNav, title } from '../shell/layout.js'
import { settingsForm } from '../settingsform/form.js'
import { search, segments, choices } from '../ui/fields.js'
import { ago, moment, when as shownTime } from '../ui/format.js'
import { icon } from '../ui/icons.js'
import { intoList } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, empty, note, show, skeleton, st } from '../ui/parts.js'
import { boardsView, newBoard } from './boards.js'
import { bulkDialog, archiveAll } from './bulk.js'
import { cardPanel } from './card.js'
import { creating } from './create.js'
import { boards, openDesk } from './desk.js'
import { assignDialog, removing, take } from './moves.js'
import { holder, media, pagesLine, priority } from './parts.js'
import { planning, planDialog, swarmDialog } from './planning.js'
import { activityView, upkeepView, warningsView, workersView } from './upkeep.js'

/** @typedef {import('../gen/plugins_kanban.js').Row} Row */
/** @typedef {import('../gen/plugins_kanban.js').Column} Column */
/** @typedef {import('./desk.js').BoardDesk} BoardDesk */
/** @typedef {import('../core/dom.js').Child} Child */

/** Columns that fold beside an open card: nobody works in them and nothing in them waits. */
const QUIET = ['triage', 'todo', 'scheduled', 'done', 'archived']
/** How many cards of a column show before the rest is asked for. */
const SOME = 30

/** @param {import('../shell/registry.js').Visit} visit */
export function boardPage(visit) {
  const asked = visit.param('board'), view = visit.param('view'), archived = visit.param('archived'), who = visit.param('who')
  const project = visit.param('project'), tenant = visit.param('tenant'), sort = visit.param('sort')
  const desk = openDesk({ asked, archived: () => archived.value === 'yes', query: () => ({ project: project.value, tenant: tenant.value, sort: sort.value }) })
  const query = signal('')
  const picked = signal(/** @type {Set<string>} */ (new Set())), picking = signal(false)
  const narrow = media('(max-width: 700px)')
  const name = () => desk.board()?.name || desk.slug.value || 'Board'
  effect(() => { if (visit.shown.value) title.value = name() })
  /** What stays in the address while a card opens and closes. */
  const kept = () => Object.fromEntries(['board', 'archived', 'who', 'project', 'tenant', 'sort', 'column'].map((k) => [k, visit.param(k).value]))
  const open = (/** @type {string} */ id) => visit.go(id, untrack(kept))
  const create = () => creating({ desk: talk, state: desk, open })
  const talk = { board: () => desk.slug.peek(), label: desk.label, touch: desk.touch, assignees: () => desk.assignees() }
  const views = () => [{ value: '', title: 'Cards' }, { value: 'workers', title: 'Workers', count: () => desk.workers.value?.workers.length || null }, { value: 'warnings', title: 'Warnings' }, { value: 'activity', title: 'Activity' },
    { value: 'planning', title: 'Planning' }, { value: 'upkeep', title: 'Upkeep' }, { value: 'boards', title: 'Boards' }, { value: 'settings', title: 'Settings' }]
  const switcher = (/** @type {Element} */ at) => menu(at, () => [
    ...(boards.value?.boards ?? []).filter((b) => !b.archived).map((b) => ({ title: `${b.name || b.slug}${b.current ? ' · in use' : ''}`, run: () => { visit.go('', { board: b.slug }) } })),
    { title: 'New board', run: () => newBoard((slug) => visit.go('', { board: slug })) },
    { title: 'All boards', run: () => { visit.go('', { board: asked.value, view: 'boards' }) } },
  ])
  const more = (/** @type {Element} */ at) => menu(at, () => [
    { title: picking.value ? 'Stop choosing cards' : 'Choose several cards', run: () => { picking.value = !picking.value; picked.value = new Set() } },
    { title: 'Filter and sort', run: () => narrowing({ desk, archived, project, tenant, sort }) },
    { title: archived.value ? 'Hide the archive' : 'Show the archive', run: () => { archived.value = archived.value ? '' : 'yes' } },
    { title: 'Plan the cards in Triage', run: () => planDialog(talk) }, { title: 'New swarm', run: () => swarmDialog(talk, open) },
    ...views().slice(1).map((v) => ({ title: v.title, run: () => { visit.go('', { board: asked.value, view: v.value }) } })),
  ])
  const filtered = () => [archived.value ? 'with the archive' : '', project.value ? 'one project' : '', tenant.value ? `tenant ${tenant.value}` : '', sort.value ? 'sorted' : ''].filter(Boolean).join(', ')

  const head = h('div.ph', h('div.crumb', h('h1', name), h('button.icon', { type: 'button', 'aria-label': 'Change the board', title: 'Change the board', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => switcher(e.currentTarget) }, icon('down'))),
    choose(() => view.value, (now) => (now ? [h('span.grow'), h('span.viewseg', segments({ label: 'About the board', value: view, options: views })), h('span.viewpick', choices({ value: view, label: 'About the board', options: () => views().map((v) => ({ value: v.value, title: v.title })) }))] : [
      h('div.findcards', search({ value: query, label: 'Filter cards', ondown: () => intoList(document.querySelector('.page:not([hidden]) .board')) })),
      () => (desk.assignees().length > 1 ? h('span.who', desk.assignees().length < 5
        ? segments({ label: 'Whose cards', value: who, options: () => [{ value: '', title: 'Everyone' }, ...desk.assignees().map((a) => ({ value: a, title: `@${a}` }))] })
        : choices({ value: who, label: 'Whose cards', options: () => [{ value: '', title: 'Everyone' }, ...desk.assignees().map((a) => ({ value: a, title: `@${a}` }))] })) : null),
      () => (filtered() ? h('span.tag.ice.who', filtered()) : null),
      h('span.grow'),
      () => { const n = desk.workers.value?.workers.length ?? 0; return n ? h('a.working', { href: visit.link('', { board: asked.value, view: 'workers' }) }, st('run', `${n} working`)) : null },
      h('button.btn', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => more(e.currentTarget) }, 'More'),
      button({ title: 'New task', key: 'n', run: create }, { kind: 'go' }),
    ])))

  /** The cards of the board before this one stay until the next answer came, and say nothing about this one. */
  const other = () => !!desk.tasks.value && desk.tasks.value.board !== desk.slug.value
  const cards = () => when(other, () => () => (desk.tasks.state === 'broken' ? h('div.empty.broken', { role: 'alert' }, h('h3', st('fail', 'The cards could not be read')), h('p.help', desk.tasks.error?.message ?? ''), button({ title: 'Try again', run: () => desk.tasks.reload() })) : h('div.board.waitcols', skeleton(6))), () => show(desk.tasks, (now) => {
    const shown = (/** @type {Row} */ t) => (!who.value || t.assignee === who.value) && (!query.value || `${t.title} ${t.id} ${t.assignee} ${t.project} ${t.body}`.toLowerCase().includes(query.value.trim().toLowerCase()))
    return [bars({ desk, talk, now, picked, picking, visit, who }), columns({ desk, talk, visit, kept, narrow, picked, picking, columns: () => now().columns, tasks: () => now().tasks.filter(shown), create, filtered: () => !!query.value || !!who.value, unfilter: () => { query.value = ''; who.value = '' } })]
  }, { what: 'The cards', loading: () => h('div.board.waitcols', skeleton(6)) }))

  const main = h('div.desk', { class: { withcard: () => !!visit.item.value && !view.value } },
    h('div.deskmain', head, show(boards, () => choose(() => view.value, (now) => {
      switch (now) {
        case 'workers': return workersView(desk, visit)
        case 'warnings': return warningsView(desk, talk, visit)
        case 'activity': return activityView(desk, visit)
        case 'planning': return planning(talk)
        case 'upkeep': return upkeepView(desk, visit)
        case 'boards': return boardsView(desk, visit)
        case 'settings': return settingsForm({ visit })
      }
      return cards()
    }), { what: 'The boards' })),
    choose(() => (view.value ? '' : visit.item.value), (id) => (id ? cardPanel({ id, desk, talk, visit, open }) : null)))
  return layout({ sideLabel: 'Tasks', side: placeNav(), head: pagesLine(), main })
}

/** What stands over the columns: the cards that were chosen, else why cards wait.
 * @param {{ desk: BoardDesk, talk: import('./moves.js').Desk, now: () => import('../gen/plugins_kanban.js').TasksResponse, picked: import('../core/signal.js').Signal<Set<string>>, picking: import('../core/signal.js').Signal<boolean>, visit: import('../shell/registry.js').Visit, who: { value: string } }} o */
function bars({ desk, talk, now, picked, picking, visit }) {
  const several = archiveAll(talk, picked)
  const rows = () => now().tasks.filter((t) => picked.value.has(t.id))
  return h('div.bars', when(() => picking.value || picked.value.size > 0, () => h('div.pickbar', { role: 'group', 'aria-label': 'The chosen cards' }, h('b', () => (picked.value.size ? `${picked.value.size} chosen` : 'Choose cards with Space or a click')), h('span.grow'),
    button({ title: 'Change them', key: 'e', run: () => bulkDialog(desk, talk, untrack(rows), picked) }, { small: true, kind: 'go', disabled: () => !picked.value.size }),
    button({ title: 'Archive them', run: () => { several.run(untrack(rows)) } }, { small: true, kind: 'no', action: several, disabled: () => !picked.value.size }),
    button({ title: 'Done', run: () => { picked.value = new Set(); picking.value = false } }, { small: true, kind: 'ghost' }))),
  choose(() => [...now().waits, now().stuck].filter(Boolean).join('\n'), (why) => (why && now().tasks.some((t) => t.status === 'ready' && !t.live) ? note('warn', h('div.row.apart.waits', h('div', why.split('\n').map((line) => h('div', line))),
    h('div.row', h('a.btn.sm', { href: visit.link('', { board: desk.slug.value, view: 'planning' }) }, 'Who takes them'), h('a.btn.sm.ghost', { href: visit.link('', { board: desk.slug.value, view: 'settings' }) }, 'Settings')))) : null)))
}

/**
 * @param {{ desk: BoardDesk, talk: import('./moves.js').Desk, visit: import('../shell/registry.js').Visit, kept: () => Record<string, string>, narrow: import('../core/signal.js').Signal<boolean>, picked: import('../core/signal.js').Signal<Set<string>>, picking: import('../core/signal.js').Signal<boolean>,
 *   columns: () => Column[], tasks: () => Row[], create: () => void, filtered: () => boolean, unfilter: () => void }} o
 */
function columns({ desk, talk, visit, kept, narrow, picked, picking, columns: all, tasks, create, filtered, unfilter }) {
  /** Columns the person folded or unfolded, over what the board does by itself. */
  const folds = choice('board folds', /** @type {Record<string, boolean>} */ ({}))
  const opened = signal(/** @type {string[]} */ ([]))
  /** The card with the focus, and the one that was picked up with the column it would go to. */
  const on = signal(''), held = signal(''), over = signal('')
  const only = visit.param('column')
  const remove = removing(talk)
  /** Whether a card has the stop of the Tab key, so arriving leads to the first card and not to a folded column. */
  let stopped = false
  /** @type {HTMLElement} */
  let el
  const of = computed(() => {
    /** @type {Map<string, Row[]>} */
    const by = new Map(all().map((c) => [c.key, []]))
    for (const t of tasks()) by.get(t.status)?.push(t)
    return by
  })
  const byId = (/** @type {string} */ id) => tasks().find((t) => t.id === id)
  const mine = () => { const t = byId(on.value); return t ?? null }
  const selected = computed(() => byId(visit.item.value)?.status ?? '')
  const folded = (/** @type {string} */ key) => {
    if (narrow.value || opened.value.includes(key)) return false
    if (visit.item.value && QUIET.includes(key)) return key !== selected.value
    return folds.value[key] ?? !of.value.get(key)?.length
  }
  /** The column a phone shows: the one that was chosen, that of the open card, or the first with something in it. */
  const single = computed(() => only.value || selected.value || all().find((c) => of.value.get(c.key)?.length)?.key || all()[0]?.key || '')
  /** The moves that take a card into a column. @param {Row | null | undefined} t @param {string} key */
  const ways = (t, key) => (t ? t.moves.filter((m) => m.to === key && t.status !== key) : [])
  const cardEl = (/** @type {string} */ id) => /** @type {HTMLElement | null} */ (el.querySelector(`[data-card="${CSS.escape(id)}"]`))

  // A card that changed its column is drawn again there, and the person who stood on it goes with it.
  effect(() => {
    of.value
    untrack(() => { if (on.peek() && visit.shown.value) queueMicrotask(back) })
  })

  /** Puts the focus back on the card the person stood on, when nothing else has it. */
  const back = () => { const at = document.activeElement; if (!on.peek() || (at && at !== document.body && at !== el)) return; const card = cardEl(on.peek()); if (card) enter(card) }
  const pickUp = () => { const t = untrack(mine); if (!t) return; if (picking.peek()) return toggle(t.id); held.value = t.id; over.value = t.status }
  /** Lets go of the card. A phone goes back to the column it is in. */
  const letGo = () => { const t = byId(held.peek()); if (t && narrow.peek()) only.value = t.status; held.value = ''; over.value = ''; queueMicrotask(back) }
  const toggle = (/** @type {string} */ id) => { picked.update((was) => { const next = new Set(was); if (!next.delete(id)) next.add(id); return next }) }
  /** @param {string} id @param {string} key */
  const drop = (id, key) => {
    letGo()
    const t = byId(id)
    if (!t || t.status === key) return
    const moves = ways(t, key)
    if (!moves.length) return void tell({ tone: 'warn', said: desk.shut(t.status, key) })
    take(talk, t, moves, () => { if (narrow.peek()) only.value = key })
  }
  const step = (/** @type {number} */ by) => {
    const t = byId(held.peek()), keys = all().map((c) => c.key)
    if (!t) return
    let i = keys.indexOf(over.peek())
    do i += by; while (keys[i] && keys[i] !== t.status && !ways(t, keys[i]).length)
    if (!keys[i]) return
    over.value = keys[i]
    // A phone shows one column, so the card is out of sight while it moves and the board itself hears the keys.
    if (narrow.peek()) { el.focus(); only.value = keys[i] }
    queueMicrotask(() => el.querySelector(`[data-col="${keys[i]}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' }))
  }
  /** Goes to the card or the spine beside the present one. @param {HTMLElement} from @param {string} key */
  const walk = (from, key) => {
    const col = /** @type {HTMLElement} */ (from.closest('[data-col]'))
    if (key === 'ArrowDown' || key === 'ArrowUp') {
      const rows = /** @type {HTMLElement[]} */ ([...col.querySelectorAll('[data-row]')])
      const to = rows[rows.indexOf(from) + (key === 'ArrowDown' ? 1 : -1)]
      if (to) enter(to)
      return
    }
    const by = key === 'ArrowRight' ? 1 : -1
    if (narrow.peek()) {
      const keys = all().map((c) => c.key), next = keys[keys.indexOf(single.peek()) + by]
      if (!next) return
      only.value = next
      queueMicrotask(() => { const row = /** @type {HTMLElement | null} */ (el.querySelector(`[data-col="${next}"] [data-row]`)); if (row) enter(row) })
      return
    }
    const y = from.getBoundingClientRect().top
    for (let c = /** @type {any} */ (by > 0 ? col.nextElementSibling : col.previousElementSibling); c; c = by > 0 ? c.nextElementSibling : c.previousElementSibling) {
      if (c.matches('[data-row]')) return enter(c)
      const rows = /** @type {HTMLElement[]} */ ([...c.querySelectorAll('[data-row]')])
      if (rows.length) return enter(rows.reduce((a, b) => (Math.abs(b.getBoundingClientRect().top - y) < Math.abs(a.getBoundingClientRect().top - y) ? b : a)))
    }
  }

  const free = () => !!on.value && !held.value && !!mine()
  useCommands(() => [
    { title: 'Open the card', key: 'Enter', group: 'On a card', hidden: true, when: free, run: () => visit.go(on.peek(), kept()) },
    { title: 'Pick the card up, and put it down', key: 'Space', group: 'On a card', hidden: true, when: free, run: pickUp },
    { title: 'Move the card', key: 'm', group: 'On a card', when: free, run: () => { const at = cardEl(on.peek()), t = untrack(mine); if (at && t) menu(at, () => t.moves.map((m) => ({ title: `${m.title}: ${desk.label(m.to)}`, danger: m.to === 'archived', run: () => { take(talk, t, [m]) } }))) } },
    { title: 'Assign the card', key: 'a', group: 'On a card', when: free, run: () => { const t = untrack(mine); if (t) assignDialog(talk, t) } },
    { title: 'Choose the card with others', key: 'x', group: 'On a card', when: free, run: () => toggle(on.peek()) },
    { title: 'Archive the card, or delete it from the archive', key: 'Delete', group: 'On a card', danger: true, when: free, run: () => { const t = untrack(mine); if (t) remove.run(t) } },
  ])

  /** @param {KeyboardEvent} e */
  const keys = (e) => {
    const row = /** @type {HTMLElement | null} */ (e.target instanceof Element ? e.target.closest('[data-row]') : null), key = nameOf(e)
    if (held.peek()) {
      if (key === 'ArrowRight' || key === 'ArrowLeft') step(key === 'ArrowRight' ? 1 : -1)
      else if (key === 'Enter' || key === 'Space') drop(held.peek(), over.peek())
      else if (key === 'Escape') letGo()
      else if (key === 'Tab') { letGo(); return }
      e.preventDefault()
      return
    }
    if (row && /^Arrow/.test(key)) { e.preventDefault(); walk(row, key) }
  }
  const leave = (/** @type {FocusEvent} */ e) => { if (e.relatedTarget && !el.contains(/** @type {Node} */ (e.relatedTarget))) { on.value = ''; letGo() } }
  onCleanup(letGo)

  const nothing = () => !tasks().length
  return [
    h('div.colstrip', segments({ label: 'Columns', value: { get value() { return single.value }, set value(v) { only.value = v } }, options: () => all().map((c) => ({ value: c.key, title: c.label, count: () => of.value.get(c.key)?.length || null })) })),
    when(nothing, () => (untrack(filtered) ? empty('No card fits the filter', null, button({ title: 'Show every card', run: unfilter })) : empty('No task yet', 'A task is a card the agents work on by themselves. Give it a title and an assignee, and it starts.', button({ title: 'New task', run: create }, { kind: 'go', focus: true })))),
    h('div.board', { ref: (/** @type {any} */ x) => { el = x }, role: 'group', 'aria-label': 'Cards', tabindex: -1, 'data-rows': '', 'data-focus': () => (visit.item.value ? null : ''), class: { tight: () => !!visit.item.value, picking: () => picking.value || picked.value.size > 0 }, onkeydown: keys, onfocusout: leave,
      style: { '--cols': () => all().map((c) => (narrow.value ? (single.value === c.key ? 'minmax(0,1fr)' : '0') : folded(c.key) ? '40px' : 'minmax(0,1fr)')).join(' ') } },
    each(all, (c) => c.key, (c) => {
      const key = c.peek().key
      const list = () => of.value.get(key) ?? []
      const way = () => { const t = byId(held.value); return t ? (t.status === key ? 'home' : ways(t, key).length ? 'open' : 'shut') : '' }
      const most = signal(SOME)
      const pointer = {
        ondragover: (/** @type {DragEvent} */ e) => { if (held.peek() && untrack(way) !== 'shut') { e.preventDefault(); over.value = key } },
        ondrop: (/** @type {DragEvent} */ e) => { if (!held.peek()) return; e.preventDefault(); drop(held.peek(), key) },
      }
      return choose(() => (narrow.value && single.value !== key ? 'away' : folded(key) ? 'spine' : 'column'), (as) => {
        if (as === 'away') return h('section.away', { hidden: true, 'data-col': key })
        if (as === 'spine') {
          return h('button.col.spine', { type: 'button', 'data-row': '', tabindex: -1, 'data-col': key, class: { over: () => over.value === key && way() === 'open', refuse: () => way() === 'shut' }, title: `Show ${c.peek().label}`, ...pointer,
            onclick: () => { opened.update((o) => [...o, key]); folds.update((f) => ({ ...f, [key]: false })) } },
          h('span', () => c.value.count), h('b', () => c.value.label), h('span.ticks', { 'aria-hidden': 'true' }, () => list().slice(0, 8).map((t) => h('i', { class: t.blockKind === 'needs_input' ? 'need' : '' }))))
        }
        return h('section.col', { class: { [key]: true, over: () => over.value === key && way() === 'open', refuse: () => way() === 'shut' }, 'data-col': key, 'aria-label': () => c.value.label, ...pointer },
          h('header', h('b', () => c.value.label), h('span', () => (list().length === c.value.count ? c.value.count : `${list().length} of ${c.value.count}`)), h('span.grow'),
            () => (!narrow.value && (opened.value.includes(key) || !list().length) ? h('button.icon.fold', { type: 'button', 'aria-label': `Fold ${c.value.label}`, title: 'Fold it', onclick: () => { opened.update((o) => o.filter((k) => k !== key)); folds.update((f) => ({ ...f, [key]: true })) } }, icon('close')) : null)),
          when(() => way() === 'shut', () => h('p.nope', () => desk.shut(byId(held.value)?.status ?? '', key))),
          h('div.cards',
            when(() => over.value === key && way() === 'open', () => h('div.slot', () => { const m = ways(byId(held.value), key)[0]; return m ? [h('b', m.title), ' ', m.about] : null })),
            each(() => list().slice(0, most.value), (t) => t.id, (t) => card(t)),
            () => (list().length > most.value ? h('button.btn.sm.ghost', { type: 'button', onclick: () => { most.update((n) => n + 100) } }, `${list().length - most.value} more`) : null)))
      })
    })),
    h('p.sr', { 'aria-live': 'polite' }, () => (held.value && over.value ? `${byId(held.value)?.title}: ${desk.label(over.value)}. Enter puts it there, Escape puts it back.` : '')),
  ]

  /** @param {{ readonly value: Row, peek(): Row }} t */
  function card(t) {
    const id = t.peek().id, first = !stopped
    stopped = true
    const asks = () => t.value.status === 'blocked' && t.value.blockKind === 'needs_input'
    return h('div.card', {
      role: 'button', 'data-row': '', tabindex: first ? 0 : -1, 'data-card': id, draggable: 'true', 'aria-current': () => (visit.item.value === id ? 'true' : null), 'aria-pressed': () => (picking.value || picked.value.size ? String(picked.value.has(id)) : null),
      class: { need: asks, 'sel-card': () => visit.item.value === id, gap: () => held.value === id, chosen: () => picked.value.has(id) },
      onfocus: () => { on.value = id },
      onclick: (/** @type {MouseEvent} */ e) => { if (picking.peek() || picked.peek().size || e.ctrlKey || e.metaKey || e.shiftKey) toggle(id); else visit.go(id, kept()) },
      ondragstart: (/** @type {DragEvent} */ e) => { e.dataTransfer?.setData('text/plain', t.peek().title); if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'; setTimeout(() => { held.value = id; over.value = t.peek().status }) },
      ondragend: () => { if (held.peek() === id) letGo() },
    }, () => (asks() ? h('i.cut') : null), h('p', () => (picking.value || picked.value.size ? h('span.check', { 'aria-hidden': 'true', class: picked.value.has(id) ? 'yes' : '' }) : null), () => t.value.title), () => why(desk, t.value), h('div.ft', h('span.clip', () => (t.value.assignee ? `@${t.value.assignee}` : 'nobody yet')), () => priority(t.value.priority)))
  }
}

/** The line under a title that says how a card stands. @param {BoardDesk} desk @param {Row} t @returns {Child} */
export function why(desk, t) {
  const line = (/** @type {import('../ui/parts.js').Mark} */ mark, /** @type {string} */ text, tone = '') => h('div.wh', { class: tone }, mark ? h('span.st', { class: mark, 'aria-hidden': 'true' }) : null, h('span', text))
  switch (t.status) {
    case 'blocked': {
      const said = desk.reason(t.id) || t.lastError
      if (t.blockKind === 'needs_input') return line('need', said || 'Waits for your answer', 'asks')
      return line('warn', said || 'Blocked')
    }
    case 'running': return t.live ? line('run', desk.doing(t.id) || 'A worker is on it') : desk.worker(t.id)?.run?.claim ? line('on', `${holder(desk.worker(t.id)?.run?.claim)} works on it by hand`) : line('warn', 'No worker is on it')
    case 'scheduled': return h('div.wh', { title: moment(t.until) }, t.until ? `Wakes ${shownTime(t.until)}${t.until.toDateString() === new Date().toDateString() ? '' : `, ${t.until.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`}` : 'Waits until somebody unblocks it')
    case 'done': return t.result ? line('done', t.result) : null
    case 'archived': return null
  }
  if (t.failures) return line('warn', `Failed ${t.failures === 1 ? 'once' : `${t.failures} times`}${t.lastError ? `: ${t.lastError}` : ''}`)
  if (t.parents && t.status !== 'ready') return line('', `Waits for ${t.parents} other ${t.parents === 1 ? 'card' : 'cards'}`)
  if (t.status === 'ready' && !t.assignee) return line('warn', 'It has no assignee')
  return line('', `Added ${ago(t.created)}`)
}

/** Narrows and sorts the cards on the server. @param {{ desk: BoardDesk, archived: { value: string }, project: { value: string }, tenant: { value: string }, sort: { value: string } }} o */
function narrowing({ desk, archived, project, tenant, sort }) {
  const tenants = () => [...new Set((desk.tasks.value?.tasks ?? []).map((t) => t.tenant).filter(Boolean))]
  const orders = { '': 'Most urgent first', priority: 'Least urgent first', created: 'Oldest first', 'created-desc': 'Newest first', updated: 'Changed last', 'completed-desc': 'Finished last', assignee: 'Assignee', title: 'Title' }
  dialog('Filter and sort', (close) => h('div.confirm.form',
    h('div.f', h('div.flabel', 'Project'), choices({ value: project, label: 'Project', focus: true, options: () => [{ value: '', title: 'Every card' }, { value: 'none', title: 'Without a project' }, ...(desk.tasks.value?.projects ?? []).map((p) => ({ value: p.id, title: p.name }))] })),
    () => (tenants().length || tenant.value ? h('div.f', h('div.flabel', 'Tenant'), choices({ value: tenant, label: 'Tenant', options: () => [{ value: '', title: 'Every tenant' }, ...[...new Set([...tenants(), ...(tenant.value ? [tenant.value] : [])])].map((t) => ({ value: t, title: t }))] })) : null),
    h('div.f', h('div.flabel', 'Order'), choices({ value: sort, label: 'Order', options: () => Object.entries(orders).map(([value, name]) => ({ value, title: name })) })),
    h('div.f', h('div.flabel', 'Archive'), choices({ value: archived, label: 'Archive', options: () => [{ value: '', title: 'Leave archived cards out' }, { value: 'yes', title: 'Show them in a column' }] })),
    h('div.row.acts', button({ title: 'Done', run: close }, { kind: 'go' }), button({ title: 'Show every card', run: () => { project.value = ''; tenant.value = ''; sort.value = ''; archived.value = '' } }, { kind: 'ghost' }))))
}
