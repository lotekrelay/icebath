// Who asks before it runs something risky: the profile, and each conversation, with where its mode comes from.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ApprovalsService } from '../gen/approvals.js'
import { ConfigService } from '../gen/config.js'
import { SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { live, signals } from '../link/live.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { follow, ongoing, writing } from '../link/sessions.js'
import { valueOf } from '../settingsform/editors.js'
import { schema } from '../settingsform/schema.js'
import { openChat } from '../shell/nav.js'
import { search, toggle } from '../ui/fields.js'
import { ago } from '../ui/format.js'
import { browse, commandButtons, intoList } from '../ui/list.js'
import { button, facts, note, outcome, show, st } from '../ui/parts.js'
import { parseValue } from '../settingsform/yaml.js'
import { MODE, OFF, standing } from './state.js'

/** @typedef {import('../gen/approvals.js').ListResponse} Rules */
/** @typedef {import('../gen/sessions.js').Session} Session */
/** @typedef {{ key: string, session: Session | null, rules: Rules }} Line One line of the list: a conversation, or the profile for a null session. */
/** @typedef {{ value: string, title: string, about: string, below?: boolean }} Choice below says it asks less than the administrator allows. */

/** How many conversations are listed. The search finds the others. */
const MOST = 40
/** The key of the profile's own line. No session has it. */
const PROFILE = 'profile'

/** The modes of the profile, strictest first, as the server describes them. @returns {Choice[]} */
const profileModes = () => (schema().setting(MODE)?.options ?? []).map((o) => ({ value: o.value, title: o.title, about: o.description }))

/** The title of a mode. @param {string} mode @param {Rules} [rules] */
export const titleOf = (mode, rules) => profileModes().find((o) => o.value === mode)?.title ?? rules?.sessionChoices.find((c) => c.value === mode)?.title ?? mode

/** The modes a conversation can be asked to take. What the server leaves out asks less than the administrator allows: it is listed as that, and the server says
 * no to it. @param {Rules} rules @returns {Choice[]} */
function sessionModes(rules) {
  if (rules.launched) return []
  const offered = rules.sessionChoices.map((c) => ({ value: c.value, title: c.title, about: c.about }))
  return [...offered, ...profileModes().filter((o) => !offered.some((c) => c.value === o.value)).map((o) => ({ ...o, below: true }))]
}

/** The mode the settings of the profile have, as it is written there. */
const written = () => { const s = schema().setting(MODE); return s ? String(valueOf(s) ?? '') : '' }

/** How strict a mode is: more asks less. @param {string} mode */
const laxness = (mode) => profileModes().findIndex((o) => o.value === mode)

/** Where the mode of a conversation comes from. @param {Line} line @param {Rules | undefined} profile @param {Rules | undefined} parent */
function source({ session, rules }, profile, parent) {
  const own = rules.sessionMode
  if (rules.launched) return rules.winning
  if (rules.pinnedMode && rules.effectiveMode === rules.pinnedMode && own !== rules.pinnedMode) return rules.winning || 'The administrator set it.'
  if (!session) return rules.winning || (schema().setting(MODE)?.changed ? 'Chosen for this profile.' : 'The default.')
  if (!own) return profile?.winning ? `The profile's. ${profile.winning}` : 'The profile\'s.'
  if (session.relation === 'subagent' && parent && parent.effectiveMode === rules.effectiveMode) return 'The same as the conversation that started it.'
  return 'Chosen for this conversation.'
}

/** @param {string} mode @param {Rules} rules */
const mark = (mode, rules) => st(mode === OFF ? 'warn' : 'ok', mode === OFF ? 'acts unasked' : `asks: ${titleOf(mode, rules).toLowerCase()}`)

/** @param {import('../shell/registry.js').Visit} visit */
export function modes(visit) {
  const profile = standing()
  const words = signal(''), asked = settled(() => words.value.trim(), 200)
  const kids = visit.param('subagents', '')
  /** What the server said about each conversation, until something about it changes. @type {Map<string, Rules>} */
  const held = new Map()
  let of = /** @type {Rules | undefined} */ (undefined)
  /** Counts what the server said changed, so a conversation that works does not make the list read again with every word. */
  const changes = signal(0), quiet = settled(() => changes.value, 400)
  live(() => SessionService.Watch({}), signals({
    opened: (m) => m.opened, name: 'Changes to the conversations',
    on: (m) => { if (!m || !m.ids.length) held.clear(); else for (const id of m.ids) held.delete(id); changes.update((n) => n + 1) },
  }))
  const list = load(async (call) => {
    quiet.value
    const rules = profile.value, search = asked.value, includeChildren = kids.value === 'yes'
    if (rules !== of) { held.clear(); of = rules }
    const { sessions } = await call(SessionService.List({ filter: { limit: MOST, search, includeChildren } }))
    // The record of a conversation can be behind what the server does, so the server is asked about each one.
    const parents = sessions.filter((s) => s.relation === 'subagent' && s.parentId).map((s) => s.parentId)
    const ids = [...new Set([...sessions.map((s) => s.id), ...parents])].filter((id) => !held.has(id))
    for (let i = 0; i < ids.length; i += 8) await Promise.all(ids.slice(i, i + 8).map(async (id) => { held.set(id, await call(ApprovalsService.List({ session: id }))) }))
    return sessions.map((session) => ({ key: session.id, session, rules: /** @type {Rules} */ (held.get(session.id)), parent: held.get(session.parentId) }))
  }, { name: 'The conversations' })
  const again = (/** @type {string} */ id) => { held.delete(id); changes.update((n) => n + 1); list.reload() }

  /** @type {HTMLElement} */
  let el
  /** The conversations. One without a mode of its own does what the profile does now, also while the server is being asked about it again: it must not say that it
   * asks when the profile no longer does. @returns {(Line & { parent?: Rules })[]} */
  const lines = () => (list.value ?? []).map((/** @type {Line & { parent?: Rules }} */ l) => (l.rules.sessionMode || !profile.value ? l : { ...l, rules: { ...l.rules, effectiveMode: profile.value.effectiveMode, winning: profile.value.winning } }))
  const free = () => lines().filter((l) => l.rules.effectiveMode === OFF).length
  return show(profile, (now) => h('div.modes', { ref: (/** @type {any} */ x) => { el = x } },
    h('div.set-h', search({ value: words, label: 'Find a conversation', ondown: () => intoList(el) }), h('label.row', toggle({ label: 'Subagents too', bare: true, on: () => kids.value === 'yes', run: (on) => { kids.value = on ? 'yes' : '' } }), h('span', 'Subagents too')),
      h('span.grow'), () => (free() ? st('warn', `${free()} ${free() === 1 ? 'conversation acts' : 'conversations act'} without asking`) : null)),
    show(list, () => browse({
      label: 'The profile and its conversations', key: (/** @type {Line} */ l) => l.key, chosen: visit.param('who', PROFILE),
      items: () => /** @type {Line[]} */ ([{ key: PROFILE, session: null, rules: now() }, ...lines()]),
      need: (l) => l.rules.effectiveMode === OFF,
      row: (l) => [h('b.clip', () => nameOf(l())), () => mark(l().rules.effectiveMode, l().rules), h('span.muted.clip', () => (l().session ? (l().rules.sessionMode ? 'its own mode' : 'as the profile') : 'the others follow')), h('span.muted', () => ago(l().session?.updated))],
      // Enter only goes somewhere. What changes a mode is in the detail.
      commands: (l) => (l.session ? [{ title: 'Go to the conversation', key: 'o', run: () => { openChat({ session: l.key }) } }] : [{ title: 'See its rules', key: 'o', run: () => { visit.param('tab', 'waiting').value = 'rules' } }]),
      detail: (l) => detail(l, profile, lines, again),
    }), { what: 'The conversations' }),
    () => (list.value && !list.value.length && asked.value ? h('p.help.pad', `No conversation has “${asked.value}” in it.`) : null)), { what: 'The approval mode' })
}

/** @param {Line} l */
const nameOf = (l) => (l.session ? l.session.title || l.session.preview || 'A conversation without a title' : `Profile ${here.profile.value}`)

/** @param {() => Line} l @param {import('../link/load.js').Source<Rules>} profile @param {() => (Line & { parent?: Rules })[]} all @param {(id: string) => void} again */
function detail(l, profile, all, again) {
  const { key, session } = untrack(l), own = !!session
  const parent = () => all().find((x) => x.key === key)?.parent
  const now = computed(() => l().rules)
  /** The mode that is chosen here: empty for a conversation that follows its profile. */
  const chosen = () => (own ? now.value.sessionMode : written() || now.value.effectiveMode)
  const read = () => { if (own) again(key); else { profile.reload(); setting.run() } }
  const setting = act('Read the setting', () => ConfigService.Get({ key: MODE }), (a) => { schema().merge([a.setting]); return did() })
  // Every change asks, so no single key makes one. What asks less also has the focus on Cancel.
  const confirm = (/** @type {string} */ mode) => {
    const base = schema().setting(MODE)
    const next = mode === 'default' ? String(parseValue(base?.defaultValue || 'null') ?? '') : mode || (profile.peek()?.effectiveMode ?? '')
    const it = own ? 'this conversation' : 'this profile'
    const about = (own ? sessionModes(now.peek()) : profileModes()).find((c) => c.value === (own ? mode : next))
    // A mode whose place among the others is not known counts as one that asks less.
    // One that was not saved counts from what the record has, since saving it is what makes it last.
    const saved = own ? untrack(l).session?.approvalMode || (profile.peek()?.effectiveMode ?? '') : now.peek().effectiveMode
    const less = laxness(next) < 0 || laxness(next) > Math.min(laxness(now.peek().effectiveMode), laxness(saved))
    return {
      title: next === OFF ? `Let ${it} act without asking?` : `${less ? 'Ask less' : 'Change who is asked'} in ${it}?`,
      text: about?.about ? `${about.title}: ${about.about}.` : '', yes: next === OFF ? 'Turn approvals off' : less ? 'Ask less' : 'Change it', danger: less,
      body: () => h('p.help', own ? 'Its subagents run under the same mode.' : 'Every conversation that has no mode of its own follows.'),
    }
  }
  const change = own
    ? act('Change the mode', (/** @type {string} */ mode) => ApprovalsService.Skip({ session: key, mode, on: false }), (a) => { read(); return did(a.note) }, { confirm })
    : act('Change the mode', (/** @type {string} */ mode) => ApprovalsService.Mode({ mode }), (a) => { read(); return did(a.note) }, { confirm })
  effect(() => { setting.outcome.value })
  // The record of a conversation that says something else than the server does was not written: the mode is lost when icebath stops.
  const unsaved = () => own && !now.value.pinnedMode && !now.value.launched && l().session?.relation !== 'subagent' && (l().session?.approvalMode ?? '') !== now.value.sessionMode
  const lost = settled(unsaved, 1500)
  const choices = () => (own ? sessionModes(now.value) : profileModes())
  // A conversation of the terminal that opened this browser is changed beside it, which the server allows to a window that follows the conversation.
  const shared = () => own && !!ongoing.value?.sessions.find((s) => s.sessionId === key)?.shared
  const joining = () => shared() && writing(key).can === undefined
  return h('div.scroll', when(shared, () => { follow(l().session?.profile ?? '', key); return null }),
    h('div.dh', h('h2', () => nameOf(l())), h('p.help', () => (own ? where(l().session) : 'Every conversation of the profile follows it unless it has a mode of its own.'))),
    when(() => now.value.effectiveMode === OFF, () => note('warn', h('strong', { 'data-free': '' }, own ? 'The agent acts without asking you in this conversation.' : 'The agent acts without asking you in this profile.'))),
    facts([['Asks', () => titleOf(now.value.effectiveMode, now.value)], ['Where that comes from', () => source(l(), profile.value, parent())]]),
    when(() => lost.value && unsaved(), () => note('warn', h('div.row.apart', h('span', () => `icebath has not saved this choice. Its record of the conversation says “${titleOf(l().session?.approvalMode || '', now.value) || 'same as the profile'}”, which counts again after a restart.`), button({ title: 'Save it again', run: () => { change.run(now.peek().sessionMode) } }, { small: true, action: change })))),
    h('div.pad.stack', () => (now.value.launched ? note('warn', now.value.winning) : null),
      show(schema().source, () => when(() => choices().length > 0, () => modeList({ label: own ? 'The mode of this conversation' : 'The mode of the profile', choices, chosen, run: (mode) => { change.run(mode) }, busy: () => change.pending.value || joining() })), { what: 'The modes' }),
      when(joining, () => st('run', 'Joining the conversation of the terminal')), outcome(change),
      own ? null : when(() => !!schema().setting(MODE)?.changed, () => h('div.row', button({ title: 'Use the default', run: () => { change.run('default') } }, { small: true, action: change })))),
    own ? h('div.pad', commandButtons(() => [{ title: 'Go to the conversation', key: 'o', run: () => { openChat({ session: key }) } }])) : null)
}

/** Where a conversation is and what it does. @param {Session | null | undefined} s */
function where(s) {
  if (!s) return ''
  const now = ongoing.value?.sessions.find((x) => x.sessionId === s.id)
  return [now?.waiting ? 'Waits for you' : now?.busy ? now.activity || 'Works now' : '', s.sourceTitle || s.surface, s.directory].filter(Boolean).join(' · ')
}

/**
 * The modes one can choose, each with what the server says it does. The arrows move and Space chooses, as in every list of single choices, and
 * what run does asks before it changes anything.
 * @param {{ label: string, choices: () => Choice[], chosen: () => string, run: (mode: string) => void, busy: () => boolean }} o
 */
export const modeList = ({ label, choices, chosen, run, busy }) => h('div.opts.modelist', { role: 'radiogroup', 'aria-label': label, 'data-rows': '', 'aria-busy': () => (busy() ? 'true' : null) },
  each(choices, (c) => c.value || 'same', (c) => h('button', {
    type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(chosen() === c.value.value),
    onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter') e.preventDefault() },
    onclick: () => { if (!busy() && chosen() !== c.peek().value) run(c.peek().value) },
  }, h('b', () => c.value.title), h('span.help', () => [c.value.about, c.value.below ? h('span.below', '. It asks less than the administrator allows.') : null]))))

