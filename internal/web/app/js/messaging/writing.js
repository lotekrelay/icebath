// The field a message to a room or a bot is written in. What is typed is a draft that goes only once the server took it.

import { h } from '../core/dom.js'
import { effect } from '../core/signal.js'
import { icon } from '../ui/icons.js'
import { button, outcome } from '../ui/parts.js'

/**
 * @param {{ text: import('../core/signal.js').Signal<string>, label: string, action: import('../link/act.js').Action<any, any>, send: (text: string) => Promise<import('../link/outcome.js').Outcome>,
 *   above?: any, tools?: any, ready?: () => boolean, ref?: (el: HTMLTextAreaElement) => void, onkey?: (e: KeyboardEvent) => void, oninput?: () => void }} o ready says whether it may go without text, such as with a file.
 */
export function field({ text, label, action, send, above, tools, ready = () => false, ref, onkey, oninput }) {
  /** @type {HTMLTextAreaElement} */
  let el
  const go = async () => {
    const typed = text.peek()
    if ((!typed.trim() && !ready()) || action.pending.peek()) return
    const o = await send(typed)
    if (o.tone !== 'bad' && !o.error?.stopped && text.peek().startsWith(typed)) text.value = text.peek().slice(typed.length)
  }
  effect(() => { text.value; queueMicrotask(() => { if (el?.isConnected) { el.style.height = 'auto'; el.style.height = `${Math.min(Math.max(el.scrollHeight, 22), 220)}px` } }) })
  return h('div.composer.in-place', above, h('div.box', h('div.t', h('span', icon('prompt')), h('textarea', {
    ref: (/** @type {any} */ x) => { el = x; ref?.(x) }, rows: 1, 'aria-label': label, placeholder: label, value: text,
    oninput: (/** @type {any} */ e) => { text.value = e.target.value; if (action.outcome.peek()?.tone === 'bad') action.clear(); oninput?.() },
    onkeydown: (/** @type {KeyboardEvent} */ e) => {
      onkey?.(e)
      if (e.defaultPrevented || e.isComposing) return
      if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.altKey) { e.preventDefault(); go() }
    },
  })), h('div.b', tools, h('span.grow'), button({ title: 'Send', key: 'Enter', run: () => { go() } }, { register: false, small: true, kind: 'go', action, disabled: () => !text.value.trim() && !ready() }))), outcome(action))
}
