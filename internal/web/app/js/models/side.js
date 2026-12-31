// The left column of the Models place: its pages, with the parts of the first one under it. And what the whole place knows of the providers.

import { address } from '../core/router.js'
import { root } from '../core/signal.js'
import { ProviderService } from '../gen/provider.js'
import { load } from '../link/load.js'
import { sideNav } from '../shell/layout.js'
import { pageOf } from '../shell/registry.js'

/** @typedef {import('../gen/provider.js').Provider} Provider */

/** The providers for the whole window, for the numbers beside the page and the place. @type {import('../link/load.js').Source<import('../gen/provider.js').ListResponse> | null} */
let one = null
export const known = () => (one ??= root(() => load(() => ProviderService.List({}), { topics: ['readiness'], name: 'The providers' })))

/** What is wrong with the accounts of a provider, empty when nothing is. @param {Provider} p */
export const troubleOf = (p) => (p.disabled ? '' : p.accounts.find((a) => a.trouble)?.trouble ?? '')
/** How many providers need the person. */
export const troubled = () => { const n = (known().value?.providers ?? []).filter(troubleOf).length; return n ? { n, need: true } : null }

const parts = [{ id: 'catalog', title: 'Catalog' }, { id: 'overrides', title: 'Limits and timeouts' }, { id: 'codex', title: 'Codex app' }, { id: 'settings', title: 'Provider settings' }]
/** The title of a part of the providers page. @param {string} id */
export const partTitle = (id) => parts.find((p) => p.id === id)?.title ?? ''

/** @param {string} page @param {() => string} [part] */
export function side(page, part = () => '') {
  const pages = () => pageOf(page)?.place.pages ?? []
  const link = (/** @type {import('../shell/registry.js').Page} */ p) => { const c = p.count?.(); return { id: p.id, title: p.title, href: address(p.id), current: p.id === page && !part(), count: c?.n, need: c?.need } }
  return sideNav(() => pages().slice(0, 1).map((p) => ({ items: () => [link(p), ...parts.map((x) => ({ id: x.id, title: x.title, href: address(p.id, '', { view: x.id }), current: page === p.id && part() === x.id })), ...pages().slice(1).map(link)] })), 'Models')
}
