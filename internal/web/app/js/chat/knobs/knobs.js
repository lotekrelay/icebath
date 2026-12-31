// The controls that are always at hand: the model, the effort and what else answers in the column on the right, and when the agent asks on the
// line under the field. Alt+M, Alt+N and Alt+S reach them from anywhere in the conversation.

import { h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { computed, effect, untrack } from '../../core/signal.js'
import { number } from '../../ui/format.js'
import { button, kbd, note, outcome, show, st } from '../../ui/parts.js'
import { block } from '../part.js'
import { changer } from './change.js'
import { back } from './choices.js'
import { capital, factsOf, knownOf, lower, titled, valueOf } from './facts.js'
import { inSight, openPicker, pace, standsAt } from './picker.js'
import { effortSteps } from './steps.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('./facts.js').Knob} Knob */

/** The control each command of the server asks for. @type {Record<string, Knob>} */
export const ASKED = { model: 'model', reasoning: 'effort', personality: 'personality' }

/** The model and the effort, at the top of the column on the right. @param {Chat} chat @returns {Child} */
export function modelBlock(chat) {
  const f = factsOf(chat), change = changer(chat, f)
  const undo = (/** @type {Knob} */ k) => when(() => !!back(chat, f, k), () => h('button.link', { type: 'button', 'aria-label': () => `Use the default for ${f.title(k)[0]}`, onclick: () => { const c = back(chat, f, k); if (c && !change.pending()) change.run(c.pick) } }, 'Use the default'))
  const row = (/** @type {Knob} */ k, /** @type {string} */ name, /** @type {() => Child} */ value, key = '') => h('button.knob', { type: 'button', ref: standsAt(f, k), 'aria-haspopup': 'dialog', onclick: () => openPicker(chat, f, k) }, h('span', name), h('b', value), key ? kbd(key) : null)
  return block('Model', kbd('Alt+M'), show(chat.knobs, (c) => {
    const steps = effortSteps(chat, f, (effort, at) => change.run({ knob: 'effort', value: effort, at }))
    const answers = () => { const s = chat.now.state.value; return s?.model && s.model !== c().model && s.model !== c().modelOnce ? s : null }
    const served = () => { const s = chat.now.state.value; return s?.servedModel && s.servedModel !== (s.requestedModel || s.model) ? s.servedModel : '' }
    const mixed = () => { const m = chat.now.mixture.value; return m && m.count ? `, ${number(m.done)} of ${number(m.count)} advisers answered` : '' }
    return h('div.model',
      h('button.sel.model-at', { type: 'button', ref: standsAt(f, 'model'), 'aria-haspopup': 'dialog', 'aria-label': () => `Model: ${c().model || 'none'}`, title: () => c().model, onclick: () => openPicker(chat, f, 'model') }, h('span.clip', () => c().modelOnce || c().model || 'Pick a model')),
      h('p.help', () => (c().modelOnce ? `For the next reply only, then ${c().model} again. ` : c().model ? `${c().providerTitle}, ${f.source('model')}. ` : ''), undo('model')),
      when(() => !c().ready && !!c().unready, () => note('warn', () => c().unready)),
      () => { const s = answers(); return s ? h('p.help', st('warn', 'Another model', { bare: true }), ` ${s.model} answers now${s.providerTitle ? ` on ${s.providerTitle}` : ''}. ${capital(s.routeFrom || 'another route')} brought it in.`) : null },
      () => (served() ? h('p.help', `The provider says ${served()} answered.`) : null),
      when(() => c().efforts.length > 0, () => h('div.effort',
        h('div.row', h('button.link.plain', { type: 'button', ref: standsAt(f, 'effort'), 'aria-haspopup': 'dialog', onclick: () => openPicker(chat, f, 'effort') }, 'Effort'), kbd('Alt+N'), h('span.grow'),
          h('span', { 'aria-live': 'polite' }, () => (steps.aim() ? h('span.muted', `to ${lower(steps.aim())}...`) : f.words('effort')))),
        steps.view, h('p.help', () => `${capital(f.source('effort'))}. `, undo('effort')))),
      h('div.knobs',
        row('speed', 'Speed', () => f.words('speed'), 'Alt+S'), () => (pace(chat) ? h('p.help', pace(chat)) : null),
        when(() => c().accounts > 1, () => row('account', 'Account', () => f.words('account'))),
        when(() => !!c().mixture || (f.setting('mixture')?.options.length ?? 0) > 0, () => row('mixture', 'Mixture', () => [f.words('mixture'), mixed()]))),
      outcome(/** @type {any} */ (change.wrong)))
  }, { what: 'The model' }))
}

/** What holds for the next message and is changed most, on the line under the field, such as when the agent asks. @param {Chat} chat @returns {Child} */
export function fieldKnobs(chat) {
  const f = factsOf(chat)
  const group = 'This conversation'
  useCommands(() => [
    { title: 'Model', key: 'Alt+M', group, about: 'provider llm', run: () => openPicker(chat, f, 'model') },
    // The steps take the arrows where they stand. Without them in sight the picker has the same choices.
    { title: 'Effort', key: 'Alt+N', group, about: 'reasoning thinking', run: () => {
      const at = f.places.get('effort')?.find(inSight)?.closest('.effort')?.querySelector('.steps [tabindex="0"]')
      if (at) /** @type {HTMLElement} */ (at).focus()
      else openPicker(chat, f, 'effort')
    } },
    { title: 'Speed', key: 'Alt+S', group, about: 'fast', run: () => openPicker(chat, f, 'speed') },
    { title: 'Ask before commands', group, about: 'approvals yolo permission', run: () => openPicker(chat, f, 'approvals') },
    { title: 'Ask before edits', group, about: 'files permission', run: () => openPicker(chat, f, 'edits') },
    { title: 'Messages while a reply runs', group, about: 'queue steer interrupt busy', run: () => openPicker(chat, f, 'busy') },
    { title: 'Personality', group, about: 'tone', run: () => openPicker(chat, f, 'personality') },
  ], { shown: chat.active })
  // A command such as /model asks for a control. One that was asked for before this was here has been answered.
  let heard = untrack(() => chat.want.value.n)
  effect(() => {
    const { control, n } = chat.want.value
    if (n === heard) return
    heard = n
    const k = ASKED[control]
    if (k) untrack(() => openPicker(chat, f, k))
  })
  const editsSay = () => (f.now('edits') ? `Ask before edits: ${lower(f.words('edits'))}.` : '')
  const mode = computed(() => (f.unasked() ? 'off' : f.rules.value ? 'asks' : f.rules.state === 'broken' ? 'broken' : ''))
  return [
    when(() => mode.value === 'broken', () => h('button.btn.sm.ghost.warned', { type: 'button', title: () => f.rules.error?.message ?? '', onclick: () => f.rules.reload() }, 'Approvals unknown. Read again')),
    // One button for both, whose menu has the edits too. The edits get their own word where they say something else than the profile does.
    when(() => mode.value === 'asks' || mode.value === 'off', () => h('button.btn.sm.ghost', {
      type: 'button', ref: standsAt(f, 'approvals'), 'aria-haspopup': 'dialog', class: () => (mode.value === 'off' ? 'warned' : ''), title: () => `${f.title('approvals')[1]} ${editsSay()}`, onclick: () => openPicker(chat, f, 'approvals'),
    }, h('span', () => (mode.value === 'off' ? 'Approvals are off' : [h('span.asks-lead', 'Ask before commands: '), lower(titled(f.setting('approvals'), f.rules.value?.effectiveMode ?? ''))])))),
    when(() => !!f.now('edits') && (mode.value === 'off' || (f.chosen('edits') && f.now('edits') !== valueOf(f.setting('edits')))), () => h('button.btn.sm.ghost.wide', {
      type: 'button', ref: standsAt(f, 'edits'), 'aria-haspopup': 'dialog', class: () => (f.now('edits') === 'off' ? 'warned' : ''), title: () => f.title('edits')[1], onclick: () => openPicker(chat, f, 'edits'),
    }, h('span', () => (f.now('edits') === 'off' ? 'Edits are not asked about' : [h('span.asks-lead', 'Ask before edits: '), lower(f.words('edits'))])))),
  ]
}

/** The two or three facts a narrow window has in its head, such as "High, 34%". @param {Chat} chat @returns {string} */
export function inShort(chat) {
  const c = chat.knobs.value, s = chat.now.state.value
  if (c && !c.model) return 'No model'
  const effort = c?.effort ? titled(knownOf(chat)?.setting('effort'), c.effort) : c?.efforts.length ? 'Default' : ''
  const share = s?.contextMax ? `${Math.round((s.contextUsed / s.contextMax) * 100)}%` : ''
  return [effort, share].filter(Boolean).join(', ') || 'About this'
}
