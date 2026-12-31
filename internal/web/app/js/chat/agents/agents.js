// The subagents: the ones of this conversation as a tree that changes while they work, one of them with everything known about it and what it
// writes, and the ones of every earlier reply, which the server saves. chat.now.agents has what the conversation's stream told, and Subagents has
// what no stream tells: the limits, the pause, what waits and what never started.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { clock } from '../../core/settled.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed, note } from '../../link/outcome.js'
import { area, form, toggle } from '../../ui/fields.js'
import { ago, moment, money, number, short, span, when as clockTime } from '../../ui/format.js'
import { taking } from '../part.js'
import { button, empty, kv, label, note as said, outcome, show, st } from '../../ui/parts.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/plugins_agent.js').Subagent} Subagent */
/** @typedef {import('../../gen/plugins_agent.js').SpawnTree} SpawnTree */
/** @typedef {Subagent & { waits: string }} Agent waits says what a stopped one waits for before it goes on by itself. */

/** How often what no stream tells is read while the panel shows. */
const EVERY = 4000
/** How many saved replies are read at first, and each time more are asked for. */
const PAGE = 30

/** How a subagent stands. @type {Record<string, [mark: import('../../ui/parts.js').Mark, words: string]>} */
const STANDS = {
  queued: ['off', 'queued'], running: ['run', 'working'], completed: ['done', 'done'], failed: ['fail', 'failed'], error: ['fail', 'failed'], timeout: ['warn', 'out of time'], interrupted: ['off', 'stopped'], waiting: ['warn', 'goes on later'],
}
/** @param {Agent | Subagent} a @returns {[mark: import('../../ui/parts.js').Mark, words: string]} */
const stand = (a) => STANDS[a.status] ?? ['off', a.status || 'unknown']
/** @param {Agent | Subagent} a */
const works = (a) => a.status === 'running' || a.status === 'queued'
/** @param {Agent | Subagent} a */
const titleOf = (a) => a.goal.replace(/\s+/g, ' ').trim() || 'Subagent'
/** A time the server knows. It writes the first day of its calendar for one it does not. @param {Date | null | undefined} at */
const known = (at) => (at && at.getFullYear() > 1970 ? at : null)
/** @param {number} n @param {string} one @param {string} [many] */
const count = (n, one, many = `${one}s`) => `${number(n)} ${n === 1 ? one : many}`

/** What it does now, or what it came to, on one line. @param {Agent | Subagent} a */
function doing(a) {
  if (works(a)) return a.kind === 'tool' || a.tool ? [a.tool, a.preview].filter(Boolean).join(' ') : a.text
  return a.status === 'interrupted' ? '' : a.failureWords || a.summary
}

/** A tree as a list with depths, each subagent before those it started. @template {Subagent} T @param {readonly T[]} all @returns {{ id: string, a: T, depth: number }[]} */
function grown(all) {
  const ids = new Set(all.map((a) => a.id))
  /** @type {{ id: string, a: T, depth: number }[]} */
  const out = []
  const placed = new Set()
  const put = (/** @type {T} */ a, /** @type {number} */ depth) => {
    if (placed.has(a.id)) return
    placed.add(a.id)
    out.push({ id: a.id, a, depth })
    for (const c of all) if (c.parentId === a.id) put(c, depth + 1)
  }
  for (const a of all) if (!a.parentId || !ids.has(a.parentId)) put(a, 0)
  for (const a of all) put(a, 0)
  return out
}

/** The rows of a tree. @param {() => readonly (Agent | Subagent)[]} all @param {(id: string) => void} open */
function rows(all, open) {
  const now = clock()
  const took = (/** @type {Agent | Subagent} */ a) => (a.durationSeconds ? a.durationSeconds * 1000 : works(a) && known(a.started) ? Math.max(0, now.value - (a.started?.getTime() ?? 0)) : 0)
  return h('div.agents', { 'data-rows': '', 'data-focus': true }, each(() => grown(all()), (r) => r.id, (r) => h('button.agent', { type: 'button', 'data-row': '', tabindex: -1, data: { agent: () => r.value.id }, style: { '--depth': () => String(Math.min(6, r.value.depth)) }, onclick: () => open(r.peek().id) },
    h('span.goal', st(() => stand(r.value.a)[0], () => stand(r.value.a)[1], { bare: true }), h('span.clip', () => titleOf(r.value.a))),
    h('span.num.muted', () => [r.value.a.toolCount ? count(r.value.a.toolCount, 'call') : '', r.value.a.inputTokens + r.value.a.outputTokens ? `${short(r.value.a.inputTokens + r.value.a.outputTokens)} tokens` : '', took(r.value.a) ? span(Math.floor(took(r.value.a) / 1000) * 1000) : ''].filter(Boolean).join(' · ')),
    h('span.clip.muted.does', () => doing(r.value.a) || stand(r.value.a)[1]))))
}

/** Everything known about the subagents of the conversation's latest reply. @param {Chat} chat */
function fleet(chat) {
  const read = load(() => { void chat.now.agents.value.map((a) => a.status).join(); return chat.id ? AgentService.Subagents({ sessionId: chat.id, profile: chat.profile }) : null }, { every: EVERY, name: 'The subagents' })
  const all = computed(() => {
    /** @type {Map<string, Agent>} */
    const out = new Map()
    for (const a of read.value?.current?.subagents ?? []) out.set(a.id, { ...a, waits: '' })
    for (const a of read.value?.subagents ?? []) {
      const was = out.get(a.id)
      out.set(a.id, /** @type {Agent} */ ({ ...(was ?? BLANK), id: a.id, parentId: a.parentId, depth: a.depth, goal: a.goal, delegationId: a.delegationId, model: a.model, started: a.started, status: a.status, toolCount: a.toolCount, tool: a.lastTool || was?.tool || '', transcript: a.transcript, sessionId: a.sessionId, taskIndex: a.taskIndex, taskCount: a.taskCount }))
    }
    // The stream is ahead of what was read, except for one that ended after it.
    for (const a of chat.now.agents.value) {
      const was = out.get(a.id)
      out.set(a.id, was && !works(was) && works(a) ? was : { ...(was ?? BLANK), ...a, waits: '' })
    }
    for (const w of read.value?.waiting ?? []) {
      const words = [w.note, w.nextAttempt ? `It tries again ${ago(w.nextAttempt)}.` : '', w.givesUp ? `It gives up ${ago(w.givesUp)}.` : ''].filter(Boolean).join(' ')
      out.set(w.id, { ...(out.get(w.id) ?? BLANK), id: w.id, goal: w.goal, model: w.model, status: 'waiting', summary: words, waits: words || 'It goes on by itself.' })
    }
    return [...out.values()].sort((a, b) => a.depth - b.depth || a.taskIndex - b.taskIndex)
  })
  return { read, all }
}
/** @type {any} */
const BLANK = { kind: '', id: '', parentId: '', sessionId: '', delegationId: '', depth: 0, taskIndex: 0, taskCount: 0, goal: '', model: '', role: '', toolCount: 0, tool: '', preview: '', text: '', status: '', summary: '', durationSeconds: 0,
  inputTokens: 0, outputTokens: 0, reasoningTokens: 0, apiCalls: 0, cost: 0, filesRead: [], filesWritten: [], outputTail: [], started: null, transcript: '', failureReason: '', failureWords: '', waits: '' }

/** The subagents a call started, in the transcript under the call. call is the ID of the tool call (Subagent.delegationId).
 * @param {Chat} chat @param {() => string} call @returns {import('../../core/dom.js').Child} */
export const agentTree = (chat, call) => {
  const all = computed(() => chat.now.agents.value.filter((a) => a.delegationId === call()))
  // Those that a subagent started itself belong under it.
  const whole = computed(() => {
    const ids = new Set(all.value.map((a) => a.id)), out = [...all.value]
    for (let grew = true; grew;) { grew = false; for (const a of chat.now.agents.value) if (!ids.has(a.id) && ids.has(a.parentId)) { ids.add(a.id); out.push(a); grew = true } }
    return out
  })
  return when(() => all.value.length > 0, () => h('div.fleet', { 'aria-label': 'Subagents', role: 'group' }, rows(() => whole.value, (id) => chat.show('agents', id))))
}

/** What stopping a subagent did. @param {import('../../gen/plugins_agent.js').InterruptResponse} a */
function stopped(a) {
  if (a.outcome === 'dismissed') return did('The subagent does not go on by itself any more.')
  if (a.outcome === 'stop_recorded') return did('The subagent was about to go on. It stays stopped.')
  return a.found || a.outcome === 'interrupt_requested' ? did('The subagent stops at its next step, and what it has goes to the agent.') : note('This subagent ended already, so there was nothing to stop.')
}

/** The facts about a subagent. @param {() => Agent | Subagent} a */
const about = (a) => kv(() => {
  const v = a(), tokens = v.inputTokens + v.outputTokens
  const list = (/** @type {string[]} */ files) => (files.length ? h('ul.bare-list', files.map((f) => h('li', h('code.whole', f)))) : '')
  return [['Status', h('span', st(...stand(v)), v.failureWords ? h('p.help', v.failureWords) : null, 'waits' in v && v.waits ? h('p.help', v.waits) : null)], ['Now', works(v) ? doing(v) : ''], ['Report', works(v) || !v.summary ? '' : h('p.prose.said', v.summary)], ['Model', v.model],
    ['Role', v.role === 'leaf' ? 'Works alone' : v.role === 'orchestrator' ? 'May start subagents of its own' : ''],
    ['Tokens', tokens ? `${number(tokens)}: ${number(v.inputTokens)} read, ${number(v.outputTokens)} written${v.reasoningTokens ? `, ${number(v.reasoningTokens)} of them thinking` : ''}` : ''],
    ['Calls', [v.apiCalls ? `${number(v.apiCalls)} to the model` : '', v.toolCount ? `${number(v.toolCount)} to ${v.toolCount === 1 ? 'a tool' : 'tools'}` : ''].filter(Boolean).join(', ')],
    ['Started', moment(known(v.started))], ['Took', v.durationSeconds ? span(v.durationSeconds * 1000) : ''], ['Cost', v.cost > 0 ? money(v.cost) : ''], ['Read', list(v.filesRead)], ['Changed', list(v.filesWritten)],
    ['Last results', v.outputTail.length ? h('ul.bare-list', v.outputTail.map((o) => h('li', o.error ? st('fail', o.tool) : h('b', o.tool), ' ', o.preview || 'No output'))) : '']]
})

/** One subagent. session is the one it works for, which for a saved reply can be another conversation. @param {Chat} chat @param {() => Agent | Subagent | undefined} a @param {string} id @param {string} session @param {boolean} live */
function one(chat, a, id, session, live) {
  const tail = load(() => AgentService.Tail({ sessionId: session, profile: chat.profile, subagentId: id }), { name: 'What it writes' })
  effect(() => {
    // It is read again while it works, and once more as it ends.
    const now = a()
    if (!live || !now) return
    if (works(now)) { const timer = setInterval(() => tail.reload(), 2000); return () => clearInterval(timer) }
    untrack(() => tail.reload())
  })
  const stop = act('Stop the subagent', () => AgentService.Interrupt({ sessionId: session, profile: chat.profile, subagentId: id }), stopped)
  const words = signal(''), steering = signal(false)
  const steer = act('Steer the subagent', () => AgentService.Steer({ sessionId: session, profile: chat.profile, subagentId: id, text: words.peek().trim() }), (r) => { if (!r.queued) return failed(r.reason); words.value = ''; steering.value = false; return did('It reads this at its next step.') })
  /** @type {HTMLElement} */
  let el
  let down = true
  effect(() => { void tail.value?.text; if (down) queueMicrotask(() => { if (el) el.scrollTop = el.scrollHeight }) })
  const running = () => { const v = a(); return live && !!v && works(v) }
  return [h('h3.whole', () => (a() ? titleOf(/** @type {Subagent} */ (a())) : 'Subagent')),
    h('div.row.acts', when(running, () => button({ title: 'Steer it', run: () => { steering.value = true } }, { small: true })),
      when(() => running() || (live && a()?.status === 'waiting'), () => button({ title: 'Stop it', run: () => { stop.run() } }, { small: true, kind: 'no', action: stop })),
      when(() => !!tail.value?.childSessionId, () => button({ title: 'Open its conversation', run: () => { const to = tail.peek()?.childSessionId; if (to) chat.open({ id: to, profile: chat.profile }) } }, { small: true, kind: 'ghost' }))),
    outcome(stop), when(() => !steering.value, () => outcome(steer)),
    when(() => steering.value, () => taking(form({ action: steer, submit: 'Send', ready: () => !!words.value.trim(), run: () => { steer.run() }, cancel: () => { steering.value = false } }, area({ label: 'Instruction for this subagent', help: 'It reads this at its next step.', value: words, rows: 3, focus: true })))),
    () => (a() ? null : said('', 'This subagent is no longer in sight. What it wrote can still be read.')), when(() => !!a(), () => about(() => /** @type {Subagent} */ (a() ?? BLANK))),
    label('What it wrote'), show(tail, (now) => [() => (now().truncated ? h('p.help', 'This is the end of it. Its conversation has all.') : null),
      () => (now().available && now().text.trim() ? null : h('p.help', running() ? 'Nothing yet.' : 'It left nothing to read.')),
      h('pre.code.tty', { ref: (/** @type {any} */ x) => { el = x }, hidden: () => !now().text.trim(), tabindex: 0, 'aria-label': 'What the subagent wrote', onscroll: () => { down = el.scrollTop + el.clientHeight >= el.scrollHeight - 4 } }, () => now().text)], { what: 'What it wrote' })]
}

/** @param {Chat} chat @param {ReturnType<typeof fleet>} f */
function now(chat, f) {
  const pause = act('Pause new subagents', (/** @type {boolean} */ paused) => AgentService.Pause({ sessionId: chat.id, profile: chat.profile, paused }), () => { f.read.reload(); return did() })
  // Those that got as far as working are in the tree with how they ended.
  const never = computed(() => (f.read.value?.failed ?? []).filter((x) => !f.all.value.some((a) => a.delegationId === x.delegationId && a.taskIndex === x.taskIndex)))
  return show(f.read, (r) => [
    h('div.row.apart', h('span.muted', () => { const n = f.all.value.filter(works).length; return `${n ? `${number(n)} working` : 'None works now'}. At most ${number(r().maxConcurrentChildren)} at once, ${count(r().maxSpawnDepth, 'level')} deep.` }),
      h('label.row', 'New ones may start', toggle({ bare: true, label: 'New subagents may start', on: () => !r().paused, run: (on) => { pause.run(!on) }, disabled: () => pause.pending.value }))), outcome(pause),
    when(() => f.all.value.length > 0, () => rows(() => f.all.value, (id) => { chat.about.value = id }), () => empty('No subagents work here', 'The agent starts them for work that can be split. They show here while they work, with what each one does.')),
    when(() => never.value.length > 0, () => [label('Never got to work'), h('div', each(() => never.value, (x) => `${x.delegationId}:${x.taskIndex}`, (x) => h('div.line', h('b.whole', () => x.value.goal || 'Subagent'), h('p.help', st('fail', () => x.value.error || x.value.status), ' ', () => clockTime(x.value.completed ?? x.value.dispatched)))))]),
  ], { what: 'The subagents' })
}

/** The subagents of earlier replies. @param {Chat} chat */
function earlier(chat) {
  const every = signal(false), most = signal(PAGE), first = signal('')
  const trees = load(() => { void chat.now.busy.value; return AgentService.Trees({ sessionId: chat.id, profile: chat.profile, every: every.value, limit: most.value }) }, { name: 'The subagents of earlier replies' })
  return [label('Earlier replies'), h('label.row', toggle({ bare: true, label: 'Of every conversation', on: () => every.value, run: (on) => { every.value = on; first.value = '' } }), 'Of every conversation'),
    show(trees, (t) => [
      () => (first.value ? said('', 'Choose the reply to compare it with. ', button({ title: 'Do not compare', run: () => { first.value = '' } }, { small: true, kind: 'ghost' })) : null),
      h('div', each(() => t().trees.map((tree, i) => ({ tree, n: t().counts[i] ?? 0 })), (x) => x.tree.path, (x) => h('div.saved-one', { class: { chosen: () => first.value === x.value.tree.path } },
        h('button.agent', { type: 'button', onclick: () => { chat.about.value = `saved\n${x.peek().tree.path}` } }, h('span.goal', h('span.clip', () => x.value.tree.label || 'Subagents')), h('span.num.muted', () => clockTime(known(x.value.tree.started) ?? x.value.tree.finished)),
          h('span.muted.does', () => [count(x.value.n, 'subagent'), known(x.value.tree.started) && x.value.tree.finished ? span(x.value.tree.finished.getTime() - (x.value.tree.started?.getTime() ?? 0)) : ''].filter(Boolean).join(' · '))),
        when(() => first.value !== x.value.tree.path && t().trees.length > 1, () => choose(() => (first.value ? 'With this' : 'Compare'), (title) => button({ title, run: () => { const p = x.peek().tree.path; if (first.peek()) chat.about.value = `compare\n${first.peek()}\n${p}`; else first.value = p } }, { small: true, kind: 'ghost' })))),
      () => h('p.help', 'No reply before this one started subagents.'))),
      when(() => t().trees.length >= most.value, () => button({ title: 'Show older ones', run: () => { most.value += PAGE } }, { small: true, kind: 'ghost' }))], { what: 'The subagents of earlier replies' })]
}

/** A saved reply, by its file or by its place among the saved ones of the conversation, 1 being the last. @param {Chat} chat @param {string} ref @param {string} id */
function saved(chat, ref, id) {
  const source = load(async (call) => {
    let path = ref
    if (/^\d+$/.test(ref)) {
      const { trees } = await call(AgentService.Trees({ sessionId: chat.id, profile: chat.profile, limit: Number(ref) }))
      path = trees[Number(ref) - 1]?.path ?? ''
    }
    return path ? (await call(AgentService.LoadTree({ path, profile: chat.profile }))).tree : /** @type {SpawnTree | null} */ (null)
  }, { name: 'The saved subagents' })
  return show(source, (/** @type {() => SpawnTree | null} */ now) => {
    const tree = untrack(now)
    if (!tree) return said('warn', `There is no saved reply ${ref} with subagents in this conversation.`)
    const to = tree.path || ref
    if (id) return one(chat, () => tree.subagents.find((a) => a.id === id), id, tree.sessionId, false)
    return [h('h3.whole', tree.label || 'Subagents'), h('p.help', [moment(known(tree.started) ?? tree.finished), count(tree.subagents.length, 'subagent')].filter(Boolean).join(', ')), rows(() => tree.subagents, (a) => { chat.about.value = `saved\n${to}\n${a}` })]
  }, { what: 'The saved subagents', idle: () => said('warn', `There is no saved reply ${ref} with subagents in this conversation.`) })
}

/** Two saved replies, measure by measure. @param {Chat} chat @param {string} baseline @param {string} candidate */
function compare(chat, baseline, candidate) {
  const source = load(() => AgentService.CompareTrees({ sessionId: chat.id, profile: chat.profile, baseline, candidate }), { name: 'The comparison' })
  /** @type {import('../../gen/plugins_agent.js').CompareTreesResponse | null} */
  let got = null
  // How long one took is not known without its start.
  const write = (/** @type {string} */ name, /** @type {number} */ n) => (name !== 'seconds' ? number(n) : known(got?.baseline?.started) && known(got?.candidate?.started) ? number(n) : 'not known')
  return show(source, (now) => [() => { got = now(); return null }, h('div.table', h('table', h('thead', h('tr', h('th', ''), h('th.r', () => clockTime(known(now().baseline?.started) ?? now().baseline?.finished)), h('th.r', () => clockTime(known(now().candidate?.started) ?? now().candidate?.finished)), h('th.r', 'Change'))),
    h('tbody', each(() => now().metrics, (m) => m.name, (m) => h('tr', h('td', () => m.value.title), h('td.r.num', () => write(m.value.name, m.value.baseline)), h('td.r.num', () => write(m.value.name, m.value.candidate)), h('td.r.num', () => (write(m.value.name, 0) === 'not known' ? '' : m.value.change ? `${m.value.change > 0 ? '+' : '−'}${write(m.value.name, Math.abs(m.value.change))}` : 'same'))))))),
    kv(() => [['First', now().baseline?.label ?? ''], ['Second', now().candidate?.label ?? '']])], { what: 'The comparison' })
}

/** What the panel was opened for, from its own words and from what /replay was given. @param {string} about */
function parse(about) {
  const asked = /^replay\b\s*(.*)$/is.exec(about)?.[1]
  if (asked !== undefined) {
    const what = asked.trim().replace(/^load\s+/i, '')
    if (/^(list|ls|all|list all|ls all)$/i.test(what)) return ['list']
    return ['saved', !what || /^last$/i.test(what) ? '1' : what, '']
  }
  const [kind, a = '', b = ''] = about.split('\n')
  return kind === 'saved' || kind === 'compare' ? [kind, a, b] : about ? ['one', about] : ['list']
}

/** @type {import('../part.js').Panel} */
export const agentsPanel = {
  title: 'Subagents', key: 'Alt+U', wide: true, about: 'agents delegate fan out steer replay tree',
  view(chat) {
    const f = fleet(chat)
    return h('div.pad.stack', choose(() => (chat.id ? chat.about.value : '\nnew'), (about) => {
      if (about === '\nnew') return empty('No subagents work here', 'The agent starts them for work that can be split. They show here while they work.')
      const [kind, a, b] = parse(about)
      const back = button({ title: 'All subagents', run: () => { chat.about.value = '' } }, { small: true, kind: 'ghost' })
      if (kind === 'one') return [h('div.row', back), one(chat, () => f.all.value.find((x) => x.id === a), a, chat.id, true)]
      if (kind === 'saved') return [h('div.row', back, b ? button({ title: 'The others of that reply', run: () => { chat.about.value = `saved\n${a}` } }, { small: true, kind: 'ghost' }) : null), saved(chat, a, b)]
      if (kind === 'compare') return [h('div.row', back), compare(chat, a, b)]
      return [now(chat, f), earlier(chat)]
    }))
  },
}
