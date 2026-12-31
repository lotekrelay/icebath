// The chats of an app the agent knows: where the results of jobs go, which chats are silent, and moving a conversation there.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { GatewayService, HandoffStatus } from '../gen/gateway.js'
import { SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { schema } from '../settingsform/schema.js'
import { writeValue } from '../settingsform/yaml.js'
import { form, select } from '../ui/fields.js'
import { ago, moment } from '../ui/format.js'
import { table } from '../ui/list.js'
import { menu } from '../ui/overlay.js'
import { button, label, outcome, show, st } from '../ui/parts.js'
import { AppAction, State, can, gateway } from './chatapps.js'
import { brief } from './forms.js'

/** @typedef {import('./chatapps.js').App} App */
/** @typedef {import('../gen/gateway.js').Chat} Chat */

const MINUTE = 60_000
const spans = [['For an hour', 60 * MINUTE], ['For a day', 24 * 60 * MINUTE], ['For a week', 7 * 24 * 60 * MINUTE], ['Until I turn it on again', 0]]
const kinds = /** @type {Record<string, string>} */ ({ dm: 'direct chat', group: 'group', channel: 'channel' })

/** @param {() => App} a */
export function chats(a) {
  const { name, title, section } = untrack(a)
  const list = load(() => { a().state; return GatewayService.Chats({ app: name }) }, { name: `The chats of ${title}`, every: 20_000 })
  const { all, merge } = schema()
  /** The setting that holds the home chat: the one of the app that picks a chat. */
  const home = () => all.value.find((s) => s.section === section && s.picker?.kind === 'chat' && !s.picker.multi && !s.internal)
  const mute = act('Change the silence', (/** @type {Chat} */ c, /** @type {boolean} */ off, /** @type {number} */ duration) => GatewayService.Mute({ app: name, chat: c.address, off, duration }), (r) => { list.reload(); return did(r.message) })
  const settle = act('Change the home chat', (/** @type {string} */ address) => ConfigService.Set({ key: untrack(home)?.key ?? '', value: writeValue(address) }), (r, address) => { if (stayed()) merge(r.settings); list.reload(); return did(address ? 'Job results and notices go there from now on.' : `${title} has no home chat any more.`) })
  const quiet = (/** @type {Element} */ at, /** @type {Chat} */ c) => menu(at, () => spans.map(([word, ms]) => ({ title: String(word), run: () => { mute.run(c, false, Number(ms)) } })))
  const called = (/** @type {Chat} */ c) => c.title || c.address
  return h('div', outcome(mute), outcome(settle), show(list, (now) => table({
    label: `Chats of ${title}`, items: () => [...now().chats].sort((x, y) => Number(y.home) - Number(x.home)), key: (c) => c.address,
    commands: (c) => [{ title: c.home ? 'Not the home chat' : 'Make it the home chat', key: 'h', when: () => !!home(), run: () => { settle.run(c.home ? '' : c.address) } }, ...(c.muted ? [{ title: 'Answer there again', key: 'm', run: () => { mute.run(c, true, 0) } }] : [{ title: 'Mute', key: 'm', run: () => quiet(document.activeElement ?? document.body, c) }])],
    columns: [
      { title: 'Chat', class: 'name', cell: (c) => () => called(c()) }, { title: 'Address', wide: true, cell: (c) => h('code', () => c().address) }, { title: 'Kind', wide: true, cell: (c) => () => kinds[c().kind] ?? c().kind },
      { title: 'State', cell: (c) => () => (c().muted ? h('span', { title: moment(c().mutedUntil) }, st('off', c().mutedUntil ? `muted, ends ${ago(c().mutedUntil)}` : 'muted')) : c().home ? st('on', 'home chat') : st('ok', 'answers')) },
      { title: '', right: true, cell: (c) => h('span.row.end', () => (home() && !c().home ? button({ title: `Make ${called(c())} the home chat`, run: () => { settle.run(c().address) } }, { small: true, kind: 'ghost', label: brief('Make home', called(untrack(c))) }) : null),
        () => (c().muted ? button({ title: `Answer in ${called(c())} again`, run: () => { mute.run(untrack(c), true, 0) } }, { small: true, label: brief('Unmute', called(untrack(c))) }) : button({ title: `Mute ${called(c())}`, run: (e) => quiet(/** @type {Element} */ (e?.currentTarget ?? document.activeElement ?? document.body), untrack(c)) }, { small: true, kind: 'ghost', label: brief('Mute', called(untrack(c))) }))) },
    ],
    empty: () => h('p.help', () => (a().state === State.CONNECTED ? `No chat of ${title} is known yet. Write to the agent there once, and the chat shows here.` : `${title} is not connected, and nobody wrote to the agent there yet.`)),
  }), { what: `The chats of ${title}` }), handing(a))
}

const stages = { [HandoffStatus.PENDING]: ['run', 'waits for the app to take it'], [HandoffStatus.RUNNING]: ['run', 'moves'], [HandoffStatus.COMPLETED]: ['done', 'goes on there'], [HandoffStatus.FAILED]: ['fail', 'did not move'] }

/** Moves a conversation of this icebath to the home chat of the app. @param {() => App} a */
function handing(a) {
  const { name, title } = untrack(a)
  // Only a conversation of an icebath client can move, so those the chat apps began are left out.
  const sessions = load(() => SessionService.List({ filter: { limit: 40, picker: true, excludeSources: (gateway().value?.apps ?? []).map((x) => x.name) } }), { name: 'The conversations', every: 20_000 })
  const picked = signal(''), moving = signal('')
  const go = act('Move the conversation', () => GatewayService.Handoff({ session: picked.peek(), app: name }), (r) => { if (stayed()) moving.value = r.session || picked.peek(); return r.queued ? did(r.message) : nothing(r.message) })
  const state = load(() => (moving.value ? GatewayService.HandoffState({ session: moving.value }) : null), { name: 'The move', every: 1500 })
  const stop = act('Stop the move', () => GatewayService.HandoffFail({ session: moving.peek(), error: 'You stopped the move.' }), (r) => { state.reload(); return r.failed ? did('It stays here.') : nothing('The app took it already.') })
  effect(() => { const all = sessions.value?.sessions; if (all?.length && !untrack(() => picked.value)) picked.value = all[0].id })
  /** How the move goes, once there is one. */
  const progress = () => {
    const s = state.value
    if (!s) return st('run', 'asks how it stands')
    const [mark, word] = /** @type {any} */ (stages)[s.state] ?? ['off', 'not moving']
    return [st(mark, word), s.error ? h('span.help', s.error) : null]
  }
  const picking = (/** @type {() => import('../gen/sessions.js').ListResponse} */ now) => h('div.stack',
    form({ action: go, submit: 'Move it there', ready: () => !!picked.value && (a().state === State.CONNECTED || can(a(), AppAction.TURN_OFF)), run: () => go.run() },
      select({ label: 'Conversation', value: picked, options: () => now().sessions.map((s) => ({ value: s.id, title: s.title || s.preview || s.id })), help: () => (a().state === State.CONNECTED ? `It moves to the home chat of ${title}, and you go on with it there.` : can(a(), AppAction.TURN_OFF) ? `${title} is not connected. The move waits until it is, and you can stop it until then.` : `${title} has to be turned on for that.`) })),
    when(() => !!moving.value, () => h('div.row', progress, when(() => state.value?.state === HandoffStatus.PENDING, () => button({ title: 'Stop the move', run: () => { stop.run() } }, { small: true, action: stop })))), outcome(stop))
  return h('div.pad.part', label(`Go on with a conversation in ${title}`), show(sessions, (now) => (untrack(now).sessions.length ? picking(now) : h('p.help', 'There is no conversation to move yet.')), { what: 'The conversations' }))
}
