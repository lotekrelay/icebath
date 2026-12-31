// The extensions of the profile, the ones that want something first, and everything about the one that is chosen.

import { each, h, when } from '../../core/dom.js'
import { computed, signal, untrack } from '../../core/signal.js'
import { ConfigService } from '../../gen/config.js'
import { ExtensionService } from '../../gen/extensions.js'
import { SignInService } from '../../gen/signin.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { settingsForm } from '../../settingsform/form.js'
import { writeValue } from '../../settingsform/yaml.js'
import { search, form, tabs, toggle } from '../../ui/fields.js'
import { ago, moment } from '../../ui/format.js'
import { browse, commandButtons, intoList } from '../../ui/list.js'
import { dialog, menu } from '../../ui/overlay.js'
import { button, empty, facts, iconButton, kv, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { account } from '../signin.js'
import { tied } from '../tied.js'
import { inTurn } from '../skills/shared.js'
import { idleTasks } from './idle.js'
import { grantList, needFields, reviewExtension } from './review.js'
import { brief, known, loaded, markOf, outside, wants } from './shared.js'
import { updateAll } from './updates.js'

/** @typedef {import('../../gen/extensions.js').Extension} Extension */
/** @typedef {import('../../core/keys.js').Command} Command */

/** @param {import('../../shell/registry.js').Visit} visit @param {{ install: () => void, look: () => void, chosen: { value: string } }} go */
export function installed(visit, { install, look, chosen }) {
  const all = known(), query = visit.param('q')
  const turn = act('Turn the extension on or off', (/** @type {Extension} */ e, /** @type {boolean} */ on) => ExtensionService.Turn({ name: e.name, on }), (a, e, on) => loaded(a.activation, `${e.title} is ${on ? 'on' : 'off'}.`))
  const restart = act('Restart the extension', (/** @type {Extension} */ e) => ExtensionService.Restart({ name: e.name }), (_, e) => did(`${e.title} started again.`))
  const verify = act('Compare its files', (/** @type {Extension} */ e) => ExtensionService.Verify({ name: e.name }), (a) => (a.ok ? did('Its files are the ones that were installed.') : failed(a.reason)))
  const went = tied([[turn, (e) => e.name], [restart, (e) => e.name], [verify, (e) => e.name]])
  const check = act('Look for updates', () => ExtensionService.CheckUpdates({}), (a) => { const words = a.updates.length ? `${a.updates.length} ${a.updates.length === 1 ? 'has an update' : 'have updates'}: ${a.updates.map((u) => titleOf(u.name)).join(', ')}.` : 'Everything is up to date.'; return a.error ? partly(words, { detail: a.error }) : said(words) })
  const titleOf = (/** @type {string} */ name) => all.peek()?.extensions.find((e) => e.name === name)?.title || name
  const rows = computed(() => { const words = query.value.trim().toLowerCase(); return (all.value?.extensions ?? []).filter((e) => !words || `${e.name} ${e.title} ${e.description} ${e.tags.join(' ')}`.toLowerCase().includes(words)).sort((a, b) => Number(wants(b)) - Number(wants(a))) })
  const commands = (/** @type {Extension} */ e) => /** @type {Command[]} */ ([
    { title: 'Read about it', hidden: true, run: () => { /** @type {HTMLElement | null} */ (el.querySelector('.d .tabs [data-row][tabindex="0"]'))?.focus() } },
    { title: e.on ? 'Turn it off' : 'Turn it on', key: 'o', run: () => { inTurn(turn, e, !e.on) } },
    { title: e.update ? 'Review the update' : 'Look at the newest version', key: 'u', run: () => reviewExtension({ update: e.name, title: e.title }) },
    { title: 'Restart', key: 'r', when: () => e.on && !!e.runtime, run: () => { restart.run(e) } },
    { title: 'Remove', key: 'Delete', danger: true, run: () => removing(e) }])
  /** @type {HTMLElement} */
  let el
  return h('div.tabfill', { ref: (/** @type {any} */ x) => { el = x } }, show(all, (now) => [
    when(() => now().safe, () => note('warn', h('strong', 'Safe mode. '), 'This profile runs without its extensions until it is started normally.')),
    when(() => now().extensions.length > 0, () => h('div.set-h.filters', search({ value: query, label: 'Filter the extensions', ondown: () => intoList(el) }), h('span.grow'), button({ title: 'Look for updates', run: () => { check.run() } }, { small: true, action: check }), button({ title: 'Update all', key: 'a', run: () => updateAll(titleOf) }, { small: true }))),
    h('div.inset', outcome(check)),
    browse({
      label: 'Extensions', items: () => rows.value, key: (e) => e.name, chosen, focus: true, need: wants, commands,
      row: (e) => [h('b.clip', () => e().title), st(() => markOf(e()), () => e().standingLabel.toLowerCase()), h('span.muted.clip', () => (e().missing.length && wants(e()) ? `Needs ${e().missing.join(', ')}` : e().problem || e().failed || e().description))],
      detail: (e) => detail(e, { visit, commands: () => commands(e()), turn, restart, verify, went }),
      empty: () => (query.value ? empty('No extension has that in it', null, button({ title: 'Clear the filter', run: () => { query.value = '' } }))
        : empty('No extension yet', 'An extension adds tools, commands, widgets or whole services to icebath. You see what each asks for before it is installed.', button({ title: 'Look in the catalog', run: look }, { kind: 'go' }), button({ title: 'Install from a source', run: install }))),
    })], { what: 'The extensions' }))
}

/** Asks what goes with an extension, and removes it. @param {Extension} e */
function removing(e) {
  const purge = signal(false)
  dialog(`Remove ${e.title}?`, (close) => {
    const remove = act('Remove the extension', () => ExtensionService.Remove({ name: e.name, purge: purge.peek() }), () => { queueMicrotask(close); return did(`${e.title} is removed.`) })
    return h('div.confirm', h('p.prose', 'What it adds goes with it, in every conversation of this profile.'), e.packs.length ? note('warn', `It belongs to ${e.packs.length === 1 ? 'the pack' : 'the packs'} ${e.packs.join(', ')}, which ${e.packs.length === 1 ? 'lacks' : 'lack'} it then.`) : null,
      h('div.row.apart.switchline', h('span', h('b', 'Delete its data and settings too'), h('p.help', 'Otherwise they are there again when you install it again.')), toggle({ label: 'Delete its data and settings too', bare: true, on: () => purge.value, run: (on) => { purge.value = on } })), outcome(remove), terminalWay(() => [remove.outcome.value?.error]),
      h('div.row.acts', button({ title: 'Remove it', run: () => { remove.run() } }, { kind: 'no', action: remove }), button({ title: 'Keep it', run: close }, { focus: true })))
  })
}

/** @param {() => Extension} e @param {{ visit: import('../../shell/registry.js').Visit, commands: () => Command[], turn: any, restart: any, verify: any, went: ReturnType<typeof tied> }} o */
function detail(e, { visit, commands, turn, restart, verify, went }) {
  const { name } = untrack(e), part = visit.param('part', 'about')
  // Only an extension that says so has sign-ins, and the list of them is the server's.
  const signIns = load(() => SignInService.List({ profile: here.profile.value, subject: { kind: 'extension' } }), { name: 'The sign-ins' })
  const mine = computed(() => (signIns.value?.signIns ?? []).filter((s) => s.subject?.name.startsWith(`${name}:`)))
  return [
    h('div.dh', h('div.row', h('h2', () => e().title), st(() => markOf(e()), () => e().standingLabel), () => (e().update ? tag('update there', { ice: true }) : null), h('span.grow'), toggle({ label: `Turn ${e().title} on`, bare: true, on: () => e().on, run: (on) => { turn.run(untrack(e), on) }, disabled: () => turn.pending.value })), h('p.help', () => e().description)),
    h('div.inset', () => (e().problem ? note('need', h('strong', 'It cannot be loaded. '), e().problem) : null), () => (e().failed ? note('need', h('strong', 'It stopped or did not start. '), h('span.pre', e().failed)) : null)),
    when(() => e().missing.length > 0, () => h('div.inset', values(e))),
    facts([['Version', () => e().version || 'not given'], ['From', () => e().source], ['Runs as', () => e().runtime || 'files alone'], ['By', () => e().author || 'not given'], ['Installed', () => h('span', { title: moment(e().installed) }, ago(e().installed))]]),
    h('div.inset', h('div.row.acts', commandButtons(() => commands().filter((c) => !c.hidden)), iconButton('more', `More for ${name}`, (ev) => menu(/** @type {Element} */ (ev.currentTarget), () => [{ title: 'Compare its files with the installed ones', run: () => { verify.run(untrack(e)) } }]), { 'aria-haspopup': 'menu' })),
      went.shown(name), terminalWay(() => [turn, restart].filter((a) => went.is(a, name)).map((a) => a.outcome.value?.error))),
    tabs({ label: 'Parts of the extension', value: part, options: () => [
      { value: 'about', title: 'What it does', view: () => about(e, visit) },
      ...(e().settings ? [{ value: 'settings', title: 'Settings', view: () => settingsForm({ sections: [untrack(e).settings], visit }) }] : []),
      ...(mine.value.length || signIns.error ? [{ value: 'signin', title: 'Sign-ins', view: () => h('div.pad.stack', show(signIns, () => each(() => mine.value, (s) => s.subject?.name, (s) => signInOf(s.peek(), () => signIns.reload())), { what: 'The sign-ins' })) }] : []),
      ...(e().runtime ? [{ value: 'idle', title: 'When nothing happens', view: () => idleTasks(name) }] : []),
    ] }),
  ]
}

/** One sign-in an extension declares, which belongs to the window's profile. @param {import('../../gen/signin.js').SignIn} s @param {() => void} done */
const signInOf = (s, done) => h('section', label(s.title || s.subject?.name), s.about ? h('p.help', s.about) : null, account({ kind: 'extension', name: s.subject?.name ?? '' }, { profile: here.profile.peek(), title: s.title, done }))

/** What an extension brings and what it may do. @param {() => Extension} e @param {import('../../shell/registry.js').Visit} visit */
const about = (e, visit) => h('div.pad.stack',
  label('What it adds'), () => (e().adds.length ? kv(e().adds.map((a) => /** @type {[string, any]} */ ([a.names.length === 1 ? a.noun : `${a.noun}s`, a.noun === 'widget'
    ? a.names.map((n, i) => [i ? ', ' : '', h('a', { href: visit.link('', { tab: 'widgets', widget: `${e().name}/${n}` }) }, n)]) : a.names.map((n) => (a.slash ? `/${n.replace(/^\//, '')}` : n)).join(', ')]))) : h('p.help', e().running || !e().runtime ? 'It adds nothing.' : 'It says what it adds once it runs.')),
  label('What it may do'), () => grantList(e().grants),
  label('Where it is from'), kv(() => [['Address', outside(e().url)], ['Branch or tag', e().ref], ['Commit', brief(e().commit)], ['Home page', outside(e().homepage)], ['License', e().license], ['Updated', e().updated ? moment(e().updated) : ''], ['Newest version', e().update ? `${brief(e().update?.to ?? '')}, seen ${ago(e().update?.checked)}` : ''], ['Packs', e().packs.join(', ')], ['Works with', e().works.join(', ')], ['Format', e().portable ? 'Agent Plugins' : '']]),
  () => (e().tags.length ? h('div.row.wrap', e().tags.map((t) => tag(t))) : null))

/** The values an installed extension still lacks. @param {() => Extension} e */
function values(e) {
  const typed = signal(/** @type {Record<string, string>} */ ({}))
  const filled = () => Object.entries(typed.value).filter(([n, v]) => v.trim() && untrack(e).missing.includes(n))
  const save = act('Save the values', () => ConfigService.SetAll({ values: filled().map(([key, v]) => ({ key, value: writeValue(v.trim()) })) }), () => { typed.value = {}; return did('Saved in the keys of this profile.') })
  return h('section.gate.brackets', { 'aria-label': 'It needs something from you' }, h('h3', 'It needs something from you'), form({ action: save, submit: 'Save', ready: () => filled().length > 0, run: () => save.run() },
    h('p.help', 'It is on, and does not work fully until these are set.'), needFields(e().missing.map((name) => ({ name, description: '', url: '', secret: true })), typed)))
}

