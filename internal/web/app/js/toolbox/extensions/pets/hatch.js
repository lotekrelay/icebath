// Hatching a pet from a description: what it costs, the looks to pick from, the drawing of every move, and keeping what came out.

import { each, h, when } from '../../../core/dom.js'
import { computed, signal, untrack } from '../../../core/signal.js'
import { PetService } from '../../../gen/plugins_pet.js'
import { act } from '../../../link/act.js'
import { stayed } from '../../../link/here.js'
import { live } from '../../../link/live.js'
import { load } from '../../../link/load.js'
import { did, failed } from '../../../link/outcome.js'
import { area, form, input, select } from '../../../ui/fields.js'
import { moment } from '../../../ui/format.js'
import { button, facts, label, meter, note, outcome, show, st } from '../../../ui/parts.js'
import { media } from '../../images/media.js'

/** @typedef {import('../../../gen/plugins_pet.js').Hatching} Hatching */
/** @typedef {import('../../../ui/parts.js').Mark} Mark */

const marks = /** @type {Record<string, [Mark, string]>} */ ({ drawing: ['run', 'drawing looks'], picking: ['need', 'pick a look'], hatching: ['run', 'drawing its moves'], ready: ['need', 'ready to keep'], stopped: ['warn', 'stopped'], failed: ['fail', 'failed'], kept: ['done', 'kept'] })
/** @param {Hatching} x @returns {[Mark, string]} */
export const hatchMark = (x) => marks[x.state] ?? ['off', x.state]

/** Starting a hatch. @param {(id: string) => void} started */
export function hatching(started) {
  const concept = signal(''), style = signal(''), title = signal(''), looks = signal(''), looking = signal('')
  const count = () => { const n = Number(looks.value); return Number.isInteger(n) && n > 0 ? n : 0 }
  const around = () => (looking.value === '' ? undefined : looking.value === 'yes')
  let id = ''
  // What it costs follows what is asked for.
  const quote = load(() => PetService.Quote({ looks: count(), looking: around() }), { name: 'What a hatch costs' })
  const start = act('Hatch it', () => PetService.Hatch({ concept: concept.peek().trim(), style: style.peek().trim(), title: title.peek().trim(), looks: untrack(count), looking: untrack(around) }), (a) => { id = stayed() ? a.hatch?.id ?? '' : ''; return a.hatch?.state === 'failed' ? failed(a.hatch.error) : did(a.hatch?.summary ?? '') })
  return h('div.confirm',
    show(quote, (q) => [when(() => !!q().problem, () => note('need', () => q().problem)),
      when(() => !q().problem, () => h('p.help', () => `${q().title || q().service} draws it${q().model ? ` with ${q().model}` : ''}: ${q().least === q().most ? q().least : `${q().least} to ${q().most}`} pictures${q().price ? `, ${q().price} each` : ', at a price the service does not name'}.`))], { what: 'What a hatch costs' }),
    form({ action: start, submit: 'Hatch it', ready: () => concept.value.trim() !== '' && !quote.value?.problem, run: async () => { if ((await start.run()).tone !== 'bad') started(id) } },
      area({ label: 'What it is', value: concept, rows: 3, focus: true, placeholder: 'A sleepy fox in a scarf' }), input({ label: 'Its name', value: title, help: 'Left empty, it is named after what it is.' }),
      input({ label: 'How it is drawn', value: style, help: 'Left empty, as in the settings.' }), input({ label: 'How many looks to pick from', value: looks, inputmode: 'numeric', help: 'Left empty, as in the settings.' }),
      select({ label: 'Its eyes follow the pointer', value: looking, options: () => [{ value: '', title: 'As in the settings' }, { value: 'yes', title: 'Yes, with more pictures' }, { value: 'no', title: 'No' }] })))
}

/** One hatch. @param {string} id @param {{ again: () => void, kept: (pet: string) => void }} o */
export function hatchDetail(id, { again, kept }) {
  const one = live(() => PetService.Follow({ id }), { name: 'The hatch', complete: (m) => !!m?.hatch?.ended })
  const title = signal('')
  // The head says where the hatch stands, and goes on saying it while it moves on.
  const tell = (/** @type {{ hatch: Hatching | null }} */ a) => { again(); one.reload(); return a.hatch?.error && a.hatch.state === 'failed' ? failed(a.hatch.error) : did() }
  const pick = act('Pick this look', (/** @type {number} */ look) => PetService.Pick({ id, look }), tell)
  const another = act('Draw another look', () => PetService.Another({ id }), tell)
  const resume = act('Go on', () => PetService.Resume({ id }), tell)
  const discard = act('Discard it', () => PetService.Discard({ id }), tell, { confirm: () => ({ title: 'Discard this pet?', text: 'Its pictures go, and the ones already drawn were paid for.', yes: 'Discard', danger: true }) })
  let name = ''
  const keep = act('Keep it', () => PetService.Keep({ id, title: title.peek().trim() }), (a) => { name = a.pet?.name ?? ''; return a.pet ? did(`${a.pet.title || a.pet.name} lives here now.`) : failed(a.hatch?.error ?? '') })
  return show(one, (now) => {
    let last = /** @type {Hatching} */ (untrack(now).hatch)
    const x = () => (last = now().hatch ?? last)
    const drawn = computed(() => x().drawn, (a, b) => a.length === b.length && a.every((n, i) => n === b[i]))
    const is = (/** @type {string[]} */ ...states) => states.includes(x().state)
    return [
      h('div.dh', h('div.row.apart', h('div.row', h('h2', () => x().title || x().concept), () => { const [mark, word] = hatchMark(x()); return st(mark, word) }), h('div.row',
        when(() => is('stopped', 'failed'), () => button({ title: 'Go on', key: 'r', run: () => { resume.run() } }, { kind: 'go', action: resume })), when(() => is('picking'), () => button({ title: 'Draw another look', run: () => { another.run() } }, { action: another })),
        when(() => !is('kept', 'discarded', 'cancelled'), () => button({ title: 'Discard', run: () => { discard.run() } }, { kind: 'no', action: discard })))), h('p.help', () => x().summary)),
      [pick, another, resume, discard, keep].map(outcome),
      when(() => is('drawing', 'hatching') && x().phaseTotal > 0, () => h('div.pad.o-tight', h('div.row', h('span.muted', () => x().step), h('span.num', () => `${x().phaseDone} of ${x().phaseTotal}`)), meter(() => [x().phaseDone / x().phaseTotal], () => `${x().phaseDone} of ${x().phaseTotal}`))),
      h('div.scroll.pad.o-parts',
        when(() => !!x().error, () => note('need', () => x().error)), () => x().warnings.map((w) => note('warn', w)),
        when(() => is('ready'), () => h('section.ask.brackets', { role: 'group', 'aria-label': 'Keep it' }, h('header', h('i.cut'), h('h2', 'It hatched')), h('div.question', picture(() => PetService.Look({ id, sheet: true }), 'image/webp', 'Every move of the pet'),
          form({ action: keep, submit: 'Keep it', run: async () => { if ((await keep.run()).tone === 'good') kept(name) } }, input({ label: 'Its name', value: title, placeholder: untrack(x).title }))))),
        when(() => drawn.value.length > 0, () => h('section.o-part', label(() => (is('picking') ? 'Pick how it looks' : 'Its looks')), h('div.o-looks', each(() => drawn.value, (n) => n, (n) => {
          const look = n.peek()
          return h('figure', { class: { picked: () => x().picked === look } }, picture(() => PetService.Look({ id, look, crop: true }), 'image/png', `Look ${look + 1}`),
            h('figcaption.row', h('span', `Look ${look + 1}`), when(() => x().picked === look, () => st('on', 'picked')), when(() => is('picking'), () => button({ title: 'Pick it', run: () => { pick.run(look) } }, { small: true, action: pick, label: `Pick look ${look + 1}` }))))
        })))),
        facts([['Described as', () => x().concept], ['Drawn', () => x().style || 'As in the settings'], ['By', () => [x().service, x().model].filter(Boolean).join(', ')], ['Pictures so far', () => `${x().images}${x().price ? `, ${x().price} each` : ''}`], ['Began', () => moment(x().created)]])),
    ]
  }, { what: 'The hatch' })
}

/** A picture of the hatch. @param {() => import('../../../link/schema.js').Unary<any, import('../../../gen/plugins_pet.js').LookResponse>} call @param {string} type @param {string} alt */
function picture(call, type, alt) {
  const read = load(call, { name: alt })
  return h('div.o-look', show(read, (now) => () => media({ type, data: now().data }, alt), { what: alt, loading: () => st('run', 'Loading') }))
}
