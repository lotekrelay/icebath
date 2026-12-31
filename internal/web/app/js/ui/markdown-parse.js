// Markdown read into blocks and drawn as elements. The text is untrusted: it only ever becomes text nodes and the elements made here, with what
// hides in it written out. A link goes to http, https or mail alone and never carries its address as an href, so it opens only through what
// markdown.js does with it. An image is a link, since nothing is loaded from another origin.

import { h } from '../core/dom.js'
import { copyButton } from './parts.js'
import { reveal } from './reveal.js'
import { codeLines, languageOfFile } from './highlight.js'

/**
 * @typedef {{ kind: 'p', text: string } | { kind: 'h', level: number, text: string } | { kind: 'code', language: string, text: string } | { kind: 'hr' }
 *   | { kind: 'quote', kids: Block[] } | { kind: 'list', start: number | null, items: { task: boolean | null, kids: Block[] }[] }
 *   | { kind: 'table', align: string[], head: string[], rows: string[][] } | { kind: 'def' }} Block
 */
/** @typedef {Map<string, string>} Refs Addresses that are named once and used by name. */
/** @typedef {{ block: Block, from: number, to: number, known: number }} Placed Lines [from, to) of the text, and how many addresses were named before it. */

const FENCE = /^ {0,3}(`{3,}|~{3,})\s*([^`]*)$/, HEADING = /^ {0,3}(#{1,6})(?:[ \t](.*))?$/, RULE = /^ {0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$/
const ITEM = /^( *)([-*+]|\d{1,9}[.)])(?:([ \t]+)(.*)|$)/, QUOTE = /^ {0,3}> ?/, DEFINITION = /^ {0,3}\[([^\]]+)\]:[ \t]*<?([^\s>]+)>?(?:[ \t]+["'(].*["')])?[ \t]*$/
const DASHES = /^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/
/** How deep quotes and lists go into each other. What is deeper is text. */
const DEEPEST = 24
/** How many elements stand in one paragraph. No text a person reads has more, and a browser takes seconds to lay out ten times as many. */
const MOST = 5000

/** @param {string} line */
const blank = (line) => !/\S/.test(line)
/** @param {string} line */
const indent = (line) => { let n = 0; for (const c of line) { if (c === ' ') n++; else if (c === '\t') n += 4 - (n % 4); else break } return n }
/** Takes up to n columns of space off a line. @param {string} line @param {number} n */
function outdent(line, n) {
  let i = 0, at = 0
  while (i < line.length && at < n) {
    if (line[i] === ' ') at++
    else if (line[i] === '\t') at += 4 - (at % 4)
    else break
    i++
  }
  return ' '.repeat(Math.max(0, at - n)) + line.slice(i)
}
/** @param {string[]} lines @param {number} i */
const tableAt = (lines, i) => lines[i].includes('|') && i + 1 < lines.length && lines[i + 1].includes('-') && DASHES.test(lines[i + 1]) && cells(lines[i]).length === cells(lines[i + 1]).length
/** Whether a line ends the paragraph before it. @param {string[]} lines @param {number} i */
const interrupts = (lines, i) => {
  const line = lines[i]
  if (FENCE.test(line) || HEADING.test(line) || RULE.test(line) || QUOTE.test(line) || tableAt(lines, i)) return true
  const item = ITEM.exec(line)
  return !!item && !!item[4] && (!/\d/.test(item[2]) || parseInt(item[2]) === 1)
}

/**
 * Reads lines into blocks, each with the lines it takes.
 * @param {string[]} lines @param {Refs} refs It gets the named addresses. @param {number} [depth] @returns {Placed[]}
 */
export function readBlocks(lines, refs, depth = 0) {
  /** @type {Placed[]} */
  const out = []
  let i = 0
  while (i < lines.length) {
    const from = i, line = lines[i], known = refs.size
    if (blank(line)) { i++; continue }
    /** @param {Block} block */
    const add = (block) => { out.push({ block, from, to: i, known }) }
    /** @type {RegExpExecArray | null} */
    let m
    if ((m = FENCE.exec(line))) {
      const mark = m[1], pad = indent(line), body = [], ends = new RegExp(`^ {0,3}\\${mark[0]}{${mark.length},}[ \\t]*$`)
      for (i++; i < lines.length && !ends.test(lines[i]); i++) body.push(outdent(lines[i], pad))
      i = Math.min(i + 1, lines.length)
      add({ kind: 'code', language: m[2].trim().split(/[\s{,:]/)[0].toLowerCase(), text: body.join('\n') })
    } else if ((m = HEADING.exec(line))) { i++; add({ kind: 'h', level: m[1].length, text: (m[2] ?? '').trim().replace(/(?:^|[ \t])#+$/, '') }) }
    else if (RULE.test(line)) { i++; add({ kind: 'hr' }) }
    else if (tableAt(lines, i)) {
      const head = cells(line), align = cells(lines[i + 1]).map((c) => (/^:.*:$/.test(c) ? 'center' : c.endsWith(':') ? 'right' : ''))
      const rows = []
      for (i += 2; i < lines.length && !blank(lines[i]) && lines[i].includes('|'); i++) { const all = cells(lines[i]); rows.push(head.map((_, k) => all[k] ?? '')) }
      add({ kind: 'table', align, head, rows })
    } else if (depth < DEEPEST && QUOTE.test(line)) {
      const inner = []
      for (; i < lines.length && (QUOTE.test(lines[i]) || (!blank(lines[i]) && !interrupts(lines, i))); i++) inner.push(lines[i].replace(QUOTE, ''))
      add({ kind: 'quote', kids: readBlocks(inner, refs, depth + 1).map((p) => p.block) })
    } else if (depth < DEEPEST && (m = ITEM.exec(line)) && m[1].length < 4) {
      const ordered = /\d/.test(m[2]), sort = m[2].at(-1), items = []
      while (i < lines.length) {
        const item = ITEM.exec(lines[i])
        if (!item || item[2].at(-1) !== sort || RULE.test(lines[i])) break
        const space = item[3] ? indent(item[3]) : 1
        const wide = item[1].length + item[2].length + (space > 4 ? 1 : space)
        /** The next line with something in it, looked for once however many blank ones come before it. */
        let full = i
        const inner = [item[4] === undefined ? '' : ' '.repeat(space > 4 ? space - 1 : 0) + item[4]]
        for (i++; i < lines.length; i++) {
          if (blank(lines[i])) {
            // A blank line belongs to the item when more of it follows.
            if (full < i) for (full = i; full < lines.length && blank(lines[full]);) full++
            if (full < lines.length && indent(lines[full]) >= wide) { inner.push(''); continue }
            break
          }
          if (indent(lines[i]) >= wide) inner.push(outdent(lines[i], wide))
          else if (ITEM.test(lines[i]) || interrupts(lines, i) || blank(lines[i - 1])) break
          else inner.push(lines[i].trimStart())
        }
        const task = /^\[([ xX])\][ \t]+/.exec(inner[0])
        if (task) inner[0] = inner[0].slice(task[0].length)
        items.push({ task: task ? task[1] !== ' ' : null, kids: readBlocks(inner, refs, depth + 1).map((p) => p.block) })
        let next = i
        while (next < lines.length && blank(lines[next])) next++
        const follows = next < lines.length ? ITEM.exec(lines[next]) : null
        if (!follows || follows[2].at(-1) !== sort || follows[1].length >= wide) break
        i = next
      }
      add({ kind: 'list', start: ordered ? parseInt(m[2]) : null, items })
    } else if (indent(line) >= 4) {
      const body = []
      for (; i < lines.length && (blank(lines[i]) || indent(lines[i]) >= 4); i++) body.push(outdent(lines[i], 4))
      while (body.length && blank(body[body.length - 1])) { body.pop(); i-- }
      add({ kind: 'code', language: '', text: body.join('\n') })
    } else if ((m = DEFINITION.exec(line))) {
      i++
      const name = m[1].trim().toLowerCase()
      if (!refs.has(name)) refs.set(name, m[2])
      add({ kind: 'def' })
    } else {
      const body = [line.trimStart()]
      let level = 0
      for (i++; i < lines.length && !blank(lines[i]); i++) {
        const under = /^ {0,3}(=+|-+)[ \t]*$/.exec(lines[i])
        if (under) { level = under[1][0] === '=' ? 1 : 2; i++; break }
        if (interrupts(lines, i)) break
        body.push(lines[i].trimStart())
      }
      add(level ? { kind: 'h', level, text: body.join('\n') } : { kind: 'p', text: body.join('\n') })
    }
  }
  return out
}

/** The cells of a table row. A bar inside code or after a backslash is no border. @param {string} line */
function cells(line) {
  const out = []
  let now = '', code = false
  const text = line.trim().replace(/^\|/, '')
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (c === '\\' && text[i + 1] === '|') { now += '|'; i++; continue }
    if (c === '`') code = !code && text.indexOf('`', i + 1) > 0
    if (c === '|' && !code) { out.push(now.trim()); now = '' } else now += c
  }
  if (now.trim() || !out.length) out.push(now.trim())
  return out
}

/** Draws a block. @param {Block} b @param {Refs} refs @returns {HTMLElement | null} */
export function drawBlock(b, refs) {
  switch (b.kind) {
    case 'p': return h('p', inline(b.text, refs))
    // The page has headings of its own, so those of a text come after them.
    case 'h': return h('div.hd', { role: 'heading', 'aria-level': Math.min(6, b.level + 2), data: { level: b.level } }, inline(b.text, refs))
    case 'hr': return h('hr')
    case 'quote': return h('blockquote', b.kids.map((k) => drawBlock(k, refs)))
    case 'list': {
      const items = b.items.map((item) => h('li', { class: item.task === null ? '' : 'task' },
        item.task === null ? null : h('span.box-mark', { class: item.task ? 'yes' : '', role: 'img', 'aria-label': item.task ? 'Done' : 'To do' }),
        item.kids.map((k, i) => (k.kind === 'p' && i === 0 ? h('span.li-text', inline(k.text, refs)) : drawBlock(k, refs)))))
      return b.start === null ? h('ul', items) : h('ol', { start: b.start }, items)
    }
    case 'table': {
      const cell = (/** @type {string} */ tag, /** @type {string} */ text, /** @type {number} */ i) => h(tag, { class: b.align[i] }, inline(text, refs))
      return h('div.md-table', { tabindex: 0, role: 'group', 'aria-label': 'Table' }, h('table', h('thead', h('tr', b.head.map((c, i) => cell('th', c, i)))), h('tbody', b.rows.map((r) => h('tr', r.map((c, i) => cell('td', c, i)))))))
    }
    case 'code': return codeBlock(b.text, b.language)
  }
  return null
}

/** Code with its language and a button that copies it. @param {string} text @param {string} language @returns {HTMLElement} */
export function codeBlock(text, language) {
  const body = h('code', codeLines(reveal(text), language))
  return h('div.codebox', h('pre.code', { tabindex: 0, 'aria-label': language ? `Code, ${language}` : 'Code' }, body), h('div.code-end', language ? h('span', visible(language)) : null, copyButton(() => body.textContent ?? '')))
}

/** The address when it is one a link may go to, else null. @param {string} text */
export function safeLink(text) {
  try {
    const url = new URL(text)
    return ['http:', 'https:', 'mailto:'].includes(url.protocol) ? url.href : null
  } catch { return null }
}

/** Words that open an address through follow of markdown.js, or null when no link may go there. @param {string} href @param {any} children */
export function linkTo(href, children) {
  const to = safeLink(href)
  return to ? h('a.outward', { role: 'link', tabindex: 0, title: to, data: { to } }, children) : null
}

/** @param {string} href @param {Node[]} children @returns {Node[]} */
function link(href, children) {
  const a = linkTo(href, children), said = children.map((c) => c.textContent).join('')
  if (!a) return said === href || !href ? children : [...children, document.createTextNode(` (${visible(href)})`)]
  // Words that name another address than the link goes to are followed by where it goes.
  const named = /^\s*(https?:\/\/)?((?:[\w-]+\.)+[a-z]{2,})(?:[/:?#]|\s*$)/i.exec(said), { host } = new URL(a.dataset.to)
  return named && host && (named[1] || !(languageOfFile(named[2]) || /\.(?:md|txt|pdf|csv|log|docx?|xlsx?|png|jpe?g|gif|zip)$/i.test(named[2]))) && named[2].toLowerCase().replace(/^www\./, '') !== host.replace(/^www\./, '').replace(/:\d+$/, '') ? [a, document.createTextNode(` (${host})`)] : [a]
}

/** Prose with what hides or turns in it written out. The spaces of real languages stay as they are. @param {string} text */
export const visible = (text) => (/^[\t\n\x20-\x7e]*$/.test(text) ? text : text.split(/(\p{Zs}+)/u).map((part, i) => (i % 2 ? part : reveal(part))).join(''))

/** A web address in a text without what closes the sentence around it. @param {string} found */
export function trimLink(found) {
  // How many more of each bracket close than open.
  const over = new Map([[')', 0], ['}', 0], [']', 0]])
  for (const c of found) { const close = c === '(' ? ')' : c === '{' ? '}' : c === '[' ? ']' : ''; if (close) over.set(close, (over.get(close) ?? 0) - 1); else if (over.has(c)) over.set(c, (over.get(c) ?? 0) + 1) }
  let end = found.length
  for (; end > 0; end--) {
    const c = found[end - 1], more = over.get(c)
    if (more !== undefined) { if (more <= 0) break; over.set(c, more - 1) } else if (!'.,;:!?*_~'.includes(c)) break
  }
  return found.slice(0, end)
}

/** A run without a space this long is no word. A browser shapes such a run as a whole, and for the font of the prose that takes seconds, so it
 * gets places to break. @param {string} text @returns {(string | Node)[]} */
const broken = (text) => (/\S{400}/.test(text) ? (text.match(/\S{1,400}|\s+/g) ?? []).flatMap((part) => (part.length === 400 ? [part, h('wbr')] : [part])) : [text])

const SPECIAL = /[\\`*_~[!<\n]|https?:\/\//g, WORD = /[\p{L}\p{N}_]/u, MARK = /[\p{P}\p{S}]/u
/** @typedef {{ node: Text, char: string, count: number, all: number, open: boolean, close: boolean }} Delimiter */

/** Draws what stands inside a block. @param {string} text @param {Refs} refs @param {boolean} [linked] It is inside a link. @returns {Node[]} */
export function inline(text, refs, linked = false) {
  const box = document.createDocumentFragment()
  /** @type {Delimiter[]} */
  const marks = []
  /** @type {Map<number, number> | null} Where each bracket closes, found once. */
  let closes = null
  /** @type {Set<number>} Lengths of backtick runs nothing closes. */
  const lone = new Set()
  let at = 0, plain = '', made = 0
  const flush = () => { if (plain) box.append(...broken(visible(plain))); plain = '' }
  const add = (/** @type {Node[]} */ ...nodes) => { flush(); box.append(...nodes); made++ }
  while (at < text.length && made < MOST) {
    SPECIAL.lastIndex = at
    const found = SPECIAL.exec(text)
    if (!found) break
    const i = found.index, c = text[i]
    plain += text.slice(at, i)
    at = i + 1
    if (c === '\\') {
      if (text[i + 1] === '\n') { add(h('br')); at++ } else if (i + 1 < text.length && MARK.test(text[i + 1])) { plain += text[i + 1]; at++ } else plain += c
    } else if (c === '\n') { plain = plain.trimEnd(); add(h('br')); made-- }
    else if (c === '`') {
      let n = 1
      while (text[i + n] === '`') n++
      let end = -1
      if (!lone.has(n)) for (let k = i + n; (k = text.indexOf('`', k)) >= 0;) { let m = 1; while (text[k + m] === '`') m++; if (m === n) { end = k; break } k += m }
      at = i + n
      if (end < 0) { lone.add(n); plain += text.slice(i, at); continue }
      const code = text.slice(at, end).replace(/\n/g, ' ')
      add(h('code', reveal(/^ .*[^ ].* $/.test(code) ? code.slice(1, -1) : code)))
      at = end + n
    } else if (c === '<') {
      const auto = /^<((?:https?:\/\/|mailto:)[^\s<>]*|[\w.+-]+@[\w-]+(?:\.[\w-]+)+)>/i.exec(text.slice(i, i + 2100))
      const br = /^<br\s*\/?>/i.exec(text.slice(i, i + 8))
      if (br) { add(h('br')); at = i + br[0].length } else if (auto && !linked) { add(...link(auto[1].includes(':') ? auto[1] : `mailto:${auto[1]}`, [document.createTextNode(visible(auto[1]))])); at = i + auto[0].length } else plain += c
    } else if (c === 'h') {
      if (linked || (i > 0 && WORD.test(text[i - 1]))) { plain += found[0]; at = i + found[0].length; continue }
      const [whole] = /^https?:\/\/[^\s<>"'`|\\]+/.exec(text.slice(i, i + 4100)) ?? ['']
      const url = trimLink(whole)
      if (!safeLink(url)) { plain += found[0]; at = i + found[0].length } else { add(...link(url, [document.createTextNode(visible(url))])); at = i + url.length }
    } else if (c === '[' || (c === '!' && text[i + 1] === '[')) {
      const from = c === '!' ? i + 1 : i
      closes ??= brackets(text)
      const to = linked && c === '[' ? undefined : closes.get(from)
      const target = to === undefined ? null : targetOf(text, from, to, refs)
      if (!target || to === undefined) { plain += c; continue }
      const label = text.slice(from + 1, to)
      // The client loads nothing from elsewhere, so an image is a link that says it is one.
      if (c === '!') add(...(linked ? inline(label || 'image', refs, true) : link(target.href, [document.createTextNode(label ? `Image: ${visible(label)}` : 'Image')])))
      else add(...link(target.href, inline(label, refs, true)))
      at = target.end
    } else if (c === '!') plain += c
    else {
      let n = 1
      while (text[i + n] === c) n++
      at = i + n
      const before = i ? text[i - 1] : ' ', after = text[at] ?? ' '
      const space = (/** @type {string} */ x) => /\s/.test(x), left = !space(after) && (!MARK.test(after) || space(before) || MARK.test(before)), right = !space(before) && (!MARK.test(before) || space(after) || MARK.test(after))
      if (c === '~' && n > 2) { plain += text.slice(i, at); continue }
      const node = document.createTextNode(text.slice(i, at))
      add(node)
      marks.push({ node, char: c, count: n, all: n, open: c === '_' ? left && (!right || MARK.test(before)) : left, close: c === '_' ? right && (!left || MARK.test(after)) : right })
    }
  }
  plain += text.slice(at)
  flush()
  emphasize(marks)
  box.normalize()
  return [...box.childNodes]
}

/** Where each square bracket closes. @param {string} text @returns {Map<number, number>} */
function brackets(text) {
  const out = new Map(), open = [], lone = new Set()
  for (let i = 0; i < text.length; i++) {
    if (text[i] === '\\') i++
    else if (text[i] === '`') { let n = 1; while (text[i + n] === '`') n++; const end = lone.has(n) ? -1 : text.indexOf('`'.repeat(n), i + n); if (end < 0) lone.add(n); i = (end < 0 ? i : end) + n - 1 }
    else if (text[i] === '[') open.push(i)
    else if (text[i] === ']' && open.length) out.set(open.pop(), i)
  }
  return out
}

/** The address after the opening parenthesis of a link, with the title that may follow it, and where the link ends. @param {string} text @param {number} from */
function addressAt(text, from) {
  let i = from, depth = 0
  while (/\s/.test(text[i] ?? '')) i++
  const wrapped = text[i] === '<', start = wrapped ? i + 1 : i
  for (i = start; i < text.length && i - start < 4000; i++) {
    const c = text[i]
    if (c === '\\') i++
    else if (wrapped ? c === '>' || c === '\n' : /\s/.test(c)) break
    else if (!wrapped && c === '(' && ++depth > 8) return null
    else if (!wrapped && c === ')' && --depth < 0) break
  }
  if (wrapped && text[i] !== '>') return null
  const href = text.slice(start, i).replace(/\\([!-/:-@[-`{-~])/g, '$1')
  const rest = /^\s*(?:\s(?:"[^"]{0,1000}"|'[^']{0,1000}'|\([^()]{0,1000}\))\s*)?\)/.exec(text.slice(wrapped ? i + 1 : i, i + 1100))
  return rest && depth <= 0 ? { href, end: (wrapped ? i + 1 : i) + rest[0].length } : null
}

/** Where the link goes whose words stand in brackets, and where it ends. @param {string} text @param {number} from @param {number} to @param {Refs} refs */
function targetOf(text, from, to, refs) {
  if (text[to + 1] === '(') {
    const found = addressAt(text, to + 2)
    if (found) return found
  }
  const named = /^\[([^\]]*)\]/.exec(text.slice(to + 1, to + 1000))
  const href = refs.get((named?.[1] || text.slice(from + 1, to)).trim().toLowerCase())
  return href === undefined ? null : { href, end: to + 1 + (named ? named[0].length : 0) }
}

/** Puts what stands between two marks into the element they stand for, by the rules of CommonMark. @param {Delimiter[]} marks */
function emphasize(marks) {
  /** @type {Map<string, number>} How far back no mark of a kind opens, so a text full of them is read once. */
  const bottoms = new Map()
  /** @type {Delimiter[]} */
  const open = []
  for (const closer of marks) {
    while (closer.close && closer.count) {
      const key = `${closer.char}${closer.open}${closer.all % 3}`, bottom = bottoms.get(key) ?? 0
      let k = open.length - 1
      for (; k >= bottom; k--) {
        const o = open[k]
        if (o.char !== closer.char || !o.count) continue
        if (o.char === '~' ? o.count === closer.count : !((o.close || closer.open) && (o.all + closer.all) % 3 === 0 && (o.all % 3 || closer.all % 3))) break
      }
      if (k < bottom) { bottoms.set(key, open.length); break }
      const o = open[k], use = closer.char === '~' ? closer.count : o.count > 1 && closer.count > 1 ? 2 : 1
      const el = document.createElement(closer.char === '~' ? 'del' : use === 2 ? 'strong' : 'em')
      for (let n = o.node.nextSibling; n && n !== closer.node;) { const next = n.nextSibling; el.append(n); n = next }
      o.node.after(el)
      o.count -= use
      closer.count -= use
      o.node.data = o.char.repeat(o.count)
      closer.node.data = closer.char.repeat(closer.count)
      open.length = o.count ? k + 1 : k
      for (const [kind, at] of bottoms) if (at > open.length) bottoms.set(kind, open.length)
    }
    if (closer.open && closer.count) open.push(closer)
  }
}
