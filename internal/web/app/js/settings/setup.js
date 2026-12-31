// First-run setup: the steps the server says are left, each taken where it stands. The Setup page shows the whole run, and the conversation shows
// setupRun() while the server says setup is due.

import { each, h, when } from '../core/dom.js'
import { address } from '../core/router.js'
import { computed, effect, onCleanup, root, signal, untrack } from '../core/signal.js'
import { Attention, MarkAction, SetupService, StepState } from '../gen/setup.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { managedEditor } from '../settingsform/editors.js'
import { settingRow } from '../settingsform/row.js'
import { schema } from '../settingsform/schema.js'
import { layout, pageHead } from '../shell/layout.js'
import { settingLink } from '../shell/nav.js'
import { lineButton } from './line.js'
import { serviceOf } from '../shell/registry.js'
import { button, empty, inline, outcome, show, st } from '../ui/parts.js'
import { segments } from '../ui/fields.js'
import { side } from './side.js'

/** Whether setup is due, for the whole window. @type {import('../link/load.js').Source<import('../gen/setup.js').StateResponse> | null} */
let one = null
export const setupState = () => (one ??= root(() => live(() => SetupService.Watch({}), { resting: true, name: 'First-run setup' })))
/** The number beside Settings: something setup needs before the agent can reply. */
export const due = () => { const a = setupState().value?.attention; return a === Attention.RUN || a === Attention.STEP ? { n: 1, need: true } : null }

const marks = { [StepState.DONE]: 'ok', [StepState.GONE]: 'done', [StepState.SKIPPED]: 'off', [StepState.DUE]: 'need', [StepState.HIDDEN]: 'off' }
const said = { [StepState.DONE]: 'set up', [StepState.GONE]: 'reviewed', [StepState.SKIPPED]: 'skipped', [StepState.DUE]: 'waits for you', [StepState.HIDDEN]: 'not in this mode' }

/**
 * The run: how to go about it, the steps in order with the present one open, and the end.
 * @param {{ page?: boolean }} [options] page shows what belongs to the page alone: starting over, the blank slate and the reset.
 */
export function setupRun({ page = false } = {}) {
  const state = setupState()
  // The plan is read again when the server says something of it changed, in this window or another one.
  const revision = computed(() => state.value?.revision ?? '')
  const plan = load(() => { revision.value; return SetupService.Plan({}) }, { name: 'First-run setup' })
  const take = (/** @type {import('../gen/setup.js').PlanResponse} */ p) => { plan.got(p); return did(p.said) }
  const mark = act('Go on with setup', (/** @type {any} */ action, /** @type {string} */ about) => SetupService.Mark({ action, about }), take)
  const start = act('Start setup', (/** @type {string} */ way, /** @type {boolean} */ rerun) => SetupService.Start({ way, rerun }), take)
  const skip = act('Skip setup', () => SetupService.Skip({}), (a) => { if (a.plan) plan.got(a.plan); return did(a.skipped ? 'Setup is skipped. It is here when you want it.' : 'Setup was not running.') }, { confirm: () => ({ title: 'Skip the rest of setup?', text: 'Every step that still waits is skipped. The agent cannot reply until a model is set up.', yes: 'Skip it' }) })
  const prove = act('Test the step', (/** @type {string} */ step) => SetupService.Prove({ step }), (a) => { plan.reload(); return a.worked ? did(a.said) : failed(a.said) })
  const at = signal('')
  const steps = () => (plan.value?.steps ?? []).filter((s) => s.state !== StepState.HIDDEN)
  const present = computed(() => at.value || plan.value?.current || '')
  /** Which step a test was about. */
  const proved = signal('')
  const go = (/** @type {string} */ id) => { at.value = id; mark.run(MarkAction.VIEW, id) }
  const next = () => { at.value = '' }

  return show(plan, (now) => h('div.setup', { 'data-focus': page },
    h('div.setup-top', () => (now().finished ? st('ok', 'Setup is finished.') : now().ready ? st('ok', 'The agent can reply. The rest is up to you.') : st('need', `The agent cannot reply yet: ${steps().filter((s) => now().needs.includes(s.id)).map((s) => s.title).join(', ') || 'a step is missing'}.`)),
      segments({ label: 'How much to set up', value: ({ get value() { return now().way || 'quick' }, set value(way) { mark.run(MarkAction.WAY, way).then(() => { at.value = untrack(now).wayStep }) } }), options: () => now().ways.map((w) => ({ value: w.id, title: w.title })) }),
      h('p.help', () => now().ways.find((w) => w.id === (now().way || 'quick'))?.about ?? '')),
    outcome(mark), outcome(start),
    h('div.steplist', { 'data-rows': '' }, each(steps, (s) => s.id, (s) => {
      const isOpen = () => present.value === s.value.id
      const id = s.peek().id
      return h('section.setupstep', { class: { open: isOpen, need: () => s.value.state === StepState.DUE && s.value.needed } },
        h('button.steprow', { type: 'button', 'data-row': '', tabindex: -1, 'aria-expanded': () => String(isOpen()), onclick: () => (untrack(isOpen) ? (at.value = ' ') : go(id)) },
          st(() => /** @type {any} */ (marks[/** @type {keyof typeof marks} */ (s.value.state)] ?? ''), () => s.value.title), h('span.help.clip', () => s.value.found?.said || s.value.about), h('span.muted', () => said[/** @type {keyof typeof said} */ (s.value.state)] ?? '')),
        when(isOpen, () => h('div.stepbody', h('p.prose', () => inline(s.value.about)), () => (s.value.found?.said ? h('p.help', inline(s.value.found.said)) : null),
          () => (s.value.found?.offers.length ? h('ul.offers', s.value.found.offers.map((o) => h('li', o))) : null),
          choices(s.peek(), () => mark.run(MarkAction.GONE, id)),
          h('div.row.acts',
            when(() => s.value.proves && (s.value.state === StepState.DONE || s.value.found?.done === true), () => button({ title: 'Test it', run: () => { proved.value = id; prove.run(id) } }, { action: prove })),
            when(() => s.value.state === StepState.DONE || s.value.state === StepState.GONE, () => button({ title: 'Next', key: 'n', run: next }, { kind: 'go' })),
            when(() => s.value.state === StepState.DUE, () => button({ title: 'Skip this', run: () => { mark.run(MarkAction.SKIP, id).then(next) } }, { kind: 'ghost', action: mark })),
            when(() => s.value.state === StepState.SKIPPED, () => button({ title: 'Do it after all', run: () => { mark.run(MarkAction.UNSKIP, id) } }, { action: mark })),
            () => (s.value.proved ? st('ok', 'tested') : null)),
          () => (proved.value === id ? outcome(prove) : null))))
    }, () => empty('Nothing to set up in this mode', 'Choose another one above to see more steps.'))),
    h('div.row.acts', when(() => !now().finished && now().ready, () => button({ title: 'Finish', run: () => { mark.run(MarkAction.FINISH, '') } }, { kind: 'go', action: mark })),
      when(() => !now().finished && !now().progress?.started, () => button({ title: 'Start', run: () => { start.run(untrack(now).way, false) } }, { action: start })),
      when(() => !now().finished && !!now().progress?.started, () => button({ title: 'Skip the rest', run: () => { skip.run() } }, { kind: 'ghost', action: skip })),
      when(() => now().finished || page, () => button({ title: 'Go through it again', run: () => { at.value = ''; if (untrack(now).finished) mark.run(MarkAction.AGAIN, ''); else start.run(untrack(now).way, true) } }, { kind: 'ghost', action: mark }))),
    outcome(skip), page ? slate(plan) : null), { what: 'First-run setup' })
}

/** Where a step is taken: its setting right here, or the page that has it. @param {import('../gen/setup.js').Step} step @param {() => void} gone */
function choices(step, gone) {
  const { byKey, source } = schema()
  // Coming back from the step's own page counts as having looked at it.
  const leave = () => { left = true }
  let left = false
  effect(() => {
    const back = () => { if (left) { left = false; gone() } }
    addEventListener('popstate', back)
    onCleanup(() => removeEventListener('popstate', back))
  })
  if (step.setting) return show(source, () => {
    const s = byKey.value.get(step.setting)
    if (!s) return h('p.help', 'This setting is not here.')
    // A place that brought an editor for it has it work here too. Without one its page is where it is set.
    if (s.custom && !managedEditor(s)) { const page = s.domain ? serviceOf(s.domain.service) : null; if (page) return h('a.btn', { href: address(page.id), onclick: leave }, `Open ${page.title}`) }
    return h('div.fields', { 'data-rows': '' }, settingRow(() => byKey.value.get(step.setting) ?? s, { open: signal(true) }))
  }, { what: 'The setting' })
  if (step.area) return show(source, () => { const href = settingLink(step.area); return href ? h('a.btn', { href, onclick: leave }, 'Open its settings') : null }, { what: 'The settings' })
  if (step.slash) return lineButton('Open it', step.slash, leave)
  return null
}

/** Turning every optional feature off, and putting every setting back. @param {import('../link/load.js').Source<import('../gen/setup.js').PlanResponse>} plan */
function slate(plan) {
  const preview = load(() => SetupService.PreviewBlank({}), { name: 'The blank slate' })
  const again = () => { schema().source.reload(); preview.reload() }
  const blank = act('Turn the optional features off', () => SetupService.ApplyBlank({}), (a) => { again(); plan.reload(); return did(a.said, { detail: a.backupPath ? `The settings from before are in ${a.backupPath}` : '' }) },
    { confirm: () => ({ title: 'Turn every optional feature off?', text: 'The features listed here are turned off. A copy of the settings file is made first.', yes: 'Turn them off', danger: true }) })
  const reset = act('Reset the settings', () => SetupService.Reset({}), (a) => { again(); plan.got(a); return did(a.said || 'Every setting is at its default.', { detail: a.backupPath ? `The settings from before are in ${a.backupPath}` : '' }) },
    { confirm: () => ({ title: 'Put every setting of this profile back?', text: 'Every setting goes to its default and setup starts over. A copy of the settings file is made first. Keys stay.', yes: 'Reset the settings', danger: true }) })
  return h('div.slate', h('div.label', 'Start from less'), h('p.help', 'A blank slate turns every optional feature off, so you turn on only what you want.'),
    show(preview, (now) => h('details', h('summary', () => { const left = now().blanks.filter((b) => !b.already).length; return left ? `${left} of ${now().blanks.length} features would change` : 'All of them are off already' }),
      h('div.blanks', () => now().blanks.map((b) => h('div.row.apart.line', h('span', b.title), st(b.already ? 'off' : 'warn', b.already ? `${b.said} already` : `will be ${b.said}`))))), { what: 'The blank slate' }),
    h('div.row.acts', button({ title: 'Turn them off', run: () => { blank.run() } }, { kind: 'no', action: blank }), button({ title: 'Reset every setting', run: () => { reset.run() } }, { kind: 'no', action: reset })), outcome(blank), outcome(reset))
}

/** @param {import('../shell/registry.js').Visit} visit */
export const setupPage = (visit) => layout({
  sideLabel: 'Settings', side: side(() => '', visit.page.id), head: pageHead({ title: 'First-run setup', about: 'What the agent needs, and what else it can do' }),
  main: h('div.scroll.pad', setupRun({ page: true })),
})
