// The values the settings of the servers name as ${NAME}. The server says which are set and never what they are.

import { h } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { form, input } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, outcome, show, st } from '../../ui/parts.js'
import { inRow } from '../onto.js'

/** @typedef {{ name: string, by: string[], kept: boolean }} Value */

/** @param {import('./servers.js').Servers} list @param {(name: string) => import('../../gen/plugins_mcp.js').Entry | undefined} entry */
export function valuesPart(list, entry) {
  const rows = computed(() => {
    /** @type {Map<string, Value>} */
    const all = new Map((list.value?.kept ?? []).map((name) => [name, { name, by: [], kept: true }]))
    for (const s of list.value?.servers ?? []) for (const v of s.values) { const one = all.get(v) ?? { name: v, by: [], kept: false }; one.by.push(s.name); all.set(v, one) }
    return [...all.values()].sort((a, b) => a.name.localeCompare(b.name))
  })
  const names = computed(() => rows.value.map((v) => v.name).join(' '))
  const have = load(() => names.value.split(' ').filter(Boolean).map((name) => McpService.HasValue({ name })), { name: 'Which values are set' })
  const has = (/** @type {string} */ name) => have.value?.[names.value.split(' ').indexOf(name)]?.set
  const clear = act('Clear the value', (/** @type {Value} */ v) => McpService.SetValue({ name: v.name, value: '' }), () => { list.reload(); have.reload(); return did() }, {
    confirm: (v) => ({ title: `Clear ${v.name}?`, text: v.by.length ? `These servers need it: ${v.by.join(', ')}.` : 'No server uses it.', yes: 'Clear it', danger: true }) })
  const set = (/** @type {string} */ name = '') => setValue({ name, about: rows.peek().find((v) => v.name === name)?.by.flatMap((s) => entry(s)?.requires.filter((e) => e.name === name) ?? [])[0]?.prompt ?? '', done: () => { list.reload(); have.reload() } })
  return show(list, () => [
    h('div.set-h', h('p.help.grow', 'A value a server needs, such as a key. Its settings hold only the name, written as ', h('code', '${NAME}'), '.'), button({ title: 'Save a value', key: 'n', run: () => set() })),
    outcome(clear),
    table({
      label: 'Values', items: () => rows.value, key: (v) => v.name, open: (v) => set(v.name), commands: (v) => [{ title: `Change ${v.name}`, key: 'Enter', hidden: true, run: () => set(v.name) }, { title: `Clear ${v.name}`, key: 'Delete', danger: true, when: () => v.kept, run: () => { clear.run(v) } }],
      columns: [
        { title: 'Name', class: 'name', cell: (v) => () => v().name },
        { title: 'State', cell: (v) => () => { const is = has(v().name); return is === undefined ? st('', 'reading') : v().kept && is ? st('ok', 'kept here') : is ? st('ok', 'from the environment') : st('need', 'not set') } },
        { title: 'Used by', wide: true, cell: (v) => () => v().by.join(', ') || h('span.muted', 'no server') },
        { title: '', right: true, cell: (v) => h('span.row.w-ends', inRow(button({ title: 'Set', run: () => set(v().name) }, { small: true, kind: 'ghost', label: () => (has(v().name) ? 'Change' : 'Set') })), () => (v().kept ? inRow(button({ title: 'Clear', run: () => { clear.run(v()) } }, { small: true, kind: 'no', action: clear })) : null)) },
      ],
      empty: () => empty('No server needs a value', 'When the settings of a server name one, it is asked for here.', button({ title: 'Save a value', run: () => set() })),
    }),
  ], { what: 'The values' })
}

/** Asks for one value and saves it. @param {{ name: string, about: string, done: () => void }} o */
function setValue({ name, about, done }) {
  const called = signal(name), value = signal('')
  const save = act('Save the value', () => McpService.SetValue({ name: called.peek().trim(), value: value.peek() }), () => did(`${called.peek().trim()} is saved.`))
  dialog(name ? `Set ${name}` : 'Save a value', (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => !!called.value.trim() && !!value.value, run: async () => { if ((await save.run()).tone !== 'bad') { value.value = ''; done(); close() } } },
    name ? null : input({ label: 'Name', value: called, focus: true, help: 'Letters, digits and _, as the settings write it.' }),
    input({ label: 'Value', value, type: 'password', complete: 'new-password', focus: !!name, help: about || 'It goes into the keys file of this profile and is not shown again.' }))))
}
