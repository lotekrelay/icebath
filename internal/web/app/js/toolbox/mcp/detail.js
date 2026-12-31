// One MCP server: how it stands, what it needs from the person, its tools, how it is reached, and its settings.

import { choose, h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, note as noted, partly } from '../../link/outcome.js'
import { area, errorOf, form, input, search, segments, tabs, toggle } from '../../ui/fields.js'
import { number, short } from '../../ui/format.js'
import { commandButtons, intoList, table } from '../../ui/list.js'
import { button, empty, facts, kv, label, meter, note, outcome, show, st, tag } from '../../ui/parts.js'
import { account, signIn } from '../signin.js'
import { markOf, needs, reach, wordsOf } from './servers.js'

/** @typedef {import('./servers.js').Server} Server */
/** @typedef {import('../../gen/plugins_mcp.js').Entry} Entry */
/** @typedef {import('../../gen/plugins_mcp.js').ToolSummary} Tool */
/** @typedef {import('../../gen/plugins_mcp.js').ProbeResponse} Found */
/** @typedef {import('../../core/keys.js').Command} Command */
/** @typedef {import('../../shell/registry.js').Visit} Visit */

/**
 * What the page does with a server, made once for the page.
 * @typedef {{ turn: import('../../link/act.js').Action<any, any>, test: import('../../link/act.js').Action<any, any>, remove: import('../../link/act.js').Action<any, any>,
 *   found: import('../../core/signal.js').Signal<Map<string, Found>>, signIn: (name: string) => void, went: ReturnType<typeof import('../tied.js').tied>, commands: (s: Server) => Command[] }} Deeds
 */

/** How a test of a server went. @param {Found} p @param {string} name */
export function tested(p, name) {
  if (p.ok) return did(`${name} answered. It offers ${number(p.tools.length)} ${p.tools.length === 1 ? 'tool' : 'tools'}.`)
  const out = failed(p.error, { next: p.nextStep })
  return p.oauth && p.class === 'auth_required' ? { ...out, need: /** @type {'signin'} */ ('signin'), subject: { kind: 'mcp', name } } : out
}

/**
 * @param {() => Server} s @param {Visit} visit @param {{ entry: (name: string) => Entry | undefined, reload: () => void, deeds: Deeds }} page
 */
export function detail(s, visit, { entry, reload, deeds }) {
  const name = untrack(() => s().name), part = visit.param('part', 'tools')
  const own = () => !s().extension
  // The view of one server hides what its address and its command carry in the way of a password.
  const one = load(() => { s().settings; return McpService.Get({ name }) }, { name: `The server ${name}` })
  const shown = () => one.value?.server ?? s()
  const connected = computed(() => s().state === 'connected')
  const live = load(() => { s().include; s().exclude; return connected.value ? McpService.Probe({ name, live: true }) : null }, { name: `The tools of ${name}` })
  const found = () => (connected.value ? live.value : undefined) ?? deeds.found.value.get(name)
  /** The tools after the last switch, until they are read again. @type {import('../../core/signal.js').Signal<Tool[] | null>} */
  const switched = signal(/** @type {Tool[] | null} */ (null))
  effect(() => { live.value; deeds.found.value; switched.value = null })
  const tools = computed(() => switched.value ?? found()?.tools ?? [])
  const on = () => tools.value.filter((t) => t.enabled)
  const weigh = (/** @type {Tool[]} */ all) => all.reduce((n, t) => n + (found()?.schemaChars[t.name] ?? 0), 0)
  const problem = () => { const f = deeds.found.value.get(name); return s().error || (f && !f.ok && !connected.value ? f.error : '') }

  return [
    h('div.dh',
      h('div.row.apart', h('div.row', h('h2', name), st(() => markOf(s()), () => s().shown)),
        h('div.row', commandButtons(() => deeds.commands(s()).filter((c) => c.title !== 'Turn on or off')),
          toggle({ label: `${name} is on`, bare: true, on: () => s().enabled, run: (to) => { deeds.turn.run(name, to) }, disabled: () => deeds.turn.pending.value }))),
      () => { const e = entry(name); return e?.description ? h('p.help', e.description) : null }),
    deeds.went.shown(name),
    when(() => s().extension, () => h('div.pad', note('', 'The extension ', h('a', { href: address('extensions', s().extension) }, () => s().extension), ' brings this server and decides how it is reached.'))),
    when(() => needs(s()), () => h('div.pad', s().missing.length ? values(s, entry, reload) : wants(s, deeds))),
    when(() => problem() && !needs(s()) && !(deeds.went.is(deeds.test, name) && deeds.test.outcome.value), () => h('div.pad', note('warn', problem))),
    () => facts([
      [shown().url ? 'Address' : 'Command', reach(shown())],
      ...(s().oauth ? [fact('Account', s().signedIn ? 'signed in' : 'not signed in')] : []),
      ...(tools.value.length ? [fact('Tools', `${number(on().length)} of ${number(tools.value.length)} on`)] : []),
      ...(s().tools > on().length && tools.value.length ? [fact('For its prompts and resources', `${number(s().tools - on().length)} more`)] : []),
      ...(found()?.prompts != null ? [fact('Prompts', number(found()?.prompts ?? 0))] : []), ...(found()?.resources != null ? [fact('Resources', number(found()?.resources ?? 0))] : []),
      ...(weigh(tools.value) ? [fact('Takes from every message', h('span.row', `${short(weigh(on()))} characters`, h('span.w-weight', meter(() => [weigh(on()) / weigh(tools.value)], () => `${number(weigh(on()))} of ${number(weigh(tools.value))} characters are on`, { small: true }))))] : []),
      ...asked('Asked the model', s().sampling), ...asked('Asked you', s().elicitation),
    ]),
    tabs({ label: `Parts of ${name}`, value: part, options: () => [
      { value: 'tools', title: 'Tools', count: () => (tools.value.length ? number(tools.value.length) : null), view: () => toolsPart({ s, name, tools, found, live, connected, switched, deeds, reload }) },
      { value: 'connection', title: 'Connection', view: () => connection({ s, name, own, reload, entry }) },
      { value: 'configuration', title: 'Configuration', view: () => configuration({ s, name, reload }) },
    ] }),
  ]
}

/** @param {string} title @param {any} value @returns {[string, any]} */
const fact = (title, value) => [title, value]
/** Requests a server made, by how they ended. @param {string} title @param {Record<string, number>} counts */
const asked = (title, counts) => { const all = Object.entries(counts).filter(([, n]) => n); return all.length ? [fact(title, all.map(([how, n]) => `${number(n)} ${how.replace(/_/g, ' ')}`).join(', '))] : [] }

/** The panel of a server that lacks values. @param {() => Server} s @param {(name: string) => Entry | undefined} entry @param {() => void} reload */
function values(s, entry, reload) {
  const name = s().name
  /** @type {Map<string, import('../../core/signal.js').Signal<string>>} */
  const typed = new Map()
  const given = (/** @type {string} */ v) => { const now = typed.get(v) ?? signal(''); typed.set(v, now); return now }
  const spec = (/** @type {string} */ v) => entry(name)?.requires.find((e) => e.name === v)
  const save = act('Save the values', (/** @type {string} */ key) => McpService.SetValue({ name: key, value: given(key).peek() }), () => did())
  const run = async () => {
    for (const key of s().missing) {
      if (!given(key).peek()) continue
      if ((await save.run(key)).tone === 'bad') return
      given(key).value = ''
    }
    reload()
  }
  return h('section.ask.brackets', { 'aria-label': `What ${name} needs` }, h('header', h('i.cut'), h('h2', () => (s().missing.length === 1 ? 'This server needs a value' : `This server needs ${s().missing.length} values`))),
    h('div.question', form({ action: save, submit: 'Save and connect', run, ready: () => s().missing.some((v) => !!given(v).value) },
      choose(() => s().missing.join(' '), (all) => all.split(' ').filter(Boolean).map((v) => input({ label: v, value: given(v), type: spec(v)?.secret === false ? 'text' : 'password', complete: 'new-password', help: spec(v)?.prompt }))),
      h('p.help', 'A value is kept in the keys file of this profile. The settings hold only its name, and it is not shown again.'))))
}

/** The panel of a server that wants a sign-in. @param {() => Server} s @param {Deeds} deeds */
const wants = (s, deeds) => h('section.ask.brackets', { 'aria-label': 'It wants a sign-in' }, h('header', h('i.cut'), h('h2', () => (s().signedIn ? 'This server wants you to sign in again' : 'This server wants you to sign in'))),
  h('div.question', when(() => s().error, () => h('p.help', () => s().error)), h('div.row.acts', button({ title: 'Sign in', key: 'i', run: () => deeds.signIn(s().name) }, { kind: 'go' }))))

/** What a server says a tool does to the world, as the heading it stands under. @param {Tool} t */
const kind = (t) => (t.hints?.readOnly ? 'Only reads' : t.hints?.destructive ? 'Can remove or overwrite' : t.hints?.readOnly === false || t.hints?.destructive === false ? 'Changes things' : 'The server does not say what these change')
const order = ['Can remove or overwrite', 'Changes things', 'The server does not say what these change', 'Only reads']

/**
 * @param {{ s: () => Server, name: string, tools: { value: Tool[] }, found: () => Found | undefined, live: import('../../link/load.js').Source<Found>, connected: { value: boolean },
 *   switched: { value: Tool[] | null }, deeds: Deeds, reload: () => void }} o
 */
function toolsPart({ s, name, tools, found, live, connected, switched, deeds, reload }) {
  const query = signal(''), patterns = signal(false)
  /** @type {HTMLElement} */
  let el
  const set = act('Change the tools', (/** @type {Record<string, boolean>} */ to) => McpService.SetTools({ name, tools: to }), (a, to) => {
    if (stayed()) switched.value = a.tools
    reload()
    return Object.keys(to).length > 1 ? did(`${number(a.on)} of ${number(a.total)} tools are on. Open conversations get the change with their next message.`) : did()
  })
  const rows = computed(() => {
    const words = query.value.trim().toLowerCase()
    return tools.value.filter((t) => !words || `${t.name} ${t.description}`.toLowerCase().includes(words)).sort((a, b) => order.indexOf(kind(a)) - order.indexOf(kind(b)))
  })
  const all = (/** @type {boolean} */ to) => { set.run(Object.fromEntries(rows.peek().map((t) => [t.name, to]))) }
  const turn = (/** @type {Tool} */ t) => { set.run({ [t.name]: !t.enabled }) }
  const list = () => [
    h('div.set-h', search({ value: query, label: 'Filter tools', ondown: () => intoList(el) }), h('span.grow'),
      button({ title: 'Turn all on', run: () => all(true) }, { small: true, action: set, disabled: () => rows.value.every((t) => t.enabled) }),
      button({ title: 'Turn all off', run: () => all(false) }, { small: true, action: set, disabled: () => !rows.value.some((t) => t.enabled) }),
      button({ title: 'By pattern', run: () => { patterns.value = !patterns.value } }, { small: true, kind: 'ghost' })),
    when(() => patterns.value, () => filter(s, name, reload, () => { patterns.value = false })),
    outcome(set),
    h('div', { ref: (/** @type {any} */ x) => { el = x } }, table({
      label: `Tools of ${name}`, items: () => rows.value, key: (t) => t.name, group: kind,
      commands: (t) => [{ title: t.enabled ? `Turn ${t.name} off` : `Turn ${t.name} on`, key: 'Space', run: () => turn(t) }],
      columns: [
        { title: 'On', width: '62px', cell: (t) => toggle({ label: t().name, bare: true, tab: false, on: () => t().enabled, run: () => turn(t()), disabled: () => set.pending.value }) },
        { title: 'Tool', class: 'name', cell: (t) => () => t().name },
        { title: 'What it does', class: 'desc', wide: true, cell: (t) => h('span.w-lines', () => t().description) },
        { title: '', wide: true, cell: (t) => () => [t().hints?.openWorld ? tag('reaches out', { title: 'The server says it works with things outside it.' }) : null] },
        { title: 'Characters', right: true, cell: (t) => () => { const n = found()?.schemaChars[t().name]; return n ? number(n) : '' } },
      ],
      empty: () => empty('No tool has that in it', null, button({ title: 'Clear the filter', run: () => { query.value = '' } })),
    }))]
  return choose(() => (tools.value.length ? 'list' : connected.value ? 'live' : 'not'), (now) => {
    if (now === 'list') return list()
    if (now === 'live') return show(live, (f) => () => (f().ok ? empty('It offers no tools', 'The server is connected and lists none.') : h('div.pad', note('warn', f().error, ' ', f().nextStep))), { what: 'Its tools' })
    return empty('Its tools show once it answered', () => (s().enabled ? 'Connect to it once to read what it offers.' : 'It is turned off. It can be asked once what it offers without turning it on.'),
      button({ title: 'Ask it now', run: () => { deeds.test.run(name) } }, { action: deeds.test }))
  })
}

/** The tools of a server by name and pattern, for one that offers more than a person wants to go through. @param {() => Server} s @param {string} name @param {() => void} reload @param {() => void} close */
function filter(s, name, reload, close) {
  const mode = signal(s().included || !s().exclude.length ? 'include' : 'exclude')
  const text = signal((s().included ? s().include : s().exclude).join('\n'))
  const list = () => text.value.split(/[\n,]/).map((x) => x.trim()).filter(Boolean)
  const save = act('Save the patterns', (/** @type {boolean} */ clear) => McpService.SetFilter({ name, mode: mode.peek(), values: clear ? [] : untrack(list), clear }), () => { reload(); return did() })
  const run = async (/** @type {boolean} */ clear) => { if ((await save.run(clear)).tone !== 'bad') close() }
  return h('div.pad.w-sheet', form({ action: save, submit: 'Save the patterns', run: () => run(false), cancel: close, ready: () => mode.value === 'exclude' || list().length > 0 },
    segments({ label: 'What the list means', value: mode, options: [{ value: 'include', title: 'Only these' }, { value: 'exclude', title: 'All but these' }] }),
    area({ label: 'Tool names, one per line', value: text, focus: true, help: ['A star stands for any letters, so ', h('code', 'list_*'), ' is every tool that starts that way.'] })),
  h('div.row', button({ title: 'Take the list away, so every tool is on', run: () => { run(true) } }, { small: true, kind: 'ghost', action: save })))
}

/** How a server is reached, its key and its account. @param {{ s: () => Server, name: string, own: () => boolean, reload: () => void, entry: (name: string) => Entry | undefined }} o */
function connection({ s, name, own, reload, entry }) {
  return h('div.pad.stack',
    when(() => s().oauth, () => [label('The account'), account({ kind: 'mcp', name }, { done: reload })]),
    when(own, () => [label('How it is reached'), way(s, name, reload)]),
    label('Its key'), key(s, name, reload),
    when(() => s().values.length > 0, () => [label('Values its settings name'), kv(() => s().values.map((v) => /** @type {[string, any]} */ ([v, h('span.row', s().missing.includes(v) ? st('need', 'not set') : st('ok', 'set'), h('a', { href: address('mcp', '', { tab: 'values' }) }, 'Change it'))])))]),
    when(() => !!entry(name)?.source, () => h('p.help', 'About this server: ', h('a', { href: entry(name)?.source, target: '_blank', rel: 'noreferrer' }, entry(name)?.source))),
    when(() => !!entry(name)?.postInstall, () => h('p.help.pre', entry(name)?.postInstall)))
}

/** @param {() => Server} s @param {string} name @param {() => void} reload */
function way(s, name, reload) {
  const now = () => (s().url ? (s().oauth ? 'signin' : 'address') : 'command')
  const by = signal(now()), command = signal(s().url ? '' : reach(s())), url = signal(s().url)
  const save = act('Change how it is reached', () => {
    const [program = '', ...args] = wordsOf(command.peek())
    return McpService.Reconnect({ name, way: by.peek(), ...(by.peek() === 'command' ? { command: program, args } : { url: url.peek().trim() }) })
  }, (a) => { if (a.issues.length) return failed(a.issues.join('\n'), { field: 'reach' }); reload(); return did('Saved. The server connects again this way.') }, {
    confirm: () => (by.peek() === now() ? null : { title: `Reach ${name} another way?`, text: by.peek() === 'command' ? 'Its address, its headers and its sign-in settings are dropped.' : `${now() === 'command' ? 'Its command, arguments, variables and folder are dropped.' : by.peek() === 'signin' ? 'It signs in with OAuth from now on.' : 'Its sign-in settings are dropped.'}`, yes: 'Change it', danger: true }) })
  return form({ action: save, submit: 'Save', run: () => save.run(), ready: () => !!(by.value === 'command' ? command : url).value.trim() && (by.value !== now() || (by.value === 'command' ? command.value !== reach(s()) : url.value !== s().url)) },
    segments({ label: 'How it is reached', value: by, options: [{ value: 'command', title: 'A command' }, { value: 'address', title: 'An address' }, { value: 'signin', title: 'An address with a sign-in' }] }),
    choose(() => by.value === 'command', (local) => (local
      ? input({ label: 'Command on the server\'s computer', value: command, error: errorOf(save, 'reach') })
      : input({ label: 'Address', value: url, type: 'url', placeholder: 'https://', error: errorOf(save, 'reach') }))))
}

/** @param {() => Server} s @param {string} name @param {() => void} reload */
function key(s, name, reload) {
  const value = signal(''), variable = signal('')
  const save = act('Save the key', () => McpService.SaveKey({ name, value: value.peek(), envVar: variable.peek().trim() }), (a) => { value.value = ''; reload(); return did(`The key is saved as ${a.envVar}.`) })
  return form({ action: save, submit: 'Save the key', run: () => save.run(), ready: () => !!value.value.trim() },
    input({ label: 'API key or token', value, type: 'password', complete: 'new-password', help: () => (s().url ? 'The server gets it as a bearer token.' : 'The server reads it from its environment.') }),
    h('details', h('summary', 'Keep it under a name of your own'), input({ label: 'Variable', value: variable, placeholder: `MCP_${name.toUpperCase().replace(/[^A-Z0-9]/g, '_')}_API_KEY` })))
}

/** The settings of a server as the file has them. @param {{ s: () => Server, name: string, reload: () => void }} o */
function configuration({ s, name, reload }) {
  const pretty = () => { try { return JSON.stringify(JSON.parse(s().settings), null, 2) } catch { return s().settings } }
  const text = signal(untrack(pretty)), base = signal(text.peek()), token = signal('')
  const changed = () => text.value !== base.value
  // What the server saved elsewhere takes the place of what stands here, unless the person is at work on it.
  effect(() => { const now = pretty(); untrack(() => { if (now === base.peek()) return; if (text.peek() === base.peek()) text.value = now; base.value = now }) })
  const issues = (/** @type {string[]} */ all) => failed(all.join('\n'), { field: 'settings' })
  const check = act('Check the settings', () => McpService.Check({ name, settings: text.peek() }), (a) => (a.issues.length ? issues(a.issues) : did('Nothing in them would be refused.')))
  const save = act('Save the settings', () => McpService.Save({ name, settings: text.peek() }), (a) => { if (a.issues.length) return issues(a.issues); if (stayed()) base.value = text.peek(); reload(); return did('Saved.') })
  const attempt = act('Try the settings', () => McpService.Probe({ name, settings: text.peek() }), (a) => (a.ok ? did(`With these settings it answers and offers ${number(a.tools.length)} tools. They are not saved.`) : failed(a.error, { next: a.nextStep })))
  const bearer = act('Save the token', () => McpService.SaveBearer({ name, token: token.peek() }), (a) => {
    token.value = ''
    if (!stayed()) return did(`The token is saved as ${a.key}.`)
    try {
      const all = JSON.parse(text.peek())
      all.headers = { ...all.headers, ...JSON.parse(a.headers) }
      text.value = JSON.stringify(all, null, 2)
    } catch { return partly(`The token is saved as ${a.key}. The settings above are not whole JSON, so add these headers to them yourself.`, { detail: a.headers }) }
    return noted(`The token is saved as ${a.key}, and the settings above name it. Save them to use it.`)
  })
  const wrong = () => [save, check].map((x) => errorOf(x, 'settings')()).find(Boolean) ?? ''
  return h('div.pad.stack',
    form({ action: save, submit: 'Save', run: () => save.run(), ready: changed, cancel: () => { text.value = base.peek(); save.clear(); check.clear() } },
      area({ label: 'Settings, as JSON', value: text, rows: 12, error: wrong, help: 'A secret shows as dots and stays as it is when you leave the dots alone. Write ${NAME} for a value that is kept apart.' }),
      when(() => !check.outcome.value?.field, () => outcome(check)), outcome(attempt)),
    h('div.row.acts', button({ title: 'Check them', run: () => { save.clear(); check.run() } }, { action: check }), button({ title: 'Try them without saving', run: () => { attempt.run() } }, { action: attempt })),
    when(() => !!s().url, () => h('details', h('summary', 'Send a token in a header'), form({ action: bearer, submit: 'Save the token and name it above', run: () => bearer.run(), ready: () => !!token.value.trim() }, input({ label: 'Token', value: token, type: 'password', complete: 'new-password' })))))
}

export { signIn }
