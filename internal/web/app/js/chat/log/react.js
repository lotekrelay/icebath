// Reactions: an emoji of the person, or of the agent, on a message.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { did } from '../../link/outcome.js'
import { overlay } from '../../ui/overlay.js'
import { button, outcome } from '../../ui/parts.js'
import { spotOf } from './spot.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/sessions.js').Message} Message */

/** The reactions offered at once. Any other can be typed. */
const MOODS = ['👍', '👎', '❤️', '🎉', '😄', '🤔', '👀']

/** What the server said the reactions of a message are after a change. Its stream sends the message again too, and until then this holds. @type {import('../../core/signal.js').Signal<ReadonlyMap<string, { of: Message, now: import('../../gen/sessions.js').Reaction[] }>>} */
const changed = signal(/** @type {any} */ (new Map()))

/** @param {import('./spot.js').Spot} at The conversation of the message. */
const reacting = (at) => act('React', (/** @type {Message} */ m, /** @type {string} */ emoji) => AgentService.React({ sessionId: at.id, profile: at.profile, messageId: m.id, ...(emoji ? { emoji } : {}) }), (a, m) => {
  changed.value = new Map(changed.peek()).set(`${at.id} ${m.id}`, { of: m, now: a.reactions })
  return did()
})

/** @param {Chat} chat @param {Message | null | undefined} m */
function reactionsOf(chat, m) {
  if (!m) return []
  const c = changed.value.get(`${chat.id} ${m.id}`)
  return c?.of === m ? c.now : m.reactions
}

/** The reactions on a message. Pressing one's own takes it away. @param {Chat} chat @param {() => Message | null | undefined} m */
export function reactions(chat, m) {
  const put = reacting(spotOf(chat))
  return [when(() => reactionsOf(chat, m()).length > 0, () => h('div.moods', () => reactionsOf(chat, m()).map((r) => {
    const mine = r.author === 'user' || r.author === ''
    return mine ? h('button.mood', { type: 'button', title: 'Take it away', 'aria-label': `${r.emoji} from you. Take it away`, onclick: () => { const of = m(); if (of) put.run(of, r.emoji) } }, r.emoji, h('span', 'you')) : h('span.mood', r.emoji, h('span', r.author === 'agent' ? 'the agent' : r.author))
  }))), outcome(put)]
}

/** Has the person choose a reaction. @param {Chat} chat @param {Message} m @param {Element} at */
export function chooseReaction(chat, m, at) {
  const where = spotOf(chat)
  overlay((close) => {
    const typed = signal(''), put = reacting(where)
    const send = async (/** @type {string} */ emoji) => { if ((await put.run(m, emoji)).tone !== 'bad') close() }
    const mine = m.reactions.some((r) => r.author === 'user' || r.author === '')
    return h('div.pop.moods-pop', { role: 'dialog', 'aria-label': 'React' }, h('p.help', 'The agent sees it with your next message.'),
      h('div.row', { 'data-rows': 'x' }, MOODS.map((mood, i) => h('button.icon', { type: 'button', 'data-row': true, 'data-focus': i === 0, tabindex: i ? -1 : 0, 'aria-label': mood, onclick: () => { send(mood) } }, mood))),
      h('form.row', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); const t = typed.peek().trim(); if (t) send(t) } }, h('input.in', { value: typed, placeholder: 'Another one', 'aria-label': 'Another emoji', maxlength: 16, oninput: (/** @type {any} */ e) => { typed.value = e.target.value } }), button({ title: 'React', run: () => {} }, { type: 'submit', action: put })),
      mine ? button({ title: 'Take mine away', run: () => { send('') } }, { small: true, kind: 'ghost' }) : null, outcome(put))
  }, { kind: 'pop', at })
  // Under the last turn there is no room for it, so it goes above the buttons there.
  const pop = /** @type {HTMLElement | null} */ (document.querySelector('.moods-pop')), top = at.getBoundingClientRect().top
  if (pop && innerWidth > 700 && pop.getBoundingClientRect().bottom > innerHeight - 8) pop.style.top = `${Math.max(8, top - pop.offsetHeight - 7)}px`
}
