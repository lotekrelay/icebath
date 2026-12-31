// The conversations as rows: how one looks, and what the keys do on it.

import { choose, each, h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { address } from '../../core/router.js'
import { enter } from '../../core/rows.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { ongoing } from '../../link/sessions.js'
import { did, failed, words, worked } from '../../link/outcome.js'
import { special } from '../../shell/registry.js'
import { moment } from '../../ui/format.js'
import { growing } from '../../ui/list.js'
import { empty, iconButton, note, show, st } from '../../ui/parts.js'
import { copying, others } from './copying.js'
import { barWord, barred, copied, deeds, endings, keptElsewhere, shownIn, standing } from './deeds.js'
import { exporting } from './export.js'
import { reachingFurther } from './reach.js'
import { choicesAt } from './menu.js'
import { age, count, fullOf, marks, named, placeOf } from './words.js'

/** @typedef {import('./roll.js').Row} Row */
/** @typedef {import('../../gen/sessions.js').Session} Session */
/** @typedef {import('../../core/keys.js').Command} Command */
/** @typedef {{ id: string, profile: string }} At */

/** The address of a conversation. @param {Session} s */
export const linkOf = (s) => address(special.console?.id ?? 'chat', s.id, { profile: s.profile })

/** What stands in a row: the name, and under it what it does, else where it works, and how long ago that was. @param {() => Row} r @param {() => number} now */
export const line = (r, now) => [
  h('span.t', { class: () => (r().s.unread ? 'new' : '') }, () => named(r().s)),
  choose(() => !!r().hit, (hit) => (hit ? h('span.saidhit', () => marks(r().hit?.snippet ?? '').map((p) => (p.match ? h('mark', p.text) : p.text))) : null)),
  h('span.m', h('span.clip', () => {
    const { what, s, foreign, hits } = r()
    // A state and where it works both count, and the state comes first.
    return [what.word ? [st(what.mark || 'off', what.word), what.more ? ` ${what.more}` : ''] : s.depth && s.relationTitle ? s.relationTitle : placeOf(s),
      foreign ? h('span.tag.ice', { title: `It is in the profile ${s.profile}` }, `in ${s.profile}`) : null, s.archived ? h('span.tag', 'archived') : null, barWord(s) ? h('span.tag', { title: barred(s) }, barWord(s)) : null, hits ? ` ${count(hits, 'more hit')}` : null]
  }), h('span', { title: () => moment(r().hit?.time ?? r().s.updated) }, () => age(r().hit?.time ?? r().s.updated, now()))),
]

/** What the keys and the menu of a row do. @param {{ open: (to: At & { message?: number }) => void, beside: (to: At) => void, rename: (r: Row) => void, current: () => import('../chat.js').Chat }} o current is the conversation that shows. */
export function rowDeeds({ open, beside, rename, current }) {
  const ends = endings()
  const shows = () => shownIn(current())
  const does = deeds({ open, shows })
  // A search finds messages in earlier parts of a conversation too, so what opens is its newest part.
  const find = act('Open the conversation', (/** @type {Row} */ r, /** @type {() => boolean} */ _) => SessionService.Resolve({ ref: r.s.id, profile: r.s.profile, tip: true }), (a, r, still) => {
    if (!a.session) return failed('The conversation is gone.')
    if (still()) open({ id: a.session.id, profile: a.session.profile, message: r.hit?.id })
    return did()
  })
  const show_ = (/** @type {Row} */ r) => { if (r.hit) find.run(r, standing(shows)); else open({ id: r.s.id, profile: r.s.profile }) }
  /** @param {Row} r @returns {Command[]} */
  const commands = (r) => {
    const { s } = r
    const mine = () => !barred(s)
    return [
      { title: 'Open', run: () => show_(r), hidden: true },
      { title: 'Open beside', key: 'o', run: () => beside({ id: s.id, profile: s.profile }) },
      { title: 'Rename', key: 'r', when: mine, run: () => rename(r) },
      { title: s.pinned ? 'Unpin' : 'Pin', key: 'p', when: mine, run: () => { does.mark.run(s, { pinned: !s.pinned }) } },
      { title: s.archived ? 'Take out of the archive' : 'Archive', key: 'a', when: mine, run: () => { does.mark.run(s, { archived: !s.archived }) } },
      { title: s.unread ? 'Mark as read' : 'Mark as unread', key: 'u', when: mine, run: () => { does.mark.run(s, s.unread ? { read: true } : { unread: true }) } },
      { title: 'Branch', key: 'b', run: () => { does.branch.run(s) } },
      { title: 'Export', key: 'e', run: () => exporting([s]) },
      { title: 'Copy to another profile', when: () => others(s).length > 0, run: () => copying(s, { open, shows }) },
      { title: 'Copy the ID', key: 'y', run: () => { copied(s.id, 'The ID') } },
      { title: 'Stop running it', key: 's', when: () => !!ongoing.value?.sessions.some((l) => l.sessionId === s.id) && !keptElsewhere(s), run: () => { ends.shut.run({ id: s.id, profile: s.profile }, () => { const c = current(); if (c.id === s.id && c.profile === s.profile) open({ id: '', profile: '' }) }) } },
      { title: 'Delete', key: 'Delete', danger: true, when: () => !keptElsewhere(s), run: () => { does.remove.run(s) } },
    ].map((c) => ({ group: 'A conversation in the list', hidden: true, ...c }))
  }
  return { does, show: show_, commands }
}

/**
 * The list with its headings.
 * @param {{ all: ReturnType<typeof import('./roll.js').roll>, now: () => number, current: () => import('../chat.js').Chat, open: (to: At & { message?: number }) => void, beside: (to: At) => void,
 *   ref: (el: HTMLElement) => void, narrowed: () => boolean }} o
 */
export function rows({ all, now, current, open, beside, ref, narrowed }) {
  /** The row the person renames, and the new name. */
  const naming = signal(/** @type {{ key: string } | null} */ (null)), name = signal('')
  /** The row with the focus, and its place, so the next one takes over when it goes. */
  const at = signal(''), place = { i: -1 }
  /** @type {HTMLElement} */
  let el
  const { does, show: show_, commands } = rowDeeds({ open, beside, current, rename: (r) => { name.value = named(r.s) === r.s.title ? r.s.title : ''; does.rename.clear(); naming.value = { key: r.key } } })
  // A refusal stands under the conversation it is about, until something else is done with one.
  const refused = signal(/** @type {{ id: string, said: string } | null} */ (null))
  for (const a of [does.mark, does.branch]) {
    let id = ''
    effect(() => { if (a.args.value) id = a.args.value[0].id; const o = a.outcome.value; untrack(() => { if (a.pending.peek()) refused.value = null; else if (o?.tone === 'bad') refused.value = { id, said: told(words(o)) }; else if (o?.said) tell({ tone: o.tone, said: o.said }) }) })
  }
  // The list holds still while a name is written in it.
  /** @type {readonly Row[]} */
  let held = []
  const listed = computed(() => (naming.value ? held : (held = all.rows.value)))
  const { some, end, more } = growing(() => listed.value)
  const further = reachingFurther({ some, more }, () => listed.value, all.grow)
  const present = () => listed.value.find((r) => r.key === at.value)
  useCommands(() => { const r = present(); return r && !naming.value ? [...commands(r), { title: 'What can be done with it', key: 'm', group: 'A conversation in the list', hidden: true, run: () => { const row = document.activeElement?.closest('.sessrow'); if (row) offer(row, r) } }] : [] })
  const offer = (/** @type {Element} */ el, /** @type {Row} */ r) => choicesAt(el, `What can be done with ${named(r.s)}`, [{ list: commands(r) }], keptElsewhere(r.s))
  const rowsOf = () => /** @type {HTMLElement[]} */ ([...el.querySelectorAll('[data-row]')])
  effect(() => {
    listed.value
    if (!untrack(() => at.value)) return
    queueMicrotask(() => {
      if (document.activeElement && document.activeElement !== document.body) return
      const next = rowsOf()[Math.min(place.i, rowsOf().length - 1)]
      if (next) enter(next)
    })
  })
  const lines = () => {
    let last = ''
    /** @type {{ k: string, head?: string, r?: Row }[]} */
    const out = []
    for (const r of some.value) { if (r.group !== last) { last = r.group; out.push({ k: `head ${last}`, head: last }) } out.push({ k: r.key, r }) }
    return out
  }
  const save = async (/** @type {Row} */ r) => {
    const o = await does.rename.run(r.s, name.peek().trim())
    if (worked(o) && naming.peek()?.key === r.key) back(r.key)
  }
  const back = (/** @type {string} */ key) => { naming.value = null; queueMicrotask(() => { const row = rowsOf().find((x) => x.dataset.key === key); if (row) enter(row) }) }
  const last = h('button.btn.sm.ghost', { type: 'button', hidden: () => !all.more(), onclick: () => all.grow() }, 'Show earlier ones')
  const seen = new IntersectionObserver((entries) => { if (entries.some((x) => x.isIntersecting)) all.grow() }, /** @type {any} */ ({ rootMargin: '600px', scrollMargin: '600px' }))
  seen.observe(last)
  onCleanup(() => seen.disconnect())

  return [
    () => { const e = all.searched() ? all.titles.error ?? all.texts.error : null; return e ? note('warn', h('strong', 'Not everything could be searched.'), ' ', e.message, ' ', h('button.link', { type: 'button', onclick: () => { all.titles.reload(); all.texts.reload() } }, 'Try again')) : null },
    show(all.list, () => h('nav.nav.sessions', {
      'data-rows': '', 'aria-label': 'Conversations', ref: (/** @type {HTMLElement} */ x) => { el = x; ref(x) },
      onfocusin: further,
      onfocusout: (/** @type {FocusEvent} */ e) => { if (e.relatedTarget && !el.contains(/** @type {Node} */ (e.relatedTarget)) && !(/** @type {Element} */ (e.relatedTarget)).closest('.popbox,.scrim')) at.value = '' },
    }, each(lines, (l) => l.k, (l) => {
      const { head } = l.peek()
      if (head) return h('div.label.plain', head)
      const r = () => /** @type {Row} */ (l.value.r)
      return h('div.sessrow', { onfocusin: () => { at.value = untrack(r).key; place.i = rowsOf().findIndex((x) => x.dataset.key === untrack(r).key) } },
        choose(() => naming.value?.key === r().key, (writes) => (writes ? pen(untrack(r)) : h('a.sess', {
          href: () => linkOf(r().s), 'data-row': '', data: { key: () => r().key }, tabindex: -1, title: () => fullOf(r().s), 'aria-current': () => (r().s.id === current().id ? 'page' : null),
          onclick: (/** @type {MouseEvent} */ e) => {
            if (e.ctrlKey || e.metaKey) return
            e.preventDefault()
            const now_ = untrack(r)
            if (e.shiftKey || e.altKey) beside({ id: now_.s.id, profile: now_.s.profile })
            else show_(now_)
          },
        }, line(r, now)))),
        () => { const o = refused.value; return o?.id === r().s.id ? h('p.e.rowsaid', { role: 'alert' }, o.said) : null },
        when(() => naming.value?.key !== r().key, () => iconButton('more', `What can be done with ${named(untrack(r).s)}`, (e) => offer(/** @type {Element} */ (e.currentTarget), untrack(r)), { tabindex: -1, 'aria-haspopup': 'menu', 'aria-label': () => `What can be done with ${named(r().s)}`, title: () => `What can be done with ${named(r().s)}` })))
    }, () => () => (all.searching() || all.list.state === 'loading' ? h('p.help.pad', st('run', 'Searching'))
      : all.searched() ? (all.titles.error || all.texts.error ? null : empty('Nothing found', narrowed() ? 'No conversation the filter lets through has these words.' : 'No conversation has these words, in its title or in what was said.'))
        : narrowed() ? empty('Nothing fits the filter', 'No conversation meets all of its conditions.') : empty('No conversations', 'Each one you start is kept here.'))), end, last), { what: 'The conversations' }),
  ]

  /** A refusal with names in place of the IDs of listed conversations. @param {string} said */
  function told(said) { return untrack(() => listed.value).reduce((text, x) => text.replaceAll(x.s.id, `“${named(x.s)}”`), said) }

  /** The name of a conversation while the person writes it. @param {Row} r */
  function pen(r) {
    /** @type {HTMLInputElement} */
    let field
    queueMicrotask(() => { field.focus(); field.select() })
    return h('form.sess.pen', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); save(r) } },
      h('input.in', { ref: (/** @type {any} */ x) => { field = x }, 'aria-label': 'New name', value: name, autocomplete: 'off', spellcheck: false, 'aria-busy': () => (does.rename.pending.value ? 'true' : null),
        oninput: (/** @type {any} */ e) => { name.value = e.target.value; does.rename.clear() },
        onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); back(r.key) } } }),
      () => { const o = does.rename.outcome.value; return h('p', { class: o?.tone === 'bad' ? 'e' : 'help' }, o?.tone === 'bad' ? told(words(o)) : 'Enter saves it. Esc keeps the old name.') })
  }
}

