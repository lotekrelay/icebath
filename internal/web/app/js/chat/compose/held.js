// What stands in place of the field while this window may not write: whose the conversation is, the way on, and a line for the commands that only
// read, which the server runs for a window that watches. All of it follows the server's answer: State.mine, and State.writeBar for why.

import { h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { SessionService, WriteBar } from '../../gen/sessions.js'
import { UiActionKind } from '../../gen/slash.js'
import { act } from '../../link/act.js'
import { did, failed } from '../../link/outcome.js'
import { SURFACE } from '../../link/host.js'
import { load } from '../../link/load.js'
import { writing } from '../../link/sessions.js'
import { terminals } from '../../shell/arrival.js'
import { perform } from '../../shell/nav.js'
import { moment, span } from '../../ui/format.js'
import { icon } from '../../ui/icons.js'
import { markdown } from '../../ui/markdown.js'
import { button, iconButton, note, outcome } from '../../ui/parts.js'
import { completion } from './complete.js'
import { editor } from './edit.js'
import { commandOf } from './text.js'
import { whereOf } from './where.js'

/** What stands in the way of writing, in the server's own distinction, and the clone, which is a way on in each case. @param {import('../chat.js').Chat} chat @param {string} id */
function whose(chat, id) {
  const how = () => writing(id, chat.profile)
  const bar = computed(() => how().bar)
  const { viewers } = terminals(id)
  /** The server names the holder by its window ID and the viewers by their kind, so a terminal is named when it is the only other viewer. */
  const holder = () => { const all = viewers.value?.viewers ?? []; return all.length === 2 && all.some((v) => v.kind === 'tui') ? 'A terminal' : 'Another window' }
  const source = load(() => (bar.value === WriteBar.SERVER ? SessionService.List({ filter: { profile: chat.profile, ids: [id], tree: true } }) : null), { name: 'Where the conversation comes from' })
  effect(() => { source.state })
  const from = () => source.value?.sessions.find((s) => s.id === id)?.sourceTitle ?? ''
  const process = () => { const o = chat.now.state.value?.owner; return o?.process ? ` It is process ${o.pid}${o.host ? ` on ${o.host}` : ''}${o.since ? `, since ${moment(o.since)}` : ''}.` : '' }
  const now = clock()
  const left = () => { const at = how().until; return at ? Math.max(0, Math.ceil((at.getTime() - now.value) / 1000)) : 0 }
  const title = () => {
    switch (bar.value) {
      case WriteBar.HELD: return `${holder()} holds this conversation.`
      case WriteBar.CLAIMED: return 'The window that held this conversation lost its connection.'
      case WriteBar.SERVER: return from() ? `This conversation belongs to: ${from()}.` : 'This conversation belongs to no window.'
      case WriteBar.PROCESS: return 'Another icebath process runs this conversation.'
    }
    return 'This window may not write in this conversation.'
  }
  const about = () => {
    switch (bar.value) {
      case WriteBar.HELD: return 'You see everything here as it happens. Only the window that holds it can write in it. It is free once that window closes, and a clone of it is yours now.'
      case WriteBar.CLAIMED: return left() ? `The server keeps it for that window for ${span(left() * 1000)} more, in case it comes back. Then you can write here. A clone of it is yours now.` : 'The time the server kept it for that window is over, so you can write here in a moment.'
      case WriteBar.SERVER: return 'You see everything here as it happens. No window writes in it. A clone of it is yours, with everything said so far.'
      case WriteBar.PROCESS: return `Only that process writes in it.${process()} A clone of it is yours now.`
    }
    return 'A clone of it is yours, with everything said so far.'
  }
  const draft = () => chat.text.value
  return h('div.held', { 'data-focus': true, tabindex: -1 }, note('', h('strong', title), h('br'), about,
    () => (draft().trim() ? h('div.kept', h('span.help', 'What you typed is kept: '), h('q', draft())) : null),
    h('div.row.acts', button({ title: 'Clone it and go on here', run: () => { chat.branches.run({ draft: draft() }) } }, { action: chat.branches }), outcome(chat.branches))))
}

/** @param {import('../chat.js').Chat} chat @param {string} id @returns {import('../../core/dom.js').Child} */
export function heldField(chat, id) {
  const line = signal(''), said = signal('')
  const look = act('Run the command', (/** @type {string} */ text, /** @type {import('./where.js').Where} */ from) => AgentService.Command({ sessionId: from.id, profile: from.profile, line: text, surface: SURFACE }), (a, _, from) => {
    if (a.outcome !== 'ran') return failed(a.output)
    const { uiAction: to } = a
    // Who went to another conversation meanwhile stays there.
    if (!from.shows()) return did()
    // What a page shows needs no text beside it.
    said.value = to && ((to.kind === UiActionKind.OPEN_VIEW && chat.view(to.target, to.argument)) || perform(to)) ? '' : a.output
    line.value = ''
    return did()
  })
  const edit = editor({ text: line, ontype: () => look.clear() })
  function run() {
    const typed = line.peek().trim()
    if (!typed) return
    const { command } = commandOf(menu.commands(), typed.startsWith('/') ? typed : `/${typed}`)
    said.value = ''
    if (command && !command.readOnly) { said.value = `/${command.name} changes this conversation, so only the window that holds it can run it.`; return }
    look.run(typed, whereOf(chat))
  }
  const menu = completion(chat, edit, { reads: true, run })
  return [whose(chat, id),
    h('div.look', when(() => !!said.value, () => h('div.said1', h('div.prose', { tabindex: 0, role: 'group', 'aria-label': 'What the command said' }, markdown(() => said.value)), iconButton('close', 'Close what the command said', () => { said.value = ''; edit.focus() }))),
      outcome(look), () => untrack(menu.view),
      h('div.box', h('div.t', h('span', icon('prompt')), edit.view({ 'aria-label': 'Command that only reads', placeholder: 'Type / for the commands that only read', spellcheck: false, 'aria-controls': menu.id, 'aria-autocomplete': 'list',
        onkeydown: (/** @type {KeyboardEvent} */ e) => {
          if (e.isComposing || e.keyCode === 229) return
          if (menu.onkey(e)) return e.preventDefault()
          if (e.key === 'Enter' && !e.shiftKey && !e.altKey && !e.ctrlKey) { e.preventDefault(); run() }
        } }))))]
}
