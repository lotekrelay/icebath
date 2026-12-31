// Unpacks a zlib stream (RFC 1950 and 1951) that arrives in parts, each of which the sender flushed. The desktop packs every rectangle of a kind
// into one such stream for the whole connection. The browser's own DecompressionStream answers at some later time, and a rectangle has to be
// drawn before the next one is.

const FAST = 10
/** Lengths and distances of a match: the smallest value of each code and how many bits follow it. */
const lengths = [3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258]
const lengthBits = [0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0]
const distances = [1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577]
const distanceBits = [0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13]
const order = [16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15]

/** @typedef {{ fast: Uint16Array, count: Uint16Array, symbol: Uint16Array }} Codes */

/** The codes of an alphabet from how long each is. Short ones are looked up at once, and the rest bit by bit. @param {ArrayLike<number>} sizes @returns {Codes} */
function codes(sizes) {
  const count = new Uint16Array(16), next = new Uint16Array(16), first = new Uint16Array(16), symbol = new Uint16Array(sizes.length), fast = new Uint16Array(1 << FAST)
  for (let i = 0; i < sizes.length; i++) count[sizes[i]]++
  count[0] = 0
  for (let i = 1, code = 0, at = 0; i < 16; i++) { code = (code + count[i - 1]) << 1; next[i] = code; first[i] = at; at += count[i] }
  for (let i = 0; i < sizes.length; i++) {
    const size = sizes[i]
    if (!size) continue
    symbol[first[size]++] = i
    let code = next[size]++, turned = 0
    if (size > FAST) continue
    for (let b = 0; b < size; b++) { turned = (turned << 1) | (code & 1); code >>= 1 }
    for (let at = turned; at < 1 << FAST; at += 1 << size) fast[at] = (i << 4) | size
  }
  return { fast, count, symbol }
}

/** The codes of a block that brings none of its own. */
const fixed = {
  literal: codes(Uint8Array.from({ length: 288 }, (_, i) => (i < 144 ? 8 : i < 256 ? 9 : i < 280 ? 7 : 8))),
  distance: codes(new Uint8Array(30).fill(5)),
}

export class Inflate {
  constructor() {
    /** The last 32 KiB of what was unpacked, which later parts refer back to. */
    this.past = /** @type {Uint8Array} */ (new Uint8Array(0))
    this.begun = false
    this.bits = 0
    this.held = 0
    this.input = /** @type {Uint8Array} */ (new Uint8Array(0))
    this.at = 0
    this.out = /** @type {Uint8Array} */ (new Uint8Array(0))
    this.size = 0
  }

  /** Unpacks one part. @param {Uint8Array} input @returns {Uint8Array} */
  unpack(input) {
    this.input = input
    this.at = 0
    if (!this.begun) {
      if (input.length < 2 || (input[0] & 15) !== 8 || ((input[0] << 8) | input[1]) % 31) throw new Error('The desktop sent packed data that is not zlib.')
      this.begun = true
      this.at = 2
    }
    const start = this.past.length
    this.out = new Uint8Array(Math.max(1 << 16, start + input.length * 4))
    this.out.set(this.past)
    this.size = start
    while (this.at < input.length || this.held >= 8) this.block()
    const all = this.out.subarray(start, this.size)
    this.past = this.out.slice(Math.max(0, this.size - 32768), this.size)
    this.input = new Uint8Array(0)
    return all
  }

  /** @param {number} n */
  take(n) {
    while (this.held < n) {
      if (this.at >= this.input.length) throw new Error('The packed data of the desktop ends early.')
      this.bits |= this.input[this.at++] << this.held
      this.held += 8
    }
    const v = this.bits & ((1 << n) - 1)
    this.bits >>>= n
    this.held -= n
    return v
  }

  /** @param {Codes} c */
  symbol(c) {
    while (this.held < 15 && this.at < this.input.length) { this.bits |= this.input[this.at++] << this.held; this.held += 8 }
    const found = c.fast[this.bits & ((1 << FAST) - 1)]
    if (found && (found & 15) <= this.held) { this.bits >>>= found & 15; this.held -= found & 15; return found >> 4 }
    for (let size = 1, code = 0, first = 0, at = 0; size < 16; size++) {
      code |= this.take(1)
      const n = c.count[size]
      if (code - n < first) return c.symbol[at + code - first]
      at += n
      first = (first + n) << 1
      code <<= 1
    }
    throw new Error('The packed data of the desktop is damaged.')
  }

  /** @param {number} more */
  room(more) {
    if (this.size + more <= this.out.length) return
    const next = new Uint8Array(Math.max(this.out.length * 2, this.size + more))
    next.set(this.out.subarray(0, this.size))
    this.out = next
  }

  block() {
    this.take(1)
    switch (this.take(2)) {
      case 0: return this.stored()
      case 1: return this.packed(fixed.literal, fixed.distance)
      case 2: return this.described()
    }
    throw new Error('The packed data of the desktop is damaged.')
  }

  stored() {
    // The bits up to the next byte say nothing. Whole bytes read ahead are given back.
    this.bits >>>= this.held & 7
    this.held -= this.held & 7
    const size = this.take(16)
    if (this.take(16) !== (~size & 0xffff)) throw new Error('The packed data of the desktop is damaged.')
    this.at -= this.held >> 3
    this.bits = this.held = 0
    if (this.at + size > this.input.length) throw new Error('The packed data of the desktop ends early.')
    this.room(size)
    this.out.set(this.input.subarray(this.at, this.at + size), this.size)
    this.size += size
    this.at += size
  }

  described() {
    const literals = this.take(5) + 257, far = this.take(5) + 1, n = this.take(4) + 4, sizes = new Uint8Array(19)
    for (let i = 0; i < n; i++) sizes[order[i]] = this.take(3)
    const by = codes(sizes), all = new Uint8Array(literals + far)
    for (let i = 0; i < all.length;) {
      const s = this.symbol(by)
      if (s < 16) { all[i++] = s; continue }
      if (s === 16 && !i) throw new Error('The packed data of the desktop is damaged.')
      const value = s === 16 ? all[i - 1] : 0
      const times = s === 16 ? 3 + this.take(2) : s === 17 ? 3 + this.take(3) : 11 + this.take(7)
      all.fill(value, i, (i += times))
    }
    this.packed(codes(all.subarray(0, literals)), codes(all.subarray(literals)))
  }

  /** @param {Codes} literal @param {Codes} distance */
  packed(literal, distance) {
    for (;;) {
      const s = this.symbol(literal)
      if (s === 256) return
      if (s < 256) { this.room(1); this.out[this.size++] = s; continue }
      const length = lengths[s - 257] + this.take(lengthBits[s - 257]), d = this.symbol(distance), back = distances[d] + this.take(distanceBits[d])
      if (back > this.size) throw new Error('The packed data of the desktop refers to what was never sent.')
      this.room(length)
      for (let i = 0; i < length; i++, this.size++) this.out[this.size] = this.out[this.size - back]
    }
  }
}
