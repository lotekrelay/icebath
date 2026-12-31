// Bundles: several skills under one slash command.

import { each, h, when } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { area, errorOf, form, input, search } from '../../ui/fields.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, kv, label, note, outcome, show } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { known, some } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Bundle} Bundle */

/** @param {import('../../shell/registry.js').Visit} visit */
export function bundles(visit) {
  const list = load(() => SkillsService.Bundles({}), { topics: ['skills'], name: 'The bundles' })
  const chosen = visit.param('bundle')
  const remove = act('Delete the bundle', (/** @type {string} */ name) => SkillsService.DeleteBundle({ name }), (a) => { list.reload(); return did(`Deleted ${a.path}.`) }, {
    confirm: (name) => ({ title: `Delete the bundle ${name}?`, text: 'Its command goes with it. The skills it loads stay.', yes: 'Delete', danger: true }) })
  const edit = (/** @type {Bundle | null} */ b) => editor(b, () => list.value?.bundles ?? [], (saved) => { list.reload(); chosen.value = saved.slug })
  const commands = (/** @type {Bundle} */ b) => [{ title: 'Edit', key: 'e', run: () => edit(b) }, { title: 'Delete', key: 'Delete', danger: true, run: () => { remove.run(b.name) } }]
  return h('div.tabfill', h('div.set-h.filters', h('span.help.grow', 'A bundle loads several skills at once with one command.'), button({ title: 'New bundle', key: 'b', run: () => edit(null) }, { small: true })),
    h('div.inset', outcome(remove)),
    show(list, (now) => browse({
      label: 'Bundles', items: () => now().bundles, key: (b) => b.slug, chosen, commands, focus: true,
      row: (b) => [h('b.clip', () => b().name), h('span.muted', () => some(b().skills.length, 'skill')), h('span.muted.clip', () => `/${b().slug}`)],
      detail: (b) => h('div.scroll', h('div.dh', h('h2', () => b().name), h('p.help', () => b().description)), facts([['Command', () => `/${b().slug}`], ['Loads', () => some(b().skills.length, 'skill')]]),
        h('div.inset', () => (b().commandNote ? note('warn', b().commandNote) : null), commandButtons(() => commands(b()))),
        h('div.pad.stack', label('Skills'), h('ul.filelist', each(() => b().skills, (s) => s, (s) => h('li', h('a', { href: visit.link(s.peek(), {}) }, s.peek()), () => (known().value && !known().value?.skills.some((k) => k.name === s.value) ? h('span.help', ' is not in this profile') : null)))),
          when(() => b().instruction, () => [label('What the agent is told with them'), h('p.prose.pre', () => b().instruction)]), kv(() => [['File', b().path]]))),
      empty: () => empty('No bundle yet', 'Put skills that belong together under one command, such as /release for everything a release takes.', button({ title: 'New bundle', run: () => edit(null) }, { kind: 'go' })),
    }), { what: 'The bundles' }))
}

/** @param {Bundle | null} was @param {() => Bundle[]} others @param {(saved: Bundle) => void} saved */
function editor(was, others, saved) {
  const name = signal(was?.name ?? ''), about = signal(was?.description ?? ''), told = signal(was?.instruction ?? ''), query = signal('')
  const picked = signal(was?.skills ?? [])
  const slug = computed(() => name.value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, ''))
  const save = act('Save the bundle', (/** @type {boolean} */ overwrite) => SkillsService.SaveBundle({ name: name.peek().trim(), skills: picked.peek(), description: about.peek().trim(), instruction: told.peek().trim(), overwrite, renameFrom: was && was.name !== name.peek().trim() ? was.slug : '' }),
    (a) => { if (!a.bundle) return failed(''); if (stayed()) saved(a.bundle); return did(`/${a.bundle.slug} loads ${some(a.bundle.skills.length, 'skill')}.`) }, {
      confirm: (overwrite) => (overwrite && (!was || was.slug !== slug.peek()) && others().some((b) => b.slug === slug.peek()) ? { title: `Replace the bundle that has /${slug.peek()}?`, text: 'Two bundles cannot have the same command, so the one that has it goes.', yes: 'Replace it', danger: true } : null) })
  const flip = (/** @type {string} */ s) => { picked.value = picked.peek().includes(s) ? picked.peek().filter((x) => x !== s) : [...picked.peek(), s] }
  const shown = computed(() => { const q = query.value.trim().toLowerCase(); return (known().value?.skills ?? []).filter((s) => !q || `${s.name} ${s.description}`.toLowerCase().includes(q)).sort((a, b) => Number(picked.peek().includes(b.name)) - Number(picked.peek().includes(a.name)) || a.name.localeCompare(b.name)) })
  dialog(was ? `Edit ${was.name}` : 'New bundle', (close) => h('div.confirm', form({
    action: save, submit: 'Save it', cancel: close, ready: () => !!slug.value && picked.value.length > 0,
    run: async () => { if ((await save.run(!!was || others().some((b) => b.slug === slug.peek()))).tone !== 'good') return; const to = slug.peek(); close(); onto(() => others().some((b) => b.slug === to)) } },
  input({ label: 'Name', value: name, focus: true, help: () => (slug.value ? `Its command is /${slug.value}.` : 'Its command is the name in lower case with hyphens.'), error: errorOf(save, 'name') }),
  input({ label: 'What it is for', value: about }),
  h('div.f', h('div.flabel', () => `Skills, ${picked.value.length} picked`), search({ value: query, label: 'Filter the skills to pick from' }), h('div.picklines', { 'data-rows': '', role: 'group', 'aria-label': 'Skills' }, each(shown, (s) => s.name, (s) => h('button.pickline', {
    type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(picked.value.includes(s.value.name)), onclick: () => flip(s.peek().name) }, h('i.check', { 'aria-hidden': 'true' }), h('b', () => s.value.name), h('span.help.clip', () => s.value.description))))),
  area({ label: 'What the agent is told with them', value: told, rows: 3, help: 'It goes to the model beside the skills. Leave it empty for nothing.' }))), { wide: true })
}

