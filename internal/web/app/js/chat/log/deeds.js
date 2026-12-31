// What the person does with a turn: copy it, ask it again in other words, go on from it in a branch, have it answered again, react.

import { h } from '../../core/dom.js'
import { act } from '../../link/act.js'
import { ask, tell } from '../../link/desk.js'
import { did, note } from '../../link/outcome.js'
import { button, copy, outcome } from '../../ui/parts.js'
import { promptOf, prompts } from '../ids.js'
import { unfolded } from './pastes.js'
import { chooseReaction } from './react.js'
import { spotOf, stands } from './spot.js'

/** @typedef {import('./turns.js').Turn} Turn */
/** @typedef {import('../../core/keys.js').Command} Command */

/** Puts a text on the clipboard, and says when the browser does not allow it. @param {string} text @param {string} what */
export async function copyText(text, what) {
  try { await copy(text); tell({ tone: 'good', said: `${what} is on the clipboard.` }) } catch { tell({ tone: 'bad', said: 'The browser did not allow it to be copied.', detail: 'Select the text and copy it with Ctrl+C.' }) }
}

/**
 * @param {import('../chat.js').Chat} chat
 * @param {{ turns: () => readonly Turn[], apart: () => boolean, answerOf: (t: Turn) => string }} log
 */
export function deeds(chat, { turns, apart, answerOf }) {
  const elsewhere = () => note('This window shows another conversation by now, so nothing was done.')
  const edits = act('Edit the message', (/** @type {import('../../gen/sessions.js').Message} */ m, /** @type {import('./spot.js').Spot} */ at) => prompts(at), (a, m, at) => {
    if (!stands(chat, at)) return elsewhere()
    const found = m.shown ? unfolded(m.shown, m.text) : null, text = found ? m.shown : m.text
    if (promptOf(a.prompts, m)) { chat.write(text, { edits: m.id, folds: found?.folds ?? [] }); return did() }
    // The model no longer has it, so it cannot be taken back. A branch from before it does the same beside this conversation.
    ask({ title: 'Go on from here in a branch?', text: 'A summary took the place of this message, so it cannot be sent again in this conversation. A branch goes on from just before it, with your message in the field, and this conversation stays as it is.', yes: 'Branch from here' })
      .then((yes) => { if (yes && stands(chat, at)) chat.branches.run({ before: m.id, draft: m.text }) })
    return did()
  })
  /** @param {Turn} t @returns {Command[]} */
  const commandsOf = (t) => {
    const all = turns(), at = all.findIndex((x) => x.key === t.key), last = at === all.length - 1, m = t.asked, mine = chat.mine() === true && !apart()
    const answer = t.answer >= 0 ? t.entries[t.answer].message : null
    /** @type {(Command | null)[]} */
    const out = [
      answer ? { title: 'Copy', key: 'c', run: () => { copyText(answerOf(t), 'The reply') } } : m ? { title: 'Copy', key: 'c', run: () => { copyText(m.text, 'Your message') } } : null,
      answer && m ? { title: 'Copy the question', key: 'u', run: () => { copyText(m.text, 'Your message') } } : null,
      m?.id && !m.once && mine ? { title: 'Edit and send again', key: 'e', run: () => { edits.run(m, spotOf(chat)) } } : null,
      m?.id && !apart() ? { title: 'Branch from here', key: 'b', run: () => { const next = all.slice(at + 1).find((x) => x.asked?.id)?.asked; chat.branches.run(next ? { before: next.id } : {}) } } : null,
      last && m && mine && !chat.busy() ? { title: 'Try again', key: 't', run: () => chat.say('/retry') } : null,
      (answer?.id || m?.id) && !apart() ? { title: 'React', key: 'r', run: () => { const of = answer?.id ? answer : m, el = document.querySelector(`.page:not([hidden]) .tn[data-key="${CSS.escape(t.key)}"] .deeds`); if (of && el) chooseReaction(chat, of, el) } } : null,
    ]
    return /** @type {Command[]} */ (out.filter(Boolean)).map((c) => ({ ...c, group: 'The turn you are at' }))
  }
  /** The buttons under a turn. @param {() => Turn} t */
  const bar = (t) => [() => commandsOf(t()).filter((c) => c.key !== 'u').map((c) => button(c, { small: true, kind: 'ghost', register: false })), outcome(edits)]
  return { commandsOf, bar: (/** @type {() => Turn} */ t) => h('span.row', bar(t)) }
}
