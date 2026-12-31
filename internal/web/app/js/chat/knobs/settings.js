// This conversation: everything that holds here in one place with where it comes from, the names and voices of the profile, and the checks.

import { h, when } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { here } from '../../link/here.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { moveTo } from '../../link/server.js'
import { settingList } from '../../settingsform/form.js'
import { homeOf } from '../../settingsform/home.js'
import { schema } from '../../settingsform/schema.js'
import { tabs } from '../../ui/fields.js'
import { moment, number, span } from '../../ui/format.js'
import { button, kv, label, outcome, show, st } from '../../ui/parts.js'
import { confirmation } from '../asks/confirm.js'
import { changer } from './change.js'
import { back } from './choices.js'
import { factsOf } from './facts.js'
import { ASKED } from './knobs.js'
import { openPicker, standing, standsAt } from './picker.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('./facts.js').Knob} Knob */

/** @type {import('../part.js').Panel} */
export const settingsPanel = {
  title: 'This conversation', key: 'Alt+O', about: 'model effort speed account mixture personality approvals edits shortcuts fallback .env battery',
  view(chat) {
    const f = factsOf(chat), asked = untrack(() => ASKED[chat.about.value])
    // A link such as the one of /model leads to the control itself.
    if (asked) setTimeout(() => { chat.about.value = ''; openPicker(chat, f, asked) })
    const at = { get value() { return ['shortcuts', 'checks'].includes(chat.about.value) ? chat.about.value : 'holds' }, set value(v) { chat.about.value = v === 'holds' ? '' : v } }
    return h('div.holds', tabs({ label: 'This conversation', value: at, options: () => [
      { value: 'holds', title: 'In force', view: () => inForce(chat) }, { value: 'shortcuts', title: 'Shortcuts', view: () => shortcuts(chat) }, { value: 'checks', title: 'Checks', view: () => checks(chat) },
    ] }))
  },
}

/** What can be taken back in one go. @type {Knob[]} */
const RESETS = ['model', 'effort', 'speed', 'account', 'mixture', 'edits', 'busy']

/** What holds, each with its source and its control. @param {Chat} chat */
function inForce(chat) {
  const f = factsOf(chat)
  let first = true
  const row = (/** @type {Knob} */ k) => {
    const change = changer(chat, f), focus = first
    first = false
    return h('section.hold', { class: { warned: () => k === 'approvals' && f.unasked() } },
      h('button.knob', { type: 'button', ref: standsAt(f, k), 'aria-haspopup': 'dialog', 'data-focus': focus, onclick: () => { change.clear(); openPicker(chat, f, k) } }, h('span', () => f.title(k)[0]), h('b', () => f.words(k)), h('span.muted', 'Change')),
      h('p.help', () => f.title(k)[1], ' ', () => standing(chat, f, k, true), ' ', when(() => !!back(chat, f, k), () => h('button.link', { type: 'button', 'aria-label': () => `Use the default for ${f.title(k)[0]}`, onclick: () => { const c = back(chat, f, k); if (c && !change.pending()) change.run(c.pick) } }, 'Use the default'))),
      outcome(/** @type {any} */ (change.wrong)))
  }
  return show(chat.knobs, (c) => show(f.settings, () => [
    label('What answers'), row('model'), when(() => c().efforts.length > 0 || !!c().effort, () => row('effort')), row('speed'),
    when(() => c().accounts > 1, () => [row('account'), row('limit')]), row('mixture'), row('personality'),
    label('What it may do'), row('approvals'), row('edits'), row('project'),
    label('While a reply runs'), row('busy'),
    resetAll(chat),
    h('div.row.more-of', button({ title: 'How new conversations start', run: () => chat.show('defaults', '') }, { small: true, kind: 'ghost' })),
  ], { what: 'What holds here' }), { what: 'What holds here' })
}

/** Takes back everything chosen for this conversation. The server asks for the person's word first, unless they told it not to. @param {Chat} chat */
function resetAll(chat) {
  const f = factsOf(chat), change = changer(chat, f), confirmed = confirmation(chat)
  const all = () => RESETS.map((k) => back(chat, f, k)).filter((c) => c !== null)
  const run = async () => {
    const which = untrack(all), at = { id: chat.id, profile: chat.profile }, names = which.map((c) => f.title(c.pick.knob)[0].toLowerCase()).join(', ')
    // The question stands at the end of the conversation, which a panel covers on a narrow window.
    if (matchMedia('(max-width: 1140px)').matches) chat.hide()
    if (!(await confirmed.ask('defaults', `It takes back what was chosen for this conversation: ${names}.`))) return
    for (const c of which) if (!(await change.run({ ...c.pick, ask: '', at })).holds) return
  }
  return when(() => all().length > 0, () => h('div.reset', button({ title: 'Use the defaults for all of it', run }, { kind: 'no', action: confirmed.action }), outcome(confirmed.action), outcome(/** @type {any} */ (change.wrong))))
}

/** Whether the settings the window has are those of the conversation's profile. Else it says whose they are and offers to go there. @param {Chat} chat @param {string} what @param {() => Child} view */
export const ofProfile = (chat, what, view) => when(() => chat.profile === here.profile.value || !here.profile.value, view,
  () => h('div.pad', h('p.help', `${what} belong to the profile ${chat.profile}, and this window shows ${here.profile.value}.`), h('div.row.acts', button({ title: `Go to ${chat.profile}`, run: () => moveTo(chat.profile) }))))

/** The names for models, the quick commands and the personalities of the profile. @param {Chat} chat */
function shortcuts(chat) {
  const { source, byKey } = schema()
  const keys = ['agent.aliases', 'agent.quick_commands', 'agent.prompt.personalities']
  return ofProfile(chat, 'The shortcuts', () => h('div', h('p.help.pad', 'A shortcut names a model for /model, a quick command runs as /name, and a personality is chosen with /personality.'),
    h('div.setform', show(source, () => settingList({ page: /** @type {import('../../shell/registry.js').Page} */ (homeOf(keys[0])), settings: () => keys.flatMap((k) => byKey.value.get(k) ?? []), label: 'Shortcuts', focus: true }).view, { what: 'The shortcuts' }))))
}

/** The account of a credential, which the server names after its kind. @param {string} source */
const accountOf = (source) => source.split(' ').slice(1).join(' ')

/** The fallback models, the file with the keys, and the battery of the server's computer. @param {Chat} chat */
function checks(chat) {
  const found = signal(/** @type {import('../../gen/plugins_agent.js').CheckFallbacksResponse | null} */ (null)), env = signal(/** @type {import('../../gen/plugins_agent.js').ReloadEnvResponse | null} */ (null))
  /** Whether the panel is still about the profile an answer is for. @param {string} profile */
  const shows = (profile) => profile === chat.profile
  const check = act('Check the fallback models', (/** @type {boolean} */ live, /** @type {string} */ profile) => AgentService.CheckFallbacks({ profile, live }), (a, _, profile) => { if (shows(profile)) found.value = a; return did() }, {
    confirm: (live) => (live ? { title: 'Ask every fallback model for an answer?', text: 'Each one that is ready gets a short request, which its provider may charge for.', yes: 'Ask them' } : null),
  })
  const reload = act('Read the .env file again', (/** @type {string} */ profile, /** @type {string} */ sessionId) => AgentService.ReloadEnv({ profile, sessionId }), (a, profile) => { if (shows(profile)) env.value = a; return did() })
  const battery = load(() => AgentService.Battery({}), { name: 'The battery', every: 60_000 })
  /** @type {Record<string, import('../../ui/parts.js').Mark>} */
  const charge = { good: 'ok', warn: 'warn', bad: 'fail', critical: 'fail' }
  const word = (/** @type {import('../../gen/plugins_agent.js').FallbackCheck} */ r) => (r.ready ? (r.answered === null ? 'Ready' : 'Answers') : !r.configured ? 'Not set up' : !r.authReady ? 'Not signed in' : 'Gives no answer')
  effect(() => { chat.profile; untrack(() => { found.value = null; env.value = null }) })
  return h('div.checks',
    label('Fallback models'), h('p.help', 'They answer in turn when the main model fails.'),
    h('div.row', button({ title: 'Check them', run: () => { check.run(false, chat.profile) } }, { action: check, focus: true }), button({ title: 'Ask each for an answer', run: () => { check.run(true, chat.profile) } }, { action: check, kind: 'ghost' })), outcome(check),
    () => { const a = found.value; if (!a) return null
      if (!a.results.length && !a.dropped.length) return h('p.help', 'The profile names no fallback model, so a failure of the main model ends the reply.')
      return h('ol.verdicts', a.results.map((r) => h('li', st(r.ready ? 'ok' : 'fail', word(r)), h('b', r.model), h('span.muted', r.provider), r.latencyMs === null ? null : h('span.num.muted', span(r.latencyMs)),
        r.error ? h('p.help', r.error) : null, r.modelReturned && r.modelReturned !== r.model ? h('p.help', `The provider says ${r.modelReturned} answered.`) : null, accountOf(r.authSource) ? h('p.help', `Account ${accountOf(r.authSource)}`) : null)),
      a.dropped.map((d) => h('li', st('warn', 'Left out'), h('p.help', d))), a.checked ? h('li.muted', `Checked ${moment(a.checked)}`) : null) },
    label('Keys in the .env file'), h('p.help', 'Commands and tools of this conversation see the variables it sets.'),
    h('div.row', button({ title: 'Read it again', run: () => { reload.run(chat.profile, chat.id) } }, { action: reload })), outcome(reload),
    () => { const e = env.value; return e ? kv([['File', e.path], ['Sets', e.names.length ? e.names.join(', ') : 'nothing'], ['Changed', e.updated ? number(e.updated) : '']]) : null },
    when(() => !!battery.value?.available || battery.state === 'broken', () => [label('Battery of the server’s computer'), show(battery, (b) => st(() => charge[b().category] ?? '', () => {
      const { percent, charging, plugged, secondsLeft, saver } = b()
      return `${percent}%, ${charging ? 'charging' : plugged ? 'on external power' : secondsLeft ? `about ${span(secondsLeft * 1000)} left` : 'on battery'}${saver ? ', saving power' : ''}`
    }), { what: 'The battery' })]))
}
