// What happened in a room, as a person reads it: who said what, and one quiet line for everything else. A failure stands with the member it is of.

import { choose, each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { RoomsService } from '../gen/plugins_rooms.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { icon } from '../ui/icons.js'
import { saveFile } from '../ui/download.js'
import { bytes, moment, span, when as clockTime } from '../ui/format.js'
import { button, outcome, st } from '../ui/parts.js'
import { reveal } from '../ui/reveal.js'
import { brief } from './forms.js'
import { prose } from './prose.js'

/** @typedef {import('../gen/plugins_rooms.js').Event} Event */
/** @typedef {import('../gen/plugins_rooms.js').File} File_ */
/** @typedef {import('../gen/plugins_rooms.js').Member} Member */
/** @typedef {(id: string) => string} Named Gives what a member is called. */

/** What a member is called. @param {readonly Member[]} members @returns {Named} */
export const naming = (members) => (id) => { const m = members.find((x) => x.id === id); return m ? `@${m.handle}` : id ? `@${id}` : 'A member' }

/** @param {string[]} all */
const several = (all) => (all.length > 1 ? `${all.slice(0, -1).join(', ')} and ${all[all.length - 1]}` : all[0] ?? '')
/** @param {Event} e */
const by = (e) => (e.actor?.kind === 'user' && e.actor.id === 'local' ? 'You' : reveal(e.actor?.name || e.actor?.id || 'Somebody'))

/**
 * The quiet line of an event, null for one that shows another way: a message, the start and the end of a reply, and the tools of one.
 * @param {Event} e @param {Named} named @returns {{ text: string, bad?: boolean, more?: string } | null}
 */
export function lineOf(e, named) {
  if (e.settlement) return e.settlement.passed ? { text: `${named(e.settlement.coordinates?.member ?? '')} had nothing to add.` } : null
  if (e.failure) return { bad: true, text: `${named(e.failure.coordinates?.member ?? '')} could not reply. ${e.failure.reasonWords}`, more: e.failure.error }
  if (e.cancellation) return { text: `${named(e.cancellation.coordinates?.member ?? '')} was stopped. ${e.cancellation.reasonWords}` }
  if (e.deferral) return { text: `${named(e.deferral.coordinates?.member ?? '')} replies later. ${e.deferral.reasonWords}` }
  if (e.creation) return { text: `${by(e)} made the room with ${several(e.creation.members.map(named))}.` }
  if (e.renaming) return { text: `${by(e)} named the room ${e.renaming.name}.` }
  if (e.disbanding) return { text: `${by(e)} disbanded the room.` }
  if (e.halt) return { text: `${by(e)} stopped the replies.` }
  if (e.activity) return { text: e.activity.reasonWords || (e.activity.status === 'bounded' ? 'The discussion paused at its limit.' : 'The discussion ended.') }
  if (e.continuation) return { text: `${by(e)} let the discussion go on, for the ${ordinal(e.continuation.grant)} time.` }
  if (e.outage) return { bad: true, text: `The room could not get ready. ${e.outage.reasonWords}`, more: e.outage.error }
  if (e.claim) return { text: e.claim.promoted ? `This room has another host now. ${e.claim.reason}` : 'This icebath hosts the room.' }
  if (e.loss) return { text: 'Another icebath took the room over.' }
  if (e.settings) return { text: `${by(e)} changed what the room is for and who answers.` }
  if (e.membership) return { text: `${by(e)} changed the members: ${several(e.membership.members.map((m) => `@${m.handle}`))}.` }
  if (e.routed) return { text: e.routed.everyone || e.routed.fallback ? 'Everybody answers this one.' : `${several(e.routed.members.map(named))} ${e.routed.members.length > 1 ? 'answer' : 'answers'} this one.` }
  if (e.assignment) return { text: e.assignment.fallback ? `${named(e.assignment.lead)} answers this one.` : `${named(e.assignment.lead)} gave it to ${several(e.assignment.members.map(named))}.` }
  return null
}
/** @param {number} n */
const ordinal = (n) => ['', 'first', 'second', 'third', 'fourth', 'fifth'][n] ?? `${n}th`

/**
 * The events of a room, oldest first.
 * @param {{ room: string, events: () => Event[], named: () => Named }} o
 */
export function roomLog({ room, events, named }) {
  // The tools of a reply come as an event of their own that names it.
  const tools = () => new Map(events().filter((e) => e.tools).map((e) => [e.tools?.reply ?? '', e.tools]))
  const shown = () => events().filter((e) => e.message || e.reply || lineOf(e, named()))
  return each(shown, (e) => e.id, (it) => {
    const e = it.peek()
    if (e.message) return h('article.r-said', h('span.pr', icon('prompt')), h('div', h('header.row', h('b', by(e)), h('time.muted', { title: moment(e.at) }, clockTime(e.at)), e.seq ? null : st('run', 'waits for the host')), h('p.pre', reveal(e.message.text)), files(room, e.message.files)))
    if (e.reply) {
      const { reply } = e
      const used = () => tools().get(e.id)
      return h('article.r-reply', h('i.cut.ice'), h('div', h('header.row', h('b', () => named()(reply.coordinates?.member ?? '')), h('time.muted', { title: moment(e.at) }, clockTime(e.at)),
        when(() => !!used(), () => h('details.used', h('summary', () => { const n = (used()?.tools.length ?? 0) + (used()?.omitted ?? 0); return `used ${n} ${n === 1 ? 'tool' : 'tools'}` }), h('ul.plain', () => used()?.tools.map((t) => h('li', st(t.failed ? 'fail' : 'done', t.name), t.seconds === null ? null : h('span.muted', ` ${span(t.seconds * 1000)}`))))))),
        reply.text ? prose(reply.text) : null, files(room, reply.files), reply.to.length ? h('p.help', () => `The files went to ${several(reply.to.map(named()))} alone.`) : null))
    }
    const line = () => lineOf(e, named())
    return h('div.r-line', { class: untrack(line)?.bad ? 'bad' : '' }, untrack(line)?.bad ? st('fail', 'Failed', { bare: true }) : h('i.dot', { 'aria-hidden': 'true' }), h('div', h('span', () => line()?.text), () => (line()?.more ? h('div.more-said', line()?.more) : null)), h('time.muted', { title: moment(e.at) }, clockTime(e.at)))
  })
}

/** The files of a message, each to save on this computer. @param {string} room @param {File_[]} all */
export const files = (room, all) => (all.length ? h('div.r-files', all.map((f) => fileButton(room, f))) : null)

/** @param {string} room @param {File_} f */
export function fileButton(room, f) {
  const seen = signal('')
  const get = act('Get the file', (/** @type {boolean} */ look) => RoomsService.Download({ room, file: f.id }), (a, look) => {
    const type = a.file?.mime || 'application/octet-stream'
    // Only a picture is drawn here. Everything else goes to the person's computer as it is.
    if (look) seen.value = URL.createObjectURL(new Blob([/** @type {any} */ (a.data)], { type }))
    else saveFile(a.file?.name || f.name, [/** @type {any} */ (a.data)], type)
    return did()
  })
  const picture = /^image\/(png|jpeg|gif|webp|avif)$/.test(f.mime)
  return h('div.r-file', h('div.row', h('b.clip', f.name), h('span.muted', bytes(f.size)), picture ? button({ title: `Show ${f.name}`, run: () => { if (seen.peek()) { URL.revokeObjectURL(seen.peek()); seen.value = '' } else get.run(true) } }, { small: true, kind: 'ghost', label: () => brief(seen.value ? 'Hide' : 'Show', f.name) }) : null, button({ title: `Save ${f.name}`, run: () => { get.run(false) } }, { small: true, label: brief('Save', f.name), action: get })), outcome(get),
    choose(() => seen.value, (src) => (src ? h('img', { src, alt: f.name }) : null)))
}
