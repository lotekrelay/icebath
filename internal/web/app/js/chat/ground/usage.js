// What the conversation has used: tokens by kind, calls and cost, for the model, for the helpers and for the subagents.

import { each, h, when } from '../../core/dom.js'
import { effect } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { load } from '../../link/load.js'
import { money, number, short, span } from '../../ui/format.js'
import { button, empty, kv, label, show } from '../../ui/parts.js'
import { block } from '../part.js'
import { breakdown } from './context.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('../../gen/sessions.js').Usage} Usage */
/** @typedef {import('../../gen/sessions.js').Session} Session */

/** @param {(Usage | null)[]} all */
const sum = (all) => all.reduce((t, u) => (u ? { read: t.read + u.input + u.cacheRead + u.cacheWrite, fresh: t.fresh + u.input, cached: t.cached + u.cacheRead, kept: t.kept + u.cacheWrite, output: t.output + u.output, calls: t.calls + u.apiCalls, cost: t.cost + (u.billed || u.actualCost ? u.actualCost : u.estimatedCost) } : t),
  { read: 0, fresh: 0, cached: 0, kept: 0, output: 0, calls: 0, cost: 0 })

/** What usage cost and how sure that is. A cost the server does not know is never a zero. @param {Usage} u @returns {[said: string, note: string]} */
export function costOf(u) {
  if (u.billed || u.actualCost > 0) return [money(u.actualCost), 'Billed by the provider.']
  if (u.costStatus === 'included' || u.mode === 'subscription_included') return ['Included in your plan', '']
  if (u.estimatedCost > 0) return [`About ${money(u.estimatedCost)}`, u.costSource && u.costSource !== 'none' ? `Price from ${u.costSource.replace(/_/g, ' ')}.` : '']
  return u.apiCalls ? ['Not known', 'The server has no price for this model.'] : ['Nothing yet', '']
}

/** What it depends on, so it is read again when more was used. @param {Chat} chat */
const moves = (chat) => { const s = chat.now.state.value; void [s?.cost, s?.contextUsed, chat.now.busy.value, chat.now.agents.value.map((a) => a.id + a.status).join()] }

/** Its block in the column on the right. @param {Chat} chat @returns {Child} */
export function usageBlock(chat) {
  const source = load(() => { moves(chat); return chat.id ? SessionService.Resolve({ ref: chat.id, profile: chat.profile }) : null }, { name: 'What the conversation used' })
  effect(() => { source.states.value })
  const used = () => source.value?.session?.usage ?? null
  return when(() => !!used()?.apiCalls, () => block('Usage', h('button.link', { type: 'button', onclick: () => chat.show('usage', '') }, 'All of it'),
    h('dl.kv.tally', () => { const u = used(); if (!u) return null; const t = sum([u]); return [h('dt', 'This conversation'), h('dd.num.r', costOf(u)[0]), h('dt', 'Tokens in, from cache'), h('dd.num.r', `${short(t.read)}, ${t.read ? Math.round((t.cached / t.read) * 100) : 0}%`), h('dt', 'Tokens out'), h('dd.num.r', short(t.output))] })))
}

/**
 * What a conversation and every subagent under it used. Each subagent works in a session of its own, which the server lists with its parent, and
 * what a summary split off belongs to the one it continues.
 * @param {(c: any) => Promise<any>} call @param {string} id @param {string} profile
 */
async function spent(call, id, profile) {
  const { session } = await call(SessionService.Get({ id, profile }))
  let first = session
  if (session?.conversationId && session.conversationId !== id) first = (await call(SessionService.Resolve({ ref: session.conversationId, profile }))).session ?? session
  const { sessions } = await call(SessionService.List({ filter: { profile, startedAfter: first?.created ?? undefined, relations: ['subagent', 'continuation'], includeChildren: true, includeArchived: true, includeHidden: true, includeEmpty: true } }))
  /** @type {{ id: string, goal: string, model: string, usage: (Usage | null)[] }[]} */
  const agents = []
  /** Whose each session is: -1 for the conversation's own. */
  const at = new Map([[id, -1], [first?.id ?? id, -1]])
  let left = /** @type {Session[]} */ ([...sessions]).sort((a, b) => (a.created?.getTime() ?? 0) - (b.created?.getTime() ?? 0))
  // A parent can be listed after its child when both began in the same second.
  for (let grew = true; grew;) {
    grew = false
    left = left.filter((s) => {
      let under = at.get(s.parentId)
      if (under === undefined || at.has(s.id)) return under === undefined
      grew = true
      if (s.relation === 'subagent') { under = agents.length; agents.push({ id: s.id, goal: (s.preview || s.title || s.subagentId).split('\n')[0], model: s.model, usage: [] }) }
      at.set(s.id, under)
      if (under >= 0) agents[under].usage.push(s.usage)
      return false
    })
  }
  return { session, agents }
}

/** @param {Chat} chat */
function usage(chat) {
  const source = load((call) => { moves(chat); const { id, profile } = chat; return id ? spent(call, id, profile) : null }, { name: 'What the conversation used' })
  return show(source, (now) => {
    const u = () => /** @type {Usage} */ (now().session?.usage), t = () => sum([now().session?.usage]), state = () => chat.now.state.value
    const helpers = () => Object.entries(/** @type {Record<string, Usage>} */ (now().session?.helpers ?? {}))
    return h('div.pad.stack', () => (!u()?.apiCalls ? empty('Nothing is used yet', 'The first reply starts the count.') : [
      label('Tokens'),
      breakdown(() => [{ key: 'new', title: 'Read, new', size: t().fresh }, { key: 'cached', title: 'Read, from the cache', size: t().cached }, { key: 'kept', title: 'Put into the cache', size: t().kept }, { key: 'out', title: 'Written', size: t().output }], () => t().read + t().output, number),
      u().reasoning ? h('p.help', `${number(u().reasoning)} of the written tokens were reasoning.`) : null,
      kv(() => [['Together', `${number(t().read + t().output)} tokens`], ['Model calls', number(u().apiCalls)], ['Cost', [costOf(u())[0], costOf(u())[1] ? h('p.help', costOf(u())[1]) : null]], ['Speed', u().tier],
        ['A call takes', state()?.latency ? span((state()?.latency ?? 0) * 1000) : ''], ['It writes', state()?.tokensPerSecond ? `${number(Math.round(state()?.tokensPerSecond ?? 0))} tokens a second` : '']]),
    ]),
    when(() => helpers().length > 0, () => [label('Helpers'), h('p.help', 'Smaller tasks beside the conversation, such as its title and its summaries.'), lines(() => helpers().map(([name, use]) => ({ key: name, title: name.replace(/_/g, ' '), use: [use], model: '' })))]),
    when(() => now().agents.length > 0, () => [label('Subagents'), lines(() => now().agents.map((/** @type {{ id: string, goal: string, model: string, usage: (Usage | null)[] }} */ a) => ({ key: a.id, title: a.goal || 'Subagent', use: a.usage, model: a.model })))]),
    h('div.row', button({ title: 'Limits of the account', run: () => chat.say('/usage') }, { disabled: () => chat.mine() !== true })), h('p.help', 'The server answers in the conversation with what the account has left.'))
  }, { what: 'What the conversation used', idle: () => empty('Nothing is used yet', 'The first message starts the count.') })
}

/** @param {() => { key: string, title: string, use: (Usage | null)[], model: string }[]} all */
const lines = (all) => h('div.usedby', each(all, (l) => l.key, (l) => {
  const t = () => sum(l.value.use)
  return h('div', h('span', () => l.value.title, () => (l.value.model ? h('span.muted', ` ${l.value.model}`) : null)), h('span.num.r', () => `${short(t().read)} in, ${short(t().output)} out`), h('span.num.r', () => (t().cost ? money(t().cost) : '')))
}))

/** @type {import('../part.js').Panel} */
export const usagePanel = { title: 'Usage', wide: true, about: 'tokens cost price', view: usage }
