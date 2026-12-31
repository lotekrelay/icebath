// Adding an MCP server. One field takes a name from the catalog, an address, a command, or a configuration copied from elsewhere, and what
// is under it follows what was typed.

import { choose, h, when } from '../../core/dom.js'
import { arrive } from '../../core/focus.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act, task } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { tell } from '../../link/desk.js'
import { did, failed, partly, worked, words } from '../../link/outcome.js'
import { area, input, segments, toggle } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { dialog } from '../../ui/overlay.js'
import { button, code, kv, note, outcome, show, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { following } from '../signin.js'
import { nameFor, pasted, reach, wordsOf } from './servers.js'

/** @typedef {import('../../gen/plugins_mcp.js').Entry} Entry */
/** @typedef {import('../../gen/plugins_mcp.js').AddDone} Done */
/** @typedef {'catalog' | 'address' | 'command' | 'pasted'} Way */

/** The failures of a probe after which a server can be kept, turned off. */
const UNREACHED = ['connect_failed', 'server_start_failed', 'missing_credentials']

/**
 * Opens the dialog.
 * @param {{ list: import('./servers.js').Servers, catalog: import('../../link/load.js').Source<import('../../gen/plugins_mcp.js').CatalogResponse>, start?: string, done: (name: string) => void }} o start is what the field holds, such as the name of an entry.
 */
export function addServer({ list, catalog, start = '', done }) {
  dialog('Add an MCP server', (close) => {
    const text = signal(start), entry = signal(/** @type {Entry | null} */ (null))
    /** @type {HTMLElement} */
    let box
    const entries = () => catalog.value?.entries ?? []
    const taken = () => (list.value?.servers ?? []).map((s) => s.name)
    const hits = computed(() => {
      const words = text.value.trim().toLowerCase()
      const all = entries().filter((e) => !words || `${e.name} ${e.description}`.toLowerCase().includes(words))
      return words ? all.sort((a, b) => Number(b.name.startsWith(words)) - Number(a.name.startsWith(words))) : all
    })
    const way = computed(() => {
      const t = text.value.trim()
      /** @type {Way} */
      const now = /^[{[]/.test(t) ? 'pasted' : /^https?:/i.test(t) ? 'address' : t && !hits.value.length ? 'command' : 'catalog'
      return now
    })
    const pick = (/** @type {Entry | null} */ e) => { entry.value = e; arrive(() => box) }
    // A link that names an entry opens it once the catalog is there.
    let named = start
    effect(() => { const e = named && entries().find((x) => x.name === named); if (e) { named = ''; untrack(() => pick(e)) } })
    const finish = (/** @type {string} */ name, /** @type {string} */ said, /** @type {import('../../link/desk.js').Tone} */ tone = 'good') => { if (said) tell({ tone, said }); close(); done(name) }
    const rows = () => /** @type {HTMLElement[]} */ ([...box.querySelectorAll('.pick')])
    const field = () => [
      h('input.in.w-big', {
        type: 'text', value: text, 'aria-label': 'A name from the catalog, an address, a command or a copied configuration', placeholder: 'A name from the catalog, an https:// address, or a command', spellcheck: false, autocomplete: 'off', 'data-focus': true,
        oninput: (/** @type {any} */ e) => { text.value = e.target.value },
        onkeydown: (/** @type {KeyboardEvent} */ e) => {
          if (way.peek() !== 'catalog') { if (e.key === 'Enter') { e.preventDefault(); box.querySelector('form')?.requestSubmit() } return }
          if (e.key === 'ArrowDown') { e.preventDefault(); rows()[0]?.focus() }
          if (e.key === 'Enter' && text.peek().trim()) { e.preventDefault(); rows()[0]?.click() }
        },
      }),
      h('p.help', () => ({
        catalog: text.value.trim() ? `${number(hits.value.length)} of ${number(entries().length)} servers in the catalog.` : catalog.value ? `${number(entries().length)} servers in the catalog. You can also paste the configuration of a server here.` : '',
        address: 'An address. The server runs there, and icebath connects to it.', command: 'A command. The server runs on the server\'s computer, with its permissions, whenever icebath needs it.',
        pasted: 'A configuration. Each server in it is checked and saved.',
      })[way.value]),
    ]
    return h('div.confirm.w-adding', { ref: (/** @type {any} */ x) => { box = x } }, choose(() => entry.value, (e) => {
      if (e) return install({ e, taken, back: () => pick(null), finish })
      return [h('div', field()), choose(() => way.value, (now) => {
        if (now === 'catalog') return show(catalog, () => choices(hits, pick, (name) => { close(); done(name) }), { what: 'The catalog' })
        if (now === 'pasted') return paste({ text, taken, finish, close })
        return own({ way: now, text, taken, finish, close })
      })]
    }))
  })
}

/** @param {{ readonly value: Entry[] }} hits @param {(e: Entry) => void} pick @param {(name: string) => void} go */
const choices = (hits, pick, go) => h('div.w-picks', { 'data-rows': '', role: 'group', 'aria-label': 'The catalog' }, () => hits.value.map((e) => h('button.pick', { type: 'button', 'data-row': '', tabindex: -1, 'aria-disabled': e.problem ? 'true' : null, onclick: () => { if (e.installed) go(e.name); else if (!e.problem) pick(e) } },
  h('b.clip', e.name), h('span.help.clip', e.problem || e.description), e.problem ? st('fail', e.future ? 'needs a newer icebath' : 'cannot be added') : h('span.t2', e.installed ? 'added' : e.auth === 'oauth' ? 'sign in' : e.requires.some((v) => v.required) ? 'needs a value' : ''))))

/**
 * The call that adds a server, with the sign-in it may begin and what is said when it did not work.
 * @param {{ request: () => Parameters<typeof McpService.Add>[0], title: () => string, finish: (name: string, said: string, tone?: import('../../link/desk.js').Tone) => void, submit: string, close: () => void, back?: () => void, ready?: () => boolean }} o
 * @param {(last: { readonly value: Done | null }) => any} fields
 */
function adding({ request, title, finish, submit, close, back, ready = () => true }, fields) {
  const last = signal(/** @type {Done | null} */ (null)), keep = signal(false)
  const sign = following({ title: `Sign in to ${untrack(title)}` })
  const add = task('Add the server', () => McpService.Add({ ...untrack(request), keepWhenUnreachable: keep.peek() }), {
    progress: (shown, m) => { if (m.signIn) sign.hear(m.signIn); return m },
    outcome: (m) => {
      const d = m.done
      if (!d) return null
      if (stayed()) last.value = d
      if (d.added && !d.enabled) return partly(d.notice || `${d.name} was saved turned off.`)
      if (d.added) return did(d.notice || `${d.name} was added${d.tools ? `, with ${number(d.tools)} ${d.tools === 1 ? 'tool' : 'tools'}` : ''}.`)
      return failed(d.error, { detail: d.issues })
    },
  })
  const run = async (/** @type {boolean} */ off = false) => {
    keep.value = off
    const out = await add.run(), d = last.peek()
    if (d?.added && worked(out)) finish(d.name, words(out), out.tone)
  }
  return h('form.form', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (untrack(ready) && !add.pending.peek()) run() }, oninput: () => { if (add.outcome.peek()?.tone === 'bad') add.clear() } },
    fields(last), sign.view, outcome(add), terminalWay(() => [add.outcome.value?.error]),
    h('div.row.acts', button({ title: submit, run: () => {} }, { kind: 'go', type: 'submit', action: add, disabled: () => !ready() }),
      when(() => !add.pending.value && add.outcome.value?.tone === 'bad' && UNREACHED.includes(last.value?.class ?? ''), () => button({ title: 'Save it turned off', run: () => { run(true) } })),
      when(() => add.pending.value, () => when(() => !sign.active(), () => button({ title: 'Stop', run: () => add.stop() }, { kind: 'no' })), () => (back ? button({ title: 'Back', run: back }, { kind: 'ghost' }) : button({ title: 'Cancel', run: close }, { kind: 'ghost' })))))
}

/** Lines of NAME=value as a map. @param {string} text */
const pairs = (text) => Object.fromEntries(text.split('\n').map((l) => l.trim()).filter(Boolean).map((l) => { const i = l.indexOf('='); return i < 0 ? [l, ''] : [l.slice(0, i).trim(), l.slice(i + 1).trim()] }))
/** @param {string} text */
const names = (text) => text.split(/[\n,\s]+/).filter(Boolean)

/** An address or a command of the person's own. @param {{ way: Way, text: { readonly value: string }, taken: () => string[], finish: (name: string, said: string, tone?: import('../../link/desk.js').Tone) => void, close: () => void }} o */
function own({ way, text, taken, finish, close }) {
  const local = way === 'command'
  const typed = signal(''), token = signal(''), auth = signal(''), env = signal(''), include = signal(''), wait = signal(''), flow = signal(''), replace = signal(false)
  const parts = computed(() => wordsOf(text.value.trim()))
  const name = { get value() { return typed.value || (local ? nameFor({ words: parts.value }, taken()) : nameFor({ url: text.value.trim() }, taken())) }, set value(v) { typed.value = v } }
  const there = () => taken().includes(name.value.trim())
  return adding({
    title: () => name.value, finish, close, submit: local ? 'Start it and add it' : 'Connect and add it', ready: () => !!name.value.trim() && (!there() || replace.value) && (auth.value !== 'header' || !!token.value.trim()),
    request: () => ({ name: name.value.trim(), ...(local ? { command: parts.value[0] ?? '', args: parts.value.slice(1), env: pairs(env.value) } : { url: text.value.trim(), auth: auth.value, token: auth.value === 'header' ? token.value : '', flow: auth.value === 'oauth' ? flow.value : '' }),
      include: names(include.value), connectTimeout: Number(wait.value) || 0, replace: replace.value }),
  }, (last) => {
    // The server says that the address wants to know who asks. The field for the token comes to the page then.
    effect(() => { if (last.value?.class === 'auth_required' && !untrack(() => auth.value)) auth.value = 'header' })
    return [
      input({ label: 'Name', value: name, help: 'Lowercase letters, digits, - and _.' }),
      when(there, () => note('warn', () => `A server named ${name.value} is there. `, h('span.row', toggle({ label: 'Replace it', bare: true, on: () => replace.value, run: (to) => { replace.value = to } }), 'Replace it'))),
      local ? kv(() => [['Program', parts.value[0]], ['Gets', parts.value.length > 1 ? parts.value.slice(1).map((a) => h('div', a)) : '']]) : [
        h('div.f', h('div.flabel', 'How it knows who you are'), segments({ label: 'How it knows who you are', value: auth, options: [{ value: '', title: 'Ask it' }, { value: 'header', title: 'A key or token' }, { value: 'oauth', title: 'A sign-in' }] })),
        when(() => auth.value === 'header', () => input({ label: 'Key or token', value: token, type: 'password', complete: 'new-password', help: 'It is kept in the keys file of this profile and is not shown again.' })),
        when(() => auth.value === 'oauth', () => ways(flow))],
      h('details', h('summary', 'More'), h('div.form', local ? area({ label: 'Variables it gets, one NAME=value per line', value: env, rows: 3, help: ['They stand in the settings as you write them. For a secret write ', h('code', 'NAME=${NAME}'), ', and its value is asked for and kept apart.'] }) : null,
        input({ label: 'Only these tools', value: include, help: 'Their names, with a space between. Every other tool is off. Empty turns every tool on.' }),
        input({ label: 'Seconds it may take to answer', value: wait, inputmode: 'numeric' }))),
    ]
  })
}

/** @param {{ value: string }} flow */
const ways = (flow) => h('div.f', h('div.flabel', 'How you sign in'), segments({ label: 'How you sign in', value: flow, options: [{ value: '', title: 'As the server likes' }, { value: 'browser', title: 'In the browser' }, { value: 'device', title: 'With a code' }] }))

/** An entry of the catalog, with what it asks for. @param {{ e: Entry, taken: () => string[], back: () => void, finish: (name: string, said: string, tone?: import('../../link/desk.js').Tone) => void }} o */
function install({ e, taken, back, finish }) {
  const given = new Map(e.requires.map((v) => [v.name, signal(v.secret ? '' : v.default)]))
  const lacks = new Set(e.missing.map((v) => v.name)), typed = signal(e.name), settings = signal(''), printed = signal('')
  const flow = signal(''), include = signal(''), folder = signal('')
  const filled = (/** @type {boolean} */ secrets) => Object.fromEntries(e.requires.filter((v) => (secrets || !v.secret) && given.get(v.name)?.value).map((v) => [v.name, given.get(v.name)?.value ?? '']))
  const preview = act('Show the settings', () => McpService.InstallConfig({ entry: e.name, installDir: folder.peek(), values: untrack(() => filled(false)) }), (a) => { if (stayed()) settings.value = pretty(a.settings); return did() })
  const clone = act('Download it', () => McpService.GitInstall({ entry: e.name }), (a) => { if (stayed()) printed.value = a.output; if (a.error) return failed(a.error); if (stayed()) folder.value = a.dir; return did(`It is in ${a.dir}.`) })
  return adding({
    title: () => e.name, finish, close: back, back, submit: e.auth === 'oauth' ? 'Sign in and add it' : 'Add it', ready: () => !!typed.value.trim() && !taken().includes(typed.value.trim()) && e.missing.every((v) => !!given.get(v.name)?.value || !!v.default),
    request: () => ({ entry: e.name, name: typed.value.trim(), values: filled(true), include: names(include.value), flow: flow.value }),
  }, () => [
    h('div', h('h3.w-entry-name', e.name), h('p.help', e.description)),
    kv([[e.url ? 'Address' : 'Runs', reach(e)], ['Signs in', e.auth === 'oauth' ? `in the browser${e.provider ? `, with ${e.provider}` : ''}` : ''], ['Turns on', e.defaultEnabled.join(', ')], ['Leaves off', e.defaultExcluded.join(', ')],
      ['Documentation', e.source ? h('a', { href: e.source, target: '_blank', rel: 'noreferrer' }, e.source) : '']]),
    e.requires.map((v, i) => input({ label: v.prompt || v.name, value: /** @type {any} */ (given.get(v.name)), type: v.secret ? 'password' : 'text', complete: 'new-password', focus: i === 0, required: v.required,
      placeholder: v.secret && v.default ? 'Leave it empty for the usual one' : '', help: [h('code', v.name), !lacks.has(v.name) && v.required ? ' is set already. Leave it empty to keep it.' : v.required ? '' : ' can stay empty.', v.secret ? ' It is not shown again.' : ''] })),
    e.fromSource ? note('', h('p', 'It is downloaded with git to the server\'s computer, and its setup steps run there.'), h('div.row.acts', button({ title: 'Download it first', run: () => { clone.run() } }, { small: true, action: clone })), outcome(clone), choose(() => printed.value, (out) => (out ? code(out, { label: 'What it printed' }) : null))) : null,
    h('details', h('summary', 'More'), h('div.form', input({ label: 'Name', value: typed, error: () => (taken().includes(typed.value.trim()) ? 'A server of this name is there.' : '') }), e.auth === 'oauth' ? ways(flow) : null,
      input({ label: 'Only these tools', value: include, help: 'Their names, with a space between. Empty keeps the choice of the catalog.' }),
      h('div.row', button({ title: 'Show the settings it gets', run: () => { preview.run() } }, { small: true, action: preview })), outcome(preview), choose(() => settings.value, (s) => (s ? code(s, { label: 'The settings it gets' }) : null)))),
  ])
}

/** A configuration copied from another program or from a manual. @param {{ text: { readonly value: string }, taken: () => string[], finish: (name: string, said: string, tone?: import('../../link/desk.js').Tone) => void, close: () => void }} o */
function paste({ text, taken, finish, close }) {
  const read = computed(() => pasted(text.value.trim())), typed = signal(''), replace = signal(false)
  const argsOf = (/** @type {any} */ s) => (Array.isArray(s.args) ? s.args.map(String) : [])
  const called = computed(() => read.value.servers.map((s) => ({ settings: s.settings, name: s.name || typed.value.trim() || nameFor({ url: s.settings.url, words: [s.settings.command ?? '', ...argsOf(s.settings)] }, taken()) })))
  const there = () => called.value.filter((s) => taken().includes(s.name)).map((s) => s.name)
  const ready = () => called.value.length > 0 && (!there().length || replace.value)
  const check = act('Check the configuration', (/** @type {{ name: string, settings: any }} */ s) => McpService.Check({ name: s.name, settings: JSON.stringify(s.settings) }), (a, s) => (a.issues.length ? failed(`${s.name}: ${a.issues.join('\n')}`) : did()))
  const save = act('Save the servers', (/** @type {{ name: string, settings: any }} */ s) => McpService.Save({ name: s.name, settings: JSON.stringify(s.settings) }), (a, s) => (a.issues.length ? failed(`${s.name}: ${a.issues.join('\n')}`) : did(`${s.name} is saved.`)))
  const run = async () => {
    const all = called.peek()
    for (const s of all) if ((await check.run(s)).tone === 'bad') return
    for (const s of all) if ((await save.run(s)).tone === 'bad') return
    finish(all[0].name, all.length > 1 ? `${number(all.length)} servers are saved.` : `${all[0].name} is saved.`)
  }
  return h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (untrack(ready) && !save.pending.peek()) run() } },
    when(() => read.value.error, () => note('warn', () => read.value.error)),
    when(() => read.value.servers.length === 1 && !read.value.servers[0].name, () => input({ label: 'Name', value: typed, placeholder: called.peek()[0]?.name, help: 'Lowercase letters, digits, - and _.' })),
    kv(() => called.value.map((s) => [s.name, reach({ url: s.settings.url ?? '', command: s.settings.command ?? '', args: argsOf(s.settings) })])),
    when(() => there().length > 0, () => note('warn', () => `${there().join(', ')} ${there().length > 1 ? 'are' : 'is'} there already. `, h('span.row', toggle({ label: 'Replace what is there', bare: true, on: () => replace.value, run: (to) => { replace.value = to } }), 'Replace what is there'))),
    outcome(check), outcome(save), terminalWay(() => [check.outcome.value?.error, save.outcome.value?.error]),
    h('div.row.acts', button({ title: 'Save', run: () => {} }, { kind: 'go', type: 'submit', action: save, disabled: () => !ready() }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
}

/** @param {string} json */
const pretty = (json) => { try { return JSON.stringify(JSON.parse(json), null, 2) } catch { return json } }
