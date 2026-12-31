// The end of a window: what goes on without it, and the call that lets its conversations go at once.

import { each, h } from '../../core/dom.js'
import { at } from '../../core/router.js'
import { signal } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { actIn, press } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, outcome, show, st } from '../../ui/parts.js'
import { openChat } from '../../shell/nav.js'
import { standing, unwatched } from './deeds.js'
import { crewOf } from './words.js'

/** What a conversation goes on with after the window is gone. @param {import('../../gen/plugins_agent.js').PartingSession} s */
export function partingOf(s) {
  const crew = crewOf(s)
  const mark = s.phase === 'waiting' ? 'need' : s.phase || crew ? 'run' : 'off'
  const word = s.phase === 'waiting' ? 'waits for you' : s.phase === 'replying' ? 'a reply runs' : crew ? `${crew} running` : 'nothing runs'
  return h('div.going', h('div.row.apart', h('b.clip', s.title || 'Untitled conversation'), st(mark, word)),
    s.words ? h('p.help', s.title ? s.words : s.words.replaceAll(`“${s.sessionId}”`, 'This conversation').replaceAll(s.sessionId, 'This conversation')) : null, s.visit?.line ? h('p.help', `While you were here: ${s.visit.line}`) : null)
}

/** Says what goes on once this window is closed, and lets go of its conversations. A browser gives a page no words of its own as it closes, so
 * the person asks for them before. */
export function closing() {
  const parting = load(() => AgentService.Parting({}), { name: 'What goes on without this window' })
  const depart = act('Leave every conversation', () => AgentService.Depart({ reason: 'client_close' }), (a) => {
    const ended = a.sessions.filter((s) => s.ended).length, pending = a.sessions.filter((s) => s.pending).length
    const went = [ended ? `${ended} ended.` : '', pending ? `${pending} ${pending === 1 ? 'ends once its' : 'end once their'} work is done.` : ''].filter(Boolean).join(' ')
    return did(`You can close this tab now. ${went}`.trim(), { detail: a.sessions.flatMap((s) => s.messages) })
  })
  const leaving = signal(false)
  /** What a window still shows does not end, so this one looks away from all of them first. */
  const leave = async () => {
    leaving.value = true
    const all = parting.peek()?.sessions ?? [], by = press()
    openChat()
    const still = standing(() => at.value.page + ' ' + at.value.item, by)
    await Promise.all(all.map((s) => unwatched({ id: s.sessionId, profile: s.profile })))
    leaving.value = false
    // Who closed the dialog and opened a conversation meanwhile goes on in it, and leaves none.
    if (!still()) { tell({ said: 'Nothing was left, because this window shows another conversation by now.' }); return }
    await actIn(by, () => depart.run())
  }
  dialog('Before you close this window', (close) => h('div.confirm',
    show(parting, (now) => h('div.goingon', each(() => now().sessions, (s) => s.sessionId, (s) => h('div', () => partingOf(s.value)), () => empty('Nothing depends on this window', 'It wrote in no conversation, so closing it changes nothing.'))), { what: 'What goes on' }),
    h('p.help', 'The button ends what rests at once, so another window can go on with it. Closing the tab does that after about a minute. Either way the server goes on with what runs, and that conversation ends once its work is done. A message opens it again.'),
    () => (leaving.value ? h('p.help', st('run', 'Leaving them')) : null), outcome(depart), h('div.row.acts', button({ title: 'Leave them all', run: leave }, { action: depart, focus: true, disabled: () => leaving.value }), button({ title: 'Close', run: close }, { kind: 'ghost' }))))
}
