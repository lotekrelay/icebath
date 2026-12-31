// The page Skills: what the agent can load, the changes that wait for the person, the hub, bundles, upkeep by the curator, and design packs.

import { h } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { untrack } from '../../core/signal.js'
import { parseValue } from '../../settingsform/yaml.js'
import { tabs } from '../../ui/fields.js'
import { button } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { bundles } from './bundles.js'
import { design } from './design.js'
import { hub } from './hub.js'
import { installSkill } from './install.js'
import { installed } from './installed.js'
import { known } from './shared.js'
import { sources } from './sources.js'
import { upkeep } from './upkeep.js'
import { waiting } from './waiting.js'

/** @param {import('../../shell/registry.js').Visit} visit */
export function skillsPage(visit) {
  const tab = visit.param('tab', 'installed'), all = known()
  const install = () => installSkill({ installed: () => all.reload(), closed: (name) => { visit.go(name); onto(() => !!all.value?.skills.some((s) => s.name === name)) } })
  return frame(visit, {
    about: 'What the agent knows how to do', actions: button({ title: 'Install a skill', key: 'n', run: install }, { kind: 'go' }),
    main: tabs({ label: 'Parts of the page', value: tab, options: () => [
      { value: 'installed', title: 'Skills', count: () => all.value?.skills.length || null, view: () => installed(visit, { install, look: () => { tab.value = 'hub' } }) },
      { value: 'waiting', title: 'Waiting', count: () => all.value?.waiting || null, view: () => waiting(visit) },
      { value: 'hub', title: 'Hub', view: () => hub(visit) },
      { value: 'bundles', title: 'Bundles', view: () => bundles(visit) },
      { value: 'upkeep', title: 'Upkeep', view: () => upkeep(visit) },
      { value: 'design', title: 'Design packs', view: () => design(visit) },
      { value: 'sources', title: 'Sources', view: () => sources(visit) },
      settingsTab(visit),
    ] }),
  })
}

/** What the argument of /skills, /curator, /design and /bundles leads to. @param {string} argument @param {string} target @returns {{ item?: string, more?: Record<string, string> }} */
export function openSkills(argument, target) {
  const [verb = '', ...rest] = argument.trim().split(/\s+/), what = rest.filter((w) => !w.startsWith('-')).join(' ')
  if (target === 'design') return { more: { tab: 'design' } }
  if (target === 'curator') {
    const see = /** @type {Record<string, string>} */ ({ skills: 'skills', changes: 'changes', revert: 'changes', snapshots: 'copies', compare: 'copies', drop: 'copies', rollback: 'copies', backup: 'copies' })[verb]
    return { more: { tab: 'upkeep', ...(see ? { see } : {}), ...(see === 'copies' && what ? { copy: what } : {}), ...(verb === 'undo' && what ? { run: what } : {}) } }
  }
  switch (verb) {
    case '': case 'list': return {}
    case 'show': case 'enable': case 'disable': case 'uninstall': case 'reset': case 'publish': return { item: rest.find((w) => !w.startsWith('-')) ?? '' }
    case 'diff': return { item: what }
    case 'modified': return { more: { kind: 'changed' } }
    case 'browse': case 'install': return { more: { tab: 'hub', find: what } }
    case 'search': case 'inspect': return { more: { tab: 'hub', find: what } }
    case 'pending': case 'approve': case 'reject': case 'approval': return { more: { tab: 'waiting', write: what } }
    case 'check': case 'update': case 'audit': case 'trust': case 'untrust': case 'snapshot': case 'tap': case 'opt-out': case 'opt-in': case 'repair-official': return { more: { tab: 'sources' } }
  }
  return { item: argument.trim() }
}

/** The settings that say which skills are off and which projects are trusted. Each skill and folder has a switch of its own on this page, so the setting shows what it has and
 * leads there. @param {import('../../settingsform/editors.js').Use} use */
export function skillsEditor(use) {
  const names = () => { const v = parseValue(use.setting().value); return Array.isArray(v) ? v.map(String) : v && typeof v === 'object' ? Object.entries(v).map(([app, off]) => `${app}: ${[off?.disabled ?? off].flat().join(', ')}`) : [] }
  const folders = untrack(use.setting).key.endsWith('trusted_project_dirs')
  return h('div.stack', () => (names().length ? h('ul.filelist', names().map((n) => h('li', n))) : h('p.help', folders ? 'No folder is trusted.' : 'None is off.')),
    h('p', h('a', { href: address('skills', '', folders ? { tab: 'sources' } : { kind: 'off' }) }, folders ? 'Trust a folder or stop trusting one' : 'Turn skills on and off')))
}
