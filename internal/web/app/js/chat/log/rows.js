// What each row of the transcript looks like. A row is made once for its key and follows its value.

import { choose, each, h, when } from '../../core/dom.js'
import { computed } from '../../core/signal.js'
import { NoticeKind, StopCause } from '../../gen/plugins_agent.js'
import { number, short, when as time } from '../../ui/format.js'
import { icon } from '../../ui/icons.js'
import { button, note, st } from '../../ui/parts.js'
import { callView, readsView } from './call.js'
import { parsed, plural } from './content.js'
import { markdown } from '../../ui/markdown.js'
import { medium } from './media.js'
import { unfolded } from './pastes.js'
import { reactions } from './react.js'
import { commandOf } from './turns.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./turns.js').Row} Row */
/** @typedef {import('./call.js').RowOf} RowOf */
/** @typedef {import('../../gen/sessions.js').Message} Message */
/** @typedef {import('../../core/dom.js').Child} Child */
/**
 * What the rows need of the transcript they stand in.
 * @typedef {object} Desk
 * @property {Chat} chat
 * @property {() => string} dir The folder the conversation works in.
 * @property {() => boolean} running A reply runs.
 * @property {(id: string) => import('../../core/signal.js').Signal<boolean | null>} flip Whether the person opened or closed something, null when they did neither.
 * @property {(change: () => void) => void} keep Changes something and holds what the person pressed where it is.
 * @property {(m: Message, call?: import('../../gen/sessions.js').ToolCall | null) => void} read Opens the reader.
 * @property {(call: string) => void} seek Shows a call that is further up.
 * @property {(m: Message | null | undefined) => boolean} marks Whether it is the message the person asked to see.
 * @property {{ readonly value: string }} draft
 * @property {{ readonly value: string }} thinking
 */

/** A question longer than this shows its beginning. */
const LONG = 14, HEAD = 6

/** @param {Desk} desk @param {RowOf} r @returns {Child} */
export const rowView = (desk, r) => choose(() => r.value.kind, (kind) => {
  switch (kind) {
    case 'asked': return askedView(desk, r)
    case 'event': return eventView(desk, r)
    case 'steer': return told(desk, r, 'Read while it worked')
    case 'heard': return told(desk, r, '')
    case 'card': return cardView(desk, r)
    case 'post': return postView(r)
    case 'notice': return noticeView(desk, r)
    case 'summary': return opening(desk, r, () => { const n = r.value.entry?.message?.compactedMessages ?? 0; return `${n ? plural(n, 'older message') : 'Older messages'} summarized for the agent` }, () => '')
    case 'thought': return thoughtView(desk, r)
    case 'said': return saidView(desk, r)
    case 'call': return callView(desk, r)
    case 'reads': return readsView(desk, r, (of) => each(() => of.value.rows, (x) => x.key, (x) => rowView(desk, x)))
    case 'side': return sideView(desk, r)
  }
  return null
})

/** The pictures a message carries. @param {Desk} desk @param {() => Message | null | undefined} m */
const carried = (desk, m) => choose(() => m()?.media, (all) => (all?.length ? h('div.l-media', all.map((x, i) => medium(desk.chat, { name: `${x.mimeType.startsWith('video/') ? 'Video' : 'Image'} ${i + 1}`, type: x.mimeType, data: x.data.length ? x.data : null, path: '', saved: false }, { message: m()?.id ?? 0, index: i }))) : null))

/** What came along with a message: its attachments, what kept it from the model, and the reactions. @param {Desk} desk @param {() => Message | null | undefined} m */
const along = (desk, m) => [
  () => { const all = m()?.attachments ?? []; return all.length ? h('ul.l-along', all.map((a) => h('li', a.failure ? [st('fail', a.reference), h('span.bad', a.failure)] : [st('on', a.reference), a.tokens ? h('span', `${short(a.tokens)} tokens`) : null]))) : null },
  carried(desk, m),
  () => { const words = m()?.withheld; return words ? note('warn', 'A hook kept this from the model. ', words) : null },
  () => { const words = m()?.refused; return words ? note('warn', words) : null },
  reactions(desk.chat, m),
]

/** The words of a message of the person, with each paste behind its label. @param {Desk} desk @param {RowOf} r */
function words(desk, r) {
  const message = computed(() => r.value.entry?.message ?? null)
  return choose(() => { const m = message.value; return m && m.display === '' && m.shown ? m : null }, (m) => {
    const found = m ? unfolded(m.shown, m.text) : null
    if (!found) return clamped(desk, r)
    return h('div.asked-words', found.parts.flatMap((part, i) => {
      const f = found.folds[i]
      if (!f) return [part]
      const flip = desk.flip(`${r.peek().id}/paste${i}`)
      return [part, h('button.l-paste', { type: 'button', 'aria-expanded': () => String(!!flip.value), title: 'Show what was pasted', onclick: () => desk.keep(() => { flip.value = !flip.peek() }) }, f.label.slice(3, -3)), when(() => !!flip.value, () => h('pre.l-words', { tabindex: 0, 'aria-label': 'What was pasted' }, f.text))]
    }))
  })
}

/** Text that shows its beginning until the person wants all of it. @param {Desk} desk @param {RowOf} r */
function clamped(desk, r) {
  const flip = desk.flip(`${r.peek().id}/all`)
  const parts = computed(() => { const all = r.value.text.split('\n'); return all.length > LONG ? { head: all.slice(0, HEAD).join('\n'), left: plural(all.length - HEAD, 'more line') } : r.value.text.length > LONG * 100 ? { head: `${r.value.text.slice(0, HEAD * 100)}...`, left: `all ${number(r.value.text.length)} characters` } : null })
  return [h('div.asked-words', () => (parts.value && !flip.value ? parts.value.head : r.value.text)),
    when(() => !!parts.value, () => h('button.link.further', { type: 'button', onclick: () => desk.keep(() => { flip.value = !flip.peek() }) }, () => (flip.value ? 'Show less' : `Show ${parts.value?.left}`)))]
}

/** Whether a question is short enough to stay in view while its reply scrolls. @param {string} text */
const pins = (text) => text.length <= 200 && text.split('\n').length <= 3

/** @param {Desk} desk @param {RowOf} r */
const askedView = (desk, r) => {
  const m = () => r.value.entry?.message
  return h('div.said', { class: { pinned: () => pins(r.value.text) && !m()?.media.length && !m()?.attachments.length, 'l-marked': () => desk.marks(m()) } },
    h('span.pr', { 'aria-hidden': 'true' }, icon('prompt')), h('div.grow', h('span.sr', 'You'), words(desk, r), along(desk, m)), h('time', { title: () => m()?.time?.toLocaleString() ?? '' }, () => time(m()?.time)))
}

/** A message on its way to the server. @param {import('../chat.js').Sending} s */
export function sendingView(s) {
  const doing = { plain: 'Sending', redirect: 'Correcting the reply', steer: 'Sending to the reply', side: 'Asking beside the conversation', background: 'Starting in the background', rewrite: 'Sending again from there', requeue: 'Changing the queued message' }[s.way]
  const all = s.shown.split('\n')
  return h('div.said.l-going', h('span.pr', { 'aria-hidden': 'true' }, icon('prompt')), h('div.grow', h('div.asked-words', all.length > LONG ? `${all.slice(0, HEAD).join('\n')}\n...` : s.shown)), st('run', doing))
}

/** @param {Desk} desk @param {RowOf} r @param {string} what */
const told = (desk, r, what) => h('div.l-told', { class: { 'l-marked': () => desk.marks(r.value.entry?.message) } }, what ? h('p.what', what) : null, h('div.asked-words', () => r.value.text), along(desk, () => r.value.entry?.message))

/** One line that opens to what is behind it. @param {Desk} desk @param {RowOf} r @param {() => string} what @param {() => string} about */
function opening(desk, r, what, about) {
  const flip = desk.flip(r.peek().id)
  return h('div.l-opening', { class: { 'l-marked': () => desk.marks(r.value.entry?.message) } }, h('button.workline', { type: 'button', 'aria-expanded': () => String(!!flip.value), onclick: () => desk.keep(() => { flip.value = !flip.peek() }) },
    icon('right'), h('span', what), h('span.about.clip', about)), when(() => !!flip.value, () => h('div.l-under', markdown(() => r.value.text))))
}

/** A message icebath put in by itself. @param {Desk} desk @param {RowOf} r */
const eventView = (desk, r) => opening(desk, r, () => { const once = r.value.entry?.message?.once ?? ''; return once.startsWith('delegation:') ? 'A subagent reported' : once.startsWith('completion:') ? 'Something finished in the background' : 'Told the agent' },
  () => r.value.text.split('\n')[0].replace(/[*_`#>]+/g, '').trim())

/** What the model reasons: its last lines while it does, and one line that opens afterwards. @param {Desk} desk @param {RowOf} r */
function thoughtView(desk, r) {
  const flip = desk.flip(r.peek().id), live = computed(() => r.value.live), open = computed(() => flip.value ?? live.value)
  const text = () => (r.value.live ? desk.thinking.value : r.value.text)
  const count = computed(() => { let n = 0; for (const _ of text().matchAll(/\S+/g)) n++; return n })
  return h('div.l-opening.thought', h('button.workline', { type: 'button', 'aria-expanded': () => String(open.value), onclick: () => desk.keep(() => { flip.value = !open.peek() }) },
    icon('right'), h('span', () => (live.value ? 'Reasoning' : 'Reasoned')), h('span.about', () => plural(count.value, 'word'))),
    when(() => open.value, () => choose(() => live.value, (now) => (now ? h('div.ticker', h('div', () => text().slice(-3000))) : h('div.l-under', markdown(text))))))
}

/** What the agent says, also while it is written. @param {Desk} desk @param {RowOf} r */
const saidView = (desk, r) => h('div.says', { class: { answer: () => r.value.answer, 'l-marked': () => desk.marks(r.value.entry?.message) } },
  markdown(() => (r.value.live ? desk.draft.value : r.value.text), { live: () => r.value.live }), choose(() => r.value.answer && !r.value.live, (yes) => (yes ? [carried(desk, () => r.value.entry?.message), reactions(desk.chat, () => r.value.entry?.message)] : null)))

/** A card an extension stored in the conversation. @param {Desk} desk @param {RowOf} r */
const cardView = (desk, r) => {
  const card = computed(() => { const c = parsed(r.value.entry?.message?.shown ?? ''); return c && typeof c === 'object' ? c : {} })
  const said = (/** @type {string} */ name) => (typeof card.value[name] === 'string' ? card.value[name] : '')
  return h('div.card-in', { class: { 'l-marked': () => desk.marks(r.value.entry?.message) } }, h('header', st('on', () => said('title') || said('extension') || 'Extension'), h('span.muted', () => (said('extension') && said('title') ? `from ${said('extension')}` : ''))),
    markdown(() => said('text') || r.value.text), () => { const attrs = card.value.attrs; return attrs && typeof attrs === 'object' && Object.keys(attrs).length ? h('dl.said-facts', Object.entries(attrs).map(([k, v]) => h('div', h('dt', k), h('dd', String(v))))) : null }, reactions(desk.chat, () => r.value.entry?.message))
}

/** A message an extension shows, which it may still change. @param {RowOf} r */
const postView = (r) => { const posted = () => r.value.entry?.posted; return h('div.card-in', h('header', st('on', () => posted()?.extension || 'Extension'), h('span.muted', () => [posted()?.edited ? 'changed' : '', time(posted()?.at)].filter(Boolean).join(' '))), markdown(() => posted()?.text ?? '')) }

/** What the session told between its messages, each kind with a look of its own. @param {Desk} desk @param {RowOf} r */
function noticeView(desk, r) {
  const command = () => (r.value.entry ? commandOf(r.value.entry) : '')
  const kind = () => r.value.entry?.noted?.kind ?? (command() ? NoticeKind.ANSWERED : NoticeKind.UNSPECIFIED)
  return choose(() => (r.value.entry?.stopped ? 'stopped' : kind()), (now) => {
    const text = () => r.value.text
    switch (now) {
      case 'stopped': {
        const cause = r.peek().entry?.stopped?.cause
        const asked = cause === StopCause.ASKED || cause === StopCause.PAUSED
        return h('div.told-you.stopped', { data: { cause } }, st(asked ? 'off' : 'warn', 'Stopped', { bare: true }), markdown(text))
      }
      case NoticeKind.ANSWERED: {
        return h('div.answered', h('header', h('code', command)), markdown(() => { const t = text(), c = command(); return (t.startsWith(`\`${c}\``) ? t.slice(c.length + 2) : t.startsWith(c) ? t.slice(c.length) : t).trim() }))
      }
      case NoticeKind.FAILED: return h('div.told-you.failed', st('fail', 'Failed', { bare: true }), markdown(text))
      case NoticeKind.WARNING: return h('div.told-you.warned', st('warn', 'Warning', { bare: true }), markdown(text))
      case NoticeKind.REFUSED: return h('div.told-you.refused', st('warn', 'Refused', { bare: true }), h('div.grow', when(() => !!command() && !text().includes(command()), () => h('code', command)), markdown(text)))
      case NoticeKind.STEERED: case NoticeKind.QUEUED: case NoticeKind.STOPPING: case NoticeKind.REDIRECTED:
        return h('div.told-you.passing', icon('right'), h('div.grow', markdown(text), when(() => !!r.value.entry?.noted?.steered, () => h('div.asked-words', () => r.value.entry?.noted?.steered ?? ''))))
    }
    return h('div.told-you', st('', 'Note', { bare: true }), markdown(text))
  })
}

/** An answer from beside the conversation. @param {Desk} desk @param {RowOf} r */
const sideView = (desk, r) => {
  const side = () => r.value.side
  return h('div.l-beside', h('header', st(() => (side()?.failed ? 'fail' : 'done'), () => (side()?.kind === 'background' ? (side()?.failed ? 'Failed in the background' : 'Done in the background') : side()?.failed ? 'No answer on the side' : 'Asked on the side')), h('span.q.clip', { title: () => side()?.question ?? '' }, () => side()?.question ?? ''),
    when(() => !!side()?.sessionId, () => button({ title: 'Open its conversation', run: () => { const s = side(); if (s) desk.chat.open({ id: s.sessionId, profile: desk.chat.profile }) } }, { small: true, kind: 'ghost' }))),
    choose(() => !!side()?.failed, (bad) => (bad ? h('p.l-fault', () => side()?.text ?? '') : markdown(() => side()?.text ?? ''))))
}
