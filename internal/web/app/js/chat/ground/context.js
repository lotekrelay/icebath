// How full the context window is and what fills it, and how large the prompt of a new conversation is.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, signal } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { PromptService } from '../../gen/prompt.js'
import { load } from '../../link/load.js'
import { settingLink } from '../../shell/nav.js'
import { input } from '../../ui/fields.js'
import { bytes, number, short, when as clockTime } from '../../ui/format.js'
import { button, kv, label, meter, show, st } from '../../ui/parts.js'
import { block } from '../part.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */

/** What the server counts by, in words. @type {Record<string, string>} */
const SOURCES = {
  provider_usage: 'Counted by the provider at the last reply.', provider_usage_plus_estimate: 'Counted by the provider at the last reply, with an estimate for what came after.',
  local_estimate: 'Estimated by icebath. The provider has not counted this conversation.',
}
/** Where the limit is from. @type {Record<string, string>} */
const LIMITS = { pinned: 'The limit is pinned by your settings.', fallback: 'The provider publishes no limit for this model, so icebath assumes this one.' }
/** What became of a context file. @type {Record<string, [mark: import('../../ui/parts.js').Mark, words: string]>} */
const FATES = {
  loaded: ['ok', 'read whole'], truncated: ['warn', 'cut, it is longer than the limit'], flagged: ['warn', 'read, but it may try to steer the agent, so look at it'], shadowed: ['off', 'left out, another file comes before it'],
  blocked: ['fail', 'left out, it tries to steer the agent'], empty: ['off', 'empty'], unreadable: ['fail', 'could not be read'], skipped: ['off', 'left out, it is outside the project or protected'],
}

/** @param {number} part @param {number} whole */
const share = (part, whole) => (!whole ? '' : part > 0 && part / whole < 0.01 ? '<1%' : `${number(Math.round((part / whole) * 100))}%`)

/** What fills the window, read again when anything it depends on changes. @param {Chat} chat @param {boolean} all */
const view = (chat, all) => load(() => {
  const s = chat.now.state.value
  void [s?.contextUsed, s?.compressions, s?.model, s?.directory, chat.now.busy.value]
  return chat.id ? AgentService.ContextView({ sessionId: chat.id, profile: chat.profile, all }) : null
}, { name: 'What fills the context' })

/** Its block in the column on the right: the window as the design draws it, with the three largest parts. @param {Chat} chat @returns {Child} */
export function contextBlock(chat) {
  const source = view(chat, false)
  effect(() => { source.states.value })
  const largest = computed(() => [...(source.value?.categories ?? [])].sort((a, b) => b.tokens - a.tokens).slice(0, 3))
  const used = () => source.value?.used || chat.now.state.value?.contextUsed || 0, max = () => source.value?.max || chat.now.state.value?.contextMax || 0
  return when(() => !!chat.id && (used() > 0 || source.state === 'broken'), () => block('Context', h('button.link.num', { type: 'button', title: 'What fills the context', onclick: () => chat.show('context', '') }, h('span.lit', () => short(used())), () => (max() ? ` of ${short(max())}` : ' tokens')),
    meter(() => { const whole = max() || used() || 1; return largest.value.length ? largest.value.map((c) => c.tokens / whole) : [used() / whole] }, () => `${share(used(), max())} of the context window is used`, { warn: () => max() > 0 && used() / max() >= 0.75 }),
    h('dl.kv.tally', each(() => largest.value, (c) => c.id, (c) => [h('dt', () => c.value.label), h('dd.num.r', () => short(c.value.tokens))])),
    () => (source.state === 'broken' ? h('p.help', source.error?.message ?? '') : null)))
}

/** The line of the room that is left, which has no bar: it would make every other one a dot. */
const FREE = 'free'
/** Lines of a breakdown, each with its bar, its size and its share. @param {() => { key: string, title: string, size: number }[]} lines @param {() => number} whole @param {(n: number) => string} write @param {boolean} [bars] */
export const breakdown = (lines, whole, write, bars = true) => {
  const most = computed(() => Math.max(1, ...lines().filter((l) => l.key !== FREE).map((l) => l.size)))
  return h('div.breakdown', each(lines, (l) => l.key, (l) => h('div', h('span.clip', { title: () => l.value.title }, () => l.value.title), bars && l.peek().key !== FREE ? h('i.bar', h('i', { style: { width: () => `${(l.value.size / most.value) * 100}%` } })) : h('span'),
    h('span.num.r', () => write(l.value.size)), h('span.num.r.muted', () => share(l.value.size, whole())))))
}

/** @param {() => { label: string, path: string, status: string, chars: number, tokens: number }[]} files */
const files = (files) => [label('Context files'), h('div.ctxfiles', each(files, (f) => f.path + f.label, (f) => {
  const fate = () => FATES[f.value.status] ?? ['off', f.value.status]
  return h('div', h('div.row.apart', h('b', () => f.value.label), st(() => fate()[0], () => fate()[1])), h('code.path', () => f.value.path), h('span.muted.num', () => (f.value.chars ? `${number(f.value.tokens)} tokens, ${number(f.value.chars)} characters` : '')))
}, () => h('p.help', 'None. An AGENTS.md in the folder tells the agent about the project.')))]

/** What the text of /context says about summaries, since the answer has no field for it: the paragraph after the bar and the room left. @param {string} text */
function summaries(text) {
  const all = text.split('\n\n'), bar = all.findIndex((p) => p && !p.replace(/[█░]/g, ''))
  const about = bar >= 0 ? all[bar + 2] : undefined
  return about && !about.startsWith('\n') ? about.replaceAll('**', '').split('\n') : []
}

/** @param {Chat} chat */
function fill(chat) {
  const source = view(chat, true)
  const focus = signal('')
  const may = () => chat.mine() === true
  /** @param {string} more */
  const summarize = (more) => { chat.say(['/compress', focus.peek().trim(), more].filter(Boolean).join(' ')); if (!more) focus.value = '' }
  const cache = () => chat.now.state.value?.promptCache ?? null
  return [show(source, (now) => {
    const whole = () => now().max || now().estimatedTotal
    return h('div.pad.stack',
      h('div', meter(() => [now().used / (now().max || now().used || 1)], () => `${now().percent}% of the context window is used`, { warn: () => now().percent >= 75 }),
        h('p.full', h('b.num', () => `${now().estimated ? 'About ' : ''}${number(now().used)}`), () => (now().max ? ` of ${number(now().max)} tokens, ${share(now().used, now().max)} full` : ' tokens')),
        h('p.help', () => `${SOURCES[now().source] ?? ''} ${now().max ? LIMITS[now().windowMarker] ?? 'The limit is the model\'s own.' : 'The limit of this model is not known.'}`)),
      label('What fills it'),
      breakdown(() => [...now().categories.map((c) => ({ key: c.id, title: c.label, size: c.tokens })), ...(now().max ? [{ key: FREE, title: 'Free', size: Math.max(0, now().max - now().estimatedTotal) }] : [])], whole, number),
      () => (Math.abs(now().used - now().estimatedTotal) > now().estimatedTotal / 20 ? h('p.help', `icebath weighs the parts itself, so together they differ from the ${number(now().used)} tokens above.`) : null),
      label('Summary'),
      () => { const lines = summaries(now().text); return (lines.length ? lines : [`Summaries so far: ${number(chat.now.state.value?.compressions ?? 0)}`]).map((l) => h('p.help', l)) },
      h('div.row.acts.bottom', input({ label: 'What the summary has to keep', value: focus, placeholder: 'Optional' })),
      h('div.row.acts', button({ title: 'Summarize now', run: () => summarize('') }, { disabled: () => !may() || chat.busy() }), button({ title: 'Say what it would free', run: () => summarize('--preview') }, { kind: 'ghost', disabled: () => !may() || chat.busy() }),
        () => { const href = settingLink('context.compression.threshold'); return href ? h('a', { href }, 'When a summary starts by itself') : null }),
      label('Prompt cache'),
      () => { const c = cache(); return !c ? h('p.help', 'The provider has not cached the prompt of this conversation.') : kv([
        ['Now', [st(c.state === 'live' ? 'ok' : 'off', c.state === 'live' ? 'Kept' : c.state === 'cold' ? 'Expired' : 'Not known'), c.reason ? h('p.help', c.reason) : null]],
        ['Served from it', chat.now.state.value?.cacheHit ? `${chat.now.state.value.cacheHit}% of the prompt tokens` : ''], ['Kept at least until', clockTime(c.guaranteedUntil)], ['Probably until', clockTime(c.estimatedUntil)], ['Lifetime', c.tier],
        ['Kept warm', c.warmingOff ? 'Off, since two attempts to keep it missed' : '']]) },
      files(() => now().contextFiles),
      when(() => now().toolsets.length > 0, () => [label('Tools'), breakdown(() => [...now().toolsets].sort((a, b) => b.schemaTokens - a.schemaTokens).map((t) => ({ key: t.toolset, title: `${t.toolset}, ${number(t.tools)} ${t.tools === 1 ? 'tool' : 'tools'}`, size: t.schemaTokens })), whole, number)]),
      when(() => now().skills.length > 0, () => [label('Skills'), breakdown(() => now().skills.map((s) => ({ key: s.name, title: s.name, size: s.indexTokens + s.skillTokens })).sort((a, b) => b.size - a.size), whole, number)]),
      h('div.row', button({ title: 'The prompt of a new conversation', run: () => { chat.about.value = 'prompt' } }, { kind: 'ghost' })))
  }, { what: 'What fills the context' })]
}

/** @param {string} name */
const plain = (name) => { const words = name.replace(/_/g, ' '); return words.charAt(0).toUpperCase() + words.slice(1) }

/** How large the prompt of a new conversation is, in the folder of this one or the one a new one starts in. @param {Chat} chat */
function size(chat) {
  const folder = () => (chat.id ? chat.now.state.value?.directory ?? '' : chat.start.value.directory)
  const source = load(() => PromptService.Size({ directory: folder() }), { name: 'The size of the prompt' })
  return h('div.pad.stack', h('p.help', () => (folder() ? ['A new conversation in ', h('code', folder()), ' starts with this prompt.'] : 'A new conversation starts with this prompt.')),
    show(source, (now) => {
      const whole = () => now().bytes + now().toolBytes
      return [
        h('p.full', h('b.num', () => bytes(whole())), () => `, ${bytes(now().bytes)} of it text and ${bytes(now().toolBytes)} the descriptions of ${number(now().tools)} tools, for ${now().model || 'no model'}`),
        label('Text, in the order it is sent'), breakdown(() => now().sections.map((p, i) => ({ key: `${i} ${p.name}`, title: plain(p.name), size: p.bytes })), whole, bytes),
        label('Tools'), breakdown(() => now().toolsets.map((t) => ({ key: t.name, title: `${t.name}, ${number(t.tools)}`, size: t.bytes })), whole, bytes),
        label('What the provider can keep'), breakdown(() => now().tiers.map((t) => ({ key: t.name, title: plain(t.name), size: t.bytes })), whole, bytes, false),
        files(() => now().contextFiles),
      ]
    }, { what: 'The size of the prompt' }),
    when(() => !!chat.id, () => h('div.row', button({ title: 'What fills this conversation', run: () => { chat.about.value = '' } }, { kind: 'ghost' }))))
}

/** @type {import('../part.js').Panel} */
export const contextPanel = {
  title: 'Context', wide: true, about: 'tokens window compress summary prompt size cache',
  view: (chat) => choose(() => (!chat.id || chat.about.value === 'prompt' ? 'prompt' : 'fill'), (what) => (what === 'prompt' ? size(chat) : fill(chat))),
}
