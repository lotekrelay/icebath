// Setting up a chat app, step by step, from what the server says the app needs: making its bot at the vendor (ChatAppsService.Material), the
// values it takes from there (the app's own settings), and turning it on. Nothing here knows an app by its name.

import { choose, each, h, when } from '../core/dom.js'
import { computed, signal, untrack } from '../core/signal.js'
import { ConfigService, Kind } from '../gen/config.js'
import { ChatAppsService } from '../gen/setup.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { settingLink } from '../shell/nav.js'
import { schema, typedValue } from '../settingsform/schema.js'
import { shownValue, valueOf } from '../settingsform/editors.js'
import { writeValue } from '../settingsform/yaml.js'
import { saveFile } from '../ui/download.js'
import { area, form, input, select } from '../ui/fields.js'
import { button, code, inline, note, outcome, show, st } from '../ui/parts.js'
import { AppAction, State, can, gateway, lacking, ownSettings } from './chatapps.js'
import { brief, checking, switchLine, toRefused } from './forms.js'
import { linked } from './prose.js'

/** @typedef {import('./chatapps.js').App} App */
/** @typedef {import('./chatapps.js').ChatApp} ChatApp */
/** @typedef {import('./chatapps.js').Setting} Setting */

/** @param {() => App} a @param {() => ChatApp | undefined} made @param {() => void} turnOn */
export function setup(a, made, turnOn) {
  const material = computed(() => !!made()?.material)
  const off = () => can(a(), AppAction.TURN_ON)
  const title = untrack(a).title
  let n = 0
  const step = (/** @type {any} */ name, /** @type {any} */ mark, /** @type {any} */ word, /** @type {any} */ ...body) => h('section.stepped', h('header', h('b.no', String(++n)), h('h3', name), st(mark, word)), h('div.stepped-in', body))
  return h('div.pad.steps-list', choose(() => material.value, (has) => {
    n = 0
    return [
      has ? step(`Make the bot in ${title}`, 'on', 'at the vendor', vendor(untrack(a).name)) : null,
      step(has ? 'Fill in what it gave you' : `What ${title} needs`, () => (made()?.ready ? 'done' : 'need'), () => (made()?.ready ? 'complete' : 'incomplete'), values(a, made)),
      step('Connect', () => (a().state === State.CONNECTED ? 'done' : a().state === State.FAILED ? 'fail' : off() ? 'off' : 'run'), () => a().standing,
        () => (a().state === State.CONNECTED ? h('p.help', `${title} is connected${a().account ? ` as ${a().account}` : ''}. Send a test message under Send, or write to the agent from the app.`)
          : off() ? [h('p.help', made()?.links ? made()?.missing : `${title} is off. Its settings are kept.`), button({ title: `Turn on ${title}`, run: turnOn }, { kind: made()?.ready || made()?.links ? 'go' : '', disabled: () => !made()?.ready && !made()?.links })]
            : h('p.help', a().state === State.INCOMPLETE ? 'It connects by itself once everything it needs is filled in.' : a().state === State.FAILED ? 'The reason stands above. Correct the values, or reconnect.' : 'It connects by itself.'))),
    ]
  }))
}

/** What the vendor's console takes and the steps there. @param {string} app */
function vendor(app) {
  /** What the person set, by the option's key. */
  const chosen = signal(/** @type {Record<string, string>} */ ({}))
  const typed = signal(/** @type {Record<string, string>} */ ({}))
  // It can depend on settings the next step fills in, so it is read again when one of the app's settings changed.
  const { all } = schema()
  const section = () => gateway().value?.apps.find((x) => x.name === app)?.section
  const told = computed(() => { const s = section(); return all.value.filter((x) => x.section === s).map((x) => x.value).join('\n') })
  const source = load(() => { told.value; return ChatAppsService.Material({ app, options: chosen.value }) }, { name: 'What the vendor needs' })
  const use = act('Use the values', () => ChatAppsService.Material({ app, options: typed.peek() }), () => { chosen.value = { ...typed.peek() }; return did() })
  const save = act('Save the files', () => ChatAppsService.Material({ app, options: chosen.peek(), save: true }), (m) => did('The files are in the folder of this profile on the server\'s computer.', { detail: m.files.map((f) => f.path) }))
  return show(source, (now) => [
    h('ol.do', () => now().steps.map((s) => h('li', linkedInline(s)))),
    when(() => now().options.length > 0, () => h('details', h('summary', 'Change what goes into it'), form({ action: use, submit: 'Use these', run: () => use.run() },
      each(() => now().options, (o) => o.key, (o) => {
        const { key, title, about, choices, value, defaultValue } = o.peek()
        const at = { get value() { return typed.value[key] ?? value }, set value(v) { typed.update((t) => ({ ...t, [key]: v })) } }
        return choices.length ? select({ label: title, value: at, options: () => o.value.choices.map((c) => ({ value: c.value, title: c.title || c.value, about: c.about })), help: about })
          : input({ label: title, value: at, placeholder: defaultValue, help: [about, o.peek().most ? ` At most ${o.peek().most} characters.` : ''] })
      })))),
    each(() => now().files, (f) => f.name, (f) => h('div.filed', h('div.row.apart', h('div', h('b', () => f.value.name), h('div.help', () => f.value.about)), button({ title: `Save ${f.peek().name} here`, run: () => saveFile(f.peek().name, [f.peek().text ? f.peek().text : /** @type {any} */ (f.peek().data)], f.peek().contentType) }, { small: true, label: brief('Download', f.peek().name) })),
      choose(() => f.value.text, (text) => (text ? code(text, { label: f.peek().name }) : null)))),
    when(() => now().files.length > 0, () => [h('div.row', button({ title: 'Save them on the server', run: () => { save.run() } }, { small: true, kind: 'ghost', action: save })), outcome(save)]),
    when(() => now().commands.length > 0, () => h('details', h('summary', () => `Its ${now().commands.length} commands`), h('dl.kv', () => now().commands.flatMap((c) => [h('dt', `/${c.name}${c.usage ? ` ${c.usage}` : ''}`), h('dd.help', c.description)])))),
    when(() => now().leftOut.length > 0, () => h('details', h('summary', () => `${now().leftOut.length} commands it does not have`), h('dl.kv', () => now().leftOut.flatMap((c) => [h('dt', `/${c.name}`), h('dd.help', c.reason)])))),
  ], { what: 'What the vendor needs' })
}

/** @param {string} text */
const linkedInline = (text) => inline(text).map((part) => (typeof part === 'string' ? linked(part) : part))

/** The values of the app, in one form. @param {() => App} a @param {() => ChatApp | undefined} made */
function values(a, made) {
  const { source, all } = schema()
  return show(source, () => {
    const mine = computed(() => ownSettings(all.value, a().section, (gateway().value?.apps ?? []).map((x) => x.section)).filter((s) => s.kind !== Kind.TABLE && !(s.kind === Kind.LIST && (s.options.length || s.entry?.fields.length)) && !s.picker))
    /** What the person typed, by key. A field nobody touched is not sent. */
    const typed = signal(/** @type {Record<string, string>} */ ({}))
    const check = checking()
    const changed = () => mine.value.filter((s) => typed.value[s.key] !== undefined && typed.value[s.key] !== shownIn(s))
    const save = act('Save the values', (/** @type {{ key: string, value: string, tag: string }[]} */ all_) => ConfigService.SetAll({ values: all_ }), (r) => { if (stayed()) { schema().merge(r.settings); schema().check.reload(); typed.value = {} } return did(r.note || 'Saved.') }, { worded: () => ({ title: 'Save these values?', yes: 'Save' }) })
    /** @type {HTMLElement} */
    let el
    const send = async () => {
      const all_ = untrack(changed).map((s) => ({ key: s.key, tag: '', ...change(s, typed.peek()[s.key]) }))
      if (!(await check.run(all_.map((c) => ({ field: c.key, call: c }))))) return toRefused(() => el)
      await save.run(all_)
    }
    return h('div', { ref: (/** @type {any} */ x) => { el = x } },
      () => (made()?.missing ? note(made()?.links ? '' : 'need', linked(made()?.missing ?? '')) : null),
      when(() => mine.value.length > 0, () => form({ action: save, submit: 'Save', ready: () => changed().length > 0 && !check.pending.value, run: send },
        each(() => mine.value, (s) => s.key, (s) => one(() => s.value, typed, check, () => lacking(made()).includes(s.value.key))))),
      h('p.help.after-form', 'Who may write, how replies look and everything else is under Settings. ', settingLink(a().section) ? h('a', { href: settingLink(a().section) }, 'All settings of the app') : null))
  }, { what: 'The settings of the app' })
}

/** What stands in a field before the person types. A secret never does. @param {Setting} s */
const shownIn = (s) => {
  if (s.secret) return ''
  if (s.kind === Kind.NUMBER || s.kind === Kind.DURATION) return s.input || String(valueOf(s) ?? '')
  const v = valueOf(s)
  return Array.isArray(v) ? v.join('\n') : v === null ? '' : String(v)
}

/** @param {Setting} s @param {string} text @returns {{ value: string, tag?: string }} */
function change(s, text) {
  if (s.kind === Kind.LIST) return { value: writeValue(text.split('\n').map((x) => x.trim()).filter(Boolean)) }
  if (s.kind === Kind.TOGGLE) return { value: String(text === 'true') }
  return typedValue(s, s.kind === Kind.TEXT ? text.trim() : text)
}

/** @param {() => Setting} s @param {import('../core/signal.js').Signal<Record<string, string>>} typed @param {ReturnType<typeof checking>} check @param {() => boolean} need */
function one(s, typed, check, need) {
  const { key, title, kind, secret, starts, locked, zero } = untrack(s)
  const at = { get value() { return typed.value[key] ?? shownIn(s()) }, set value(v) { typed.update((t) => ({ ...t, [key]: v })); check.edited(key) } }
  const help = () => [s().description, s().help].filter(Boolean).join(' ')
  const name = () => title
  if (locked) return h('div.f', h('div.flabel', title), h('div.row', st('off', 'Locked'), h('span.help', locked)))
  if (kind === Kind.TOGGLE) return switchLine(title, help, () => at.value === 'true', (on) => { at.value = String(on) }, undefined, check.said(key))
  if (kind === Kind.CHOICE) return select({ label: name(), value: at, options: () => s().options.map((o) => ({ value: o.value, title: o.title || o.value, off: o.unavailable })), help, error: check.said(key) })
  if (kind === Kind.LIST) return area({ label: name(), value: at, rows: 2, help: () => `${help()} One on each line.`, error: check.said(key) })
  const set = () => secret && s().changed
  return input({ label: name(), value: at, required: untrack(need), error: check.said(key), type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off', inputmode: kind === Kind.NUMBER ? 'numeric' : undefined,
    placeholder: secret ? /** @type {any} */ (() => (set() ? 'Set. Type to replace it' : '')) : starts[0] || zero, help: () => [help(), set() ? ` ${shownValue(s())}.` : ''] })
}

