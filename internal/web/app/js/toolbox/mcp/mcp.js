// The page MCP servers: the servers the agent gets tools from, what they send by themselves, what they want from the person, and icebath as a
// server for other programs.

import { choose, h } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { asks, did, note, partly } from '../../link/outcome.js'
import { waiting } from '../../link/queue.js'
import { tabs, toggle } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { browse } from '../../ui/list.js'
import { button, empty, outcome, show, st } from '../../ui/parts.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { signIn } from '../signin.js'
import { addServer } from './add.js'
import { connections } from './connections.js'
import { detail, tested } from './detail.js'
import { events } from './events.js'
import { lesser } from '../more.js'
import { onto } from '../onto.js'
import { serving } from './serve.js'
import { markOf, needs, noted, reach, servers } from './servers.js'
import { tied } from '../tied.js'
import { valuesPart } from './values.js'

/** @typedef {import('./servers.js').Server} Server */

/** @param {import('../../shell/registry.js').Visit} visit */
export function mcpPage(visit) {
  const list = servers(), catalog = load(() => McpService.Catalog({}), { name: 'The catalog' })
  const tab = visit.param('tab', 'servers'), adding = visit.param('add')
  effect(() => noted(list.value))
  const entry = (/** @type {string} */ name) => catalog.value?.entries.find((e) => e.name === name)
  const reload = () => { list.reload(); catalog.reload() }
  const add = (/** @type {string} */ start = '') => addServer({ list, catalog, start, done: (name) => { reload(); tab.value = 'servers'; visit.go(name); onto(() => !!list.peek()?.servers.some((s) => s.name === name)) } })
  // A link such as the one of a request that offers servers names what to add. The person set that off.
  effect(() => {
    const start = adding.value, now = list.value
    if (!start || !now || !visit.shown.value) return
    untrack(() => { adding.value = ''; if (now.servers.some((s) => s.name === start)) visit.go(start); else add(start === 'any' ? '' : start) })
  })

  const found = signal(/** @type {Map<string, import('../../gen/plugins_mcp.js').ProbeResponse>} */ (new Map()))
  const turn = act('Turn the server on or off', (/** @type {string} */ name, /** @type {boolean} */ enabled) => McpService.Enable({ name, enabled }), () => { reload(); return did() })
  const test = act('Test the server', (/** @type {string} */ name) => McpService.Probe({ name }), (a, name) => { if (stayed()) found.value = new Map(found.peek()).set(name, a); list.reload(); return tested(a, name) })
  const purge = signal(false)
  const remove = act('Remove the server', (/** @type {string} */ name) => McpService.Remove({ name, purge: purge.peek() }), (a) => { reload(); return a.removed ? did() : note('It was gone already.') }, {
    confirm: (/** @type {string} */ name) => {
      purge.value = false
      return { title: `Remove ${name}?`, text: 'Its sign-in and its event subscriptions go with it.', yes: 'Remove', danger: true,
        body: entry(name)?.fromSource ? () => h('div.row', toggle({ label: 'Also delete the folder it was downloaded into', bare: true, on: () => purge.value, run: (to) => { purge.value = to } }), 'Also delete the folder it was downloaded into') : undefined }
    } })
  const reconnect = act('Reconnect the servers', () => McpService.Reload({ ask: true, rev: list.peek()?.rev ?? '' }), (a) => {
    if (a.confirmRequired) {
      const changes = { ask: false, always: false }, always = signal(false)
      return asks({ title: 'Reconnect the MCP servers?', text: a.message, yes: 'Reconnect', body: () => h('div.row', toggle({ label: 'Do not ask again', bare: true, on: () => always.value, run: (to) => { always.value = to; changes.always = to } }), 'Do not ask again') }, changes)
    }
    reload()
    const said = `${number(a.servers)} ${a.servers === 1 ? 'server is' : 'servers are'} connected, with ${number(a.tools)} ${a.tools === 1 ? 'tool' : 'tools'}.`
    return a.failed.length ? partly(said, { detail: `These did not connect: ${a.failed.join(', ')}.` }) : did(said)
  })
  const enter = async (/** @type {string} */ name) => { if (await signIn({ kind: 'mcp', name })) reload() }
  const went = tied([[turn, (name) => name], [test, (name) => name], [remove, (name) => name]])
  /** @type {import('./detail.js').Deeds} */
  const deeds = { turn, test, remove, found, went, signIn: enter, commands: (s) => [
    { title: 'Test', key: 't', run: () => { test.run(s.name) } },
    { title: 'Turn on or off', key: 'o', run: () => { turn.run(s.name, !s.enabled) } },
    { title: 'Remove', key: 'Delete', danger: true, when: () => !s.extension, run: () => { remove.run(s.name) } },
  ] }

  const asking = () => waiting.value.filter((r) => r.kind === 'connection').length
  const list_ = () => show(list, (now) => browse({
    label: 'MCP servers', items: () => now().servers, key: (s) => s.name, chosen: visit.item, focus: true, need: needs, commands: deeds.commands,
    row: (s) => [h('b.clip', () => s().name), st(() => markOf(s()), () => s().shown), h('span.muted.clip', () => about(s()))],
    detail: (s) => detail(s, visit, { entry, reload, deeds }),
    empty: () => empty('No server yet', 'An MCP server gives the agent more tools, such as the ones of a service you use.', button({ title: 'Add a server', run: () => add() }, { kind: 'go' })),
  }), { what: 'The MCP servers' })
  return frame(visit, {
    actions: [lesser([{ title: 'Reconnect', key: 'r', run: () => { reconnect.run() }, action: reconnect }]), button({ title: 'Add a server', key: 'a', run: () => add() }, { kind: 'go' })],
    main: [outcomeLine(reconnect), h('div.w-parts', tabs({ label: 'Parts of this page', value: tab, options: () => [
      { value: 'servers', title: 'Servers', view: list_ },
      { value: 'connections', title: 'Asked for', count: () => asking() || null, view: () => connections() },
      { value: 'events', title: 'Events', view: () => events() },
      { value: 'values', title: 'Values', view: () => valuesPart(list, entry) },
      { value: 'serve', title: 'For other programs', view: () => serving(visit) },
      settingsTab(visit),
    ] }))],
  })
}

/** What stands under a server's name. @param {Server} s */
const about = (s) => (s.tools ? `gives the agent ${number(s.tools)} ${s.tools === 1 ? 'tool' : 'tools'}` : reach(s))
/** @param {import('../../link/act.js').Action<any, any>} action */
const outcomeLine = (action) => choose(() => !!action.outcome.value, (is) => (is ? h('div.w-pagesaid', outcome(action)) : null))

/** What the words after /mcp, /mcp-events and /connections open. @param {string} argument @param {string} target @returns {{ item?: string, more?: Record<string, string> }} */
export function openMcp(argument, target) {
  if (target === 'mcp-events') return { more: { tab: 'events' } }
  if (target === 'connections') return { more: { tab: 'connections' } }
  const [verb = '', name = ''] = argument.trim().split(/\s+/).filter((w) => !w.startsWith('@'))
  switch (verb) {
    case '': case 'list': return {}
    case 'catalog': return { more: { add: 'any' } }
    case 'add': case 'install': return { more: { add: name || 'any' } }
    case 'values': case 'value': return { more: { tab: 'values' } }
    case 'serve': return { more: { tab: 'serve' } }
    case 'connect': return { item: name, more: { part: 'connection' } }
    case 'show': case 'test': case 'tools': case 'on': case 'off': case 'sign-in': case 'sign-out': case 'remove': return { item: name }
  }
  return { more: { add: verb } }
}
