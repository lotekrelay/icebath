// The skills of the profile: the list, narrowed the way a person looks for one, and the skill that is chosen beside it.

import { choose, h, when } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { CuratorService } from '../../gen/plugins_curator.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { load } from '../../link/load.js'
import { choices, search, segments } from '../../ui/fields.js'
import { ago } from '../../ui/format.js'
import { browse, intoList } from '../../ui/list.js'
import { button, empty, outcome, show, st } from '../../ui/parts.js'
import { commandsOf, compare, outcomesOf, skillActions, skillDetail } from './detail.js'
import { HERE, known, markOf, some, sourceOf } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Skill} Skill */

/** The kinds a person narrows the list to. @type {{ value: string, title: string, fits: (s: Skill) => boolean }[]} */
const kinds = [
  { value: '', title: 'All', fits: () => true },
  { value: 'own', title: 'Made here', fits: (s) => s.source === 'local' || s.source === 'create_dir' },
  { value: 'hub', title: 'From the hub', fits: (s) => s.source === 'hub' },
  { value: 'changed', title: 'Changed', fits: (s) => s.modified },
  { value: 'off', title: 'Off', fits: (s) => !s.essential && (!s.enabled || s.disabledOn.includes(HERE)) },
]

/** @param {import('../../shell/registry.js').Visit} visit @param {{ install: () => void, look: () => void }} go */
export function installed(visit, go) {
  const all = known()
  const query = visit.param('q'), kind = visit.param('kind'), under = visit.param('under'), project = visit.param('in')
  // Another folder has the skills of its project beside those of the profile.
  const there = load(() => (project.value ? SkillsService.List({ surface: HERE, scope: { directory: project.value } }) : null), { topics: ['skills'], name: 'The skills of the project' })
  const list = () => (project.value ? there : all)
  const curator = load(() => CuratorService.State({}), { topics: ['skills'], name: 'What the curator knows' })
  const again = () => { all.reload(); there.reload(); curator.reload() }
  const do_ = skillActions(again), went = outcomesOf(do_)
  const scope = () => (project.value ? { directory: project.value } : {})
  const tended = (/** @type {string} */ name) => curator.value?.skills.find((s) => s.name === name)
  const order = computed(() => new Map((list().value?.categories ?? []).map((c, i) => [c.name, i])))
  const rows = computed(() => {
    const words = query.value.trim().toLowerCase(), fits = kinds.find((k) => k.value === kind.value)?.fits ?? (() => true)
    return (list().value?.skills ?? []).filter((s) => fits(s) && (!under.value || s.categoryTitle === under.value) && (!words || `${s.name} ${s.description} ${s.categoryTitle} ${s.command}`.toLowerCase().includes(words)))
      .sort((a, b) => (order.value.get(a.category) ?? 999) - (order.value.get(b.category) ?? 999) || a.name.localeCompare(b.name))
  })
  /** @type {HTMLElement} */
  let el
  const read = () => setTimeout(() => {
    visit.param('part', 'read').value = 'read'
    setTimeout(() => { const text = /** @type {HTMLElement | null} */ (el.querySelector('[data-read]')); text?.focus() }, 60)
  })
  const commands = (/** @type {Skill} */ s) => commandsOf(s, tended(s.name), do_, { read, compare: () => compare(s.name, do_) })
  /** The skills that show and can be turned that way. @param {boolean} on */
  const turnable = (on) => rows.value.filter((s) => !s.essential && s.enabled !== on).map((s) => s.name)
  /** What was turned together last, whose outcome stands over the list. */
  const many = signal('')
  const turnAll = (/** @type {string[]} */ names, /** @type {boolean} */ on) => { many.value = names.join(' '); do_.turn.run(names, on, '') }
  const clear = () => { query.value = ''; kind.value = ''; under.value = '' }
  const narrowed = () => !!(query.value || kind.value || under.value)
  return h('div.tabfill', { ref: (/** @type {any} */ x) => { el = x } },
    show(all, (now) => [
      h('div.set-h.filters', search({ value: query, label: 'Filter the skills', ondown: () => intoList(el) }), segments({ label: 'Which skills', value: kind, options: () => kinds.map((k) => ({ value: k.value, title: k.title, count: () => (k.value && now().skills.filter(k.fits).length) || null })) }),
        choices({ value: under, label: 'Category', options: () => [{ value: '', title: 'Every category' }, ...now().categories.map((c) => ({ value: c.title, title: `${c.title} (${c.state})` }))] }),
        when(() => now().trusted.length > 0, () => choices({ value: project, label: 'Project', options: () => [{ value: '', title: 'Outside of projects' }, ...now().trusted.map((d) => ({ value: d, title: d }))] })),
        when(narrowed, () => h('span.row', h('span.help', () => some(rows.value.length, 'skill')),
          when(() => turnable(true).length > 0, () => button({ title: 'Turn these on', run: () => turnAll(turnable(true), true) }, { small: true, action: do_.turn })), when(() => turnable(false).length > 0, () => button({ title: 'Turn these off', run: () => turnAll(turnable(false), false) }, { small: true, action: do_.turn }))))),
      when(() => went.is(do_.turn, many.value) && many.value.includes(' '), () => h('div.inset', outcome(do_.turn))),
      choose(() => !!project.value, (other) => show(other ? there : all, () => browse({
        label: 'Skills', items: () => rows.value, key: (s) => s.name, chosen: visit.item, focus: true, commands,
        row: (s) => [h('b.clip', () => s().name), st(() => markOf(s()), () => s().shown.toLowerCase()), h('span.muted.clip', () => [s().categoryTitle, s().useCount ? `used ${s().useCount}×` : s().source === 'builtin' ? '' : sourceOf(s().source), s().lastActivity ? ago(s().lastActivity) : ''].filter(Boolean).join(' · '))],
        detail: (s) => skillDetail({ item: s, tended, scope, surfaces: () => now().surfaces, do_, went, visit, commands, changed: again }),
        empty: () => (narrowed() ? empty('No skill fits that', 'Nothing in this profile has it.', button({ title: 'Clear the filter', run: clear }), button({ title: 'Look in the hub', run: go.look }))
          : empty('No skills', 'A skill teaches the agent how to do one kind of work.', button({ title: 'Install a skill', run: go.install }, { kind: 'go' }), button({ title: 'Look in the hub', run: go.look }))),
      }), { what: 'The skills of the project' })),
    ], { what: 'The skills' }))
}
