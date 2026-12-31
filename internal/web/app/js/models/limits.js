// What the person corrects about a model or about every model of a provider: its limits and abilities, and how long a request may take.

import { h, when } from '../core/dom.js'
import { computed, signal, untrack } from '../core/signal.js'
import { LimitFieldKind, ProviderService } from '../gen/provider.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { form, input, select } from '../ui/fields.js'
import { number, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from './sheet.js'
import { button, empty, note, outcome, show } from '../ui/parts.js'
import { listModels } from './pick.js'

/** @typedef {import('../gen/provider.js').LimitField} Field */
/** @typedef {Record<string, any>} Limit A Limit of the server, whose fields the server describes. */
/** @typedef {import('../link/load.js').Source<import('../gen/provider.js').ListResponse>} Providers */
/** @typedef {{ provider: string, title: string, model: string, limit: Limit | null, timeout: import('../gen/provider.js').ModelTimeout | null }} Row */

const camel = (/** @type {string} */ name) => name.replace(/_(\w)/g, (_, c) => c.toUpperCase())
/** Whether a field holds something. @param {Limit | null} l @param {Field} f */
const holds = (l, f) => { const v = l?.[camel(f.name)]; return Array.isArray(v) ? v.length > 0 : v !== null && v !== undefined && v !== '' && v !== 0 }
/** @param {Limit} l @param {Field} f */
const shown = (l, f) => { const v = l[camel(f.name)]; return typeof v === 'boolean' ? (v ? 'on' : 'off') : Array.isArray(v) ? v.join(', ') : typeof v === 'number' ? number(v) : String(v) }

export const readLimits = () => load(() => ProviderService.Limits({}), { name: 'The limits' })

/** @param {Providers} list */
export function overrides(list) {
  const limits = readLimits()
  const again = () => { limits.reload(); list.reload() }
  const remove = act('Remove the limits', (/** @type {Row} */ r) => ProviderService.RemoveLimit({ provider: r.provider, model: r.model }), () => { again(); return did() })
  const untime = act('Remove the timeouts', (/** @type {Row} */ r) => ProviderService.RemoveModelTimeouts({ provider: r.provider, model: r.model }), () => { again(); return did() })
  const drop = act('Remove the corrections', (/** @type {Row} */ r) => (r.limit ? ProviderService.RemoveLimit({ provider: r.provider, model: r.model }) : ProviderService.RemoveModelTimeouts({ provider: r.provider, model: r.model })), () => did(), {
    confirm: (r) => ({ title: `Remove what you set for ${r.model || `every model of ${r.title}`}?`, text: 'The server goes by what it finds out about the model again.', yes: 'Remove', danger: true }) })
  const clear = async (/** @type {Row} */ r) => { const o = await drop.run(r); if (o.tone !== 'good') return; if (r.limit && r.timeout) await untime.run(r); again() }
  const rows = computed(() => {
    /** @type {Map<string, Row>} */
    const out = new Map()
    const title = (/** @type {string} */ name) => list.value?.providers.find((p) => p.name === name)?.displayName ?? name
    for (const l of limits.value?.limits ?? []) out.set(`${l.provider}:${l.model}`, { provider: l.provider, title: l.providerTitle || title(l.provider), model: l.model, limit: l, timeout: null })
    for (const p of list.value?.providers ?? []) for (const [model, timeout] of Object.entries(p.modelTimeouts)) {
      const key = `${p.name}:${model}`
      out.set(key, { ...(out.get(key) ?? { provider: p.name, title: p.displayName, model, limit: null }), timeout })
    }
    return [...out.values()]
  })
  const edit = (/** @type {Row} */ r) => editLimit({ provider: r.provider, model: r.model, title: r.title, list, saved: again })
  const add = () => { dialog('Which model?', (close) => h('div.confirm', target(list, (provider, title, model) => { close(); editLimit({ provider, model, title, list, saved: again }) }, close))) }
  const button_ = () => button({ title: 'Correct a model', key: 'n', run: add }, { kind: 'go', focus: true, disabled: () => !list.value?.providers.length })
  return h('div.scroll', h('div.pad.row.apart', h('p.help', 'The server finds out by itself what a model can do and how much it reads at once. Where it is wrong, what you set here counts.'), button_()), outcome(drop), outcome(remove), outcome(untime),
    show(limits, (now) => table({
      label: 'Corrected models', items: () => rows.value, key: (r) => `${r.provider}:${r.model}`, open: edit,
      commands: (r) => [{ title: 'Change', run: () => edit(r) }, { title: 'Remove', key: 'Delete', danger: true, run: () => { clear(r) } }],
      columns: [
        { title: 'Model', class: 'name', width: '260px', cell: (r) => () => r().model || 'Every model' },
        { title: 'Provider', width: '180px', wide: true, cell: (r) => () => r().title },
        { title: 'What is set', cell: (r) => h('span.cell.clip', () => [...now().fields.filter((f) => holds(r().limit, f)).map((f) => `${f.title}: ${shown(/** @type {Limit} */ (r().limit), f)}`), ...times(r().timeout)].join(' · ')) },
        { title: '', right: true, cell: (r) => button({ title: 'Remove', run: () => { clear(r()) } }, { small: true, kind: 'ghost', class: 'inline' }) },
      ],
      empty: () => empty('Nothing is corrected', 'Set the context window, what a model can do, or how long it may take, when the server has it wrong.'),
    }), { what: 'The limits' }))
}

/** @param {import('../gen/provider.js').ModelTimeout | null} t */
const times = (t) => (t ? [t.timeoutSeconds ? `Whole request: ${span(t.timeoutSeconds * 1000)}` : '', t.staleTimeoutSeconds ? `Silence: ${span(t.staleTimeoutSeconds * 1000)}` : ''].filter(Boolean) : [])

/** Chooses a provider and one of its models, or all of them. @param {Providers} list @param {(provider: string, title: string, model: string) => void} pick @param {() => void} close */
function target(list, pick, close) {
  const provider = signal(untrack(() => list.value?.providers[0]?.name ?? '')), model = signal('')
  const of = () => list.value?.providers.find((p) => p.name === provider.value)
  const models = listModels(() => { const p = of(); return p ? [p] : [] })
  return h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); const p = untrack(of); if (p) pick(p.name, p.displayName, model.peek().trim()) } },
    select({ label: 'Provider', value: provider, focus: true, options: () => (list.value?.providers ?? []).map((p) => ({ value: p.name, title: p.displayName })) }),
    h('div.f', h('label', { htmlFor: 'limit-model' }, 'Model'), h('input.in', { id: 'limit-model', type: 'text', list: 'limit-models', value: model, autocomplete: 'off', spellcheck: false, placeholder: 'Every model of the provider', oninput: (/** @type {any} */ e) => { model.value = e.target.value } }),
      h('datalist', { id: 'limit-models' }, () => (models.value?.models ?? []).map((m) => h('option', { value: m.id }, m.title))), h('p.help', 'Empty is every model of the provider. A model can be named that the provider does not list.')),
    h('div.row.acts', button({ title: 'Go on', run: () => {} }, { kind: 'go', type: 'submit' }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
}

/** A whole number a person typed, 0 for nothing, null for anything else. @param {string} text */
export function whole(text) {
  const t = text.trim().replace(/[\s_,.'](?=\d{3}(\D|$))/g, '')
  return t === '' ? 0 : /^\d+$/.test(t) && Number(t) <= 2 ** 53 ? Number(t) : null
}
/** Seconds a person typed, 0 for nothing, null for anything else. @param {string} text */
const seconds = (text) => { const t = text.trim(); return t === '' ? 0 : /^\d+(\.\d+)?$/.test(t) ? Number(t) : null }

/**
 * The sheet for what is set about a model. Its fields are the server's.
 * @param {{ provider: string, title: string, model: string, list: Providers, saved?: () => void }} o saved runs once the server has it.
 */
export function editLimit({ provider, title, model, list, saved = () => {} }) {
  dialog(model ? `Limits of ${model}` : `Limits of every model of ${title}`, (close) => {
    const limits = readLimits()
    return h('div.confirm', show(limits, (now) => {
      const { fields } = untrack(now)
      const before = /** @type {Limit | undefined} */ (untrack(now).limits.find((l) => l.provider === provider && l.model === model))
      const time = untrack(() => list.value?.providers.find((p) => p.name === provider)?.modelTimeouts[model])
      const texts = new Map(fields.map((f) => { const v = before?.[camel(f.name)]; return [f.name, signal(v === null || v === undefined || v === 0 ? '' : Array.isArray(v) ? v.join(', ') : String(v))] }))
      const whole_ = signal(time?.timeoutSeconds ? String(time.timeoutSeconds) : ''), silent = signal(time?.staleTimeoutSeconds ? String(time.staleTimeoutSeconds) : '')
      /** @type {import('../core/signal.js').Signal<Record<string, string>>} */
      const wrong = signal({})
      const save = act('Save the limits', (/** @type {any} */ limit) => ProviderService.SetLimit({ limit }), () => did())
      const drop = act('Remove the limits', () => ProviderService.RemoveLimit({ provider, model }), () => did())
      const timed = act('Save the timeouts', (/** @type {any} */ timeout) => ProviderService.SetModelTimeouts({ provider, model, timeout }), () => did())
      const untimed = act('Remove the timeouts', () => ProviderService.RemoveModelTimeouts({ provider, model }), () => did())
      const run = async () => {
        /** @type {Record<string, any>} */
        const limit = { provider, model }
        /** @type {Record<string, string>} */
        const bad = {}
        for (const f of fields) {
          const text = texts.get(f.name)?.peek().trim() ?? ''
          if (f.kind === LimitFieldKind.TOGGLE) { if (text) limit[camel(f.name)] = text === 'true' }
          else if (f.kind === LimitFieldKind.TOKENS) { const n = whole(text); if (n === null) bad[f.name] = 'Give a whole number of tokens, or nothing for automatic.'; else limit[camel(f.name)] = n }
          else if (f.kind === LimitFieldKind.LIST) limit[camel(f.name)] = text.split(/[\s,]+/).filter(Boolean)
          else limit[camel(f.name)] = text
        }
        const all = seconds(whole_.peek()), stale = seconds(silent.peek())
        if (all === null) bad.all = 'Give a number of seconds, or nothing for the provider\'s own.'
        if (stale === null) bad.stale = 'Give a number of seconds, or nothing for the provider\'s own.'
        wrong.value = bad
        if (Object.keys(bad).length) return
        const any = fields.some((f) => holds(limit, f))
        if (any ? (await save.run(limit)).tone === 'bad' : before && (await drop.run()).tone === 'bad') return
        if (model && (all || stale) ? (await timed.run({ timeoutSeconds: all ?? 0, staleTimeoutSeconds: stale ?? 0 })).tone === 'bad' : time && (await untimed.run()).tone === 'bad') { saved(); return }
        list.reload(); saved(); close()
      }
      const field = (/** @type {Field} */ f, /** @type {number} */ i) => {
        const value = /** @type {import('../core/signal.js').Signal<string>} */ (texts.get(f.name)), focus = i === 0, error = () => wrong.value[f.name] ?? ''
        if (f.kind === LimitFieldKind.TOGGLE) return select({ label: f.title, value, focus, help: f.about, options: () => [{ value: '', title: 'Automatic' }, { value: 'true', title: 'On' }, { value: 'false', title: 'Off' }] })
        if (f.choices.length) return select({ label: f.title, value, focus, help: f.about, options: () => [{ value: '', title: 'Automatic' }, ...f.choices.map((c) => ({ value: c, title: c }))] })
        return input({ label: f.title, value, focus, error, help: f.about, placeholder: f.kind === LimitFieldKind.LIST ? 'None' : 'Automatic', inputmode: f.kind === LimitFieldKind.TOKENS ? 'numeric' : undefined })
      }
      return form({ action: save, submit: 'Save', cancel: close, run }, h('div.limit-fields', fields.map(field),
        model ? [input({ label: 'Longest whole request, in seconds', value: whole_, error: () => wrong.value.all ?? '', placeholder: 'As the provider', inputmode: 'decimal' }), input({ label: 'Longest silence in a reply, in seconds', value: silent, error: () => wrong.value.stale ?? '', placeholder: 'As the provider', inputmode: 'decimal' })] : null),
      when(() => Object.keys(wrong.value).length, () => note('warn', 'Nothing was saved. The fields say what is wrong.')), outcome(drop), outcome(timed), outcome(untimed))
    }, { what: 'The limits' }))
  }, { wide: true })
}
