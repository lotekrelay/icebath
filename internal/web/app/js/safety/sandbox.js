// Where commands run: every place the server can run the agent's commands on, what each profile uses, what is missing for the others, and the switch.

import { each, h, when } from '../core/dom.js'
import { effect, untrack } from '../core/signal.js'
import { ApprovalsService } from '../gen/approvals.js'
import { ProfileService } from '../gen/profile.js'
import { BackendService } from '../gen/terminal.js'
import { act, task } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { settingLink } from '../shell/nav.js'
import { choices } from '../ui/fields.js'
import { browse, table } from '../ui/list.js'
import { button, empty, facts, inline, note, outcome, show, st, tag } from '../ui/parts.js'
import { settingsForm } from '../settingsform/form.js'
import { frame, tabbed } from './frame.js'

/** @typedef {import('../gen/terminal.js').Backend} Backend */

/** The settings sections of the page. */
export const SANDBOX = ['terminal']

/** A command the server is asked about, to hear what a place means for what the agent may do. It never runs. */
const SAMPLE = 'rm -rf build'

/** @param {Backend} b @returns {import('../ui/parts.js').Mark} */
const markOf = (b) => (b.ready ? 'ok' : b.missing ? 'fail' : 'off')

/** @param {import('../shell/registry.js').Visit} visit */
export function sandboxPage(visit) {
  const tab = visit.param('tab', 'places'), of = visit.param('for', '')
  /** The profile the page is about: the window's own until another one is picked. */
  const profile = () => of.value || here.profile.value
  const profiles = load(() => ProfileService.List({}), { name: 'The profiles' })
  const list = load(() => BackendService.Backends({ profile: profile() }), { name: 'The places commands run' })
  const uses = load((call) => {
    if (!profiles.value) return null
    return Promise.all(profiles.value.profiles.filter((p) => !p.unusable && !p.elsewhere).map(async (p) => {
      const line = { name: p.name, title: p.displayName || p.name, now: /** @type {Backend | null} */ (null), variable: '', trouble: '' }
      // One profile that cannot say it does not hide what the others use.
      try { const a = await call(BackendService.Backends({ profile: p.name })); return { ...line, now: a.backends.find((b) => b.selected) ?? null, variable: a.variable } } catch (error) { return { ...line, trouble: error instanceof Error ? error.message : String(error) } }
    }))
  }, { name: 'What each profile uses' })
  const again = () => { list.reload(); uses.reload() }
  const picked = { get value() { return profile() }, set value(v) { of.value = v === here.profile.peek() ? '' : v } }
  return frame({
    title: 'Where commands run', about: 'What the agent\'s commands can reach',
    actions: button({ title: 'Check again', key: 'r', run: again }),
    main: tabbed({ label: 'Where commands run', value: tab, options: () => [
      { value: 'places', title: 'Places', view: () => h('div.tabbed',
        when(() => (profiles.value?.profiles.length ?? 0) > 1, () => h('div.set-h', h('span', 'Profile'), h('div.narrow', choices({ label: 'Profile', value: picked, options: () => (profiles.value?.profiles ?? []).map((p) => ({ value: p.name, title: p.displayName || p.name })) })))),
        show(list, (now) => [
          () => (now().variable ? note('warn', h('strong', 'An environment variable decides. '), h('code', now().variable), ' overrides what is chosen here.') : null),
          browse({
            label: 'Places commands can run', items: () => now().backends, key: (b) => b.name, chosen: visit.item, need: (b) => b.selected && !b.ready,
            row: (b) => [h('b', () => b().title), () => st(b().selected ? (b().ready ? 'on' : 'need') : markOf(b()), b().selected ? 'in use' : b().state), h('span.muted.clip', () => b().about)],
            detail: (b) => place(b, now, profile, again),
          })], { what: 'The places commands run' })) },
      { value: 'profiles', title: 'Profiles', view: () => show(uses, (all) => table({
        label: 'What each profile uses', items: all, key: (p) => p.name, open: (p) => { visit.go(p.now?.name ?? '', { for: p.name === here.profile.peek() ? '' : p.name }) },
        columns: [
          { title: 'Profile', class: 'name', cell: (p) => [() => p().title, () => (p().name === here.profile.value ? h('span', ' ', tag('this window')) : null)] },
          { title: 'Its commands run on', cell: (p) => () => (p().trouble ? st('fail', 'Not known') : p().now?.title ?? 'Nothing') },
          { title: 'State', cell: (p) => () => { const b = p().now; return b ? st(markOf(b), b.state) : null } },
          { title: 'More', class: 'desc', wide: true, cell: (p) => () => p().trouble || p().now?.why || (p().variable ? `${p().variable} decides.` : p().now?.about) },
        ], empty: () => empty('No profile can be used'),
      }), { what: 'What each profile uses' }) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ] }),
  })
}

/** @param {() => Backend} b @param {() => import('../gen/terminal.js').BackendsResponse} all @param {() => string} profile @param {() => void} again */
function place(b, all, profile, again) {
  const name = untrack(b).name, mine = untrack(profile)
  const verdict = (/** @type {string} */ backend) => ApprovalsService.Test({ command: SAMPLE, backend, profile: mine })
  /** What the server says about risky commands there, and about the place in use now. */
  const risk = load(() => { const now = all().backends.find((x) => x.selected)?.name ?? ''; return [verdict(name), verdict(now)] }, { name: 'What the place means for approvals' })
  const use = act('Change where commands run', () => BackendService.Use({ backend: name, profile: mine }), (a) => { again(); return a.held ? partly(a.note, { next: 'Nothing changed for the commands that run now.' }) : did(a.note) }, {
    confirm: () => {
      const [there, before] = risk.peek() ?? []
      const opens = !there || (!!before?.isolated && !there.isolated)
      return {
        // In a sandbox risky commands no longer ask, and outside of one they reach the computer. Either way something is given up.
        title: `Run commands on ${untrack(b).title}?`, yes: 'Run them there', danger: true, text: `${untrack(b).about}.`,
        body: () => [opens ? note('warn', h('strong', 'Commands leave the sandbox. '), 'They can then reach what the server can reach.') : null, there ? h('p.help', inline(there.detail)) : null, h('p.help', `It counts for the profile ${mine}, from the next command.`)],
      }
    },
  })
  const prepare = task('Prepare it', () => BackendService.Prepare({ backend: name, profile: mine }), {
    progress: (/** @type {string[] | undefined} */ lines, m) => (m.line ? [...(lines ?? []), m.line].slice(-400) : lines),
    outcome: (m) => (m.done ? (m.error ? failed(m.error) : did('It is ready.')) : null), background: true,
  })
  effect(() => { if (prepare.outcome.value) untrack(again) })
  const links = () => { const href = b().section ? settingLink(b().section) : null; return href ? h('div.row', h('a.btn.sm', { href }, `Settings of ${b().title}`)) : null }
  return h('div.scroll',
    h('div.dh', h('div.row.apart', h('h2', () => b().title), h('div.row', () => (b().selected ? st('on', 'in use') : null),
      when(() => !b().selected, () => button({ title: 'Use it', run: () => { use.run() } }, { action: use })), when(() => b().prepares, () => button({ title: 'Prepare it', run: () => { prepare.run() } }, { kind: 'ghost', action: prepare })))), h('p.help', () => b().about)),
    outcome(use), outcome(prepare),
    facts([['State', () => st(markOf(b()), b().state)], ['A sandbox of its own', () => (risk.value ? (risk.value[0].isolated ? 'Yes' : 'No') : risk.state === 'broken' ? 'Not known' : 'Reading')]]),
    () => (b().why ? note('warn', b().why) : null),
    h('div.pad.stack',
      show(risk, (now) => h('div', h('div.label', 'Risky commands there'), h('p.prose', () => inline(now()[0].detail)), h('p.help', 'What the server says about ', h('code', SAMPLE), '.')), { what: 'What the place means for approvals' }),
      h('div', h('div.label', 'What it needs'), each(() => b().checks, (c) => c.label, (c) => h('div.line.check-line', h('div.row', st(() => (c.value.ok ? 'done' : 'fail'), () => c.value.label), h('span.muted', () => c.value.state)),
        () => (c.value.detail ? h('p.help', inline(c.value.detail)) : null), () => (!c.value.ok && c.value.fix ? h('p.help.fix', inline(c.value.fix)) : null),
        () => { const href = c.value.setting && !c.value.ok ? settingLink(c.value.setting) : null; return href ? h('a.btn.sm', { href }, 'Set it') : null }), () => h('p.help', 'Nothing.'))),
      when(() => b().prepares, () => h('div', h('div.label', 'Preparing it'), h('p.help', () => b().readies),
        when(() => prepare.pending.value, () => h('div.row', button({ title: 'Stop', run: () => prepare.stop() }, { small: true }))),
        () => { const now = prepare.progress.value ?? []; return now.length ? h('pre.code.lines', { tabindex: 0, 'aria-label': 'What the preparation writes', ref: (/** @type {any} */ el) => { queueMicrotask(() => { el.scrollTop = el.scrollHeight }) } }, now.join('\n')) : null })),
      links))
}
