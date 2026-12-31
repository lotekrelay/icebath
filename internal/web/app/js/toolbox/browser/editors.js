// Editors for the settings the services of these pages save with calls of their own, by the domain the server gives them.

import { h } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { untrack } from '../../core/signal.js'
import { Kind, GenerateService } from '../../gen/plugins_generate.js'
import { Use, WebService } from '../../gen/plugins_web.js'
import { VaultService } from '../../gen/vault.js'
import { managedValue } from '../../settingsform/managed.js'

/** @typedef {import('../../settingsform/editors.js').Use} Edited */
/** @typedef {import('../../core/dom.js').Child} Child */

/** The key of the setting that is edited, whose last part says what it is for. @param {Edited} use */
const keyOf = (use) => untrack(use.setting).key
const text = (/** @type {any} */ v) => (v === null || v === undefined ? '' : String(v))

/** @type {Record<string, (use: Edited) => Child>} */
export const outsideEditors = {
  // The key of the vault moves with its setting, and every other setting of the domain turns a password manager on or off: vault.<name>.enabled.
  vault: (use) => {
    const [, name, enabled] = keyOf(use).split('.')
    return managedValue((v) => (enabled ? VaultService.SetSource({ name, on: v !== false }) : VaultService.MoveKey({ to: text(v) || 'file' })), (a) => a.note)(use)
  },
  web: (use) => {
    const last = keyOf(use).split('.').at(-1)
    // The plan of a service is one of the plans that service has, which its own part of the page lists.
    if (last === 'provider_tier') return h('p.help', h('a', { href: address('web') }, 'Choose the plan of a service'), ' on the page Web search.')
    return managedValue((v) => WebService.Choose({ backend: text(v), use: last === 'search_backend' ? Use.SEARCH : last === 'extract_backend' ? Use.PAGES : Use.BOTH }), (a) => a.note)(use)
  },
  'generate.images': managedValue((v) => GenerateService.Choose({ kind: Kind.IMAGE, service: text(v) }), (a) => a.note),
  'generate.videos': (use) => managedValue((v) => (keyOf(use).endsWith('.enabled') ? GenerateService.Videos({ on: v === true }) : GenerateService.Choose({ kind: Kind.VIDEO, service: text(v) })), (a) => a.note)(use),
}
