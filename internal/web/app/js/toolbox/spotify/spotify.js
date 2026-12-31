// The page Spotify: what plays on the account, the devices it can play on, and the account itself.

import { choose, h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { SignInService, State } from '../../gen/signin.js'
import { SpotifyService } from '../../gen/plugins_spotify.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { form, input, segments, tabs, toggle } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { button, empty, label, meter, outcome, show, st, tag } from '../../ui/parts.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { account } from '../signin.js'

const SUBJECT = /** @type {const} */ ({ kind: 'tool', name: 'spotify' })
/** A time in a track, such as 3:07. @param {number} ms */
const at = (ms) => { const s = Math.max(0, Math.floor(ms / 1000)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` }

/** @param {import('../../shell/registry.js').Visit} visit */
export function spotifyPage(visit) {
  return frame(visit, {
    about: 'What plays on your account, for you and the agent',
    main: tabs({ label: 'About Spotify', value: visit.param('tab', 'player'), options: () => [{ value: 'player', title: 'Player', view: player }, settingsTab(visit)] }),
  })
}

function player() {
  const standing = load(() => SignInService.List({ subject: SUBJECT }), { name: 'The account' })
  const signed = computed(() => standing.value?.signIns.some((s) => s.state === State.SIGNED_IN) ?? false)
  const again = () => { standing.reload(); now.reload(); devices.reload() }
  // Spotify tells nobody when a song ends, so the player is asked every few seconds while the page shows. Nothing is asked without an account.
  const now = load(() => (signed.value ? SpotifyService.Player({}) : null), { name: 'The player', every: 5000 })
  const devices = load(() => (signed.value ? SpotifyService.Devices({}) : null), { name: 'The devices', every: 15_000 })
  return h('div.pad.o-parts',
    h('section.o-part', label('Now'), show(standing, () => when(() => signed.value, () => show(now, (p) => playing(p, again), { what: 'The player' }), () => [h('p.help', 'Sign in to see what plays and to control it.'), when(() => !!standing.value?.signIns.some((s) => s.unready), () => h('a', { href: settingLink('tools.spotify') }, 'Fill in what the sign-in needs'))]), { what: 'The account' })),
    when(() => signed.value, () => h('section.o-part', label('Where it plays'), show(devices, (d) => places(d, again), { what: 'The devices' }))),
    h('section.o-part', label('The account'), account(SUBJECT, { done: again })))
}

/** @param {() => import('../../gen/plugins_spotify.js').PlayerResponse} p @param {() => void} again */
function playing(p, again) {
  /** Each part of the player has an action of its own, so one that still runs keeps no other from being sent. */
  const making = () => act('Control the player', (/** @type {string} */ verb, /** @type {string} */ value) => SpotifyService.Control({ verb, value }), (a) => { again(); return did(a.said) })
  const control = making(), order = making(), start = making(), jump = making(), loud_ = making()
  const go = (/** @type {string} */ verb, value = '') => { control.run(verb, value) }
  // Between two answers the song goes on, so its place is counted on from the last one.
  const read = signal(Date.now())
  effect(() => { p(); read.value = Date.now() })
  const tick = clock(1000)
  const place = () => Math.min(p().item?.durationMs || Infinity, p().progressMs + (p().playing ? Math.max(0, tick.value - read.value) : 0))
  const what = signal(''), seek = signal(''), volume = signal('')
  const repeat = { get value() { return p().repeat || 'off' }, set value(/** @type {string} */ v) { order.run('repeat', v) } }
  const long = () => p().item?.durationMs ?? 0, loud = () => p().device?.volume ?? 0
  return h('div.stack.o-player',
    () => (p().item ? h('div.o-song', st(p().playing ? 'on' : 'off', p().playing ? 'playing' : 'paused'), h('h2', p().item?.name), h('p.help', [p().item?.by, p().item?.album].filter(Boolean).join(' · ')), p().context ? h('p.muted', `From ${p().context}`) : null)
      : h('div.o-song', st('off', p().active ? 'nothing plays' : 'no device plays'), h('p.help', p().active ? 'Name something to play below.' : 'Open Spotify on a device, or choose one below, and it can be controlled here.'))),
    when(() => !!p().item, () => h('div.row.o-progress', h('span.num', () => at(place())), meter(() => [long() ? place() / long() : 0], () => `${at(place())} of ${at(p().item?.durationMs ?? 0)}`), h('span.num', () => at(p().item?.durationMs ?? 0)))),
    h('div.row.acts', button({ title: 'Back', key: '[', run: () => go('previous') }, { action: control }), button({ title: 'Play or pause', key: 'Space', run: () => go('toggle') }, { kind: 'go', action: control, label: () => (p().playing ? 'Pause' : 'Play') }), button({ title: 'Next', key: ']', run: () => go('next') }, { action: control }),
      h('span.row', toggle({ label: 'Shuffle', bare: true, on: () => p().shuffle, run: (on) => { order.run('shuffle', on ? 'on' : 'off') }, disabled: () => order.pending.value }), 'Shuffle'),
      segments({ label: 'Repeat', value: repeat, options: [{ value: 'off', title: 'No repeat' }, { value: 'context', title: 'Repeat all' }, { value: 'track', title: 'Repeat one' }] })),
    [control, order, start, jump, loud_].map(outcome),
    h('div.o-fieldsrow',
      h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); start.run('play', what.peek().trim()) } }, input({ label: 'Play something', value: what, placeholder: 'A song, an artist, a playlist or a link' }), button({ title: 'Play it', run: () => {} }, { type: 'submit', action: start, disabled: () => !what.value.trim() })),
      h('form.row.bottom.short', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); jump.run('seek', seek.peek().trim()) } }, input({ label: 'Go to', value: seek, placeholder: '1:30' }), button({ title: 'Go', run: () => {} }, { type: 'submit', action: jump, disabled: () => !seek.value.trim() || !p().item })),
      h('form.row.bottom.short', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); loud_.run('volume', volume.peek().trim()) } }, input({ label: 'Volume in percent', value: volume, placeholder: untrack(() => (p().device && loud() >= 0 ? String(loud()) : '50')), inputmode: 'numeric' }), button({ title: 'Set', run: () => {} }, { type: 'submit', action: loud_, disabled: () => !volume.value.trim() || loud() < 0 }))))
}

/** @param {() => import('../../gen/plugins_spotify.js').DevicesResponse} d @param {() => void} again */
function places(d, again) {
  const move = act('Move the playback', (/** @type {string} */ device) => SpotifyService.Control({ verb: 'transfer', device, value: 'play' }), (a) => { again(); return did(a.said) })
  return [table({
    label: 'Devices', items: () => d().devices, key: (x) => x.id || x.name, empty: () => empty('No device is on', 'Open Spotify on a phone, a computer or a speaker, and it shows here.'), columns: [
      { title: 'Device', class: 'name', cell: (x) => () => [x().name, x().private ? [' ', tag('private session')] : null] }, { title: 'Kind', cell: (x) => () => x().type }, { title: 'Volume', right: true, cell: (x) => () => (x().volume < 0 ? '' : `${x().volume}%`) },
      { title: '', right: true, cell: (x) => choose(() => (x().active ? 'active' : x().restricted ? 'restricted' : ''), (how) => (how === 'active' ? st('on', 'plays now') : how ? h('span.muted', 'takes no control') : button({ title: 'Play here', run: () => { move.run(x().id) } }, { small: true, action: move }))) }] }), outcome(move)]
}

