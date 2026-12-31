// The changes to skills that wait for the person: what each would do, and approving, rejecting or changing it first.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { openChat, settingLink } from '../../shell/nav.js'
import { area, errorOf, form } from '../../ui/fields.js'
import { ago, moment } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { empty, facts, note, outcome, show, st, tag } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { known, patch } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Waiting} Waiting */

const origins = /** @type {Record<string, string>} */ ({ foreground: 'the agent, in a conversation', background_review: 'the review of a conversation', curator: 'the curator' })

/** @param {import('../../shell/registry.js').Visit} visit */
export function waiting(visit) {
  const list = load(() => SkillsService.Waiting({}), { topics: ['skills'], every: 20_000, name: 'The changes that wait' })
  const again = () => { list.reload(); known().reload() }
  const chosen = visit.param('write')
  const answer = act('Answer the change', (/** @type {string} */ id, /** @type {boolean} */ approve) => SkillsService.Answer({ id, approve }), (a) => { again(); return did(a.message) })
  const revise = act('Change it first', (/** @type {string} */ id, /** @type {string} */ operations) => SkillsService.Revise({ id, operations }), () => { again(); return did('It is changed, and still waits for you.') })
  const edit = (/** @type {Waiting} */ w) => {
    const text = signal(w.operations)
    revise.clear()
    dialog('Change it before you approve it', (close) => h('div.confirm', form({ action: revise, submit: 'Save the change', cancel: close, ready: () => !!text.value.trim() && text.value !== w.operations, run: async () => { if ((await revise.run(w.id, text.peek())).tone !== 'bad') close() } },
      h('p.prose', 'These are the operations as the agent wrote them, as JSON. Change what a skill should say, and look at the difference again before you approve it.'),
      area({ label: 'Operations', value: text, rows: 18, focus: true, error: errorOf(revise, 'operations') }))), { wide: true })
  }
  const commands = (/** @type {Waiting} */ w) => [
    { title: 'Look at the change', hidden: true, run: () => { /** @type {HTMLElement | null} */ (document.querySelector('.page:not([hidden]) .diff'))?.focus() } },
    { title: 'Approve', key: 'a', run: () => { answer.run(w.id, true) } },
    { title: 'Change it first', key: 'e', run: () => edit(w) },
    { title: 'Reject', key: 'x', danger: true, run: () => { answer.run(w.id, false) } },
  ]
  return h('div.tabfill', h('div.inset', outcome(answer), terminalWay(() => [answer.outcome.value?.error, revise.outcome.value?.error])), show(list, (now) => browse({
    label: 'Changes that wait', items: () => now().writes, key: (w) => w.id, chosen, focus: true, need: () => true, commands,
    row: (w) => [h('b.clip', () => w().skills.join(', ') || w().action), st('need', () => w().action), h('span.muted.clip', () => w().summary), h('span.muted', () => ago(w().created))],
    detail: (w) => h('div.scroll', h('section.gate.brackets', { 'aria-label': 'A change waits for your word' },
      h('div.row', h('h3', () => w().summary), () => (w().revised ? tag('changed by you', { ice: true }) : null)),
      facts([['Skill', () => w().skills.join(', ')], ['Asked by', () => origins[w().origin] ?? w().origin], ['When', () => h('span', { title: moment(w().created) }, ago(w().created))], ['From', () => w().source]]),
      () => (w().reason ? h('p.help', w().reason) : null),
      when(() => w().session, () => h('p.help', h('button.link', { type: 'button', onclick: () => { openChat({ session: w().session }) } }, 'Open the conversation it came from'))),
      () => (now().writes.some((o) => o.id !== w().id && (o.created?.getTime() ?? 0) < (w().created?.getTime() ?? 0) && o.skills.some((s) => w().skills.includes(s))) ? note('warn', 'An older change to the same skill waits too. Approving this one applies that one first.') : null),
      commandButtons(() => commands(w()).filter((c) => !c.hidden), { go: true })),
    h('div.pad', () => (w().diff ? patch(w().diff, { label: `What changes in ${w().skills.join(', ')}` }) : h('p.help', 'The server gives no difference for it.')))),
    empty: () => empty('Nothing waits for you', now().approval ? 'A change the agent wants to make to a skill shows here first, because approval is on.' : 'Changes to skills are made at once. Turn approval on, and each one waits here first.',
      now().approval ? null : h('a.btn', { href: settingLink('skills.write_approval') ?? '' }, 'Turn approval on')),
  }), { what: 'The changes that wait' }))
}
