// The memory services beside the notes: which one is used, what each needs, and setting one up.

import { h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { signal } from '../../core/signal.js'
import { MemoryService } from '../../gen/memory.js'
import { act } from '../../link/act.js'
import { did, partly } from '../../link/outcome.js'
import { form, input } from '../../ui/fields.js'
import { browse } from '../../ui/list.js'
import { button, empty, facts, label, note, outcome, show, st } from '../../ui/parts.js'

/** @typedef {import('../../gen/memory.js').Service} Service */

/** @param {Service} s @returns {[import('../../ui/parts.js').Mark, string]} */
const standing = (s) => (s.active ? (s.lacks ? ['need', 'needs something'] : ['ok', 'in use']) : ['off', 'not used'])
/** @param {string} title @param {any} value @returns {[string, any]} */
const fact = (title, value) => [title, value]

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./notes.js').Source} state */
export function services(visit, state) {
  const chosen = visit.param('service')
  /** @param {{ missing: string[], message: string }} a */
  const went = (a) => { state.reload(); return a.missing.length ? partly(a.message) : did(a.message) }
  const stop = act('Use the notes alone', () => MemoryService.Setup({ service: '' }), went, { confirm: () => ({ title: 'Stop using the memory service?', text: 'The agent keeps its own notes. What the service holds stays with it.', yes: 'Stop using it' }) })
  return show(state, (now) => [
    outcome(stop),
    when(() => now().services.length > 0, () => h('div.w-within', browse({
      label: 'Memory services', items: () => now().services, key: (s) => s.name, chosen, focus: true, need: (s) => s.active && !!s.lacks,
      row: (s) => [h('b.clip', () => s().title), st(() => standing(s())[0], () => standing(s())[1]), h('span.muted.clip', () => s().hint)],
      detail: (s) => service(s, stop, went),
    })), () => empty('No memory service is there', 'The agent keeps its notes in files. A memory service remembers more beside them, and an extension brings one.', h('a.btn', { href: address('extensions') }, 'Go to the extensions'))),
    when(() => now().offers.length > 0, () => h('div.pad.stack', label('More you could add'), () => now().offers.map((o) => h('div.line.row.apart', h('span', h('b', o.title), h('span.muted', o.off ? ' is installed and turned off' : ' is not installed')), h('span.row', h('code', o.install), h('a.btn.sm', { href: address('extensions', o.name) }, o.off ? 'Turn it on' : 'Get it')))))),
  ], { what: 'The memory services' })
}

/** @param {() => Service} s @param {import('../../link/act.js').Action<any, any>} stop @param {(a: any) => import('../../link/outcome.js').Outcome} went */
function service(s, stop, went) {
  const typed = new Map(s().fields.map((f) => [f.key, signal(f.secret ? '' : f.value)]))
  const now = (/** @type {string} */ key) => s().fields.find((f) => f.key === key)
  /** What the person changed: a secret they typed, and every other setting that is not what it was. */
  const given = () => Object.fromEntries([...typed].map(([key, v]) => /** @type {[string, string]} */ ([key, v.value])).filter(([key, v]) => (now(key)?.secret ? v !== '' : v !== now(key)?.value)))
  const use = act('Use this service', () => MemoryService.Setup({ service: s().name, values: given() }), went)
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().title), st(() => standing(s())[0], () => standing(s())[1])), when(() => s().active, () => button({ title: 'Stop using it', run: () => { stop.run() } }, { kind: 'no', action: stop }))), h('p.help', () => s().about)),
    () => facts([fact('Setup', s().hint), ...(s().program ? [fact('Its program', s().installed ? `${s().program} is installed` : `${s().program} is installed when you use it`)] : []), ...(s().tools.length ? [fact('Tools it brings', s().tools.join(', '))] : []), ...(s().site ? [fact('More', h('a', { href: s().site, target: '_blank', rel: 'noreferrer' }, s().site))] : [])]),
    h('div.pad.stack', when(() => s().lacks, () => note(s().active ? 'warn' : '', () => s().lacks)),
      form({ action: use, submit: s().active ? 'Save' : 'Use this service', ready: () => !s().active || Object.keys(given()).length > 0, run: async () => { if ((await use.run()).tone !== 'bad') for (const [key, v] of typed) if (now(key)?.secret) v.value = '' } },
        s().fields.map((f) => input({ label: f.title, value: /** @type {any} */ (typed.get(f.key)), type: f.secret ? 'password' : 'text', complete: 'new-password', help: () => `${f.about}${f.secret && now(f.key)?.set ? ' It is set. Leave it empty to keep it.' : ''}` })))),
  ]
}
