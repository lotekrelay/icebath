// Updates: what is installed, what is newer, what an update changes, and applying it with the server's own account of every step. Removing icebath
// is at the bottom, behind a plan and a word to type.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ServerRestart, UpdateService } from '../gen/update.js'
import { ConfigService } from '../gen/config.js'
import { act, task } from '../link/act.js'
import { here } from '../link/here.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, partly } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { openOutside } from '../shell/nav.js'
import { choices, form, input } from '../ui/fields.js'
import { moment, span } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, kv, note, outcome, show, st } from '../ui/parts.js'
import { block, check, frame, nothingYet, once, reveal, runView, said, sheet, since, terminalWay, views } from './common.js'
import { part } from './health.js'
import { uninstallBlock } from './uninstall.js'

/** @typedef {import('../gen/update.js').Receipt} Receipt */
/** @typedef {import('./common.js').Mark} Mark */
/** @typedef {import('./common.js').Going} Going */
/** @typedef {{ channel?: string, branch?: string, backup?: string, noRestart?: boolean, switchBranch?: boolean, keepStash?: boolean, force?: boolean, yes?: boolean }} Wish */
/** An update that was asked for. Sent again with the same ID it does nothing twice and says how the first one ended. @typedef {{ wish: Wish, id: string }} Order */

export const UPDATES = ['updates', 'uninstall']
const LOOKING = 'updates.check'

const offered = once(() => {
  const held = signal(/** @type {string} */ (''))
  const events = live(() => UpdateService.Watch({}), { resting: true, name: 'News of updates', take: (_, m) => m, each: (m) => { if (m.kind === 'offered') held.value = m.version || m.text; else if (['none', 'done', 'completed'].includes(m.kind)) held.value = '' } })
  return { held, events }
})
/** A newer version that waits. */
export const updatesCount = () => (offered().held.value ? { n: 1 } : null)

/** @type {Record<string, [Mark, string]>} */
const outcomes = { running: ['run', 'runs'], success: ['done', 'done'], partial: ['warn', 'not finished'], failed: ['fail', 'failed'], refused: ['off', 'refused'], interrupted: ['fail', 'stopped halfway'], held: ['warn', 'waits'], current: ['done', 'nothing to do'] }
/** @param {Receipt} r @returns {[Mark, string]} */
const went = (r) => outcomes[r.outcome] ?? ['off', r.outcome]
/** @param {Receipt} r */
const entitled = (r) => (r.to?.shown || r.target ? `Update to ${r.to?.shown || r.target}` : `Update ${r.id}`)
/** The name of a step as a label. @param {string} step */
const named = (step) => { const s = step.replace(/_/g, ' '); return s ? s[0].toUpperCase() + s.slice(1) : 'Step' }
/** @param {import('../gen/update.js').Build | null} b */
const build = (b) => b?.line || b?.shown || ''

/** A name for one request that no other has. */
const requestName = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('')

/** @param {import('../shell/registry.js').Visit} visit */
export function updatesPage(visit) {
  const status = load(() => UpdateService.Status({}), { name: 'The state of this installation' }), history = load(() => UpdateService.History({}), { name: 'Past updates' })
  const again = () => { status.reload(); history.reload() }
  const news = offered().events
  // What an update another window runs says is news here too.
  effect(() => { const m = news.value; if (m && m.kind !== 'status') untrack(again) })
  const look = act('Look for a newer version', () => UpdateService.Check({}), (a) => { again(); return a.offer?.failure ? failed(a.offer.failure, { next: 'Whether there is a newer version is not known.' }) : did(a.offer?.said) })
  /** @type {import('../link/act.js').Action<[Order], Going>} */
  const apply = task('Update icebath', (/** @type {Order} */ o) => UpdateService.Apply({ options: o.wish, requestId: o.id }), {
    background: true,
    progress: (going = nothingYet(), m) => (m.line ? said(going, m.line) : m.status ? { ...going, status: m.status } : going),
    outcome: (m, o) => {
      if (m.question) return { ...nothing(''), question: { title: 'Go on with the update?', text: m.question, yes: 'Go on', danger: true }, changes: { options: { ...o.wish, yes: true } } }
      const r = m.receipt
      if (!r) return null
      again()
      const left = [...r.actions, ...r.followups].map((f) => `${f.reason} ${f.retry}`.trim())
      switch (r.outcome) {
        case 'success': case 'current': return left.length ? partly(r.reason || `icebath ${r.to?.shown ?? r.target} is installed.`, { detail: left }) : did(r.reason || (r.outcome === 'current' ? 'This is the newest version.' : `icebath ${r.to?.shown ?? r.target} is installed.`))
        case 'partial': case 'held': return partly(r.reason || 'It is not finished.', { detail: left })
      }
      return failed(r.reason || 'The update did not work.', { detail: left })
    },
  })
  // The server restarts on the new version in the middle, which cuts the stream. The one that comes back knows how the update ended.
  /** @type {Order | null} */
  let cut = null
  const go = async (/** @type {Order} */ o) => { const out = await apply.run(o); cut = out.error?.lost ? o : null }
  effect(() => { here.epoch.value; const o = cut; if (o) { cut = null; untrack(() => { go(o) }) } })
  const settle = act('Finish the update', () => UpdateService.Settle({}), (a) => { again(); return did(a.said.join('\n') || 'Nothing was left to do.') })
  const restart = act('Restart the servers', () => UpdateService.Restart({}), (a) => { again(); return did(a.said.join('\n')) }, { confirm: () => ({ title: 'Restart the servers on the older version?', text: [...(status.peek()?.stale ?? []), 'What they work on right now is cut off. This page loses its server and finds it again.'].join('\n'), yes: 'Restart them', danger: true }) })
  const looking = act('Change how updates are looked for', (/** @type {boolean} */ on) => ConfigService.Set({ key: LOOKING, value: String(on) }), (a) => { status.reload(); return did(a.note) })
  const notes = (/** @type {string} */ page) => button({ title: 'Release notes', key: 'n', run: () => openOutside(page) }, { small: true })

  /** @returns {{ mark: Mark, title: string, text: string[], act?: 'look' | 'install' | 'settle' | 'restart' }} The one thing that matters now, the most pressing first. */
  const next = () => {
    const s = status.value, o = s?.offer
    if (!s) return { mark: 'run', title: 'Reading', text: [] }
    if (apply.pending.value) return { mark: 'run', title: 'Updating icebath', text: ['It goes on when you leave this page.'] }
    if (s.going) return { mark: 'run', title: 'An update runs', text: [s.going, news.value?.text ?? ''] }
    if (s.interrupted) return { mark: 'fail', title: 'An update stopped halfway', text: [s.interrupted, 'Finishing it completes the update or puts the version before back.'], act: 'settle' }
    if (s.owed.length) return { mark: 'warn', title: 'The last update is not finished', text: s.owed.map((x) => `${named(x)}. ${s.failures[x] ?? ''}`.trim()), act: 'settle' }
    if (s.stale.length) return { mark: 'warn', title: 'A restart finishes the update', text: s.stale, act: 'restart' }
    if (s.refusal) return { mark: o?.failure ? 'fail' : 'warn', title: o?.newer ? `icebath ${o.version} is available` : 'icebath cannot update itself here', text: [s.refusal, o?.said ?? ''], act: 'look' }
    if (!o) return { mark: 'off', title: 'Nobody looked for a newer version yet', text: [`The server asks the channel ${s.channel} and installs nothing.`], act: 'look' }
    if (o.failure) return { mark: 'fail', title: 'The last check failed', text: [o.failure, 'Whether there is a newer version is not known.'], act: 'look' }
    if (o.newer) return { mark: 'on', title: `icebath ${o.version} is available`, text: [o.said], act: 'install' }
    if (o.moves) return { mark: 'warn', title: 'The channel offers an older version', text: [o.said], act: 'install' }
    return { mark: 'ok', title: o.waits ? 'Nothing newer' : 'icebath is up to date', text: [o.said] }
  }
  const now = computed(next)
  const main = () => sheet(
    show(status, (s) => [
      h('div.sys-hero', h('i.cut', { class: () => (now.value.mark === 'run' ? 'work' : now.value.mark === 'fail' ? '' : 'ice') }), h('div.grow', h('h2', () => now.value.title), h('p.prose.pre', () => reveal(now.value.text.filter(Boolean).join('\n'))),
        h('div.row.acts', when(() => now.value.act === 'install', () => button({ title: 'Update', key: 'u', run: () => chooser(s, (wish) => { go({ wish, id: requestName() }) }) }, { kind: 'go' })), when(() => now.value.act === 'settle', () => button({ title: 'Finish the update', key: 'f', run: () => { settle.run() } }, { kind: 'go', action: settle })),
          when(() => now.value.act === 'restart', () => button({ title: 'Restart the servers', key: 'o', run: () => { restart.run() } }, { kind: 'go', action: restart })), button({ title: 'Look for a newer version', key: 'c', run: () => { look.run() } }, { action: look, disabled: () => apply.pending.value }),
          button({ title: 'Channel', key: 'h', run: () => channels(s, () => { look.run() }) }, {}), when(() => !!s().offer?.page, () => notes(s().offer?.page ?? ''))))),
      outcome(look), outcome(settle), outcome(restart), terminalWay([apply, settle, restart]), runView(apply, { label: 'Updating', stop: false }),
      when(() => !!s().offer?.moves && !s().refusal && !s().offer?.failure && !apply.pending.value, () => block('What the update changes', null, plan(() => ({})))),
      block('This installation', null, facts([['Version', () => s().build?.shown || 'development build'], ['Channel', () => `${s().channel}, ${({ record: 'chosen here', stamp: 'chosen at the installation', default: 'nobody chose one' })[s().from] ?? s().from}`], ['Newest there', () => s().offer?.version || 'not known'], ['Last looked', since(() => s().offer?.checked, 'never')], ['Updates by', () => ({ release: 'a published release', checkout: 'building the source checkout' })[s().route] ?? 'nothing here']]),
        h('div.pad', kv(() => [['Build', build(s().build)], ['Installed by', s().install?.steward || s().install?.method || ''], ['Program', s().install?.program ?? ''], ['Source', s().install?.checkout ?? ''], ['How a release is verified', s().checked], ['Signing key', s().keyed ? '' : 'This build has none, so it cannot check signatures']])),
        h('div.pad', h('div.row.apart.sys-check', h('div', h('b', 'Look for newer versions by itself'), h('div.help', 'The server asks once in a while. It installs nothing by that.')), h('button.sw', { type: 'button', role: 'switch', 'aria-label': 'Look for newer versions by itself', 'aria-checked': () => String(s().looking), onclick: () => { looking.run(!s().looking) } })), outcome(looking))),
      when(() => !!s().last && went(/** @type {Receipt} */ (s().last))[0] !== 'done', () => block('The last update', button({ title: 'Show it', run: () => { visit.go('', { tab: 'history', update: s().last?.id ?? '' }) } }, { small: true }), h('p.pad', st(() => went(/** @type {Receipt} */ (s().last))[0], () => `${entitled(/** @type {Receipt} */ (s().last))}: ${went(/** @type {Receipt} */ (s().last))[1]}`)), h('p.help.pad', () => reveal(s().last?.reason ?? '')))),
    ], { what: 'The state of this installation' }),
    uninstallBlock(visit.param('remove')))
  return frame({ title: 'Updates', main: views('Updates', visit, () => [
    { value: 'update', title: 'This version', view: main }, { value: 'servers', title: 'Servers', view: () => fleetPart(restart) },
    { value: 'history', title: 'Past updates', view: () => pastPart(visit, history, settle, restart) }, { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }]) })
}

/** What an update would do, in the server's words. @param {() => Wish} wish @param {(p: import('../gen/update.js').PlanResponse | null) => void} [heard] */
function plan(wish, heard) {
  const got = load(() => UpdateService.Plan({ options: wish() }), { name: 'The plan of the update' })
  if (heard) effect(() => { const p = got.state === 'ready' && !got.busy ? got.value ?? null : null; untrack(() => heard(p)) })
  return show(got, (p) => [when(() => !!p().refusal, () => note('need', () => p().refusal)), when(() => p().back, () => note('warn', 'It goes back to an older version.')), h('ul.sys-steps', each(() => p().said, (_, i) => i, (l) => h('li', () => reveal(l.value)))), when(() => !!p().checked, () => h('p.help.pad', () => p().checked))], { what: 'The plan of the update' })
}

/** @param {() => import('../gen/update.js').StatusResponse} status @param {(wish: Wish) => void} go */
function chooser(status, go) {
  const channel = signal(''), branch = signal(''), backup = signal(''), still = signal(false), force = signal(false), move = signal(false), stash = signal(false)
  const typed = settled(() => branch.value.trim(), 500)
  /** @type {import('../core/signal.js').Signal<import('../gen/update.js').PlanResponse | null>} */
  const got = signal(/** @type {any} */ (null))
  dialog('Update icebath', (close) => {
    const list = load(() => UpdateService.Channels({}), { name: 'The channels' })
    const start = () => { close(); go({ channel: channel.peek(), branch: branch.peek().trim(), backup: backup.peek(), noRestart: still.peek(), force: force.peek(), switchBranch: move.peek(), keepStash: stash.peek() }) }
    return h('div.confirm', plan(() => ({ channel: channel.value, branch: typed.value ?? '' }), (p) => { got.value = p }),
      h('details', h('summary', 'How it runs'), h('div.sys-form.sys-gap',
        h('div.f', h('label', { 'aria-hidden': 'true' }, 'Backup first'), choices({ label: 'Backup first', value: backup, options: () => [{ value: '', title: 'As the settings say' }, { value: 'snapshot', title: 'A snapshot' }, { value: 'full', title: 'A full backup' }, { value: 'off', title: 'No backup' }] })),
        h('div.f', h('label', { 'aria-hidden': 'true' }, 'Channel, for this update'), choices({ label: 'Channel, for this update', value: channel, options: () => [{ value: '', title: `The one followed now, ${status().channel}` }, ...(list.value?.channels ?? []).filter((c) => !c.current).map((c) => ({ value: c.name, title: c.title || c.name }))] })),
        input({ label: 'Branch, for this update', value: branch, placeholder: 'The channel decides' }),
        check('Leave other servers on their version until they restart', '', still), check('Stop work in progress at once', 'Without it, a server finishes its replies and runs first.', force),
        when(() => status().route === 'checkout', () => [check('Switch the checkout to the branch of the channel', '', move), check('Leave stashed changes in the stash', '', stash)]))),
      note('warn', 'Servers that a service manager runs restart on the new version, and this page finds its server again. A server started by hand finishes its work and stops.'),
      h('div.row.acts', button({ title: 'Update now', run: start }, { kind: 'go', disabled: () => !got.value?.moves || !!got.value.refusal }), button({ title: 'Cancel', run: close }, { kind: 'ghost', focus: true })))
  }, { wide: true })
}

/** @param {() => import('../gen/update.js').StatusResponse} status @param {() => void} moved */
function channels(status, moved) {
  dialog('The channel this installation follows', (close) => {
    const list = load(() => UpdateService.Channels({}), { name: 'The channels' }), picked = signal('')
    const set = act('Change the channel', () => UpdateService.Channel({ name: picked.peek() }), (a) => { moved(); return did(a.said) })
    return h('div.confirm', terminalWay([set]), show(list, (l) => [when(() => !!l().problem, () => note('warn', () => l().problem)), form({ action: set, submit: 'Follow it', cancel: close, ready: () => !!picked.value && picked.value !== status().channel, run: async () => { if ((await set.run()).tone !== 'bad') close() } },
      h('div.opts', { role: 'radiogroup', 'aria-label': 'Channel', 'data-rows': '' }, each(() => l().channels, (c) => c.name, (c) => h('button', { type: 'button', role: 'radio', 'data-row': '', 'data-focus': c.peek().current, tabindex: -1, 'aria-checked': () => String((picked.value || (l().channels.find((x) => x.current)?.name ?? '')) === c.value.name), onclick: () => { picked.value = c.peek().name } },
        h('b', () => c.value.title || c.value.name), h('span.help', () => [c.value.about, c.value.current ? 'Followed now.' : '', c.value.into ? `It ended, and ${c.value.into} took its place.` : ''].filter(Boolean).join(' '))))))], { what: 'The channels' }))
  })
}

/** Every icebath on this computer and the build it runs. @param {import('../link/act.js').Action<any, any>} restart */
function fleetPart(restart) {
  const fleet = load(() => UpdateService.Fleet({}), { every: 15_000, name: 'The servers' })
  const waits = signal('')
  const own = act('Restart this server', (/** @type {string} */ how) => UpdateService.RestartServer({ how: /** @type {any} */ (how) }), (a) => { waits.value = a.waiting ? a.waitsFor || 'work in progress' : ''; return did(a.said) }, { confirm: (how) => (how === ServerRestart.NOW ? { title: 'Restart this server now?', text: 'The replies, runs and background work in progress are cut off. This page loses the server and finds it again.', yes: 'Restart now', danger: true }
    : how === ServerRestart.WHEN_IDLE ? { title: 'Restart this server?', text: 'It waits until the replies, runs and background work in progress are done, and works normally until then. Then this page loses the server and finds it again.', yes: 'Restart it', danger: true } : null) })
  /** @type {Record<string, [Mark, string]>} */
  const states = { current: ['ok', 'the installed version'], stale: ['warn', 'an older version'], external: ['on', 'another installation'] }
  return sheet(block('Servers of this computer', [button({ title: 'Restart this server', key: 'r', run: () => { own.run(ServerRestart.WHEN_IDLE) } }, { small: true, action: own }), button({ title: 'Restart it now', run: () => { own.run(ServerRestart.NOW) } }, { small: true, kind: 'no', action: own }), when(() => !!waits.value, () => button({ title: 'Do not restart', run: () => { own.run(ServerRestart.CANCEL) } }, { small: true, action: own })), when(() => !!fleet.value?.members.some((m) => m.state === 'stale'), () => button({ title: 'Restart the older ones', key: 'o', run: () => { restart.run() } }, { small: true, action: restart }))],
    outcome(own), when(() => !!waits.value, () => note('', 'The restart waits for ', waits, '.')), outcome(restart), terminalWay([own, restart]),
    show(fleet, (f) => [facts([['Installed', () => build(f().installed) || 'cannot be read']]), table({ label: 'Servers', items: () => f().members, key: (m) => String(m.pid), columns: [
      { title: 'Process', class: 'name', cell: (m) => () => `${m().pid}${m().self ? ', this server' : ''}` }, { title: 'Version', cell: (m) => st(() => states[m().state]?.[0] ?? 'off', () => states[m().state]?.[1] ?? m().state) }, { title: 'Runs', cell: (m) => () => m().build?.shown || 'development build' }, { title: 'Started by', wide: true, cell: (m) => () => m().supervisor || (m().purpose === 'embedded' ? 'another program' : 'hand') }, { title: 'Since', wide: true, cell: (m) => () => moment(m().since) }, { title: 'Program', class: 'desc', wide: true, cell: (m) => () => m().program }] })], { what: 'The servers' })))
}

/** @param {import('../shell/registry.js').Visit} visit @param {import('../link/load.js').Source<import('../gen/update.js').HistoryResponse>} history @param {import('../link/act.js').Action<any, any>} settle @param {import('../link/act.js').Action<any, any>} restart */
function pastPart(visit, history, settle, restart) {
  const chosen = visit.param('update')
  const commands = (/** @type {Receipt} */ r) => [
    ...(r.followups.length || ['interrupted', 'running'].includes(r.outcome) ? [{ title: 'Finish it', key: 'f', run: () => { settle.run() } }] : []),
    ...([...r.actions, ...r.followups].some((f) => f.step === 'restart') ? [{ title: 'Restart the servers', key: 'o', run: () => { restart.run() } }] : []),
  ]
  // A link may name an update the list does not have, by the start of its ID.
  const lone = load(() => { const id = chosen.value; return id && history.value && !history.value.receipts.some((r) => r.id === id) ? UpdateService.Receipt({ id }) : null }, { name: 'That update' })
  effect(() => { const r = lone.value?.receipt; if (r) untrack(() => { if (history.peek()?.receipts.some((x) => x.id === r.id)) chosen.value = r.id }) })
  return [outcome(settle), outcome(restart), when(() => lone.state === 'broken', () => note('warn', () => lone.error?.message ?? '')), h('div.sys-fill', show(history, (x) => browse({
    label: 'Past updates', items: () => { const one = lone.value?.receipt; return one && !x().receipts.some((r) => r.id === one.id) ? [one, ...x().receipts] : x().receipts }, key: (r) => r.id, chosen, focus: true, commands,
    row: (r) => [h('b.clip', () => entitled(r())), st(() => went(r())[0], () => went(r())[1]), h('span.muted', since(() => r().started))],
    detail: (r) => h('div.scroll', h('div.dh', h('h2', () => entitled(r())), h('p.help', st(() => went(r())[0], () => reveal(r().reason) || went(r())[1]))), commandButtons(() => commands(r())),
      when(() => r().actions.length + r().followups.length > 0, () => part('Left to do', h('div.sys-lines', each(() => [...r().actions, ...r().followups], (_, i) => i, (f) => h('div.sys-line', h('span.k', () => named(f.value.step)), h('div.v', () => reveal(f.value.reason), h('p.help', () => reveal(f.value.retry)))))))),
      part('About it', kv(() => [['From', build(r().from)], ['To', build(r().to) || r().target], ['Channel', r().channel], ['Verified', r().checked], ['Asked for by', ({ client: 'an icebath window', slash: '/update in a conversation', chat: 'a chat app', service: 'the server itself' })[r().by] ?? r().by], ['Started', moment(r().started)], ['Took', r().finished && r().started ? span(/** @type {Date} */ (r().finished).getTime() - /** @type {Date} */ (r().started).getTime()) : ''], ['First ran', moment(r().completed)], ['Backup before it', r().backupSnapshot || r().backupArchive], ['ID', r().id]])),
      each(() => r().backupProblems, (_, i) => i, (p) => note('warn', () => reveal(p.value))),
      part('Step by step', h('div.sys-lines', each(() => r().steps, (_, i) => i, (s) => h('div.sys-line', h('span.k', () => named(s.value.name)), h('div.v', st(() => (s.value.ok ? 'done' : 'fail'), () => reveal(s.value.detail) || 'done')))))),
      when(() => r().processes.length > 0, () => part('Other icebath processes', h('div.sys-lines', each(() => r().processes, (p) => p.pid, (p) => h('div.sys-line', h('span.k', () => `Process ${p.value.pid}`), h('div.v', () => p.value.outcome || p.value.answer || 'no answer'))))))),
    empty: () => empty('No update yet', 'Each update leaves a receipt here: what it installed, what it did step by step, and what is left to do.'),
  }), { what: 'Past updates' }))]
}
