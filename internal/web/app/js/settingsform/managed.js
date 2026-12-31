// Settings a feature manages with calls of its own in place of the settings service. They look and work like every other setting: what the
// editor changes is turned into the feature's calls.

import { effect, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { actingIn, here, stayed } from '../link/here.js'
import { did, failed, leftBehind } from '../link/outcome.js'
import { show } from '../ui/parts.js'
import { editor } from './editors.js'
import { schema } from './schema.js'
import { same, tableEditor, taken } from './table.js'
import { keyParts, parseValue, writeValue } from './yaml.js'

/** @typedef {import('./editors.js').Use} Use */
/** @typedef {import('./schema.js').Setting} Setting */
/** @typedef {import('../link/outcome.js').Outcome} Outcome */
/** @typedef {import('../link/schema.js').Unary<any, any>} Unary */

/** The fields of an entry under the names a message has: base_url is baseUrl. A masked secret is left out, which keeps the one that is saved. @param {any} entry */
export const camel = (entry) => Object.fromEntries(Object.entries(entry ?? {}).filter(([, v]) => v !== null && v !== untrack(schema().mask)).map(([k, v]) => [k.replace(/_(\w)/g, (_, c) => c.toUpperCase()), v]))
/** The fields of a message under the names the settings have, without its name and what is empty. @param {any} message */
export const snake = (message) => Object.fromEntries(Object.entries(message).filter(([k, v]) => k !== 'name' && v !== '' && v !== null).map(([k, v]) => [k.replace(/[A-Z]/g, (c) => `_${c.toLowerCase()}`), v]))

/** Says that a change with several steps was not finished. @param {import('../link/here.js').At} at @param {string} title */
const behind = (at, title) => { const o = leftBehind(at, title); tell({ tone: o.tone, said: o.said }); return o }

/** Reads a setting again after a feature changed it. */
const reading = () => act('Read the setting', (/** @type {string} */ key) => ConfigService.Get({ key }), (a) => { schema().merge([a.setting]); return did() })

/**
 * An editor for Place.editors: one value the feature saves with one call. The setting is edited as its kind says, and call describes what saves
 * the value. A null value is the default.
 * @param {(value: any) => Unary} call
 * @param {(answer: any) => string} [said] What the server said about it, when it says something.
 * @returns {(use: Use) => import('../core/dom.js').Child}
 */
export const managedValue = (call, said = () => '') => (given) => {
  const { key, title } = untrack(given.setting)
  const setting = () => ({ ...given.setting(), custom: false })
  const read = reading()
  const save = act(`Save ${title}`, (/** @type {any} */ value) => call(value), (a) => did(said(a)))
  effect(() => { save.outcome.value })
  /** @param {any} value @param {boolean} [quiet] @returns {Promise<Outcome>} */
  const to = async (value, quiet) => {
    const at = actingIn()
    while (save.running) await save.running
    if (at !== here.at) return behind(at, title)
    const s = untrack(setting), before = s.changed ? parseValue(s.value) : null
    given.problem.value = ''
    const o = await save.run(value)
    if (at !== here.at) return o
    await read.run(key)
    if (o.tone === 'bad') given.problem.value = o.said
    else tell({ tone: 'good', said: o.said || (quiet ? 'It is as it was before.' : `Saved ${title}.`), undo: quiet ? undefined : () => { to(before, true) } })
    return o
  }
  return editor({ setting, problem: given.problem, pending: () => save.pending.value, idle: async () => { while (save.running) await save.running }, save: (changes) => to(parseValue(changes[0].value)), reset: () => to(null) })
}

/**
 * An editor for Place.editors: a table the feature lists and changes one entry at a time.
 * @param {object} calls
 * @param {() => Unary} calls.list
 * @param {(answer: any) => any[]} calls.entries The entries of the answer, each a message with a name.
 * @param {(entry: any) => any} [calls.fields] The fields of an entry as the settings have them: snake when it is left out.
 * @param {(name: string, entry: any, before: any) => Unary | Unary[]} calls.save Saves an entry. before is what it was, undefined for a new one.
 * @param {(answer: any) => string} calls.named The name the feature gave what it saved, which may differ from the one that was typed.
 * @param {(name: string) => Unary} calls.remove
 * @param {(from: string, to: string) => Unary} [calls.rename] Without it a rename saves the entry under its new name and removes the old one.
 * @returns {(use: Use) => import('../core/dom.js').Child}
 */
export const managedTable = ({ list, entries, fields = snake, save: saving, named, remove: removing, rename: renaming }) => (given) => {
  const { key, title } = untrack(given.setting)
  const source = load(list, { name: title })
  /** @returns {Record<string, any>} */
  const table = () => Object.fromEntries((source.value ? entries(source.value) : []).map((e) => [e.name, fields(e)]))
  const setting = () => ({ ...given.setting(), value: writeValue(table()) })
  const save = act('Save the entry', (/** @type {Unary} */ call) => call, (a) => ({ ...did(), subject: named(a) }))
  const remove = act('Remove the entry', (/** @type {string} */ name) => removing(name), () => did())
  const rename = act('Rename the entry', (/** @type {string} */ from, /** @type {string} */ to) => /** @type {NonNullable<typeof renaming>} */ (renaming)(from, to), (a) => ({ ...did(), subject: named(a) }))
  const read = reading()
  const now = act(`Read ${title}`, () => list(), (a) => { if (stayed()) source.got(a); return did() })
  effect(() => { save.outcome.value; remove.outcome.value; rename.outcome.value; now.outcome.value })
  const pending = () => save.pending.value || remove.pending.value || rename.pending.value
  /** @type {Promise<any>} */
  let last = Promise.resolve()
  const idle = async () => { await last }
  /**
   * Makes one change after the other, each from the table the server has by then. A change made from an older table would take back what was
   * saved in between.
   * @param {() => Promise<Outcome>} change @param {import('../link/here.js').At} [at] @returns {Promise<Outcome>}
   */
  const inTurn = (change, at = actingIn()) => (last = last.catch(() => {}).then(async () => {
    if (at !== here.at) return behind(at, title)
    const o = await now.run()
    return at !== here.at ? behind(at, title) : o.tone === 'bad' ? o : change()
  }))

  /** @param {string} name @param {any} entry @param {any} before @returns {Promise<Outcome>} */
  const put = async (name, entry, before) => {
    let o = { ...did(), subject: name }
    const { at } = here
    for (const call of [saving(name, entry, before)].flat()) {
      if (at !== here.at) break
      o = await save.run(call)
      if (o.tone === 'bad') break
    }
    return o
  }
  const again = async () => { await now.run(); await read.run(key) }

  /**
   * Brings the server from the table it has to another one. An entry goes only once everything else is saved, and never under a name that was
   * saved just now: the feature may write two names the same way.
   * @param {Record<string, any>} next @param {boolean} [quiet] @returns {Promise<Outcome>}
   */
  const reach = async (next, quiet) => {
    const before = untrack(table), kept = new Set(), at = here.at
    /** @type {Outcome} */
    let o = did()
    for (const [name, entry] of Object.entries(next)) {
      if (o.tone === 'bad' || JSON.stringify(before[name]) === JSON.stringify(entry)) { kept.add(name); continue }
      o = await put(name, entry, before[name])
      if (at !== here.at) return behind(at, title)
      kept.add(o.subject || name)
    }
    const saved = o
    for (const name of Object.keys(before)) if (o.tone !== 'bad' && !(name in next) && !kept.has(name)) {
      o = await remove.run(name)
      if (at !== here.at) return behind(at, title)
    }
    await again()
    if (o.tone === 'bad') return o
    if (!quiet) tell({ tone: 'good', said: `Saved ${title}.`, undo: secret(before, next) ? undefined : () => { inTurn(() => reach(before, true)) } })
    return { ...o, field: saved.subject ?? '' }
  }
  /** Whether an entry that goes had a secret, which nobody can bring back. @param {Record<string, any>} before @param {Record<string, any>} next */
  const secret = (before, next) => Object.entries(before).some(([name, e]) => !(name in next) && Object.values(e).includes(untrack(schema().mask)))

  /** @param {import('../core/signal.js').Signal<string>} problem @returns {Use['save']} */
  const saver = (problem) => async (changes) => {
    problem.value = ''
    const o = await inTurn(() => {
      let next = { ...untrack(table) }
      for (const { key: at, value } of changes) {
        const [name, ...field] = keyParts(at.slice(key.length)).slice(1), v = parseValue(value)
        if (!name) next = v ?? {}
        else if (field.length) { next[name] = { ...next[name], [field.join('.')]: v }; if (v === null) delete next[name][field.join('.')] }
        else if (v === null) delete next[name]
        else next[name] = v
      }
      return reach(next)
    })
    if (o.tone === 'bad') problem.value = o.said
    return o
  }
  /** @param {() => Setting} of @param {import('../core/signal.js').Signal<string>} problem @returns {Use} */
  const using = (of, problem) => { const save = saver(problem); return { setting: of, problem, pending, idle, save, reset: () => save([{ key: untrack(of).key, value: 'null' }]) } }
  return show(source, () => tableEditor({
    ...using(setting, given.problem),
    inner: (field) => using(field, signal('')),
    async rename(from, to) {
      /** @type {any} */
      let entry
      const o = await inTurn(async () => {
        const { [from]: it, ...rest } = untrack(table)
        entry = it
        if (Object.keys(rest).some((name) => same(name, to))) return failed(taken(to))
        if (!renaming) return reach({ ...rest, [to]: it })
        const done = await rename.run(from, to)
        await again()
        return { ...done, field: done.subject ?? '' }
      })
      if (o.tone === 'bad') given.problem.value = o.said
      else if (!renaming && o.field !== from && Object.values(entry ?? {}).includes(untrack(schema().mask))) tell({ tone: 'warn', said: `${o.field || to} has everything ${from} had but its saved key, which cannot be read back. Set the key again.` })
      return o
    },
  }), { what: title })
}
