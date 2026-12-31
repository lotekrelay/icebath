// Conversations of other agents on the server's computer, read before they are taken over.

import { each, h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { Role, SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing } from '../link/outcome.js'
import { openChat } from '../shell/nav.js'
import { segments } from '../ui/fields.js'
import { ago, number } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { markdown } from '../ui/markdown.js'
import { button, empty, facts, note, outcome, show } from '../ui/parts.js'
import { firstOf, ofProfile, reveal, terminalWay, whenKey } from './common.js'
import { part } from './health.js'

/** @typedef {import('../gen/sessions.js').Importable} Importable */

/** How many conversations a page of the list has. */
const PAGE = 50

export function adoptPart() {
  const programs = load(() => SessionService.Importers({}), { name: 'The other agents' })
  const program = firstOf(() => programs.value?.importers[0]?.name ?? '')
  return h('div.sys-fill', show(programs, (now) => when(() => now().importers.length > 0, () => [
    h('div.set-h', segments({ label: 'Which agent', value: program, options: () => now().importers.map((i) => ({ value: i.name, title: i.title })) })),
    whenKey(() => program.value, (name) => listPart(name, () => now().importers.find((i) => i.name === name)?.title ?? name))],
  () => empty('No other agent keeps conversations here', 'icebath looks in the folders where other agents keep theirs on the server\'s computer.')), { what: 'The other agents' }))
}

/** @param {string} importer @param {() => string} title */
function listPart(importer, title) {
  const offset = signal(0), chosen = signal('')
  /** @type {import('../core/signal.js').Signal<Importable[]>} */
  const held = signal(/** @type {any[]} */ ([]))
  const page = load(() => SessionService.Importable({ importer, limit: PAGE, offset: offset.value }), { name: `The conversations of ${title()}` })
  effect(() => {
    const now = page.value
    if (now) untrack(() => { held.value = offset.peek() ? [...held.peek().filter((s) => !now.sessions.some((n) => n.handle === s.handle)), ...now.sessions] : now.sessions })
  })
  const taken = ofProfile(/** @type {Record<string, string>} */ ({}))
  const adopt = act('Take the conversation over', (/** @type {Importable} */ s) => SessionService.Adopt({ handle: s.handle, importer }), (a, s) => {
    if (!a.sessionId) return failed('The server could not tell which agent wrote it.')
    taken.value = { ...taken.peek(), [s.handle]: a.sessionId }
    return a.before ? nothing('It was taken over before.') : did(`It is in the profile ${a.profile || here.profile.peek()} now.`)
  })
  const commands = (/** @type {Importable} */ s) => [
    { title: 'Take it over', key: 'i', when: () => !taken.value[s.handle], run: () => { adopt.run(s) } },
    { title: 'Open it', key: 'o', when: () => !!taken.value[s.handle], run: () => { openChat({ session: taken.peek()[s.handle], profile: here.profile.peek() }) } },
  ]
  return [terminalWay([page, adopt]), show(page, (now) => [browse({
    label: `Conversations of ${title()}`, items: () => held.value, key: (s) => s.handle || s.path, chosen, focus: true, commands,
    row: (s) => [h('b.clip', () => reveal(s().title)), h('span.muted', () => ago(s().modified)), h('span.muted.clip', () => s().directory), h('span.muted.num', () => (taken.value[s().handle] ? 'taken over' : number(s().messages)))],
    detail: (s) => h('div.scroll', h('div.dh', h('h2', () => reveal(s().title)), h('p.help', () => s().directory)), commandButtons(() => commands(s()), { go: true }), outcome(adopt),
      facts([['Messages', () => number(s().messages)], ['Last changed', () => ago(s().modified)], ['File', h('code', () => s().path)]]), preview(untrack(s), importer)),
    empty: () => empty(`${title()} has no conversation here`, () => ['Nothing was found in ', h('code', now().folder), '.']),
  }), when(() => now().nextOffset > 0 || now().unreadable > 0, () => h('div.sys-foot', when(() => now().unreadable > 0, () => h('span.help', () => `${number(now().unreadable)} files could not be read or have no message.`)), h('span.grow'),
    when(() => now().nextOffset > 0, () => button({ title: 'Show older ones', run: () => { offset.value = now().nextOffset } }, { small: true, label: () => (page.busy ? 'Reading' : 'Show older ones') }))))], { what: `The conversations of ${title()}` })]
}

/** @param {Importable} s @param {string} importer */
function preview(s, importer) {
  const got = load(() => SessionService.Preview({ handle: s.handle, importer, limit: 40 }), { name: 'The conversation' })
  return part('What is in it', show(got, (now) => [h('div.sys-said', each(() => now().messages, (_, i) => i, (m) => h('div', { class: m.peek().role === Role.USER ? 'me' : '' }, h('b', m.peek().role === Role.USER ? 'You' : 'The agent'), markdown(() => reveal(m.value.text))))),
    when(() => now().truncated, () => note('', 'This is the beginning. All of it is taken over.'))], { what: 'The conversation' }))
}
