import { choose, each, h, when } from '../../core/dom.js'
import { arrive, typesIn } from '../../core/focus.js'
import { nameOf, useCommands } from '../../core/keys.js'
import { batch, computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { NoticeKind } from '../../gen/plugins_agent.js'
import { Role } from '../../gen/sessions.js'
import { button, note, outcome, skeleton, st } from '../../ui/parts.js'
import { aboutOf } from './call.js'
import { deeds } from './deeds.js'
import { plural } from './content.js'
import { follows } from '../../ui/markdown.js'
import { paced } from './paced.js'
import { past } from './past.js'
import { sendingView } from './rows.js'
import { remember } from './reader.js'
import { follower } from './scroll.js'
import { reportSize } from './size.js'
import { spotOf, stands } from './spot.js'
import { oneStop } from './stops.js'
import { turnView } from './turn.js'
import { hidden, turnsOf, wordsOf } from './turns.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('./turns.js').Turn} Turn */

/** How long a message that was taken stays on screen while the stream has not brought it yet. */
const LINGER = 5000
const ENDED = ['completed', 'error', 'failed', 'interrupted', 'timeout']

/** The text of the newest finished reply, empty while there is none. @param {Chat} chat */
export function replyText(chat) {
  const all = turnsOf(chat.now.entries.value, [])
  if (chat.now.busy.value) all.pop()
  const t = all.findLast((x) => x.answer >= 0)
  return t ? textOf(t) : ''
}
/** @param {Turn} t */
const textOf = (t) => (t.answer >= 0 ? t.entries[t.answer].message?.text.trim() ?? '' : '')

/**
 * The transcript with its live end. tail stands after the last line and scrolls with it.
 * @param {Chat} chat @param {{ tail: Child, start: () => Child }} o start shows in place of it while the conversation is new.
 * @returns {Child}
 */
export function log(chat, { tail, start }) {
  const { now } = chat
  const earlier = past(chat)
  const draft = paced(() => now.text.value.trimStart()), thinking = paced(() => now.reasoning.value.trimStart())
  const writes = computed(() => draft.value !== ''), thinks = computed(() => thinking.value !== '')

  // ---- turns ----

  /** The key each message took over from the draft it was. @type {Map<string, string>} */
  const adopted = new Map()
  let drafts = 0, drafted = false
  /** @type {readonly import('../transcript.js').Entry[]} */
  let seen = []
  /** @type {Turn[]} */
  let was = []
  const turns = computed(() => {
    const live = now.entries.value
    // The message that ends a draft takes its place, so its elements stay and nothing jumps.
    if (drafted && live.length > seen.length) {
      const m = live.slice(seen.length).find((e) => e.message?.role === Role.ASSISTANT)
      if (m) { adopted.set(m.key, `draft ${drafts++}`); drafted = false }
    }
    seen = live
    return (was = turnsOf(earlier.entries.value, was))
  })
  effect(() => { if (writes.value || thinks.value) drafted = true })
  const running = computed(() => (now.busy.value && !earlier.apart.value ? turns.value.at(-1) : undefined))

  /** What the person opened and closed, by what it is. @type {Map<string, import('../../core/signal.js').Signal<boolean | null>>} */
  const flips = new Map()
  const flip = (/** @type {string} */ id) => { let s = flips.get(id); if (!s) flips.set(id, (s = signal(/** @type {boolean | null} */ (null)))); return s }

  /** The turn each side answer came in, since the stream does not say. @type {Map<string, string>} */
  const homes = new Map()
  const sides = computed(() => {
    /** @type {Map<string, import('../../gen/plugins_agent.js').SideResult[]>} */
    const out = new Map()
    const keys = new Set(turns.value.map((t) => t.key)), last = turns.value.at(-1)?.key
    for (const s of now.sides.value) {
      if (last !== undefined && !keys.has(homes.get(s.taskId) ?? '')) homes.set(s.taskId, last)
      const home = homes.get(s.taskId)
      if (home) out.set(home, [...(out.get(home) ?? []), s])
    }
    return out
  }, sameLists)
  const working = computed(() => new Set(now.agents.value.filter((a) => !ENDED.includes(a.status)).map((a) => a.delegationId)), (a, b) => a.size === b.size && [...a].every((x) => b.has(x)))
  /** While a card at the end tells of a failure with its remedies, the notice of it does not tell it again. */
  const failures = computed(() => [now.failure.value?.message, now.signIn.value?.words, now.exhausted.value?.words].filter((x) => x !== undefined))
  /** icebath tells the person and the agent of finished work with the same words, so the notice beside such a message says nothing new. */
  const doubled = computed(() => {
    const all = now.entries.value, out = new Set()
    all.forEach((e, i) => {
      if (!e.message?.once) return
      const said = wordsOf(e.message)
      for (const x of all.slice(Math.max(0, i - 3), i + 4)) if (!x.message && !x.posted && said.startsWith(x.notice.trim())) out.add(x)
    })
    return out
  }, (a, b) => a.size === b.size && [...a].every((x) => b.has(x)))
  /** @param {import('../transcript.js').Entry} e @param {boolean} newest It is in the last turn. */
  function told(e, newest) {
    if (doubled.value.has(e)) return true
    if (!newest || !failures.value.length) return false
    const kind = e.noted?.kind, text = e.notice.trim(), out = now.exhausted.value
    return kind === NoticeKind.FAILED || failures.value.some((f) => !!f && (text.includes(f) || f.includes(text)))
      || (kind === NoticeKind.WARNING && !!out && [out.account?.name, out.providerTitle].some((name) => !!name && text.includes(name)))
  }
  const waits = () => { const s = chat.session.value; return !!s && (s.approvals.value.length > 0 || !!s.questions.value) }

  // ---- sending ----

  /** What is on its way, and for a moment what was taken and is not in the transcript yet. @type {import('../../core/signal.js').Signal<{ s: import('../chat.js').Sending, from: number, gone: number }[]>} */
  const going = signal(/** @type {any[]} */ ([]))
  effect(() => {
    const out = chat.out.value.filter((s) => !s.quiet), entries = now.entries.value, queue = now.queue.value?.messages ?? [], back = chat.more.value.key
    untrack(() => {
      const next = [], stamp = Date.now()
      for (const s of out) if (!going.peek().some((g) => g.s.key === s.key)) next.push({ s, from: entries.length, gone: 0 })
      const held = going.peek().map((g) => { const s = out.find((x) => x.key === g.s.key); return s ? { ...g, s } : { ...g, gone: g.gone || stamp } })
      const all = [...held, ...next].filter((g) => {
        const text = g.s.shown.trim(), since = entries.length >= g.from ? entries.slice(g.from) : entries
        // The stream brought it, or what the session answered to it.
        if (since.some((e) => (e.message?.role === Role.USER ? wordsOf(e.message) === text : g.gone > 0 && !e.message))) return false
        // It waits in the queue, or it came back into the field.
        return !g.gone || (stamp - g.gone < LINGER && back !== g.s.key && !queue.some((q) => q.text.trim() === g.s.text.trim() || q.text.trim() === text))
      })
      if (all.length || going.peek().length) going.value = all
      const oldest = all.find((g) => g.gone)
      if (oldest) { const timer = setTimeout(() => { going.value = going.peek().filter((g) => g !== oldest) }, LINGER); onCleanup(() => clearTimeout(timer)) }
    })
  })

  // ---- the page ----

  const inner = /** @type {HTMLElement} */ (h('div.talk-in', { 'data-rows': '', class: { many: () => turns.value.length > 60 } })), box = /** @type {HTMLElement} */ (h('div.talk', { role: 'group', 'aria-label': 'Transcript' }, inner)), ruler = h('span.ruler', { 'aria-hidden': 'true' }, '0000000000')
  const scroller = follower(box, inner)
  const { atEnd } = scroller
  /** The turn the person is at, the newest one while they went to none. */
  const at = signal('')
  const current = computed(() => (at.value && turns.value.some((t) => t.key === at.value) ? at.value : turns.value.at(-1)?.key ?? ''))
  const elementOf = (/** @type {string} */ key) => /** @type {HTMLElement | null} */ (inner.querySelector(`:scope > .tn[data-key="${CSS.escape(key)}"]`))
  const inside = signal(false)

  /** @type {HTMLElement | null} What the reader was opened from. */
  let opener = null
  /** @type {import('./rows.js').Desk} */
  const desk = {
    chat, flip, draft, thinking,
    dir: () => dir.value,
    running: () => now.busy.value,
    marks: earlier.marks,
    keep: (change) => { const el = document.activeElement; scroller.keep(el && box.contains(el) && el !== box ? el : null, change) },
    read(m, call = null) { const about = aboutOf(m); if (!about) return; remember(about, m, call, spotOf(chat)); opener = /** @type {HTMLElement | null} */ (box.contains(document.activeElement) ? document.activeElement : null); chat.show('reader', about) },
    seek(call) {
      for (const t of turns.peek()) for (const e of t.entries) {
        const k = e.message?.toolCalls.findIndex((c) => c.id === call) ?? -1
        if (k < 0) continue
        batch(() => { flip(`turn ${t.key}`).value = true; flip(`${e.key}/c${k}`).value = true })
        queueMicrotask(() => reveal(inner.querySelector(`.tool[data-call="${CSS.escape(call)}"]`)))
        return
      }
    },
  }
  const dir = computed(() => now.state.value?.directory ?? '')
  /** Brings something into view and marks it for a moment. @param {Element | null} el */
  function reveal(el) {
    if (!el) return
    scroller.to(el)
    el.classList.add('l-found')
    setTimeout(() => el.classList.remove('l-found'), 1600)
  }

  /** Folding work while the person reads in it, has something in it selected, or has the focus in it, would take it from them. @param {string} key */
  function reading(key) {
    if (!atEnd.value) return true
    const el = elementOf(key), chosen = getSelection()
    return !!el && ((!!chosen && !chosen.isCollapsed && el.contains(chosen.anchorNode)) || (el !== document.activeElement && el.contains(document.activeElement)))
  }

  const brief = signal(false)
  /** @param {string} key */
  function goTo(key) {
    batch(() => { brief.value = false; at.value = key })
    queueMicrotask(() => { const el = elementOf(key); if (el) { scroller.to(el, 'start'); el.focus({ preventScroll: true }) } })
  }

  const acts = deeds(chat, { turns: () => turns.value, apart: () => !!earlier.apart.value, answerOf: textOf })
  /** @type {import('./turn.js').Page} */
  const page = {
    desk, running, current, brief, goTo, writes, thinks, waits, working: () => working.value, sides: () => sides.value, bar: acts.bar, reading,
    keyOf: (e) => adopted.get(e.key) ?? e.key, draftKey: () => `draft ${drafts}`, told, newest: () => turns.value.at(-1)?.key ?? '',
  }
  const source = () => chat.session.value?.source
  const blank = computed(() => !turns.value.length && !going.value.length)
  const stretch = (/** @type {number} */ way, /** @type {string} */ title) => h('div.more-of', button({ title, run: () => holding(() => earlier.further(way)) }, { small: true, kind: 'ghost', action: earlier.stretch }))
  inner.append(...h('div',
    when(() => !chat.id && blank.value, start),
    when(() => !!chat.id && blank.value && !now.settled.value, () => choose(() => (source()?.state === 'broken' || source()?.state === 'ended' ? source()?.error?.message ?? '' : ''), (why) => (why ? h('div.empty.broken', { role: 'alert' }, h('h3', st('fail', 'The conversation could not be read')), h('p.help', why), button({ title: 'Try again', run: () => source()?.reload() })) : skeleton()))),
    when(() => earlier.glancing.value, () => h('div.more-of', st('run', 'Reading the rest of the conversation'))),
    when(() => earlier.has.value, () => h('div.more-of', button({ title: 'Show earlier messages', run: () => holding(earlier.older) }, { small: true, kind: 'ghost', action: earlier.pages }), outcome(earlier.pages))),
    when(() => (earlier.apart.value?.from ?? 0) > 0, () => stretch(-1, `Show earlier messages`)),
    each(turns, (t) => t.key, (t) => turnView(page, t)),
    when(() => !!earlier.apart.value?.more, () => stretch(1, 'Show later messages')), outcome(earlier.stretch),
    when(() => !!running.value === false && now.busy.value && !turns.value.length, () => h('p.going-on', st('run', () => now.activity.value || 'Working'))),
    each(() => (earlier.apart.value ? [] : going.value), (g) => g.s.key, (g) => choose(() => g.value.s, sendingView)),
    h('div.l-tail', { hidden: () => !!earlier.apart.value }, tail)).childNodes)

  /** Adds something above without moving what the person looks at. @param {() => Promise<any>} change */
  async function holding(change) {
    const key = [...inner.querySelectorAll(':scope > .tn')].find((el) => el.getBoundingClientRect().bottom > box.getBoundingClientRect().top + 1)?.getAttribute('data-key') ?? ''
    const where = spotOf(chat), before = elementOf(key)?.getBoundingClientRect().top ?? 0, height = box.scrollHeight, top = box.scrollTop
    atEnd.value = false
    await change()
    if (!stands(chat, where)) return
    const el = elementOf(key)
    // A turn that began above the page has another key now, so the height tells how much came.
    if (el) scroller.by(el.getBoundingClientRect().top - before)
    else if (box.scrollTop === top) scroller.by(box.scrollHeight - height)
  }

  // Going up to the beginning reads what came before it.
  box.addEventListener('scroll', () => { if (box.scrollTop < 240 && !atEnd.peek() && untrack(() => earlier.has.value) && !earlier.pages.pending.peek() && earlier.pages.outcome.peek()?.tone !== 'bad') holding(earlier.older) }, { passive: true })

  // Another conversation starts at its end. One that goes on under another ID keeps what shows, and with it the place.
  effect(() => { if (!chat.id || !now.settled.value) untrack(() => { if (!turns.peek().length) { at.value = ''; scroller.end() } }) })
  // The message the person asked for comes into view once it is there.
  effect(() => {
    const { id } = earlier.mark.value
    turns.value
    if (!id || shownMark === id) return
    untrack(() => queueMicrotask(() => {
      const el = inner.querySelector('.l-marked')
      if (!el || shownMark === id) return
      shownMark = id
      const turn = el.closest('.tn')
      if (turn) at.value = turn.getAttribute('data-key') ?? ''
      scroller.to(el)
    }))
  })
  let shownMark = 0
  effect(() => { if (!earlier.mark.value.id) shownMark = 0 })

  // ---- a long question, in short, while its reply scrolls ----

  const pinned = signal({ key: '', text: '' }, (a, b) => a.key === b.key && a.text === b.text)
  const pin = () => {
    const r = box.getBoundingClientRect()
    const t = document.elementsFromPoint(r.left + r.width / 2, r.top + 4).map((el) => el.closest('.tn')).find((el) => el && inner.contains(el))
    const said = t?.querySelector(':scope > .said:not(.pinned)'), key = t?.getAttribute('data-key') ?? ''
    const m = said && said.getBoundingClientRect().bottom <= r.top + 8 ? turns.peek().find((x) => x.key === key)?.asked : null
    pinned.value = m ? { key, text: wordsOf(m).split('\n')[0].slice(0, 400).replace(/\[\[ (.*?\]) \]\]/g, '$1') } : { key: '', text: '' }
  }
  box.addEventListener('scroll', pin, { passive: true })

  // ---- keys ----

  const enter = () => { const key = current.peek(), el = elementOf(key); if (!el) return; at.value = key; el.focus({ preventScroll: true }); if (!shows(el)) scroller.to(el, 'near') }
  const shows = (/** @type {Element} */ el) => { const a = el.getBoundingClientRect(), b = box.getBoundingClientRect(); return a.top < b.bottom - 40 && a.bottom > b.top + 40 }
  const scroll = (/** @type {number} */ pages) => scroller.by(pages * Math.max(40, box.clientHeight - 60))
  function end() {
    batch(() => { if (chat.active() && chat.spot.value) chat.spot.value = ''; earlier.leave(); at.value = '' })
    queueMicrotask(() => scroller.end())
  }
  chat.log = { scroll, end, enter }

  /** Goes to the turn before or after, and through one that is taller than the view first. @param {number} way @param {boolean} [whole] */
  function walk(way, whole = false) {
    const all = turns.peek(), i = all.findIndex((t) => t.key === current.peek()), el = elementOf(current.peek()), view = box.getBoundingClientRect()
    if (!el) return
    const own = el.getBoundingClientRect(), left = way > 0 ? own.bottom - view.bottom : view.top - own.top
    if (!whole && left > 1 && shows(el)) return scroller.by(way * Math.min(72, left))
    const next = all[i + way]
    if (!next) { if (way > 0) scroller.end(); return }
    const to = elementOf(next.key)
    if (!to) return
    at.value = next.key
    to.focus({ preventScroll: true })
    scroller.to(to, whole ? 'start' : to.offsetHeight < box.clientHeight ? 'near' : way > 0 ? 'start' : 'end')
  }
  /** Opens or folds the work of the turn, or a long question of one without any. */
  function open() {
    const t = turns.peek().find((x) => x.key === current.peek())
    const el = t ? elementOf(t.key) : null
    if (brief.peek() && t && t !== running.peek()) return goTo(t.key)
    const line = /** @type {HTMLElement | null} */ (el?.querySelector(':scope > .reply .l-fold') ?? el?.querySelector(':scope > .said .further, :scope > .reply .opens') ?? null)
    if (line) scroller.keep(line, () => line.click())
  }
  box.addEventListener('keydown', (/** @type {KeyboardEvent} */ e) => {
    if (e.defaultPrevented || e.isComposing || typesIn(e.target)) return
    const on = /** @type {HTMLElement} */ (e.target), row = on.closest('[data-row]:not(.tn)')
    if (e.ctrlKey || e.metaKey) {
      if (e.key === 'ArrowUp' || e.key === 'ArrowDown') { e.preventDefault(); batch(() => walk(e.key === 'ArrowDown' ? 1 : -1, true)) } else if (e.key === 'End') { e.preventDefault(); end(); enter() } else if (e.key === 'Home') { e.preventDefault(); scroller.by(-box.scrollHeight) }
      return
    }
    if (e.altKey || row) return
    const wide = on.matches('pre,.diff,.md-table') && (on.scrollHeight > on.clientHeight + 1)
    switch (e.key) {
      case 'ArrowUp': case 'ArrowDown': if (wide) return; e.preventDefault(); return batch(() => walk(e.key === 'ArrowDown' ? 1 : -1))
      case 'PageUp': case 'PageDown': e.preventDefault(); return scroll(e.key === 'PageDown' ? 1 : -1)
      case 'Home': e.preventDefault(); return scroller.by(-box.scrollHeight)
      case 'End': e.preventDefault(); end(); return enter()
      case 'Enter': if (on.closest('button,a,summary')) return; e.preventDefault(); return open()
      case ' ': if (on.closest('button,a,summary')) return; e.preventDefault(); return scroll(e.shiftKey ? -1 : 1)
      case '?': case 'g': return
    }
    // Any other letter is meant for the message, so it is typed there.
    const name = nameOf(e)
    if ([...e.key].length !== 1 || name === 'o' || own.value.some((c) => c.key === name) || jumping()) return
    chat.field.focus()
  })
  /** The first letter of a two-key jump of the window was g, a moment ago. */
  let g = 0
  const jumping = () => Date.now() - g < 1500
  box.addEventListener('keydown', (e) => { if (e.key === 'g' && !typesIn(e.target)) g = Date.now(); else queueMicrotask(() => { g = 0 }) })
  const own = computed(() => { const t = turns.value.find((x) => x.key === current.value); return t && t !== running.value ? acts.commandsOf(t) : t ? acts.commandsOf(t).filter((c) => c.key === 'u') : [] })
  const overview = () => { const key = current.peek(); brief.value = !brief.peek(); queueMicrotask(() => { const el = elementOf(key); if (el) scroller.to(el) }) }
  useCommands(() => [...own.value, { title: brief.value ? 'Show the turns in full' : 'Show every turn on two lines', key: 'o', group: 'This conversation', about: 'overview fold all', run: overview }], { shown: () => chat.active() && inside.value })
  useCommands(() => [{ title: 'Overview of the conversation', group: 'This conversation', about: 'fold every turn', when: () => !brief.value && turns.value.length > 1, run: () => { overview(); enter() } }, { title: 'Go into the transcript', key: 'Alt+J', group: 'This conversation', about: 'read scroll', run: enter },
    { title: 'Back to the end', group: 'This conversation', when: () => !atEnd.value || !!earlier.apart.value, run: end }], { shown: chat.active })

  // Where the person is.
  box.addEventListener('focusin', (e) => { inside.value = true; const key = /** @type {Element} */ (e.target).closest('.tn')?.getAttribute('data-key'); if (key) at.value = key })
  box.addEventListener('focusout', (e) => { if (!box.contains(/** @type {Node | null} */ (e.relatedTarget))) inside.value = false })
  box.addEventListener('pointerdown', (e) => { const key = /** @type {Element} */ (e.target).closest('.tn')?.getAttribute('data-key'); if (key) at.value = key })
  oneStop(inner, () => elementOf(current.value))

  // The reader gives the focus back to where it was opened from.
  let panel = ''
  effect(() => {
    const open_ = chat.active() ? chat.panel.value : ''
    if (panel === 'reader' && !open_ && opener?.isConnected) { const el = opener; el.setAttribute('data-focus', ''); arrive(() => el.parentElement); setTimeout(() => el.removeAttribute('data-focus'), 1000) }
    if (panel === 'reader' && !open_) opener = null
    panel = open_
  })

  // ---- copying ----

  // What is taken along is the text as it reads: buttons, marks and line numbers cannot be selected, and no look goes with it.
  box.addEventListener('copy', (e) => {
    const chosen = getSelection()
    if (!chosen || chosen.isCollapsed || typesIn(e.target) || !e.clipboardData) return
    e.clipboardData.setData('text/plain', chosen.toString().replace(/\u00a0/g, ' ').split('\n').map((line) => line.trimEnd()).join('\n').replace(/\n{3,}/g, '\n\n'))
    e.preventDefault()
  })
  follows(box)

  // ---- the way back ----

  let count = 0
  const from = signal(0)
  effect(() => { const n = now.entries.value.length; if (atEnd.value) count = n; else untrack(() => { from.value = count }) })
  /** Whether an entry is something new to read: words, and not a step of the work. @param {import('../transcript.js').Entry} e */
  const says = (e) => { const m = e.message; return m ? !hidden(m) && m.role !== Role.TOOL && !!m.text.trim() : !!e.posted || (!!e.notice.trim() && !told(e, true)) }
  const fresh = computed(() => (atEnd.value ? 0 : now.entries.value.slice(from.value).filter(says).length))
  const news = () => (earlier.apart.value ? 'Back to now' : waits() ? 'A request waits below' : [fresh.value ? plural(fresh.value, 'new message') : '', now.busy.value ? 'the reply goes on' : ''].filter(Boolean).join(', ').replace(/^t/, 'T') || 'Back to the end')
  reportSize(chat, box, ruler)

  return h('div.thread',
    when(() => !!pinned.value.key, () => h('button.l-pin.clip', { type: 'button', tabindex: -1, title: 'Go to the question', onclick: () => { const el = elementOf(pinned.value.key); if (el) scroller.to(el, 'start') } }, () => pinned.value.text)),
    ruler, box,
    when(() => !atEnd.value || !!earlier.apart.value, () => h('button.btn.back-down', { type: 'button', class: { need: () => waits() }, onclick: () => { end(); if (box.contains(document.activeElement)) enter() } }, () => (waits() ? st('need', 'Waits', { bare: true }) : null), h('span', news), h('span', { 'aria-hidden': 'true' }, '↓'))),
    h('div.log-foot', when(() => !!earlier.looking(), () => st('run', 'Looking for the message')), outcome(earlier.jumps), outcome(earlier.seeks),
      () => { const s = source(); return s && turns.value.length && (s.state === 'broken' || s.state === 'ended') && s.error && !s.error.lost ? note('warn', `${s.state === 'broken' ? 'The connection to this conversation broke and is opened again.' : 'This window no longer follows the conversation.'} ${s.error.message}`) : null }),
    h('div.sr', { role: 'status' }, () => (now.busy.value ? 'A reply is written.' : turns.value.length ? 'The reply is done.' : '')))
}

/** @param {Map<string, any[]>} a @param {Map<string, any[]>} b */
const sameLists = (a, b) => a.size === b.size && [...a].every(([k, all]) => { const other = b.get(k); return !!other && other.length === all.length && all.every((x, i) => x === other[i]) })
