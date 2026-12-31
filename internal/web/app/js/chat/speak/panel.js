// The panel of voice: the ways to talk with what each runs on, voice on the server's own computer, and every open voice conversation.

import { choose, each, h } from '../../core/dom.js'
import { computed, effect, signal } from '../../core/signal.js'
import { ControlKind, SpeechService, Trigger, VoiceService, VoiceStage } from '../../gen/speech.js'
import { act } from '../../link/act.js'
import { live } from '../../link/live.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { openPage } from '../../shell/nav.js'
import { choices, tabs } from '../../ui/fields.js'
import { ago } from '../../ui/format.js'
import { button, empty, inline, kv, label, note, outcome, show, st } from '../../ui/parts.js'
import { noMicrophone } from '../../voice/sound.js'
import { armed, wake } from '../../voice/wake.js'
import { beginLive, lively } from './live.js'
import { chosen, desk } from './speak.js'
import { talk } from './talk.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */

/** What starts listening, in words. @type {Record<string, string>} */
const TRIGGERS = { [Trigger.UNSPECIFIED]: 'When you press', [Trigger.PUSH]: 'When you press', [Trigger.OPEN]: 'All the time', [Trigger.WAKE_SERVER]: 'After the wake phrase', [Trigger.WAKE_CLIENT]: 'After the wake phrase' }

/** What a conversation does, in words. @param {string} stage @param {string} [phrase] */
const staged = (stage, phrase) => /** @type {Record<string, string>} */ ({
  [VoiceStage.IDLE]: 'Ready', [VoiceStage.WAITING_WAKE]: phrase ? `Waiting for “${phrase}”` : 'Waiting for the phrase', [VoiceStage.LISTENING]: 'Listening', [VoiceStage.HEARING]: 'Hearing someone', [VoiceStage.TRANSCRIBING]: 'Writing it down',
  [VoiceStage.THINKING]: 'Thinking', [VoiceStage.SPEAKING]: 'Speaking', [VoiceStage.PAUSED]: 'Paused' })[stage] ?? 'Starting'

/** @type {import('../part.js').Panel} */
export const voicePanel = {
  title: 'Voice', about: 'speak talk microphone dictation wake word',
  view: (chat) => {
    const part = signal('talk')
    return tabs({ label: 'Voice', value: part, options: () => [{ value: 'talk', title: 'Talk', view: () => ways(chat) }, { value: 'here', title: 'On the server', view: () => onServer(chat) }, { value: 'open', title: 'Open', view: () => conversations(chat) }] })
  },
}

/** @param {Chat} chat */
function ways(chat) {
  const d = desk(chat)
  const read = load(async (call) => {
    // Starting and ending either changes what the server says about them.
    talk.on.value; armed.value
    const [voice, word, talks] = await Promise.all([call(SpeechService.Voice({ profile: chat.profile })), call(SpeechService.WakeStatus({ profile: chat.profile, clientCapture: true })), call(SpeechService.Talk({ profile: chat.profile }))])
    return { voice, word, talks }
  }, { name: 'How voice stands' })
  const listener = wake()
  const paused = signal(false)
  effect(() => { if (!armed.value) paused.value = false })
  const rest = act('Pause the wake word', () => listener.pause(true), (a) => { if (!a.ok) return failed('The listener is gone. Start it again.'); paused.value = true; return did() })
  const on = act('Listen again', () => listener.pause(false), (a) => { if (!a.ok) return failed('The listener is gone. Start it again.'); paused.value = false; return did() })
  /** @param {string} title @param {string} about @param {string} trigger */
  const way = (title, about, trigger) => h('div.way', () => (talk.on.value && talk.trigger.value === trigger ? button({ title: 'End voice', run: d.stop }) : button({ title, run: () => { d.start(trigger) } }, { disabled: () => !!noMicrophone() || d.starting.value })), h('p.help', about))
  return h('div.pad.stack', () => (noMicrophone() ? note('warn', noMicrophone()) : null),
    show(read, (now) => {
      const voice = () => now().voice, word = () => now().word, talks = () => now().talks
      /** @param {import('../../gen/speech.js').Hindrance | null | undefined} h_ @param {string} state @param {boolean} ready */
      const stands = (h_, state, ready) => [' ', st(ready ? 'ok' : h_?.lack ? 'warn' : 'fail', state || (ready ? 'Ready' : 'Not ready')), h_ ? h('p.help', inline([h_.cause, h_.install].filter(Boolean).join(' '))) : null]
      /** @param {string} name @param {'speak' | 'scope' | 'again' | 'fresh'} key @param {boolean | string | undefined} set @param {{ value: string, title: string }[]} options */
      const pick = (name, key, set, options) => {
        const value = { get value() { return chosen.value[key] }, set value(/** @type {string} */ v) { chosen.update((c) => ({ ...c, [key]: v })) } }
        const now_ = options.find((o) => o.value === (typeof set === 'string' ? set : set ? 'yes' : 'no'))?.title.toLowerCase() ?? ''
        return h('div.pickline', h('span', name), h('div', choices({ value, label: name, options: () => [{ value: '', title: `Profile default (${now_})` }, ...options] })))
      }
      const either = [{ value: 'yes', title: 'Yes' }, { value: 'no', title: 'No' }]
      return [
        h('div.ways', () => (talks().mode === 'live' ? h('div.way', () => (lively.on.value ? button({ title: 'End voice', run: d.stop }) : button({ title: 'Live voice', run: () => { beginLive(chat) } }, { kind: 'go', disabled: () => !talks().available || !!noMicrophone() })),
          h('p.help', () => (talks().available ? `${talks().title} hears and speaks at once, and hands work to the agent. The sound goes from this browser straight to the service.` : talks().reason))) : null),
        way('Hands-free', 'It listens all the time, and again after each reply.', Trigger.OPEN), way('Push to talk', 'It listens after you press, until you press again.', Trigger.PUSH), way('Wake word', `It waits for “${voice().wake?.phrase ?? ''}” before each exchange.`, Trigger.WAKE_SERVER)),
        outcome(d.ask),
        label('What it runs on'),
        kv(() => [
          ['Hears you', [h('b', voice().recognition?.title || voice().recognition?.provider || 'None'), stands(voice().recognition?.hindrance, voice().recognition?.state ?? '', !!voice().recognition?.enabled && !voice().recognition?.hindrance)]],
          ['Reads aloud', [h('b', voice().speaking?.title || voice().speaking?.voice || 'None'), stands(voice().speaking?.hindrance, voice().speaking?.state ?? '', !!voice().speaking?.ready)]],
          ['Wake word', [h('b', `“${voice().wake?.phrase ?? ''}”`), stands(null, word().available ? (word().enabled ? 'Ready' : 'Off in this profile') : 'It cannot listen', word().available && word().enabled), word().available ? null : h('p.help', inline(word().hint))]],
          ['Ends when you say', (voice().mode?.stopPhrases ?? []).join(', ')],
        ]),
        h('div.row', button({ title: 'Set up voice', run: () => { openPage('voice') } })),
        label('Without a conversation'),
        h('p.help', () => (!armed.value ? 'It listens for the phrase while you do something else, and voice starts when you say it.' : paused.value ? 'It is paused.' : `It listens for “${armed.value.phrase}”.`)),
        h('div.row.acts', () => (armed.value ? [button({ title: 'Stop waiting', run: () => { listener.end() } }), paused.value ? button({ title: 'Resume', run: () => { on.run() } }, { action: on }) : button({ title: 'Pause', run: () => { rest.run() } }, { action: rest })]
          : button({ title: 'Wait for the phrase', run: () => { listener.listen.run(!voice().wake?.enabled) } }, { action: listener.listen, disabled: () => !!noMicrophone() || talk.on.value }))),
        outcome(listener.listen), outcome(rest), outcome(on),
        label('The next conversation'),
        pick('Reads replies aloud', 'speak', voice().mode?.speak, either), pick('Which replies', 'scope', voice().mode?.speakScope, [{ value: 'all', title: 'Every reply' }, { value: 'voice_only', title: 'Replies to what I said' }]),
        pick('Listens again after a reply', 'again', voice().mode?.handsFree, either), pick('A new conversation for each wake phrase', 'fresh', voice().wake?.newSession, either),
      ]
    }, { what: 'How voice stands' }))
}

/** Voice on the microphone and the speaker of the server's own computer. @param {Chat} chat */
function onServer(chat) {
  const read = load(() => VoiceService.HereStatus({ profile: chat.profile }), { every: 3000, name: 'Voice on the server' })
  const trigger = signal('')
  const start = act('Start voice on the server', (/** @type {boolean} */ persist) => VoiceService.StartHere({ profile: chat.profile, persist, ...(trigger.peek() ? { trigger: /** @type {any} */ (trigger.peek()) } : {}) }), (a) => { read.reload(); return a.running ? did() : failed(a.hint) }, {
    confirm: (persist) => ({ title: 'Listen on the server\'s computer?', text: `The microphone of the server's computer opens and listens to the room until you stop it.${persist ? ' It also starts with the server from now on.' : ''}`, yes: 'Start', danger: true }) })
  const stop = act('Stop voice on the server', (/** @type {boolean} */ persist) => VoiceService.StopHere({ persist }), () => { read.reload(); return did() })
  /** @param {{ name: string, host: string, error: string } | null} one */
  const device = (one) => (one?.error ? [one.name || 'None', h('p.help', one.error)] : [one?.name || 'None', one?.host ? h('span.muted', ` (${one.host})`) : null])
  return h('div.pad.stack', h('p.help', 'The computer that runs icebath listens and answers by itself, with its own microphone and speaker.'), show(read, (now) => [
    () => (now().running ? null : h('div.pickline', h('span', 'How it listens'), h('div', choices({ value: trigger, label: 'How it listens', options: () => [{ value: '', title: `Profile default (${TRIGGERS[now().trigger].toLowerCase()})` }, ...[Trigger.WAKE_SERVER, Trigger.OPEN, Trigger.PUSH].map((t) => ({ value: t, title: TRIGGERS[t] }))] })))),
    h('div.row.acts', () => (now().running ? button({ title: 'Stop', run: () => { stop.run(false) } }, { action: stop }) : button({ title: 'Start', run: () => { start.run(false) } }, { action: start })),
      () => (now().enabled ? button({ title: 'Stop, and keep it off', run: () => { stop.run(true) } }, { action: stop }) : button({ title: 'Start, and keep it on', run: () => { start.run(true) } }, { action: start }))),
    outcome(start), outcome(stop),
    kv(() => [
      ['Now', now().running ? st(now().silent ? 'warn' : 'run', staged(now().stage, now().phrase)) : now().available ? st('off', 'Off') : [st('fail', 'It cannot run'), h('p.help', inline(now().hint))]],
      ['With the server', now().enabled ? 'It starts by itself' : 'It starts only when you say so'], ['Microphone', device(now().input)], ['Speaker', device(now().output)],
      ...now().problems.map((p) => /** @type {[string, Child]} */ (['Problem', [p.cause, h('p.help', inline([p.fix, p.detail].filter(Boolean).join(' ')))]])), ...now().notices.map((n) => /** @type {[string, Child]} */ (['Worth knowing', n])),
    ]),
    choose(() => now().conversation, (id) => (id ? watched({ id, here: true, trigger: now().trigger, moved: () => read.reload() }) : null)),
  ], { what: 'Voice on the server' }))
}

/** Every open voice conversation of the profile. @param {Chat} chat */
function conversations(chat) {
  const read = load(() => VoiceService.Conversations({ profile: chat.profile }), { every: 3000, name: 'The open voice conversations' })
  const shown = signal('')
  return h('div.pad.stack', show(read, (now) => each(() => now().conversations, (c) => c.id, (c) => h('section.talk-line',
    h('div.row.apart', h('b', () => (c.value.id === talk.ready.value?.conversation ? 'This window' : c.value.here ? 'The server\'s computer' : c.value.surface || 'Another window')), st(() => (c.value.parked ? 'warn' : 'run'), () => (c.value.parked ? 'Waits for its window' : staged(c.value.stage)))),
    h('p.help', () => `${TRIGGERS[c.value.trigger] ?? ''}. It began ${ago(new Date(c.value.startedMs))}.`),
    h('div.row.acts', button({ title: 'Follow it', run: () => { shown.value = shown.peek() === c.peek().id ? '' : c.peek().id } }, { small: true }), () => (c.value.sessionId && c.value.sessionId !== chat.id ? button({ title: 'Open the conversation', run: () => { chat.open({ id: c.peek().sessionId, profile: c.peek().profile }) } }, { small: true, kind: 'ghost' }) : null)),
    choose(() => shown.value === c.value.id, (on) => (on ? watched({ id: c.peek().id, here: c.peek().here, trigger: c.peek().trigger, moved: () => read.reload() }) : null))),
  () => empty('Nobody talks with the agent now', 'A conversation that is spoken in any window shows here.')), { what: 'The open voice conversations' }))
}

/** One conversation as it goes, with its controls. @param {{ id: string, here: boolean, trigger: string, moved: () => void }} o */
function watched({ id, here: local, trigger, moved }) {
  /** @typedef {{ stage: string, partial: string, heard: string, sentence: string, notice: string, ended: string }} Seen */
  const seen = live(() => VoiceService.Watch({ conversation: id }), {
    start: () => /** @type {Seen} */ ({ stage: '', partial: '', heard: '', sentence: '', notice: '', ended: '' }),
    take(was, e) {
      if (e.state) return { ...was, stage: e.state.stage }
      if (e.partial !== null) return { ...was, partial: e.partial }
      if (e.transcribed) return { ...was, partial: '', heard: e.transcribed.text || was.heard }
      if (e.sentence) return { ...was, sentence: e.sentence.text }
      if (e.notice !== null) return { ...was, notice: e.notice }
      if (e.ended) { queueMicrotask(moved); return { ...was, ended: 'It ended.' } }
      return was
    },
    complete: (was) => !!was.ended, name: 'The voice conversation',
  })
  const push = act('Tell the conversation', (/** @type {string} */ kind) => VoiceService.Push({ conversation: id, request: { control: { kind: /** @type {any} */ (kind) } } }), (a) => { moved(); return a.ok ? did() : failed('It ended before that arrived.') })
  /** @param {string} title @param {string} kind */
  const control = (title, kind) => button({ title, run: () => { push.run(kind) } }, { small: true, action: push })
  const paused = computed(() => seen.value?.stage === VoiceStage.PAUSED), hears = computed(() => seen.value?.stage === VoiceStage.LISTENING || seen.value?.stage === VoiceStage.HEARING)
  return h('div.watched', show(seen, (now) => kv(() => [['Now', now().ended || staged(now().stage)], ['Heard', now().partial || now().heard], ['Says', now().sentence], ['Note', now().notice]]), { what: 'The voice conversation' }),
    h('div.row.acts', () => (local && trigger === Trigger.PUSH ? (hears.value ? control('Send', ControlKind.END) : control('Talk', ControlKind.BEGIN)) : null), () => (paused.value ? control('Resume', ControlKind.RESUME) : control('Pause', ControlKind.PAUSE)), control('End it', ControlKind.STOP)), outcome(push))
}
