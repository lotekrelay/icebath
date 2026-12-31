// The line over a conversation: what it is called, where it works, and what is done with it.

import { h, when } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { Role, SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { did, note as noted, words, worked } from '../../link/outcome.js'
import { button, iconButton, tag } from '../../ui/parts.js'
import { copying, others } from './copying.js'
import { barred, copied, deeds, endings, keptElsewhere, shownIn } from './deeds.js'
import { exporting } from './export.js'
import { choicesAt } from './menu.js'
import { linkOf } from './rows.js'
import { storedOf } from './store.js'
import { lastOf, named } from './words.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('../../core/keys.js').Command} Command */

/** What the head of a pane works with, shared by its buttons, its menu and its keys. @typedef {ReturnType<typeof made>} Tools */
/** @type {WeakMap<Chat, import('../../core/signal.js').Signal<Tools | null>>} */
const all = new WeakMap()
/** @param {Chat} chat */
function slot(chat) {
  let s = all.get(chat)
  if (!s) all.set(chat, (s = signal(/** @type {Tools | null} */ (null))))
  return s
}

/** @param {Chat} chat */
function made(chat) {
  const does = deeds({ open: chat.open, shows: () => shownIn(chat) })
  const ends = endings()
  const copy = act('Copy the conversation', () => SessionService.Get({ id: chat.id, profile: chat.profile }), (a) => {
    const text = a.messages.filter((m) => (m.role === Role.USER || m.role === Role.ASSISTANT) && (m.shown || m.text).trim()).map((m) => `${m.role === Role.USER ? 'You' : 'The agent'}:\n${(m.shown || m.text).trim()}`).join('\n\n')
    if (!text) return noted('Nothing was said in it that could be copied.')
    copied(text, 'The conversation')
    return did()
  })
  return { does, ends, copy, naming: signal(false), name: signal('') }
}

/** What the conversation is called. @param {Chat} chat @returns {string} */
export const titleOf = (chat) => {
  if (!chat.id) return 'New conversation'
  const s = storedOf(chat)
  return chat.now.title.value || (s ? named(s) : 'Conversation')
}

/** Its project, branch and the like, beside the title. @param {Chat} chat @returns {Child} */
export const headTags = (chat) => () => {
  if (!chat.id) return null
  const state = chat.now.state.value, s = storedOf(chat), folder = state?.directory || s?.directory || ''
  const project = state?.project || lastOf(folder)
  return h('span.headtags', project ? tag(project, { title: folder }) : null, s?.gitBranch ? tag(s.gitBranch, { title: `The branch ${s.gitBranch}` }) : null,
    s?.worktree?.present ? tag('own worktree', { title: [s.worktree.path, s.worktree.base && `Made from ${s.worktree.base}`].filter(Boolean).join('\n') }) : null,
    chat.profile !== here.profile.value ? tag(`in ${chat.profile}`, { ice: true, title: 'It is in another profile than this window' }) : null, s?.archived ? tag('archived') : null)
}

/** What can be done with the conversation now. @param {Chat} chat @param {Tools} t @returns {{ group: string, list: (Command & { why?: string })[] }[]} */
function commandsOf(chat, t) {
  const { does, ends } = t
  const s = storedOf(chat), at = { id: chat.id, profile: chat.profile }
  if (!chat.id) return []
  /** Goes to a new conversation once this one is done with, unless the person went to another one meanwhile. */
  const away = () => { if (chat.id === at.id && chat.profile === at.profile) chat.open({ id: '', profile: '' }) }
  const with_ = (/** @type {(s: import('../../gen/sessions.js').Session) => void} */ f) => () => { const now = untrack(() => storedOf(chat)); if (now) f(now) }
  const known = () => !!s
  const whose = { ...at, owner: s?.owner }
  /** It may be changed here. */
  const mine = () => !!s && !barred(whose)
  const life = !keptElsewhere(whose)
  return [
    { group: 'Keep', list: [
      { title: 'Rename', key: 'F2', when: mine, run: with_((x) => { t.name.value = x.title; does.rename.clear(); t.naming.value = true }) },
      { title: s?.pinned ? 'Unpin' : 'Pin', when: mine, run: with_((x) => { does.mark.run(x, { pinned: !x.pinned }) }) },
      { title: s?.archived ? 'Take out of the archive' : 'Archive', when: mine, run: with_((x) => { does.mark.run(x, { archived: !x.archived }) }) },
    ] },
    { group: 'Look and copy', list: [
      { title: 'Recap', run: () => chat.show('recap', '') },
      { title: 'Timeline', about: 'prompts messages jump', run: () => chat.show('recap', 'timeline') },
      { title: 'Branch', when: known, run: with_((x) => { does.branch.run(x) }) },
      { title: 'Export or send', about: 'share download upload', when: known, run: with_((x) => exporting([x])) },
      { title: 'Copy to another profile', when: () => !!s && others(s).length > 0, run: with_((x) => copying(x, { open: chat.open, shows: () => shownIn(chat) })) },
      { title: 'Open another beside it', run: () => chat.show('chats', '') },
      { title: 'Copy what was said', run: () => { t.copy.run() } },
      { title: 'Copy the ID', run: () => { copied(at.id, 'The ID') } },
      { title: 'Copy the link', when: known, run: with_((x) => { copied(new URL(linkOf(x), location.origin).href, 'The link') }) },
    ] },
    { group: 'Finish', list: [
      ...(!life ? [] : [
        { title: 'Start over', about: 'new renew', why: 'It ends, and an empty one begins in the same folder.', run: () => { ends.renew.run(at) } },
        { title: 'End it', why: 'It is marked as ended. A message opens it again.', run: async () => { const o = await ends.end.run(at); if (worked(o) && !o.error) away() } },
        { title: 'Stop running it', why: 'The server lets go of it now. It stays stored and does not end.', run: () => { ends.shut.run(at, away) } },
      ]),
      { title: 'Leave it', when: () => !barred(whose), why: life ? 'It goes on with its work, and ends once that is done.' : 'It goes on in the window that holds it.', run: async () => { const o = await ends.leave.run(at); if (worked(o) && !o.error) away() } },
      ...(!life ? [] : [{ title: 'Delete', danger: true, when: known, run: with_((x) => { does.remove.run(x) }) }]),
    ] },
  ]
}

/** What is done with it: Branch, Share, and a menu with the rest. @param {Chat} chat @returns {Child} */
export function headActions(chat) {
  return untrack(() => {
    const t = made(chat)
    slot(chat).value = t
    // Another conversation in the pane has another name.
    effect(() => { chat.id; untrack(() => { t.naming.value = false }) })
    const has = () => !!storedOf(chat)
    const now = () => /** @type {import('../../gen/sessions.js').Session} */ (untrack(() => storedOf(chat)))
    return h('span.headacts', { hidden: () => !chat.id },
      when(() => t.naming.value, () => pen(chat, t)),
      button({ title: 'Branch', run: () => { t.does.branch.run(now()) } }, { kind: 'ghost', small: true, class: 'wide', action: t.does.branch, disabled: () => !has() }),
      button({ title: 'Share', run: () => exporting([now()]) }, { kind: 'ghost', small: true, class: 'wide', disabled: () => !has() }),
      iconButton('more', 'What can be done with it', (e) => choicesAt(/** @type {Element} */ (e.currentTarget), 'What can be done with it', commandsOf(chat, t), keptElsewhere({ id: chat.id, profile: chat.profile, owner: storedOf(chat)?.owner })), { 'aria-haspopup': 'menu' }))
  })
}

/** The name of the conversation while the person writes it, in the place of the title. @param {Chat} chat @param {Tools} t */
function pen(chat, t) {
  /** @type {HTMLInputElement} */
  let field
  const { rename } = t.does
  const back = () => { t.naming.value = false; chat.field.focus() }
  queueMicrotask(() => { field?.focus(); field?.select() })
  return h('form.title-pen', { onsubmit: async (/** @type {Event} */ e) => {
    e.preventDefault()
    const s = storedOf(chat)
    if (s && worked(await rename.run(s, t.name.peek().trim())) && chat.id === s.id && t.naming.peek()) back()
  } }, h('input.in', { ref: (/** @type {any} */ x) => { field = x }, 'aria-label': 'Name of the conversation', value: t.name, autocomplete: 'off', spellcheck: false, 'aria-busy': () => (rename.pending.value ? 'true' : null),
    oninput: (/** @type {any} */ e) => { t.name.value = e.target.value; rename.clear() },
    onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); back() } } }),
  () => { const o = rename.outcome.value; return h('span', { class: o?.tone === 'bad' ? 'e' : 'help', role: o?.tone === 'bad' ? 'alert' : null }, o?.tone === 'bad' ? words(o) : 'Enter saves, Esc cancels') })
}

/** The commands of the conversation for the palette and the ? dialog. @param {Chat} chat @returns {Command[]} */
export function chatCommands(chat) {
  const t = slot(chat).value
  return t ? commandsOf(chat, t).flatMap(({ list }) => list.map(({ why, ...c }) => ({ ...c, about: [c.about, 'conversation'].filter(Boolean).join(' '), group: 'This conversation' }))) : []
}
