// Completion of what is typed: commands with "/" and references with "@", and the rest of the line in gray. The server ranks and words all of
// it. The list never takes the focus: the field keeps the keys and moves the choice.

import { each, h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { ReferencesService } from '../../gen/references.js'
import { SlashService } from '../../gen/slash.js'
import { here } from '../../link/here.js'
import { SURFACE } from '../../link/host.js'
import { load } from '../../link/load.js'
import { openSetting } from '../../shell/nav.js'
import { kbd, note } from '../../ui/parts.js'
import { commandOf, placeOf, wordsAt } from './text.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/slash.js').Command} Command */
/** @typedef {{ text: string, shown: string, about: string, group: string }} Offer */
/** @typedef {{ word: string, from: number, offers: Offer[] }} Answer What the server offered for a word. from is where the offers go in it. */
/**
 * The list as it stands.
 * @typedef {object} Menu
 * @property {Offer[]} offers
 * @property {boolean} fresh The offers are for the text as it is.
 * @property {boolean} asking The server has not answered for the text as it is.
 * @property {boolean} more Something can still follow the text, as far as the server says.
 * @property {boolean} refs They are references.
 * @property {number} start @property {number} end The part of the text an offer takes the place of.
 * @property {number} at The chosen offer, -1 for none.
 * @property {Command | null} command The command the help is about.
 * @property {string} trouble
 */

/** How long the person pauses before the server is asked for completions, and for the rest of the line. */
const COMPLETE = 60, SUGGEST = 150

let count = 0

/**
 * @param {Chat} chat
 * @param {import('./edit.js').Editor} edit
 * @param {{ quiet?: () => boolean, reads?: boolean, run: () => void }} o quiet keeps the list closed, such as over a recalled message. reads offers only the commands
 *   that change nothing. run sends the line once a key completed it.
 */
export function completion(chat, edit, { quiet = () => false, reads = false, run }) {
  const id = `complete${++count}`
  const folder = () => (chat.id ? chat.now.state.value?.directory ?? '' : chat.start.value.directory)
  const listed = load(() => SlashService.List({ profile: chat.profile, surface: SURFACE, folder: folder() }), { topics: ['skills', 'extensions'], name: 'The commands' })
  /** @returns {Command[]} */
  const commands = () => listed.value?.commands ?? []
  const at = () => { const { from, to } = edit.caret.value; return from === to && !quiet() && !edit.composing.value ? from : -1 }
  const words = computed(() => { const n = at(); return n < 0 ? { line: '', ref: '' } : wordsAt(edit.text, Math.min(n, edit.text.length)) }, (a, b) => a.line === b.line && a.ref === b.ref)

  const line = settled(() => words.value.line, COMPLETE)
  const slash = load(async (call) => {
    const word = line.value
    if (!word) return null
    const a = await call(SlashService.Complete({ profile: chat.profile, line: word, session: chat.id, folder: folder(), surface: SURFACE }))
    return /** @type {Answer} */ ({ word, from: placeOf(word, a.from), offers: a.offers })
  }, { name: 'The completions' })

  const reference = settled(() => (reads ? '' : words.value.ref), COMPLETE)
  const refs = load(async (call) => {
    const word = reference.value
    if (!word) return null
    const a = await call(ReferencesService.Complete({ profile: chat.profile, sessionId: chat.id, word, directory: folder() }))
    return /** @type {Answer} */ ({ word, from: 0, offers: a.offers.map((o) => ({ text: o.text, shown: o.display || o.text, about: o.meta, group: '' })) })
  }, { name: 'The references' })
  /** The kinds of reference, read once the person writes the first one. */
  const wanted = signal(false)
  effect(() => { if (words.value.ref && !reads) wanted.value = true })
  const prefixes = load(() => (wanted.value ? ReferencesService.Prefixes({ profile: chat.profile }) : null), { topics: ['extensions'], name: 'The kinds of reference' })
  const off = () => !!words.value.ref && prefixes.value?.enabled === false

  /** Turns what a lookup answered into the list for the word that ends at the caret. The list of a moment ago stays, as far as it still fits.
   * @param {import('../../link/load.js').Source<Answer | null>} got @param {string} word @param {boolean} isRefs @returns {Menu} */
  function menuOf(got, word, isRefs) {
    const end = Math.max(0, untrack(at))
    /** @type {Menu} */
    const none = { offers: [], fresh: false, asking: false, more: false, refs: isRefs, start: end, end, at: -1, command: null, trouble: '' }
    if (!word) return none
    if (got.state === 'broken') return { ...none, trouble: got.error?.message ?? '' }
    const a = got.value
    if (!a || !(word.startsWith(a.word) || (a.word.startsWith(word) && word.length > a.from))) return none
    const fresh = a.word === word, own = word.slice(a.from), typed = own.replace(/^\//, '').toLowerCase()
    let offers = a.offers.filter((o) => o.text && (fresh || `${o.text} ${o.shown}`.toLowerCase().includes(typed)))
    if (reads && !word.includes(' ')) offers = offers.filter((o) => commandOf(commands(), `/${o.text.trim().replace(/^\//, '')}`).command?.readOnly)
    const more = a.offers.some((o) => o.text.trim() !== own.trim())
    // A word that is written out needs no list that only repeats it.
    if (offers.length === 1 && offers[0].text.trim() === own.trim()) offers = []
    return { ...none, fresh, offers, more, start: end - word.length + a.from }
  }

  /** What the person chose with the arrows, for the words they chose it on. */
  const chosen = signal({ on: '', at: -1 })
  /** The place whose list the person closed. It stays closed until the word is gone. */
  const closed = signal('')
  const menu = computed(() => {
    const { line: l, ref } = words.value
    let m = menuOf(slash, l, false)
    if (ref && !m.offers.length) { const r = menuOf(refs, ref, true); if (r.offers.length || !l) m = r }
    m.asking = !m.fresh && !m.trouble && here.phase.value === 'on' && (l !== '' || m.offers.length > 0)
    const place = `${chat.id} ${m.refs} ${m.start}`
    if (closed.value === place) { m.offers = []; m.asking = false }
    const { command, spaced } = commandOf(commands(), l)
    if (m.offers.length) {
      const typed = edit.text.slice(m.start, m.end)
      if (chosen.value.on === place + l + ref) m.at = Math.min(chosen.value.at, m.offers.length - 1)
      // A word that is whole already leaves Enter to the line.
      else if (!m.offers.some((o) => o.text.trim().toLowerCase() === typed.toLowerCase()) && (m.refs || !spaced || (typed !== '' && command?.argumentMode === 'options'))) m.at = 0
    }
    m.command = m.at >= 0 && !m.refs && !spaced ? commandOf(commands(), `/${m.offers[m.at].text.trim().replace(/^\//, '')}`).command : command
    return m
  })
  effect(() => { const { line: l, ref } = words.value; if (!l && !ref) closed.value = '' })

  const key = () => { const { line: l, ref } = words.peek(), m = menu.peek(); return `${chat.id} ${m.refs} ${m.start}${l}${ref}` }
  /** Moves the choice, around the ends. @param {number} by */
  function step(by) {
    const m = menu.peek(), n = m.offers.length
    chosen.value = { on: key(), at: m.at < 0 && by < 0 ? n - 1 : (m.at + by + n) % n }
  }
  const close = () => { const m = menu.peek(); closed.value = `${chat.id} ${m.refs} ${m.start}` }

  /** Puts an offer in. @param {number} n */
  function take(n) {
    const m = menu.peek(), o = m.offers[n], text = edit.text
    if (!o) return
    let put = o.text
    if (m.refs && !/[/:]$/.test(put)) put += ' '
    if (put.endsWith(' ') && text[m.end] === ' ') put = put.slice(0, -1)
    edit.focus()
    edit.replace(m.start, m.end, put)
  }

  // ---- keys ----

  /** A key that waits for the answer, so it never acts on a list for other text. finish runs the line when nothing can follow it. */
  const late = signal(/** @type {{ key: 'Tab' | 'Enter' | 'finish', text: string } | null} */ (null))
  effect(() => {
    const l = late.value, m = menu.value, now = edit.text
    if (!l || (m.asking && l.text === now)) return
    untrack(() => { late.value = null; if (l.text === now) answered(l.key) })
  })
  /** @param {'Tab' | 'Enter' | 'finish'} what */
  function answered(what) {
    const m = menu.peek()
    if (what === 'finish') { if (!m.more && !m.trouble) run(); return }
    if (!m.offers.length || (what === 'Enter' && m.at < 0)) { if (what === 'Enter') run(); return }
    const { spaced } = commandOf(commands(), words.peek().line)
    const last = m.end === edit.text.length
    take(Math.max(m.at, 0))
    if (what === 'Tab' || m.refs || !last) return
    if (!spaced) { const { command } = commandOf(commands(), edit.text.trim()); if (command && !command.argumentRequired) run() }
    else late.value = { key: 'finish', text: edit.text }
  }
  /** Whether the line is a command that runs without more. */
  const named = () => { const { command, argument } = commandOf(commands(), edit.text); return !!command && !command.argumentRequired && !argument.trim() }

  /** Hears a key of the field. It returns true when the key was for the completion. @param {KeyboardEvent} e */
  function onkey(e) {
    if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return false
    const m = menu.peek(), open = m.offers.length > 0
    switch (e.key) {
      case 'ArrowDown': case 'ArrowUp': if (!open) return false; step(e.key === 'ArrowDown' ? 1 : -1); return true
      case 'Escape': if (!open && !late.peek()) return false; close(); late.value = null; return true
      case 'Tab': case 'Enter': {
        if (e.key === 'Tab' && !open) { if (!ghost.peek()) return false; edit.insert(ghost.peek()); return true }
        if (e.key === 'Enter' && (!(open || m.asking) || (named() && !(m.fresh && m.at >= 0)))) return false
        if (e.repeat) return true
        if (m.asking) late.value = { key: e.key, text: edit.text }
        else answered(e.key)
        return true
      }
      case 'ArrowRight': case 'End':
        if (!ghost.peek()) return false
        edit.insert(ghost.peek())
        return true
    }
    return false
  }

  // ---- the rest of the line ----

  const tail = computed(() => { const t = edit.text; return !reads && at() === t.length && t.trim() && !t.startsWith('!') && !t.includes('\n') && !chat.more.value.folds.some((f) => t.includes(f.label)) ? t : '' })
  const asked = settled(() => tail.value, SUGGEST)
  const suggested = load(async (call) => {
    const word = asked.value
    if (!word) return null
    const a = await call(SlashService.Suggest({ profile: chat.profile, line: word, session: chat.id, folder: folder(), surface: SURFACE }))
    return { word, suffix: a.suffix }
  }, { name: 'The suggestion' })
  // A line without a suggestion looks the same as one the server could not answer for, since nothing depends on it.
  effect(() => { suggested.state; listed.state; prefixes.state })
  // A chosen offer says already how the line goes on.
  const ghost = computed(() => { const t = tail.value, a = suggested.value; return t && menu.value.at < 0 && a?.word === t && edit.focused.value ? a.suffix : '' })

  // ---- what shows ----

  /** The letters that were typed, marked where they are. @param {string} shown */
  function marked(shown) {
    const m = menu.peek(), typed = edit.text.slice(m.start, m.end), low = shown.toLowerCase()
    let from = typed ? low.indexOf(typed.toLowerCase()) : -1, n = typed.length
    // The label of an offer can leave out the sign, and a reference its kind and its folder.
    for (const own of from < 0 ? [typed.slice(1), typed.replace(/^.*[:/]/, '')] : []) if (from < 0 && own) { from = low.indexOf(own.toLowerCase()); n = own.length }
    return from < 0 ? shown : [shown.slice(0, from), h('mark', shown.slice(from, from + n)), shown.slice(from + n)]
  }
  /** @type {HTMLElement} */
  let box
  effect(() => { const m = menu.value; if (m.at >= 0) queueMicrotask(() => box?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' })) })
  const rows = computed(() => {
    const { offers, refs: isRefs, at: now } = menu.value, groups = new Set(offers.map((o) => o.group))
    const naming = !isRefs && !words.value.line.includes(' ')
    let last = ''
    return offers.map((o, i) => {
      const head = groups.size > 1 && o.group !== last ? o.group : ''
      last = o.group
      return { o, i, head, on: i === now, usage: naming ? commandOf(commands(), `/${o.text.trim().replace(/^\//, '')}`).command?.usage ?? '' : '', typed: edit.text }
    })
  })
  const view = () => [
    when(() => off(), () => note('warn', 'References are turned off here, so the server sends "@" as it is written. ', h('button.link', { type: 'button', onclick: () => openSetting('references') }, 'Their settings'))),
    h('div.slash', { ref: (/** @type {any} */ x) => { box = x }, id, role: 'listbox', 'aria-label': () => (menu.value.refs ? 'References' : 'Commands'), hidden: () => !menu.value.offers.length, class: { refs: () => menu.value.refs } },
      each(rows, (r) => `${r.i} ${r.o.text}`, (r) => [
        () => (r.value.head ? h('div.g', { role: 'presentation' }, r.value.head) : null),
        h('div.o', { role: 'option', id: () => `${id}-${r.value.i}`, 'aria-selected': () => String(r.value.on), title: () => [r.value.o.shown, r.value.usage].filter(Boolean).join(' '),
          // The press would take the focus from the field.
          onpointerdown: (/** @type {Event} */ e) => e.preventDefault(), onclick: () => take(r.peek().i) },
        h('span', () => { r.value; return marked(r.value.o.shown) }, ' ', h('span.u', () => r.value.usage)), h('span.help', () => r.value.o.about), () => (r.value.on ? kbd('Tab') : h('span'))),
      ])),
    h('div.sr', { role: 'status' }, () => { const n = menu.value.offers.length; return n ? `${n} ${n === 1 ? 'completion' : 'completions'}` : '' }),
  ]

  /** What the kind of a reference is for, once its name stands there. */
  const kind = () => { const [, name] = /^@([a-z-]+)/.exec(words.value.ref) ?? []; const p = name ? prefixes.value?.prefixes.find((x) => x.name === name) : null; return p ? `${p.written}   ${p.about}` : '' }

  return { id, menu, commands, ghost, waits: () => !!late.value, onkey, view, kind, close, prefixes, off }
}
