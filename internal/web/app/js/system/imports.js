// The setup of another agent, brought into this profile: planned item by item before anything is written, and taken back when it was wrong.

import { choose, each, h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { Again, EditKind, MigrateService, State } from '../gen/migrate.js'
import { act, task } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { area, form, input, segments, toggle } from '../ui/fields.js'
import { moment, number } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, code, empty, facts, kv, note, outcome, show, st } from '../ui/parts.js'
import { check, nothingYet, ofProfile, reveal, runView, said, terminalWay } from './common.js'
import { part } from './health.js'
import { counted } from './prune.js'

/** @typedef {import('../gen/migrate.js').Source} Source */
/** @typedef {import('../gen/migrate.js').Place} Place */
/** @typedef {import('../gen/migrate.js').Imported} Imported */
/** @typedef {import('../gen/migrate.js').Item} Item */
/** @typedef {import('../gen/migrate.js').PlanResponse} Plan */
/** @typedef {import('./common.js').Going} Going */
/** @typedef {Partial<import('../gen/migrate.js').Ask>} Ask */
/** @typedef {{ key: string, source?: Source, place?: Place, imported?: Imported, aside?: import('../gen/migrate.js').Aside }} Row */
/** @typedef {{ source: string, place: string, title: string }} Where */

/** @type {Record<string, [import('./common.js').Mark, string]>} */
const states = { running: ['run', 'runs'], done: ['done', 'imported'], undone: ['off', 'taken back'] }

/** @param {Going | undefined} going @param {import('../gen/migrate.js').ApplyResponse} m */
const step = (going = nothingYet(), m) => (m.line ? said(going, m.line) : m.outcome ? said(going, `${m.outcome.title}: ${m.outcome.said}`, m.outcome.failed ? 'fail' : 'ok') : going)
/** @param {import('../gen/migrate.js').ApplyResponse} m */
const ended = (m) => {
  const r = m.result
  if (!r) return null
  const text = `${counted(r.done, 'One item is', '% items are')} done.${r.failed ? ` ${counted(r.failed, 'One item failed.', '% items failed.')}` : ''}`, more = { next: r.folder ? `What has no place in a profile is kept in ${reveal(r.folder)}.` : '' }
  return r.failed ? (r.done ? partly : failed)(text, more) : did(text, more)
}

export function importsPart() {
  const sources = load(() => MigrateService.Sources({}), { name: 'The other agents' })
  const record = live(() => MigrateService.Watch({}), { name: 'What was imported', start: () => ({ all: /** @type {Map<string, Imported>} */ (new Map()), aside: /** @type {import('../gen/migrate.js').Aside[]} */ ([]) }), mark: (m) => m.listed === true,
    take: (held, m) => (m.imported ? { ...held, all: new Map(held.all).set(m.imported.id, m.imported) } : m.cleaned ? { ...held, aside: [...held.aside.filter((a) => a.to !== m.cleaned?.to), m.cleaned] } : m.removed ? { ...held, all: new Map([...held.all].filter(([id]) => id !== m.removed)) } : held) })
  const states_ = computed(() => [...(record.value?.all.values() ?? [])].map((i) => `${i.id} ${i.state}`).join())
  const drift = load(() => (states_.value ? MigrateService.Imports({ look: true }) : null), { name: 'What changed since' })
  const chosen = signal(''), planning = ofProfile(/** @type {{ source: Source, place: string } | null} */ (null))
  const undo = task('Take the import back', (/** @type {Imported} */ i) => MigrateService.Undo({ id: i.id }), { progress: step, outcome: ended, confirm: (i) => ({ title: `Take back what came from ${i.title}?`, text: 'What the import changed goes back to what it was before. What you changed after the import stays as it is.', yes: 'Take it back', danger: true }) })
  /** @type {import('../link/act.js').Action<[Where], Going>} */
  const again = task('Import what changed', (/** @type {Where} */ w) => MigrateService.Again({ source: w.source, place: w.place, anyway: anyway.peek() === w.place }), { progress: step, outcome: ended,
    confirm: (w) => { const now = drift.peek()?.imports.find((s) => s.last?.source === w.source && s.last?.place === w.place); return { title: `Bring what changed in ${w.title}?`, text: [now ? `${counted(now.changed, 'One item', '% items')} changed there and ${counted(now.fresh, 'one is', '% are')} new. They replace what the last import brought into this profile.` : 'What changed there replaces what the last import brought into this profile.', now?.edited ? `${counted(now.edited, 'One item', '% items')} changed there and here too.` : '', 'The import can be taken back.'].filter(Boolean).join('\n\n'), yes: 'Bring it', danger: true } } })
  const anyway = signal('')
  const redo = async (/** @type {Where} */ w) => { anyway.value = ''; const o = await again.run(w); if (o.error?.code === 'aborted') { anyway.value = w.place } }
  const dry = signal(/** @type {{ to: string, held: string[] } | null} */ (null))
  const look = act('See where the folder would go', (/** @type {Where} */ w) => MigrateService.Clean({ source: w.source, place: w.place, dry: true }), (a) => { dry.value = { to: a.to, held: a.held }; return did() })
  const clean = act('Put the folder aside', (/** @type {Where} */ w, /** @type {boolean} */ sure) => MigrateService.Clean({ source: w.source, place: w.place, anyway: sure }), (a) => { sources.reload(); return did(`It is ${reveal(a.to)} now.`) }, { confirm: (w, sure) => ({ title: `Put the folder of ${w.title} aside?`, text: [`${reveal(w.place)} is renamed to ${reveal(dry.peek()?.to ?? '')}, so ${w.title} no longer finds it. Nothing is deleted.`, dry.peek()?.held.length ? `In it: ${dry.peek()?.held.map(reveal).join(', ')}.` : '', sure ? `${w.title} runs now and may lose what it is writing.` : ''].filter(Boolean).join('\n\n'), yes: 'Put it aside', danger: true }) })
  const setAside = async (/** @type {Where} */ w, sure = false) => { if ((await look.run(w)).tone !== 'bad') await clean.run(w, sure) }

  /** @type {{ readonly value: Row[] }} */
  const rows = computed(() => {
    /** @type {Row[]} */
    const here = [], away = []
    for (const s of sources.value?.sources ?? []) { for (const p of s.places) here.push({ key: `${s.name} ${p.path}`, source: s, place: p }); if (!s.places.length) away.push({ key: s.name, source: s }) }
    const done = [...(record.value?.all.values() ?? [])].sort((a, b) => (b.at?.getTime() ?? 0) - (a.at?.getTime() ?? 0)).map((i) => ({ key: `import ${i.id}`, imported: i }))
    return [...here, ...done, ...away, ...(record.value?.aside ?? []).map((a) => ({ key: `aside ${a.to}`, aside: a }))]
  })
  const where = (/** @type {Row} */ r) => ({ source: r.source?.name ?? '', place: r.place?.path ?? '', title: r.source?.title ?? '' })
  const standing = (/** @type {Row} */ r) => drift.value?.imports.find((s) => s.last?.source === r.source?.name && s.last?.place === r.place?.path && s.last?.state !== 'undone')
  /** @param {Row} r @returns {[import('./common.js').Mark, string]} */
  const stands = (r) => {
    if (r.imported) return states[r.imported.state] ?? ['off', r.imported.state]
    if (r.aside) return ['off', 'put aside']
    if (!r.place) return r.source?.pasted ? ['on', 'by text'] : ['off', 'not found']
    const s = standing(r), n = s ? s.changed + s.fresh + s.edited : 0
    return s ? (n ? ['warn', `${number(n)} changed`] : ['done', 'imported']) : ['on', 'can be imported']
  }
  const commands = (/** @type {Row} */ r) => [
    ...(r.source && (r.place || r.source.pasted || r.source.fields.length) ? [{ title: 'See what would come', key: 'i', run: () => { planning.value = { source: /** @type {Source} */ (r.source), place: r.place?.path ?? '' } } }] : []),
    ...(standing(r) ? [{ title: 'Bring what changed', key: 'g', run: () => { redo(where(r)) } }] : []),
    ...(r.source?.cleans && r.place && r.place.last ? [{ title: 'Put its folder aside', key: 'a', run: () => { setAside(where(r)) } }] : []),
    ...(r.imported?.state === 'done' ? [{ title: 'Take it back', key: 'z', danger: true, run: () => { undo.run(/** @type {Imported} */ (r.imported)) } }] : []),
  ]
  return h('div.sys-fill', choose(() => planning.value, (p) => (p ? planner(p.source, p.place, () => { planning.value = null; sources.reload() }) : show(sources, () => [
    terminalWay([drift, again, look, clean, undo], 'A program that takes pasted text can be imported from here all the same.'),
    browse({
      label: 'Other agents', items: () => rows.value, key: (r) => r.key, chosen, focus: true, commands,
      row: (r) => [h('b.clip', () => r().source?.title ?? r().imported?.title ?? r().aside?.source ?? ''), st(() => stands(r())[0], () => stands(r())[1]), h('span.muted.clip', () => reveal(r().place?.path ?? (r().imported ? moment(r().imported?.at) : r().aside?.from ?? r().source?.about ?? '')))],
      detail: (r) => h('div.scroll', h('div.dh', h('h2', () => r().source?.title ?? r().imported?.title ?? r().aside?.source ?? ''), h('p.help', () => r().source?.about ?? '')), commandButtons(() => commands(r()), { go: true }), runView(undo, { label: 'Taking it back' }), runView(again, { label: 'Bringing what changed' }),
        when(() => !!anyway.value && anyway.value === r().place?.path && !again.pending.value, () => h('div.pad', button({ title: 'Bring it although it runs', run: () => { again.run(where(r())) } }, { kind: 'no' }))), outcome(look), outcome(clean), when(() => clean.outcome.value?.error?.code === 'aborted', () => h('div.pad', button({ title: 'Put it aside although it runs', run: () => { setAside(where(r()), true) } }, { kind: 'no' }))),
        when(() => !!r().source, () => [facts([['Found at', () => (r().place ? h('code', reveal(r().place?.path ?? '')) : 'nowhere on the server\'s computer')], ['Last import', () => (r().place?.last ? moment(r().place?.last?.at) : 'never')]]),
          when(() => !!standing(r()), () => part('Since the last import', h('p.prose', () => { const s = standing(r()); return s?.gone ? reveal(s.gone) : [`${number(s?.changed ?? 0)} changed there`, `${number(s?.fresh ?? 0)} new there`, `${number(s?.edited ?? 0)} changed there and here`].join(', ') + '.' }))),
          part('What can come', h('ul.sys-plain', each(() => r().source?.options ?? [], (o) => o.id, (o) => h('li', h('b', () => o.value.title), h('span', () => [o.value.about, o.value.keys ? 'It holds keys' : '', o.value.off ? 'Only when you ask' : ''].filter(Boolean).map((x) => x.replace(/\.$/, '')).join('. ')))))),
          when(() => !!r().source?.prompt, () => part('Ask the other agent for it', h('p.help', 'Send this to it, and paste what it answers into the import.'), () => code(r().source?.prompt ?? '', { label: 'What to ask' })))]),
        when(() => !!r().imported, () => facts([['State', st(() => stands(r())[0], () => stands(r())[1])], ['When', () => moment(r().imported?.at)], ['Came', () => number(r().imported?.landed ?? 0)], ['Left out', () => number(r().imported?.left ?? 0)], ['Failed', () => number(r().imported?.failed ?? 0)], ['With keys', () => (r().imported?.keys ? 'yes' : 'no')], ['From', h('code', () => reveal(r().imported?.place || 'pasted text'))], ['Snapshot before it', h('code', () => r().imported?.snapshot || 'none')], ...(/** @type {[string, any][]} */ ([['Kept beside it', h('code', () => reveal(r().imported?.folder || 'nothing'))]]))])),
        when(() => !!r().aside, () => kv(() => [['Was', reveal(r().aside?.from ?? '')], ['Is now', reveal(r().aside?.to ?? '')], ['Since', moment(r().aside?.at)]], { class: 'pad' }))),
      empty: () => empty('No other agent is known', 'This build can import from none.'),
    })], { what: 'The other agents' }))))
}

/** @param {Item} i @returns {[import('./common.js').Mark, string]} */
function fits(i) {
  if (i.state === State.REFUSED) return ['fail', 'cannot come']
  if (i.comes && i.ask) return ['need', 'comes, asks first']
  if (i.comes && i.state === State.DIFFERS) return ['warn', /** @type {Record<string, string>} */ ({ replace: 'replaces yours', rename: 'beside yours', merge: 'merged with yours' })[i.settle] ?? 'comes']
  return i.comes ? ['ok', 'comes'] : i.state === State.SAME ? ['off', 'you have it'] : i.state === State.DIFFERS ? ['on', 'yours stays'] : ['off', 'left out']
}

/** @param {Source} source @param {string} place @param {() => void} close */
function planner(source, place, close) {
  /** @type {import('../core/signal.js').Signal<Ask>} */
  const ask = signal(/** @type {Ask} */ ({ source: source.name, place }))
  const plan = ofProfile(/** @type {Plan | null} */ (null))
  const read = act('Read what would come', () => MigrateService.Plan({ ask: ask.peek() }), (a) => { plan.value = a; return did() })
  const edit = act('Change the import', (/** @type {{ key?: string, kind: string, option?: string, settle?: string }} */ e) => MigrateService.Edit({ ask: ask.peek(), key: e.key ?? '', kind: /** @type {any} */ (e.kind), option: e.option ?? '', settle: e.settle ?? '' }), (a) => { if (a.ask) ask.value = a.ask; plan.value = a.plan; return did(a.said) })
  const coming = computed(() => (plan.value?.items ?? []).filter((i) => i.comes))
  /** @type {import('../link/act.js').Action<[], Going>} */
  const apply = task('Import', () => MigrateService.Apply({ ask: { ...ask.peek(), anyway: !!plan.peek()?.running.length }, digest: plan.peek()?.digest ?? '' }), { background: true, progress: step, outcome: ended,
    confirm: () => { const p = plan.peek(), n = coming.peek(); return { title: `Import ${counted(n.length, 'one item', '% items')}?`, yes: 'Import', danger: true, text: [p?.made ? `They go into the new profile ${p.profile}, which is made for them.` : `They go into the profile ${p?.profile}. A snapshot is taken first, and the import can be taken back.`, ask.peek().keys ? 'Keys and passwords come with it.' : '', p?.running.length ? `${p.title} runs and may change its files meanwhile: ${p.running.map(reveal).join(', ')}.` : ''].filter(Boolean).join('\n\n'),
      body: () => h('ul.sys-plain', n.filter((i) => i.ask).map((i) => h('li', h('b', reveal(i.title)), h('span', reveal(i.ask))))) } } })
  const chosen = signal(''), done = () => apply.outcome.value?.tone === 'good' || apply.outcome.value?.tone === 'warn'
  if (place) read.run()
  else queueMicrotask(() => choosing())
  const order = () => { const kinds = plan.value?.kinds ?? []; return [...(plan.value?.items ?? [])].sort((a, b) => kinds.findIndex((k) => k.id === a.kind) - kinds.findIndex((k) => k.id === b.kind)) }
  const commands = (/** @type {Item} */ i) => (i.state === State.REFUSED ? [] : [
    { title: i.comes ? 'Leave it out' : 'Take it', key: 't', run: () => { edit.run({ key: i.key, kind: EditKind.TAKE }) } },
    ...(i.settles.length ? [{ title: 'Settle it another way', key: 's', run: () => { edit.run({ key: i.key, kind: EditKind.SETTLE }) } }] : []),
    { title: 'All of this part', key: 'b', run: () => { edit.run({ key: i.key, kind: EditKind.PART }) } }])
  const choosing = () => dialog(`What to bring from ${source.title}`, (shut) => {
    const now = ask.peek(), text = signal(now.text ?? ''), path = signal(now.place ?? ''), into = signal(now.into ?? ''), keys = signal(!!now.keys), settle = signal(now.settle || 'keep'), preset = signal(now.preset ?? '')
    const values = signal(/** @type {Record<string, string>} */ ({ ...now.values }))
    const takes = (/** @type {import('../gen/migrate.js').Option} */ o) => (o.off ? !!now.with?.includes(o.id) : !now.without?.includes(o.id))
    const on = signal(source.options.filter(takes).map((o) => o.id))
    const go = async () => {
      ask.value = { source: source.name, place: path.peek().trim(), text: text.peek(), into: into.peek().trim(), keys: keys.peek(), settle: settle.peek(), preset: preset.peek(), values: Object.fromEntries(Object.entries(values.peek()).filter(([, v]) => v.trim())),
        ...(preset.peek() ? {} : { with: source.options.filter((o) => o.off && on.peek().includes(o.id)).map((o) => o.id), without: source.options.filter((o) => !o.off && !on.peek().includes(o.id)).map((o) => o.id) }) }
      if ((await read.run()).tone !== 'bad') shut()
    }
    return h('div.confirm', terminalWay([read]), form({ action: read, submit: 'See what would come', cancel: shut, run: go, ready: () => !source.pasted || !!text.value.trim() || !!path.value.trim() || source.places.length > 0 },
      source.pasted ? area({ label: 'What the other agent answered', value: text, rows: 7, focus: true, help: source.prompt ? 'The question to send it is on the page behind this.' : '' }) : null, input({ label: 'Folder on the server\'s computer', value: path, placeholder: source.places[0]?.path ?? 'Where it keeps its files' }),
      source.fields.map((f) => input({ label: f.title, help: f.about, value: { get value() { return values.value[f.name] ?? '' }, set value(v) { values.value = { ...values.peek(), [f.name]: v } } } })),
      source.presets.length ? segments({ label: 'Which parts', value: preset, options: [{ value: '', title: 'As chosen below' }, ...source.presets.map((p) => ({ value: p.name, title: p.title }))] }) : null,
      when(() => !preset.value, () => h('div', source.options.map((o) => h('div.row.apart.sys-check', h('div', h('b', o.title), h('div.help', o.about)), toggle({ label: o.title, bare: true, on: () => on.value.includes(o.id), run: (v) => { on.value = v ? [...on.peek(), o.id] : on.peek().filter((x) => x !== o.id) } }))))),
      check('Keys, tokens and passwords too', 'Without it they are left out, and you enter them here again.', keys),
      h('div', h('span.flabel', 'What you have already'), segments({ label: 'What you have already', value: settle, options: [{ value: 'keep', title: 'Yours stays' }, { value: 'replace', title: 'Theirs replaces it' }, { value: 'rename', title: 'Both, theirs renamed' }] })),
      h('div.narrow', input({ label: 'Into a new profile', value: into, placeholder: 'This profile', help: 'Leave it empty for the profile of this window.' }))))
  }, { wide: true })
  return [h('div.sys-band', h('div.row', h('div.grow', h('b', source.title), h('p.help', () => (plan.value ? `${number(coming.value.length)} of ${number(plan.value.items.length)} items come${plan.value.place?.path ? `, from ${reveal(plan.value.place.path)}` : ''}, into ${plan.value.made ? 'the new profile' : 'the profile'} ${plan.value.profile}.` : read.pending.value ? 'Reading what it has' : ''))),
    button({ title: 'The other agents', run: close }, { kind: 'ghost' }), when(() => !done(), () => [button({ title: 'Choose what to bring', key: 'c', run: choosing }, { action: read }), button({ title: 'Import', key: 'I', run: () => { apply.run() } }, { kind: 'go', action: apply, disabled: () => !coming.value.length || edit.pending.value || read.pending.value, label: () => `Import ${counted(coming.value.length, 'one item', '% items')}` })])),
  outcome(read), outcome(edit), terminalWay([read, edit, apply]), runView(apply, { label: 'Importing' }), when(() => apply.outcome.value?.tone === 'bad', () => h('div.row', button({ title: 'Read it again', run: () => { read.run() } }, { small: true })))),
  when(() => !!plan.value && !done(), () => [each(() => plan.value?.notes ?? [], (_, i) => i, (n) => note('', () => reveal(n.value))), when(() => (plan.value?.left.length ?? 0) > 0, () => note('', 'Does not come: ', () => plan.value?.left.map(reveal).join(', '))), browse({
    label: 'What would come', items: order, key: (i) => i.key, chosen, focus: true, commands,
    row: (i) => [h('b.clip', () => reveal(i().title)), st(() => fits(i())[0], () => fits(i())[1]), h('span.muted.clip', () => plan.value?.kinds.find((k) => k.id === i().kind)?.title ?? i().kind)],
    detail: (i) => h('div.scroll', h('div.dh', h('h2', () => reveal(i().title)), h('p.help', st(() => fits(i())[0], () => fits(i())[1]))), commandButtons(() => commands(i())), when(() => !!i().ask, () => note('need', () => reveal(i().ask))), when(() => !!i().why, () => note('warn', () => reveal(i().why))),
      h('div.pad', kv(() => [['What it is', reveal(i().shown)], ['What happens', reveal(i().does)], ['You have', reveal(i().held)], ['From', reveal(i().from)], ['Goes to', reveal(i().to)], ['Note', reveal(i().note)], ['Since the last import', /** @type {Record<string, string>} */ ({ [Again.UNCHANGED]: 'unchanged there', [Again.CHANGED]: 'changed there', [Again.EDITED]: 'changed there and here', [Again.DROPPED]: 'you left it out then' })[i().again] ?? ''], ['Secret', i().secret ? 'it holds a key or a password, which shows masked' : '']]))),
    empty: () => empty('Nothing to bring', 'Nothing was found there that this profile lacks.', button({ title: 'Choose what to bring', run: choosing })) })])]
}
