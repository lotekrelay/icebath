// The efforts of the model as steps, from the lowest. The arrows move along them, and what the person came to rest on goes to the server.

import { each, h } from '../../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { titled } from './facts.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./facts.js').Facts} Facts */

/** How long a person rests on a step before it counts, so walking past one asks for nothing. */
const REST = 450

/**
 * @param {Chat} chat @param {Facts} f @param {(effort: string, at: { id: string, profile: string }) => Promise<unknown>} choose at is the conversation the person was in when they took the step.
 * @returns {{ view: HTMLElement, aim: () => string }} aim is the step the person is on that the server did not confirm yet, empty for none.
 */
export function effortSteps(chat, f, choose) {
  const all = computed(() => chat.knobs.value?.efforts ?? []), aim = signal('')
  const now = () => aim.value || chat.knobs.value?.effort || ''
  const name = (/** @type {string} */ v) => titled(f.setting('effort'), v)
  let sent = '', from = { id: '', profile: '' }
  /** @type {Promise<unknown>} */
  let running = Promise.resolve()
  const give = (/** @type {string} */ to) => { const at = from; sent = to; return (running = running.then(() => choose(to, at)).finally(() => { if (sent === to) sent = '' })) }
  const take = (/** @type {string} */ to) => { from = { id: chat.id, profile: chat.profile }; aim.value = to === chat.knobs.value?.effort ? '' : to }
  const send = async () => {
    const to = aim.peek()
    if (!to || to === sent) return
    await give(to)
    // Once nothing else was taken meanwhile, the steps show what the server says again, whether it took the choice or not.
    if (aim.peek() === to) aim.value = ''
  }
  effect(() => { if (!aim.value) return; const timer = setTimeout(send, REST); onCleanup(() => clearTimeout(timer)) })
  // Another conversation shows, or the steps go: a step that was taken goes to the conversation it was taken in, at once.
  const leave = () => { const to = aim.peek(); if (to && to !== sent) give(to); aim.value = '' }
  effect(() => { const now = chat.id; untrack(() => { if (from.id && from.id !== now) leave() }) })
  onCleanup(leave)
  /** @type {HTMLElement} */
  let el
  /** @param {KeyboardEvent} e */
  const keys = (e) => {
    const list = all.peek(), at = list.indexOf(untrack(now))
    const to = { ArrowRight: at + 1, ArrowUp: at + 1, ArrowLeft: at - 1, ArrowDown: at - 1, Home: 0, End: list.length - 1 }[e.key]
    if (e.key === 'Enter' && aim.peek()) { e.preventDefault(); send(); return }
    if (to === undefined || e.altKey || e.ctrlKey || e.metaKey) return
    e.preventDefault()
    const next = Math.min(list.length - 1, Math.max(0, to))
    take(list[next])
    el.querySelectorAll('button')[next]?.focus()
  }
  const at = (/** @type {string} */ v) => all.value.indexOf(v)
  el = h('div.steps', { role: 'radiogroup', 'aria-label': 'Reasoning effort', 'data-rows': 'x', onkeydown: keys, class: { aims: () => !!aim.value } },
    each(all, (v) => v, (v) => { const value = v.peek(); return h('button', {
      type: 'button', role: 'radio', 'data-row': '', tabindex: -1, title: () => name(value), 'aria-label': () => name(value), 'aria-checked': () => String(now() === value), class: { lit: () => at(value) <= at(now()) },
      onclick: () => { take(value); send() },
    }) }))
  return { view: el, aim: () => (aim.value ? name(aim.value) : '') }
}
