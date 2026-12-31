// What the pages about the outside share: a choice among what the server lists, the settings of one part, and which field a refusal is about.

import { each, h, when } from '../../core/dom.js'
import { ConfigService } from '../../gen/config.js'
import { inject } from '../../core/signal.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did } from '../../link/outcome.js'
import { settingList } from '../../settingsform/form.js'
import { under } from '../../settingsform/home.js'
import { schema } from '../../settingsform/schema.js'
import { writeValue } from '../../settingsform/yaml.js'
import { VISIT } from '../../shell/layout.js'
import { button, empty, label, show } from '../../ui/parts.js'

/** @typedef {import('../../core/dom.js').Child} Child */

/**
 * The settings of some sections, and some single settings beside them, as a part of a page. It is where a key or an address that is missing is
 * filled in, right where the page says it is missing. A setting that is at home on another page is a link to it there.
 * @param {{ sections?: string[], keys?: string[], title?: string }} o
 */
export function settingsPart({ sections = [], keys = [], title = 'Its settings' }) {
  const { source, byKey } = schema(), { page } = /** @type {import('../../shell/registry.js').Visit} */ (inject(VISIT))
  const all = () => {
    const inside = sections.length ? under(sections) : []
    const beside = keys.filter((k) => !inside.some((s) => s.key === k)).flatMap((k) => byKey.value.get(k) ?? [])
    return [...beside, ...inside]
  }
  return show(source, () => when(() => all().length > 0, () => h('section.o-part', label(title), h('div.fields', settingList({ page, settings: all, label: title, empty: () => empty('No settings here') }).view))), { what: 'The settings' })
}

/**
 * Saves one setting that the page has a control of its own for. A null value takes it back to its default.
 * @param {string} title @param {(value: any) => string} said What it means, when the server only says that it was saved. @param {() => void} [after]
 */
export const saveSetting = (title, said, after = () => {}) => act(title, (/** @type {string} */ key, /** @type {any} */ value) => ConfigService.SetAll({ values: [{ key, value: writeValue(value) }] }), (a, _, value) => {
  if (stayed()) { schema().merge(a.settings); after() }
  // That it was saved is plain. What the server adds to it, such as a variable that wins over it, is not.
  return did(!a.note || /^Saved [^.]+\.$/.test(a.note) ? said(value) : a.note)
})

/**
 * The outcome of a form whose server names a field in its sentence and not in its answer: the sentence goes to the field it names or quotes.
 * @param {import('../../link/outcome.js').Outcome} o @param {{ key: string, title: string, value?: string }[]} fields value is left out for a secret.
 */
export function atField(o, fields) {
  if (o.tone !== 'bad' || o.field || !o.said) return o
  const said = o.said.toLowerCase()
  const one = fields.find((f) => f.value && f.value.length > 2 && o.said.includes(f.value)) ?? fields.filter((f) => said.includes(f.title.toLowerCase())).sort((a, b) => b.title.length - a.title.length)[0]
  return one ? { ...o, field: one.key } : o
}

/**
 * The buttons of what a thing can do now. Each stays the same button while what is around it changes, so the focus stays on it.
 * @param {() => (import('../../core/keys.js').Command & { kind?: 'go' | 'no' | 'ghost', action?: import('../../link/act.js').Action<any, any> })[]} commands
 */
export const acts = (commands) => h('div.row.acts', each(() => commands().filter((c) => c.when?.() !== false), (c) => c.title,
  (c) => { const { title, key, kind = '', action } = c.peek(); return button({ title, key, run: (e) => c.peek().run(e) }, { register: false, kind, action }) }))

/** The argument of a server's action without the profile some commands take before it. @param {string} argument */
export const withoutProfile = (argument) => argument.replace(/^@\S+\s*/, '').trim()
