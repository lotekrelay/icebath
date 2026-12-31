// The design packs: sets of skills for making interfaces, the engine one of them checks with, and what those checks found.

import { each, h, when } from '../../core/dom.js'
import { ConfigService } from '../../gen/config.js'
import { PackageService } from '../../gen/packages.js'
import { DesignService } from '../../gen/plugins_design.js'
import { act, task } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { toggle } from '../../ui/fields.js'
import { button, empty, kv, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { known } from './shared.js'

/** The program the server names as the engine (DesignService). */
const ENGINE = 'impeccable'
const places = /** @type {Record<string, string>} */ ({ named: 'the engine setting', home: 'its own installer', cached: 'its own launcher', managed: 'icebath', path: 'this computer\'s PATH' })

/** @param {import('../../shell/registry.js').Visit} visit */
export function design(visit) {
  const now = load(() => DesignService.Status({}), { topics: ['skills'], name: 'The design packs' })
  const again = () => { now.reload(); known().reload() }
  const turn = act('Turn the pack on or off', (/** @type {string} */ key, /** @type {boolean} */ on) => ConfigService.Set({ key, value: String(on) }), (a) => { again(); return did(a.note) })
  const install = task('Install the engine', () => PackageService.Install({ names: [ENGINE] }), {
    background: true, progress: (/** @type {string | undefined} */ was, m) => m.progress?.text || m.line?.text || was,
    outcome: (m) => { if (!m.done) return null; again(); return m.done.ok ? did('The engine is installed.') : failed(m.done.error || m.done.failed.map((x) => `${x.name}: ${x.detail}`).join('\n')) } })
  return h('div.scroll', show(now, (s) => h('div.pad.stack', h('p.prose', 'A pack is a set of skills for designing and checking interfaces. One that is on adds its commands to every conversation.'), outcome(turn),
    each(() => s().packs, (p) => p.name, (p) => h('section.pack', h('div.row', h('h3', () => p.value.title || p.value.name), st(() => (p.value.on ? 'ok' : 'off'), () => (p.value.on ? 'on' : 'off')), h('span.muted', () => p.value.version), h('span.grow'), toggle({ label: `Turn ${p.value.title || p.value.name} on`, bare: true, on: () => p.value.on, run: (on) => { turn.run(p.value.setting, on) }, disabled: () => turn.pending.value })),
      h('p.help', () => p.value.about), () => (p.value.skills.length ? h('div.row.wrap', p.value.skills.map((k) => (p.value.on ? h('a.tag', { href: visit.link(k, {}) }, `/${k}`) : tag(`/${k}`)))) : null),
      kv(() => [['By', p.value.author], ['License', p.value.license], ['Home page', /^https?:/.test(p.value.homepage) ? h('a', { href: p.value.homepage, target: '_blank', rel: 'noopener noreferrer' }, p.value.homepage) : p.value.homepage]])),
    () => empty('No design pack', 'This server ships none.')),
    label('The engine that checks a design'),
    h('div.row', st(() => (s().engine?.program ? 'ok' : 'off'), () => (s().engine?.program ? `Impeccable ${s().engine?.version}` : 'Not installed')), h('span.help', () => (s().checks ? 'Files are checked as the agent writes them and before it finishes.' : 'Nothing is checked while the agent works.')), h('span.grow'),
      button({ title: 'Install the engine', run: () => { install.run() } }, { action: install, label: () => (s().engine?.program ? 'Install it again' : 'Install the engine') })),
    () => (s().engine?.error && !s().engine?.program ? h('p.help', s().engine?.error) : null), when(() => install.pending.value, () => h('p.help', { role: 'status' }, () => install.progress.value ?? 'Starting')), outcome(install),
    kv(() => { const e = s().engine; return e ? [['Program', e.program], ['It came from', places[e.source] ?? e.source], ['Version the skill wants', e.pinned], ['Release file', e.asset], ['Its launcher keeps it in', e.cache], ['Passed over', e.passed.join('\n')]] : [] }),
    label('Checking what is written'),
    kv(() => [['Hallmark lint', s().lintEverywhere ? 'in every folder' : s().lintProjects.length ? s().lintProjects.join(', ') : 'nowhere'], ['Node.js', s().node || 'not found, and the lint needs it'], ['The packs are in', s().folder]]),
    () => (s().overrides.length ? note('warn', `Variables of the server's environment decide some of this: ${s().overrides.join(', ')}`) : null),
    h('p', h('a', { href: settingLink('skills.design') ?? '' }, 'Change where and what is checked')),
    label('What the checks found so far'), () => (s().tallies.length ? h('ul.filelist', s().tallies.map((t) => h('li', st(t.outcome === 'clean' ? 'ok' : t.outcome === 'failed' ? 'fail' : 'warn', t.said || `${t.check}: ${t.count} ${t.outcome}`)))) : h('p.help', 'No check has run since the server started.')))
  , { what: 'The design packs' }))
}
