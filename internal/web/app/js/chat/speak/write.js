// Writing by voice (SpeechService.Listen and Feed): what is said goes into the message field at the caret, and nothing is sent.

import { effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { SpeechService } from '../../gen/speech.js'
import { act, task } from '../../link/act.js'
import { SURFACE } from '../../link/host.js'
import { did, failed, note } from '../../link/outcome.js'
import { RATE, joined, pcm } from '../../voice/sound.js'
import { ear } from './ear.js'
import { messageDraft } from '../../shell/nav.js'
import { reading } from './aloud.js'

/** @typedef {import('../../gen/speech.js').Transcript} Transcript */

/** How a dictation went, and nothing when its text is there or the person dropped it. @param {Transcript} t */
function written(t) {
  const { install: need } = t
  if (need?.program) {
    const next = `Install it with /programs install ${need.program}.`
    return t.text ? note(`This was written down without ${need.program}, which was not installed.`, { detail: need.about, next }) : failed(`Writing by voice needs ${need.program}, which was not installed.`, { detail: need.about, next })
  }
  if (t.text || t.error === 'cancelled') return did()
  if (t.echo) return note('Only the speaker was heard, so nothing was written.')
  if (t.filtered) return note('What was heard sounded like noise, so nothing was written.')
  if (t.noSpeech || t.success) return note('No speech was heard, so nothing was written.')
  return failed(t.error)
}

/** @param {import('../chat.js').Chat} chat */
export function writer(chat) {
  /** The words so far, and whether the person stopped, so they are being written down. */
  const words = signal(''), ended = signal(false)
  let id = ''
  /** The conversation it was begun in. */
  let at = ''
  /** @type {Int16Array[]} */
  let parts = []
  let sending = false, closing = false
  const feed = act('Send the sound', (/** @type {any} */ part) => SpeechService.Feed({ id, ...part }), () => did())
  const mic = ear((samples) => { if (ended.peek()) return; parts.push(samples); pump() }, (why) => { run.stop(); run.running?.then(() => { run.outcome.value = failed(why) }) })

  /** Sends what was heard since the last part, one part at a time, and the end once all of it went. */
  async function pump() {
    if (sending || !id) return
    sending = true
    while (parts.length) {
      const all = joined(parts)
      parts = []
      const o = await feed.run({ pcm: pcm(all) })
      if (o.tone === 'bad') { sending = false; run.stop(); return }
    }
    if (closing && id) { closing = false; await feed.run({ end: true }) }
    sending = false
  }
  const run = task('Write by voice', () => SpeechService.Listen({ profile: chat.profile, rate: RATE, endpoint: true, session: chat.id, surface: SURFACE, speaking: reading.peek() }), {
    background: true,
    outcome(m) {
      if (m.opened) { id = m.opened.id; mic.need(true) }
      if (m.partial !== null) words.value = m.partial
      // The server heard the end by itself. It takes no more sound and waits for the word that all of it went.
      if (m.ended && !ended.peek()) { ended.value = true; mic.close(); parts = []; closing = true; pump() }
      if (!m.final) return null
      mic.close()
      if (m.final.text && m.final.error !== 'cancelled') {
        // The words belong to the conversation they were said in, also when the page shows another one by now.
        const said = m.final.text.trim(), home = chat.became(at), draft = messageDraft(home)
        if (chat.id === home) chat.field.insert(said, { apart: true })
        else draft.value = [draft.peek().trimEnd(), said].filter(Boolean).join(' ')
      }
      return written(m.final)
    },
  })
  const start = () => { words.value = ''; ended.value = false; id = ''; at = chat.id; parts = []; closing = false; run.run().then(() => { mic.close(); id = '' }) }
  /** Ends it with its text, or drops one that has not begun to listen. */
  const finish = () => { if (!id) return drop(); ended.value = true; mic.close(); closing = true; pump() }
  /** Drops it with its text. */
  const drop = () => { const had = id; mic.close(); parts = []; if (had) feed.run({ cancel: true }); run.stop() }
  // Who leaves the conversation no longer sees that it listens, so it ends there and keeps its text.
  onCleanup(() => { if (run.pending.peek()) finish() })
  effect(() => { if (chat.id !== chat.became(at)) untrack(() => { if (run.pending.peek() && !ended.peek()) finish() }) })
  return { run, words, ended, start, finish, drop, on: () => run.pending.value }
}
