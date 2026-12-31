// Logs: the records of the server as they are written, filtered by the server, opened in full, and exported to a file. Telemetry, which is
// what leaves this server by itself, has its own part.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { enter } from '../core/rows.js'
import { useCommands } from '../core/keys.js'
import { LogsService } from '../gen/logs.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as nothing, partly } from '../link/outcome.js'
import { here } from '../link/here.js'
import { settingsForm } from '../settingsform/form.js'
import { openChat } from '../shell/nav.js'
import { saveFile } from '../ui/download.js'
import { choices, form, input, search, segments } from '../ui/fields.js'
import { bytes, moment, number } from '../ui/format.js'
import { dialog } from '../ui/overlay.js'
import { button, code, copyButton, empty, kv, note, outcome, show, st } from '../ui/parts.js'
import { check, frame, oneLine, reveal, since, views } from './common.js'
import { telemetryPart } from './telemetry.js'

/** @typedef {import('../gen/logs.js').Record} Entry */
/** @typedef {import('./common.js').Mark} Mark */
/** @typedef {{ n: number, r: Entry }} Row */

export const LOGS = ['logging', 'monitoring', 'langfuse']
/** How many records the page holds. The oldest go first. */
const MOST = 5000
/** How many it reads when it opens. */
const FIRST = 500

/** @type {Record<string, Mark>} */
const marks = { trace: 'off', debug: 'off', info: '', warn: 'warn', error: 'fail', fatal: 'fail', panic: 'fail' }

/** @param {import('../shell/registry.js').Visit} visit */
export const logsPage = (visit) => frame({
  title: 'Logs',
  main: views('Logs', visit, () => [
    { value: 'records', title: 'Records', view: () => recordsPart(visit) },
    { value: 'telemetry', title: 'Exports', view: telemetryPart },
    { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
  ]),
})

/** @param {import('../shell/registry.js').Visit} visit */
function recordsPart(visit) {
  const file = visit.item, level = visit.param('level'), component = visit.param('component'), session = visit.param('session'), from = visit.param('since'), words = visit.param('q')
  const files = load(() => LogsService.Files({}), { name: 'The list of logs', every: 60_000 })
  const typed = settled(() => words.value, 250), began = settled(() => from.value, 400)
  const filter = () => ({ level: level.value, component: component.value, session: session.value, since: began.value ?? '', search: typed.value ?? '' })
  const read = load(() => LogsService.Read({ file: file.value, filter: filter(), count: FIRST }), { name: 'The log' })
  let last = 0
  const rows = (/** @type {Entry[]} */ all) => all.map((r) => ({ n: ++last, r }))
  /** What was read, and what came since. A follow that no longer fits its log starts from another read. */
  const first = computed(() => rows(read.value?.records ?? []))
  const tail = live(() => {
    const at = read.value
    return at?.file ? LogsService.Follow({ file: at.file.name, filter: at.filter ?? {}, offsets: at.offsets, marks: at.marks }) : null
  }, {
    name: 'The end of the log', final: ['invalid_argument'],
    start: () => ({ rows: /** @type {Row[]} */ ([]), offsets: /** @type {number[]} */ ([]), marks: /** @type {string[]} */ ([]) }),
    take: (held, m) => ({ rows: m.records.length ? [...held.rows, ...rows(m.records)].slice(-MOST) : held.rows, offsets: m.offsets, marks: m.marks }),
    resume: (held) => ({ offsets: held.offsets, marks: held.marks }),
  })
  let again = 0
  effect(() => { if (tail.state === 'ended' && tail.error?.code === 'invalid_argument' && Date.now() - again > 5000) { again = Date.now(); untrack(() => read.reload()) } })
  const all = computed(() => { const old = first.value, now = tail.value?.rows ?? []; return now.length ? [...old, ...now].slice(-MOST) : old })

  /** @type {HTMLElement} */
  let box
  const atEnd = signal(true), unseen = signal(0), open = signal(0)
  let newest = 0
  const toEnd = () => { atEnd.value = true; unseen.value = 0; if (box) box.scrollTop = box.scrollHeight }
  // The page follows the end only while the person is there. Elsewhere what they read stays where it is, and the new records are counted.
  effect(() => {
    const now = all.value
    const top = now.at(-1)?.n ?? 0
    const fresh = now.filter((x) => x.n > newest).length
    const started = newest === 0
    newest = Math.max(newest, top)
    untrack(() => { if (atEnd.peek()) queueMicrotask(() => { if (box) box.scrollTop = box.scrollHeight }); else if (!started && fresh) unseen.value += fresh })
  })
  effect(() => { read.value; untrack(() => { atEnd.value = true; unseen.value = 0; open.value = 0 }) })
  // A page that comes back stands where it was: at the end when it followed it.
  effect(() => { if (visit.shown.value && untrack(() => atEnd.value)) queueMicrotask(() => { if (box) box.scrollTop = box.scrollHeight }) })

  const filtered = () => !!(level.value || component.value || session.value || from.value || words.value)
  const clear = () => { level.value = component.value = session.value = from.value = words.value = '' }
  const options = (/** @type {string} */ all_, /** @type {string[] | undefined} */ list, /** @type {string} */ now) => [{ value: '', title: all_ }, ...[...new Set([...(now ? [now] : []), ...(list ?? [])])].map((v) => ({ value: v, title: v }))]
  // What a filter chose stays in its list, so another can be picked without going back.
  /** @type {{ components: string[], sessions: string[], levels: string[], file: string }} */
  const known = { components: [], sessions: [], levels: [], file: '' }
  const seen = computed(() => {
    const now = read.value
    if (now) {
      if (known.file !== (now.file?.name ?? '')) Object.assign(known, { components: [], sessions: [], levels: [], file: now.file?.name ?? '' })
      for (const k of /** @type {const} */ (['components', 'sessions', 'levels'])) known[k] = [...new Set([...known[k], ...now[k]])]
      known.components.sort()
    }
    return { ...known }
  })
  const current = () => files.value?.files.find((f) => f.name === (file.value || read.value?.file?.name)) ?? read.value?.file
  useCommands(() => [
    { title: 'Go to the newest record', key: 'End', run: toEnd },
    { title: 'Export these records', key: 'e', run: () => exporting(read.peek(), file.value, filter) },
  ])

  /** @param {{ readonly value: Row, peek(): Row }} row */
  const record = (row) => {
    const { r, n } = row.peek()
    const lines = r.message || r.text
    return h('div.sys-log', { class: { open: () => open.value === n, [r.level || 'none']: true }, 'data-row': '', tabindex: -1, role: 'listitem',
      onclick: (/** @type {MouseEvent} */ e) => { if (!(/** @type {Element} */ (e.target)).closest('button,a,.sys-record') && !getSelection()?.toString()) open.value = open.peek() === n ? 0 : n },
      onkeydown: (/** @type {KeyboardEvent} */ e) => {
        if (e.target !== e.currentTarget) return
        if (e.key === 'Enter') { e.preventDefault(); open.value = open.peek() === n ? 0 : n }
        if (e.key === 'Escape' && open.peek() === n) { e.preventDefault(); open.value = 0 }
      } },
    h('div.l', h('time', { title: moment(r.time) }, r.time ? clockOf(r.time) : ''), h('span.lv', marks[r.level] ? st(/** @type {Mark} */ (marks[r.level]), r.level) : r.level), h('span.co', r.component), h('span.ms', oneLine(lines.split('\n')[0]), r.fields.length ? h('span.muted', '  ', r.fields.slice(0, 6).map((f) => `${f.name}=${oneLine(f.value)}`).join('  ')) : null)),
    when(() => open.value === n, () => h('div.sys-record',
      lines.includes('\n') || lines.length > 160 ? code(reveal(lines), { label: 'The whole message' }) : null,
      kv([['Time', r.time ? r.time.toISOString() : ''], ['Level', r.level], ['Component', r.component], ['Written at', r.caller], ['Session', r.session], ['Profile', r.profile], ...r.fields.map((f) => /** @type {[string, any]} */ ([f.name, h('span.pre', reveal(f.value))]))]),
      h('div.row.acts', copyButton(() => r.text || r.line), r.component ? button({ title: 'Only this component', run: () => { component.value = r.component } }, { small: true }) : null,
        r.session ? button({ title: 'Only this session', run: () => { session.value = r.session } }, { small: true }) : null, r.session ? button({ title: 'Open the conversation', run: () => { openChat({ session: r.session, profile: r.profile || here.profile.peek() }) } }, { small: true }) : null),
      h('details', h('summary', 'As it is in the file'), code(reveal(r.text || r.line), { label: 'The line in the file' })))))
  }

  return [
    h('div.set-h.sys-tools',
      choices({ label: 'Which log', value: { get value() { return file.value || (read.value?.file?.name ?? '') }, set value(v) { clear(); file.value = v } }, options: () => (files.value?.files ?? (read.value?.file ? [read.value.file] : [])).map((f) => ({ value: f.name, title: f.title || f.name, badge: f.size ? bytes(f.size) : 'empty', group: f.own ? 'icebath' : 'Features and programs' })) }),
      segments({ label: 'From which level', value: level, options: [{ value: '', title: 'All' }, { value: 'info', title: 'Info' }, { value: 'warn', title: 'Warnings' }, { value: 'error', title: 'Errors' }] }),
      choices({ label: 'Component', value: component, options: () => options('Every component', seen.value.components, component.value) }),
      choices({ label: 'Session', value: session, options: () => options('Every session', seen.value.sessions, session.value) }),
      h('input.in.sys-since', { type: 'text', value: from, 'aria-label': 'Since when', placeholder: 'Since, such as 2h', title: 'A span such as 30m, 2h or 1d, a date, or a time', spellcheck: false, autocomplete: 'off', oninput: (/** @type {any} */ e) => { from.value = e.target.value } }),
      search({ value: words, label: 'Words in the records', placeholder: 'Find words', focus: true, ondown: () => { const row = /** @type {HTMLElement | undefined} */ ([...(box?.querySelectorAll('[data-row]') ?? [])].at(-1)); if (row) enter(row) } })),
    when(() => files.state === 'broken' && !!files.error, () => note('warn', () => files.error?.message ?? '')),
    h('div.sys-logs', { ref: (/** @type {any} */ el) => { box = el }, onscroll: () => { const end = box.scrollHeight - box.scrollTop - box.clientHeight < 30; if (end !== atEnd.peek()) atEnd.value = end; if (end) unseen.value = 0 } },
      show(read, (now) => [
        when(() => now().cut, () => h('p.help.sys-cut', () => `These are the last ${number(now().records.length)} records that fit. An export takes up to 5,000.`)),
        h('div', { 'data-rows': '', role: 'list', 'aria-label': 'Records' }, each(() => all.value, (x) => x.n, record, () => (filtered()
          ? empty('No record fits this filter', 'New ones show here as they are written.', button({ title: 'Clear the filter', run: clear }))
          : empty('This log is empty', () => (current()?.written ? ['It was last written ', since(() => current()?.written), '.'] : 'Nothing was written to it yet. New records show here by themselves.'))))),
      ], { what: 'The log' })),
    h('div.sys-foot', () => (tail.state === 'broken' ? st('warn', tail.error?.message || 'The log is not followed') : tail.state === 'ended' ? st('off', tail.error?.message || 'The log ended') : read.busy || tail.state !== 'ready' ? st('run', 'reading') : atEnd.value ? st('run', 'following') : st('off', 'you are reading earlier records')),
      h('span.muted.num', () => `${number(all.value.length)} ${all.value.length === 1 ? 'record' : 'records'}`), when(filtered, () => button({ title: 'Clear the filter', run: clear }, { small: true, kind: 'ghost' })), h('span.grow'),
      when(() => unseen.value > 0 || !atEnd.value, () => button({ title: 'Newest', key: 'End', run: toEnd }, { small: true, register: false, label: () => (unseen.value ? `${number(unseen.value)} new` : 'Go to the newest') })),
      button({ title: 'Export', key: 'e', run: () => exporting(read.peek(), file.value, filter) }, { small: true, register: false })),
  ]
}

/** The time of a record to the thousandth, with the day when it is another one. @param {Date} at */
function clockOf(at) {
  const lang = here.language.value || undefined
  const time = at.toLocaleTimeString(lang, { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' })
  return (at.toDateString() === new Date().toDateString() ? '' : `${at.toLocaleDateString(lang, { day: '2-digit', month: 'short' })} `) + `${time}.${String(at.getMilliseconds()).padStart(3, '0')}`
}

/**
 * Exports the records that fit the filter to a file of this computer. The server gives at most 5,000 of them at once.
 * @param {import('../gen/logs.js').ReadResponse | undefined} now @param {string} file @param {() => any} filter
 */
function exporting(now, file, filter) {
  const kept = untrack(filter), count = signal(String(MOST)), older = signal(true), format = signal('text')
  const usable = () => /^\d+$/.test(count.value) && Number(count.value) >= 1 && Number(count.value) <= MOST
  const make = act('Export the records', () => LogsService.Read({ file, filter: kept, count: Number(count.peek()), older: older.peek() }), (a) => {
    if (!a.records.length) return nothing('No record fits the filter, so there is no file.')
    const stamp = new Date().toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-'), name = `icebath-${a.file?.name || 'log'}-${stamp}.${format.peek() === 'text' ? 'log' : 'jsonl'}`
    const lines = a.records.map((r) => (format.peek() === 'text' ? r.text || r.line : JSON.stringify({ time: r.time, level: r.level, component: r.component, caller: r.caller, session: r.session, profile: r.profile, message: r.message, fields: Object.fromEntries(r.fields.map((f) => [f.name, f.value])) })))
    saveFile(name, [lines.join('\n') + '\n'], format.peek() === 'text' ? 'text/plain' : 'application/x-ndjson')
    const said = `${number(a.records.length)} records are in ${name}.`
    return a.cut ? partly(said, { detail: 'More records fit the filter. The oldest of them are not in the file.' }) : did(said)
  })
  const about = Object.entries({ level: 'from the level', component: 'of the component', session: 'of the session', since: 'since', search: 'with the words' }).filter(([k]) => kept[k]).map(([k, w]) => `${w} ${kept[k]}`)
  dialog('Export records', (close) => h('div.confirm', h('p.prose', `The records of ${now?.file?.title || 'this log'}${about.length ? ` ${about.join(', ')}` : ''}. The server masks keys before it writes them, and what else is in the records is as it was written.`),
    form({ action: make, submit: 'Export', cancel: close, ready: usable, run: () => make.run() },
      segments({ label: 'Format', value: format, options: [{ value: 'text', title: 'Lines as in the log' }, { value: 'json', title: 'JSON lines' }] }),
      input({ label: 'How many, the newest first', value: count, inputmode: 'numeric', focus: true, error: () => (usable() ? '' : `Between 1 and ${number(MOST)}.`) }),
      check('Older files too', 'Logs are cut into files as they grow. This reads the ones before the present file as well.', older))))
}
