// The pastes that are folded to a label: what each one is, and the way to open it in place, to keep it in a file on the server, or to take it out.

import { each, h, when } from '../../core/dom.js'
import { computed, untrack } from '../../core/signal.js'
import { ProfileService } from '../../gen/profile.js'
import { act } from '../../link/act.js'
import { did, worked } from '../../link/outcome.js'
import { messageDraft } from '../../shell/nav.js'
import { short } from '../../ui/format.js'
import { button, outcome } from '../../ui/parts.js'
import { labels } from './text.js'
import { whereOf } from './where.js'

/** A paste is large when it takes this share of the room the context has left, or this many characters where the server does not know that room.
 * A token is about four characters. */
const SHARE = 0.25, CHARS = 100_000, TOKEN = 4

/** @param {import('../chat.js').Chat} chat @param {import('./edit.js').Editor} edit */
export function pastes(chat, edit) {
  const all = computed(() => labels(chat.text.value, chat.more.value.folds))
  let placeholder = ''
  const keep = act('Keep the paste in a file', (/** @type {string} */ _label, /** @type {string} */ text, /** @type {string} */ profile) => ProfileService.CollapsePaste({ profile, text }), (a) => { placeholder = a.placeholder; return did() })
  /** @param {import('./text.js').Labelled} l */
  async function file(l) {
    const from = whereOf(chat)
    if (!worked(await keep.run(l.label, l.text, from.profile)) || !placeholder) return
    if (from.shows()) edit.swap(l.label, placeholder)
    // The person went to another conversation meanwhile. The draft it belongs to waits there. The draft of a new conversation goes along to
    // another profile, where the file is not, so that one keeps its paste.
    else if (from.id) messageDraft(chat.became(from.id)).update((t) => t.replace(l.label, () => placeholder))
  }
  /** @param {string} text */
  function large(text) {
    const s = chat.now.state.value, left = s?.contextMax ? Math.max(s.contextMax - s.contextUsed, 1) : 0
    return left ? text.length / TOKEN > SHARE * left : text.length > CHARS
  }
  const view = () => [when(() => all.value.length > 0, () => h('div.folds', { role: 'group', 'aria-label': 'Folded pastes' }, each(all, (l) => l.label, (l) => {
    const { label, text } = l.peek(), lines = text.split('\n').length
    const about = `${lines === 1 ? '1 line' : `${short(lines)} lines`}, ${short(text.length)} characters`
    return h('div.fold', h('span.grow', 'Pasted, ', h('b', about), () => (large(text) ? h('span.big', ' This is much of what the agent can still take in.') : '')),
      button({ title: 'Open it', run: () => { edit.focus(); edit.swap(label, text) } }, { small: true, kind: 'ghost' }),
      button({ title: 'Keep it in a file', run: () => { file(untrack(() => l.value)) } }, { small: true, kind: 'ghost', disabled: () => keep.pending.value, label: () => (keep.args.value?.[0] === label ? 'Keeping it' : 'Keep it in a file') }),
      button({ title: 'Take it out', run: () => { edit.focus(); edit.swap(label, '') } }, { small: true, kind: 'ghost' }))
  }))), outcome(keep)]
  return { view, keep }
}
