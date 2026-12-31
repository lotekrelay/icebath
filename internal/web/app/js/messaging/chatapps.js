// The chat apps as the server has them: how each is connected (GatewayService), what each still lacks (ChatAppsService), and what can be done.

import { root, untrack } from '../core/signal.js'
import { AppAction, GatewayService, State } from '../gen/gateway.js'
import { ChatAppsService } from '../gen/setup.js'
import { act, task } from '../link/act.js'
import { live } from '../link/live.js'
import { did } from '../link/outcome.js'
import { access } from './access.js'

/** @typedef {import('../gen/gateway.js').App} App */
/** @typedef {import('../gen/setup.js').ChatApp} ChatApp */
/** @typedef {import('../gen/setup.js').CatalogApp} CatalogApp */
/** @typedef {import('../gen/config.js').Setting} Setting */

/** @type {import('../link/load.js').Source<import('../gen/gateway.js').ListResponse> | null} */
let one = null
/** The connections, followed for as long as the window lasts, since the number beside the place comes from them. */
export const gateway = () => (one ??= root(() => live(() => GatewayService.Watch({}), { resting: true, name: 'The chat apps' })))
/** How many chat apps need the person. */
export const needing = () => { const n = gateway().value?.apps.filter((a) => a.waits).length ?? 0; return n ? { n, need: true } : null }

/** The set-up of every chat app and the ones that can be added, followed while the page shows. */
export const setups = () => live(() => ChatAppsService.Watch({}), { name: 'The set-up of the chat apps' })

const marks = { [State.OFF]: 'off', [State.INCOMPLETE]: 'need', [State.CONNECTING]: 'run', [State.CONNECTED]: 'ok', [State.FAILED]: 'fail', [State.ELSEWHERE]: 'on' }
/** The mark of how an app stands. Its word is App.standing. @param {App | null | undefined} a @returns {import('../ui/parts.js').Mark} */
export const markOf = (a) => (!a ? 'off' : a.state === State.CONNECTED && a.waits ? 'need' : /** @type {any} */ (marks)[a.state] ?? 'off')
/** @param {App | undefined} a @param {string} action A value of AppAction. */
export const can = (a, action) => !!a?.actions.some((x) => x === action)

/**
 * The keys of the settings an app still lacks before it can connect. The server says it in a sentence (ChatApp.missing) and has no field with the
 * keys yet, so no field is marked. Once it has one, it is read here and nowhere else.
 * @param {ChatApp | undefined} _app @returns {string[]}
 */
export const lacking = (_app) => []

/**
 * The settings that make an app what it is: those the server lists first (not advanced) and that few other apps have. What nearly every app has,
 * such as who may write or how a reply looks, comes after the app is connected.
 * @param {Setting[]} all @param {string} section @param {string[]} sections The sections of every chat app.
 */
export function ownSettings(all, section, sections) {
  const last = (/** @type {Setting} */ s) => s.key.slice(s.section.length)
  const apps = new Set(sections)
  /** @type {Map<string, number>} */
  const many = new Map()
  for (const s of all) if (apps.has(s.section)) many.set(last(s), (many.get(last(s)) ?? 0) + 1)
  return all.filter((s) => s.section === section && !s.advanced && !s.internal && !s.custom && (many.get(last(s)) ?? 0) <= Math.max(1, apps.size / 4))
}

/** Turns an app on or off. */
export const turning = () => act('Turn the chat app', (/** @type {App} */ a, /** @type {boolean} */ on) => GatewayService.Turn({ app: a.name, on }), (_, a, on) => did(on ? `${a.title} is on.` : `${a.title} is off. Its settings are kept.`), {
  confirm: (a, on) => (on
    ? { title: `Turn on ${a.title}?`, text: `People in ${a.title} can reach the agent then. ${untrack(() => access().value?.apps.find((x) => x.name === a.name)?.summary) ?? ''}`, yes: 'Turn on' }
    : { title: `Turn off ${a.title}?`, text: 'The agent stops answering there. The settings are kept, so you can turn it on again.', yes: 'Turn off', danger: true }) })

/** The setting that holds whether an app is on. The server names it nowhere else. @param {App} a */
export const switchOf = (a) => `${a.section}.enabled`

/** Drops the connection and opens it again. */
export const reconnecting = () => act('Reconnect', (/** @type {App} */ a) => GatewayService.Reconnect({ app: a.name }), (_, a) => did(`${a.title} connects again.`))
/** Stops trying again after a failure, or goes on trying. */
export const pausing = () => act('Change the retries', (/** @type {App} */ a, /** @type {boolean} */ paused) => GatewayService.Pause({ app: a.name, paused }), (r) => did(r.message))
/** Installs or turns on what an app asks for, with the server's own question first. */
export const fixing = () => task('Fix the chat app', (/** @type {App} */ a) => GatewayService.Fix({ app: a.name, consented: true }), {
  progress: (/** @type {string[] | undefined} */ shown, m) => (m.progress ? [...(shown ?? []), m.progress] : shown), outcome: (m) => (m.said ? did(m.said) : null),
  confirm: (a) => ({ title: `Fix ${a.title}?`, text: a.fixAsk, yes: 'Fix it' }) })

export { AppAction, State }
