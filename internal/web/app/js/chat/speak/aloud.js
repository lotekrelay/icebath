// Reading a text aloud (SpeechService.Speak). There is one voice for the window: a text asked for while another is read takes its place.

import { root, signal } from '../../core/signal.js'
import { SpeechService } from '../../gen/speech.js'
import { task } from '../../link/act.js'
import { SURFACE } from '../../link/host.js'
import { did, failed, note } from '../../link/outcome.js'
import { player } from './player.js'
import { playing, talk } from './talk.js'
import { spoken } from './words.js'

/** What is read now, empty for nothing. */
export const reading = signal('')

const make = () => {
  /** @type {ReturnType<typeof player> | null} */
  let speaker = null
  let part = 0, format = ''
  /** The bytes of a clip that is a whole file. @type {Uint8Array[]} */
  let file = []
  let unknown = false
  function flush() {
    if (!file.length || !speaker) return
    const all = new Uint8Array(file.reduce((n, p) => n + p.length, 0))
    file.reduce((at, p) => { all.set(p, at); return at + p.length }, 0)
    file = []
    speaker.file(part, all).then((played) => { if (!played) unknown = true })
  }
  const run = task('Read aloud', (/** @type {string} */ words, /** @type {{ profile: string, session: string }} */ at) => SpeechService.Speak({ profile: at.profile, session: at.session, text: words, live: true, surface: SURFACE }), {
    background: true,
    outcome(m) {
      if (m.install) return failed(`Reading aloud needs ${m.install.program}, which was not installed.`, { detail: m.install.about, next: `Install it with /programs install ${m.install.program}.` })
      if (m.clip) { flush(); part++; format = m.clip.format; if (format === 'pcm') speaker?.format(m.clip.rate) }
      if (m.data?.length) { if (format === 'pcm') speaker?.samples(part, m.data, false); else file.push(m.data) }
      return did()
    },
  })
  const quiet = () => { run.stop(); speaker?.close(); speaker = null; file = []; if (reading.peek() && talk.on.peek()) playing(false); reading.value = '' }
  return {
    run, quiet,
    /** @param {string} text Markdown. @param {{ profile: string, session: string }} at */
    async read(text, at) {
      quiet()
      while (run.running) await run.running
      const words = spoken(text)
      if (!words) { run.outcome.value = note('There are no words to read in it, only code.'); return }
      const mine = (speaker = player())
      part = 0
      unknown = false
      reading.value = words
      // The conversation hears the speaker, so it is told that this is not the person.
      if (talk.on.peek()) playing(true)
      const o = await run.run(words, at)
      if (speaker !== mine) return
      flush()
      for (let i = 1; i <= part; i++) mine.ends(i)
      if (o.tone !== 'bad') await mine.quiet()
      if (speaker !== mine) return
      quiet()
      if (unknown) run.outcome.value = failed('This browser cannot play what the voice sends.', { next: 'Pick another voice in the voice settings.' })
    },
  }
}
/** @type {ReturnType<typeof make> | null} */
let one = null
/** The one voice of this window. */
export const aloud = () => (one ??= root(make))
