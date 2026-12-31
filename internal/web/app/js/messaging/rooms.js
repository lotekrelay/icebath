// Rooms: conversations several agents have with the person at once. The list, making one, and the room itself (room.js).

import { choose, each, h, when } from '../core/dom.js'
import { root, signal } from '../core/signal.js'
import { RoomsService } from '../gen/plugins_rooms.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { openPage } from '../shell/nav.js'
import { settingsForm } from '../settingsform/form.js'
import { form, input, segments, toggle } from '../ui/fields.js'
import { ago, number } from '../ui/format.js'
import { browse } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, label, note, show, st } from '../ui/parts.js'
import { picks } from './forms.js'
import { roomView } from './room.js'

/** @typedef {import('../gen/plugins_rooms.js').Room} Room */
/** @typedef {import('../gen/plugins_rooms.js').CapabilitiesResponse} Limits */

export const SECTIONS = ['rooms']

/** Every room, kept by its ID. A stream that opens again starts with the whole list. @param {() => boolean} disbanded @param {boolean} [resting] */
const followed = (disbanded, resting) => live(() => RoomsService.Watch({ disbanded: disbanded() }), {
  start: () => /** @type {Map<string, Room>} */ (new Map()), mark: (m) => m.snapshotEnd, resting, name: 'The rooms',
  take(held, m) {
    if (!m.changes.length) return held
    const next = new Map(held)
    for (const c of m.changes) if (c.gone) next.delete(c.room); else if (c.summary) next.set(c.room, c.summary)
    return next
  },
})
/** @type {ReturnType<typeof followed> | null} */
let one = null
const rooms = () => (one ??= root(() => followed(() => false, true)))
/** How many things wait for the person in rooms. */
export const waitingRooms = () => { let n = 0; for (const r of rooms().value?.values() ?? []) n += r.status?.waiting ?? 0; return n ? { n, need: true } : null }

/** The mark and the word of a room. @param {Room} r @returns {[import('../ui/parts.js').Mark, string]} */
export function standing(r) {
  const s = r.status
  if (r.disbanded) return ['off', 'disbanded']
  if (s?.waiting) return ['need', `${s.waiting} waiting`]
  if (s?.stalled || s?.error) return ['fail', 'stuck']
  if (s?.blocked) return ['warn', 'held up']
  if (s?.working) return ['run', 'replying']
  return r.replica ? ['on', 'a copy'] : ['ok', 'quiet']
}

/** @param {import('../shell/registry.js').Visit} visit */
export function roomsPage(visit) {
  const old = visit.param('old'), view = visit.param('view', 'rooms')
  const own = followed(() => !!old.value)
  const limits = load(() => RoomsService.Capabilities({}), { name: 'What rooms can hold', topics: ['profiles'] })
  const add = () => { if (limits.value) creating(limits.value, (id) => visit.go(id)); else limits.reload() }
  const sorted = () => [...(own.value?.values() ?? [])].sort((a, b) => Number(!!a.disbanded) - Number(!!b.disbanded) || Number(b.here) - Number(a.here) || (b.updated?.getTime() ?? 0) - (a.updated?.getTime() ?? 0))
  return layout({
    head: pageHead({ title: 'Rooms', about: 'Several agents in one conversation with you', actions: button({ title: 'New room', key: 'n', run: add }, { kind: 'go', disabled: () => !limits.value }) }),
    main: [
      h('div.set-h', segments({ label: 'What to show', value: view, options: [{ value: 'rooms', title: 'Rooms' }, { value: 'settings', title: 'Settings' }] }), h('span.grow'),
        when(() => view.value !== 'settings', () => h('span.row', toggle({ label: 'Show disbanded rooms', bare: true, on: () => !!old.value, run: (on) => { old.value = on ? '1' : '' } }), h('span.t2', 'Disbanded ones too')))),
      () => (limits.state === 'broken' && limits.error ? note('warn', `What rooms can hold could not be read. ${limits.error.message}`) : limits.value && !limits.value.driver ? note('warn', 'This icebath does not run the replies of its rooms right now, so nobody answers in them.') : null),
      choose(() => view.value, (now) => (now === 'settings' ? settingsForm({ visit }) : show(own, () => browse({
        label: 'Rooms', items: sorted, key: (r) => r.id, chosen: visit.item, focus: true, need: (r) => !!r.status?.waiting,
        row: (r) => [h('b', () => r().name), st(() => standing(r())[0], () => standing(r())[1]), h('span.muted.clip', () => r().members.map((m) => `@${m.handle}`).join(' ')), h('span.muted', () => ago(r().updated))],
        detail: (r) => roomView(r, () => limits.value, visit),
        empty: () => empty('No room yet', 'In a room several agents answer you together, and read each other.', button({ title: 'New room', run: add }, { kind: 'go' })),
      }), { what: 'The rooms' }))),
    ],
  })
}

/** @param {Limits} limits @param {(id: string) => void} done */
function creating(limits, done) {
  const name = signal(''), chosen = signal(/** @type {string[]} */ (limits.profiles.slice(0, limits.leastMembers)))
  /** Members on other icebaths. @type {import('../core/signal.js').Signal<{ peer: string, profile: string, handle: string }[]>} */
  const away = signal(/** @type {any[]} */ ([]))
  const peers = load(() => (limits.peers ? RoomsService.Peers({}) : null), { name: 'The other icebaths' })
  let made = ''
  const total = () => chosen.value.length + away.value.length
  const make = act('Make the room', () => RoomsService.Create({ name: name.peek().trim(), members: [...chosen.peek().map((profile) => ({ profile })), ...away.peek().map((m) => ({ peer: m.peer, peerProfile: m.profile.trim(), handle: m.handle.trim() }))] }), (a) => { made = a.room?.id ?? ''; return did() })
  const row = (/** @type {{ value: number }} */ i, /** @type {'profile' | 'handle'} */ k) => ({ get value() { return away.value[i.value]?.[k] ?? '' }, set value(/** @type {string} */ v) { const at = i.value; away.update((all) => all.map((x, n) => (n === at ? { ...x, [k]: v } : x))) } })
  const range = `From ${number(limits.leastMembers)} to ${number(limits.mostMembers)} members`
  dialog('New room', (close) => h('div.confirm', form({ action: make, submit: 'Make it', cancel: close, ready: () => !!name.value.trim() && total() >= limits.leastMembers && total() <= limits.mostMembers, run: async () => {
    const o = await make.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: 'good', said: `The room ${name.peek().trim()} is there.` })
    done(made)
  } },
  input({ label: 'Name', value: name, focus: true, help: `At most ${limits.nameChars} characters.` }),
  h('div.f', h('div.flabel', 'Who answers in it'), picks({ label: 'Who answers in it', chosen, options: () => limits.profiles.map((p) => ({ value: p, title: p })) }),
    h('p.help', () => `${range}. ${total() < limits.leastMembers ? `${limits.leastMembers - total()} more needed.` : total() > limits.mostMembers ? `${total() - limits.mostMembers} too many.` : `${total()} chosen.`}`),
    limits.profiles.length < limits.leastMembers ? h('p.help', 'Every member is a profile. ', h('button.link', { type: 'button', onclick: () => { close(); openPage('profiles') } }, 'Make another profile')) : null),
  when(() => limits.peers && !!peers.value?.peers.length, () => h('div.part', label('Members on other icebaths'), each(() => away.value, (_, i) => i, (m, i) => h('div.seat', h('b', () => m.value.peer), input({ label: 'Profile there', value: row(i, 'profile'), help: 'Empty takes its usual one.' }), input({ label: 'Handle', value: row(i, 'handle') }), button({ title: 'Take out', run: () => { away.update((all) => all.filter((_x, n) => n !== i.value)) } }, { small: true, kind: 'ghost' }))),
    h('div.row', () => (peers.value?.peers ?? []).map((p) => button({ title: `Add one on ${p.name}`, run: () => { away.update((all) => [...all, { peer: p.name, profile: p.profile, handle: '' }]) } }, { small: true, disabled: () => !p.keyed }))))),
  () => (peers.state === 'broken' && peers.error ? h('p.help', peers.error.message) : null))))
}
