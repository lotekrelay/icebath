// The window: the line at the top, the page that shows, and everything that lies over it.

import { choose, h } from '../core/dom.js'
import { arrive, typesIn } from '../core/focus.js'
import { beforeKeys, layer, shownKey, useCommands } from '../core/keys.js'
import { address, at, back, go, note as noteAddress, visits } from '../core/router.js'
import { effect, onCleanup, onError, provide, root, signal, untrack } from '../core/signal.js'
import { turnTheme } from '../core/theme.js'
import { tell } from '../link/desk.js'
import { here } from '../link/here.js'
import { SHOWN } from '../link/load.js'
import { lastInput } from '../link/presence.js'
import { onWake } from '../voice/wake.js'
import { icon, word } from '../ui/icons.js'
import { closeTop, overlays } from '../ui/overlay.js'
import { kbd, note } from '../ui/parts.js'
import { help } from './help.js'
import { VISIT, drawer, menuButton, placeLinks, showing, title } from './layout.js'
import { follow, openChat, openPage } from './nav.js'
import { noticeList, questions, sheets } from './notices.js'
import { palette, recent } from './palette.js'
import { allPages, pageOf, places, special } from './registry.js'
import { nextRequest, waitingButton, waitingSaid } from './requests.js'
import { hostName, serverChip } from './windows.js'

/** The whole window of a signed-in browser. */
export function shell() {
  onError((error) => { console.error(error); tell({ tone: 'bad', title: 'The web client', said: 'Something in this page went wrong. Load it again if it no longer works.', detail: error instanceof Error ? error.message : String(error) }) })
  const files = hostName()
  const stage = h('div.stage', { onpointerdown: (/** @type {PointerEvent} */ e) => { if (drawer.peek() && !(/** @type {Element} */ (e.target)).closest('.side')) { drawer.value = ''; e.preventDefault() } } },
    choose(() => here.phase.value === 'lost', (gone) => (gone ? h('div.lost', note('warn', h('strong', () => here.why.value || 'The connection to the server was lost.'), ' This window connects again by itself. What you see may be out of date until then.')) : null)))
  const made = new Map()
  /** The page that showed last. */
  let from = ''
  /** The profile the window showed last. */
  let was = here.at
  onCleanup(() => {
    // What lies over the window goes with it, so nothing covers the sign-in page.
    while (closeTop()) { /* The next one. */ }
    document.removeEventListener('click', follow)
    for (const page of made.values()) page.dispose()
  })

  /** Counts how often the pages were thrown away. */
  const turns = signal(0)
  // A page is made when it is opened first, and stays with its drafts, its scroll and its place while another one shows.
  effect(() => {
    turns.value
    const place = at.value
    const known = pageOf(place.page) ?? pageOf(untrack(home))
    if (!known) return
    if (!pageOf(place.page)) { untrack(() => go(address(known.page.id), { replace: true })); return }
    untrack(() => {
      const id = known.page.id
      // A dialog belongs to the page it was opened on. It would go on working over another one, on something nobody sees any more.
      if (from && from !== id) while (closeTop()) { /* The next one. */ }
      from = id
      if (!made.has(id)) made.set(id, makePage(known.page))
      const one = made.get(id)
      one.place.value = place
      for (const [other, page] of made) { page.shown.value = other === id; page.el.hidden = other !== id }
      if (!one.el.isConnected) stage.append(one.el)
      showing.value = id
      drawer.value = ''
    })
  })
  // What a page holds itself belongs to the profile it was made in: the open item, the chosen row, what is typed in a filter or a form, a dialog. Every page
  // is made anew when the window moves to another one, so nothing of it acts on something of the same name there. A profile that got another name, a
  // server that restarted and another language leave the pages alone.
  effect(() => {
    here.profile.value
    if (was === here.at) return
    was = here.at
    untrack(() => {
      while (closeTop()) { /* The next one. */ }
      const outside = !stage.contains(document.activeElement)
      for (const page of made.values()) { page.dispose(); page.el.remove() }
      made.clear()
      from = ''
      const { page, item } = at.peek()
      go(address(page, pageOf(page)?.page.everywhere ? item : ''), { replace: true })
      turns.update((n) => n + 1)
      if (!outside || document.activeElement === document.body) arrive(() => made.get(showing.peek())?.el ?? null)
    })
  })
  effect(() => {
    visits.value
    untrack(() => arrive(() => made.get(showing.peek())?.el ?? null))
  })
  effect(() => { document.title = title.value ? `${title.value} · icebath` : 'icebath' })
  // The pages the person went to last are what the palette offers first.
  effect(() => {
    const name = title.value, place = at.value
    if (!name || !pageOf(place.page)) return
    untrack(() => {
      const href = address(place.page, place.item), known = pageOf(place.page)
      const full = known && known.place.title !== name ? `${known.place.title} / ${name}` : name
      const timer = setTimeout(() => recent.update((all) => [{ href, title: full }, ...all.filter((r) => r.href !== href && r.title !== full)].slice(0, 8)), 800)
      onCleanup(() => clearTimeout(timer))
    })
  })

  sheets()
  keys()
  // The conversation opens on the wake word. A place that speaks sets something better.
  onWake(({ phrase, profile, newSession, session }) => {
    const open = () => { openChat({ session: newSession ? '' : session, profile }) }
    // Who types is not taken away from it by something that sounded like the phrase.
    if (typesIn(document.activeElement) && Date.now() - lastInput() < 3000) tell({ said: `“${phrase}” was heard. Press ${shownKey('Alt+C')} for a new conversation.` })
    else open()
  })
  document.addEventListener('click', follow)
  return [
    h('div.app', { class: { 'side-open': () => drawer.value === 'side', 'info-open': () => drawer.value === 'info' } },
      h('header.top', menuButton(), h('a.brand', { href: address(home()), 'aria-label': `icebath, ${places[0]?.title ?? ''}` }, word()),
        h('nav.places', { 'aria-label': 'Places' }, placeLinks((place) => { const c = place.count?.(); return [place.title, c?.n ? h('b', { class: c.need ? 'need' : '' }, c.n) : null] })),
        h('div.top-right', waitingButton(), serverChip(files), h('button.chip', { type: 'button', 'aria-label': 'Search everything', title: `Search everything (${shownKey('Ctrl+K')})`, onclick: () => palette() }, icon('search'), kbd('Ctrl+K')))),
      stage),
    noticeList(), questions(), waitingSaid(),
  ]
}

/** The page the window starts on: the conversation, else the first page. */
const home = () => special.console?.id ?? allPages()[0]?.page.id ?? ''

/** @param {import('./registry.js').Page} page */
function makePage(page) {
  // It outlives the effect that opens it: every page lasts as long as the window.
  return root((dispose) => {
    const shown = signal(true)
    /** @type {import('../core/signal.js').Signal<import('../core/router.js').Place>} */
    const place = signal(at.peek())
    /** Changes a part of the address, or what the page has when it comes back. @param {Record<string, string>} more @param {string} [item] */
    const change = (more, item) => {
      if (shown.peek()) noteAddress(more, item)
      place.update((p) => ({ page: p.page, item: item ?? p.item, more: Object.fromEntries(Object.entries({ ...p.more, ...more }).filter(([, v]) => v)) }))
    }
    /** @type {import('./registry.js').Visit} */
    const visit = {
      page, shown,
      item: { get value() { return place.value.item }, set value(item) { if (item !== place.peek().item) change({}, item) } },
      param: (name, initial = '') => ({ get value() { return place.value.more[name] ?? initial }, set value(v) { if (v !== (place.peek().more[name] ?? initial)) change({ [name]: v === initial ? '' : v }) } }),
      go: (item, more) => { openPage(page.id, item, more) },
      link: (item, more) => address(page.id, item, more),
    }
    provide(SHOWN, shown)
    provide(VISIT, visit)
    const el = h('div.page', { data: { page: page.id, place: pageOf(page.id)?.place.id } })
    try { el.append(...[page.view(visit)].flat().filter((x) => x instanceof Node)) } catch (error) {
      console.error(error)
      el.append(h('div.empty.broken', { role: 'alert' }, h('h3', `${page.title} could not be drawn`), h('p.help', error instanceof Error ? error.message : String(error))))
    }
    return { el, shown, place, dispose }
  })
}

/** The keys that work everywhere. */
function keys() {
  const group = 'Anywhere'
  useCommands(() => [
    { title: 'Search everything', key: 'Ctrl+K', group, run: () => palette(), hidden: true },
    { title: 'Show the keys', key: '?', group, run: help },
    { title: 'Close, or go back', key: 'Escape', group, hidden: true, run: () => { if (!drawer.peek()) return void back(); drawer.value = ''; /** @type {HTMLElement | null} */ (document.querySelector('[data-menu]'))?.focus() } },
    { title: 'Next waiting request', key: 'Alt+R', group, run: nextRequest },
    { title: 'Light or dark', key: 'Alt+T', group, about: 'theme', run: turnTheme },
    ...(special.console ? [{ title: 'New conversation', key: 'Alt+C', group, run: () => { openChat() } }] : []),
  ], { layer: -1 })
  for (const place of places) if (place.commands) useCommands(() => /** @type {any} */ (place.commands)(), { layer: 0 })
  for (const place of places) if (place.urgent) useCommands(() => /** @type {any} */ (place.urgent)(), { layer: -1 })

  // Esc closes what lies over the page before it does anything to the page. An overlay hears its own keys first.
  beforeKeys((_, name) => {
    if (name === 'Escape' && overlays.peek().length) return closeTop()
    return false
  })
  let first = 0
  beforeKeys((e, name) => {
    if (e.target instanceof Element && e.target.closest('input,textarea,select,[contenteditable]')) return false
    if (layer.peek() > 0) return false
    if (Date.now() - first < 1500 && name.length === 1) {
      first = 0
      const place = places.find((p) => p.letter === name)
      if (place) go(address(place.pages[0].id))
      return !!place
    }
    first = 0
    if (name === 'g') { first = Date.now(); return true }
    return false
  })
}
