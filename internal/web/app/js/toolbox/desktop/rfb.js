// The Remote Framebuffer protocol (RFC 6143) as the desktop speaks it: the handshake, the picture in the encodings its server offers, and the
// person's keys and pointer. It knows neither the page nor the connection. Bytes go in with feed and out with send, and what changed on the
// screen goes to a screen.

import { Inflate } from './inflate.js'

/**
 * What the picture is drawn on. Every color is given as red, green, blue and full opacity.
 * @typedef {object} Screen
 * @property {(width: number, height: number) => void} resize
 * @property {(x: number, y: number, width: number, height: number, rgba: Uint8ClampedArray<ArrayBuffer>) => void} put
 * @property {(x: number, y: number, width: number, height: number, red: number, green: number, blue: number) => void} fill
 * @property {(fromX: number, fromY: number, x: number, y: number, width: number, height: number) => void} copy
 * @property {(x: number, y: number, width: number, height: number, jpeg: Uint8Array) => Promise<void>} picture
 * @property {(width: number, height: number, hotX: number, hotY: number, rgba: Uint8ClampedArray<ArrayBuffer>) => void} cursor A size of zero is no pointer.
 */
/** @typedef {{ open?: (name: string) => void, drawn?: () => void, failed: (why: string) => void }} Hears open: the picture is on its way. drawn: one more update is on the screen. */

/** The encodings by the names of the protocol. */
export const Encoding = Object.freeze({ RAW: 0, COPY: 1, RRE: 2, HEXTILE: 5, TIGHT: 7, ZRLE: 16, SIZE: -223, LAST: -224, CURSOR: -239, SCREENS: -308 })

/** The encodings that keep every pixel as it is, the one that takes least first. */
export const SHARP = [Encoding.COPY, Encoding.ZRLE, Encoding.TIGHT, Encoding.HEXTILE, Encoding.RRE, Encoding.RAW, Encoding.LAST, Encoding.SIZE, Encoding.SCREENS]
/** The same with photographs sent as JPEG of middle quality, for a slow connection. */
export const LIGHT = [Encoding.COPY, Encoding.TIGHT, Encoding.ZRLE, Encoding.HEXTILE, Encoding.RRE, Encoding.RAW, Encoding.LAST, Encoding.SIZE, Encoding.SCREENS, -32 + 5, -256 + 6]

export class Rfb {
  /** @param {{ send: (bytes: Uint8Array) => void, screen: Screen, encodings?: number[] } & Hears} o */
  constructor({ send, screen, encodings = SHARP, open, drawn, failed }) {
    this.send = send
    this.screen = screen
    this.encodings = encodings
    this.hears = { open, drawn, failed }
    this.width = 0
    this.height = 0
    this.name = ''
    /** Whether the handshake is over, so keys and the pointer can go out. */
    this.ready = false
    this.over = false
    this.zrle = new Inflate()
    this.tight = [new Inflate(), new Inflate(), new Inflate(), new Inflate()]
    /** @type {Uint8Array[]} */
    this.parts = []
    this.held = 0
    this.busy = false
    this.run = this.session()
    /** How many bytes the session waits for. */
    this.wants = /** @type {number} */ (this.run.next().value)
  }

  /** Takes bytes of the desktop, in parts of any size. @param {Uint8Array} bytes */
  feed(bytes) {
    if (this.over || !bytes.length) return
    this.parts.push(bytes)
    this.held += bytes.length
    this.pump()
  }

  /** Stops, such as when the connection is gone. */
  close() { this.over = true; this.ready = false; this.parts = []; this.held = 0 }

  /** @param {unknown} error */
  fail(error) {
    if (this.over) return
    this.close()
    this.hears.failed(error instanceof Error ? error.message : String(error))
  }

  pump() {
    if (this.busy) return
    try {
      while (!this.over && this.held >= this.wants) {
        const next = this.run.next(this.cut(this.wants)).value
        if (next instanceof Promise) {
          // A picture inside the picture is unpacked by the browser, and nothing after it may be drawn before it.
          this.busy = true
          next.then(() => { this.busy = false; if (this.over) return; this.wants = /** @type {number} */ (this.run.next(new Uint8Array(0)).value); this.pump() }).catch((error) => this.fail(error))
          return
        }
        this.wants = /** @type {number} */ (next)
      }
    } catch (error) { this.fail(error) }
  }

  /** The next n bytes in one piece. @param {number} n @returns {Uint8Array} */
  cut(n) {
    this.held -= n
    const first = this.parts[0]
    if (first && first.length >= n) {
      if (first.length === n) this.parts.shift()
      else this.parts[0] = first.subarray(n)
      return first.subarray(0, n)
    }
    const out = new Uint8Array(n)
    for (let at = 0; at < n;) {
      const part = this.parts[0], some = Math.min(part.length, n - at)
      out.set(part.subarray(0, some), at)
      at += some
      if (some === part.length) this.parts.shift()
      else this.parts[0] = part.subarray(some)
    }
    return out
  }

  /** The conversation from its first byte on. It yields how many bytes it needs next, or a promise it waits for. @returns {Generator<number | Promise<void>, never, Uint8Array>} */
  *session() {
    const version = ascii(yield 12)
    const [, major, minor] = /^RFB (\d{3})\.(\d{3})\n$/.exec(version) ?? []
    if (!major || Number(major) !== 3 || Number(minor) < 7) throw new Error('The desktop speaks a version of its protocol that this page does not.')
    const last = Number(minor) >= 8
    this.send(bytesOf(last ? 'RFB 003.008\n' : 'RFB 003.007\n'))
    const kinds = (yield 1)[0]
    if (!kinds) throw new Error(yield* this.reason('The desktop refused the connection.'))
    if (!(yield kinds).includes(1)) throw new Error('The desktop asks for a password of its own, which it never does when icebath runs it.')
    this.send(new Uint8Array([1]))
    if (last && u32(yield 4)) throw new Error(yield* this.reason('The desktop refused the connection.'))
    this.send(new Uint8Array([1]))
    const begin = yield 24
    this.name = utf8(yield u32(begin, 20))
    this.sized(u16(begin, 0), u16(begin, 2))
    // Four bytes for each pixel, in the order a canvas has them.
    this.send(new Uint8Array([0, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 0, 8, 16, 0, 0, 0]))
    this.ready = true
    this.encode(this.encodings)
    this.hears.open?.(this.name)
    this.ask(false)
    for (;;) {
      const kind = (yield 1)[0]
      switch (kind) {
        case 0: yield* this.update(); break
        case 1: { const head = yield 5; yield u16(head, 3) * 6; break }
        case 2: break
        case 3: { const head = yield 7; yield Math.abs(i32(head, 3)); break }
        default: throw new Error(`The desktop sent a message this page does not know (${kind}).`)
      }
    }
  }

  /** @param {string} otherwise @returns {Generator<number, string, Uint8Array>} */
  *reason(otherwise) { const size = u32(yield 4); return (size ? utf8(yield Math.min(size, 4096)) : '') || otherwise }

  /** @param {number} width @param {number} height */
  sized(width, height) {
    if (width === this.width && height === this.height) return
    this.width = width
    this.height = height
    this.screen.resize(width, height)
  }

  /**
   * Says how the picture may come. It can change at any time. With Encoding.CURSOR among them the pointer comes by itself, for a person who moves
   * it here, and without it the desktop draws the pointer into the picture, so a person who watches sees where the agent has it.
   * @param {number[]} encodings
   */
  encode(encodings) {
    this.encodings = encodings
    if (this.ready) this.send(message(4 + encodings.length * 4, (v) => { v.setUint8(0, 2); v.setUint16(2, encodings.length); encodings.forEach((e, i) => v.setInt32(4 + i * 4, e)) }))
  }

  /** Asks for the picture: what changed since the last one, or all of it. @param {boolean} changes */
  ask(changes) { this.send(message(10, (v) => { v.setUint8(0, 3); v.setUint8(1, changes ? 1 : 0); v.setUint16(6, this.width); v.setUint16(8, this.height) })) }

  /** One update: some rectangles, each in an encoding of its own. @returns {Generator<number | Promise<void>, void, Uint8Array>} */
  *update() {
    const count = u16(yield 3, 1)
    let whole = false
    for (let i = 0; i < count; i++) {
      const head = yield 12
      const x = u16(head, 0), y = u16(head, 2), w = u16(head, 4), hh = u16(head, 6), how = i32(head, 8)
      if (how === Encoding.LAST) break
      switch (how) {
        case Encoding.RAW: if (w && hh) this.screen.put(x, y, w, hh, opaque(yield w * hh * 4)); break
        case Encoding.COPY: { const from = yield 4; this.screen.copy(u16(from, 0), u16(from, 2), x, y, w, hh); break }
        case Encoding.RRE: yield* this.rre(x, y, w, hh); break
        case Encoding.HEXTILE: yield* this.hextile(x, y, w, hh); break
        case Encoding.TIGHT: yield* this.packed(x, y, w, hh); break
        case Encoding.ZRLE: this.tiles(this.zrle.unpack(yield u32(yield 4)), x, y, w, hh); break
        case Encoding.CURSOR: {
          const seen = yield w * hh * 4, mask = yield ((w + 7) >> 3) * hh, rgba = opaque(seen)
          for (let row = 0; row < hh; row++) for (let col = 0; col < w; col++) if (!(mask[row * ((w + 7) >> 3) + (col >> 3)] & (128 >> (col & 7)))) rgba[(row * w + col) * 4 + 3] = 0
          this.screen.cursor(w, hh, x, y, rgba)
          break
        }
        case Encoding.SIZE: this.sized(w, hh); whole = true; break
        // y says how a size asked for by a client went, and this one asks for none.
        case Encoding.SCREENS: yield (yield 4)[0] * 16; if (!y) { whole ||= w !== this.width || hh !== this.height; this.sized(w, hh) } break
        default: throw new Error(`The desktop sent its picture in a way this page did not ask for (${how}).`)
      }
    }
    this.hears.drawn?.()
    this.ask(!whole)
  }

  /** @param {number} x @param {number} y @param {number} w @param {number} hh @param {Uint8Array} b @param {number} [at] */
  fill(x, y, w, hh, b, at = 0) { this.screen.fill(x, y, w, hh, b[at], b[at + 1], b[at + 2]) }

  /** One color with rectangles of others on it. @param {number} x @param {number} y @param {number} w @param {number} hh @returns {Generator<number, void, Uint8Array>} */
  *rre(x, y, w, hh) {
    const head = yield 8, n = u32(head, 0)
    this.fill(x, y, w, hh, head, 4)
    const all = n ? yield n * 12 : new Uint8Array(0)
    for (let i = 0, at = 0; i < n; i++, at += 12) this.fill(x + u16(all, at + 4), y + u16(all, at + 6), u16(all, at + 8), u16(all, at + 10), all, at)
  }

  /** Tiles of 16 by 16, each plain, of two colors or of many. @param {number} x @param {number} y @param {number} w @param {number} hh @returns {Generator<number, void, Uint8Array>} */
  *hextile(x, y, w, hh) {
    let back = new Uint8Array(4), front = new Uint8Array(4)
    for (let ty = 0; ty < hh; ty += 16) for (let tx = 0; tx < w; tx += 16) {
      const tw = Math.min(16, w - tx), th = Math.min(16, hh - ty), how = (yield 1)[0]
      if (how & 1) { this.screen.put(x + tx, y + ty, tw, th, opaque(yield tw * th * 4)); continue }
      if (how & 2) back = (yield 4).slice()
      if (how & 4) front = (yield 4).slice()
      this.fill(x + tx, y + ty, tw, th, back)
      if (!(how & 8)) continue
      const n = (yield 1)[0], each = how & 16 ? 6 : 2, all = n ? yield n * each : new Uint8Array(0)
      for (let i = 0, at = 0; i < n; i++, at += each) {
        const o = at + each - 2
        this.fill(x + tx + (all[o] >> 4), y + ty + (all[o] & 15), (all[o + 1] >> 4) + 1, (all[o + 1] & 15) + 1, how & 16 ? all : front, how & 16 ? at : 0)
      }
    }
  }

  /** Tiles of 64 by 64 out of a packed stream (ZRLE). @param {Uint8Array} b @param {number} x @param {number} y @param {number} w @param {number} hh */
  tiles(b, x, y, w, hh) {
    let at = 0
    const palette = new Uint8Array(127 * 3)
    const long = () => { let n = 1, v; do { v = b[at++]; n += v } while (v === 255); return n }
    for (let ty = 0; ty < hh; ty += 64) for (let tx = 0; tx < w; tx += 64) {
      const tw = Math.min(64, w - tx), th = Math.min(64, hh - ty), all = tw * th, how = b[at++]
      if (how === 1) { this.fill(x + tx, y + ty, tw, th, b, at); at += 3; continue }
      const out = new Uint8ClampedArray(all * 4)
      const dot = (/** @type {number} */ to, /** @type {Uint8Array} */ from, /** @type {number} */ o) => { out[to * 4] = from[o]; out[to * 4 + 1] = from[o + 1]; out[to * 4 + 2] = from[o + 2]; out[to * 4 + 3] = 255 }
      const colors = how & 127
      if (how && how !== 128) { palette.set(b.subarray(at, at + colors * 3)); at += colors * 3 }
      if (how === 0) for (let i = 0; i < all; i++, at += 3) dot(i, b, at)
      else if (how <= 16) {
        const bits = colors > 4 ? 4 : colors > 2 ? 2 : 1
        for (let row = 0; row < th; row++) {
          for (let col = 0, shift = 8 - bits; col < tw; col++, shift -= bits) {
            if (shift < 0) { shift = 8 - bits; at++ }
            dot(row * tw + col, palette, ((b[at] >> shift) & ((1 << bits) - 1)) * 3)
          }
          at++
        }
      } else if (how === 128) for (let i = 0; i < all;) { const from = at; at += 3; for (let n = long(); n > 0 && i < all; n--) dot(i++, b, from) }
      else if (how > 129) for (let i = 0; i < all;) { const v = b[at++]; for (let n = v & 128 ? long() : 1; n > 0 && i < all; n--) dot(i++, palette, (v & 127) * 3) }
      else throw new Error('The picture of the desktop is damaged.')
      if (at > b.length) throw new Error('The picture of the desktop ends early.')
      this.screen.put(x + tx, y + ty, tw, th, out)
    }
  }

  /** @returns {Generator<number, number, Uint8Array>} */
  *compact() {
    let n = 0
    for (let shift = 0; shift < 21; shift += 7) { const v = (yield 1)[0]; n |= (shift < 14 ? v & 127 : v) << shift; if (!(v & 128)) break }
    return n
  }

  /** A color, a photograph, or pixels packed in one of four streams (Tight). @param {number} x @param {number} y @param {number} w @param {number} hh @returns {Generator<number | Promise<void>, void, Uint8Array>} */
  *packed(x, y, w, hh) {
    const how = (yield 1)[0]
    for (let i = 0; i < 4; i++) if (how & (1 << i)) this.tight[i] = new Inflate()
    if (how >> 4 === 8) { this.fill(x, y, w, hh, yield 3); return }
    if (how >> 4 === 9) { const n = yield* this.compact(); yield this.screen.picture(x, y, w, hh, (yield n).slice()); return }
    if (how >> 4 > 7) throw new Error('The desktop sent its picture in a way this page did not ask for.')
    const filter = how & 64 ? (yield 1)[0] : 0
    let palette = new Uint8Array(0)
    if (filter === 1) palette = (yield ((yield 1)[0] + 1) * 3).slice()
    const colors = palette.length / 3
    const size = (filter === 1 ? (colors <= 2 ? (w + 7) >> 3 : w) : w * 3) * hh
    // A little is sent as it is, since packing it would not make it less.
    const b = size < 12 ? yield size : this.tight[(how >> 4) & 3].unpack(yield yield* this.compact())
    if (b.length < size) throw new Error('The picture of the desktop ends early.')
    const out = new Uint8ClampedArray(w * hh * 4)
    for (let row = 0, to = 0; row < hh; row++) for (let col = 0; col < w; col++, to += 4) {
      out[to + 3] = 255
      if (filter === 1) {
        const o = (colors <= 2 ? (b[row * ((w + 7) >> 3) + (col >> 3)] >> (7 - (col & 7))) & 1 : b[row * w + col]) * 3
        out[to] = palette[o]; out[to + 1] = palette[o + 1]; out[to + 2] = palette[o + 2]
        continue
      }
      for (let c = 0, from = (row * w + col) * 3; c < 3; c++) {
        let v = b[from + c]
        if (filter === 2) {
          const left = col ? out[to - 4 + c] : 0, up = row ? out[to - w * 4 + c] : 0, both = col && row ? out[to - w * 4 - 4 + c] : 0
          v = (v + Math.min(255, Math.max(0, left + up - both))) & 255
        }
        out[to + c] = v
      }
    }
    this.screen.put(x, y, w, hh, out)
  }

  /** Presses or lets go of a key. @param {number} keysym @param {boolean} down */
  key(keysym, down) { if (this.ready) this.send(message(8, (v) => { v.setUint8(0, 4); v.setUint8(1, down ? 1 : 0); v.setUint32(4, keysym) })) }

  /** Where the pointer is and which of its buttons are down: 1 left, 2 middle, 4 right, 8 and 16 the wheel up and down, 32 and 64 left and right.
   * @param {number} x @param {number} y @param {number} buttons */
  pointer(x, y, buttons) {
    if (!this.ready) return
    this.send(message(6, (v) => { v.setUint8(0, 5); v.setUint8(1, buttons); v.setUint16(2, Math.min(this.width - 1, Math.max(0, Math.round(x)))); v.setUint16(4, Math.min(this.height - 1, Math.max(0, Math.round(y)))) }))
  }
}

/** @param {number} size @param {(view: DataView) => void} write */
function message(size, write) { const out = new Uint8Array(size); write(new DataView(out.buffer)); return out }
/** @param {Uint8Array} b @param {number} [at] */
const u16 = (b, at = 0) => (b[at] << 8) | b[at + 1]
/** @param {Uint8Array} b @param {number} [at] */
const i32 = (b, at = 0) => (b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3]
/** @param {Uint8Array} b @param {number} [at] */
const u32 = (b, at = 0) => i32(b, at) >>> 0
/** @param {Uint8Array} b */
const ascii = (b) => String.fromCharCode(...b)
/** @param {Uint8Array} b */
const utf8 = (b) => new TextDecoder().decode(b)
/** @param {string} text */
const bytesOf = (text) => Uint8Array.from(text, (c) => c.charCodeAt(0))
/** Pixels of four bytes with the fourth set to full opacity. @param {Uint8Array} b */
function opaque(b) { const out = new Uint8ClampedArray(b); for (let i = 3; i < out.length; i += 4) out[i] = 255; return out }
