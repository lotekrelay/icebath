// The inbox: results of schedules that were put aside for the person to read, unread ones first in the eye.

import { h } from '../core/dom.js'
import { address } from '../core/router.js'
import { untrack } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { browse, commandButtons } from '../ui/list.js'
import { empty, outcome, show, st } from '../ui/parts.js'
import { answerOf, answerView } from './output.js'
import { away, time, toConversation } from './parts.js'

/** @typedef {import('../gen/plugins_cron.js').InboxItem} Item */

/** @param {import('../link/load.js').Source<import('../gen/plugins_cron.js').InboxResponse>} source @param {import('../shell/registry.js').Visit} visit */
export function inboxPart(source, visit) {
  const mark = act('Mark it', (/** @type {Item} */ item, /** @type {boolean} */ read) => CronService.MarkInbox({ session: item.session, read }), () => { source.reload(); return did() })
  const commands = (/** @type {Item} */ i) => [
    { title: 'Mark as read', key: 'm', when: () => i.unread, run: () => { mark.run(i, true) } }, { title: 'Mark as unread', key: 'm', when: () => !i.unread, run: () => { mark.run(i, false) } },
    { title: 'Open the conversation', key: 'o', run: () => { if (i.unread) mark.run(i, true); toConversation(i.session) } },
  ]
  return show(source, (now) => browse({
    label: 'Inbox', items: () => now().items, key: (i) => i.session, chosen: visit.param('entry'), focus: true, need: (i) => i.unread && i.failure, commands,
    row: (i) => [h('b.clip', () => i().jobName || i().job), st(() => (i().running ? 'run' : i().failure ? 'fail' : i().unread ? 'on' : 'off'), () => (i().running ? 'still replying' : i().failure ? 'failed' : i().unread ? 'unread' : 'read')), h('span.muted.clip', () => i().preview), h('span.muted', away(() => i().delivered))],
    detail: (i) => {
      const id = untrack(i).session
      const answer = answerOf(() => ({ id: '', session: id, reply: untrack(i).preview, source: 'inbox', started: null, active: i().running }), () => '')
      return [h('div.dh', h('div.row.apart', h('h2', () => i().jobName || i().job), commandButtons(() => commands(i()))), h('p.help', 'Put here ', time(() => i().delivered), '. ', h('a', { href: () => address('schedules', i().job) }, 'Its schedule'))), outcome(mark),
        h('div.scroll', h('section.part', h('div.label', 'What it said'), answerView(answer, () => i().running)))]
    },
    empty: () => empty('The inbox is empty', 'A schedule whose results go to the inbox puts each one here until you have read it.'),
  }), { what: 'The inbox' })
}
