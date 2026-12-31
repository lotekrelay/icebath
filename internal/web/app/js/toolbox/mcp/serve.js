// icebath as an MCP server for other programs: where they reach it, what they get, and the settings of it.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { load } from '../../link/load.js'
import { settingsForm } from '../../settingsform/form.js'
import { segments } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { table } from '../../ui/list.js'
import { code, copyButton, facts, label, note, show, st } from '../../ui/parts.js'
import { written } from '../parts.js'

/** @param {import('../../shell/registry.js').Visit} visit */
export function serving(visit) {
  const at = load(() => McpService.Endpoint({}), { every: 4000, name: 'The address for other programs' })
  const wide = signal('chat'), open = signal('')
  const tools = load(() => McpService.ServeTools({ tools: wide.value === 'agent' }), { name: 'The tools for other programs' })
  /** What another program's settings hold to reach it. The key is in what is copied and never on the page. @param {string} key @param {import('../../gen/plugins_mcp.js').EndpointResponse} e */
  const settings = (key, e) => JSON.stringify({ mcpServers: { icebath: { url: e.localUrl || e.url, headers: { Authorization: `Bearer ${key}` } } } }, null, 2)
  return [
    show(at, (e) => [
      h('div.dh', h('div.row', h('h2', 'icebath as a server'), st(() => (e().enabled ? 'ok' : 'off'), () => (e().enabled ? 'Answers' : 'Off'))), h('p.help', 'Another program that speaks MCP can use the tools of this profile.')),
      () => facts([['On this computer', e().localUrl || 'the server listens on no address'], ...(e().url ? [/** @type {[string, any]} */ (['From another computer', e().url])] : []), ['Open sessions', number(e().sessions)], ['They get', e().tools ? 'the agent\'s tools and the chat app tools' : 'the chat app tools'], ['Hooks', e().acceptHooks ? 'run without asking' : 'ask first']]),
      when(() => e().problem, () => h('div.pad', note('', () => e().problem))),
      when(() => e().enabled && (e().localUrl || e().url), () => h('div.pad.stack', label('What the other program needs'),
        when(() => e().withheld, () => note('warn', () => e().withheld), () => h('div.row', h('span.help', 'The key, kept as ', h('code', () => e().keyVariable)), copyButton(() => e().key), h('span.help', 'The settings with the key in them'), copyButton(() => settings(e().key, e())))),
        () => code(settings('<the key>', e()), { label: 'Settings for another program' }))),
    ], { what: 'The address' }),
    h('div.pad', label('Its settings')), settingsForm({ sections: ['tools.mcp.serve'], visit }),
    h('div.pad', label('What it offers')),
    h('div.set-h', segments({ label: 'Which tools', value: wide, options: [{ value: 'chat', title: 'Chat app tools' }, { value: 'agent', title: 'With the agent\'s tools' }] })),
    show(tools, (t) => [table({
      label: 'Tools for other programs', items: () => t().tools, key: (x) => x.name, open: (x) => { open.value = open.peek() === x.name ? '' : x.name }, selected: () => open.value,
      columns: [{ title: 'Tool', class: 'name', cell: (x) => () => x().name }, { title: 'What it does', class: 'desc', cell: (x) => [h('div.w-lines', () => x().description), when(() => open.value === x().name, () => h('pre.code', { tabindex: 0, 'aria-label': `What ${x().name} takes` }, pretty(x().schema)))] },
        { title: 'Kind', wide: true, width: '110px', cell: (x) => () => (x().agent ? 'agent' : 'chat apps') }],
    }), when(() => t().instructions, () => h('div.pad.stack', label('What the other program is told'), written(() => t().instructions)))], { what: 'The tools' }),
  ]
}

/** @param {string} json */
const pretty = (json) => { try { return JSON.stringify(JSON.parse(json), null, 2) } catch { return json } }
