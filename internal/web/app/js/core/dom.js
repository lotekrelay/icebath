// Building the page. h makes real elements once, and whatever is a function or a signal stays live:
//
//   h('p.help', { hidden: () => !open.value }, 'Waiting: ', () => count.value)
//
// There is no virtual tree and no second render, so a field keeps its focus, its caret and what is typed in it while everything around it
// changes. each reorders existing elements by key instead of making them again.

import { Owner, batch, computed, effect, isSignal, onCleanup, read, signal, untrack } from './signal.js'

const SVG = 'http://www.w3.org/2000/svg'
const svgTags = new Set(['svg', 'path', 'g', 'rect', 'circle', 'line', 'text', 'polyline', 'polygon', 'defs', 'clipPath', 'title:svg'])
/** Properties that are set on the element. Every other name is an attribute. */
const properties = new Set(['value', 'checked', 'disabled', 'hidden', 'indeterminate', 'readOnly', 'selected', 'multiple', 'inert', 'tabIndex', 'textContent', 'htmlFor', 'open', 'scrollTop', 'spellcheck'])

/** @typedef {Node | string | number | boolean | null | undefined | (() => any) | { value: any } | any[]} Child */
/** @typedef {Record<string, any>} Props */

/**
 * Makes an element. The tag may carry classes and an ID: 'button.btn.go#save'.
 *
 * Props: on followed by an event name adds a listener. class takes text, or an object of class names to conditions. style takes text or an
 * object. data takes an object. ref is called with the element. key binds nothing here, use each. Every other prop is a property or an
 * attribute, removed when it is false, null or undefined. aria- attributes are written as true or false.
 * @param {string} tag
 * @param {Props | Child} [props]
 * @param {...Child} children
 * @returns {any}
 */
export function h(tag, props, ...children) {
  const [, name, rest] = /** @type {RegExpMatchArray} */ (/^([\w:-]+)(.*)$/.exec(tag) ?? ['', 'div', tag])
  const el = svgTags.has(name) ? document.createElementNS(SVG, name) : document.createElement(name)
  for (const [, mark, word] of rest.matchAll(/([.#])([\w-]+)/g)) {
    if (mark === '.') el.classList.add(word)
    else el.id = word
  }
  if (isProps(props)) {
    // A select needs its options before its value.
    const { value, ref, ...others } = /** @type {Props} */ (props)
    for (const k in others) prop(el, k, others[k])
    append(el, children)
    if (value !== undefined) prop(el, 'value', value)
    if (ref) untrack(() => ref(el))
  } else {
    append(el, props === undefined ? children : [/** @type {Child} */ (props), ...children])
  }
  return el
}

/** @param {any} v */
const isProps = (v) => v !== null && typeof v === 'object' && !(v instanceof Node) && !Array.isArray(v) && !isSignal(v)

/** @param {any} el @param {string} name @param {any} v */
function prop(el, name, v) {
  if (/^on[a-z]/.test(name)) {
    if (!v) return
    // Writes inside a listener reach the page together.
    el.addEventListener(name.slice(2), (/** @type {Event} */ e) => batch(() => untrack(() => v.call(el, e))))
    return
  }
  if (typeof v === 'function' || isSignal(v)) {
    effect(() => set(el, name, read(v)))
  } else if ((name === 'class' || name === 'style' || name === 'data') && v && typeof v === 'object') {
    effect(() => set(el, name, v))
  } else {
    set(el, name, v)
  }
}

/** @param {any} el @param {string} name @param {any} v */
function set(el, name, v) {
  switch (name) {
    case 'class':
      if (v && typeof v === 'object') {
        for (const k in v) for (const word of k.split(' ')) el.classList.toggle(word, !!read(v[k]))
      } else {
        for (const word of el.dynamicClasses ?? []) el.classList.remove(word)
        el.dynamicClasses = v ? String(v).split(/\s+/).filter(Boolean) : []
        el.classList.add(...el.dynamicClasses)
      }
      return
    case 'style':
      if (v && typeof v === 'object') for (const k in v) el.style.setProperty(k, read(v[k]) ?? '')
      else el.style.cssText = v ?? ''
      return
    case 'data':
      for (const k in v) {
        const value = read(v[k])
        if (value === null || value === undefined || value === false) delete el.dataset[k]
        else el.dataset[k] = value === true ? '' : value
      }
      return
    case 'value':
      // Writing the same text would move the caret, and writing while an input method composes would break the composition.
      if (el.value !== String(v ?? '') && !el.composing) el.value = v ?? ''
      return
  }
  if (name.startsWith('aria-')) {
    if (v === null || v === undefined || v === '') el.removeAttribute(name)
    else el.setAttribute(name, String(v))
  } else if (properties.has(name) && name in el) {
    el[name] = v ?? (typeof el[name] === 'boolean' ? false : '')
  } else if (v === false || v === null || v === undefined) {
    el.removeAttribute(name)
  } else {
    el.setAttribute(name, v === true ? '' : String(v))
  }
}

/** Adds children to an element. @param {Node} parent @param {Child[]} children */
export function append(parent, children) {
  for (const child of children) for (const node of nodes(child)) parent.appendChild(node)
}

/**
 * The nodes of a child. A live child is held between two marks that are part of the result.
 * @param {Child} child
 * @returns {Node[]}
 */
function nodes(child) {
  if (child === null || child === undefined || child === false || child === true || child === '') return []
  if (child instanceof DocumentFragment) return [...child.childNodes]
  if (child instanceof Node) return [child]
  if (Array.isArray(child)) return child.flatMap(nodes)
  if (typeof child === 'function' || isSignal(child)) return live(/** @type {any} */ (child))
  return [document.createTextNode(String(child))]
}

/** @param {(() => Child) | { value: Child }} child */
function live(child) {
  const start = document.createTextNode(''), end = document.createTextNode('')
  const box = document.createDocumentFragment()
  box.append(start, end)
  /** @type {Text | null} The one text node, kept while the child stays text. */
  let text = null
  effect(() => {
    const v = read(/** @type {any} */ (child))
    if ((typeof v === 'string' && v !== '') || typeof v === 'number') {
      if (text && start.nextSibling === text) { text.data = String(v); return }
      clear(start, end)
      text = document.createTextNode(String(v))
      end.before(text)
      return
    }
    text = null
    const next = nodes(v)
    clear(start, end)
    end.before(...next)
  })
  return [...box.childNodes]
}

/** Removes what is between two marks. @param {Node} start @param {Node} end */
function clear(start, end) {
  while (start.nextSibling && start.nextSibling !== end) /** @type {ChildNode} */ (start.nextSibling).remove()
}

/** Shows one of two things, made again only when the condition turns.
 * @param {() => any} condition @param {() => Child} yes @param {() => Child} [no] @returns {() => Child} */
export function when(condition, yes, no) {
  const on = computed(() => !!condition())
  return () => (on.value ? untrack(yes) : no ? untrack(no) : null)
}

/** Shows the part for the present value of a key, made again only when the key changes.
 * @template K @param {() => K} key @param {(key: K) => Child} make @returns {() => Child} */
export function choose(key, make) {
  const at = computed(key)
  return () => { const k = at.value; return untrack(() => make(k)) }
}

/**
 * Shows a list. Each item is made once for its key and keeps its elements, their focus and their state while the list changes around it.
 * make gets the item and its place as live values: read item.value inside functions.
 * @template T
 * @param {(() => readonly T[]) | { value: readonly T[] }} list
 * @param {(item: T, index: number) => any} key What tells one item from another. Two items with one key are an error.
 * @param {(item: { readonly value: T, peek(): T }, index: { readonly value: number }) => Child} make
 * @param {() => Child} [empty] What shows when there is nothing.
 * @returns {Child}
 */
export function each(list, key, make, empty) {
  const start = document.createTextNode(''), end = document.createTextNode('')
  const box = document.createDocumentFragment()
  box.append(start, end)
  /** @type {Map<any, { owner: Owner, nodes: Node[], item: any, index: any }>} */
  let rows = new Map()
  /** @type {Owner | null} */
  let blank = null
  const home = new Owner()
  onCleanup(() => home.dispose())
  effect(() => {
    const items = read(/** @type {any} */ (list)) ?? []
    untrack(() => batch(() => {
      const parent = /** @type {Node} */ (end.parentNode)
      const next = new Map()
      items.forEach((/** @type {T} */ item, /** @type {number} */ i) => {
        const k = key(item, i)
        if (next.has(k)) throw new Error(`Two items of a list have the key ${String(k)}.`)
        let row = rows.get(k)
        if (row) {
          row.item.value = item
          row.index.value = i
        } else {
          row = home.run(() => {
            const made = { owner: new Owner(), nodes: /** @type {Node[]} */ ([]), item: signal(item), index: signal(i) }
            made.nodes = made.owner.run(() => {
              const inside = nodes(make(made.item, made.index))
              if (inside.length === 1 && inside[0] instanceof Element) return inside
              // Two marks hold a row of several parts together. They are siblings from the start, since span walks from one to the other.
              const all = [document.createTextNode(''), ...inside, document.createTextNode('')]
              document.createDocumentFragment().append(...all)
              return all
            })
            return made
          })
        }
        next.set(k, row)
      })
      if (blank && items.length) { blank.dispose(); blank = null; clear(start, end) }
      for (const [k, row] of rows) if (!next.has(k)) { const all = span(row.nodes); row.owner.dispose(); for (const n of all) /** @type {ChildNode} */ (n).remove() }
      place(parent, end, [...next.values()].map((row) => row.nodes), rows.size > 0)
      rows = next
      if (!items.length && empty && !blank) {
        blank = home.run(() => new Owner())
        end.before(...blank.run(() => nodes(empty())))
      }
    }))
  })
  return [...box.childNodes]

  /** @param {Node} parent @param {Node} before @param {Node[][]} groups @param {boolean} moved */
  function place(parent, before, groups, moved) {
    const keep = moved ? stays(groups) : null
    /** @type {Node} */
    let next = before
    for (let i = groups.length - 1; i >= 0; i--) {
      const all = span(groups[i])
      if (!keep?.has(i)) for (const n of all) move(parent, n, next)
      next = all[0]
    }
  }

  /** The groups that can stay where they are: the longest run of them already in the right order, always with the one that has the focus.
   * @param {Node[][]} groups */
  function stays(groups) {
    const at = new Map()
    let n = 0
    for (let node = start.nextSibling; node && node !== end; node = node.nextSibling) at.set(node, n++)
    const places = groups.map((g) => at.get(g[0]) ?? -1)
    const focused = groups.findIndex((g) => span(g).some((x) => x.contains(document.activeElement) && x !== document.body))
    const pinned = focused >= 0 ? places[focused] : -1
    /** @type {number[]} */
    const best = [], back = new Array(places.length).fill(-1)
    places.forEach((p, i) => {
      if (p < 0 || (pinned >= 0 && ((i < focused && p > pinned) || (i > focused && p < pinned)))) return
      let lo = 0, hi = best.length
      while (lo < hi) { const mid = (lo + hi) >> 1; if (places[best[mid]] < p) lo = mid + 1; else hi = mid }
      if (lo > 0) back[i] = best[lo - 1]
      best[lo] = i
    })
    const out = new Set()
    for (let i = best.length ? best[best.length - 1] : -1; i >= 0; i = back[i]) out.add(i)
    return out
  }
}

/** The nodes from the first to the last of a row, with what live parts inside it added since. @param {Node[]} row */
function span(row) {
  if (row.length === 1) return row
  const all = []
  for (let n = /** @type {Node | null} */ (row[0]); n; n = n.nextSibling) { all.push(n); if (n === row[row.length - 1]) break }
  return all
}

/** Moves a node, keeping its focus and scroll where the browser can. @param {any} parent @param {Node} node @param {Node} before */
function move(parent, node, before) {
  if (node.isConnected && parent.isConnected && parent.moveBefore) parent.moveBefore(node, before)
  else parent.insertBefore(node, before)
}

/** Puts a component into the page. It returns what takes it out and ends it. @param {Element} at @param {() => Child} view */
export function mount(at, view) {
  const o = new Owner()
  o.run(() => append(at, [view()]))
  return () => { o.dispose(); at.replaceChildren() }
}

document.addEventListener('compositionstart', (e) => { /** @type {any} */ (e.target).composing = true }, true)
document.addEventListener('compositionend', (e) => { /** @type {any} */ (e.target).composing = false }, true)
