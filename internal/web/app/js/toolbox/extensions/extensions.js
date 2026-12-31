// The page Extensions: what is installed, the catalog, the widgets, packs, what projects bring, what runs while nothing happens, what extensions send, and pets.

import { h } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { untrack } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { keyParts } from '../../settingsform/yaml.js'
import { managedValue } from '../../settingsform/managed.js'
import { tabs } from '../../ui/fields.js'
import { button } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { catalog } from './catalog.js'
import { events } from './events.js'
import { idleTasks } from './idle.js'
import { installed } from './installed.js'
import { packs } from './packs.js'
import { petsPart } from './pets/pets.js'
import { projects } from './projects.js'
import { reviewExtension } from './review.js'
import { known, wants } from './shared.js'
import { widgetsPart } from './widgets.js'

/** @param {import('../../shell/registry.js').Visit} visit */
export function extensionsPage(visit) {
  const at = visit.param('tab', 'installed'), all = known()
  // An item with a slash in it is a widget, which is how the server's action to open one arrives. It names no tab.
  const tab = { get value() { return visit.item.value.includes('/') ? 'widgets' : at.value }, set value(v) { if (visit.item.value.includes('/')) visit.item.value = ''; at.value = v } }
  const added = (/** @type {string} */ name) => { visit.go(name, { tab: 'installed' }); onto(() => !!all.value?.extensions.some((e) => e.name === name)) }
  const install = () => reviewExtension({ done: added })
  const look = () => { tab.value = 'catalog' }
  return frame(visit, {
    about: 'What others built for icebath', actions: button({ title: 'Install an extension', key: 'n', run: install }, { kind: 'go' }),
    main: tabs({ label: 'Parts of the page', value: tab, options: () => [
      { value: 'installed', title: 'Installed', count: () => { const n = all.value?.extensions.filter(wants).length; return n ? h('span.need', `${n} of ${all.value?.extensions.length}`) : all.value?.extensions.length || null }, view: () => installed(visit, { install, look, chosen: visit.item }) },
      { value: 'catalog', title: 'Catalog', view: () => catalog(visit, () => {}) },
      { value: 'widgets', title: 'Widgets', view: () => widgetsPart(visit, look) },
      { value: 'pets', title: 'Pets', view: () => petsPart(visit) },
      { value: 'packs', title: 'Packs', view: () => packs(visit) },
      { value: 'projects', title: 'Projects', view: () => projects(visit) },
      { value: 'idle', title: 'Idle tasks', view: () => idleTasks('') },
      { value: 'events', title: 'Events', view: () => events() },
      settingsTab(visit),
    ] }),
  })
}

/** What the argument of /extensions, /pets and /hatch leads to. @param {string} argument @param {string} target @returns {{ item?: string, more?: Record<string, string> }} */
export function openExtensions(argument, target) {
  const words = argument.trim().split(/\s+/).filter((w) => w && !w.startsWith('@') && !w.startsWith('-')), [verb = '', ...rest] = words, what = rest.join(' ')
  if (target === 'pets' || target === 'hatch') return { more: { tab: 'pets', ...(words.length ? { pet: words.join(' ') } : {}) } }
  switch (verb) {
    case '': case 'list': case 'updates': case 'doctor': case 'help': return {}
    case 'show': case 'update': case 'on': case 'off': case 'remove': case 'verify': case 'restart': return { item: rest[0] === 'all' ? '' : rest[0] ?? '' }
    case 'catalog': case 'install': case 'add': case 'presence': return { more: { tab: 'catalog', ...(/^[\w-]+$/.test(rest[0] ?? '') ? { entry: rest[0] } : {}) } }
    case 'idle': return rest[0] ? { item: rest[0], more: { part: 'idle' } } : { more: { tab: 'idle' } }
    case 'signins': case 'signin': case 'signout': case 'refresh': return rest[0] ? { item: rest[0].split(':')[0], more: { part: 'signin' } } : {}
    case 'pack': case 'packs': case 'validate': return { more: { tab: 'packs' } }
    case 'project': case 'projects': return { more: { tab: 'projects' } }
  }
  return /[/:~]/.test(argument) ? { more: { tab: 'catalog' } } : { item: what ? '' : verb }
}

/** The switch of one extension among the settings. Only the feature turns an extension on or off, and the setting itself does not say which one it is for.
 * @param {import('../../settingsform/editors.js').Use} use */
export function extensionEditor(use) {
  const name = keyParts(untrack(use.setting).key)[1] ?? ''
  return h('div.stack', h('p.help', 'This is for ', h('a', { href: address('extensions', name) }, () => known().value?.extensions.find((e) => e.name === name)?.title || name), '.'),
    managedValue((on) => ExtensionService.Turn({ name, on: on === true }), (a) => a.activation?.failed)(use))
}
