// Tables: named entries with fields, and lists of records. An entry opens under its line with an editor for each of its fields.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ConfigService, Kind, Source } from '../gen/config.js'
import { act } from '../link/act.js'
import { actIn } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { choices } from '../ui/fields.js'
import { button, iconButton, outcome } from '../ui/parts.js'
import { problemLine, shownItem, use, valueOf } from './editors.js'
import { settingRow } from './row.js'
import { restore, schema, sure } from './schema.js'
import { entryKey, parseValue, writeValue } from './yaml.js'

/** @typedef {import('./schema.js').Setting} Setting */
/** @typedef {import('./editors.js').Use} Use */

/** The value of a field in an entry. A dot in the field's key goes into a group. @param {any} entry @param {string} field */
const inside = (entry, field) => (field === '' ? entry : field.split('.').reduce((v, k) => (v && typeof v === 'object' ? v[k] : undefined), entry))
/** An entry with one field changed. @param {any} entry @param {string} field @param {any} value @returns {any} */
function changed(entry, field, value) {
  if (field === '') return value
  const [first, ...rest] = field.split('.')
  const out = { ...(entry && typeof entry === 'object' ? entry : {}) }
  const next = rest.length ? changed(out[first], rest.join('.'), value) : value
  if (next === null) delete out[first]
  else out[first] = next
  return out
}

/** @param {Use} u */
export function tableEditor(u) {
  const s = untrack(u.setting)
  const records = s.kind === Kind.LIST
  const fields = (s.entry?.fields ?? []).filter((f) => !f.internal && !f.coveredBy)
  const noun = s.entry?.noun || (records ? 'record' : 'entry')
  const opened = signal('')
  /** @returns {{ name: string, value: any }[]} */
  const rows = () => {
    const v = valueOf(u.setting())
    if (records) return (Array.isArray(v) ? v : []).map((value, i) => ({ name: String(i), value }))
    return Object.entries(v && typeof v === 'object' && !Array.isArray(v) ? v : {}).map(([name, value]) => ({ name, value }))
  }
  const all = () => rows().map((r) => r.value)
  const columns = fields.filter((f) => !f.advanced).slice(0, 2)
  const text = (/** @type {any} */ entry, /** @type {Setting} */ f) => {
    const v = inside(entry, f.key)
    if (v === undefined || v === null || v === '') return h('span.muted', f.defaultShown || f.zero || '')
    if (f.secret) return schema().mask()
    if (typeof v === 'boolean') return v ? 'On' : 'Off'
    return f.options.find((o) => o.value === String(v))?.title || (Array.isArray(v) ? v.map(shownItem).join(', ') : shownItem(v))
  }
  const secrets = fields.filter((f) => f.secret)
  const hasSecret = secrets.length > 0
  /** Whether an entry has a secret now, which nobody can bring back once it is gone. @param {any} entry */
  const holds = (entry) => secrets.some((f) => { const v = inside(entry, f.key); return v !== undefined && v !== null && v !== '' })
  const remove = async (/** @type {string} */ name) => {
    const lost = holds(untrack(rows).find((r) => r.name === name)?.value)
    const [key, value] = records ? [s.key, writeValue(all().filter((_, i) => String(i) !== name))] : u.inner ? [entryKey(s.key, name), 'null'] : [s.key, without(name)]
    const by = await sure(key, value, { title: `Remove ${records ? `this ${noun}` : name}?`, text: lost ? 'Its saved keys and passwords go with it and cannot be brought back.' : `Everything set in this ${noun} goes with it.`, yes: 'Remove', danger: true })
    if (by) actIn(by, () => { u.save([{ key, value }], { undo: lost ? null : restore([s.key]) }) })
  }
  /** The table without one entry. A secret of another entry goes back as the mask, which keeps it. @param {string} name */
  const without = (name) => writeValue(Object.fromEntries(rows().filter((r) => r.name !== name).map((r) => [r.name, r.value])))

  /** The fields of an entry as settings of their own. @param {string} name @returns {{ key: string, setting: () => Setting }[]} */
  const settings = (name) => fields.map((f) => ({
    key: f.key,
    setting: () => {
      const v = inside(rows().find((r) => r.name === name)?.value, f.key)
      const has = v !== undefined && v !== null
      const value = has ? writeValue(v) : f.defaultValue || 'null'
      const words = !has ? f.defaultShown || f.zero : f.secret ? 'Saved' : typeof v === 'boolean' ? (v ? 'On' : 'Off') : f.options.find((o) => o.value === String(v))?.title || (Array.isArray(v) ? v.map(shownItem).join(', ') || f.zero : typeof v === 'object' ? `${Object.keys(v).length} set` : String(v) || f.zero)
      // The server gives the fields without what is in them, so what is in the table fills them in.
      return { ...f, key: records ? `${s.key}[${name}].${f.key}` : entryKey(s.key, name, f.key), title: f.title || s.entry?.name || 'Value', value, shown: words, input: has && (f.kind === Kind.NUMBER || f.kind === Kind.DURATION) ? String(v) : '', source: has ? Source.FILE : Source.DEFAULT, changed: has, locked: f.locked || s.locked, scope: s.scope, apply: f.apply === 'APPLY_UNSPECIFIED' ? s.apply : f.apply }
    },
  }))

  /** A field of a record is saved with its whole list, since a list has no keys for what is in it. @param {string} name @param {string} field @param {() => Setting} setting @returns {Use} */
  const recordUse = (name, field, setting) => {
    const base = use(setting, { inner: true })
    /** @type {Use} */
    const own = { ...base, reset: () => own.save([{ key: field, value: 'null' }]), save: async (changes) => {
      const value = parseValue(changes[0].value)
      base.problem.value = ''
      const o = await u.save([{ key: s.key, value: writeValue(all().map((r, i) => (String(i) === name ? changed(r, field, value) : r))) }])
      if (o.tone === 'bad') { base.problem.value = o.said; u.problem.value = '' }
      return o
    } }
    return own
  }

  /** @type {HTMLElement} */
  let el
  /** Puts the focus into the entry that was just added or renamed, since the field the person was in is gone. @param {string} what */
  const land = (what) => queueMicrotask(() => { if (document.activeElement === document.body) /** @type {HTMLElement | null} */ (el.querySelector(what))?.focus() })
  return (el = h('div.tableedit',
    h('table.tb', { 'aria-label': s.title }, h('thead', h('tr', records ? null : h('th', cap(s.entry?.name || noun)), columns.length ? columns.map((f) => h('th', f.title || 'Value')) : h('th', 'Value'), h('th', h('span.sr', 'Actions')))),
      h('tbody', each(rows, (r) => r.name, (r) => {
        const { name } = r.peek()
        const more = fields.length - columns.length
        const isOpen = () => opened.value === name
        return [h('tr', { class: { on: isOpen } }, records ? null : h('td.name', name), columns.length ? columns.map((f) => h('td.t2', () => text(r.value.value, f))) : h('td.t2', () => shownItem(r.value.value)),
          h('td.r.acts', h('button.btn.sm.ghost', { type: 'button', 'aria-expanded': () => String(isOpen()), 'aria-label': `Edit ${records ? `${noun} ${Number(name) + 1}` : name}`, onclick: () => { opened.value = isOpen() ? '' : name } }, more > 0 ? `${more} more ${more === 1 ? 'field' : 'fields'}` : 'Edit'),
            iconButton('close', `Remove ${records ? `${noun} ${Number(name) + 1}` : name}`, () => remove(name), { disabled: u.pending }))),
        when(isOpen, () => h('tr.entry', h('td', { colspan: 9 },
          records || (s.entry?.names.length ?? 0) > 0 ? null : renamer(u, s, name, (to) => { opened.value = to; land('.rename input') }),
          fields.length ? h('div.fields', { 'data-rows': '' }, settings(name).map((f) => settingRow(f.setting, { inner: true, use: records ? recordUse(name, f.key, f.setting) : u.inner ? u.inner(f.setting) : use(f.setting, { table: hasSecret ? undefined : s.key, inner: true }) }))) : freeValue(u, s, name, () => r.value.value))))]
      }, () => h('tr', h('td.help', { colspan: 9 }, s.zero || `No ${noun} yet.`))))),
    problemLine(u),
    adder(u, s, fields, noun, records, all, (name) => { opened.value = name; land('.fields [data-row],.entry input') })))
}

/** Whether two names differ in their capitals at most. @param {string} a @param {string} b */
export const same = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase()
/** @param {string} name */
export const taken = (name) => `${name} is there already. Choose another name, or change the one that is there.`

/** @param {string} s */
const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1)

/** The value of an entry in a table whose entries have no declared fields: one line of text or YAML. @param {Use} u @param {Setting} s @param {string} name @param {() => any} value */
function freeValue(u, s, name, value) {
  const written = () => { const v = value(); return typeof v === 'string' ? v : writeValue(v) }
  const text = signal(untrack(written))
  return h('form.row', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); u.save([{ key: entryKey(s.key, name), value: typeof value() === 'string' ? writeValue(text.peek()) : text.peek() }], { undo: restore([s.key]) }) } },
    h('input.in', { type: 'text', value: text, 'aria-label': `Value of ${name}`, spellcheck: false, oninput: (/** @type {any} */ e) => { text.value = e.target.value } }), button({ title: 'Save', run: () => {} }, { type: 'submit', disabled: () => text.value === written() || u.pending() }))
}

/** The name of an entry, which can change with everything in it staying as it is. @param {Use} u @param {Setting} s @param {string} name @param {(to: string) => void} done */
function renamer(u, s, name, done) {
  const to = signal(name)
  const rename = act(`Rename ${name}`, (/** @type {string} */ next) => ConfigService.Rename({ key: entryKey(s.key, name), to: next }), (a, next) => { done(next); schema().merge([a.setting]); return did(a.note || `It is called ${next} now.`) })
  const problem = nameProblem(u, s, to, name)
  return h('form.row.rename', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); const next = to.peek().trim(); if (!next || next === name) return; if (u.rename) u.rename(name, next).then((o) => { if (o.tone !== 'bad') done(o.field || next) }); else rename.run(next) } },
    h('label', 'Name', h('input.in', { type: 'text', value: to, autocomplete: 'off', spellcheck: false, class: () => (problem() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { to.value = e.target.value; rename.clear() } })),
    button({ title: 'Rename', run: () => {} }, { type: 'submit', action: rename, disabled: () => !to.value.trim() || to.value === name || !!problem() }), () => (problem() ? h('p.e', problem()) : null), outcome(rename))
}

/** What the server says about a new name, as the person types it. A table a feature manages has its names checked by the feature, when they are saved. @param {Use} u @param {Setting} s @param {import('../core/signal.js').Signal<string>} name @param {string} [from] */
function nameProblem(u, s, name, from = '') {
  const resting = settled(() => name.value.trim(), 300)
  const checked = load(() => (!s.custom && resting.value && resting.value !== from ? ConfigService.Validate({ key: s.key, name: resting.value, from }) : null), { name: 'The check of the name' })
  // The server says which tables tell capitals apart. A feature that manages its table writes names in lowercase.
  const one = s.custom || s.entry?.ignoreCase ? same : (/** @type {string} */ a, /** @type {string} */ b) => a === b
  const there = () => { const v = valueOf(u.setting()), now = name.value.trim(); return !!now && !one(now, from) && !Array.isArray(v) && Object.keys(v ?? {}).some((k) => one(k, now)) }
  return () => (there() ? taken(name.value.trim()) : name.value.trim() && name.value.trim() === resting.value ? checked.value?.problem ?? '' : '')
}

/** Adds an entry with what it cannot do without. @param {Use} u @param {Setting} s @param {Setting[]} fields @param {string} noun @param {boolean} records @param {() => any[]} all @param {(name: string) => void} done */
function adder(u, s, fields, noun, records, all, done) {
  const adding = signal(false)
  /** @type {any} */
  let box = null
  // An entry none of whose fields is needed alone still needs one of them, as a personality does. So the plain ones are asked for then.
  const must = fields.filter((f) => f.need || f.key === ''), needed = must.length ? must : fields.filter((f) => !f.advanced)
  return h('div.adder', when(() => !adding.value, () => button({ title: `Add a ${noun}`, run: () => { adding.value = true; queueMicrotask(() => box?.querySelector('input,select')?.focus()) } }, { small: true }), () => {
    const name = signal(''), values = needed.map(() => signal(''))
    const free = !fields.length && !records
    const one = signal(''), saving = signal(false)
    const named = nameProblem(u, s, name)
    // The entry is in the table a moment before the form goes, and its name is not taken by itself.
    const problem = () => (saving.value ? '' : named())
    const first = computed(() => (records ? '' : name.value.trim()))
    const names = s.entry?.names ?? []
    if (names.length) effect(() => { if (!name.peek()) name.value = names[0].value })
    const add = async () => {
      let entry = free ? one.peek() : fields.length === 1 && fields[0].key === '' ? values[0].peek() : {}
      if (!free && typeof entry === 'object') needed.forEach((f, i) => { if (values[i].peek()) entry = changed(entry, f.key, values[i].peek()) })
      const undo = restore([s.key])
      saving.value = true
      const o = await u.save([records ? { key: s.key, value: writeValue([...all(), entry]) } : { key: entryKey(s.key, first.peek()), value: writeValue(entry) }], { undo })
      if (o.tone !== 'bad') { adding.value = false; done(records ? String(all().length - 1) : first.peek()) }
      saving.value = false
    }
    return (box = h('form.newentry', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); add() }, onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape') { e.preventDefault(); adding.value = false } } },
      records ? null : h('label', cap(s.entry?.name || 'Name'), names.length ? choices({ value: name, label: s.entry?.name || 'Name', options: () => names.map((n) => ({ value: n.value, title: n.title || n.value })) })
        : h('input.in', { type: 'text', value: name, autocomplete: 'off', spellcheck: false, class: () => (problem() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { name.value = e.target.value } }), () => (problem() ? h('p.e', problem()) : null)),
      needed.map((f, i) => h('label', f.title || 'Value', f.options.length ? choices({ value: values[i], label: f.title, options: () => [{ value: '', title: 'Choose one' }, ...f.options.map((o) => ({ value: o.value, title: o.title || o.value }))] })
        : h('input.in', { type: f.secret ? 'password' : 'text', autocomplete: f.secret ? 'new-password' : 'off', spellcheck: false, value: values[i], placeholder: f.zero, oninput: (/** @type {any} */ e) => { values[i].value = e.target.value } }), f.description ? h('span.help', f.description) : null)),
      free ? h('label', 'Value', h('input.in', { type: 'text', value: one, spellcheck: false, oninput: (/** @type {any} */ e) => { one.value = e.target.value } })) : null,
      h('div.row', button({ title: `Add the ${noun}`, run: () => {} }, { type: 'submit', kind: 'go', small: false, disabled: () => (!records && (!first.value || !!problem())) || needed.some((f, i) => f.need && !values[i].value) || u.pending() }), button({ title: 'Cancel', run: () => { adding.value = false } }, { kind: 'ghost' }))))
  }))
}
