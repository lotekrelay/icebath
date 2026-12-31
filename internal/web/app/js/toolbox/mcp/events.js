// The events of MCP servers the agent follows, and the approvals that last.

import { each, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { ago, moment, number } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { button, empty, facts, label, note, outcome, show, st } from '../../ui/parts.js'
import { written } from '../parts.js'
import { tied } from '../tied.js'

/** @typedef {import('../../gen/plugins_mcp.js').EventSubscription} Subscription */
/** @typedef {import('../../gen/plugins_mcp.js').EventGrant} Grant */

export function events() {
  const all = load(() => McpService.Events({}), { every: 5000, name: 'The events' })
  const chosen = signal('')
  const change = act('Change the subscription', (/** @type {{ route?: string, action: string, server?: string, event?: string }} */ what) => McpService.EventAction(what), (a) => { all.reload(); return did(a.said) }, {
    confirm: ({ action, server, event }) => (action === 'remove' ? { title: `Stop following ${event}?`, text: `${server} sends no more of these events.`, yes: 'Remove', danger: true }
      : action === 'forget' ? { title: 'Forget this approval?', text: `The agent asks again before it follows ${event} of ${server}.`, yes: 'Forget it', danger: true } : null) })
  const went = tied([[change, (what) => what.route ?? '']])
  const commands = (/** @type {Subscription} */ s) => [
    s.paused ? { title: 'Resume', key: 'p', run: () => { change.run({ route: s.route, action: 'resume' }) } } : { title: 'Pause', key: 'p', run: () => { change.run({ route: s.route, action: 'pause' }) } },
    { title: 'Forget the approval', when: () => s.granted, run: () => { change.run({ action: 'forget', route: s.route, server: s.server, event: s.event }) } },
    { title: 'Remove', key: 'Delete', danger: true, run: () => { change.run({ route: s.route, action: 'remove', server: s.server, event: s.event }) } },
  ]
  /** Approvals with no subscription beside them. @param {import('../../gen/plugins_mcp.js').EventsResponse} now */
  const lone = (now) => now.grants.filter((g) => !now.subscriptions.some((s) => s.server === g.server && s.event === g.event && s.deliver === g.deliver))
  return show(all, (now) => [
    when(() => now().unreachable, () => h('div.pad', note('warn', h('strong', 'Events cannot reach this profile now. '), () => now().unreachable))), when(() => went.is(change, '') || !now().subscriptions.length, () => outcome(change)),
    when(() => now().subscriptions.length > 0, () => h('div.w-within', browse({
      label: 'Event subscriptions', items: () => now().subscriptions, key: (s) => s.route, chosen, commands, focus: true,
      row: (s) => [h('b.clip', () => s().event), st(() => markOf(s()), () => s().state), h('span.muted.clip', () => s().server)],
      detail: (s) => [h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().event), st(() => markOf(s()), () => s().state)), commandButtons(() => commands(s()))), h('p.help', () => `From ${s().server}`)), went.shown(s().route),
        when(() => s().problem, () => h('div.pad', note('warn', () => s().problem, () => (s().retryAt ? ` It tries again ${ago(s().retryAt)}, after ${number(s().tries)} tries.` : '')))),
        () => facts([['Goes to', s().deliver], ['Delivered', number(s().deliveries)], ...(s().failures ? [/** @type {[string, any]} */ (['Failed in a row', number(s().failures)])] : []), ['Last', s().lastDelivery ? ago(s().lastDelivery) : 'none yet'], ['Followed since', moment(s().created)],
          ...(s().refreshBefore ? [/** @type {[string, any]} */ (['Runs out', moment(s().refreshBefore)])] : [])]),
        h('div.pad.stack', label('What the agent does with each'), written(() => s().instructions), when(() => s().arguments && s().arguments !== '{}' && s().arguments !== 'null', () => [label('Only events that fit'), h('pre.code', { tabindex: 0, 'aria-label': 'Filter' }, () => s().arguments)]))],
    })), () => (lone(now()).length ? null : empty('The agent follows no events', 'Some servers send events, such as a new issue. Ask the agent in a conversation to follow one, and it shows here.'))),
    when(() => lone(now()).length > 0, () => h('div.pad.stack', label('Approved for good'), h('p.help', 'The agent may follow these again without asking.'),
      each(() => lone(now()), (g) => `${g.server} ${g.event} ${g.deliver}`, (g) => h('div.line.row.apart', h('span', h('b', () => g.value.event), h('span.muted', () => ` of ${g.value.server}, to ${g.value.deliver}, since ${moment(g.value.approvedAt)}`)),
        button({ title: 'Forget', run: () => { change.run({ action: 'forget', server: g.peek().server, event: g.peek().event }) } }, { small: true, kind: 'no', action: change }))))),
  ], { what: 'The events' })
}

/** @param {Subscription} s @returns {import('../../ui/parts.js').Mark} */
const markOf = (s) => (s.paused === 'failures' ? 'fail' : s.paused ? 'off' : s.problem || s.tries ? 'warn' : s.refreshBefore || s.deliveries ? 'ok' : 'run')
