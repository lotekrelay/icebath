// Lists that are empty, that fill by themselves while the person does something else, and that load late.
import { h } from '../core/dom.js'
import { onCleanup, signal } from '../core/signal.js'
import { did } from '../link/outcome.js'
import { act } from '../link/act.js'
import { ProfileService } from '../gen/profile.js'
import { layout, pageHead } from '../shell/layout.js'
import { form, input } from '../ui/fields.js'
import { browse, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, show, skeleton } from '../ui/parts.js'

/** A list with a field above it. The field opens the page again when it is sent, and a button there adds an item a moment later. */
const filling = (title, list) => (visit) => {
  const items = signal([]), said = signal(''), name = signal(''), renamed = signal(0)
  let last = 0, timer = 0
  onCleanup(() => clearTimeout(timer))
  const add = (what) => { items.update((all) => [...all, { id: `${++last}`, title: what }]) }
  const remove = (id) => { items.update((all) => all.filter((i) => i.id !== id)) }
  const make = act('Make it', () => ProfileService.List({}), () => { add(name.peek()); return did() })
  const ask = () => dialog('A new one', (close) => form({ action: make, submit: 'Make it', cancel: close, run: async () => { if ((await make.run()).tone !== 'bad') close() } }, input({ label: 'Name', value: name, focus: true })))
  return layout({ head: pageHead({ title }), main: [
    h('form.pad', { onsubmit: (e) => { e.preventDefault(); visit.go('') } }, input({ label: 'Say', value: said }), h('p', () => `Renamed ${renamed.value} times.`),
      button({ title: 'Add one soon', run: () => { timer = setTimeout(() => add('Came by itself'), 3000) } })),
    list({
      label: title, items: () => items.value, key: (i) => i.id, visit,
      commands: (i) => [{ title: 'Rename', key: 'r', run: () => { renamed.value++ } }, { title: 'Remove', key: 'Delete', danger: true, run: () => remove(i.id) }],
      empty: () => empty('None', h('a', { href: '#why' }, 'Why is that?'), button({ title: 'New', key: 'n', run: () => add('Made by hand') }, { focus: true }), button({ title: 'Ask for a name', key: 'q', run: ask })),
    })] })
}

const beside = ({ visit, ...o }) => browse({ ...o, focus: true, chosen: visit.item, row: (i) => h('b', () => i().title),
  detail: (i) => h('div.pad', h('h2', () => i().title), button({ title: 'Take it away', run: () => o.commands(i())[1].run() })) })
const lines = ({ visit: _, ...o }) => table({ ...o, open: (i) => o.commands(i)[0].run(), columns: [{ title: 'Name', class: 'name', cell: (i) => () => i().title }] })

/** A list that comes a moment after its page, with a field below it that wants the focus too. */
const late = (title, list) => (visit) => {
  const items = signal(undefined), below = signal('')
  const timer = setTimeout(() => { items.value = [{ id: 'a', title: 'The late one' }] }, 3000)
  onCleanup(() => clearTimeout(timer))
  return layout({ head: pageHead({ title }), main: [list(items, visit), h('div.pad', input({ label: 'Below', value: below, focus: true }))] })
}
const plain = (items, visit, none) => browse({ label: 'Late', items, key: (i) => i.id, chosen: visit.item, focus: true, row: (i) => h('b', () => i().title), detail: (i) => h('h2', () => i().title), empty: none })

export const emptyPages = [
  { id: 'empty-list', title: 'Empty list', view: filling('Empty list', beside) },
  { id: 'empty-table', title: 'Empty table', view: filling('Empty table', lines) },
  { id: 'late-list', title: 'Late list', view: late('Late list', (items, visit) => plain(() => items.value ?? [], visit, () => empty('Not yet'))) },
  { id: 'late-offer', title: 'Late list with an offer', view: late('Late list with an offer', (items, visit) => plain(() => items.value ?? [], visit, () => empty('Not yet', '', button({ title: 'New', run: () => {} }, { focus: true })))) },
  { id: 'late-read', title: 'Late read', view: late('Late read', (items, visit) => show({ get value() { return items.value }, get state() { return items.value ? 'ready' : 'loading' } }, (now) => plain(now, visit),
    { loading: () => h('div', { 'data-focus': true }, skeleton()) })) },
]
