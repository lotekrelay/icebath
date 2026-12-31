// One widget, open. The server keeps nothing of it: the state of the widget is held here, every call sends it, and what Render answers is drawn at
// the size of the box in character cells. What a widget draws is written by an extension. It becomes text and pictures and nothing else, it stays
// inside its box, and it gets keys only while its box has the focus.

import { h, when } from '../../core/dom.js'
import { nameOf, shownKey } from '../../core/keys.js'
import { batch, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { WidgetService } from '../../gen/extensions.js'
import { Mode, Role } from '../../gen/extensions_protocol.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { button, kbd, note, st } from '../../ui/parts.js'
import { widgetKey } from './shared.js'

/** @typedef {import('../../gen/extensions.js').Widget} Widget */
/** @typedef {import('../../gen/extensions_protocol.js').WidgetLine} Line */
/** @typedef {import('../../gen/extensions_protocol.js').WidgetState} State */
/** @typedef {{ name?: string, text?: string, ctrl?: boolean, alt?: boolean, shift?: boolean, paste?: boolean }} Key */

/** The most a widget may put on the page. A well-made one draws no more than the size it is asked for. */
const MOST_LINES = 600, MOST_TEXT = 2000, MOST_PASTE = 1 << 20
/** The largest size a widget is asked for, in cells. */
const MOST_COLS = 400, MOST_ROWS = 200
/** The pictures a browser draws as pixels. A drawing with code or addresses in it, such as SVG, is not among them. */
const PICTURES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/bmp', 'image/x-icon', 'image/vnd.microsoft.icon']

const roles = /** @type {Record<string, string>} */ ({ [Role.PRIMARY]: 'primary', [Role.ACCENT]: 'accent', [Role.MUTED]: 'muted', [Role.LABEL]: 'lab', [Role.OK]: 'ok', [Role.ERROR]: 'error', [Role.WARN]: 'warn' })
const names = /** @type {Record<string, string>} */ ({ Escape: 'esc', Enter: 'enter', Tab: 'tab', Backspace: 'backspace', Delete: 'delete', Insert: 'insert', ' ': 'space', ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right', Home: 'home', End: 'end', PageUp: 'pgup', PageDown: 'pgdn' })

/** The key of the widget protocol for a key of the browser, null for one that no widget has a name for. @param {KeyboardEvent} e @returns {Key | null} */
export function keyOf(e) {
  // AltGr types a character and is reported as Ctrl with Alt.
  const typed = e.getModifierState('AltGraph'), ctrl = e.ctrlKey && !typed, alt = e.altKey && !typed
  const name = names[e.key] ?? (/^F([1-9]|1\d|2[0-4])$/.test(e.key) ? e.key.toLowerCase() : [...e.key].length === 1 ? e.key.toLowerCase() : '')
  if (!name) return null
  const letter = [...e.key].length === 1
  return { name, ctrl, alt, shift: e.shiftKey, text: letter && !ctrl && !alt ? e.key : '' }
}

/** Whether a key stays the browser's or the person's own: reloading, tabs, the address, pasting, and copying what is selected. @param {KeyboardEvent} e */
function theirs(e) {
  if (e.metaKey || ['F5', 'F11', 'F12'].includes(e.key)) return true
  if (e.shiftKey && e.key === 'Insert') return true
  if (!e.ctrlKey || e.altKey) return false
  const k = e.key.toLowerCase()
  return ['r', 't', 'w', 'n', 'l', 'v', 'tab', '0', '+', '-', '='].includes(k) || (k === 'c' && !!getSelection()?.toString())
}

/** The key that takes the keyboard back from a widget, as the client writes keys. */
const LEAVE = 'Ctrl+]'
/** Whether it is the key that takes the keyboard back from a widget. The place of the key counts too, for a keyboard that has "]" elsewhere. @param {KeyboardEvent} e */
const leaves = (e) => nameOf(e) === LEAVE || (e.ctrlKey && !e.altKey && !e.metaKey && e.code === 'BracketRight')

/** Whether two views draw the same. @param {Line[]} a @param {Line[]} b */
const same = (a, b) => a.length === b.length && a.every((l, i) => {
  const o = b[i]
  return l.picture.length === o.picture.length && l.picture.every((x, n) => x === o.picture[n]) && l.spans.length === o.spans.length && l.spans.every((s, n) => { const t = o.spans[n]; return s.text === t.text && s.role === t.role && s.bold === t.bold && s.italic === t.italic && s.underline === t.underline })
})

/**
 * @param {{ widget: Widget, state: State, close: (why: string) => void }} o state is what Open answered. close is called when the widget closes itself or is gone.
 */
export function widgetStage({ widget, state: first, close }) {
  const spec = /** @type {NonNullable<Widget['spec']>} */ (widget.spec)
  const at = { extension: widget.extension, id: widget.key }
  /** What the last call returned. Every call sends it. */
  let state = first.state
  const size = signal({ cols: 0, rows: 0 }, (a, b) => a.cols === b.cols && a.rows === b.rows)
  const view = signal(/** @type {Line[] | null} */ (null))
  /** Why the last call failed. It is said once and goes with the next call that works, and what was drawn before stays. */
  const trouble = signal('')
  /** Set while a key is on its way. No tick is sent then. */
  const pressing = signal(false), moved = signal(0)
  const held = signal(false)
  const every = spec.refresh ? Math.max(100, spec.refresh) : 0
  let due = Date.now() + every, over = false

  onCleanup(() => { over = true })

  /** Takes the state a call returned. It returns false when the widget closed itself. @param {State | null} next */
  const took = (next) => {
    if (!next?.open) { if (!over) { over = true; close('') } return false }
    state = next.state
    return true
  }
  /** @param {import('../../link/refusal.js').Refusal} error */
  const missed = (error) => {
    if (error.stopped || error.lost) return
    if (error.code === 'not_found') { if (!over) { over = true; close(error.message) } return }
    trouble.value = error.message
  }

  // One round: a tick when one is due, then what the widget draws. A change of the size and every key start a round at once.
  load(async (call) => {
    const { cols, rows } = size.value
    moved.value
    if (!cols || pressing.value || over) return undefined
    try {
      // A widget that ticks may fail one tick and work at the next, so a failure is said and the pace stays.
      if (spec.tick && every && Date.now() >= due) {
        due = Date.now() + every
        const ticked = await call(WidgetService.Tick({ ...at, state }))
        if (!took(ticked.state)) return true
      }
      const drawn = await call(WidgetService.Render({ ...at, state, cols, rows }))
      const lines = drawn.view?.lines ?? []
      batch(() => { trouble.value = ''; if (!view.peek() || !same(/** @type {Line[]} */ (view.peek()), lines)) view.value = lines })
    } catch (error) { missed(/** @type {any} */ (error)) }
    return true
  }, { every: every || undefined, name: spec.help })

  const press = act('Send the key', (/** @type {Key} */ key) => WidgetService.Press({ ...at, state, key }), (a) => { took(a.state); return did() })
  effect(() => { press.outcome.value })
  /** @type {Key[]} */
  let queue = []
  const send = async (/** @type {Key} */ key) => {
    queue.push(key)
    if (pressing.peek()) return
    pressing.value = true
    while (queue.length && !over) {
      const o = await press.run(/** @type {Key} */ (queue.shift()))
      if (o.tone !== 'bad') { trouble.value = ''; continue }
      // Keys that wait behind one that failed were typed for a state that never came.
      queue = []
      if (o.error) missed(o.error)
    }
    batch(() => { pressing.value = false; moved.value++ })
  }

  /** @type {HTMLTextAreaElement} */
  let keys
  /** @type {HTMLElement} */
  let back
  const typed = () => {
    // What a phone's keyboard or an input method typed comes as text, one character after the other.
    const text = keys.value
    keys.value = ''
    for (const c of text) send(c === '\n' ? { name: 'enter' } : { text: c, name: c === ' ' ? 'space' : c.toLowerCase(), shift: c !== c.toLowerCase() })
  }
  const onkeydown = (/** @type {KeyboardEvent} */ e) => {
    if (leaves(e)) { e.preventDefault(); e.stopPropagation(); back.focus(); return }
    // Nothing that is pressed here reaches the page around the widget.
    e.stopPropagation()
    if (e.isComposing || theirs(e)) return
    const key = keyOf(e)
    if (!key) return
    e.preventDefault()
    send(key)
  }
  const field = !spec.input ? null : h('textarea.widget-keys', {
    ref: (/** @type {any} */ x) => { keys = x }, 'aria-label': `Keys for ${spec.help || spec.id}. ${shownKey(LEAVE)} leaves it.`, autocomplete: 'off', autocapitalize: 'off', spellcheck: false, rows: 1, 'data-focus': spec.mode === Mode.MODAL,
    onfocus: () => { held.value = true }, onblur: () => { held.value = false }, onkeydown, onkeyup: (/** @type {Event} */ e) => e.stopPropagation(),
    oninput: (/** @type {any} */ e) => { if (!e.isComposing) typed() }, oncompositionend: () => setTimeout(typed),
    onpaste: (/** @type {ClipboardEvent} */ e) => { e.preventDefault(); e.stopPropagation(); const text = (e.clipboardData?.getData('text/plain') ?? '').slice(0, MOST_PASTE); if (text) send({ text, paste: true }) },
  })
  const ruler = h('span.widget-ruler', { 'aria-hidden': 'true' }, '0'.repeat(50))
  const canvas = h('div.widget-canvas', { role: spec.input ? 'group' : 'region', 'aria-label': `What ${spec.id} shows`, tabindex: spec.input ? -1 : 0, dir: 'ltr', onmouseup: () => { if (spec.input && !getSelection()?.toString()) keys.focus() } })
  effect(() => { const lines = view.value; untrack(() => draw(canvas, lines)) })
  onCleanup(() => draw(canvas, null))
  const measure = () => {
    const cell = ruler.getBoundingClientRect(), style = getComputedStyle(canvas)
    const width = canvas.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight), height = canvas.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom)
    if (!cell.width || width <= 0 || height <= 0) return
    size.value = { cols: Math.max(1, Math.min(MOST_COLS, Math.floor(width / (cell.width / 50)))), rows: Math.max(1, Math.min(MOST_ROWS, Math.floor(height / cell.height))) }
  }
  const watch = new ResizeObserver(() => requestAnimationFrame(measure))
  onCleanup(() => watch.disconnect())
  return h('section.widget', { 'aria-label': `The widget ${widgetKey(widget)}`, ref: () => { watch.observe(canvas); watch.observe(ruler); document.fonts?.ready.then(measure) } },
    h('div.row.widget-top', () => (trouble.value ? st('fail', 'stopped answering') : view.value ? st(every ? 'run' : 'ok', every ? 'live' : 'open') : st('run', 'starting')), h('span.grow'),
      spec.input ? h('span.help', () => (held.value ? ['Every key goes to it. ', kbd(LEAVE), ' takes them back.'] : 'It takes keys once you are in it.')) : null,
      spec.input ? button({ title: 'Type into it', run: () => keys.focus() }, { small: true }) : null,
      h('button.btn.sm', { type: 'button', ref: (/** @type {any} */ x) => { back = x }, onclick: () => close('') }, 'Close it')),
    when(() => trouble.value, () => note('warn', () => trouble.value, ' ', every ? null : h('button.link', { type: 'button', onclick: () => { moved.value++ } }, 'Try again'))),
    h('div.widget-box', { class: { held: () => held.value } }, ruler, field, canvas))
}

/** The addresses of the pictures an element shows, given back once others took their place. @type {WeakMap<Element, string[]>} */
const addresses = new WeakMap()

/** Draws a view: a line for each line, a span for each span, and only text in them. @param {HTMLElement} at @param {Line[] | null} lines */
function draw(at, lines) {
  const old = addresses.get(at) ?? [], mine = (turns.get(at) ?? 0) + 1
  turns.set(at, mine)
  /** @type {string[]} */
  const now = []
  const shown = (lines ?? []).slice(0, MOST_LINES)
  const out = shown.map((line) => {
    if (line.picture.length) {
      if (!PICTURES.includes(line.pictureMime)) return h('div.wl.muted', 'A picture this browser does not draw is left out.')
      const url = URL.createObjectURL(new Blob([/** @type {any} */ (line.picture)], { type: line.pictureMime }))
      now.push(url)
      return h('div.wl.pic', h('img', { src: url, alt: 'A picture the widget draws', draggable: 'false', onerror: (/** @type {any} */ e) => { if (e.target.isConnected) e.target.replaceWith(h('span.muted', 'The picture cannot be read.')) } }))
    }
    let left = MOST_TEXT
    return h('div.wl', line.spans.map((s) => {
      const text = s.text.slice(0, left)
      left -= text.length
      return text ? h('span', { class: [roles[s.role] ?? '', s.bold ? 'b' : '', s.italic ? 'i' : '', s.underline ? 'u' : ''].filter(Boolean).join(' ') }, text) : null
    }))
  })
  if (lines && lines.length > MOST_LINES) out.push(h('div.wl.muted', `It draws ${lines.length} lines, and the first ${MOST_LINES} are shown.`))
  // A picture that is drawn again keeps the last one on screen until the new one is decoded, so an animation does not blink.
  const was = at.querySelector('.pic img'), next = out.map((l) => l.querySelector('img')).find(Boolean)
  const swap = () => { at.replaceChildren(...out); for (const url of old) URL.revokeObjectURL(url) }
  addresses.set(at, now)
  if (!was || !next) return swap()
  next.decode().catch(() => {}).then(() => { if (turns.get(at) === mine) swap(); else for (const url of [...old, ...now]) URL.revokeObjectURL(url) })
}
/** Counts the views an element was given, so a picture that is decoded late does not take the place of a newer view. @type {WeakMap<Element, number>} */
const turns = new WeakMap()
