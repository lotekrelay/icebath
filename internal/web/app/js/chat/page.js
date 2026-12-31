// The page of the conversation: the conversations on the left, one or several side by side, and what belongs to the active one on the right.
// The address holds all of it: /webapp/chat/<session>?profile=&beside=<session>,<session>&at=<which has the keys>&panel=&about=.

import { choose, each, h } from '../core/dom.js'
import { arrive } from '../core/focus.js'
import { useCommands } from '../core/keys.js'
import { depth, back } from '../core/router.js'
import { batch, computed, effect, signal, untrack } from '../core/signal.js'
import { overlays } from '../ui/overlay.js'
import { iconButton } from '../ui/parts.js'
import { drawer, layout, pageHead } from '../shell/layout.js'
import { asks } from './asks/asks.js'
import { conversation } from './chat.js'
import { chatCommands, headActions, headTags, titleOf } from './chats/head.js'
import { chatList } from './chats/side.js'
import { lostLine, startScreen } from './chats/start.js'
import { messageField } from './compose/field.js'
import { queueBlock } from './compose/queue.js'
import { contextBlock } from './ground/context.js'
import { filesBlock } from './ground/history.js'
import { usageBlock } from './ground/usage.js'
import { goalBlock } from './agents/goal.js'
import { fieldKnobs, inShort, modelBlock } from './knobs/knobs.js'
import { log } from './log/log.js'
import { panels } from './panels.js'
import { voiceButtons, voiceStrip } from './speak/speak.js'

/** @typedef {import('./chat.js').Chat} Chat */
/** @typedef {{ id: string, profile: string }} At */

/** How many fit side by side. */
const MOST = 3

/** @param {string} text @returns {At[]} */
const readBeside = (text) => text.split(',').filter(Boolean).map((one) => { const [id, profile = ''] = one.split('@'); return { id, profile } })
/** @param {At[]} all */
const writeBeside = (all) => all.map((a) => (a.profile ? `${a.id}@${a.profile}` : a.id)).join(',')

/** @param {import('../shell/registry.js').Visit} visit */
export function chatPage(visit) {
  const profile = visit.param('profile'), beside = visit.param('beside'), at = visit.param('at', '0'), panel = visit.param('panel'), about = visit.param('about'), spot = visit.param('message')
  const others = computed(() => readBeside(beside.value).slice(0, MOST - 1), (a, b) => writeBeside(a) === writeBeside(b))
  const active = computed(() => Math.min(Number(at.value) || 0, others.value.length))
  /** The rest of the address, for a step that changes one part of it. @param {Record<string, string>} changes */
  const more = (changes) => ({ profile: profile.value, beside: beside.value, at: at.value === '0' ? '' : at.value, panel: panel.value, about: about.value, ...changes })

  /** @type {Chat[]} */
  const chats = []
  const count = signal(0)
  const current = () => { count.value; return chats[active.value] ?? chats[0] }

  /** @param {number} n */
  function make(n) {
    const mine = () => active.value === n
    const id = n ? { get value() { return others.value[n - 1]?.id ?? '' }, set value(v) { put(n, { id: v, profile: untrack(() => others.value[n - 1]?.profile ?? '') }) } } : visit.item
    const its = n ? { get value() { return others.value[n - 1]?.profile ?? '' }, set value(v) { put(n, { id: untrack(() => others.value[n - 1]?.id ?? ''), profile: v }) } } : profile
    const chat = conversation({
      id, profile: its, shown: () => visit.shown.value, active: () => visit.shown.value && mine(), panel, about, spot,
      show(name, what) {
        if (!panels[name]) return
        const same = untrack(() => panel.value) === name
        visit.go(visit.item.value, more({ at: n ? String(n) : '', panel: name, about: what }))
        // The window sends the focus to the page once what the person pressed is through, and the panel is where it belongs then.
        if (!same) queueMicrotask(() => arrive(() => document.querySelector('.page:not([hidden]) .side.right')))
      },
      hide: closePanel,
      open(to) {
        if (n) { visit.go(visit.item.value, more({ beside: writeBeside(others.value.map((o, i) => (i === n - 1 ? { id: to.id, profile: to.profile } : o))), at: String(n), panel: '', about: '', message: to.message ? String(to.message) : '' })); into(n) }
        else visit.go(to.id, more({ profile: to.profile, at: '', panel: '', about: '', message: to.message ? String(to.message) : '' }))
      },
      beside: openBeside,
    })
    chats[n] = chat
    count.update((c) => c + 1)
    return chat
  }
  /** @param {number} n @param {At} to */
  const put = (n, to) => { beside.value = writeBeside(others.value.map((o, i) => (i === n - 1 ? to : o))) }
  /** Has the message field of one of several take the focus, after the window sent it to the first. @param {number} n */
  const into = (n) => queueMicrotask(() => arrive(() => document.querySelector(`.page:not([hidden]) .pane:nth-child(${n + 1})`)))
  /** @param {At} to */
  function openBeside(to) {
    const all = untrack(() => others.value)
    const has = to.id === untrack(() => visit.item.value) ? 0 : all.findIndex((o) => o.id === to.id) + 1
    if (has || to.id === untrack(() => visit.item.value)) { visit.go(visit.item.value, more({ at: has ? String(has) : '' })); return into(has) }
    const next = [...all.slice(0, MOST - 2), to]
    visit.go(visit.item.value, more({ beside: writeBeside(next), at: String(next.length), panel: '', about: '' }))
    into(next.length)
  }
  /** Takes one of several away. @param {number} n */
  function close(n) {
    const all = untrack(() => others.value)
    if (!n) { const [first, ...rest] = all; visit.go(first.id, more({ profile: first.profile, beside: writeBeside(rest), at: '', panel: '', about: '' })) }
    else visit.go(visit.item.value, more({ beside: writeBeside(all.filter((_, i) => i !== n - 1)), at: '', panel: '', about: '' }))
  }
  /** Whether the conversation was begun with the panel open, so the step before is another place. */
  let begunUnder = false
  let stood = { item: '', panel: '', depth: 0 }
  effect(() => {
    const now = { item: visit.item.value, panel: panel.value, depth: depth.value }
    if (!now.panel) begunUnder = false
    else if (stood.panel && now.item !== stood.item && now.depth === stood.depth) begunUnder = true
    stood = now
  })
  function closePanel() {
    if (!untrack(() => panel.value)) return
    // The panel is a step of its own when it was opened here, and the only one when the address named it.
    if (depth.peek() > 0 && !begunUnder) back()
    else batch(() => { panel.value = ''; about.value = '' })
  }

  // On a narrow window a panel is the drawer on the right, which opens with it and closes it when it goes.
  effect(() => { if (panel.value && visit.shown.value) queueMicrotask(() => { if (matchMedia('(max-width: 1140px)').matches) drawer.value = 'info' }) })
  let was = ''
  effect(() => {
    const now = panel.value
    if (was && !now) untrack(() => { drawer.value = ''; arrive(() => document.querySelector(`.page:not([hidden]) .pane:nth-child(${active.peek() + 1})`)) })
    was = now
  })

  const first = make(0)
  /** @param {number} n */
  const pane = (n) => {
    const chat = n ? make(n) : first
    // The one the person works in has the keys and the column on the right.
    const enter = () => { if (untrack(() => active.value) !== n) batch(() => { at.value = String(n) }) }
    const several = () => others.value.length > 0
    useCommands(() => [
      ...chatCommands(chat),
      ...Object.entries(panels).filter(([name]) => name !== 'reader').map(([name, p]) => ({ title: p.title, key: p.key, about: p.about, group: 'This conversation', run: () => chat.show(name, '') })),
      { title: 'Stop the reply', key: 'Ctrl+.', group: 'This conversation', when: () => chat.busy(), run: chat.stop },
      // Esc in the order of the terminal client: an edit in the field, the open panel, the page before, and the reply last. Going back is the window's.
      { title: 'Close, or go back', key: 'Escape', group: 'This conversation', hidden: true, run: () => {
        const m = chat.more.value
        if (m.edits || m.queued) chat.giveUp()
        else if (panel.value) closePanel()
        else if (!back() && chat.busy()) chat.stop()
      }, when: () => !overlays.value.length && (!drawer.value || !!panel.value) },
    ], { shown: chat.active })
    const title = () => titleOf(chat)
    return h('section.pane', { 'aria-label': title, class: { active: () => active.value === n }, onfocusin: enter, onpointerdown: enter },
      n ? h('div.ph', h('div.crumb', h('h2', title)), h('span.grow'), () => headActions(chat), iconButton('close', 'Close this conversation here', () => close(n)))
        : pageHead({ title, about: headTags(chat), actions: [headActions(chat), () => (several() ? iconButton('close', 'Close this conversation here', () => close(0)) : null)], info: 'About this' }),
      log(chat, { tail: asks(chat), start: () => startScreen(chat) }),
      messageField(chat, { over: [lostLine(chat), voiceStrip(chat)], tools: [fieldKnobs(chat), voiceButtons(chat)] }))
  }

  const right = choose(() => `${active.value} ${panel.value}`, () => {
    const chat = current(), p = panels[untrack(() => panel.value)]
    if (p) {
      return h('section.panel', { 'aria-label': p.title },
        h('header.ph', h('h2', p.title), h('span.grow'), iconButton('close', `Close ${p.title}`, closePanel)), h('div.panel-in', p.view(chat)))
    }
    return h('div.blocks', modelBlock(chat), contextBlock(chat), queueBlock(chat), goalBlock(chat), filesBlock(chat), usageBlock(chat))
  })
  const el = layout({
    sideLabel: 'Conversations', side: chatList({ visit, current, open: (to) => current().open(to), beside: openBeside }),
    main: h('div.panes', { data: { n: () => others.value.length + 1 } }, pane(0), each(() => others.value.map((_, i) => i + 1), (n) => n, (n) => pane(n.peek()))),
    infoLabel: 'This conversation', info: right,
  })
  effect(() => { el.classList.toggle('with-panel', !!panel.value); el.classList.toggle('with-wide', !!panels[panel.value]?.wide); el.classList.toggle('with-others', others.value.length > 0) })
  // What a narrow window says on the button that opens the column on the right.
  effect(() => { const button = el.querySelector('.ph .only-mid'); if (button) button.textContent = inShort(current()) })
  return el
}
