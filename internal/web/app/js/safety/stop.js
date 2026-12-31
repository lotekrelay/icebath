// The emergency stop, on every page of the place: whether something is paused, by whom and since when, what waits meanwhile, and the ways to pause and to
// go on. It never says that icebath runs unless the server said so just now.

import { choose, each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { address } from '../core/router.js'
import { PauseService } from '../gen/pause.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { here } from '../link/here.js'
import { did, note as nothing, partly } from '../link/outcome.js'
import { form, input, segments } from '../ui/fields.js'
import { moment } from '../ui/format.js'
import { dialog } from '../ui/overlay.js'
import { button, inline, kv, note, st } from '../ui/parts.js'
import { schema } from '../settingsform/schema.js'
import { shownValue } from '../settingsform/editors.js'
import { settingLink } from '../shell/nav.js'
import { OFF, standing, stops, stopsKnown } from './state.js'

/** @typedef {import('../gen/pause.js').Stop} Stop */
/** @typedef {import('../gen/pause.js').Hold} Hold */

/** The key of the emergency stop, on every page of the window. The terminal has the same. */
const STOP_KEY = 'Alt+.'

/** Whether the emergency stop is open, so the key opens one and not another over it. */
const opened = signal(false)

/** The emergency stop as a command, which the place gives the whole window to keep over everything, a dialog and a question too. It pauses nothing
 * by itself. @type {import('../core/keys.js').Command} */
export const stopCommand = { title: 'Emergency stop', key: STOP_KEY, group: 'Anywhere', about: 'pause everything halt', run: () => openStop() }

/** What waits while icebath is paused, and what becomes of it. @param {() => Hold[]} holds */
const held = (holds) => h('ul.holds', each(holds, (x, i) => `${i} ${x.title}`, (x) => h('li', h('b', () => x.value.title), () => (x.value.waiting > 0 ? h('span.tag', `${x.value.waiting} waiting`) : null), h('span.help', () => x.value.resume))))

/** Who paused, when and why. @param {Stop} s @returns {[string, any][]} */
const facts = (s) => [['Paused by', s.by], ['Since', moment(s.at)], ['Reason', s.reason]]

/** Pauses. It is the same action in the dialog and wherever else it is offered. */
const pausing = () => act('Pause', (/** @type {boolean} */ everything, /** @type {string} */ reason) => PauseService.Pause({ everything, reason }), (a) => (a.already ? nothing(a.said) : did(a.said)))

/** Lifts one stop. @param {() => Hold[]} holds */
const lifting = (holds) => act('Resume', (/** @type {Stop} */ s) => PauseService.Unpause(s.profile ? { profile: s.profile, onlyProfile: true } : { everything: true }),
  (a) => (a.lifted.length ? did(a.said) : partly(a.said)), {
    confirm: (s) => ({ title: `Resume ${s.scope}?`, yes: 'Resume', danger: true, text: 'What was held starts again by itself.', body: () => [kv(facts(s)), held(() => untrack(holds))] }),
  })

/** Opens the emergency stop. The focus is on the button that pauses, so the key and Enter are enough. */
export function openStop() {
  if (opened.peek()) return
  opened.value = true
  const scope = signal('all'), reason = signal('')
  const pause = pausing()
  // What the server says a pause does to work that runs now.
  const rule = () => schema().listed.value.filter((s) => s.place === 'pause')
  dialog('Emergency stop', (close) => h('div.confirm', form({
    action: pause, submit: 'Pause now', danger: true, cancel: close,
    run: async () => { const o = await pause.run(scope.peek() === 'all', reason.peek().trim()); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } },
  },
  h('p.prose', 'Nothing starts by itself any more, until you resume.'),
  h('div.f', h('div.flabel', 'What to pause'), segments({ label: 'What to pause', value: scope, options: [{ value: 'all', title: 'Everything' }, { value: 'profile', title: `The profile ${here.profile.peek()}` }] })),
  input({ label: 'Reason', value: reason, help: 'Everyone who asks sees it. You can leave it empty.' }),
  () => { const all = rule(); return !schema().source.value ? st('run', 'Reading what happens to work that runs now') : all.length ? kv(all.map((s) => [s.title, [`${shownValue(s)}. `, h('span.help', s.description)]])) : null })),
  { mark: 'red', place: 'safety', onclose: () => { opened.value = false } })
  // The button that pauses takes the focus, not the first field: this is the one dialog where speed counts, and a pause can be taken back.
  queueMicrotask(() => /** @type {HTMLElement | null} */ (document.querySelector('.dialog .btn.no[type=submit]'))?.focus())
}

/** The line under the head of every page of the place. */
export function stopLine() {
  const source = stops()
  // The dialog says what a pause does to work that runs, which the settings say. It must not have to wait for them.
  schema()
  const holds = () => source.value?.holds ?? []
  const lift = lifting(holds)
  const others = () => (source.value?.stops ?? []).filter((s) => s.scope !== source.value?.holding?.scope)
  const stopButton = () => button({ title: 'Emergency stop', key: STOP_KEY, run: openStop }, { kind: 'no', small: true, register: false })
  return h('section.stopline', { 'aria-label': 'Emergency stop' },
    choose(() => (!stopsKnown() ? (source.state === 'loading' && !source.error ? 'reading' : 'unknown') : source.value?.holding ? 'paused' : 'runs'), (now) => {
      switch (now) {
        case 'reading': return h('div.row.stop-in', st('run', 'Reading whether icebath is paused'), h('span.grow'), stopButton())
        case 'unknown': return note('warn', h('div.row.apart', h('div', h('strong', 'It is not known whether icebath is paused. '), () => source.error?.message || here.why.value || 'The server did not answer.'),
          h('div.row', button({ title: 'Read it again', run: () => source.reload() }, { small: true }), stopButton())))
        case 'runs': return h('div.row.stop-in', st('ok', 'Not paused'), h('span.grow'), stopButton())
      }
      const s = () => /** @type {Stop} */ (source.value?.holding)
      return note('need', h('div.row.apart', h('div', h('strong', { 'data-paused': '' }, () => s()?.notice)),
        h('div.row', button({ title: 'Resume', run: () => { lift.run(untrack(s)) } }, { small: true, action: lift }), () => (s()?.profile ? stopButton() : null))),
      h('details', h('summary', 'What waits until then'), () => (s() ? kv(facts(s())) : null), held(holds)))
    }),
    each(others, (s) => s.scope, (s) => note('warn', h('div.row.apart', h('span', () => s.value.notice), button({ title: 'Resume it', run: () => { lift.run(s.peek()) } }, { small: true, action: lift })))),
    unasked())
}

/** Says that the agent acts without asking, wherever that is true. */
function unasked() {
  const rules = standing()
  return when(() => rules.value?.effectiveMode === OFF, () => note('warn', h('div.row.apart',
    h('div', h('strong', { 'data-unasked': '' }, 'The agent acts without asking you in this profile. '), () => inline(rules.value?.winning || describe(OFF))),
    h('a.btn.sm', { href: address('approvals', '', { tab: 'modes' }) }, 'Change it'))))
}

/** What the server says a mode of the profile does. @param {string} mode */
export function describe(mode) {
  const option = schema().setting('approvals.mode')?.options.find((o) => o.value === mode)
  return option?.description ? `${option.description}.` : ''
}

export { settingLink }
