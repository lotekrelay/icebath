// What the parts of the page Extensions share: the installed extensions and the widgets as the server follows them, how each stands, and what an
// extension that just loaded does now.

import { h } from '../../core/dom.js'
import { root } from '../../core/signal.js'
import { ExtensionService, Severity, WidgetService } from '../../gen/extensions.js'
import { live } from '../../link/live.js'
import { did, partly } from '../../link/outcome.js'

/** @typedef {import('../../gen/extensions.js').Extension} Extension */
/** @typedef {import('../../gen/extensions.js').Activation} Activation */
/** @typedef {import('../../gen/extensions.js').Widget} Widget */

/** The extensions of the profile for the whole window, for the page and for the number beside it. @type {import('../../link/load.js').Source<import('../../gen/extensions.js').ListResponse> | null} */
let one = null
export const known = () => (one ??= root(() => live(() => ExtensionService.Watch({}), { name: 'The extensions' })))

/** The number beside the page: the extensions that want something of the person, else how many there are. */
export const counted = () => { const all = known().value?.extensions; return all ? (all.some(wants) ? { n: all.filter(wants).length, need: true } : { n: all.length }) : null }

/** Whether an extension does not do what it should, or lacks something. An update alone waits for nobody. @param {Extension} e */
export const wants = (e) => e.severity === Severity.BROKEN || e.missing.length > 0 && e.severity === Severity.HEED

/** How an extension stands, as a mark. The word is Extension.standingLabel. @param {Extension} e @returns {import('../../ui/parts.js').Mark} */
export const markOf = (e) => (e.severity === Severity.BROKEN ? 'fail' : e.severity === Severity.HEED ? 'warn' : e.severity === Severity.FINE ? 'ok' : 'off')

/** The widgets of the profile, the built-in ones first. */
export const widgets = () => live(() => WidgetService.Watch({}), { name: 'The widgets' })
/** What tells one widget from another, which is also its place in the address. @param {Widget} w */
export const widgetKey = (w) => `${w.extension}/${w.key}`

/** What an extension does now that it loaded, a line for each part. @param {Activation} a */
function doing(a) {
  const now = [...a.commands.map((c) => `/${c.replace(/^\//, '')}`), ...a.hooks, ...a.apps, ...a.locales, ...a.skills]
  const later = [...a.tools, ...a.prompts]
  return [now.length ? `Active now: ${now.join(', ')}.` : '', ...a.servers.map((s) => (s.connected ? `The MCP server ${s.name} is connected with ${s.tools} ${s.tools === 1 ? 'tool' : 'tools'}.` : `The MCP server ${s.name} did not connect. ${s.error}`)),
    later.length ? `Open conversations get this with their next reply: ${later.join(', ')}.` : '', a.notice]
}

/** How turning on, installing or updating an extension went. It may be there and still not have started. @param {Activation | null} a @param {string} said */
export function loaded(a, said) {
  if (!a) return did(said)
  if (a.failed) return partly(`${said} It did not start.`, { detail: a.failed })
  return a.servers.some((s) => !s.connected) ? partly(said, { detail: doing(a) }) : did(said, { detail: doing(a) })
}

/** A link of an extension or a catalog. Only a web address becomes one. @param {string} address @param {string} [text] */
export const outside = (address, text = address) => (/^https?:\/\//i.test(address) ? h('a', { href: address, target: '_blank', rel: 'noopener noreferrer' }, text) : address)

/** A commit or a digest as a person compares it. @param {string} revision */
export const brief = (revision) => (/^[0-9a-f]{16,}$/i.test(revision) ? revision.slice(0, 12) : revision)
