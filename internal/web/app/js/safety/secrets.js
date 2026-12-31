// API key sources: the stores the server loads keys from, in the order it asks them. A store is shown with the names of what it holds. No value ever
// reaches this page: the server sends none, and what is typed here goes to the server once and is forgotten.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { effect, signal, untrack } from '../core/signal.js'
import { Action as Does, SecretService } from '../gen/secrets.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, partly } from '../link/outcome.js'
import { openOutside } from '../shell/nav.js'
import { choices, field, form, input } from '../ui/fields.js'
import { browse, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, inline, kv, note, outcome, show, st } from '../ui/parts.js'
import { settingsForm } from '../settingsform/form.js'
import { frame, tabbed } from './frame.js'

/** @typedef {import('../gen/secrets.js').Source} Store */
/** @typedef {import('../gen/secrets.js').Field} Field */
/** @typedef {import('../ui/parts.js').Mark} Mark */
/** @typedef {import('../link/act.js').Action<any, any>} Action */

/** The settings sections of the page. */
export const SECRETS = ['secrets']

/** A store that said no, in its words. @param {import('../gen/secrets.js').Refusal | null} r @param {string} [next] */
const refused = (r, next = '') => failed(r?.text ?? '', { next: r?.remedy || next })

/** @param {Store} s @returns {[Mark, string]} */
const stateOf = (s) => (!s.enabled ? ['off', 'off'] : s.error ? ['fail', 'failed'] : s.lacks ? ['need', s.needs] : ['ok', s.fills === 1 ? '1 key' : `${s.fills} keys`])

/** @param {number} i */
const ordinal = (i) => ['first', 'second', 'third', 'fourth', 'fifth'][i] ?? `after ${i} others`

/** @param {import('../shell/registry.js').Visit} visit */
export function secretsPage(visit) {
  const tab = visit.param('tab', 'stores')
  const list = load(() => SecretService.Sources({}), { name: 'The secret stores' })
  const again = () => list.reload()
  const reload = act('Load the stores again', () => SecretService.Reload({}), (a) => {
    if (stayed()) list.got(a)
    const bad = a.sources.filter((s) => s.enabled && s.error)
    return bad.length ? partly('Not every store could be loaded.', { detail: bad.map((s) => `${s.label}: ${s.error}`) }) : did('Every store that is on was loaded again.')
  })
  const order = act('Change the order', (/** @type {string[]} */ names) => SecretService.Reorder({ names }), (a) => { again(); return did(a.note) }, { confirm: (names) => ({
    title: 'Ask the stores in this order?', text: 'When two stores have the same key, the one that is asked first gives it.', yes: 'Use this order', danger: true,
    body: () => h('ol.orderlist', names.map((n) => h('li', list.peek()?.sources.find((s) => s.name === n)?.label ?? n))) }) })
  /** The order with one store moved, null when the server would not keep it: stores that map each key are always asked before the others. @param {Store} s @param {number} by */
  const moved = (s, by) => {
    const all = list.value?.sources ?? [], at = all.findIndex((x) => x.name === s.name), other = all[at + by]
    if (!other || other.shape !== s.shape) return null
    const names = all.map((x) => x.name)
    names.splice(at + by, 0, ...names.splice(at, 1))
    return names
  }
  return frame({
    title: 'API key sources', about: 'Where the server loads your keys from',
    actions: button({ title: 'Load them again', key: 'r', run: () => { reload.run() } }, { action: reload }),
    main: tabbed({ label: 'API key sources', value: tab, options: () => [
      { value: 'stores', title: 'Stores', view: () => h('div.tabbed', outcome(reload), outcome(order), show(list, (now) => [
        () => now().conflicts.map((line) => note('warn', inline(line))),
        browse({
          label: 'Secret stores', items: () => now().sources, key: (s) => s.name, chosen: visit.item, need: (s) => s.enabled && !!(s.error || s.lacks),
          row: (s) => [h('b', () => s().label), () => st(...stateOf(s())), h('span.muted', () => `asked ${ordinal(now().sources.findIndex((x) => x.name === s().name))}`)],
          detail: (s) => store(s, again, { moved, order }),
          empty: () => empty('This server has no secret stores'),
        })], { what: 'The secret stores' })) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ] }),
  })
}

/** What a store holds, by name, with what became of each at the last load. @param {Store} s @returns {{ key: string, mark: Mark, word: string, reference: string }[]} */
function heldBy(s) {
  /** @type {[string[], Mark, string][]} */
  const kinds = [[s.applied, 'ok', 'loaded'], [s.existing, 'on', 'set elsewhere already'], [s.claimed, 'on', 'another store gives it'], [s.protected, 'off', 'icebath keeps it'], [s.invalid, 'fail', 'not a valid name']]
  const known = new Map(kinds.flatMap(([names, mark, word]) => names.map((key) => [key, { key, mark, word, reference: s.bindings.find((b) => b.variable === key)?.reference ?? '' }])))
  for (const b of s.bindings) if (!known.has(b.variable)) known.set(b.variable, { key: b.variable, mark: s.enabled ? 'warn' : 'off', word: s.enabled ? 'not loaded' : 'the store is off', reference: b.reference })
  return [...known.values()]
}

/** @param {() => Store} s @param {() => void} again @param {{ moved: (s: Store, by: number) => string[] | null, order: Action }} place */
function store(s, again, { moved, order }) {
  const { name, label, shape, facts: about } = untrack(s), mapped = shape === 'mapped'
  const settle = (/** @type {{ note: string }} */ a) => { again(); return did(a.note) }
  const turn = act(`Change ${label}`, (/** @type {boolean} */ on) => SecretService.Switch({ name, on }), settle, { confirm: (on) => (on
    ? { title: `Load keys from ${label}?`, text: 'What it holds becomes part of the environment of this profile, and the agent\'s tools can use it.', yes: 'Turn it on', danger: true }
    : { title: `Turn ${label} off?`, text: 'Keys that come from it are missing from then on. Its settings and its token stay.', yes: 'Turn it off', danger: true }) })
  const check = act('Test it', () => SecretService.Check({ name }), (a) => {
    if (a.skipped) return nothing(a.skipped, { next: a.remedy })
    if (!a.passed) return refused(a.refusal, a.remedy)
    const said = [a.identity ? `Signed in as ${a.identity}.` : 'It works.', a.note].filter(Boolean).join(' ')
    return a.warnings.length ? partly(said, { detail: a.warnings, next: a.remedy }) : did(said, { next: a.remedy })
  })
  const forget = act('Remove the token', () => SecretService.Forget({ name }), settle, { confirm: () => ({ title: `Remove the token of ${label}?`, text: `It is removed from ${untrack(s).envPath}. It cannot be shown or brought back.`, yes: 'Remove it', danger: true }) })
  const unbind = act('Remove the key', (/** @type {string} */ variable) => SecretService.Unbind({ name, variable }), settle, { confirm: (variable) => ({ title: `Stop loading ${variable}?`, text: `The item in ${label} stays.`, yes: 'Stop loading it', danger: true }) })
  /** @typedef {ReturnType<typeof heldBy>[number]} Held */
  /** @type {import('../ui/list.js').Column<Held>[]} */
  const columns = [{ title: 'Key', class: 'name', cell: (k) => () => k().key }, { title: 'State', cell: (k) => () => st(k().mark, k().word) }]
  if (mapped) columns.push({ title: 'Comes from', wide: true, cell: (k) => h('code', () => k().reference) }, { title: '', right: true, cell: (k) => h('span.row.rowacts',
    h('button.btn.sm.ghost', { type: 'button', tabindex: -1, onclick: () => binding(untrack(s), again, untrack(k).key, untrack(k).reference) }, 'Change'), h('button.btn.sm.ghost', { type: 'button', tabindex: -1, onclick: () => { unbind.run(untrack(k).key) } }, 'Remove')) })
  const mover = (/** @type {string} */ title, /** @type {number} */ by) => when(() => !!moved(s(), by), () => button({ title, run: () => { const names = moved(untrack(s), by); if (names) order.run(names) } }, { small: true, action: order }))
  return h('div.scroll',
    h('div.dh', h('div.row.apart', h('h2', label), h('div.row.acts', button({ title: 'Set it up', run: () => settingUp(untrack(s), again) }, { kind: untrack(s).lacks ? 'go' : '' }),
      when(() => s().enabled, () => button({ title: 'Turn it off', run: () => { turn.run(false) } }, { kind: 'no', action: turn }), () => button({ title: 'Turn it on', run: () => { turn.run(true) } }, { action: turn })), button({ title: 'Test it', run: () => { check.run() } }, { kind: 'ghost', action: check }))),
    h('p.help', mapped ? 'Each key is mapped to one item of the store.' : 'Everything in it is loaded under its own name.')),
    outcome(turn), outcome(check), outcome(forget), outcome(unbind),
    () => (s().error ? note('need', h('strong', s().error), ' ', s().remedy) : s().lacks ? note('warn', s().lacks) : null), () => s().warnings.map((w) => note('warn', w)),
    facts([['State', () => st(...stateOf(s()))], ...about.map((f, i) => /** @type {[string, any]} */ ([f.label, () => s().facts[i]?.value ?? f.value]))]),
    h('div.pad.stack',
      h('div', h('div.row.apart', h('b', 'What it holds'), h('div.row', button({ title: 'See what the next load does', run: () => previewing(untrack(s), again) }, { small: true, kind: 'ghost' }), mapped ? button({ title: 'Add a key', key: 'n', run: () => binding(untrack(s), again) }, { small: true }) : null)),
        table({
          label: `Keys of ${label}`, items: () => heldBy(s()), key: (k) => k.key, columns,
          commands: (k) => (mapped && k.reference ? [{ title: 'Change the key', key: 'e', run: () => binding(untrack(s), again, k.key, k.reference) }, { title: 'Stop loading it', key: 'Delete', danger: true, run: () => { unbind.run(k.key) } }] : []),
          empty: () => h('p.help', () => (s().enabled ? 'It gave no keys at the last load.' : 'Nothing is loaded while it is off.')),
        })),
      when(() => !!s().tokenEnv, () => h('div', h('div.label', 'Its token'), h('div.row.apart.line', h('div', () => st(s().tokenSet ? 'ok' : 'off', s().tokenSet ? 'Set' : 'Not set'), h('p.help', 'Read from ', h('code', () => s().tokenEnv), '. ', () => s().tokenHelp)),
        h('div.row', button({ title: 'Save a token', run: () => token(untrack(s), again) }, { small: true }), when(() => s().tokenSet, () => button({ title: 'Remove', run: () => { forget.run() } }, { small: true, kind: 'no', action: forget })))))),
      h('div.row.acts', mover('Ask it earlier', -1), mover('Ask it later', 1), when(() => !!s().docs, () => button({ title: 'Open its guide', run: () => openOutside(untrack(s).docs) }, { small: true, kind: 'ghost' })))))
}

/** The choice that lets the person type a value of their own. No store has a value like it. */
const TYPED = '\u0000'

/** The form a store is set up with. The server says which fields there are. @param {Store} s @param {() => void} again */
function settingUp(s, again) {
  /** What was typed. It is in memory alone and goes with the dialog. @type {Map<string, import('../core/signal.js').Signal<string>>} */
  const typed = new Map()
  /** The fields the person changed. The others keep what is saved. @type {Set<string>} */
  const touched = new Set()
  const edits = signal(0)
  const values = () => Object.fromEntries([...touched].map((k) => [k, typed.get(k)?.peek() ?? '']))
  const forget = () => { for (const v of typed.values()) v.value = '' }
  dialog(`Set up ${s.label}`, (close) => {
    const shown = load(() => SecretService.SetupForm({ name: s.name }), { name: 'How the store is set up' })
    // The choices follow what is typed, such as the projects a token sees.
    const look = act('List the choices', () => SecretService.SetupForm({ name: s.name, values: values() }), (a) => { if (stayed()) shown.got(a); return did() })
    const resting = settled(() => edits.value, 700)
    effect(() => { if (resting.value) untrack(() => { if (shown.peek()?.fields.some((f) => f.choices.length || f.note || f.refusal)) look.run() }) })
    const setup = act(`Set up ${s.label}`, () => SecretService.Setup({ name: s.name, values: values() }), (a) => {
      if (!a.done) return refused(a.refusal)
      again()
      const lines = [a.identity ? `Signed in as ${a.identity}.` : '', a.savedToken ? `The token is in ${a.envPath}.` : a.envToken ? `It uses the token in ${a.tokenEnv}.` : '', ...(a.preview?.outcomes ?? []).map((o) => `${o.name}: ${o.said}`), ...(a.preview?.warnings ?? [])]
      return a.preview?.warnings.length ? partly(a.note || `${s.label} is on.`, { detail: lines }) : did(a.note || `${s.label} is on.`, { detail: lines })
    }, { confirm: () => ({ title: `Turn ${s.label} on with this?`, text: 'icebath tries it, saves it, and loads what the store holds into the environment of this profile. The agent\'s tools can use it then.', yes: 'Set it up', danger: true }) })
    const ready = (/** @type {Field[]} */ fields) => { edits.value; return fields.every((f) => !f.required || (touched.has(f.key) ? !!typed.get(f.key)?.value : f.set)) }
    const run = async () => { const o = await setup.run(); if (o.tone !== 'bad' && !o.error) { close(); tell({ tone: o.tone, said: o.said, detail: o.detail }) } }
    const list = (/** @type {() => Field[]} */ fields, /** @type {boolean} */ advanced) => each(() => fields().filter((f) => f.advanced === advanced), (f) => f.key, (f) => one(f))
    return h('div.confirm', show(shown, (now) => when(() => now().fields.length > 0, () => form({ action: setup, submit: 'Set it up', cancel: close, ready: () => ready(now().fields), run }, list(() => now().fields, false),
      when(() => now().fields.some((f) => f.advanced), () => h('details', h('summary', 'More'), h('div.form', list(() => now().fields, true)))), outcome(look)), () => h('p.prose', () => inline(now().note))), { what: 'How the store is set up' }))
  }, { onclose: forget })

  /** @param {{ readonly value: Field, peek(): Field }} f */
  function one(f) {
    const { key, title, secret, value, choices: offered } = f.peek()
    const text = typed.get(key) ?? signal(secret ? '' : value)
    typed.set(key, text)
    const bound = { get value() { return text.value }, set value(v) { text.value = v; touched.add(key); edits.update((n) => n + 1) } }
    // A saved value that is none of the choices is shown as it is.
    const own = signal(!!value && offered.length > 0 && !offered.some((c) => c.value === value))
    const listed = () => f.value.choices.filter((c) => !c.typed)
    const picks = { get value() { return listed().some((c) => c.value === text.value) ? text.value : listed().find((c) => c.current)?.value ?? '' }, set value(v) { if (v === TYPED) own.value = true; else bound.value = v } }
    return h('div', when(() => f.value.choices.length > 0 && !own.value,
      () => field({ label: title, help: () => f.value.about }, (tied) => choices({ tied, value: picks, options: () => [...listed().map((c) => ({ value: c.value, title: c.about ? `${c.title} (${c.about})` : c.title })), { value: TYPED, title: f.value.choices.find((c) => c.typed)?.title ?? 'Another value' }] })),
      () => input({ label: title, value: bound, type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off', placeholder: secret && f.peek().set ? 'Set. Type to replace it' : '', help: () => f.value.about })),
    () => (f.value.note ? h('p.help', inline(f.value.note)) : null), () => (f.value.refusal ? h('p.e', st('fail', 'Refused', { bare: true }), h('span', `${f.value.refusal.text} ${f.value.refusal.remedy}`)) : null))
  }
}

/** Saves a token alone. @param {Store} s @param {() => void} again */
function token(s, again) {
  const text = signal(''), verify = signal(true)
  const save = act('Save the token', () => SecretService.SaveToken({ name: s.name, token: text.peek(), verify: verify.peek() }), (a) => {
    if (!a.saved) return refused(a.refusal, a.remedy)
    again()
    const said = [`The token is in ${a.envPath}.`, a.identity ? `Signed in as ${a.identity}.` : '', a.note, a.disabled ? 'The store is off, so it is used once you turn it on.' : ''].filter(Boolean).join(' ')
    return a.warnings.length ? partly(said, { detail: a.warnings, next: a.remedy }) : did(said, { next: a.remedy })
  }, { confirm: () => ({ title: `Save this token for ${s.label}?`, text: s.tokenSet ? 'It takes the place of the one that is saved, which cannot be brought back.' : 'icebath can read what the token opens from then on.', yes: 'Save it', danger: true }) })
  dialog(`The token of ${s.label}`, (close) => h('div.confirm', form({ action: save, submit: 'Save it', cancel: close, ready: () => !!text.value, run: async () => { const o = await save.run(); if (o.tone !== 'bad' && !o.error) { close(); tell({ tone: o.tone, said: o.said, detail: o.detail, next: o.next }) } } },
    input({ label: 'Token', value: text, type: 'password', complete: 'new-password', focus: true, help: s.tokenHelp }),
    h('label.row', h('input', { type: 'checkbox', checked: () => verify.value, onchange: (/** @type {any} */ e) => { verify.value = e.target.checked } }), h('span.help', 'Save it only if the store accepts it')))), { onclose: () => { text.value = '' } })
}

/** Maps a key to an item of a store, or changes the mapping. @param {Store} s @param {() => void} again @param {string} [variable] @param {string} [reference] */
function binding(s, again, variable = '', reference = '') {
  const name = signal(variable), from = signal(reference)
  /** The name the store has the key under. A rename goes before a new place, so it changes in between. */
  let was = variable
  const settle = (/** @type {{ note: string }} */ a) => { again(); return did(a.note) }
  const confirm = () => ({ title: `Load ${name.peek().trim()} from ${s.label}?`, text: 'The agent\'s tools can use it from then on.', yes: 'Load it', danger: true })
  const bind = act('Map the key', () => SecretService.Bind({ name: s.name, variable: name.peek().trim(), reference: from.peek().trim(), add: !variable }), settle, { confirm })
  const rename = act('Rename the key', () => SecretService.Rename({ name: s.name, variable: was, to: name.peek().trim() }), settle, { confirm })
  dialog(variable ? `Change ${variable}` : 'Add a key', (close) => {
    const run = async () => {
      const to = name.peek().trim()
      let o = null
      if (was && to !== was) { o = await rename.run(); if (o.tone === 'bad' || o.error) return; was = to }
      if (from.peek().trim() !== reference) { o = await bind.run(); if (o.tone === 'bad' || o.error) return }
      close()
      if (o) tell({ said: o.said, tone: o.tone })
    }
    return h('div.confirm', form({ action: bind, submit: variable ? 'Change it' : 'Add it', cancel: close, ready: () => !!name.value.trim() && !!from.value.trim() && (name.value.trim() !== variable || from.value.trim() !== reference), run },
      input({ label: 'Name of the key', value: name, focus: true, placeholder: 'OPENAI_API_KEY', help: 'The environment variable it is loaded into.' }), input({ label: 'Where it is in the store', value: from, placeholder: s.example, help: s.find }), outcome(rename)))
  })
}

/** What the next load of a store does with each key, and doing it now. @param {Store} s @param {() => void} again */
function previewing(s, again) {
  const found = signal(/** @type {import('../gen/secrets.js').PreviewResponse | null} */ (null))
  const look = act('Look at the next load', () => SecretService.Preview({ name: s.name }), (a) => { found.value = a; return a.warnings.length ? partly('', { detail: a.warnings }) : did() })
  const apply = act('Load it now', () => SecretService.Preview({ name: s.name, apply: true }), (a) => { found.value = a; again(); return a.warnings.length ? partly('It was loaded.', { detail: a.warnings }) : did('It was loaded.') }, { confirm: () => ({ title: `Load ${s.label} now?`, text: 'The keys go into the environment of this profile at once.', yes: 'Load it', danger: true }) })
  /** @type {Record<string, Mark>} */
  const marks = { [Does.EXPORT]: 'ok', [Does.OVERRIDE]: 'warn', [Does.EXPORTED]: 'done', [Does.OVERRODE]: 'done', [Does.UNRESOLVED]: 'fail', [Does.SKIP_INVALID]: 'fail' }
  dialog(`The next load of ${s.label}`, (close) => h('div.confirm', when(() => look.pending.value, () => st('run', 'Reading the store')), outcome(look), outcome(apply),
    () => (found.value ? (found.value.outcomes.length ? kv(found.value.outcomes.map((o) => [o.name, st(marks[o.action] ?? 'off', o.said)])) : h('p.help', 'The store holds nothing.')) : null),
    h('div.row.acts', button({ title: 'Close', run: close }, { focus: true }), when(() => !!found.value?.outcomes.length, () => button({ title: 'Load it now', run: () => { apply.run() } }, { kind: 'no', action: apply })))))
  look.run()
}
