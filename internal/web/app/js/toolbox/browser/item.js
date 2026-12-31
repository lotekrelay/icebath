// One item of the autofill vault: adding it, changing a field, and what is known of it. A field the server calls secret is typed into a masked
// field, is sent once, and is forgotten when the dialog closes. It is never read back: the server only says whether it is set.

import { h } from '../../core/dom.js'
import { onCleanup, signal, untrack } from '../../core/signal.js'
import { VaultService } from '../../gen/vault.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, note as noted } from '../../link/outcome.js'
import { choices, errorOf, field as tie, form, input } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, facts, outcome, show, st } from '../../ui/parts.js'
import { atField } from './shared.js'

/** @typedef {import('../../gen/vault.js').Field} Field */
/** @typedef {import('../../gen/vault.js').Kind} Kind */
/** @typedef {import('../../gen/vault.js').Item} Item */
/** @typedef {import('../../core/signal.js').Signal<string>} Text */
/** @typedef {import('../../link/act.js').Action<any, any>} Action */

/** The browser's own names for what is typed, so it offers nothing of its own where the server says a value is secret. @param {Field} f */
const complete = (f) => (f.secret ? 'new-password' : 'off')

/** @param {Field} f @param {Text} value @param {{ action: Action, focus?: boolean, title?: () => string, label?: string }} o */
function control(f, value, { action, focus, title = () => f.title }) {
  const help = [f.about, f.required ? '' : f.about ? ' Can be left empty.' : 'Can be left empty.'].filter(Boolean)
  if (f.choices.length) return tie({ label: untrack(title), help, error: errorOf(action, f.key) }, (tied) => choices({ value, tied, focus, options: () => [...(f.required ? [] : [{ value: '', title: 'None' }]), ...f.choices.map((c) => ({ value: c.value, title: c.title || c.value }))] }))
  // The name of a field follows another one, such as how a login signs in, while what is typed in it stays.
  return [input({ label: /** @type {any} */ (title), value, help, focus, required: f.required, type: f.secret ? 'password' : 'text', complete: complete(f), error: errorOf(action, f.key) })]
}

/** @param {{ kinds: Kind[], common: Field[], kind?: string, added: (handle: string) => void }} o added gets the handle of the new item. */
export function adding({ kinds, common, kind: first = kinds[0]?.kind ?? '', added }) {
  const kind = signal(first)
  /** What was typed, by field. A field two kinds share keeps what was typed when the kind changes. @type {Map<string, Text>} */
  const values = new Map()
  const value = (/** @type {Field} */ f) => { let v = values.get(f.key); if (!v) { v = signal(f.required && f.choices.length ? f.choices[0].value : ''); values.set(f.key, v) } return v }
  const now = () => /** @type {Kind} */ (kinds.find((k) => k.kind === kind.value) ?? kinds[0])
  const fields = () => [...common, ...now().fields]
  const typed = (/** @type {string} */ key) => values.get(key)?.peek() ?? ''
  let handle = ''
  const add = act('Save the item', () => VaultService.Add({
    kind: kind.peek(), label: typed('label'), origin: typed('origin'), values: Object.fromEntries(untrack(now).fields.map((f) => [f.key, typed(f.key)]).filter(([, v]) => v)),
  }), (a) => { handle = stayed() ? a.item?.handle ?? '' : ''; return did(a.note) })
  dialog('Add to the autofill vault', (close) => {
    onCleanup(() => { for (const v of values.values()) v.value = '' })
    /** The account name goes by the way of signing in that was chosen. @param {Field} f */
    const titled = (f) => () => {
      if (f.key !== 'identifier') return f.title
      const way = now().fields.find((x) => x.key === 'identifier_type')
      return way?.choices.find((c) => c.value === value(way).value)?.title || f.title
    }
    return h('div.confirm', form({
      action: add, submit: 'Save it', cancel: close, ready: () => fields().every((f) => !f.required || value(f).value.trim() !== ''),
      run: async () => {
        const all = untrack(() => fields().map((f) => ({ key: f.key, title: f.title, value: f.secret ? '' : typed(f.key) })))
        const o = atField(await add.run(), all)
        if (o.tone === 'bad') { add.outcome.value = o; return }
        close()
        added(handle)
      },
    },
    h('div.opts', { role: 'radiogroup', 'aria-label': 'What to save', 'data-rows': '' }, kinds.map((k) => h('button', {
      type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'data-focus': k.kind === first, 'aria-checked': () => String(kind.value === k.kind), onclick: () => { kind.value = k.kind; add.clear() },
    }, h('span', k.title), h('span.help', k.about)))),
    () => { const k = now(); return untrack(() => k.steps.map((s) => h('div.o-step', { role: 'group', 'aria-label': s.intro }, h('p.help', s.intro), s.keys.flatMap((key) => {
      const f = [...common, ...k.fields].find((x) => x.key === key)
      return f ? [control(f, value(f), { action: add, title: titled(f) })] : []
    })))) }))
  }, { wide: true })
}

/** @param {Item} item @param {Field} f @param {string} before @param {boolean} set @param {() => void} done */
function changing(item, f, before, set, done) {
  const value = signal(f.secret ? '' : before)
  const save = act(`Change ${f.title}`, () => VaultService.Change({ handle: item.handle, field: f.key, value: value.peek() }), (a) => did(a.note))
  dialog(`${f.title} of ${item.label}`, (close) => {
    onCleanup(() => { value.value = '' })
    const run = async () => {
      const o = await save.run()
      if (o.tone === 'bad') save.outcome.value = { ...o, field: f.key }
      else { close(); done() }
    }
    return h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => (f.required || f.secret ? value.value.trim() !== '' : value.value !== before), run }, control(f, value, { action: save, focus: true }),
      f.secret && set ? h('p.help', 'What is saved now cannot be shown. It is replaced by what you enter.') : null,
      f.secret && set && !f.required ? h('div.row', button({ title: 'Remove what is saved', run: () => { value.value = ''; run() } }, { kind: 'ghost', action: save })) : null))
  })
}

/** @param {() => Item} item @param {{ common: () => Field[], again: () => void, remove: Action, kindOf: (kind: string) => string }} o */
export function itemDetail(item, { common, again, remove, kindOf }) {
  const { handle, local } = item()
  const one = load(() => VaultService.Item({ handle }), { name: 'The item' })
  const now = () => one.value?.item ?? item()
  const reread = () => { one.reload(); again() }
  /** The name and the site first, then every field of the kind. @param {import('../../gen/vault.js').ItemResponse} read */
  const rows = (read) => {
    const own = read.values.flatMap((v) => (v.field ? [{ ...v, field: v.field }] : []))
    const text = /** @type {Record<string, string>} */ ({ label: now().label, origin: now().origin })
    return [...common().filter((f) => f.key in text && !own.some((v) => v.field.key === f.key)).map((field) => ({ field, value: text[field.key], set: true })), ...own]
  }
  return [
    h('div.dh', h('div.row.apart', h('h2', () => now().label), local ? button({ title: 'Remove', key: 'Delete', run: () => { remove.run(handle, now().label) } }, { register: false, kind: 'no', action: remove }) : null), h('p.help', () => now().origin)),
    outcome(remove),
    facts([['Kind', () => kindOf(now().kind)], ['Kept in', () => now().source], ...(item().kind === 'login' || item().identifier ? /** @type {[string, any][]} */ ([['Signs in as', () => now().identifier || 'Not said'], ['One-time codes', () => (now().otp ? 'Filled in by icebath' : 'Asked of you')]]) : [])]),
    h('div.scroll', show(one, (read) => (local ? table({
      label: 'The fields', items: () => rows(read()), key: (v) => v.field.key, open: (v) => changing(now(), v.field, v.value, v.set, reread),
      columns: [
        { title: 'Field', class: 'name', cell: (v) => () => v().field.title },
        { title: 'Value', cell: (v) => () => (!v().set ? h('span.muted', 'not set') : v().field.secret ? st('ok', 'set, never shown') : v().field.choices.find((c) => c.value === v().value)?.title ?? v().value) },
        { title: '', right: true, cell: (v) => button({ title: 'Change', run: () => changing(now(), v().field, v().value, v().set, reread) }, { small: true, kind: 'ghost' }) },
      ],
    }) : h('p.help.pad', () => `It belongs to ${now().source}, so it is changed and removed there. icebath reads the password only while it fills it in.`)), { what: 'The item' })),
  ]
}

/** @param {() => void} again */
export const removing = (again) => act('Remove the item', (/** @type {string} */ handle, /** @type {string} */ _) => VaultService.Remove({ handle }), (a) => { again(); return a.removed ? did(a.note) : noted(a.note) }, {
  confirm: (_, name) => ({ title: `Remove ${name}?`, text: 'The agent can no longer fill it in, and icebath keeps no copy of it.', yes: 'Remove', danger: true }),
})

