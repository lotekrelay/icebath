// The settings of providers that the provider service keeps itself, edited like every other setting: the server says which of its methods saves one
// (Setting.domain.rpcs), and that method is what the editor calls.

import { h } from '../core/dom.js'
import { address } from '../core/router.js'
import { untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { ProviderService } from '../gen/provider.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { managedValue } from '../settingsform/managed.js'
import { schema } from '../settingsform/schema.js'
import { keyParts } from '../settingsform/yaml.js'
import { button } from '../ui/parts.js'
import { chooseModel } from './connect.js'

/** @typedef {import('../settingsform/editors.js').Use} Use */

const text = (/** @type {any} */ v) => (v === null || v === undefined ? '' : String(v))
/** How each method saves a value. @type {Record<string, (provider: string, value: any) => any>} */
const saves = {
  Rename: (provider, v) => ProviderService.Rename({ provider, title: text(v) }),
  SetEnabled: (provider, v) => ProviderService.SetEnabled({ provider, on: v !== false }),
  SetDefaultModel: (provider, v) => ProviderService.SetDefaultModel({ provider, model: text(v) }),
  SetModels: (provider, v) => ProviderService.SetModels({ provider, models: Array.isArray(v) ? v.map(String) : v ? [String(v)] : [] }),
  UseAccount: (provider, v) => ProviderService.UseAccount({ provider, account: text(v) || '@sequential' }),
  SetOnExhausted: (provider, v) => ProviderService.SetOnExhausted({ provider, policy: text(v) || 'fail' }),
}

/** Where the providers page has something, for a setting that takes more than one value to change. @param {string} href @param {string} title @param {string} why */
const elsewhere = (href, title, why) => h('div.row', h('span.help', why), h('a.btn.sm', { href }, title))

/** @type {Record<string, (use: Use) => import('../core/dom.js').Child>} */
export const editors = {
  providers(use) {
    const s = untrack(use.setting), provider = s.domain?.resource || keyParts(s.key)[1] || ''
    const method = s.domain?.rpcs.find((r) => r in saves)
    if (method && provider) return managedValue((v) => saves[method](provider, v), (a) => a.said ?? '')(use)
    return elsewhere(address('providers', provider), 'Open the provider', 'This is set on the page of the provider.')
  },
  model(use) {
    const s = untrack(use.setting)
    const read = act('Read the setting', () => ConfigService.Get({ key: s.key }), (a) => { schema().merge([a.setting]); return did() })
    return h('div.row', button({ title: 'Choose the model', run: () => chooseModel(() => { read.run() }) }, { focus: true }), h('a.btn.ghost', { href: address('providers') }, 'Open the route'))
  },
  models: () => elsewhere(address('providers', '', { view: 'overrides' }), 'Open the limits', 'What is set about single models has its own list.'),
}
