// Approvals: what waits for a decision now, who asks before it runs something risky, the rules that decide without asking, and what was decided.

import { each, h } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { ongoing } from '../link/sessions.js'
import { waiting } from '../link/queue.js'
import { openChat, openOutside, openTarget } from '../shell/nav.js'
import { button, empty, show } from '../ui/parts.js'
import { meaningOf, requestCard } from '../ui/request.js'
import { settingsForm } from '../settingsform/form.js'
import { frame, tabbed } from './frame.js'
import { modes } from './modes.js'
import { record } from './record.js'
import { rules } from './rules.js'

/** The settings sections of the page. */
export const APPROVALS = ['approvals', 'pause', 'auxiliary.approval']

/** @param {import('../shell/registry.js').Visit} visit */
export function approvalsPage(visit) {
  const tab = visit.param('tab', 'waiting')
  return frame({
    title: 'Approvals', about: 'What the agent may do without asking you',
    main: tabbed({ label: 'Approvals', value: tab, options: () => [
      { value: 'waiting', title: 'Waiting for you', count: () => waiting.value.length || null, view: () => waits(tab) },
      { value: 'modes', title: 'Who asks', view: () => modes(visit) },
      { value: 'rules', title: 'Rules', view: () => rules(visit) },
      { value: 'record', title: 'Record', view: () => record(visit) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ] }),
  })
}

/**
 * Everything that waits, in every conversation. The number keys answer the request the focus is in and no other: with several on the page a key alone
 * does not say which one is meant.
 * @param {{ value: string }} tab
 */
function waits(tab) {
  const at = signal('')
  return show(ongoing, () => h('div.waits', each(() => waiting.value, meaningOf, (r) => {
    const mine = r.peek(), key = meaningOf(mine)
    return h('div.wait', {
      tabindex: 0, role: 'group', 'aria-label': `Request in ${mine.title || 'a conversation'}`,
      onfocusin: () => { at.value = key }, onfocusout: () => { if (at.peek() === key) at.value = '' },
    }, requestCard(mine, {
      open: openOutside, page: (target, argument) => { openTarget(target, argument) }, shown: () => at.value === key, reads: 'Space',
    }), mine.session ? h('div.wait-of', h('span.help', () => (r.value.title ? ['In ', h('b', r.value.title)] : 'In a conversation')), button({ title: 'Go to the conversation', run: () => { openChat({ session: mine.session, profile: mine.profile }) } }, { small: true, kind: 'ghost' })) : null)
  }, () => empty('Nothing waits for you', 'When the agent wants to run something that needs your word, it shows here and in its conversation.', button({ title: 'See who asks', run: () => { tab.value = 'modes' } })))), { what: 'What waits for you' })
}

