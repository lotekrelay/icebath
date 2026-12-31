// A pet as it lives: the frames of one state cut from its sprite sheet, one after the other. Where the cells are, which row a state plays and how
// long a frame stays is all in what the server says about the pet.

import { h } from '../../../core/dom.js'
import { effect, onCleanup } from '../../../core/signal.js'

/** @typedef {import('../../../gen/plugins_pet.js').Pet} Pet */

/**
 * @param {{ pet: Pet, sheet: Uint8Array, state: () => string, shown: () => boolean, label: string }} o shown says whether it moves: a page that does not show rests.
 */
export function sprite({ pet, sheet, state, shown, label }) {
  const w = pet.frameWidth, hh = pet.frameHeight, box = pet.bounds?.width ? pet.bounds : { x: 0, y: 0, width: w, height: hh }
  /** @type {HTMLCanvasElement} */
  const canvas = h('canvas.o-sprite', { width: box.width || 1, height: box.height || 1, role: 'img', 'aria-label': label })
  if (!w || !hh || !sheet.length) return canvas
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches
  /** @type {ImageBitmap | null} */
  let image = null
  let over = false
  /** How many cells of a row are drawn, up to the first blank one. @type {Map<number, number>} */
  const filled = new Map()
  const framesOf = (/** @type {number} */ row) => {
    const known = filled.get(row)
    if (known !== undefined || !image) return known ?? 0
    const probe = /** @type {CanvasRenderingContext2D} */ (h('canvas', { width: w, height: hh }).getContext('2d', { willReadFrequently: true }))
    // On a sheet that also looks around, the idle row holds the pose that faces the person in column 6.
    const most = pet.looks && row === (pet.states.idle ?? 0) ? Math.min(6, pet.columns) : pet.columns
    let n = 0
    for (; n < most; n++) {
      probe.clearRect(0, 0, w, hh)
      probe.drawImage(image, n * w, row * hh, w, hh, 0, 0, w, hh)
      const data = probe.getImageData(0, 0, w, hh).data
      let blank = true
      for (let i = 3; i < data.length && blank; i += 4) if (data[i] > 8) blank = false
      if (blank) break
    }
    filled.set(row, n)
    return n
  }
  const pen = /** @type {CanvasRenderingContext2D} */ (canvas.getContext('2d'))
  const draw = (/** @type {number} */ col, /** @type {number} */ row) => {
    if (!image) return
    pen.clearRect(0, 0, canvas.width, canvas.height)
    pen.drawImage(image, col * w + box.x, row * hh + box.y, box.width, box.height, 0, 0, box.width, box.height)
    canvas.dataset.drawn = `${row}`
  }
  /** Plays a state from its first frame, and returns what ends it. @param {string} name @param {boolean} moves */
  const play = (name, moves) => {
    let row = pet.states[name] ?? pet.states.idle ?? 0, n = framesOf(row)
    if (!n) { row = pet.states.idle ?? 0; n = framesOf(row) }
    if (name === 'asleep') n = Math.min(n, 1)
    let at = 0
    draw(0, row)
    if (!moves || still || n < 2) return () => {}
    const timer = setInterval(() => { at = (at + 1) % n; draw(at, row) }, Math.max(40, pet.frameMs || 160))
    return () => clearInterval(timer)
  }
  let stop = () => {}
  let wanted = { name: 'idle', moves: true }
  const go = () => { stop(); if (image) stop = play(wanted.name, wanted.moves) }
  createImageBitmap(new Blob([/** @type {any} */ (sheet)])).then((made) => { if (over) return made.close(); image = made; go() }, () => { canvas.dataset.broken = '' })
  effect(() => { wanted = { name: state(), moves: shown() }; go() })
  onCleanup(() => { over = true; stop(); image?.close() })
  return canvas
}
