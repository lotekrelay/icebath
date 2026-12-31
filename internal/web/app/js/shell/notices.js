// Notices, and the questions an action asks before it goes on. Good news leaves by itself. Anything that failed or needs attention stays until
// the person closes it.

import { each, h } from '../core/dom.js'
import { effect, onCleanup, signal, untrack } from '../core/signal.js'
import { SlashService } from '../gen/slash.js'
import { send } from '../link/call.js'
import { asked, dismiss, notices, wanted } from '../link/desk.js'
import { awaited, here } from '../link/here.js'
import { SURFACE } from '../link/host.js'
import { button, iconButton, st } from '../ui/parts.js'
import { dialog } from '../ui/overlay.js'
import { openChat, openTarget, perform } from './nav.js'
import { sheetOf } from './registry.js'

const STAY = 6000

/**
 * Whether a text can name a slash command: it has a word that begins with a slash and is not the start of a path or part of an address. Which
 * of those words are commands is the server's to say. @param {unknown} text @returns {text is string}
 */
const mayName = (text) => typeof text === 'string' && /(?:^|[\s("'`])\/[a-z][a-z0-9_-]*(?![a-z0-9_-]*[/.\\])/i.test(text)

export const noticeList = () => h('div.toasts', { 'aria-label': 'Notices', role: 'region' }, each(notices, (n) => n.id, (n) => {
  const { id, tone, title, said, detail, next, undo, retry } = n.peek()
  const stays = tone === 'bad' || tone === 'warn'
  const over = signal(false)
  // A person in the browser types no commands, so the ones a text of the server names are controls here. The server says which they are.
  const named = signal(/** @type {import('../gen/slash.js').NamedCommand[]} */ ([]))
  const texts = [said, detail, next].filter(mayName)
  if (texts.length && here.phase.peek() === 'on') send(SlashService.Named({ surface: SURFACE, texts })).then((a) => {
    const all = a.texts.flatMap((t) => t.commands)
    named.value = all.filter((k, i) => all.findIndex((other) => other.line === k.line) === i)
  }, () => {}) // Without an answer the notice keeps its words as they are.
  // A notice the person points at or stands on stays while they do.
  if (!stays) effect(() => {
    if (over.value) return
    const timer = setTimeout(() => dismiss(id), detail || undo ? STAY * 2 : STAY)
    onCleanup(() => clearTimeout(timer))
  })
  return h('div.toast', { class: tone, role: stays ? 'alert' : 'status', onpointerenter: () => { over.value = true }, onpointerleave: () => { over.value = false }, onfocusin: () => { over.value = true }, onfocusout: () => { over.value = false } },
    st(tone === 'bad' ? 'fail' : tone === 'warn' ? 'warn' : tone === 'good' ? 'done' : 'on', tone === 'bad' ? 'Failed' : 'Notice', { bare: true }),
    h('div.grow', title ? h('b', title) : null, h('span', said), detail ? h('span.help.pre', detail) : null, next ? h('span.help', next) : null),
    each(named, (k) => k.line, (k) => button({ title: k.peek().line, run: () => { dismiss(id); follow(k.peek()) } }, { kind: 'ghost', small: true })),
    undo ? button({ title: 'Undo', key: 'Ctrl+Z', run: () => { dismiss(id); undo() } }, { kind: 'ghost', small: true }) : null,
    retry ? button({ title: 'Try again', run: () => { dismiss(id); retry() } }, { kind: 'ghost', small: true }) : null,
    iconButton('close', 'Close', () => dismiss(id)))
}))

/**
 * Does what a command that a text names is for: it opens what the command is about, and a command with nothing to open goes into the message
 * field of a new conversation, where the person sends it.
 * @param {import('../gen/slash.js').NamedCommand} k
 */
function follow(k) {
  if (!perform(k.action)) openChat({ text: k.line })
}

/**
 * Shows the questions of actions. One that comes of the last thing the person did opens as a dialog, however long it took. One that comes after
 * they went on, or that nobody set off, waits as a notice, so it never takes a key that was meant for something else.
 */
export function questions() {
  const later = signal(/** @type {number[]} */ ([]))
  /** @type {Map<number, () => void>} */
  const open = new Map()
  effect(() => {
    const all = asked.value
    untrack(() => {
      for (const [id, close] of open) if (!all.some((q) => q.id === id)) { open.delete(id); close() }
      for (const q of all) {
        if (open.has(q.id) || later.peek().includes(q.id)) continue
        if (!awaited(q.since)) later.update((l) => [...l, q.id])
        else show(q)
      }
    })
  })

  /** @param {typeof asked.held[number]} q */
  function show(q) {
    later.update((l) => l.filter((id) => id !== q.id))
    open.set(q.id, dialog(q.title, () => h('div.confirm',
      q.text ? h('p.prose', q.text) : null, q.body?.(),
      h('div.row.acts', button({ title: q.yes, run: () => q.answer(true) }, { kind: q.danger ? 'no' : 'go', focus: !q.danger }), button({ title: 'Cancel', run: () => q.answer(false) }, { kind: 'ghost', focus: q.danger }))),
    { mark: q.danger ? 'red' : 'ice', onclose: () => { if (open.delete(q.id)) q.answer(false) } }))
  }
  return h('div.toasts.later', each(() => asked.value.filter((q) => later.value.includes(q.id)), (q) => q.id, (q) => h('div.toast.warn', { role: 'alert' }, st('need', q.peek().title),
    button({ title: 'Answer', run: () => show(q.peek()) }, { small: true }), button({ title: 'Cancel', run: () => q.peek().answer(false) }, { small: true, kind: 'ghost' }))))
}

/** Shows what an action needs first: the sheet a place brought for it, or the way to the page that has it. */
export function sheets() {
  /** @type {(() => void) | null} */
  let close = null
  effect(() => {
    const need = wanted.value
    untrack(() => {
      const was = close
      close = null
      was?.()
      if (!need) return
      const sheet = sheetOf(need.need)
      const title = need.need === 'signin' ? 'Sign in first' : 'Choose a model first'
      close = dialog(title, () => h('div.confirm', h('p.prose', need.said), sheet ? sheet(need) : h('div.row.acts',
        button({ title: need.need === 'signin' ? 'Go to the providers' : 'Choose a model', run: () => { need.done(false); openTarget('providers') } }, { kind: 'go' }),
        button({ title: 'Cancel', run: () => need.done(false) }, { kind: 'ghost' }))), { onclose: () => { if (close) { close = null; need.done(false) } } })
    })
  })
}
