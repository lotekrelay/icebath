// The field a message is typed in. What is typed is a draft that stays through leaving, loading the page again, and a send the server refused:
// it goes only once the server took it. A conversation another window holds has no field, because Enter in it would be refused. It says who
// holds the conversation and offers a clone.

import { choose, h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { follow, writing } from '../link/sessions.js'
import { icon } from '../ui/icons.js'
import { button, note, outcome } from '../ui/parts.js'
import { terminals } from './arrival.js'
import { messageDraft, openChat } from './nav.js'

/** @typedef {import('../core/dom.js').Child} Child */

/**
 * @param {object} o
 * @param {() => string} o.session The conversation, empty for a new one.
 * @param {() => string} [o.profile]
 * @param {(text: string) => Promise<import('../link/outcome.js').Outcome>} o.send Sends it: the run of an action, whose outcome says whether the server took it.
 * @param {import('../link/act.js').Action<any, any>} o.action The same action, for its outcome under the field.
 * @param {string | (() => string)} [o.placeholder]
 * @param {(tools: { text: import('../core/signal.js').Signal<string>, field: () => HTMLTextAreaElement, send: () => void }) => Child} [o.above] What stands over the field, such as completions.
 * @param {(tools: { text: import('../core/signal.js').Signal<string>, field: () => HTMLTextAreaElement, send: () => void }) => Child} [o.tools] The line of buttons under it.
 * @param {(e: KeyboardEvent) => void} [o.onkey] Hears a key before the field does. It takes the key with preventDefault.
 */
export function composer({ session, profile = () => '', send, action, placeholder = 'Message', above, tools, onkey }) {
  const refused = signal('')
  return choose(session, (id) => {
    const text = messageDraft(id)
    // The server says who may write once this window follows the conversation.
    if (id) follow(untrack(profile), id)
    const may = () => writing(id, untrack(profile)).can
    /** Set when Enter came before the server said whether this window may write. */
    const early = signal(false)
    effect(() => { if (early.value && may()) { early.value = false; untrack(go) } })
    /** @type {HTMLTextAreaElement} */
    let field
    async function go() {
      const typed = text.peek()
      if (!typed.trim() || action.pending.peek()) return
      if (untrack(may) === undefined) { early.value = true; return }
      const o = await send(typed)
      // What was typed meanwhile is another message, so only what was sent goes.
      if (o.tone !== 'bad' && !o.error?.stopped) { if (text.peek() === typed) text.value = ''; else if (text.peek().startsWith(typed)) text.value = text.peek().slice(typed.length) }
      refused.value = o.error?.code === 'failed_precondition' ? id : ''
    }
    const given = { text, field: () => field, send: go }
    const grow = () => { if (!field?.isConnected) return; field.style.height = 'auto'; field.style.height = `${Math.min(field.scrollHeight, 220)}px` }
    effect(() => { text.value; queueMicrotask(grow) })
    return h('div.composer', when(() => may() !== false, () => [
      above?.(given),
      h('div.box', h('div.t', h('span', icon('prompt')), h('textarea', {
        ref: (/** @type {any} */ x) => { field = x }, rows: 1, 'aria-label': 'Message', 'data-focus': true, placeholder, value: text,
        oninput: (/** @type {any} */ e) => { text.value = e.target.value; if (action.outcome.peek()?.tone === 'bad') action.clear() },
        onkeydown: (/** @type {KeyboardEvent} */ e) => {
          onkey?.(e)
          if (e.defaultPrevented || e.isComposing) return
          if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.altKey) { e.preventDefault(); go() }
        },
      })), tools ? h('div.b', tools(given)) : null),
      outcome(action), when(() => refused.value === id && id !== '', () => h('div.row', cloneButton(id, profile))),
    ], () => held(id, profile, text)))
  })
}

/** What stands in place of the field while another window holds the conversation. @param {string} id @param {() => string} profile @param {import('../core/signal.js').Signal<string>} text */
function held(id, profile, text) {
  const { attached, viewers } = terminals(id)
  // The server tells who shows the conversation, this window among them.
  const alone = () => (viewers.value?.viewers.length ?? 2) < 2
  const terminal = () => attached() === true
  return h('div.held', { 'data-focus': true, tabindex: -1 }, note('', h('strong', () => (alone() ? 'The window that held this conversation is gone.' : terminal() ? 'A terminal holds this conversation.' : 'This conversation is open in another window.')), h('br'),
    () => (alone() ? 'The server keeps it for that window for a minute in case it comes back. Then you can write here. A clone of it is yours now.' : 'You see everything here as it happens. Only the window that holds it can write in it. It is free once that window closes, and a clone of it is yours now.'),
    () => (text.value.trim() ? h('div.kept', h('span.help', 'What you typed is kept: '), h('q', text.value)) : null), h('div.row.acts', cloneButton(id, profile))))
}

/** Makes a conversation of its own out of what was said so far, and takes the draft along. @param {string} id @param {() => string} profile */
function cloneButton(id, profile) {
  // A clone under a request ID needs a conversation that was started under one, which not every client does, so it goes without.
  const clone = act('Clone the conversation', () => SessionService.Branch({ id, profile: untrack(profile), requestId: '' }), (a) => {
    if (a.session) openChat({ session: a.session.id, profile: untrack(profile), text: messageDraft(id).peek() })
    return did()
  })
  return [button({ title: 'Clone it and go on here', run: () => { clone.run() } }, { action: clone }), outcome(clone)]
}
