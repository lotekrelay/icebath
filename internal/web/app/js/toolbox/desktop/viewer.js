// The picture of the desktop on the page: the connection, the canvas, and the person's keys and pointer while they have control.

import { h } from '../../core/dom.js'
import { shownKey } from '../../core/keys.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { DesktopService } from '../../gen/botdesktop.js'
import { pipe } from '../../link/act.js'
import { here } from '../../link/here.js'
import { keysym, keysymOf } from './keys.js'
import { Encoding, LIGHT, Rfb, SHARP } from './rfb.js'

/** The key that takes the keyboard back from the desktop. Every other key goes there, Esc and Tab included. */
export const LEAVE = 'Shift+Escape'

/**
 * How the view stands: resting while nothing is to be seen, opening, open, or ended with why.
 * @typedef {{ state: 'resting' | 'opening' | 'open' | 'ended', why: string, reason: string }} Standing
 */

/**
 * @param {{ wanted: () => boolean, control: () => boolean, light: () => boolean, name: () => string }} o wanted says whether to watch now. control says whether the person has
 *   control, and nothing of the keyboard or the pointer is sent without it. light asks for photographs of less quality.
 */
export function viewer({ wanted, control, light, name }) {
  const standing = signal(/** @type {Standing} */ ({ state: 'resting', why: '', reason: '' }))
  const size = signal({ width: 0, height: 0 })
  /** Whether the keyboard goes to the desktop now. */
  const typing = signal(false)
  const again = signal(0)
  /** @type {HTMLCanvasElement} */
  let canvas
  /** @type {Rfb | null} */
  let rfb = null
  /** @type {ReturnType<typeof pipe<import('../../gen/botdesktop.js').ViewInput, import('../../gen/botdesktop.js').ViewOutput>> | null} */
  let line = null
  let pointer = '', drawn = 0, buttons = 0, at = { x: 0, y: 0 }
  const encodings = () => [...(light() ? LIGHT : SHARP), ...(control() ? [Encoding.CURSOR] : [])]

  /** @type {Map<string, number>} The keys that are down on the desktop, by the key of this keyboard. */
  const down = new Map()
  const letGo = () => { for (const k of down.values()) rfb?.key(k, false); down.clear(); if (buttons) { buttons = 0; rfb?.pointer(at.x, at.y, 0) } }
  /** @param {number} button */
  const bit = (button) => [1, 2, 4][button] ?? 0
  /** @param {MouseEvent} e @param {number} pressed */
  const move = (e, pressed) => {
    const now = size.peek(), box = fitted(canvas.getBoundingClientRect(), now)
    if (!box.width) return
    at = { x: (e.clientX - box.left) * now.width / box.width, y: (e.clientY - box.top) * now.height / box.height }
    buttons = pressed
    rfb?.pointer(at.x, at.y, pressed)
  }
  const leave = () => { const way = /** @type {HTMLElement | null} */ (document.querySelector('.page:not([hidden]) [data-leave]')); if (way) way.focus(); else canvas.blur() }

  // The Tab key passes the picture by: from inside it would go to the desktop and never come out. A button of the page and a click lead in.
  const element = h('canvas.o-screen', {
    ref: (/** @type {any} */ x) => { canvas = x }, width: 1, height: 1, role: 'img', 'aria-label': () => (control() ? `${name()}. The keyboard goes there while this has the focus. ${shownKey(LEAVE)} takes it back.` : name()),
    tabindex: () => (control() ? -1 : null), class: { held: control },
    onfocus: () => { typing.value = control() },
    onblur: () => { typing.value = false; letGo() },
    onkeydown: (/** @type {KeyboardEvent} */ e) => {
      if (!control()) return
      e.preventDefault()
      e.stopPropagation()
      if (e.key === 'Escape' && e.shiftKey) { letGo(); leave(); return }
      if (e.isComposing) return
      const k = keysym(e)
      if (!k) return
      down.set(e.code || e.key, k)
      rfb?.key(k, true)
    },
    onkeyup: (/** @type {KeyboardEvent} */ e) => {
      if (!control()) return
      e.preventDefault()
      e.stopPropagation()
      const id = e.code || e.key, k = down.get(id)
      if (k !== undefined) { down.delete(id); rfb?.key(k, false) }
    },
    onpointerdown: (/** @type {PointerEvent} */ e) => { if (!control()) return; e.preventDefault(); canvas.focus({ preventScroll: true }); canvas.setPointerCapture(e.pointerId); move(e, bit(e.button) | buttons) },
    onpointermove: (/** @type {PointerEvent} */ e) => { if (control()) move(e, buttons) },
    onpointerup: (/** @type {PointerEvent} */ e) => { if (control()) move(e, buttons & ~bit(e.button)) },
    onpointercancel: (/** @type {PointerEvent} */ e) => { if (control()) move(e, 0) },
    oncontextmenu: (/** @type {Event} */ e) => { if (control()) e.preventDefault() },
    onwheel: (/** @type {WheelEvent} */ e) => {
      if (!control()) return
      e.preventDefault()
      const way = Math.abs(e.deltaY) >= Math.abs(e.deltaX) ? (e.deltaY < 0 ? 8 : 16) : e.deltaX < 0 ? 32 : 64
      move(e, buttons | way)
      move(e, buttons & ~way)
    },
  })

  /** @returns {import('./rfb.js').Screen} */
  const screen = () => {
    const pen = /** @type {CanvasRenderingContext2D} */ (canvas.getContext('2d', { alpha: false }))
    return {
      resize: (width, height) => { canvas.width = width; canvas.height = height; size.value = { width, height } },
      put: (x, y, w, hh, rgba) => pen.putImageData(new ImageData(rgba, w, hh), x, y),
      fill: (x, y, w, hh, r, g, b) => { pen.fillStyle = `rgb(${r} ${g} ${b})`; pen.fillRect(x, y, w, hh) },
      copy: (fx, fy, x, y, w, hh) => pen.drawImage(canvas, fx, fy, w, hh, x, y, w, hh),
      picture: async (x, y, w, hh, jpeg) => { const image = await createImageBitmap(new Blob([/** @type {any} */ (jpeg)], { type: 'image/jpeg' })); pen.drawImage(image, x, y, w, hh); image.close() },
      cursor: (w, hh, hx, hy, rgba) => {
        if (!w || !hh) { canvas.style.cursor = 'none'; return }
        const small = h('canvas', { width: w, height: hh })
        small.getContext('2d').putImageData(new ImageData(rgba, w, hh), 0, 0)
        small.toBlob((/** @type {Blob | null} */ blob) => {
          if (!blob) return
          const was = pointer
          pointer = URL.createObjectURL(blob)
          canvas.style.cursor = untrack(control) ? `url(${pointer}) ${hx} ${hy}, default` : ''
          if (was) URL.revokeObjectURL(was)
        })
      },
    }
  }

  // A new connection for each time it is wanted, and for each run of the server.
  const live = computed(() => wanted() && here.phase.value === 'on' && !!here.epoch.value)
  effect(() => {
    again.value; here.epoch.value; here.profile.value
    if (!live.value) { if (untrack(() => standing.value.state) !== 'ended') standing.value = { state: 'resting', why: '', reason: '' }; return }
    untrack(() => {
      standing.value = { state: 'opening', why: '', reason: '' }
      let over = false
      const end = (/** @type {string} */ why, reason = '') => { if (over) return; letGo(); over = true; mine.close(); standing.value = { state: 'ended', why, reason } }
      const mine = new Rfb({
        send: (data) => { if (!over) wire.send({ data }) }, screen: screen(), encodings: encodings(),
        open: () => { standing.value = { state: 'open', why: '', reason: '' } }, drawn: () => { drawn++; canvas.dataset.drawn = String(drawn) },
        failed: (why) => { end(why); wire.close() },
      })
      const wire = pipe(DesktopService.View({}), {
        message: (m) => { if (m.data?.length) mine.feed(m.data); else if (m.end) end(m.end.detail, m.end.reason) },
        end: (error) => end(error ? error.message : 'The desktop ended the view without a reason.', error?.lost ? 'lost' : error?.code ?? ''),
      })
      wire.send({ open: {} })
      rfb = mine
      line = wire
      onCleanup(() => { letGo(); over = true; mine.close(); wire.close(); if (rfb === mine) { rfb = null; line = null } })
    })
  })
  // The person took control or gave it back, or wants another quality: the desktop sends its picture that way from here on.
  effect(() => { const list = encodings(), held = control(); untrack(() => { if (rfb?.ready) rfb.encode(list); if (!held) { typing.value = false; canvas.style.cursor = '' } }) })
  // Closing the window is on purpose, so what this window holds goes back to the agent. A window that only lost its connection keeps it.
  const closing = () => { try { line?.send({ close: true }) } catch { /* The connection went first. */ } }
  addEventListener('pagehide', closing)
  onCleanup(() => { removeEventListener('pagehide', closing); if (pointer) URL.revokeObjectURL(pointer) })

  return {
    element, standing, size, typing,
    /** Watches again after the view ended. */
    reopen: () => { standing.value = { state: 'resting', why: '', reason: '' }; again.update((n) => n + 1) },
    /** Puts the keyboard on the desktop. */
    enter: () => canvas.focus({ preventScroll: true }),
    /** Types a text there, for a keyboard that is on the screen of a phone, or a text that was copied here. @param {string} text */
    type: (text) => { if (!untrack(control)) return; for (const c of text.replace(/\r\n?/g, '\n')) { const k = keysymOf(c); rfb?.key(k, true); rfb?.key(k, false) } },
    /** Presses a key there, with others held. @param {string} key @param {string[]} [held] */
    press: (key, held = []) => { if (!untrack(control)) return; const all = [...held, key].map((k) => keysym({ key: k })); for (const k of all) rfb?.key(k, true); for (const k of all.reverse()) rfb?.key(k, false) },
  }
}

/** Where the picture stands in the canvas, which keeps its shape. @param {DOMRect} r @param {{ width: number, height: number }} s */
function fitted(r, s) {
  const scale = Math.min(r.width / s.width, r.height / s.height) || 0
  const width = s.width * scale, height = s.height * scale
  return { left: r.left + (r.width - width) / 2, top: r.top + (r.height - height) / 2, width, height }
}
