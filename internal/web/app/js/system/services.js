// Services: everything the server keeps running, in the server's own words, with the processes the agent started and the jobs that run beside
// a conversation.

import { choose, each, h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did, failed } from '../link/outcome.js'
import { search, segments } from '../ui/fields.js'
import { number, span } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { button, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { frame, once, reveal, since, views } from './common.js'
import { part } from './health.js'
import { following, jobsPart, progress } from './jobs.js'
import { processesPart } from './processes.js'

/** @typedef {import('../gen/runner.js').Service} Service */
/** @typedef {import('../gen/runner.js').Unit} Unit */
/** @typedef {import('./common.js').Mark} Mark */

const watched = once(() => live(() => RunnerService.WatchServices({}), { resting: true, name: 'The services' }))
/** Services that need the person. */
export const servicesCount = () => { const n = watched().value?.services.filter((s) => s.health === 'failed').length ?? 0; return n ? { n, need: true } : null }

/** @type {Record<string, [Mark, string]>} */
const healths = { well: ['ok', 'running'], unwell: ['warn', 'needs attention'], failed: ['fail', 'failed'], stopped: ['off', 'stopped'] }
/** @param {Service} s @returns {[Mark, string]} */
const standing = (s) => (s.stopping ? ['run', 'stopping'] : s.wanted && s.up && !s.ready && s.health === 'well' ? ['run', 'starting'] : s.health === 'well' && !s.up ? (s.next ? ['ok', 'waits for its time'] : ['off', 'idle']) : healths[s.health] ?? ['off', s.health])
/** @type {Record<string, Mark>} */
const units = { running: 'ok', starting: 'run', waiting: 'warn', stopped: 'off', failed: 'fail' }
/** @type {Record<string, string>} */
const verbs = { up: 'Start', down: 'Stop', restart: 'Restart', once: 'Run it once' }
/** @type {Record<string, string>} */
const verbKeys = { up: 'u', down: 'x', restart: 'r', once: 'n' }

/** @typedef {{ service: Service, verb: string, unit?: Unit }} Wish */

/** @param {import('../shell/registry.js').Visit} visit */
export const servicesPage = (visit) => frame({
  title: 'Services',
  main: views('Services', visit, () => [
    { value: 'services', title: 'Services', count: () => watched().value?.services.length || null, view: () => servicesPart(visit) },
    { value: 'processes', title: 'Processes the agent started', view: () => processesPart(visit) },
    { value: 'jobs', title: 'Jobs', view: () => jobsPart(visit) },
  ]),
})

/** @param {import('../shell/registry.js').Visit} visit */
function servicesPart(visit) {
  const all = watched()
  const query = signal(''), which = visit.param('show')
  /** @type {import('../core/signal.js').Signal<{ owner: string, id: string } | null>} */
  const job = signal(/** @type {any} */ (null))
  const work = following(() => job.value)
  const kindOf = (/** @type {Service} */ s) => (s.health === 'failed' || s.health === 'unwell' ? 'attention' : s.up ? 'running' : 'still')
  const items = computed(() => { const q = query.value.trim().toLowerCase(); return (all.value?.services ?? []).filter((s) => (!which.value || kindOf(s) === which.value) && (!q || `${s.title} ${s.name} ${s.about} ${s.said}`.toLowerCase().includes(q))) })
  const several = () => new Set((all.value?.services ?? []).map((s) => s.pid)).size > 1
  const control = act('Change the service', (/** @type {Wish} */ { service, verb, unit }) => RunnerService.Control({ name: service.name, verb, pid: service.elsewhere ? service.pid : 0, unit: unit?.name ?? '', profile: unit?.profile ?? '' }), (a) => {
    job.value = a.job ? { owner: a.job.owner, id: a.job.id } : null
    if (a.refusal) return failed(a.refusal, { detail: a.done, next: a.hint })
    // The job says how it goes, right below.
    return did(a.job ? '' : a.done, { detail: a.notes })
  }, {
    confirm: ({ service, verb, unit }) => (verb !== 'down' && verb !== 'restart' ? null : {
      title: `${verbs[verb]} ${unit?.title || service.title}?`, yes: verbs[verb], danger: true,
      text: [unit ? unit.said : service.about, verb === 'down' ? (unit ? 'It stays stopped until you start it.' : 'What it does stops, and it stays stopped until you start it, also when the server starts again.') : 'What it works on right now is cut off.'].filter(Boolean).join('\n\n') }) })
  const commands = (/** @type {Service} */ s) => s.verbs.map((verb) => ({ title: verbs[verb] ?? verb, key: verbKeys[verb], danger: verb === 'down', run: () => { control.run({ service: s, verb }) } }))
  const about = (/** @type {Service} */ s) => control.args.value?.[0].service.name === s.name || !control.args.value

  return [
    h('div.set-h', segments({ label: 'Which services', value: which, options: () => [{ value: '', title: 'All' }, ...[['attention', 'Need attention'], ['running', 'Running'], ['still', 'Not running']].map(([value, title]) => ({ value, title, count: () => (all.value?.services ?? []).filter((s) => kindOf(s) === value).length || null, bad: value === 'attention' }))] }),
      h('span.grow'), search({ value: query, label: 'Filter the services' })),
    h('div.sys-fill', show(all, () => browse({
      label: 'Services', items: () => items.value, key: (s) => (s.elsewhere ? `${s.name}:${s.pid}` : s.name), chosen: visit.item, focus: true, commands, need: (s) => s.health === 'failed',
      row: (s) => [h('b.clip', () => s().title || s().name), st(() => standing(s())[0], () => standing(s())[1]), h('span.muted.clip', () => (s().unwell || s().said))],
      detail: (s) => h('div.scroll',
        h('div.dh', h('h2', () => s().title || s().name), h('p.help', () => s().about)),
        commandButtons(() => commands(s())), when(() => about(s()), () => outcome(control)), when(() => !!job.value && !!work.value, () => progress(() => /** @type {any} */ (work.value))),
        part('How it stands', h('p.prose', st(() => standing(s())[0], () => s().said || standing(s())[1])), when(() => !!s().unwell, () => note(s().health === 'failed' ? 'need' : 'warn', () => reveal(s().unwell))),
          when(() => !!s().gone, () => note('need', 'It stopped for good: ', () => reveal(s().gone))), when(() => !!s().unready && s().up, () => h('p.help', () => reveal(s().unready))), when(() => s().late, () => note('warn', 'It takes longer to stop than it may.'))),
        when(() => s().units.length > 0, () => part('What it runs', h('div.sys-lines', each(() => s().units, (u) => `${u.profile} ${u.name}`, (u) => h('div.sys-line', h('span.k', () => u.value.title || u.value.name, when(() => !!u.value.profile, () => h('span.muted', ' @', () => u.value.profile))),
          h('div.v', st(() => units[u.value.state] ?? 'off', () => u.value.said || u.value.state), when(() => !!u.value.unwell, () => h('p.e', () => reveal(u.value.unwell)))),
          h('div.row', each(() => u.value.verbs, (v) => v, (v) => button({ title: verbs[v.peek()] ?? v.peek(), run: () => { control.run({ service: s(), verb: v.peek(), unit: u.peek() }) } }, { small: true, kind: v.peek() === 'down' ? 'no' : '' })))))))),
        choose(() => `${s().starts} ${s().deaths} ${s().last?.at?.getTime() ?? 0} ${s().since?.getTime() ?? 0} ${s().next?.getTime() ?? 0}`, () => part('Its runs', facts([
          [s().up ? 'Up since' : 'Down since', since(() => s().since, 'not known')], ['Started', `${number(s().starts)} ${s().starts === 1 ? 'time' : 'times'}`], ['Crashed', `${number(s().deaths)} ${s().deaths === 1 ? 'time' : 'times'}`],
          .../** @type {[string, any][]} */ (s().next ? [['Starts again', since(() => s().next)]] : []), ['Process', String(s().pid) + (s().elsewhere ? ', another icebath' : several() ? ', this server' : '')],
          .../** @type {[string, any][]} */ (s().profiles.length ? [['Profiles', s().profiles.join(', ')]] : []), ['Time to stop', s().limit ? span(s().limit ?? 0) : 'as long as it takes']]),
        s().last ? h('p.help', `The last run ${({ stopped: 'was stopped', returned: 'ended by itself', failed: 'failed', panicked: 'broke down', down: 'ended with the server' })[s().last?.kind ?? ''] ?? 'ended'} after ${span(s().last?.ran ?? 0)}. `, reveal(s().last?.cause ?? '')) : null))),
      empty: () => (query.value || which.value ? empty('No service fits', null, button({ title: 'Show all of them', run: () => { query.value = ''; which.value = '' } })) : empty('No service', 'This server runs nothing in the background.')),
    }), { what: 'The services' })),
  ]
}
