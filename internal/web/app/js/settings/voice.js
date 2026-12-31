// Speaking and listening: the services that read aloud, understand speech and hold a live conversation, the wake word, and the sound of the
// server's computer.

import { choose, each, h, when } from '../core/dom.js'
import { computed, onCleanup, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { Kind, Lack, SpeechService } from '../gen/speech.js'
import { act, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { SURFACE } from '../link/host.js'
import { layout, pageHead } from '../shell/layout.js'
import { openTarget } from '../shell/nav.js'
import { settingList, settingsForm } from '../settingsform/form.js'
import { settingsOf } from '../settingsform/home.js'
import { managedTable, managedValue } from '../settingsform/managed.js'
import { settingRow } from '../settingsform/row.js'
import { saving, schema } from '../settingsform/schema.js'
import { parseValue, writeValue } from '../settingsform/yaml.js'
import { choices, form, input, segments, toggle } from '../ui/fields.js'
import { ago } from '../ui/format.js'
import { browse } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, facts, inline, kv, label, note, outcome, show, st } from '../ui/parts.js'
import { joined, microphone, noMicrophone, play, RATE, wav } from '../voice/sound.js'
import { armed, heard, trouble, wake } from '../voice/wake.js'
import { lineButton } from './line.js'
import { side } from './side.js'

/** @typedef {import('../gen/speech.js').Service} Service */
/** @typedef {import('../gen/speech.js').ServicesReply} ServicesReply */
/** @typedef {import('../link/load.js').Source<ServicesReply>} Services */

/** The sections of the server's settings this page shows. */
export const SECTIONS = ['voice', 'stt', 'tts', 'wake_word']
/** The settings the client contract names for the server's own microphone and speaker. */
const MICROPHONES = ['wake_word.input_device', 'voice.here.input_device'], SPEAKER = 'voice.here.output_device', WAKE_ON = 'wake_word.enabled'

/** The saved fields of a program as the settings have them. @param {Service} s */
const programFields = (s) => Object.fromEntries(s.fields.filter((f) => f.changed).map((f) => [fieldName(f.key, s.name), parseValue(f.value)]))
/** The name of a program's field, without the program it is of. @param {string} key @param {string} program */
const fieldName = (key, program) => { const at = key.lastIndexOf(`${program}.`); return at < 0 ? key.slice(key.lastIndexOf('.') + 1) : key.slice(at + program.length + 1) }

/** @param {string} kind @param {(all: ServicesReply) => Service[]} of */
const programs = (kind, of) => managedTable({
  list: () => SpeechService.Services({}), entries: (a) => of(a).filter((s) => s.program), fields: programFields, named: (a) => a.name,
  save: (name, entry, before) => {
    const now = entry ?? {}, was = before ?? {}
    const fields = [...new Set([...Object.keys(now), ...Object.keys(was)])].filter((k) => JSON.stringify(now[k]) !== JSON.stringify(was[k]) && (before || k !== 'command'))
    return [...(before ? [] : [SpeechService.AddProgram({ kind: /** @type {any} */ (kind), name, command: String(now.command ?? '') })]), ...fields.map((field) => SpeechService.ChangeProgram({ kind: /** @type {any} */ (kind), name, field, value: writeValue(now[field] ?? null) }))]
  },
  remove: (name) => SpeechService.RemoveProgram({ kind: /** @type {any} */ (kind), name }),
  rename: (name, rename) => SpeechService.ChangeProgram({ kind: /** @type {any} */ (kind), name, rename }),
})

/** @param {string} kind */
const chosen = (kind) => managedValue((value) => SpeechService.Choose({ kind: /** @type {any} */ (kind), service: value === null || value === 'auto' ? '' : String(value) }))

/** The settings SpeechService keeps, for every form they show in: a domain has its choice of a service and its programs, or the wake word's phrase and listener. */
export const speechEditors = {
  'speech.tts': byKind(chosen(Kind.VOICE), programs(Kind.VOICE, (a) => a.voices)),
  'speech.stt': byKind(chosen(Kind.RECOGNIZER), programs(Kind.RECOGNIZER, (a) => a.recognizers)),
  'speech.live': chosen(Kind.TALKER),
  'speech.wake': (/** @type {import('../settingsform/editors.js').Use} */ u) => (untrack(u.setting).key.endsWith('.phrase')
    ? managedValue((phrase) => SpeechService.SetWake({ phrase: phrase ?? '' }))(u) : managedValue((provider) => SpeechService.SetWake({ provider: provider ?? 'auto' }))(u)),
}

/** @param {(u: any) => any} one @param {(u: any) => any} table @returns {(u: import('../settingsform/editors.js').Use) => any} */
function byKind(one, table) { return (u) => (untrack(u.setting).entry ? table(u) : one(u)) }

const PARTS = [
  { value: 'speech', title: 'Reading aloud', kind: Kind.VOICE, about: 'Services that turn a reply into speech.', of: (/** @type {ServicesReply} */ a) => a.voices, pick: (/** @type {ServicesReply} */ a) => a.voice, auto: (/** @type {ServicesReply} */ a) => a.speaking },
  { value: 'recognition', title: 'Understanding speech', kind: Kind.RECOGNIZER, about: 'Services that turn what you say into text.', of: (/** @type {ServicesReply} */ a) => a.recognizers, pick: (/** @type {ServicesReply} */ a) => a.recognizer, auto: (/** @type {ServicesReply} */ a) => a.automatic },
  { value: 'live', title: 'Live voice', kind: Kind.TALKER, about: 'Services that hold a whole spoken conversation in one model.', of: (/** @type {ServicesReply} */ a) => a.talkers, pick: (/** @type {ServicesReply} */ a) => a.talker, auto: (/** @type {ServicesReply} */ a) => a.talking },
]

/** @param {import('../shell/registry.js').Visit} visit */
export function voicePage(visit) {
  // What a service is and needs follows its settings, which change here, in the settings form and in another window.
  const told = computed(() => settingsOf(visit.page).map((s) => s.value).join('\n'))
  const services = load(() => { told.value; return SpeechService.Services({}) }, { name: 'The speech services' })
  const all = [...PARTS, { value: 'wake', title: 'Wake word', about: 'A phrase that starts a conversation without a key.' }, { value: 'sound', title: 'Sound', about: 'The microphones and speakers of the server\'s computer.' }, { value: 'settings', title: 'Settings', about: 'Every setting of voice.' }]
  const at = { get value() { return all.some((p) => p.value === visit.item.value) ? visit.item.value : 'speech' }, set value(v) { visit.item.value = v } }
  return layout({
    sideLabel: 'Settings', side: side(() => '', visit.page.id), head: pageHead({ title: 'Voice', about: () => all.find((p) => p.value === at.value)?.about }),
    main: [h('div.set-h', segments({ label: 'Parts of voice', value: at, options: all.map(({ value, title }) => ({ value, title })) })),
      choose(() => at.value, (now) => {
        const part = PARTS.find((p) => p.value === now)
        if (part) return serviceList(part, services, visit)
        if (now === 'wake') return h('div.scroll', wakeWord(services, () => told.value))
        return now === 'sound' ? h('div.scroll', sound()) : settingsForm({ visit })
      })],
  })
}

/** @param {typeof PARTS[number]} part @param {Services} services @param {import('../shell/registry.js').Visit} visit */
function serviceList(part, services, visit) {
  const auto = /** @type {any} */ ({ name: '', title: 'Automatic', about: '', ready: true, state: '', choices: [], settings: [], fields: [] })
  const pick = act(`Choose for ${part.title.toLowerCase()}`, (/** @type {string} */ service) => SpeechService.Choose({ kind: /** @type {any} */ (part.kind), service }), (a) => { services.reload(); return did(a.service ? '' : 'The first service that is ready is used.') })
  const at = visit.param('service')
  /** @param {ServicesReply} now @returns {Service[]} */
  const items = (now) => [auto, ...part.of(now)]
  return show(services, (now) => browse({
    label: part.title, items: () => items(now()), key: (s) => s.name || 'automatic', focus: true,
    chosen: { get value() { return at.value || part.pick(now()) || 'automatic' }, set value(v) { at.value = v } },
    row: (s) => {
      const used = () => (s().name ? s().inUse : part.pick(now()) === '')
      return [h('b', () => s().title || s().name), st(() => (used() ? 'on' : s().ready ? 'ok' : 'off'), () => (s().name ? s().state : used() ? 'chosen' : 'the first that is ready')), h('span.muted.clip', () => (s().local ? 'on the server' : s().setup?.badge ?? ''))]
    },
    detail: (s) => h('div.scroll', detail(part, s, now, services, pick, visit)),
  }), { what: 'The speech services' })
}

/** @param {typeof PARTS[number]} part @param {() => Service} s @param {() => ServicesReply} now @param {Services} services @param {import('../link/act.js').Action<[string], undefined>} pick @param {import('../shell/registry.js').Visit} visit */
function detail(part, s, now, services, pick, visit) {
  const { name } = untrack(s)
  const picked = () => part.pick(now()) === name
  const again = () => services.reload()
  const title = (/** @type {string} */ id) => part.of(now()).find((x) => x.name === id)?.title || id
  const head = h('div.dh', h('div.row.apart', h('h2', () => s().title || s().name), h('div.row',
    when(() => !picked(), () => button({ title: 'Use it', key: 'u', run: () => { pick.run(name) } }, { action: pick, kind: 'go' })),
    when(() => !name && part.kind !== Kind.TALKER, () => button({ title: 'Add a program', run: () => adding(part, services) })))),
  h('p.help', () => (name ? inline(s().about) : part.auto(now()) ? `Now it is ${title(part.auto(now()))}.` : 'No service is ready yet. Set one of them up.')))
  if (!name) return [head, outcome(pick), part.kind === Kind.TALKER ? null : h('div.pad', trial(part, () => part.auto(now()) !== ''))]
  return [head, outcome(pick),
    () => (picked() && !s().ready ? note('warn', 'This service is chosen, and it cannot run yet.') : null),
    h('div.pad.stack', () => lacking(s(), again),
      facts([['State', () => s().state], ['Runs', () => (s().local ? 'On the server\'s computer' : 'At the service')]]),
      when(() => s().choices.length > 0, () => h('div.stack', each(() => s().choices, (c) => c.setting, (c) => choiceField(part, name, () => c.value, again)))),
      when(() => s().inUse, () => trial(part, () => true)),
      s().program ? h('div', label('The program'), programRows(part, s, services)) : ownSettings(untrack(s), visit))]
}

/** What a service still needs, with what gives it. @param {Service} s @param {() => void} again */
function lacking(s, again) {
  const { hindrance: h_, setup } = s
  const keys = (setup?.keys ?? []).map((name) => keyField(name, !!setup?.set.includes(name), again))
  const needs = !s.ready && (h_?.cause || s.missing)
  return h('div.stack', needs ? note('warn', h('strong', cap(h_?.cause || s.missing)),
    h_?.lack === Lack.INSTALL && h_.install ? lineButton('Install it', h_.install) : null,
    h_?.lack === Lack.PROGRAM && h_.install ? h('p', 'Run this on the server\'s computer: ', h('code', h_.install)) : null,
    h_?.lack === Lack.BUILD ? h('p', setup?.unsupported || 'There is no build for the server\'s computer. Choose another service.') : null,
    h_?.lack === Lack.SIGN_IN || (!h_ && setup?.signIn) ? h('div.row', button({ title: 'Sign in', run: () => { openTarget('providers', setup?.signInProvider || setup?.signIn) } })) : null) : null,
  keys.length ? h('div.stack', keys, setup?.link ? h('p', h('a', { href: setup.link, target: '_blank', rel: 'noreferrer' }, 'Get a key')) : null) : null)
}

/** A key in the profile's keys file. It is never shown. @param {string} name @param {boolean} set @param {() => void} done */
function keyField(name, set, done) {
  const value = signal('')
  const save = act(`Save ${name}`, (/** @type {string} */ text) => ConfigService.Set({ key: name, value: writeValue(text) }), (a) => { value.value = ''; done(); return did(a.note || `${name} is saved.`) })
  return h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (value.peek()) save.run(value.peek()) } },
    input({ label: name, value, type: 'password', complete: 'new-password', placeholder: set ? 'Set. Type to replace it' : 'Not set' }), button({ title: set ? 'Replace' : 'Save', run: () => {} }, { type: 'submit', action: save, disabled: () => !value.value }), outcome(save))
}

/** A setting of the service whose values the service lists, such as its voices. They are read when the person opens it. @param {typeof PARTS[number]} part @param {string} service @param {() => import('../gen/speech.js').Choice} c @param {() => void} again */
function choiceField(part, service, c, again) {
  const { setting } = untrack(c)
  const values = load(() => SpeechService.Values({ kind: /** @type {any} */ (part.kind), service, setting }), { name: untrack(c).title })
  const save = saving()
  const set = (/** @type {string} */ v) => { save.run([{ key: setting, value: v ? writeValue(v) : 'null' }], { title: untrack(c).title }).then(again) }
  return h('div.f.narrow', h('div.flabel', () => c().title), show(values, (now) => [() => (now().error ? h('p.e', now().error) : null),
    choices({ label: untrack(c).title, value: { get value() { return c().value }, set value(v) { set(v) } }, options: () => {
      const all = now().values.map((v) => ({ value: v.value, title: v.title || v.value }))
      return [{ value: '', title: 'The service\'s own' }, ...all.filter((v) => v.value), ...(c().value && !all.some((v) => v.value === c().value) ? [{ value: c().value, title: c().value }] : [])]
    } })], { loading: () => st('run', 'Asking the service'), what: untrack(c).title }), h('p.help', () => c().about), outcome(save))
}

/** The settings of one service alone. @param {Service} s @param {import('../shell/registry.js').Visit} visit */
function ownSettings(s, visit) {
  const { source } = schema()
  if (!s.section && !s.settings.length) return null
  return show(source, () => {
    const mine = () => settingsOf(visit.page, [s.section, ...s.settings].filter(Boolean))
    return when(() => mine().length > 0, () => h('div', label('Its settings'), settingList({ page: visit.page, settings: mine, label: `Settings of ${s.title}` }).view))
  }, { what: 'The settings' })
}

/** @param {typeof PARTS[number]} part @param {() => Service} s @param {Services} services */
function programRows(part, s, services) {
  const { name } = untrack(s)
  const change = act('Change the program', (/** @type {any} */ to) => SpeechService.ChangeProgram({ kind: /** @type {any} */ (part.kind), name, ...to }), () => { services.reload(); return did() })
  const remove = act('Remove the program', () => SpeechService.RemoveProgram({ kind: /** @type {any} */ (part.kind), name }), (a) => { services.reload(); return did(a.chosen ? 'It was in use, so the service is chosen by itself again.' : '') },
    { confirm: () => ({ title: `Remove ${name}?`, text: 'The program itself stays on the server\'s computer. icebath no longer uses it.', yes: 'Remove', danger: true }) })
  const to = signal(name)
  return h('div.stack', h('div.fields', { 'data-rows': '' }, each(() => s().fields, (f) => f.key, (f) => {
    const problem = signal('')
    const save = async (/** @type {string} */ value) => { problem.value = ''; const o = await change.run({ field: fieldName(f.peek().key, name), value }); if (o.tone === 'bad') problem.value = o.said; return o }
    return settingRow(() => ({ ...f.value, custom: false }), { inner: true, use: { setting: () => ({ ...f.value, custom: false }), problem, pending: () => change.pending.value, idle: async () => { while (change.running) await change.running }, save: (changes) => save(changes[0].value), reset: () => save('null') } })
  })),
  h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); change.run({ rename: to.peek().trim() }) } }, input({ label: 'Name', value: to }), button({ title: 'Rename', run: () => {} }, { type: 'submit', action: change, disabled: () => !to.value.trim() || to.value.trim() === name }),
    button({ title: 'Remove it', run: () => { remove.run() } }, { kind: 'no', action: remove })), outcome(change), outcome(remove))
}

/** @param {typeof PARTS[number]} part @param {Services} services */
function adding(part, services) {
  const name = signal(''), command = signal('')
  const add = act('Add the program', () => SpeechService.AddProgram({ kind: /** @type {any} */ (part.kind), name: name.peek().trim(), command: command.peek() }), (a) => { services.reload(); return did(`${a.name} is there. Choose it to use it.`) })
  dialog('Add a program', (close) => h('div.confirm', form({ action: add, submit: 'Add it', cancel: close, ready: () => !!name.value.trim() && !!command.value.trim(), run: async () => { if ((await add.run()).tone !== 'bad') close() } },
    h('p.help', part.kind === Kind.VOICE ? 'A program on the server\'s computer that writes speech to a file.' : 'A program on the server\'s computer that writes the words of a recording.'),
    input({ label: 'Name', value: name, focus: true, help: 'Lowercase letters, digits and "-".' }), input({ label: 'Command', value: command, help: inline(part.kind === Kind.VOICE ? 'It gets the text in `{input_path}` and writes the sound to `{output_path}`.' : 'It gets the recording in `{input_path}` and writes the text to `{output_path}`.') }))))
}

/** Hearing the voice, or being understood, through this browser. @param {typeof PARTS[number]} part @param {() => boolean} ready */
function trial(part, ready) {
  if (part.kind === Kind.TALKER) return null
  return h('div', when(ready, () => (part.kind === Kind.VOICE ? hearing() : speaking())))
}

function hearing() {
  const text = signal('Hello. This is how your replies sound.')
  /** @type {{ format: string, rate: number, data: Uint8Array[] }[]} */
  let clips = []
  /** @type {{ stop: () => void } | null} */
  let playing = null
  const speak = task('Read it aloud', (/** @type {string} */ words) => { clips = []; return SpeechService.Speak({ text: words, surface: SURFACE }) }, {
    outcome: (m) => {
      if (m.install) return failed(`${m.install.program} is not installed. ${m.install.about}`)
      if (m.clip) clips.push({ format: m.clip.format, rate: m.clip.rate, data: [] })
      if (m.data?.length) clips.at(-1)?.data.push(m.data)
      return clips.some((c) => c.data.length) ? did() : null
    },
  })
  onCleanup(() => playing?.stop())
  const run = async () => {
    playing?.stop()
    if ((await speak.run(text.peek())).tone === 'bad') return
    for (const c of clips) {
      const all = new Uint8Array(c.data.reduce((n, d) => n + d.length, 0))
      c.data.reduce((at, d) => { all.set(d, at); return at + d.length }, 0)
      const now = playing = play(all, c.format, c.rate)
      if (!(await now.ended)) return
    }
  }
  return h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); run() } }, input({ label: 'Hear it in this browser', value: text }), button({ title: 'Play', run: () => {} }, { type: 'submit', action: speak, disabled: () => !text.value.trim() }), outcome(speak))
}

function speaking() {
  /** @type {{ close: () => void } | null} */
  let mic = null
  /** @type {Int16Array[]} */
  let parts = []
  const recording = signal(false), why = signal(noMicrophone())
  const hear = act('Understand the recording', (/** @type {Uint8Array} */ audio) => SpeechService.Transcribe({ audio, format: 'wav', surface: SURFACE }), (a) => (a.install ? failed(`${a.install.program} is not installed. ${a.install.about}`) : !a.success ? failed(a.error) : a.noSpeech || !a.text ? partly('No speech was heard.') : did(`“${a.text}”`)))
  const stop = () => { mic?.close(); mic = null; recording.value = false }
  onCleanup(stop)
  const start = async () => {
    why.value = ''
    parts = []
    try { mic = await microphone((p) => { parts.push(p); if (parts.length > 20 * 30) finish() }); recording.value = true } catch (error) { why.value = error instanceof Error ? error.message : String(error) }
  }
  const finish = () => { stop(); const all = joined(parts); if (all.length > RATE / 4) hear.run(wav(all)); else why.value = 'That was too short to hear anything.' }
  return h('div', h('div.flabel', 'Try it with the microphone of this browser'), h('div.row', button({ title: 'Speak', run: () => { if (recording.peek()) finish(); else start() } }, { label: () => (recording.value ? 'Stop and read it' : 'Speak'), action: hear }), () => (recording.value ? st('run', 'Listening') : null)),
    () => (why.value ? h('p.e', { role: 'alert' }, why.value) : null), outcome(hear))
}

/** @param {Services} services @param {() => string} told Changes with the settings of voice. */
function wakeWord(services, told) {
  const { byKey, source } = schema()
  const status = load(() => { armed.value; told(); return SpeechService.WakeStatus({ surface: SURFACE, holder: untrack(() => armed.value?.holder ?? ''), clientCapture: true }) }, { name: 'The wake word', every: 10_000 })
  const again = () => { services.reload(); status.reload() }
  const engine = act('Choose the listener', (/** @type {string} */ provider) => SpeechService.SetWake({ provider }), () => { again(); return did() })
  const install = task('Install the listener', (/** @type {string} */ name) => SpeechService.InstallEngine({ engine: name, surface: SURFACE }), {
    progress: (/** @type {string[] | undefined} */ was, m) => (m.step ? [...(was ?? []), m.step] : was),
    outcome: (m) => { if (m.error) return failed(m.error); if (!m.done) return null; again(); return did('It is installed.') },
  })
  const { listen, end } = wake()
  const mine = () => armed.value !== null
  const row = (/** @type {string} */ key) => show(source, () => { const s = byKey.value.get(key); return s ? h('div.fields', { 'data-rows': '' }, settingRow(() => byKey.value.get(key) ?? s)) : null }, { what: 'The setting' })
  return h('div.pad.stack',
    show(status, (now) => h('div.stack',
      h('div', () => (now().available ? null : note('warn', h('strong', cap(now().readiness?.cause || 'The wake word cannot run.')), h('br'), inline(now().hint || now().readiness?.fix || '')))),
      h('div.row.apart.switchline', h('div', h('b', 'Listen in this browser'), h('div.help', () => (mine() ? `Say “${armed.value?.phrase}”. ${armed.value?.capture === 'client' ? 'The microphone of this browser is open.' : 'The microphone of the server\'s computer is open.'}` : now().ownerSurface ? `Another window listens now (${now().ownerSurface}).` : `Say “${now().phrase}” while this window is open, and icebath listens.`))),
        toggle({ label: 'Listen in this browser', on: mine, run: (on) => { if (on) listen.run(true); else end() }, disabled: () => listen.pending.value && !mine() })),
      () => (trouble.value ? h('p.e', { role: 'alert' }, trouble.value) : null), () => (heard.value ? h('p.help', st('done', `“${heard.value.woken.phrase}” was heard ${ago(heard.value.at)}`)) : null), outcome(listen),
      facts([['Listener', () => now().provider || 'None yet'], ['Phrase', () => now().phrase], ['Wake word', () => (now().enabled ? 'On' : 'Off')], ['Microphone', () => (now().capture === 'client' ? 'This browser\'s' : now().inputDevice?.name || now().inputDevice?.error || 'The server\'s')], ['Understands speech', () => (now().readiness?.stt ? 'Ready' : 'Not ready')], ['Speaks', () => (now().readiness?.tts ? 'Ready' : 'Not ready')]])), { what: 'The wake word' }),
    row(WAKE_ON), row('wake_word.phrase'),
    label('Listeners'), outcome(engine), outcome(install), () => { const steps = install.progress.value; return steps?.length && install.pending.value ? h('p.help', st('run', steps.at(-1) ?? ''), ' ', button({ title: 'Stop', run: () => install.stop() }, { small: true })) : null },
    show(services, (now) => h('div', () => h('div.line.row.apart', h('div', h('b', 'Automatic'), h('div.help', now().waking ? `Now it is ${now().engines.find((e) => e.name === now().waking)?.title ?? now().waking}.` : 'It takes the best one that is ready.')), now().engine ? button({ title: 'Use it', run: () => { engine.run('auto') } }, { small: true, action: engine }) : st('on', 'chosen')),
      each(() => now().engines, (e) => e.name, (e) => h('div.line', h('div.row.apart', h('div.grow', h('div.row', h('b', () => e.value.title), st(() => (e.value.inUse ? 'on' : e.value.ready ? 'ok' : 'off'), () => e.value.state)), h('div.help', () => e.value.about), () => (e.value.ready ? null : h('div.help', inline(e.value.fix)))),
        h('div.row', when(() => e.value.supported && e.value.fetches && !e.value.installed, () => button({ title: 'Install', run: () => { install.run(e.peek().name) } }, { small: true, action: install })),
          when(() => now().engine !== e.value.name && e.value.supported, () => button({ title: 'Use it', run: () => { engine.run(e.peek().name) } }, { small: true, action: engine })), when(() => now().engine === e.value.name, () => st('on', 'chosen')))),
      when(() => !!e.value.keyEnv, () => [keyField(e.peek().keyEnv, untrack(() => e.value.keyed), again), e.peek().keyLink ? h('p', h('a', { href: e.peek().keyLink, target: '_blank', rel: 'noreferrer' }, 'Get a key')) : null]),
      when(() => !!e.value.modelSetting, () => row(e.peek().modelSetting))))), { what: 'The listeners' }))
}

function sound() {
  const state = load(() => SpeechService.Environment({}), { name: 'The sound of the server\'s computer' })
  const which = signal(MICROPHONES[0])
  const microphones = load(() => SpeechService.Microphones({ setting: which.value }), { name: 'The microphones' })
  const speakers = load(() => SpeechService.Speakers({}), { name: 'The speakers' })
  const save = saving()
  const { byKey } = schema()
  const set = (/** @type {string} */ key, /** @type {string} */ value) => { save.run([{ key, value: value ? writeValue(value) : 'null' }], { title: byKey.peek().get(key)?.title }).then(() => { microphones.reload(); speakers.reload() }) }
  /** @param {import('../link/load.js').Source<any>} source @param {(now: any) => any[]} of @param {() => string} key @param {string} what */
  const devices = (source, of, key, what) => show(source, (now) => [() => (now().error ? note('warn', now().error) : null), () => (now().warning ? note('warn', now().warning) : null),
    h('div.opts', { role: 'radiogroup', 'aria-label': what, 'data-rows': '' }, each(() => [{ value: '', name: 'Automatic', host: '', selected: now().selector === '' }, ...of(now())], (d, i) => `${i} ${d.value}`, (d) => h('button', { type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(d.value.selected), onclick: () => set(key(), d.peek().value) },
      h('span', () => d.value.name), h('span.help', () => [d.value.host, d.value.default ? 'what the computer uses' : ''].filter(Boolean).join(', ')))))], { what })
  return h('div.pad.stack', h('p.help', 'This is about the computer icebath runs on, not about this browser. The browser asks for its own microphone when you speak here.'),
    show(state, (now) => h('div.stack', () => (now().available ? note('', st('ok', 'The server\'s computer can record and play.')) : now().problems.map((p) => note('warn', h('strong', cap(p.cause)), p.fix ? [h('br'), inline(p.fix)] : null, p.detail ? h('pre.code', p.detail) : null))), () => now().notices.map((line) => h('p.help', line)),
      kv(() => [['Sound library', now().portaudio ? 'Found' : 'Missing'], ['Microphone', now().input ? 'Yes' : 'No'], ['Speaker', now().output ? 'Yes' : 'No'], ['Players', now().players.join(', ') || 'None'], ['Reached through', [now().ssh ? 'SSH' : '', now().container ? 'a container' : '', now().wsl ? 'WSL' : '', now().termux ? 'Termux' : '', now().forwarded ? 'a sound server' : ''].filter(Boolean).join(', ')]])), { what: 'The sound of the server\'s computer' }),
    outcome(save), label('Microphone'), segments({ label: 'What the microphone is for', value: which, options: () => MICROPHONES.map((key) => ({ value: key, title: byKey.value.get(key)?.place === 'voice' ? 'For the wake word' : 'For voice mode there' })) }), devices(microphones, (n) => n.microphones, () => which.peek(), 'The microphones'),
    label('Speaker'), devices(speakers, (n) => n.speakers, () => SPEAKER, 'The speakers'))
}

/** @param {string} text */
const cap = (text) => text.charAt(0).toUpperCase() + text.slice(1)
