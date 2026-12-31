import { h } from '../core/dom.js'
import { Owner, currentOwner, effect, onCleanup, read, untrack } from '../core/signal.js'
import { openOutside } from '../shell/nav.js'
import { drawBlock, readBlocks } from './markdown-parse.js'

/** @typedef {{ el: HTMLElement | null, owner: Owner, source: string }} Drawn */

/**
 * Markdown as elements. It is given again as it grows, and only what changed is made again, so what is selected in a reply that is being written
 * stays selected. The text is untrusted: HTML in it is text, and nothing in it is loaded.
 * @param {string | (() => string)} text
 * @param {{ live?: () => boolean, open?: (address: string) => void }} [options] live says that more of it comes. open follows a link: http, https
 *   or mailto. Without it the window opens the link the way it opens every one of the outside.
 * @returns {import('../core/dom.js').Child}
 */
export function markdown(text, { live, open } = {}) {
  const el = /** @type {HTMLElement} */ (h('div.prose.md'))
  follows(el, open)
  const home = /** @type {Owner} */ (currentOwner())
  /** @type {Drawn[]} The blocks, each with the text it was made from. */
  let drawn = []
  /** @type {import('./markdown-parse.js').Refs} */
  let refs = new Map()
  /** The addresses that are named before the last block, which can still change. @type {import('./markdown-parse.js').Refs} */
  let settled = new Map()
  let was = '', last = 0, named = ''
  const caret = h('span.caret', { 'aria-hidden': 'true' })
  /** @param {Drawn[]} gone */
  const drop = (gone) => { for (const d of gone) { d.el?.remove(); d.owner.dispose() } }
  effect(() => {
    const now = read(text).replace(/\r\n?/g, '\n'), more = !!live?.()
    untrack(() => {
      if (now !== was) write(now)
      // It moves only when the text goes on somewhere else, since every element that comes or goes has the browser look at the whole page.
      const at = more && now ? deepest(el) ?? el : null
      if (!at) caret.remove()
      else if (caret.parentNode !== at || caret.nextSibling) at.append(caret)
    })
  })
  onCleanup(() => drop(drawn))

  /** @param {import('./markdown-parse.js').Block} block @returns {[HTMLElement | null, Owner]} */
  function make(block) {
    const owner = home.run(() => new Owner())
    return [owner.run(() => drawBlock(block, refs)), owner]
  }

  /** @param {string} now */
  function write(now) {
    // What only grew keeps every block but the last one as it is.
    const grew = drawn.length > 0 && now.startsWith(was)
    let i = grew ? drawn.length - 1 : 0
    const from = grew ? last : 0
    refs = new Map(grew ? settled : [])
    const lines = now.slice(from).split('\n')
    const starts = [from]
    for (const line of lines) starts.push(starts[starts.length - 1] + line.length + 1)
    /** @type {HTMLElement | null} */
    let before = drawn.slice(Math.max(0, i - 8), i).findLast((d) => d.el)?.el ?? null
    const placed = readBlocks(lines, refs)
    settled = new Map([...refs].slice(0, placed.at(-1)?.known ?? 0))
    for (const p of placed) {
      const source = now.slice(starts[p.from], starts[p.to]), old = drawn[i]
      if (old?.source !== source) {
        const [made, owner] = make(p.block)
        if (old?.el && made && old.el.nodeName === made.nodeName && patch(old.el, made)) { old.source = source; owner.dispose() } else {
          if (old?.el) { if (made) old.el.replaceWith(made); else old.el.remove() } else if (made) { if (before) before.after(made); else el.prepend(made) }
          old?.owner.dispose()
          drawn[i] = { el: made, owner, source }
        }
      }
      before = drawn[i].el ?? before
      last = starts[p.from]
      i++
    }
    drop(drawn.splice(i))
    was = now
    // An address named further down is what an earlier link waited for.
    const all = [...refs].join('\n')
    if (all === named) return
    named = all
    for (const d of drawn) {
      if (!d.el || !d.source.includes('[')) continue
      const [made, owner] = make(readBlocks(d.source.split('\n'), refs)[0].block)
      if (made && d.el.nodeName === made.nodeName && patch(d.el, made)) { owner.dispose(); continue }
      if (made) d.el.replaceWith(made)
      d.owner.dispose()
      d.el = made
      d.owner = owner
    }
  }
  return el
}

/** Where the text goes on: inside the last paragraph, item or cell. @param {Element} el @returns {Element | null} */
function deepest(el) {
  let at = el.lastElementChild?.matches('.caret') ? el.lastElementChild.previousElementSibling : el.lastElementChild
  while (at) {
    if (at.matches('.codebox')) return at.querySelector('code')
    const last = at.lastElementChild, next = last?.matches('.caret') ? last.previousElementSibling : last
    if (!next?.matches('p,li,ul,ol,blockquote,.li-text,.codebox')) break
    at = next
  }
  return at?.matches('hr,.md-table') ? null : at
}

/** The next node that is part of the text, which the caret is not. @param {ChildNode | null | undefined} n */
const past = (n) => (n instanceof Element && n.matches('.caret') ? n.nextSibling : n ?? null)

/**
 * Makes an element look like another one and keeps the nodes both have, so a selection in them stays. Text that grew gets only its new part.
 * It returns false when they are too different, and the first one then has to be replaced.
 * @param {Element} old @param {Element} now
 */
function patch(old, now) {
  if (old.matches('.codebox') && old.querySelector('.code-end span')?.textContent !== now.querySelector('.code-end span')?.textContent) return false
  for (const { name, value } of [...now.attributes]) if (old.getAttribute(name) !== value) old.setAttribute(name, value)
  for (const { name } of [...old.attributes]) if (!now.hasAttribute(name) && name !== 'tabindex') old.removeAttribute(name)
  // The button of a code block has a life of its own.
  if (old.matches('.code-end')) return true
  let a = past(old.firstChild), b = now.firstChild
  while (b) {
    const next = b.nextSibling, following = past(a?.nextSibling)
    if (a instanceof Text && b instanceof Text) {
      if (a.data !== b.data) { if (b.data.startsWith(a.data)) a.appendData(b.data.slice(a.data.length)); else a.data = b.data }
    } else if (a instanceof Element && b instanceof Element && a.nodeName === b.nodeName && a.className === b.className && patch(a, b)) { /* It is as the new one is. */ } else if (a) a.replaceWith(b)
    else old.append(b)
    a = following
    b = next
  }
  while (a) { const next = past(a.nextSibling); a.remove(); a = next }
  return true
}

/** Opens an address of the outside. @param {string} address */
function outside(address) {
  if (address.startsWith('mailto:')) location.assign(address)
  else openOutside(address)
}

/** Has the links in an element open when they are pressed, by the pointer or with Enter. @param {HTMLElement} el @param {(address: string) => void} [open] */
export function follows(el, open = outside) {
  const follow = (/** @type {Event} */ e) => {
    const to = e.target instanceof Element ? /** @type {HTMLElement | null} */ (e.target.closest('a.outward'))?.dataset.to : ''
    if (!to || e.defaultPrevented) return
    e.preventDefault()
    open(to)
  }
  el.addEventListener('click', follow)
  el.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !e.ctrlKey && !e.altKey && !e.metaKey) follow(e) })
}
