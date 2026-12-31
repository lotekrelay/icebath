// Several files as one, for a browser that saves one file at a time: a ZIP archive that stores its files as they are.

const table = Uint32Array.from({ length: 256 }, (_, n) => { for (let k = 0; k < 8; k++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1; return n >>> 0 })

/** @param {Uint8Array[]} parts */
export function crc32(parts) {
  let c = 0xffffffff
  for (const p of parts) for (const b of p) c = table[(c ^ b) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

/** The parts of an archive with the files in it. @param {{ name: string, parts: Uint8Array[] }[]} files @param {Date} [at] @returns {Uint8Array[]} */
export function zip(files, at = new Date()) {
  const date = ((at.getFullYear() - 1980) << 9) | ((at.getMonth() + 1) << 5) | at.getDate(), time = (at.getHours() << 11) | (at.getMinutes() << 5) | (at.getSeconds() >> 1)
  /** @type {Uint8Array[]} */
  const out = [], index = []
  let offset = 0, listed = 0
  for (const f of files) {
    const name = new TextEncoder().encode(f.name), size = f.parts.reduce((n, p) => n + p.length, 0), sum = crc32(f.parts)
    // Names are UTF-8, and nothing is compressed.
    const about = [0x0800, 0, time, date], sizes = [sum, size, size]
    const head = record(0x04034b50, [20, ...about], sizes, [name.length, 0])
    const entry = record(0x02014b50, [20, 20, ...about], sizes, [name.length, 0, 0, 0, 0], [0, offset])
    out.push(head, name, ...f.parts)
    index.push(entry, name)
    offset += head.length + name.length + size
    listed += entry.length + name.length
  }
  return [...out, ...index, record(0x06054b50, [0, 0, files.length, files.length], [listed, offset], [0])]
}

/** One record: its mark, then numbers of two bytes, of four, of two and of four. @param {number} mark @param {number[]} a @param {number[]} b @param {number[]} c @param {number[]} [d] */
function record(mark, a, b, c, d = []) {
  const view = new DataView(new ArrayBuffer(4 + a.length * 2 + b.length * 4 + c.length * 2 + d.length * 4))
  let at = 0
  const two = (/** @type {number} */ n) => { view.setUint16(at, n, true); at += 2 }, four = (/** @type {number} */ n) => { view.setUint32(at, n, true); at += 4 }
  four(mark)
  a.forEach(two)
  b.forEach(four)
  c.forEach(two)
  d.forEach(four)
  return new Uint8Array(view.buffer)
}
