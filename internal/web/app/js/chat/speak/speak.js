// Voice in the conversation: the strip over the message field that says what is heard, said and waited for, and the two buttons under it. Two keys do
// the work, and the strip says what each does now: Alt+W is the person's voice (talk, send, pause, write by voice) and Alt+Y the other one (stop
// talking, drop what was heard, read aloud). Alt+V starts and ends voice.

import { choose, each, h, when } from '../../core/dom.js'
import { shownKey, useCommands } from '../../core/keys.js'
import { onCleanup, signal, untrack } from '../../core/signal.js'
import { SpeechService, Trigger, VoiceStage } from '../../gen/speech.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { SURFACE } from '../../link/host.js'
import { did, partly, words, worked } from '../../link/outcome.js'
import { openPage } from '../../shell/nav.js'
import { button, iconButton, st } from '../../ui/parts.js'
import { onWake } from '../../voice/wake.js'
import { replyText } from '../log/log.js'
import { aloud, reading } from './aloud.js'
import { listening, loudness } from './ear.js'
import { beginLive, endLive, lively, mute } from './live.js'
import { begin, cancel, end, hush, onSession, pause, press, release, resume, stops, talk } from './talk.js'
import { writer } from './write.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('../../core/keys.js').Command} Command */
/** @typedef {import('../../ui/parts.js').Mark} Mark */
/**
 * What the strip shows.
 * @typedef {object} Scene
 * @property {Mark} mark
 * @property {string} head The one thing that holds, such as "Listening".
 * @property {string} [about]
 * @property {string} [words] The words heard, or the sentence that is read.
 * @property {boolean} [wrong] The words say what failed.
 * @property {Command[]} can
 */

/** What the person chose for the next conversation, empty for what the profile says. @type {import('../../core/signal.js').Signal<{ speak: string, scope: string, again: string, fresh: string }>} */
export const chosen = signal({ speak: '', scope: '', again: '', fresh: '' })
/** @param {string} v */
const said = (v) => (v ? v === 'yes' : undefined)

/** Starting voice reads what the profile says first, so it starts the way the settings say. It is shared by the strip, the buttons and the panel. @type {WeakMap<Chat, ReturnType<typeof make>>} */
const desks = new WeakMap()
/** @param {Chat} chat */
export function desk(chat) {
  let d = desks.get(chat)
  if (!d) desks.set(chat, (d = make(chat)))
  return d
}

/** @param {Chat} chat */
function make(chat) {
  const starting = signal(false)
  /** @type {import('../../gen/speech.js').VoiceReply | null} */
  let standing = null
  const ask = act('Start voice', () => SpeechService.Voice({ profile: chat.profile }), (a) => { standing = a; return did() })
  // The voice is loaded while the person speaks, so the first reply does not wait for it.
  const warm = act('Load the voice', (/** @type {boolean} */ active) => SpeechService.Lease({ profile: chat.profile, lease: here.window, active }), (a) => (a.error ? partly(a.error) : did()))
  /** @param {string} [trigger] Empty for the way the settings say. @param {{ session?: string, profile?: string, begin?: boolean }} [more] */
  async function start(trigger = '', more = {}) {
    if (starting.peek()) return
    starting.value = true
    // The conversation it was pressed in. Who shows another one by the time the server answered starts nothing there.
    const { id: session, profile } = chat
    try {
      if (!worked(await ask.run()) || !standing || chat.id !== session || chat.profile !== profile) return
      const { mode, wake } = standing
      if (!trigger && mode?.chatMode === 'live') return void beginLive(chat)
      // A phrase that is heard on some other surface alone is no way to start here.
      const way = trigger || (wake?.enabled && ['', 'auto', SURFACE].includes(wake.surface) ? Trigger.WAKE_SERVER : mode?.handsFree ? Trigger.OPEN : Trigger.PUSH)
      warm.run(true)
      const { speak, scope, again, fresh } = chosen.peek()
      await begin({ trigger: way, profile: more.profile ?? profile, session: more.session ?? session, speak: said(speak), scope, continuous: said(again), fresh: said(fresh), begin: more.begin })
    } finally { starting.value = false }
  }
  async function stop() { if (lively.on.peek()) return endLive(); await end(); warm.run(false) }
  const write = writer(chat)
  return { starting, start, stop, write, ask, on: () => talk.on.value || lively.on.value || starting.value }
}

/** Why the words said last went nowhere, empty when they did not. @param {import('../../gen/speech.js').Transcribed | null} t */
function dropped(t) {
  if (!t) return ''
  if (t.error) return t.error
  if (t.echo) return 'That was the speaker, so it was dropped.'
  if (t.filtered) return 'That sounded like noise, so it was dropped.'
  if (t.discarded) return 'That was too short or too quiet.'
  return t.noSpeech ? 'No speech was heard.' : ''
}

/** @param {string} title @param {string} key @param {() => void} run @returns {Command} */
const keyed = (title, key, run) => ({ title, key, run, group: 'Voice' })
/** @param {string} title @param {() => void} run @returns {Command} */
const plain = (title, run) => ({ title, run, group: 'Voice' })

/** A spoken conversation at its stage. @param {Chat} chat @returns {Scene} */
function talking(chat) {
  const stage = talk.broken.value ? '' : talk.stage.value, ready = talk.ready.value, open = listening.value
  const pushes = talk.trigger.value === Trigger.PUSH
  const last = dropped(talk.heard.value), part = talk.partial.value, wrong = !!talk.heard.value?.error && !part
  const go = keyed('Talk', 'Alt+W', press), send = keyed('Send', 'Alt+W', release), drop = keyed('Drop it', 'Alt+Y', cancel), rest = plain('Pause', pause)
  /** @type {Scene} */
  let s
  switch (stage) {
    case VoiceStage.IDLE: s = { mark: 'ok', head: 'Ready', about: 'Press to talk, and again to send.', words: last, wrong, can: [go] }; break
    case VoiceStage.WAITING_WAKE: s = { mark: 'on', head: 'Waiting', about: `for “${ready?.phrase ?? ''}”${ready?.wakeCapture === 'local' ? ' on the microphone of the server\'s computer' : ''}`, words: last, wrong, can: [keyed('Talk now', 'Alt+W', press), rest] }; break
    case VoiceStage.LISTENING: s = { mark: 'run', head: open ? 'Listening' : 'Opening the microphone', about: open ? (ready?.stopPhrases.length && talk.trigger.value === Trigger.OPEN ? `Say something, or “${ready.stopPhrases[0]}” to end.` : 'Say something.') : '', words: part || last, wrong,
      can: talk.trigger.value === Trigger.OPEN ? [keyed('Pause', 'Alt+W', pause)] : [send, drop] }; break
    case VoiceStage.HEARING: s = { mark: 'run', head: 'Hearing you', words: part, can: pushes ? [send, drop] : [send, drop, rest] }; break
    case VoiceStage.TRANSCRIBING: s = { mark: 'run', head: 'Writing it down', words: part, can: [] }; break
    case VoiceStage.THINKING: s = { mark: 'run', head: 'Thinking', words: talk.heard.value?.text ?? '', can: [go, ...(ready?.speak ? [keyed('Stay quiet', 'Alt+Y', hush)] : []), ...(pushes ? [] : [rest])] }; break
    case VoiceStage.SPEAKING: s = { mark: 'run', head: 'Speaking', words: talk.sentence.value, can: [go, keyed('Stop talking', 'Alt+Y', hush), ...(pushes ? [] : [rest])] }; break
    case VoiceStage.PAUSED: s = { mark: 'off', head: 'Paused', can: [keyed('Resume', 'Alt+W', resume)] }; break
    default: s = { mark: 'run', head: talk.broken.value ? 'Reaching the server again' : 'Starting voice', can: [] }
  }
  if (talk.notice.value && !s.words) s.words = talk.notice.value
  if (talk.session.value && talk.session.value !== chat.id) {
    s.about = `${s.about ? `${s.about} ` : ''}It talks in another conversation.`
    s.can.push(plain('Show it', () => chat.open({ id: talk.session.peek(), profile: talk.profile.peek() })))
  }
  return s
}

/** The live voice. @returns {Scene} */
function living() {
  if (!lively.started.value) return { mark: 'run', head: 'Starting the live voice', can: [] }
  const work = lively.work.value
  return { mark: lively.muted.value ? 'off' : 'run', head: lively.muted.value ? 'Muted' : work ? 'Working on it' : 'Listening', about: lively.failed.value || (work ? '' : `Talk with ${lively.service.value || 'the live voice'}. It hands work to the agent.`),
    wrong: !!lively.failed.value, words: work || lively.voice.value || lively.person.value, can: [keyed(lively.muted.value ? 'Unmute' : 'Mute', 'Alt+W', () => mute(!lively.muted.peek()))] }
}

/** @param {Chat} chat @returns {Child} */
export function voiceStrip(chat) {
  const d = desk(chat), { write } = d
  // The words that start a conversation show in it, when the person was on the page of a new one.
  onCleanup(onSession((session, profile) => { if (!untrack(() => chat.id) && untrack(chat.active)) chat.open({ id: session, profile }) }))
  // A phrase that ends voice does so when it is typed too.
  chat.intercept = stops
  // The shell opens a conversation on the wake word. Here it is answered: the words that follow go to the agent. The listener rests for as long as
  // that lasts, since only one of them can have the microphone.
  queueMicrotask(() => onWake(async ({ profile, newSession, session }) => {
    await d.start(Trigger.OPEN, { session: newSession ? '' : session || untrack(() => chat.id), profile: profile || untrack(() => chat.profile) })
    await new Promise((/** @type {(v?: any) => void} */ done) => { const timer = setInterval(() => { if (!talk.on.peek()) { clearInterval(timer); done() } }, 300) })
  }))

  /** @returns {Scene | null} */
  const scene = () => {
    if (write.on()) {
      const drop = keyed('Drop it', 'Alt+Y', write.drop)
      if (write.ended.value) return { mark: 'run', head: 'Writing it down', words: write.words.value, can: [drop] }
      return listening.value ? { mark: 'run', head: 'Listening', about: write.words.value ? '' : 'What you say is written into the message.', words: write.words.value, can: [keyed('Done', 'Alt+W', write.finish), drop] } : { mark: 'run', head: 'Opening the microphone', can: [drop] }
    }
    if (talk.on.value) { const s = talking(chat); return { ...s, can: reading.value ? [keyed('Stop reading', 'Alt+Y', () => aloud().quiet()), ...s.can.filter((c) => c.key !== 'Alt+Y')] : s.can } }
    if (lively.on.value) return living()
    if (d.starting.value) return { mark: 'run', head: 'Starting voice', can: [] }
    const failed = d.ask.outcome.value
    if (failed && !worked(failed)) return wrong(words(failed), () => d.ask.clear())
    if (lively.failed.value) return wrong(lively.failed.value, () => { lively.failed.value = '' })
    const over = talk.ended.value
    if (over && !over.plain) {
      const { install } = over, settle = () => { talk.ended.value = null }
      const s = wrong(over.text, settle)
      if (install?.program) s.can.unshift(plain('Install it', () => { settle(); chat.say(`/programs install ${install.program}`) }))
      if (talk.trigger.value === Trigger.WAKE_SERVER) s.can.unshift(plain('Talk without the phrase', () => { settle(); d.start(Trigger.OPEN) }))
      return s
    }
    const went = write.run.outcome.value ?? aloud().run.outcome.value
    if (went && words(went) && !went.error?.stopped) return { mark: went.tone === 'bad' ? 'fail' : 'on', head: words(went), can: [plain('Dismiss', () => { write.run.clear(); aloud().run.clear() })] }
    if (reading.value) return { mark: 'run', head: 'Reading aloud', words: reading.value.split('\n')[0], can: [keyed('Stop reading', 'Alt+Y', () => aloud().quiet())] }
    if (over) return { mark: 'on', head: 'Voice ended', words: over.text, can: [plain('Dismiss', () => { talk.ended.value = null })] }
    return null
  }
  /** @param {string} text @param {() => void} settle @returns {Scene} */
  const wrong = (text, settle) => ({ mark: 'fail', head: text, can: [plain('Set up voice', () => { settle(); openPage('voice') }), plain('Dismiss', settle)] })
  const idle = () => !talk.on.value && !lively.on.value && !d.starting.value && !write.on()

  useCommands(() => {
    const s = scene(), can = (s?.can ?? []).filter((c) => c.key)
    if (idle()) {
      can.push(keyed('Write by voice', 'Alt+W', () => { aloud().quiet(); write.start() }))
      if (!reading.value) can.push({ ...keyed('Read the last reply aloud', 'Alt+Y', () => { aloud().read(untrack(() => replyText(chat)), { profile: chat.profile, session: chat.id }) }), when: () => !!replyText(chat) })
    }
    return [...can, keyed(d.on() ? 'End voice' : 'Talk with the agent', 'Alt+V', () => { if (untrack(d.on)) d.stop(); else d.start() })]
  }, { shown: chat.active })

  return choose(() => { const s = scene(); return !s ? '' : s.mark === 'fail' ? `fail ${s.head}` : 'on' }, (now) => {
    if (!now) return null
    const s = () => scene() ?? /** @type {Scene} */ ({ mark: 'off', head: '', can: [] })
    return h('div.voice', { role: now === 'on' ? 'group' : 'alert', 'aria-label': 'Voice', class: { bad: now !== 'on' } },
      h('i.cut.ice', { class: { work: () => s().mark === 'run' } }),
      h('div.voice-in', h('span.voice-head', st(() => s().mark, () => s().head)),
        when(() => listening.value, () => h('span.level', { role: 'img', 'aria-label': 'The microphone is open' }, [0.12, 0.3, 0.5, 0.7, 0.88].map((at) => h('i', { class: { lit: () => loudness.value >= at } })))),
        h('span.help.about', () => s().about ?? ''), h('span.voice-words', { class: { wrong: () => !!s().wrong }, 'aria-live': 'polite' }, () => s().words ?? '')),
      h('div.voice-acts', each(() => s().can, (c) => c.title, (c) => button({ title: c.peek().title, key: c.peek().key, run: () => c.peek().run() }, { small: true, kind: 'ghost', register: false })),
        when(d.on, () => button({ title: 'End', key: 'Alt+V', run: d.stop }, { small: true, register: false }))))
  })
}

/** @param {Chat} chat @returns {Child} */
export function voiceButtons(chat) {
  const d = desk(chat)
  return [
    when(() => !d.on() && !d.write.on(), () => h('span.voice-buttons',
      iconButton('mic', `Write by voice (${shownKey('Alt+W')})`, () => { aloud().quiet(); d.write.start() }), iconButton('wave', `Talk with the agent (${shownKey('Alt+V')})`, () => { d.start() }))),
  ]
}
