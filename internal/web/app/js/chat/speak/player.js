// The speaker of a spoken reply: clips one after the other without a gap, and how much of each sentence sounded, which the server tells the model
// when the person talks over it.

/** How far ahead the first clip starts, so it is there when its time comes. */
const AHEAD = 0.04
/** How often it is looked at how much has sounded. */
const EVERY = 60

/** @typedef {{ index: number, parts: { at: number, long: number }[], last: boolean, ms: number }} Sentence */

/** @param {(sentence: number, ms: number, done: boolean) => void} [played] Hears how much of a sentence sounded so far. done says that it sounded to its end. */
export function player(played = () => {}) {
  const context = new AudioContext()
  /** @type {Sentence[]} The sentences that have not ended, the first one sounding. */
  let line = []
  /** @type {Set<AudioBufferSourceNode>} */
  const sounding = new Set()
  /** When the next clip starts. */
  let next = 0
  /** The byte left over of a sample that was cut in two. */
  let rest = new Uint8Array(0)
  let rate = 24_000, channels = 1
  /** @type {any} */
  let timer = 0
  /** @type {(() => void)[]} */
  let idle = []
  /** Counts the stops, so a clip that was still being read when one came is dropped. */
  let turn = 0
  /** What reads clips, one after the other. */
  let reading = Promise.resolve()

  /** What has sounded by now, less what is still on its way to the speaker. */
  const now = () => context.currentTime - (context.outputLatency || 0)
  const look = () => {
    const at = now()
    for (const s of [...line]) {
      const ms = Math.round(s.parts.reduce((all, p) => all + Math.min(p.long, Math.max(0, at - p.at)), 0) * 1000)
      const over = s.last && s.parts.every((p) => at >= p.at + p.long)
      if (over) { line = line.filter((x) => x !== s); played(s.index, ms, true); continue }
      if (ms > s.ms) { s.ms = ms; played(s.index, ms, false) }
      break
    }
    if (line.length) return
    clearInterval(timer)
    timer = 0
    for (const f of idle) f()
    idle = []
  }
  const watch = () => { timer ||= setInterval(look, EVERY) }
  /** @param {number} index */
  const of = (index) => {
    let s = line.find((x) => x.index === index)
    if (!s) { s = { index, parts: [], last: false, ms: 0 }; line = [...line, s] }
    return s
  }
  /** @param {Sentence} s @param {AudioBuffer} buffer */
  function put(s, buffer) {
    if (context.state === 'suspended') context.resume().catch(() => {})
    const node = context.createBufferSource()
    node.buffer = buffer
    node.connect(context.destination)
    const at = Math.max(next, context.currentTime + AHEAD)
    node.start(at)
    next = at + buffer.duration
    s.parts.push({ at, long: buffer.duration })
    sounding.add(node)
    node.onended = () => sounding.delete(node)
    watch()
  }

  return {
    /** Says that a sentence comes. One that gets no sound counts as done once the ones before it are. @param {number} index */
    sentence(index) { of(index); watch() },
    /** The format of what comes next. @param {number} hertz @param {number} [many] */
    format(hertz, many = 1) { rate = hertz || rate; channels = many || 1; rest = new Uint8Array(0) },
    /** 16-bit samples of a sentence. @param {number} index @param {Uint8Array} data @param {boolean} last */
    samples(index, data, last) {
      const s = of(index)
      const all = rest.length ? new Uint8Array([...rest, ...data]) : data
      const frames = Math.floor(all.length / 2 / channels)
      rest = all.slice(frames * 2 * channels)
      if (frames) {
        const buffer = context.createBuffer(channels, frames, rate), view = new DataView(all.buffer, all.byteOffset)
        for (let c = 0; c < channels; c++) {
          const out = buffer.getChannelData(c)
          for (let i = 0; i < frames; i++) out[i] = view.getInt16((i * channels + c) * 2, true) / 32768
        }
        put(s, buffer)
      }
      if (last) s.last = true
      watch()
    },
    /** A whole file, such as an MP3. It resolves to false when the browser cannot play it. @param {number} index @param {Uint8Array} data */
    file(index, data) {
      const s = of(index), mine = turn
      const read = reading.then(async () => {
        const buffer = await context.decodeAudioData(data.slice().buffer).catch(() => null)
        if (buffer && mine === turn) put(s, buffer)
        return !!buffer
      })
      reading = read.then(() => {})
      return read
    },
    /** Nothing more comes for a sentence. @param {number} index */
    ends(index) { reading.then(() => { of(index).last = true; watch() }) },
    /** The sentence that sounds now and how much of it did, -1 when none does. */
    where() { look(); const s = line[0]; return { sentence: s ? s.index : -1, playedMs: s ? s.ms : 0 } },
    /** Stops at once and drops what waits. Nothing is told of it any more. */
    stop() {
      turn++
      line = []
      rest = new Uint8Array(0)
      for (const node of sounding) { node.onended = null; try { node.stop() } catch { /* It had not started. */ } }
      sounding.clear()
      next = 0
      look()
    },
    /** Resolves once everything sounded. */
    quiet: () => new Promise((/** @type {(v?: any) => void} */ done) => { idle.push(done); watch() }),
    close() { clearInterval(timer); context.close().catch(() => {}) },
  }
}
