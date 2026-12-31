// A tool call in the transcript: a line that says what it does and how it went, and its result under it.

import { choose, h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { computed } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { ToolViewKind } from '../../gen/tools.js'
import { load } from '../../link/load.js'
import { span } from '../../ui/format.js'
import { button, note, st, tag } from '../../ui/parts.js'
import { agentTree } from '../agents/agents.js'
import { contentOf, facts, kindOf, labelOf, parsed, plural, short, wholeOf, worded } from './content.js'
import { isLong, resultParts } from './result.js'
import { callOf, resultOf } from './turns.js'

/** @typedef {import('./rows.js').Desk} Desk */
/** @typedef {import('./turns.js').Row} Row */
/** @typedef {{ readonly value: Row, peek(): Row }} RowOf */
/** @typedef {import('../../gen/sessions.js').Message} Message */

/** The kinds whose result is worth its room without being asked for. */
const SHOWN = /** @type {string[]} */ ([ToolViewKind.DIFF, ToolViewKind.TERMINAL, ToolViewKind.CLARIFY, ToolViewKind.TASK_LIST, ToolViewKind.MEDIA_IMAGE, ToolViewKind.MEDIA_VIDEO, ToolViewKind.DELEGATION])

/** How long something takes that still runs. @param {() => Date | null | undefined} since */
export function elapsed(since) {
  const now = clock()
  return () => { const at = since(), took = at ? now.value - at.getTime() : 0; return took >= 1000 ? span(Math.floor(took / 1000) * 1000) : '' }
}

/** What a call is, by the words of the server. @param {import('../../gen/sessions.js').ToolCall | null} call @param {Message | null} result */
export const nameOf = (call, result) => [...new Set((call?.labels ?? []).map((l) => l.text || l.badge).filter(Boolean))].join(', ') || worded(call?.name || result?.toolName || '') || 'Tool'

/** What the reader is opened with for a message: the ID of the stored one, or of the call while its result is not stored. @param {Message} m */
export const aboutOf = (m) => (m.id ? String(m.id) : m.toolCallId ? `call:${m.toolCallId}` : '')

/** @param {string[]} ids */
const threats = (ids) => ids.map((id) => worded(id).toLowerCase()).join(', ') || 'unknown'
/** @type {Record<string, string>} */
const DID = { fenced: 'The agent got it marked as data.', removed: 'It was removed before the agent read it.', refused: 'The agent did not get it.', kept: 'The agent read it as it is.' }

/** @param {Desk} desk @param {RowOf} r */
export function callView(desk, r) {
  const { chat } = desk
  const call = computed(() => callOf(r.value)), stored = computed(() => resultOf(r.value)), live = computed(() => r.value.live && !stored.value)
  const id = computed(() => call.value?.id ?? stored.value?.toolCallId ?? '')
  const risk = computed(() => chat.now.risks.value.get(id.value) ?? null), progress = computed(() => chat.now.progress.value.get(id.value) ?? null)
  const label = computed(() => labelOf(call.value))
  const background = computed(() => stored.value?.result?.delegation?.delegationId ?? '')
  /** The ID its subagents name, when it has any in sight. */
  const fleet = computed(() => { const all = chat.now.agents.value; return id.value && all.some((a) => a.delegationId === id.value) ? id.value : background.value && all.some((a) => a.delegationId === background.value) ? background.value : '' })
  const flip = desk.flip(r.peek().id)
  // The list itself stands at the live end while the agent works through it.
  const usual = computed(() => {
    const m = stored.value
    if (m?.failed || fleet.value) return true
    if (label.value?.carriesTasks && desk.running() && chat.now.todos.value) return false
    return SHOWN.includes(kindOf(call.value, m))
  })
  const open = computed(() => flip.value ?? usual.value)
  // A live event leaves the large parts out, and an older page only has the start. The whole of it is read once it shows.
  const lacks = computed(() => { const m = stored.value; return !!m && (!!m.result?.cut || m.truncated) })
  const whole = load(() => (open.value && lacks.value && stored.value?.id ? SessionService.Expand({ id: chat.id, profile: chat.profile, message: stored.value.id, lineage: true }) : null), { name: 'The whole result' })
  const message = computed(() => (lacks.value ? whole.value?.message : null) ?? stored.value)
  const content = computed(() => {
    const c = message.value ? contentOf(call.value, message.value, desk.dir()) : null, d = message.value?.result?.delegation
    // The subagents themselves stand above it and say what they were asked.
    return c && fleet.value && d && !d.tasks.length && !d.subagents.length ? { ...c, items: [] } : c
  })
  const name = () => nameOf(call.value, stored.value), preview = () => short(label.value?.preview ?? '', desk.dir())
  const mark = () => (live.value ? 'run' : content.value?.failed ? 'fail' : stored.value ? 'done' : 'off')
  const took = () => { const from = r.value.entry?.message?.time, to = stored.value?.time; return from && to && stored.value !== r.value.entry?.message && to.getTime() - from.getTime() >= 100 ? span(to.getTime() - from.getTime()) : '' }
  const asked = computed(() => {
    const c = call.value, given = c ? parsed(c.shown || c.arguments) : null
    const all = given && typeof given === 'object' ? facts(given) : []
    return all.length === 1 && all[0].value === label.value?.preview ? [] : all
  })
  const rest = () => {
    const m = message.value, d = content.value
    if (!m || !d) return ''
    const about = wholeOf(m.result)
    if (about || (lacks.value && !whole.value)) return 'Read all of it'
    if (d.terminal || d.first || d.language) { const n = d.text.split('\n').length; if (isLong(d)) return `Read all ${plural(n, 'line')}` }
    if (isLong(d)) return 'Read all of it'
    return m.result?.saved.some((f) => !d.media.some((x) => x.path === f.path)) ? `Read ${plural(m.result.saved.length, 'saved file')}` : ''
  }
  return h('div.tool', { data: { call: () => id.value }, class: { 'l-marked': () => desk.marks(stored.value) } },
    h('header',
      h('button.opens', { type: 'button', 'aria-expanded': () => String(open.value), onclick: () => { desk.keep(() => { flip.value = !open.peek() }) } },
        st(mark, () => (live.value ? 'running' : content.value?.failed ? 'failed' : stored.value ? 'done' : 'no result'), { bare: true }), h('b', name), h('span.arg.clip', { title: preview }, preview)),
      h('span.end',
        when(() => live.value, () => [h('span.now.clip', () => { const p = progress.value; return p ? [p.total ? `${p.progress} of ${p.total}` : '', p.message].filter(Boolean).join(' ') : '' }), h('span', elapsed(() => r.value.entry?.message?.time))],
          () => [
            () => (risk.value || stored.value?.injections.length ? st('warn', 'suspicious') : null),
            () => (stored.value?.result?.outside ? tag('from outside', { title: 'This came from outside icebath. The agent got it as data and not as instructions.' }) : null),
            () => { const c = content.value?.changed; return c ? h('span', h('span.up', `+${c[0]}`), ' ', h('span.down', `−${c[1]}`)) : null },
            h('span', { class: { bad: () => !!content.value?.failed } }, () => content.value?.status || (content.value?.failed ? 'failed' : stored.value ? '' : 'no result')), h('span', took),
          ]))),
    when(() => open.value, () => h('div.l-under',
      choose(() => fleet.value, (from) => (from ? agentTree(chat, () => from) : null)),
      () => {
        const all = stored.value?.injections ?? [], found = risk.value
        const warn = (/** @type {string} */ from, /** @type {string[]} */ ids, /** @type {string} */ did) => note('warn', `${from} holds text that reads like instructions to the agent (${threats(ids)}). ${did}`)
        return all.length ? all.map((i) => warn(i.from || 'This output', i.threats, DID[i.did] ?? '')) : found ? warn('This output', found.findings, found.redacted ? DID.removed : DID.fenced) : null
      },
      () => { const earlier = stored.value?.result?.repeats; return earlier ? h('p.l-left', 'It gave the same output as an earlier call. ', h('button.link', { type: 'button', onclick: () => desk.seek(earlier) }, 'Go to that one')) : null },
      () => (whole.state === 'loading' ? st('run', 'Reading the whole result') : whole.error ? h('p.l-fault', `This is the beginning. ${whole.error.message} `, h('button.link', { type: 'button', onclick: () => whole.reload() }, 'Try again'))
        : lacks.value && !stored.value?.id ? h('p.l-left', 'This is the beginning. The rest can be read once the reply is stored.') : null),
      choose(() => content.value, (d) => (d && message.peek() ? h('div.out-parts', resultParts(chat, d, { message: message.peek()?.id ?? 0, label: preview() || name() })) : null)),
      h('div.after-out',
        () => { const words = rest(), m = stored.value; return words && m ? button({ title: words, run: () => desk.read(m, call.peek()) }, { small: true, kind: 'ghost' }) : null },
        when(() => asked.value.length > 0, () => h('details.asked-for', h('summary', 'What it was asked'), () => h('dl.said-facts', asked.value.map((f) => h('div', h('dt', f.name), h('dd', f.value || f.rows.map((x) => `${x.name}: ${x.value}`).join('\n')))))))))))
}

/** A run of quiet reads on one line. @param {Desk} desk @param {RowOf} r @param {(r: RowOf) => import('../../core/dom.js').Child} each */
export function readsView(desk, r, each) {
  const flip = desk.flip(r.peek().id), open = computed(() => flip.value ?? r.value.rows.some((x) => desk.flip(x.id).value === true))
  const calls = () => r.value.rows.filter((x) => x.kind === 'call')
  const what = () => calls().map((x) => short(labelOf(callOf(x))?.preview ?? '', desk.dir())).filter(Boolean).join(', ')
  return h('div.tool.run-of', h('header', h('button.opens', { type: 'button', 'aria-expanded': () => String(open.value), onclick: () => { desk.keep(() => { flip.value = !open.peek() }) } },
    st('done', 'done', { bare: true }), h('b', () => r.value.text), h('span.arg.clip', { title: what }, what)), h('span.end', () => plural(calls().length, 'read'))),
    when(() => open.value, () => h('div.inside', each(r))))
}
