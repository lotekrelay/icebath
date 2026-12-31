// Pages that use each primitive once, some of them against calls that are made to fail.
import { h } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { PauseService } from '../gen/pause.js'
import { ProfileService } from '../gen/profile.js'
import { ProviderService } from '../gen/provider.js'
import { act, task } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { settingsForm } from '../settingsform/form.js'
import { managedValue } from '../settingsform/managed.js'
import { chart } from '../ui/chart.js'
import { form, input, tabs } from '../ui/fields.js'
import { browse, table } from '../ui/list.js'
import { button, outcome, show } from '../ui/parts.js'
import { dialog } from '../ui/overlay.js'
import { cardsPage } from './cards.js'
import { emptyPages } from './empty.js'
import { everywhere, keyPages } from './keys.js'

const plain = (title) => () => layout({ head: pageHead({ title }), main: h('p.help.pad', `${title} is here.`) })

/** One of each primitive. */
function probes() {
  const broken = load(() => ConfigService.Get({ key: 'no.such_setting' }))
  const fine = load(() => ConfigService.Files({}))
  const quiet = act('Read nothing', () => ConfigService.Get({ key: 'no.such_setting' }), () => did('It worked.'))
  const early = task('Export the profile', () => ProfileService.Export({}), { outcome: () => null })
  const unread = act('Judge an answer', () => ConfigService.Validate({ key: 'agent.max_steps', value: 'no' }), () => did('All good.'))
  const pause = live(() => PauseService.Watch({}))
  const stop = act('Pause everything', () => PauseService.Pause({ everything: true, reason: 'test' }), (a) => did(a.said))
  return layout({ head: pageHead({ title: 'Probes' }), main: h('div.pad', h('div', { id: 'broken' }, show(broken, () => 'read')), h('div', { id: 'fine' }, show(fine, (now) => () => `on ${now().host}`)),
    h('div', { id: 'pause' }, show(pause, (now) => () => `${now().stops.length} stops`)),
    button({ title: 'Fail quietly', run: () => { quiet.run() } }), button({ title: 'End early', run: () => { early.run() } }, { action: early }), h('div', { id: 'early' }, outcome(early)),
    button({ title: 'Pass over a problem', run: () => { unread.run() } }), h('div', { id: 'unread' }, outcome(unread)), button({ title: 'Pause it', run: () => { stop.run() } })) })
}

function lists(visit) {
  const items = signal(Array.from({ length: 300 }, (_, i) => ({ id: `item-${i}`, title: `Item ${i}` })))
  const note = signal('')
  return layout({ head: pageHead({ title: 'Things' }), main: browse({ label: 'Things', items: () => items.value, key: (i) => i.id, chosen: visit.item, focus: true, row: (i) => h('b', () => i().title),
    detail: (i) => h('div.pad', h('h2', () => i().title), input({ label: 'Note', value: note })), commands: (i) => [{ title: 'Rename', key: 'r', run: () => { items.update((all) => all.map((x) => (x.id === i.id ? { ...x, title: `${x.title} again` } : x))) } }] }) })
}

/** A page that is the home of some settings, as a place writes one. */
const owner = (id, title, areas, more = {}) => ({ id, title, areas, view: (visit) => layout({ head: pageHead({ title }), main: settingsForm({ visit }) }), ...more })

/** A page with more tabs than a phone is wide. */
const strip = (visit) => layout({ head: pageHead({ title: 'Parts' }), main: tabs({ label: 'Parts', value: visit.param('tab', 'part-1'), options: () => Array.from({ length: 9 }, (_, i) => ({ value: `part-${i + 1}`, title: `Part number ${i + 1}`, view: () => h('p.help.pad', `This is part ${i + 1}.`) })) }) })

const usage = () => layout({ head: pageHead({ title: 'Usage' }), main: h('div.pad', chart({ label: 'Spend for each day', points: Array.from({ length: 30 }, (_, i) => `${i + 1} Dec`), format: (n) => `$${n.toFixed(2)}`,
  series: ['One', 'Two', 'Three', 'Four'].map((name, s) => ({ name, values: Array.from({ length: 30 }, (_, d) => ((d * (s + 3)) % 7) / (s + 1)) })) })) })

/** Chooses the model, the way the place of the models brings it: the feature saves it with a call of its own. */
const modelEditor = (given) => {
  const all = load(() => ProviderService.List({}), { name: 'The providers' })
  return show(all, (now) => managedValue((model) => ProviderService.SetPrimary({ provider: now().providers.at(-1)?.name, model }), (a) => a.said)(given))
}

/** A table with a row the address chooses. */
function rowsPage(visit) {
  const all = signal(Array.from({ length: 300 }, (_, i) => ({ id: `row-${i}`, title: `Row ${i}` })))
  return layout({ head: pageHead({ title: 'Rows', actions: button({ title: 'Add above', run: () => all.update((now) => [{ id: `new-${now.length}`, title: 'A new row' }, ...now]) }) }), main: h('div.scroll', table({ label: 'Rows', items: () => all.value, key: (r) => r.id, selected: () => visit.item.value,
    columns: [{ title: 'Name', cell: (r) => () => r().title }, { title: '', cell: () => button({ title: 'Open it', run: () => {} }, { small: true }) }] })) })
}

/** A list that other items come to: one above the first after a moment, and one a dialog makes, which the list has at once or only later. */
function coming(visit) {
  const items = signal(['Ash', 'Birch', 'Cedar'].map((title) => ({ id: title.toLowerCase(), title }))), took = signal(''), name = signal('')
  const add = (title) => items.update((all) => [{ id: title.toLowerCase(), title }, ...all])
  const make = act('Plant it', () => ProfileService.List({}), () => did())
  const ask = (wait) => dialog('A new tree', (close) => form({ action: make, submit: 'Plant it', cancel: close, run: async () => {
    if ((await make.run()).tone === 'bad') return
    const title = name.peek()
    if (wait) setTimeout(() => add(title), wait); else add(title)
    visit.go(title.toLowerCase())
    close()
  } }, input({ label: 'Name', value: name, focus: true }), input({ label: 'Note', value: signal('') })))
  return layout({ head: pageHead({ title: 'Coming', actions: [button({ title: 'Refresh', key: 'f', run: () => { took.value = 'Refreshed' } }, { small: true }), button({ title: 'Bring in', run: () => { took.value = 'Brought in' } }, { small: true })] }), main: [h('p.pad', { id: 'took' }, took), browse({ label: 'Trees', items: () => items.value, key: (i) => i.id, chosen: visit.item, focus: true, row: (i) => h('b', () => i().title), detail: (i) => h('h2', () => i().title),
    commands: (i) => [{ title: 'Water it', run: () => { took.value = `Watered ${i.title}` } }, { title: 'Fell it', key: 'x', run: () => { took.value = `Felled ${i.title}` } }, { title: 'One comes', key: 'c', run: () => { setTimeout(() => add('Alder'), 300) } },
      { title: 'Take it away', key: 'd', run: () => { items.update((all) => all.filter((x) => x.id !== i.id)) } }, { title: 'New', key: 'n', run: () => ask(0) }, { title: 'New, later', key: 'm', run: () => ask(900) }] })] })
}

export const others = [
  { id: 'tasks', title: 'Tasks', letter: 't', count: () => ({ n: 3 }), pages: [{ id: 'board', title: 'Tasks', targets: ['kanban'], view: plain('The board') }] },
  { id: 'automations', title: 'Automations', letter: 'a', commands: everywhere, pages: [{ id: 'runs', title: 'Runs', view: probes }, { id: 'parts', title: 'Parts', view: strip }, { id: 'rows', title: 'Rows', view: rowsPage }, ...keyPages, ...emptyPages, { id: 'coming', title: 'Coming', view: coming }, cardsPage] },
  { id: 'messaging', title: 'Messaging', letter: 'g', count: () => ({ n: 1, need: true }), pages: [{ id: 'chat-apps', title: 'Chat apps', targets: ['chatapps'], view: plain('Chat apps') }, owner('access', 'Who may write', ['gateway.access'])] },
  { id: 'toolbox', title: 'Toolbox', letter: 'b', pages: [{ id: 'tools', title: 'Tools', view: lists }, owner('mcp', 'MCP servers', ['tools.mcp', 'auxiliary.mcp'], { services: ['icebath.plugins.mcp.v1.McpService'] }),
    owner('all-tools', 'Tools and their limits', ['tools', 'auxiliary.vision', 'auxiliary.video']), owner('skills', 'Skills', ['skills', 'curator', 'auxiliary.curator']),
    owner('extensions', 'Extensions', ['extensions', 'widgets', 'auxiliary.extensions', 'auxiliary.extensions_images']), owner('memory', 'Memory', ['memory', 'auxiliary.background_review', 'auxiliary.memory_query_rewrite']),
    owner('browser', 'Browser', ['browser', 'vault', 'auxiliary.camofox_vision']), owner('desktop', 'Desktop', ['bot_desktop', 'tools.computer_use']), owner('lsp', 'Language servers', ['tools.lsp']),
    owner('web', 'Web search', ['web', 'tools.web', 'tools.x_search']), owner('images', 'Images', ['image_gen', 'video_gen']),
    owner('meetings', 'Meetings', ['meet', 'teams_pipeline', 'msgraph', 'auxiliary.meeting_summary', 'auxiliary.teams_meeting_summary']), owner('spotify', 'Spotify', ['tools.spotify']), owner('hooks', 'Hooks', ['hooks', 'nemo_relay']),
    owner('checks', 'Checks', ['projects', 'tools.verify', 'tools.worktrees'])] },
  { id: 'models', title: 'Models', letter: 'm', editors: { model: modelEditor }, pages: [{ id: 'providers', title: 'Providers', services: ['icebath.provider.v1.ProviderService'], areas: ['providers', 'models', 'credentials', 'tokenizers', 'codex_app', 'agent.provider', 'agent.model', 'agent.fallback_providers'],
    view: (visit) => layout({ head: pageHead({ title: 'Providers' }), main: [h('p.help.pad', 'The providers is here.'), settingsForm({ visit })] }) },
  owner('local-models', 'On this computer', ['llamacpp']), owner('relay', 'Share with other apps', ['relay', 'signin_proxy']), { id: 'usage', title: 'Usage and cost', targets: ['insights'], view: usage }] },
  { id: 'safety', title: 'Safety', letter: 'y', pages: [{ id: 'approvals', title: 'Approvals', view: plain('Approvals') }, owner('sandbox', 'Where commands run', ['tools.terminal', 'approvals', 'security', 'security_guidance', 'pause', 'proxy'])] },
  { id: 'system', title: 'System', letter: 's', pages: [{ id: 'health', title: 'Health', targets: ['doctor', 'system'], view: plain('Health') }] },
]
