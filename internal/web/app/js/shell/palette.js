// Search everything: what waits, pages, settings, conversations and commands. It leads to what is chosen. A setting is changed
// on its page, never from here.

import { each, h } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { settled } from '../core/settled.js'
import { commands, shownKey } from '../core/keys.js'
import { choice } from '../core/store.js'
import { address, go } from '../core/router.js'
import { SessionService } from '../gen/sessions.js'
import { SlashService } from '../gen/slash.js'
import { load } from '../link/load.js'
import { SURFACE } from '../link/host.js'
import { waiting } from '../link/queue.js'
import { finding } from '../settingsform/form.js'
import { found } from '../settingsform/row.js'
import { schema } from '../settingsform/schema.js'
import { shownValue } from '../settingsform/editors.js'
import { overlay, overlays } from '../ui/overlay.js'
import { ago } from '../ui/format.js'
import { icon } from '../ui/icons.js'
import { kbd, note, st } from '../ui/parts.js'
import { aboutOf, titleOf } from '../ui/request.js'
import { openChat, settingLink } from './nav.js'
import { allPages, places, special } from './registry.js'
import { nextRequest } from './requests.js'

/** Where the person went last, the newest first. */
export const recent = choice('recent pages', /** @type {{ href: string, title: string }[]} */ ([]))

/** @typedef {{ id: string, group: string, mark: any, title: string, about?: string, value?: any, key?: string, run: () => void }} Entry */

/** @param {string} [first] What is searched for at once. */
export function palette(first = '') {
  if (overlays.peek().length) return
  // The commands of the page rest as soon as something lies over it, so they are read before.
  const own = untrack(commands).filter((c) => !c.hidden)
  overlay((close) => {
    const { listed, byKey, source, sections } = schema()
    const query = signal(first)
    const asked = settled(() => query.value.trim(), 160)
    const slash = load(() => SlashService.List({ surface: SURFACE }), { name: 'The commands' })
    const settings = finding(() => query.value)
    const chats = load(() => (special.console ? SessionService.List({ filter: { search: asked.value ?? '', limit: asked.value ? 6 : 5, picker: true } }) : null), { name: 'The conversations' })
    const texts = load(() => (special.console && (asked.value ?? '').length > 2 ? SessionService.Search({ query: asked.value, limit: 12 }) : null), { name: 'The search in the conversations' })
    const at = signal(0)
    const leave = (/** @type {() => void} */ f) => () => { close(); f() }
    const has = (/** @type {string} */ text) => { const words = query.value.trim().toLowerCase().split(/\s+/); const t = text.toLowerCase(); return words.every((w) => t.includes(w)) }

    /** @returns {Entry[]} */
    const pages = () => allPages().filter(({ page, place }) => has(`${place.title} ${page.title} ${(page.aliases ?? []).join(' ')} ${(page.targets ?? []).join(' ')}`))
      .map(({ page, place }) => ({ id: `page ${page.id}`, group: 'Pages', mark: icon('right'), title: place.title === page.title ? page.title : `${place.title} / ${page.title}`, about: (page.aliases ?? []).slice(0, 4).join(', '), key: place.pages[0] === page ? `g ${place.letter}` : '', run: leave(() => go(address(page.id))) }))
    /** @returns {Entry[]} */
    const chat = () => {
      const all = (chats.value?.sessions ?? []).map((s) => ({ id: s.id, profile: s.profile, title: s.title || s.preview || 'Untitled', about: ago(s.updated) }))
      for (const hit of texts.value?.hits ?? []) if (!all.some((s) => s.id === hit.sessionId)) all.push({ id: hit.sessionId, profile: '', title: hit.title || 'Untitled', about: hit.snippet.replace(/>>>|<<</g, '') })
      return all.slice(0, 8).map((s) => ({ id: `chat ${s.id}`, group: 'Conversations', mark: icon('chat'), title: s.title, about: s.about, run: leave(() => openChat({ session: s.id, profile: s.profile })) }))
    }
    /** @returns {Entry[]} */
    const all = () => {
      const q = query.value.trim()
      const requests = waiting.value.filter((r) => !q || has(`${titleOf(r)} ${aboutOf(r)}`)).map((r) => ({ id: `ask ${r.key}`, group: 'Waiting for you', mark: h('i.cut.mark'), title: titleOf(r), about: aboutOf(r), key: shownKey('Alt+R'), run: leave(() => nextRequest()) }))
      if (!q) {
        return [...requests, ...recent.value.slice(0, 5).map((r) => ({ id: `recent ${r.href}`, group: 'Recent', mark: icon('right'), title: r.title, run: leave(() => go(r.href)) })), ...chat(),
          ...places.map((p) => ({ id: `place ${p.id}`, group: 'Places', mark: icon('right'), title: p.title, about: p.pages.length > 1 ? p.pages.map((x) => x.title).join(', ') : '', key: `g ${p.letter}`, run: leave(() => go(address(p.pages[0].id))) }))]
      }
      const change = settings.keys.value.slice(0, 40).flatMap((key) => {
        const s = byKey.value.get(key)
        if (!s) return []
        const section = sections.value.get(s.place), area = [...(section?.trail ?? []), section?.title].filter(Boolean).join(' / ')
        const open = leave(() => { const href = settingLink(key); if (href) go(href) })
        return [{ id: `set ${key}`, group: 'Settings', mark: '=', title: s.title, about: area, value: shownValue(s), run: open }]
      })
      const word = q.replace(/^\//, '').toLowerCase()
      const lines = !special.console ? [] : (slash.value?.commands ?? []).filter((c) => c.name.startsWith(word) || c.aliases.some((a) => a.startsWith(word)) || (word.length > 2 && !q.startsWith('/') && has(c.help))).sort((a, b) => Number(b.name.startsWith(word)) - Number(a.name.startsWith(word)))
        .slice(0, 8).map((c) => ({ id: `cmd ${c.name}`, group: 'Commands', mark: '/', title: `/${c.name}`, about: c.help, run: leave(() => openChat({ text: `/${c.name}${c.argumentMode ? ' ' : ''}` })) }))
      const here = own.filter((c) => has(`${c.title} ${c.about ?? ''}`)).map((c, i) => ({ id: `own ${i} ${c.title}`, group: 'Here', mark: icon('right'), title: c.title, about: c.about, key: c.key ? shownKey(c.key) : '', run: leave(() => c.run()) }))
      const parts = q.startsWith('/') ? [requests, lines, pages()] : [requests, pages().slice(0, 6), here.slice(0, 5), change.slice(0, 7), lines, chat()]
      return parts.flat()
    }
    const rows = computed(all)
    effect(() => { query.value; at.value = 0 })
    const present = () => rows.value[Math.min(at.value, rows.value.length - 1)]
    const lines = computed(() => {
      let last = ''
      return rows.value.flatMap((r, i) => { const line = { k: r.id, r, i }; if (r.group === last) return [line]; last = r.group; return [{ k: `head ${r.group}`, head: r.group }, line] })
    })
    const busy = () => query.value.trim() !== (asked.value ?? '') || settings.source.busy || chats.busy
    return h('div.pal', { role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Search everything' },
      h('div.pal-in', h('span.ice', icon('search')), h('input', {
        type: 'text', role: 'combobox', 'aria-expanded': 'true', 'aria-controls': 'pal-list', 'aria-label': 'Search everything', 'aria-activedescendant': () => `pal-${at.value}`, autocomplete: 'off', spellcheck: false,
        placeholder: 'Search, or type a setting, a command or a conversation', value: query, oninput: (/** @type {any} */ e) => { query.value = e.target.value },
        onkeydown: (/** @type {KeyboardEvent} */ e) => {
          const n = rows.peek().length, step = /** @type {Record<string, number>} */ ({ ArrowDown: 1, ArrowUp: -1, PageDown: 8, PageUp: -8 })[e.key]
          const now = untrack(present)
          if (step) { e.preventDefault(); at.value = Math.max(0, Math.min(n - 1, at.peek() + step)); document.getElementById(`pal-${at.peek()}`)?.scrollIntoView({ block: 'nearest' }) }
          else if (e.key === 'Enter') { e.preventDefault(); if (now) now.run(); else if (query.peek().trim() && special.console) { close(); openChat({ text: query.peek() }) } }
        },
      }), kbd('Esc')),
      h('div.pal-list', { id: 'pal-list', role: 'listbox', 'aria-label': 'What was found' },
        each(() => lines.value, (l) => l.k, (l) => {
          const { head } = /** @type {any} */ (l.peek())
          if (head) return h('div.label.plain', head)
          const r = () => /** @type {Entry} */ (/** @type {any} */ (l.value).r), i = () => /** @type {number} */ (/** @type {any} */ (l.value).i)
          return h('div.pi', { id: () => `pal-${i()}`, role: 'option', 'aria-selected': () => String(at.value === i()), onpointermove: () => { at.value = untrack(i) }, onclick: () => untrack(r).run() },
            h('span.muted', untrack(r).mark), h('span.what', h('b', () => found(r().title, query.value)), ' ', h('span.clip', () => found(r().about ?? '', query.value))), h('span.row', h('span.val.clip', () => r().value ?? ''), h('kbd', () => r().key ?? '')))
        }, () => h('div.empty', () => (busy() || source.state === 'loading' ? h('p.help', st('run', 'Searching')) : [h('h3', `Nothing is called “${query.value}”`), special.console ? h('p.help', 'Press Enter to put it into a new conversation.') : null]))),
        () => { const e = settings.source.error ?? texts.error; return e ? h('div.pad', note('warn', e.message)) : null }),
      h('div.pal-foot', h('span', h('kbd', '↑ ↓'), 'move'), h('span', h('kbd', 'Enter'), 'open'), h('span.grow'),
        h('span', () => [listed.value.length ? `${listed.value.length.toLocaleString()} settings` : '', slash.value ? `${slash.value.commands.length} commands` : ''].filter(Boolean).join(', '))))
  })
}
