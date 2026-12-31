// Health: what the checks of the server found and what its status report says, as one list of what needs the person, with the repairs the
// server offers. Beside it stand the whole report, the server process, and the reports a person shares with support.

import { each, h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { DoctorService, Reach, Status } from '../gen/doctor.js'
import { Depth, Mark as Told, StatusService } from '../gen/status.js'
import { act, task } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { search, segments } from '../ui/fields.js'
import { number, span } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, code, empty, facts, iconButton, inline, meter, note, outcome, show, st } from '../ui/parts.js'
import { frame, reveal, sheet, since, terminalWay, views } from './common.js'
import { processPart } from './process.js'
import { supportPart } from './support.js'

/** @typedef {import('../gen/doctor.js').Finding} Finding */
/** @typedef {import('../gen/doctor.js').Check} Check */
/** @typedef {import('../gen/doctor.js').Result} Result */
/** @typedef {import('../gen/status.js').Row} Row */
/** @typedef {import('./common.js').Mark} Mark */
/** @typedef {{ only?: string[], online?: boolean, live?: boolean, repair?: boolean, finding?: string }} Ask */
/** @typedef {{ key: string, kind: string, mark: Mark, word: string, text: string, detail: string, fix: string, about: string, check?: Check, finding?: Finding, took?: number, notes?: string[] }} Entry */

export const HEALTH = ['doctor', 'status', 'debug', 'diagnostics']

/** @type {Record<string, [Mark, string]>} */
const found = {
  [Status.GOOD]: ['ok', 'in order'], [Status.NOTE]: ['on', 'a note'], [Status.WARN]: ['warn', 'needs attention'], [Status.FAIL]: ['fail', 'does not work'], [Status.UNSPECIFIED]: ['off', 'not said'],
}
/** @type {Record<string, Mark>} */
const told = { [Told.GOOD]: 'ok', [Told.OFF]: 'off', [Told.WARN]: 'warn', [Told.BAD]: 'fail', [Told.UNSPECIFIED]: '' }

/** What the checks found, for the number beside the page. The page fills it. @type {import('../core/signal.js').Signal<number>} */
const failing = signal(0)
export const healthCount = () => (failing.value ? { n: failing.value, need: true } : null)

/** @param {import('../shell/registry.js').Visit} visit */
export function healthPage(visit) {
  /** @type {import('../core/signal.js').Signal<Map<string, Result>>} */
  const results = signal(new Map())
  const planned = signal(0), done = signal(0), last = signal(''), deep = signal(false)
  /** @type {import('../core/signal.js').Signal<Date | null>} */
  const ran = signal(/** @type {any} */ (null))
  /** @type {import('../gen/doctor.js').Repair[]} */
  let repairs = []

  const plan = load(() => DoctorService.Checks({ live: true }), { name: 'The list of checks' })
  const report = load(() => StatusService.Report({ depth: deep.value ? Depth.DEEP : Depth.FULL }), { name: 'The status report' })

  const run = task('Check the installation', (/** @type {Ask} */ o) => {
    repairs = []
    planned.value = done.value = 0
    return DoctorService.Run({ only: o.only ?? [], live: !!o.live, offline: !o.online, repair: !!o.repair, finding: o.finding ?? '' })
  }, {
    confirm: (o) => (o.live && !o.only ? { title: 'Run the live checks?', text: 'They send real requests to your providers and services, which may cost money and take a while.', yes: 'Run them' }
      : o.finding ? { title: 'Let icebath fix this?', text: fixText(byRef(o.finding)), yes: 'Fix it', danger: true }
        : o.repair ? { title: `Fix ${repairable.value.length === 1 ? 'the problem' : `all ${repairable.value.length} problems`} icebath can fix?`, yes: 'Fix them', danger: true, body: () => h('ul.sys-plain', repairable.value.map((e) => h('li', h('b', e.text), h('span', e.fix)))) } : null),
    outcome: (m) => {
      if (m.plan) planned.value = m.plan.checks.length
      if (m.result) {
        const { check } = m.result
        if (check) { results.value = new Map(results.peek()).set(check.name, m.result); last.value = check.title }
        done.value++
        repairs.push(...m.result.repairs)
      }
      if (!m.summary) return null
      ran.value = new Date()
      const bad = repairs.filter((r) => r.error), good = repairs.filter((r) => !r.error).map((r) => r.said)
      if (bad.length) return (good.length ? partly : failed)(bad.map((r) => r.error).join('\n'), { detail: good })
      return did(good.join('\n'))
    },
  })

  const entries = computed(() => listOf(results.value, plan.value?.checks ?? [], plan.value?.areas ?? [], report.value?.sections ?? []))
  const repairable = computed(() => entries.value.filter((e) => e.kind === 'attention' && e.finding?.repairable))
  const byRef = (/** @type {string} */ ref) => entries.peek().find((e) => e.finding?.ref === ref)
  effect(() => { failing.value = ran.value ? entries.value.filter((e) => e.kind === 'attention' && e.mark === 'fail').length : 0 })

  const dismiss = act('Set the finding aside', (/** @type {Finding} */ f) => DoctorService.Dismiss({ ref: f.ref, restore: f.dismissed }), (_, f) => { run.run({ only: [f.ref.slice(0, f.ref.lastIndexOf('/'))], online: true }); return did() })

  // The checks that stay on the server's computer run as the page opens, and again for another profile or another server.
  effect(() => {
    if (!here.epoch.value || !here.profile.value) return
    untrack(async () => {
      if (run.running) { run.stop(); await run.running }
      results.value = new Map()
      ran.value = null
      run.run({})
    })
  })

  const picked = visit.param('show', 'attention'), query = signal('')
  const kinds = () => /** @type {[string, string][]} */ ([['attention', 'Needs attention'], ['order', 'In order'], ['aside', 'Set aside'], ['open', 'Not checked'], ['all', 'All']])
  const of = (/** @type {string} */ kind) => entries.value.filter((e) => (kind === 'all' ? e.check : e.kind === kind))
  // Nothing shows before the first run is over, so what does not work never moves in above the row the person stands on.
  const known = () => !!ran.value && (report.value !== undefined || report.state === 'broken')
  const shown = computed(() => { if (!known()) return []; const q = query.value.trim().toLowerCase(); return of(picked.value).filter((e) => !q || `${e.text} ${e.about} ${e.detail} ${e.fix} ${e.check?.name ?? ''}`.toLowerCase().includes(q)) })
  /** @type {HTMLElement} */
  let list

  const commands = (/** @type {Entry} */ e) => {
    const { check, finding } = e
    return [
      ...(finding?.repairable && !finding.dismissed ? [{ title: 'Fix it', key: 'p', run: () => { run.run({ finding: finding.ref, online: true }) } }] : []),
      ...(check ? [{ title: 'Check this again', key: 'c', run: () => { run.run({ only: [check.name], online: true, live: check.reach === Reach.LIVE }) } }] : []),
      ...(finding && finding.status !== Status.GOOD ? [{ title: finding.dismissed ? 'Bring it back' : 'Set it aside', key: 'd', run: () => { dismiss.run(finding) } }] : []),
    ]
  }

  const checks = () => [
    verdict({ run, entries, planned, done, last, ran }),
    h('div.set-h', segments({ label: 'Which findings', value: picked, options: () => kinds().map(([value, title]) => ({ value, title, count: () => (value === 'all' ? null : of(value).length || null), bad: value === 'attention' })) }),
      h('span.grow'), search({ value: query, label: 'Filter the findings', ondown: () => /** @type {HTMLElement | null} */ (list?.querySelector('[data-row]'))?.focus() })),
    outcome(run), outcome(dismiss), terminalWay([run]),
    trouble(plan, 'The list of checks'), trouble(report, 'The status report'),
    h('div.sys-fill', { ref: (/** @type {any} */ el) => { list = el } }, browse({
      label: 'Findings', items: () => shown.value, key: (e) => e.key, chosen: visit.item, focus: true, commands, need: (e) => e.mark === 'fail',
      row: (e) => [h('b.sys-two', () => e().text), st(() => e().mark, () => e().word), h('span.muted.clip', () => e().about)],
      detail: (e) => h('div.scroll',
        h('div.dh', st(() => e().mark, () => e().word), h('h2', () => e().text), h('p.help', () => e().about)),
        commandButtons(() => commands(e()), { go: true }),
        when(() => !!e().detail || !!e().notes?.length, () => part('What was found', h('p.prose.pre', () => inline(e().detail)), each(() => e().notes ?? [], (_, i) => i, (n) => h('p.prose', () => inline(reveal(n.value)))))),
        when(() => !!e().fix, () => part(() => (e().finding?.repairable ? 'What fixes it, and icebath can do it' : 'What to do about it'), h('p.prose.pre', () => inline(e().fix)))),
        when(() => !!e().check, () => part('The check', facts([
          ['Name', h('code', () => e().check?.name ?? '')], ['Reaches', () => ({ [Reach.LOCAL]: 'the server\'s computer alone', [Reach.ONLINE]: 'the network', [Reach.LIVE]: 'your providers, with real requests' })[/** @type {string} */ (e().check?.reach)] ?? 'not said'],
          ['Ran in', () => (e().check?.client ? 'this browser' : 'the server')], ['Took', () => (e().took === undefined ? 'It has not run' : span(e().took ?? 0))]])))),
      empty: () => when(() => !known(), () => h('div.empty', h('h3', st('run', 'Checking'))), () => (query.value ? empty('No finding has these words', null, button({ title: 'Show all of them', run: () => { query.value = '' } }))
        : picked.value === 'attention' ? empty('Nothing needs you', `${number(of('order').length)} checks of the server's computer are in order. The checks that use the network run when you ask for them.`, button({ title: 'Check the network too', run: () => { run.run({ online: true }) } }), button({ title: 'Show what is in order', run: () => { picked.value = 'order' } }, { kind: 'ghost' }))
          : picked.value === 'aside' ? empty('Nothing is set aside', 'A finding you set aside no longer counts. It stays here until you bring it back.', button({ title: 'Show what needs attention', run: () => { picked.value = 'attention' } }))
            : empty('Nothing here', null, button({ title: 'Check again', run: () => { run.run({ online: true }) } })))),
    }))]

  return frame({
    title: 'Health',
    actions: [
      when(() => run.pending.value, () => button({ title: 'Stop', key: 'x', run: () => run.stop() })),
      when(() => repairable.value.length > 1, () => button({ title: 'Fix everything it can', key: 'P', run: () => { run.run({ repair: true, online: true }) } }, { small: true })),
      button({ title: 'Live checks', key: 'l', run: () => { run.run({ online: true, live: true }) } }, { small: true, action: run }),
      button({ title: 'Check with the network', key: 'o', run: () => { run.run({ online: true }) } }, { small: true, action: run }),
      iconButton('more', 'More checks', (e) => menu(/** @type {Element} */ (e.currentTarget), () => [{ title: 'Check with the network', run: () => { run.run({ online: true }) } }, { title: 'Live checks', run: () => { run.run({ online: true, live: true }) } }, { title: 'Fix everything it can', when: () => repairable.value.length > 1, run: () => { run.run({ repair: true, online: true }) } }]), { class: 'sys-more' }),
      button({ title: 'Check again', key: 'r', run: () => { report.reload(); run.run({}) } }, { kind: 'go', action: run }),
    ],
    main: views('Health', visit, () => [
      { value: 'checks', title: 'Checks', view: checks },
      { value: 'report', title: 'This installation', view: () => reportPart(report, deep) },
      { value: 'process', title: 'Server process', view: processPart },
      { value: 'support', title: 'Share a report', view: supportPart },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ]),
  })
}

/** @param {import('./common.js').Child} title @param {...import('./common.js').Child} children */
export const part = (title, ...children) => h('section.sys-part', h('h3', title), children)

/** Why something the list is made of is missing. @param {import('../link/load.js').Source<any>} source @param {string} what */
const trouble = (source, what) => when(() => source.state === 'broken', () => note('warn', `${what} could not be read. `, () => source.error?.message ?? '', ' ', h('button.link', { type: 'button', onclick: () => source.reload() }, 'Try again')))

/** What a repair does, before it is made. @param {Entry | undefined} e */
const fixText = (e) => (e ? [e.text + (/[.!?]$/.test(e.text) ? '' : '.'), e.fix].filter(Boolean).join('\n\n') : '')

/**
 * Every finding, and every line of the status report that says something is wrong.
 * @param {Map<string, Result>} results @param {Check[]} checks @param {import('../gen/doctor.js').Area[]} areas @param {import('../gen/status.js').Section[]} sections
 * @returns {Entry[]}
 */
function listOf(results, checks, areas, sections) {
  const area = (/** @type {Check} */ c) => areas.find((a) => a.id === c.area)?.title ?? c.area
  const order = new Map(checks.map((c, i) => [c.name, i]))
  /** @type {Entry[]} */
  const out = []
  for (const r of [...results.values()].sort((a, b) => (order.get(a.check?.name ?? '') ?? 1e6) - (order.get(b.check?.name ?? '') ?? 1e6))) {
    const { check } = r
    if (!check) continue
    r.findings.forEach((f, i) => {
      const [mark, word] = found[f.status] ?? found[Status.UNSPECIFIED]
      const wrong = f.status === Status.WARN || f.status === Status.FAIL
      out.push({ key: f.ref || `${check.name}/${i}`, kind: f.dismissed ? 'aside' : wrong ? 'attention' : 'order', mark: f.dismissed ? 'off' : mark, word: f.dismissed ? 'set aside' : word,
        text: reveal(f.text), detail: reveal(f.detail), fix: reveal(f.fix), about: [area(check), check.title].filter(Boolean).join(', '), check, finding: f, took: r.took })
    })
  }
  for (const c of checks) if (!results.has(c.name)) out.push({ key: `check ${c.name}`, kind: 'open', mark: 'off', word: 'not checked', text: c.title, detail: '', fix: '', about: area(c), check: c })
  const walk = (/** @type {Row[]} */ rows, /** @type {string} */ trail) => {
    for (const row of rows) {
      if (row.mark === Told.WARN || row.mark === Told.BAD) out.push({ key: `status ${trail} ${row.label}`, kind: 'attention', mark: told[row.mark], word: row.mark === Told.BAD ? 'does not work' : 'needs attention', text: `${row.label}: ${reveal(row.value)}`, detail: '', fix: '', about: trail, notes: row.notes })
      walk(row.rows, `${trail}, ${row.label}`)
    }
  }
  for (const s of sections) walk(s.rows, s.title)
  // What does not work comes before what only needs attention.
  const rank = (/** @type {Entry} */ e) => (e.mark === 'fail' ? 0 : e.mark === 'warn' ? 1 : 2)
  const seen = new Set()
  return out.filter((e) => !seen.has(e.key) && seen.add(e.key)).map((e, i) => ({ e, i })).sort((a, b) => rank(a.e) - rank(b.e) || a.i - b.i).map(({ e }) => e)
}

/** The first line of the page: how it stands, in one sentence.
 * @param {{ run: import('../link/act.js').Action<any, any>, entries: { readonly value: Entry[] }, planned: { value: number }, done: { value: number }, last: { value: string }, ran: { value: Date | null } }} o */
function verdict({ run, entries, planned, done, last, ran }) {
  const n = (/** @type {string} */ kind) => entries.value.filter((e) => e.kind === kind).length
  const bad = () => entries.value.filter((e) => e.kind === 'attention' && e.mark === 'fail').length
  return h('div.sys-verdict', { role: 'status' },
    h('i.cut', { class: () => (run.pending.value ? 'work' : n('attention') ? (bad() ? '' : 'warn') : 'ice') }),
    h('div.grow', h('strong', () => (!ran.value ? 'Checking this installation' : bad() ? `${number(bad())} ${bad() === 1 ? 'thing does' : 'things do'} not work` : n('attention') ? `${number(n('attention'))} ${n('attention') === 1 ? 'thing needs' : 'things need'} attention` : 'Everything that was checked is in order')),
      h('p.help', () => (run.pending.value ? (planned.value ? `${done.value} of ${planned.value}${last.value ? `, ${last.value}` : ''}` : 'Asking the server what there is to check')
        : [bad() && n('attention') > bad() ? `${number(n('attention') - bad())} more need attention` : '', `${number(n('order'))} in order`, n('aside') ? `${number(n('aside'))} set aside` : '', n('open') ? `${number(n('open'))} not checked` : ''].filter(Boolean).join(', ')))),
    when(() => run.pending.value, () => h('div.sys-far', meter(() => [planned.value ? done.value / planned.value : 0], 'How many checks ran', { small: true })), () => h('span.muted', 'Checked ', since(() => ran.value, 'not yet'))))
}

/** The whole status report. @param {import('../link/load.js').Source<import('../gen/status.js').ReportResponse>} report @param {import('../core/signal.js').Signal<boolean>} deep */
function reportPart(report, deep) {
  const query = signal('')
  const dump = act('Make the text of the report', (/** @type {boolean} */ keys) => StatusService.Dump({ keys }), (a) => { textDialog(a.text); return did() }, {
    confirm: (keys) => (keys ? { title: 'Show the ends of keys?', text: 'The text then has the first and last four characters of your keys and tokens, so a person can tell which one is in use. Anyone you give the text to sees them too.', yes: 'Show them' } : null) })
  const fits = (/** @type {Row} */ r) => { const q = query.value.trim().toLowerCase(); return !q || `${r.label} ${r.value} ${r.notes.join(' ')}`.toLowerCase().includes(q) || r.rows.some(fits) }
  /** @param {() => Row} r @param {boolean} [inside] @returns {any} */
  const line = (r, inside) => h('div.sys-line', { class: inside ? 'sys-inner' : '' }, h('span.k', () => r().label), h('div.v', () => (told[r().mark] ? st(told[r().mark], reveal(r().value) || (r().mark === Told.OFF ? 'off' : r().mark === Told.GOOD ? 'in order' : 'needs attention')) : h('span', reveal(r().value))), each(() => r().notes, (_, i) => i, (n) => h('p.help', () => inline(reveal(n.value)))),
    each(() => r().rows.filter(fits), (x, i) => `${x.label} ${i}`, (x) => line(() => x.value, true))))
  return [h('div.set-h', search({ value: query, label: 'Find in the report' }), h('span.grow'),
    button({ title: 'Copy with key ends', run: () => { dump.run(true) } }, { small: true, kind: 'ghost', action: dump }), button({ title: 'As text', key: 'y', run: () => { dump.run(false) } }, { small: true, action: dump }),
    button({ title: 'Verify keys and services', key: 'v', run: () => { deep.value = !deep.peek() } }, { small: true, label: () => (deep.value ? 'Without the network' : 'Verify keys and services') })),
  outcome(dump),
  sheet(show(report, (now) => [
    when(() => report.busy, () => h('p.pad', st('run', () => (deep.value ? 'Asking the providers and services' : 'Reading')))),
    when(() => !!now().left, () => note('warn', () => now().left)),
    h('div.sys-report', each(() => now().sections.filter((s) => s.rows.some(fits)), (s) => `${s.name} ${s.client}`, (s) => h('section', h('h2', () => s.value.title), each(() => s.value.rows.filter(fits), (r, i) => `${r.label} ${i}`, (r) => line(() => r.value))))),
    when(() => !now().sections.some((s) => s.rows.some(fits)), () => empty('Nothing in the report has these words', null, button({ title: 'Show all of it', run: () => { query.value = '' } }))),
    h('p.help.pad', 'Read ', since(() => now().read)),
  ], { what: 'The status report' }))]
}

/** @param {string} text */
const textDialog = (text) => dialog('The report as text', () => h('div.confirm', h('p.help', 'Keys and tokens are masked. Read it before you give it to someone.'), code(text, { label: 'The report as text', class: 'sys-tall' })), { wide: true })
