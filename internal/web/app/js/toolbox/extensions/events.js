// What extensions send to the programs that are connected, as it arrives.

import { h } from '../../core/dom.js'
import { computed, effect, signal } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { here } from '../../link/here.js'
import { live } from '../../link/live.js'
import { choices } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { button, empty, note, show, st } from '../../ui/parts.js'
import { known } from './shared.js'

/** @typedef {import('../../gen/extensions.js').ExtensionEvent & { n: number }} Seen */

const MOST = 300

export function events() {
  const of = signal(''), seen = signal(/** @type {Seen[]} */ ([])), lost = signal(0)
  let n = 0
  const stream = live(() => ExtensionService.Events({ names: of.value ? [`${of.value}.`] : [] }), { start: () => 0, take: (held) => held + 1, name: 'The events', each: (m) => {
    if (m.dropped) lost.value += m.dropped
    if (m.sequence) seen.value = [{ ...m, n: ++n }, ...seen.peek()].slice(0, MOST)
  } })
  let at = here.at
  effect(() => { here.profile.value; if (here.at !== at) { at = here.at; seen.value = []; lost.value = 0 } })
  const rows = computed(() => seen.value.filter((e) => !of.value || e.extension === of.value))
  return h('div.tabfill', h('div.set-h.filters', choices({ value: of, label: 'Extension', options: () => [{ value: '', title: 'Every extension' }, ...(known().value?.extensions ?? []).map((e) => ({ value: e.name, title: e.title }))] }), st('run', 'Listening'), h('span.grow'), button({ title: 'Clear', run: () => { seen.value = [] } }, { small: true, disabled: () => !seen.value.length })),
    () => (lost.value ? note('warn', `${lost.value} came faster than they could be sent and are missing here.`) : null),
    h('div.scroll', show(stream, () => table({
      label: 'Events', items: () => rows.value, key: (e) => String(e.n),
      columns: [
        { title: 'When', width: '140px', cell: (e) => () => e().at?.toLocaleTimeString() ?? '' }, { title: 'Extension', class: 'name', width: '170px', cell: (e) => () => e().extension }, { title: 'Event', width: '190px', cell: (e) => () => e().event },
        { title: 'What it carries', cell: (e) => () => h('span.payload', e().payload ? JSON.stringify(e().payload).slice(0, 2000) : '') }],
      empty: () => empty('Nothing was sent yet', 'What an extension tells the programs that are connected shows here while this is open.'),
    }), { what: 'The events' })))
}
