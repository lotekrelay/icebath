import { choose, h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { choice } from '../../core/store.js'
import { Role, SessionService } from '../../gen/sessions.js'
import { SavedKind } from '../../gen/tools.js'
import { load } from '../../link/load.js'
import { saveFile } from '../../ui/download.js'
import { bytes, moment, number } from '../../ui/format.js'
import { segments } from '../../ui/fields.js'
import { icon } from '../../ui/icons.js'
import { button, outcome, skeleton, st } from '../../ui/parts.js'
import { nameOf } from './call.js'
import { bare, base, contentOf, labelOf, parsed, plainOf, plural, wholeOf } from './content.js'
import { copyText } from './deeds.js'
import { savedFile, typeOf } from './files.js'
import { Text, lineView, textOf } from './lines.js'
import { markdown } from '../../ui/markdown.js'
import { medium } from './media.js'
import { resultParts } from './result.js'
import { spotOf, stands } from './spot.js'
import { wordsOf } from './turns.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/sessions.js').Message} Message */
/** @typedef {import('../../gen/sessions.js').ToolCall} ToolCall */

/** What the reader was opened for, as the transcript had it. @type {{ about: string, message: Message, call: ToolCall | null, at: import('./spot.js').Spot } | null} */
let opened = null
/** @param {string} about @param {Message} message @param {ToolCall | null} call @param {import('./spot.js').Spot} at */
export function remember(about, message, call, at) { opened = { about, message, call, at } }

const wraps = choice('reader wraps', true), numbered = choice('reader numbers', true)

/** @type {import('../part.js').Panel} */
export const readerPanel = { title: 'Reader', wide: true, view: (chat) => choose(() => chat.about.value, (about) => reading(chat, about)) }

/** One message in full: the ID of a stored one, or "call:" and the ID of a call whose result is not stored yet. @param {Chat} chat @param {string} about */
function reading(chat, about) {
  const held = opened?.about === about && stands(chat, opened.at) ? opened : null, byCall = about.startsWith('call:') ? about.slice(5) : ''
  const here = computed(() => {
    const e = chat.now.entries.value.find((x) => (byCall ? x.message?.role === Role.TOOL && x.message.toolCallId === byCall : String(x.message?.id) === about))
    return e?.message ?? held?.message ?? null
  })
  const call = computed(() => {
    const id = here.value?.toolCallId || whole.value?.message?.toolCallId
    if (held?.call && held.call.id === (id || held.call.id)) return held.call
    for (const e of id ? chat.now.entries.value : []) for (const c of e.message?.toolCalls ?? []) if (c.id === id) return c
    return null
  })
  const id = computed(() => (byCall ? here.value?.id ?? 0 : Number(about) || 0))
  const whole = load(() => (id.value && chat.id ? SessionService.Expand({ id: chat.id, profile: chat.profile, message: id.value, lineage: true }) : null), { name: 'The whole message' })
  const message = computed(() => whole.value?.message ?? (whole.state === 'loading' ? null : here.value))
  return h('div.reader',
    when(() => whole.state === 'broken' || whole.state === 'ended', () => h('div.reader-said', st('fail', () => `${here.value ? 'This is what the transcript has of it. ' : ''}${whole.error?.message ?? ''}`), button({ title: 'Try again', run: () => whole.reload() }, { small: true, kind: 'ghost' }))),
    choose(() => message.value ?? whole.state, (now) => {
      if (typeof now === 'object') return sheet(chat, now, untrack(() => call.value))
      if (now === 'broken' || now === 'ended') return null
      return now === 'loading' ? skeleton() : h('div.empty', h('h3', 'This message is no longer part of the conversation'), h('p.help', 'It was taken back, or it belongs to another conversation.'))
    }))
}

/** @param {Chat} chat @param {Message} m @param {ToolCall | null} call */
function sheet(chat, m, call) {
  const dir = chat.now.state.peek()?.directory ?? '', r = m.result, tool = m.role === Role.TOOL
  const d = tool ? contentOf(call, m, dir) : null
  const said = m.role === Role.USER && !m.summary ? m.text || wordsOf(m) : wordsOf(m)
  // The server gives a file for a stored message.
  const saved = m.id ? r?.saved ?? [] : []
  const first = m.id ? wholeOf(r)?.path ?? '' : ''
  /** The saved file that shows, empty for what the agent got. */
  const picked = signal(first), plain = signal(false), query = signal('')
  const named = (/** @type {string} */ path) => { const f = saved.find((x) => x.path === path); return f?.kind === SavedKind.REPEATED ? 'The earlier output' : path === first ? 'The whole output' : base(path) }

  const file = savedFile(spotOf(chat))
  let text = new Text()
  const body = signal(text), over = signal(false)
  /** The file could not be read and nothing of it came, so what the agent got shows under the reason. */
  const gone = computed(() => !!picked.value && file.outcome.value?.tone === 'bad' && body.value.size.value === 0)
  effect(() => {
    const path = picked.value
    untrack(() => {
      file.stop()
      over.value = false
      if (!path) return
      // One file is read at a time, so the next waits until the one before it stopped.
      Promise.resolve(file.running).then(() => { if (picked.peek() === path) read(path) })
    })
  })
  /** @param {string} path */
  function read(path) {
    text = new Text()
    body.value = text
    let taken = 0
    const mine = text
    const end = effect(() => {
      const got = file.progress.value
      if (!got || untrack(() => picked.value) !== path) return
      untrack(() => { while (taken < got.parts.length) mine.decode(got.parts[taken++], false) })
    })
    file.run(m.id, path).then((o) => { end(); if (picked.peek() === path) over.value = o.tone === 'good' })
  }
  const got = () => file.progress.value
  const isMedium = computed(() => !!picked.value && /^(image|video|audio)\//.test(typeOf(got()?.type ?? '', picked.value)))
  /** The saved whole of a structured result is JSON, which reads as what it holds. */
  const inside = computed(() => {
    if (!picked.value || picked.value !== first || !over.value || !r) return null
    const value = parsed(body.value.lines.join('\n'))
    return value === null ? null : contentOf(call, { ...m, text: '', truncated: false, result: { ...r, text: '', data: value, cut: false } }, dir)
  })
  const content = computed(() => (picked.value && !gone.value ? inside.value : d))
  /** Whether it has a form of its own besides its lines. */
  const formed = computed(() => { const c = content.value; return c ? !(c.text && !c.prose && !c.items.length && !c.media.length) : !picked.value && !tool && m.role !== Role.USER || (!picked.value && m.media.length > 0) })
  const asText = computed(() => !formed.value || plain.value || !!query.value)
  const lines = computed(() => { const c = content.value; return c ? textOf(c.text && !formed.value ? c.text : plainOf(c)) : picked.value ? body.value : textOf(said) })
  const first_ = () => (content.value?.first && !formed.value ? content.value.first : 1)
  const all = () => lines.peek().lines.map(bare).join('\n')

  const title = tool ? nameOf(call, m) : m.summary ? 'Summary of older messages' : m.role === Role.USER ? 'Your message' : 'Reply'
  const view = computed(() => (asText.value ? lineView(lines.value, { first: first_(), numbers: () => numbered.value, wraps: () => wraps.value, query: () => query.value, label: 'The whole text' }) : null))
  /** @type {HTMLInputElement} */
  let field
  const inPanel = signal(false)
  const count = () => { const v = view.value; if (!v || !query.value) return ''; const n = v.hits.value.length; return n ? `${number(v.hit.value + 1)} of ${plural(n, 'line')}` : 'Not found' }
  const size = () => { const g = got(); lines.value.size.value; return [picked.value && g?.size ? bytes(g.size) : '', plural(lines.value.count, 'line')].filter(Boolean).join(', ') }
  const download = () => {
    const g = file.progress.peek()
    if (picked.peek() && g) saveFile(base(picked.peek()), /** @type {any} */ (g.parts), g.type || undefined)
    else saveFile(`${title.toLowerCase().replace(/[^\w]+/g, '-').replace(/^-|-$/g, '') || 'text'}.txt`, [all()], 'text/plain')
  }
  const commands = [
    { title: 'Copy all', key: 'c', run: () => { copyText(all(), 'All of it') } }, { title: 'Download', key: 'd', run: download },
    { title: 'Wrap long lines', key: 'w', run: () => { wraps.value = !wraps.peek() } }, { title: 'Number the lines', key: 'n', run: () => { numbered.value = !numbered.peek() } },
  ]
  useCommands(() => [...commands.map((c) => ({ ...c, group: 'The reader' })), { title: 'Find in it', key: '/', group: 'The reader', run: () => field.focus() },
    ...(formed.value ? [{ title: 'As text', key: 't', group: 'The reader', run: () => { plain.value = !plain.peek() } }] : [])], { shown: () => inPanel.value })
  const turned = (/** @type {import('../../core/keys.js').Command} */ c, /** @type {() => boolean} */ on) => h('button.btn.sm.ghost', { type: 'button', 'aria-pressed': () => String(on()), onclick: c.run }, c.title, h('kbd', c.key))
  return h('div.reader-in', { onfocusin: () => { inPanel.value = true }, onfocusout: (/** @type {FocusEvent} */ e) => { if (!(e.currentTarget instanceof Element && e.currentTarget.contains(/** @type {Node | null} */ (e.relatedTarget)))) inPanel.value = false } },
    h('header.reader-head', h('div.row', h('h3', title), h('span.grow'), h('span.muted', size)), h('p.about', labelOf(call)?.preview || moment(m.time)),
      saved.length ? segments({ label: 'What to read', value: picked, options: [{ value: '', title: 'What the agent got' }, ...saved.map((f) => ({ value: f.path, title: named(f.path) }))] }) : null,
      h('div.reader-tools', h('div.search', icon('search'), h('input.in', { ref: (/** @type {any} */ x) => { field = x }, type: 'search', placeholder: 'Find in it', 'aria-label': 'Find in it', value: query, oninput: (/** @type {any} */ e) => { query.value = e.target.value },
        onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter') { e.preventDefault(); view.peek()?.go(e.shiftKey ? -1 : 1) } } }), h('kbd', '/')), h('span.found-n', { role: 'status' }, count),
      when(() => !!query.value, () => [button({ title: 'Previous', run: () => view.peek()?.go(-1) }, { small: true, kind: 'ghost' }), button({ title: 'Next', run: () => view.peek()?.go(1) }, { small: true, kind: 'ghost' })]), h('span.wide'),
      when(() => formed.value, () => turned({ title: 'As text', key: 't', run: () => { plain.value = !plain.peek() } }, () => asText.value)), when(() => asText.value && !isMedium.value, () => [turned(commands[2], () => wraps.value), turned(commands[3], () => numbered.value)]),
      button(commands[0], { small: true, kind: 'ghost', register: false }), button(commands[1], { small: true, kind: 'ghost', register: false })),
      when(() => !!picked.value && file.pending.value, () => st('run', () => { const g = got(); return g?.size ? `Reading, ${Math.floor((100 * g.got) / g.size)}% of ${bytes(g.size)}` : 'Reading' })), when(() => !!picked.value, () => outcome(file)), when(() => gone.value, () => h('p.help', 'This is what the agent got of it.'))),
    choose(() => (isMedium.value ? `file ${picked.value}` : view.value ?? content.value ?? 'text'), (now) => {
      if (typeof now === 'string' && now.startsWith('file ')) return h('div.reader-form', { tabindex: 0, 'data-focus': true, 'aria-label': 'The file' }, medium(chat, { name: base(picked.peek()), type: '', data: null, path: picked.peek(), saved: true }, { message: m.id }))
      if (typeof now === 'object' && 'el' in now) return now.el
      return h('div.reader-form', { tabindex: 0, 'data-focus': true, role: 'group', 'aria-label': 'The whole of it' }, typeof now === 'object' ? resultParts(chat, now, { whole: true, message: m.id, label: labelOf(call)?.preview || title })
        : [markdown(said), ...m.media.map((x, i) => medium(chat, { name: `Image ${i + 1}`, type: x.mimeType, data: x.data.length ? x.data : null, path: '', saved: false }, { message: m.id, index: i }))])
    }))
}
