// The shape of a page: a column on the left that belongs to the page, the page itself, and a column on the right for what is about it. On a
// narrow window the columns are drawers.

import { each, h } from '../core/dom.js'
import { address } from '../core/router.js'
import { effect, inject, read, signal } from '../core/signal.js'
import { icon } from '../ui/icons.js'
import { menu } from '../ui/overlay.js'
import { iconButton } from '../ui/parts.js'
import { arrival } from './arrival.js'
import { pageOf, places } from './registry.js'

/** @typedef {import('../core/dom.js').Child} Child */

/** The key the visit of a page is provided under. */
export const VISIT = Symbol('visit')
/** @returns {import('./registry.js').Visit} */
const visitOf = () => inject(VISIT)

/** Which drawer is open on a narrow window. @type {import('../core/signal.js').Signal<'' | 'side' | 'info'>} */
export const drawer = signal(/** @type {'' | 'side' | 'info'} */ (''))
/** The title of the page that shows, for the window. */
export const title = signal('')

/**
 * @param {{ side?: Child, main: Child, info?: Child, head?: Child, sideLabel?: string, infoLabel?: string }} o side is the page's own column: placeNav() when it is left
 *   out. head is a pageHead. info is the column on the right.
 */
export function layout({ side, main, info, head, sideLabel = 'This place', infoLabel = 'About this' }) {
  // A place with one page and nothing of its own on the left needs no column there.
  const solo = side === undefined && (pageOf(visitOf().page.id)?.place.pages.length ?? 0) < 2
  side ??= solo ? null : placeNav()
  return h('div.body', { class: `${info ? 'three' : ''} ${solo ? 'solo' : ''}` },
    h('aside.side', { 'aria-label': sideLabel }, placesDrawer(), side),
    h('main.main', head, arrival(), main),
    info ? h('aside.side.right', { 'aria-label': infoLabel }, info) : null)
}

/** The places above the page's own list, on a window too narrow for them at the top. */
const placesDrawer = () => h('nav.nav.places-in.only-narrow', { 'aria-label': 'Places' }, placeLinks((place, current) => {
  const count = place.count?.()
  return [place.title, count?.n ? h('span.n', count.n) : null, current ? null : null]
}))

/** @param {(place: import('./registry.js').Place, current: boolean) => Child} inside */
export const placeLinks = (inside) => places.map((place) => {
  const current = () => pageOf(visitPage())?.place === place
  return h('a', { href: address(place.pages[0].id), 'aria-current': () => (current() ? 'page' : null), title: `${place.title} (g ${place.letter})` }, () => inside(place, current()))
})
/** The page that shows. @type {import('../core/signal.js').Signal<string>} */
export const showing = signal('')
const visitPage = () => showing.value

/** The pages of this page's place, for its left column. @param {{ after?: Child }} [options] */
export function placeNav({ after } = {}) {
  const visit = visitOf()
  const place = pageOf(visit.page.id)?.place
  return [sideNav([{ items: () => (place?.pages ?? []).map((p) => { const c = p.count?.(); return { id: p.id, title: p.title, href: address(p.id), current: p.id === visit.page.id, count: c?.n, need: c?.need } }) }]), after]
}

/** @typedef {{ id: string, title: string, href: string, current?: boolean, count?: number | string, changed?: number, need?: boolean, bad?: boolean, away?: string }} Item away names the page a link leads to that is not one of this list. */

/**
 * Links in groups, moved in with the arrows.
 * @param {{ title?: string, items: Item[] | (() => Item[]) }[] | (() => { title?: string, items: Item[] | (() => Item[]) }[])} groups @param {string} [label]
 */
export const sideNav = (groups, label = 'Pages') => h('nav.nav', { 'aria-label': label, 'data-rows': '' }, each(() => read(groups), (g, i) => g.title ?? i, (g) => [
  () => (g.value.title ? h('div.label.plain', g.value.title) : null),
  each(() => read(g.value.items), (i) => i.id, (i) => h('a', { href: () => i.value.href, 'data-row': '', tabindex: -1, 'aria-current': () => (i.value.current ? 'page' : null), title: () => (i.value.away ? `Opens ${i.value.away}` : null) },
    h('span.clip', () => i.value.title), () => (i.value.away ? h('span.away', icon('right')) : null), () => (i.value.changed ? h('span.tag.ice', { title: `${i.value.changed} changed` }, i.value.changed) : null),
    () => (i.value.count !== undefined && i.value.count !== 0 && i.value.count !== '' ? h('span.n', { class: i.value.need ? 'need' : '' }, i.value.count) : null))),
]))

/**
 * The line over a page: where it is, what it is about, and its actions. It names the window too.
 * @param {{ title: string | (() => string), up?: { title: string, href: string }[] | (() => { title: string, href: string }[]), about?: Child, actions?: Child, info?: string }} o up are the steps above
 *   the title: the place when it is left out. info is the label of the button that opens the right column on a narrow window.
 */
export function pageHead({ title: name, up, about, actions, info }) {
  const visit = visitOf()
  const place = pageOf(visit.page.id)?.place
  const steps = () => (up ? read(up) : place && place.pages.length > 1 && place.title !== read(name) ? [{ title: place.title, href: address(place.pages[0].id) }] : [])
  effect(() => { if (visit.shown.value) title.value = read(name) })
  return h('div.ph', h('div.crumb', () => steps().map((s) => [h('a', { href: s.href }, s.title), h('i', { 'aria-hidden': 'true' }, '/')]), h('h1', name)),
    about ? h('span.help.clip', about) : null, h('span.grow'), actions,
    h('button.btn.sm.head-more', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {Event} */ e) => headMenu(/** @type {HTMLElement} */ (e.currentTarget)) }, 'Actions'),
    info ? h('button.btn.sm.only-mid', { type: 'button', onclick: () => { drawer.value = 'info' } }, info) : null)
}

/** On a phone the small buttons of a page's head have no room, so one menu holds them. It opens with what they are at that moment. @param {HTMLElement} at */
function headMenu(at) {
  const hidden = /** @type {HTMLButtonElement[]} */ ([...(at.closest('.ph')?.querySelectorAll('.btn.sm:not(.head-more,.only-mid)') ?? [])]).filter((b) => !b.checkVisibility())
  menu(at, () => hidden.map((b) => ({ title: b.getAttribute('aria-label') || [...b.childNodes].filter((n) => !(n instanceof Element && n.matches('kbd'))).map((n) => n.textContent).join('').trim(), key: b.dataset.key, danger: b.classList.contains('no'), when: () => !b.disabled, run: () => b.click() })))
}

/** Opens the left column on a narrow window with the focus on where the person is in it. */
function openSide() {
  drawer.value = drawer.peek() === 'side' ? '' : 'side'
  if (drawer.peek()) setTimeout(() => /** @type {HTMLElement | null} */ (document.querySelector('.page:not([hidden]) .side [data-row][tabindex="0"]') ?? document.querySelector('.page:not([hidden]) .side a'))?.focus())
}

/** The button that opens the left column on a narrow window. */
export const menuButton = () => iconButton('menu', 'Places and pages', openSide, { 'data-menu': '', class: 'only-narrow', 'aria-expanded': () => String(drawer.value === 'side') })
