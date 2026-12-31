// Models that run on the server's computer: what is there and what is in memory, getting one, and the engine that runs them.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { LocalModelsService } from '../gen/plugins_llamacpp.js'
import { ProviderService } from '../gen/provider.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { search, tabs } from '../ui/fields.js'
import { ago, bytes, number, short, span } from '../ui/format.js'
import { browse, commandButtons, intoList, table } from '../ui/list.js'
import { dialog } from './sheet.js'
import { button, empty, kv, label, meter, note, outcome, show, st, tag } from '../ui/parts.js'
import { jobActions, jobCard } from './jobs.js'
import { side } from './side.js'

/** @typedef {import('../gen/plugins_llamacpp.js').OverviewResponse} Overview */
/** @typedef {import('../gen/plugins_llamacpp.js').Model} Model */
/** @typedef {import('../gen/plugins_llamacpp.js').Loaded} Loaded */
/** @typedef {import('../gen/plugins_llamacpp.js').Fit} Fit */
/** @typedef {import('../gen/plugins_llamacpp.js').Other} Other */
/** @typedef {import('../core/keys.js').Command} Command */
/** @typedef {{ key: string, model?: Model, other?: Other }} Thing */

/** The service that runs the model server and its unit, as LocalModelsService names them for RunnerService. */
const SERVICE = 'local-models', UNIT = 'server'

const unix = (/** @type {number} */ s) => (s ? new Date(s * 1000) : null)

/** Finds the provider that serves a model of this computer and can load it. It is asked for each time, because the first use of a model adds it. */
function finding() {
  let names = /** @type {string[]} */ ([]), there = false
  const list = act('Find the provider of the model', () => ProviderService.List({}), (a) => { names = a.providers.filter((p) => p.loads && !p.disabled).map((p) => p.name); return did() })
  const has = act('Read its models', (/** @type {string} */ provider, /** @type {string} */ model) => ProviderService.Models({ provider }), (a, _, model) => { there = a.models.includes(model); return did() })
  const none = signal('')
  return {
    list, none,
    /** @param {string} model */
    async of(model) {
      none.value = ''
      if ((await list.run()).tone === 'bad') return ''
      for (const name of names) { there = false; await has.run(name, model); if (there) return name }
      none.value = 'No provider of this profile serves it yet. Start and use it once, which adds the provider.'
      return ''
    },
  }
}

/** Everything that changes something here. @param {() => void} looked */
function actions(looked) {
  const quiet = () => did()
  return {
    find: finding(),
    control: act('Change the model server', (/** @type {'up' | 'down' | 'restart'} */ verb) => RunnerService.Control({ name: SERVICE, unit: UNIT, verb }), (a) => (a.refusal ? failed(a.refusal, { next: a.hint }) : did('', { detail: a.notes }))),
    load: act('Load the model', (/** @type {string} */ provider, /** @type {string} */ model) => ProviderService.Load({ provider, model }), quiet),
    unload: act('Unload the model', (/** @type {string} */ provider, /** @type {string} */ model) => ProviderService.Unload({ provider, model }), (a) => did(a.said)),
    use: act('Start and use the model', (/** @type {string} */ model) => LocalModelsService.Use({ model }), quiet),
    choose: act('Use it for new conversations', (/** @type {string} */ model) => LocalModelsService.Choose({ model }), (a) => did(a.said)),
    download: act('Download the model', (/** @type {{ entry?: string, repo?: string, paths?: string[] }} */ what) => LocalModelsService.Download(what), (a) => did(`${a.job?.title || 'The download'} is on its way.`)),
    check: act('Check the files', (/** @type {string} */ model) => LocalModelsService.Check({ model }), quiet),
    remove: act('Delete the model', (/** @type {string} */ model) => LocalModelsService.Delete({ model }), (a) => did(a.said), { confirm: (model) => ({ title: `Delete ${model}?`, text: 'It leaves memory and its files are deleted. You can download it again.', yes: 'Delete', danger: true }) }),
    install: act('Install the engine', () => LocalModelsService.Install({}), quiet),
    retry: act('Try the engine again', (/** @type {string} */ backend) => LocalModelsService.Retry({ backend }), (a) => did(a.said)),
    refresh: act('Read the catalog again', () => LocalModelsService.Refresh({}), (a) => did(a.said)),
    add: act('Add the server', (/** @type {Other} */ o) => ProviderService.Add({ spec: o.spec, title: o.title, baseUrl: o.address }), () => { looked(); return did('It is one of your providers now.') }),
  }
}

/** @param {import('../shell/registry.js').Visit} visit */
export function localPage(visit) {
  const tab = visit.param('tab', 'here')
  const now = live(() => LocalModelsService.WatchOverview({}), { name: 'The models on this computer' })
  const others = load(() => LocalModelsService.Servers({}), { name: 'The other model servers' })
  const do_ = actions(() => others.reload())
  return layout({
    sideLabel: 'Models', side: side(visit.page.id),
    head: pageHead({ title: 'On this computer', about: () => (now.value ? `${now.value.models.length} ${now.value.models.length === 1 ? 'model' : 'models'}, ${bytes(now.value.free)} free on the disk` : ''), actions: button({ title: 'Get a model', key: 'n', run: () => { tab.value = 'get' } }, { kind: 'go' }) }),
    main: tabs({ label: 'Parts of the page', value: tab, options: () => [
      { value: 'here', title: 'Models here', count: () => now.value?.models.length || null, view: () => show(now, (o) => here(o, others, do_, visit, () => { tab.value = 'get' }), { what: 'The models on this computer' }) },
      { value: 'get', title: 'Get a model', view: () => show(now, (o) => get(o, do_, () => { tab.value = 'here' }), { what: 'The models on this computer' }) },
      { value: 'engine', title: 'Engine and computer', view: () => show(now, (o) => engine(o, do_), { what: 'The engine' }) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }] }),
  })
}

/** Whether the model server is on its way up. Its process is there before it answers. @param {Overview} o */
const starting = (o) => o.jobs.some((j) => j.kind === 'serve' && j.state === 'running')
/** The best installed engine that failed to start. @param {Overview} o */
const broke = (o) => o.ladder.find((r) => r.failed && r.installed)

/** How the model server stands, with what can be done about it. @param {() => Overview} o @param {ReturnType<typeof actions>} do_ */
function serverBar(o, do_) {
  const state = () => {
    const now = o(), bad = broke(now)
    if (starting(now)) return ['run', 'The model server is starting']
    if (now.server?.running) return ['ok', `The model server runs, with ${now.loaded.length} of ${now.server.most} models in memory`]
    if (now.unready) return ['fail', now.unready]
    if (!now.engine && bad) return ['fail', `The engine ${bad.title} did not start. ${bad.failed}`]
    if (!now.engine) return ['off', 'No engine is installed yet. The first model you use installs one.']
    return ['off', now.enabled ? 'The model server is stopped. It starts by itself when a conversation needs it.' : 'The model server is stopped, and starts by hand alone.']
  }
  const rest = () => starting(o())
  const running = () => !!o().server?.running
  return h('div.serverbar', h('div.row.apart', st(() => /** @type {any} */ (state()[0]), () => state()[1]), h('div.row.acts',
    when(running, () => [button({ title: 'Stop the server', key: 's', run: () => { do_.control.run('down') } }, { action: do_.control, disabled: rest }), button({ title: 'Restart it', run: () => { do_.control.run('restart') } }, { action: do_.control, disabled: rest, kind: 'ghost' })]),
    when(() => !running() && !!o().engine, () => button({ title: 'Start the server', key: 's', run: () => { do_.control.run('up') } }, { action: do_.control, disabled: rest })),
    when(() => !running() && !o().engine && !!broke(o()), () => button({ title: 'Try it again', run: () => { do_.retry.run(broke(o())?.backend ?? '') } }, { action: do_.retry })),
    when(() => !running() && !o().engine, () => button({ title: 'Install the engine', key: 'i', run: () => { do_.install.run() } }, { action: do_.install, disabled: () => o().jobs.some((j) => j.kind === 'install' && j.state === 'running') })))),
  outcome(do_.control), outcome(do_.install), outcome(do_.retry))
}

/** The work that runs, waits or needs a look. One that is done shows its result in the list below it, and a check ends in a finding. @param {() => Overview} o */
function work(o) {
  const does = jobActions()
  const jobs = () => o().jobs.filter((j) => j.state !== 'done' || j.kind === 'check')
  return when(() => jobs().length > 0, () => h('div.jobs', { role: 'group', 'aria-label': 'Work in the background' }, eachJob(jobs, does)))
}
/** @param {() => import('./jobs.js').Job[]} jobs @param {ReturnType<typeof jobActions>} does */
const eachJob = (jobs, does) => each(jobs, (j) => j.id, (j) => jobCard(() => j.value, does))

/** @param {() => Overview} o @param {import('../link/load.js').Source<import('../gen/plugins_llamacpp.js').ServersResponse>} others @param {ReturnType<typeof actions>} do_ @param {import('../shell/registry.js').Visit} visit @param {() => void} get */
function here(o, others, do_, visit, get) {
  const inMemory = (/** @type {Model} */ m) => o().loaded.find((l) => l.id === m.id)
  const things = () => /** @type {Thing[]} */ ([...[...o().models].sort((a, b) => Number(!!inMemory(b)) - Number(!!inMemory(a))).map((model) => ({ key: model.id, model })), ...(others.value?.servers ?? []).map((other) => ({ key: `at ${other.address}`, other }))])
  const via = async (/** @type {typeof do_.load | typeof do_.unload} */ action, /** @type {string} */ model) => {
    // A model is loaded only once it is out of memory, and the other way round, or the server takes one for the other.
    for (const other of [do_.load, do_.unload]) while (other !== action && other.running) await other.running
    const provider = await do_.find.of(model)
    if (provider) action.run(provider, model)
  }
  /** @param {Thing} t @returns {Command[]} */
  const commands = (t) => {
    if (t.other) return t.other.provider ? [] : [{ title: 'Add it to the providers', run: () => { do_.add.run(/** @type {Other} */ (t.other)) } }]
    const m = /** @type {Model} */ (t.model), loaded = inMemory(m), fit = !m.problem && m.reach > 0, first = o().primary === m.id
    return [
      ...(fit && !(loaded && first) ? [{ title: loaded ? 'Use it for new conversations' : 'Start and use it', key: 'u', run: () => { loaded ? do_.choose.run(m.id) : do_.use.run(m.id) } }] : []),
      ...(loaded ? [{ title: 'Unload it', key: 'x', run: () => { via(do_.unload, m.id) } }] : fit && o().server?.running ? [{ title: 'Load it', key: 'l', run: () => { via(do_.load, m.id) } }] : []),
      ...(!loaded && !first && !m.problem ? [{ title: 'Only make it the default', run: () => { do_.choose.run(m.id) } }] : []),
      { title: 'Check its files', run: () => { do_.check.run(m.id) } }, { title: 'Delete', key: 'Delete', danger: true, run: () => { do_.remove.run(m.id) } }]
  }
  /** @param {Model} m @returns {[any, string]} */
  const state = (m) => {
    const l = inMemory(m)
    return l ? (l.status === 'loading' ? ['run', `loading ${l.percent}%`] : ['ok', 'in memory']) : m.problem ? ['fail', 'cannot run'] : m.reach === 0 ? ['fail', 'will not fit'] : ['off', 'downloaded']
  }
  return h('div.fill', serverBar(o, do_), work(o), browse({
    label: 'Models on this computer', items: things, key: (t) => t.key, chosen: visit.item, focus: true, commands,
    row: (t) => [h('b.clip', () => t().model?.name || t().model?.id || t().other?.title || t().other?.kind), () => { const m = t().model; if (m) return st(...state(m)); return st(t().other?.provider ? 'ok' : 'on', t().other?.provider ? 'a provider' : 'found') },
      h('span.muted.clip', () => { const m = t().model; return m ? [m.quant, bytes(m.size)].filter(Boolean).join(', ') : t().other?.address }), () => (t().model && o().primary === t().model?.id ? tag('default', { ice: true }) : null)],
    detail: (t) => (untrack(t).other ? otherDetail(() => /** @type {Other} */ (t().other), () => commands(t()), do_) : modelDetail(() => /** @type {Model} */ (t().model), () => { const m = t().model; return m ? inMemory(m) : undefined }, () => commands(t()), do_)),
    empty: () => empty('No models here yet', 'Get one that fits this computer. It needs no account, and nothing you write leaves the computer.', button({ title: 'Choose a model', run: get }, { focus: true })),
  }))
}

/** @param {() => Model} m @param {() => Loaded | undefined} l @param {() => Command[]} commands @param {ReturnType<typeof actions>} do_ */
const modelDetail = (m, l, commands, do_) => h('div.scroll', h('div.dh', h('h2', () => m().name || m().id), h('p.help', () => [m().architecture, m().quant, m().entry].filter(Boolean).join(', '))),
  () => (m().problem ? h('div.pad', note('need', m().problem)) : m().reach === 0 ? h('div.pad', note('need', h('strong', 'It does not fit in the memory of this computer. '), 'A smaller build of it may: look for one under "Get a model".')) : null),
  h('div.pad', commandButtons(commands, { go: true })),
  outcome(do_.find.list), () => (do_.find.none.value ? h('p.outcome.bad', { role: 'alert' }, st('fail', 'Failed', { bare: true }), h('span', do_.find.none.value)) : null),
  outcome(do_.use), outcome(do_.load), outcome(do_.unload), outcome(do_.choose), outcome(do_.check), outcome(do_.remove),
  h('div.pad', kv(() => {
    const now = l()
    return [['Size', bytes(m().size)], ['It can', ['write text', m().tools ? 'call tools' : '', m().thinks ? 'reason' : '', m().sees ? 'read images' : ''].filter(Boolean).join(', ')], ['Longest context here', m().reach ? `${number(m().reach)} tokens` : ''], ['Made for', m().trained ? `${number(m().trained)} tokens` : ''],
      ['Memory', now ? `${bytes(now.memory)}${now.of ? `, ${now.layers} of ${now.of} layers on the GPU` : ''}` : ''], ['Slower', now?.spilled ? 'Part of it is in system memory, which is slower' : ''], ['Context now', now ? `${number(now.granted || now.window)} tokens${now.reason ? `. ${now.reason}` : ''}` : ''],
      ['Loading', now?.status === 'loading' ? now.stage : ''], ['Last used', now?.usedUnix ? ago(unix(now.usedUnix)) : ''], ['File', m().path]]
  })))

/** @param {() => Other} o @param {() => Command[]} commands @param {ReturnType<typeof actions>} do_ */
const otherDetail = (o, commands, do_) => h('div.scroll', h('div.dh', h('h2', () => o().title || o().kind), h('p.help', () => `A model server on this computer that icebath does not run, at ${o().address}`)), h('div.pad', commandButtons(commands, { go: true })), outcome(do_.add),
  h('div.pad', kv(() => [['It serves', o().keyed ? 'It needs a key, so its models cannot be listed. Add it with "Connect a provider".' : o().models.join(', ') || 'no model'], ['In memory', o().loaded.join(', ')], ['Provider', o().provider]])))

/** How a model fits, as a mark. @param {{ fits: boolean, spilled?: boolean }} f @returns {any} */
const fitMark = (f) => (!f.fits ? 'fail' : f.spilled ? 'warn' : 'ok')

/** @param {() => Overview} o @param {ReturnType<typeof actions>} do_ @param {() => void} home */
function get(o, do_, home) {
  const query = signal('')
  const words = settled(() => query.value.trim(), 350)
  const list = live(() => LocalModelsService.WatchCatalog({}), { name: 'The catalog of models' })
  // The catalog is what the server knows already. What is typed is looked for on the model hub too.
  const found = load(() => ((words.value ?? '').length > 1 ? LocalModelsService.Search({ words: words.value }) : null), { name: 'The search on the model hub' })
  const mine = computed(() => { const all = (query.value.trim().toLowerCase().split(/\s+/)).filter(Boolean); return (list.value?.fits ?? []).filter((f) => all.every((w) => `${f.name} ${f.id} ${f.description}`.toLowerCase().includes(w))).sort((a, b) => Number(b.recommended) - Number(a.recommended) || Number(b.fits) - Number(a.fits)) })
  /** @type {HTMLElement} */
  let el
  const fetching = (/** @type {Fit} */ f) => o().jobs.some((j) => j.state === 'running' && j.kind === 'download' && (j.title.includes(f.name) || j.title.includes(f.id)))
  return h('div.scroll', { ref: (/** @type {any} */ x) => { el = x } },
    h('div.set-h', search({ value: query, label: 'Search models to download', placeholder: 'Search the catalog and the model hub', focus: true, ondown: () => intoList(el.querySelector('.grid')) }), h('span.grow'), h('span.muted.num.count', () => `${bytes(o().free)} free`), button({ title: 'Read the catalog again', run: () => { do_.refresh.run() } }, { kind: 'ghost', action: do_.refresh })),
    outcome(do_.refresh), outcome(do_.download), outcome(do_.use), work(o),
    show(list, () => table({
      label: 'Models to download', items: () => mine.value, key: (f) => f.id, open: (f) => fitSheet(f, o, do_, home),
      columns: [
        { title: 'Model', class: 'name', cell: (f) => [h('span.clip.cell', () => f().name), () => (f().recommended ? [' ', tag('recommended', { ice: true })] : null)] },
        { title: 'On this computer', width: '170px', cell: (f) => () => (f().downloaded ? st('done', 'downloaded') : fetching(f()) ? st('run', 'downloading') : st(fitMark(f()), !f().fits ? 'will not fit' : f().spilled ? 'fits, slower' : 'fits')) },
        { title: 'Download', right: true, width: '100px', cell: (f) => () => bytes(f().size) },
        { title: 'Context', right: true, wide: true, width: '90px', cell: (f) => () => (f().fits && f().window ? short(f().window) : '') },
        { title: 'Speed', right: true, wide: true, width: '110px', cell: (f) => () => (f().fits && f().speed ? `${number(f().speed, { maximumFractionDigits: 0 })} a second` : '') },
        { title: 'About', class: 'desc', wide: true, cell: (f) => h('span.clip.cell', () => (f().fits ? f().description : f().why)) },
      ],
      empty: () => (untrack(() => query.value) ? h('p.help.pad', 'Nothing in the catalog has that in it.') : empty('The catalog is empty', 'The server reads it from the model hub.', button({ title: 'Read it now', run: () => { do_.refresh.run() } }, { action: do_.refresh }))),
    }), { what: 'The catalog', loading: () => h('div.pad', st('run', 'Reading which models this computer can run'), h('p.help', 'The first time takes a few minutes, because the server asks the model hub about each of them.')) }),
    when(() => (words.value ?? '').length > 1, () => [h('div.pad', label('On the model hub')), show(found, (r) => table({
      label: 'Models on the hub', items: () => r().repos, key: (x) => x.id, open: (x) => repoSheet(x.id, do_, home),
      columns: [
        { title: 'Repository', class: 'name', cell: (x) => () => x().id }, { title: 'Downloads', right: true, width: '110px', cell: (x) => () => short(x().downloads) }, { title: 'Likes', right: true, wide: true, width: '90px', cell: (x) => () => short(x().likes) },
        { title: 'Changed', wide: true, width: '140px', cell: (x) => () => ago(unix(x().updatedUnix)) }, { title: '', width: '160px', cell: (x) => () => (x().gated ? st('warn', 'needs its terms accepted') : null) }],
      empty: () => h('p.help.pad', 'The model hub has nothing with that in it.'),
    }), { what: 'The model hub' })]))
}

/** A model of the catalog and how it fits. @param {Fit} f @param {() => Overview} o @param {ReturnType<typeof actions>} do_ @param {() => void} home */
function fitSheet(f, o, do_, home) {
  dialog(f.name, (close) => {
    const license = load(() => LocalModelsService.License({ repo: f.repo }), { name: 'The license' })
    const run = async (/** @type {Promise<import('../link/outcome.js').Outcome>} */ work_) => { if ((await work_).tone !== 'bad') { close(); home() } }
    return h('div.confirm', f.fits ? st(fitMark(f), f.why || 'It fits this computer') : note('need', h('strong', 'It will not fit in memory. '), f.why), f.recommended && f.reason ? h('p.prose', f.reason) : null, h('p.help', f.description),
      kv(() => [['Download', `${bytes(f.size)}${f.quant ? `, ${f.quant}` : ''}`], ['Free on the disk', bytes(o().free)], ['Starts with', f.fits && f.window ? `${number(f.window)} tokens of context` : ''], ['Speed', f.fits && f.speed ? `about ${number(f.speed, { maximumFractionDigits: 0 })} tokens a second` : ''], ['Reads images', f.sees ? 'yes' : ''], ['From', f.repo],
        ['License', license.value ? license.value.license || 'not stated' : license.error ? 'could not be read' : 'reading'], ['Needs an engine from', f.needs]]),
      f.size > o().free && !f.downloaded ? note('warn', 'The disk does not have the room for it.') : null,
      h('div.row.acts', f.downloaded ? button({ title: 'Start and use it', run: () => { run(do_.use.run(f.downloaded)) } }, { kind: 'go', focus: true, action: do_.use }) : f.fits ? [
        button({ title: 'Download it', run: () => { run(do_.download.run({ entry: f.id })) } }, { kind: 'go', focus: true, action: do_.download }), button({ title: 'Download, start and use it', run: () => { run(do_.use.run(f.id)) } }, { action: do_.use })] : null,
      button({ title: 'Other builds of it', run: () => { close(); repoSheet(f.repo, do_, home) } }, { kind: 'ghost', focus: !f.fits && !f.downloaded })), outcome(do_.download), outcome(do_.use))
  }, { wide: true })
}

/** The builds of a repository, each with how it fits. @param {string} repo @param {ReturnType<typeof actions>} do_ @param {() => void} home */
function repoSheet(repo, do_, home) {
  dialog(repo, (close) => {
    const files = load(() => LocalModelsService.Files({ repo }), { name: 'The builds' })
    const get_ = async (/** @type {string[]} */ paths) => { if ((await do_.download.run({ repo, paths })).tone !== 'bad') { close(); home() } }
    return h('div.confirm', show(files, (now) => [h('p.help', () => (now().license ? `License: ${now().license}` : 'It states no license.')), table({
      label: 'Builds', items: () => now().builds, key: (b) => b.paths.join(' ') || b.quant, open: (b) => { if (b.fits) get_(b.paths) },
      columns: [{ title: 'Build', class: 'name', width: '140px', cell: (b) => () => b().quant || b().paths[0] }, { title: 'Size', right: true, width: '100px', cell: (b) => () => bytes(b().size) }, { title: 'On this computer', cell: (b) => () => st(fitMark(b()), b().fit || (b().fits ? 'fits' : 'will not fit')) },
        { title: '', right: true, width: '110px', cell: (b) => () => (b().fits ? button({ title: 'Download', run: () => { get_(b().paths) } }, { small: true, kind: 'ghost', class: 'inline', action: do_.download }) : null) }],
      empty: () => empty('No build that can run', 'The repository has no model file the engine reads.'),
    })], { what: 'The builds' }), outcome(do_.download))
  }, { wide: true })
}

/** @param {() => Overview} o @param {ReturnType<typeof actions>} do_ */
function engine(o, do_) {
  const does = jobActions()
  const gpuFree = (/** @type {import('../gen/plugins_llamacpp.js').Gpu} */ g) => (g.memory ? 1 - g.free / g.memory : 0)
  return h('div.scroll.pad.stack.wide-stack', serverBar(o, do_), when(() => o().jobs.some((j) => j.state !== 'done'), () => h('div.jobs', eachJob(() => o().jobs.filter((j) => j.state !== 'done'), does))),
    label('The server'), kv(() => { const s = o().server; return [['Engine', [o().engine, o().engineVersion].filter(Boolean).join(' ') || 'none installed'], ['Chosen', o().choice], ['Running since', s?.running && s.sinceUnix ? `${span(Date.now() - s.sinceUnix * 1000)} ago` : ''], ['Address', s?.running ? s.address : ''], ['Process', s?.running ? String(s.pid) : ''], ['Restarts today', s?.restarts ? String(s.restarts) : ''], ['Its log', s?.log]] }),
    label('This computer'),
    h('div.acct.alone', h('div.lim', h('span', 'Memory'), meter(() => [o().memoryTotal ? 1 - o().memoryAvailable / o().memoryTotal : 0], 'Memory in use', { small: true }), h('span.num', () => `${bytes(o().memoryAvailable)} free of ${bytes(o().memoryTotal)}`)),
      () => o().gpus.map((g) => h('div.lim', h('span.clip', { title: g.name }, g.name), g.shared ? h('span', 'shares the memory of the computer') : meter(() => [gpuFree(g)], `${g.name} memory in use`, { small: true }), h('span.num', g.shared ? '' : `${bytes(g.free)} free of ${bytes(g.memory)}`)))),
    kv(() => [['Models may use', [o().budgetGpu ? `${bytes(o().budgetGpu)} of ${o().unified ? 'the shared memory' : 'GPU memory'}` : '', o().budgetRam && !o().unified ? `${bytes(o().budgetRam)} of system memory` : ''].filter(Boolean).join(' and ')], ['Battery', o().battery?.present ? `${o().battery?.percent}%${o().battery?.draining ? ', not charging' : ''}` : ''], ['Processor has', o().cpu.join(', ')], ['Models folder', o().folder], ['It holds', `${bytes(o().folderSize)}, with ${bytes(o().free)} free on the disk`]]),
    label('Engines, the best one first'),
    () => h('div.ladder', o().ladder.map((r) => h('div.rung', { class: r.out ? 'out' : '' }, h('div.row.apart', h('span.row', h('b', r.title), r.failed ? st('fail', 'failed to start') : r.installed ? st('ok', `installed, ${r.installed}`) : r.out ? st('off', 'cannot run here') : st('off', 'can run here')), r.failed ? button({ title: `Try ${r.title} again`, run: () => { do_.retry.run(r.backend) } }, { small: true, action: do_.retry }) : null), h('p.help', [r.failed, r.why || r.about].filter(Boolean).join(' ')))))
  )
}
