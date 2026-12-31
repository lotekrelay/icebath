// The system prompt: how large each part of what a new conversation starts with is, and the prompts that conversations keep.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { signal } from '../core/signal.js'
import { PromptService } from '../gen/prompt.js'
import { SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, note as nothing, partly } from '../link/outcome.js'
import { choices, input } from '../ui/fields.js'
import { bytes, number } from '../ui/format.js'
import { button, facts, outcome, show, st } from '../ui/parts.js'
import { bars, block, firstOf, ofProfile, sheet } from './common.js'
import { counted } from './prune.js'

/** @type {Record<string, import('./common.js').Mark>} */
const files = { loaded: 'ok', truncated: 'warn', flagged: 'warn', blocked: 'fail', unreadable: 'fail' }

export function promptPart() {
  const surfaces = load(() => PromptService.Surfaces({}), { name: 'Where a conversation can start' })
  const surface = firstOf(() => surfaces.value?.caller ?? ''), folder = signal(''), settledFolder = settled(() => folder.value.trim(), 500)
  const size = load(() => (surfaces.value ? PromptService.Size({ platform: surface.value, directory: settledFolder.value ?? '' }) : null), { name: 'The size of the prompt' })
  const refresh = act('Build the stored prompts again', () => SessionService.RefreshPrompts({}), (a) => (a.sessions ? did(`${counted(a.sessions, 'One conversation builds', '% conversations build')} the prompt again with the next message.`) : nothing('No conversation keeps a prompt.')), {
    confirm: () => ({ title: 'Build the stored prompts again?', text: 'Every conversation of this profile then builds its prompt with its next message, with the skills, tools and memory of that moment. That message costs more, because the provider has no cached copy of the new prompt.', yes: 'Build them again' }) })
  const found = ofProfile(/** @type {import('../gen/sessions.js').RepairPromptsResponse | null} */ (null))
  const repair = act('Check the stored prompts', (/** @type {boolean} */ apply) => SessionService.RepairPrompts({ apply }), (a, apply) => {
    found.value = a
    if (apply) return a.held.length ? partly(`${counted(a.cleared.length, 'One prompt is', '% prompts are')} repaired.`, { detail: a.held.map((f) => f.reason) }) : did(`${counted(a.cleared.length, 'One prompt is', '% prompts are')} repaired.`)
    return a.findings.length ? partly(`${counted(a.findings.length, 'One conversation keeps', '% conversations keep')} a prompt that was built with tools missing.`) : did('Every stored prompt is in order.')
  }, { confirm: (apply) => (apply ? { title: `Repair ${counted(found.peek()?.findings.length ?? 0, 'one prompt', '% prompts')}?`, text: 'The conversation builds its prompt again with its next message, which costs more once.', yes: 'Repair' } : null) })
  return sheet(
    block('What a new conversation starts with', null,
      h('div.pad.sys-pair', h('div.f', h('label', { 'aria-hidden': 'true' }, 'Started from'), choices({ label: 'Started from', value: surface, focus: true, options: () => (surfaces.value?.surfaces ?? []).map((s) => ({ value: s.name, title: s.title, badge: s.name === surfaces.value?.caller ? 'this window' : '' })) })), input({ label: 'In the folder', value: folder, placeholder: 'No folder', help: 'A project\'s own instructions count then.' })),
      show(surfaces, () => null, { what: 'Where a conversation can start', loading: () => null }),
      show(size, (s) => [
        h('div.sys-big', h('div', h('b.num', () => bytes(s().bytes + s().toolBytes)), h('span.help', 'before the first message')), facts([['Instructions', () => `${bytes(s().bytes)}, ${number(s().chars)} characters`], ['Descriptions of tools', () => `${bytes(s().toolBytes)}, ${counted(s().tools, 'one tool', '% tools')}`], ['Model', () => s().model || 'none chosen']])),
        h('div.sys-cols', h('section', h('h3', 'Instructions, in the order they are sent'), bars(() => s().sections.map((p, i) => ({ key: `${i} ${p.name}`, name: p.name, size: p.bytes, shown: bytes(p.bytes), about: p.tier })))),
          h('section', h('h3', 'Tools, by their group'), bars(() => s().toolsets.map((t) => ({ key: t.name, name: t.name, size: t.bytes, shown: bytes(t.bytes), about: counted(t.tools, 'one tool', '% tools') }))),
            h('h3', 'By how long a provider keeps it'), bars(() => s().tiers.map((t) => ({ key: t.name, name: t.name, size: t.bytes, shown: bytes(t.bytes) }))))),
        when(() => s().contextFiles.length > 0, () => h('div.sys-lines', h('h3.pad', 'Files it looked for'), each(() => s().contextFiles, (f) => f.path, (f) => h('div.sys-line', h('span.k', () => f.value.label), h('div.v', st(() => files[f.value.status] ?? 'off', () => f.value.status), h('p.help', h('code', () => f.value.path))), h('span.muted.num', () => (f.value.loaded ? `about ${number(f.value.tokens)} tokens` : '')))))),
      ], { what: 'The size of the prompt' })),
    block('Prompts that conversations keep', [button({ title: 'Build them again', run: () => { refresh.run() } }, { small: true, action: refresh }), button({ title: 'Check them', run: () => { repair.run(false) } }, { small: true, action: repair })],
      h('p.help.pad', 'A conversation keeps the prompt it was started with, so the provider can take it from its cache. A new skill or tool reaches it once the prompt is built again.'),
      outcome(refresh), outcome(repair),
      when(() => !!found.value?.findings.length || !!found.value?.unverifiable.length, () => [h('div.sys-lines', each(() => [...(found.value?.findings ?? []), ...(found.value?.unverifiable ?? [])], (f) => f.id, (f) => h('div.sys-line', h('span.k.clip', () => f.value.id), h('div.v', () => f.value.reason)))),
        when(() => (found.value?.findings.length ?? 0) > (found.value?.cleared.length ?? 0), () => h('div.pad', button({ title: 'Repair them', run: () => { repair.run(true) } }, { action: repair })))])))
}
