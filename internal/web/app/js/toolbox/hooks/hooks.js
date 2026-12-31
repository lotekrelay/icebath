// The page Hooks: commands and addresses that hear of what the agent does, and the plugins of NeMo Relay.

import { choose, h, when } from '../../core/dom.js'
import { HooksService } from '../../gen/plugins_hooks.js'
import { act } from '../../link/act.js'
import { live } from '../../link/live.js'
import { did, partly } from '../../link/outcome.js'
import { tabs } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { button, note, outcome } from '../../ui/parts.js'
import { lesser } from '../more.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { folders } from './folders.js'
import { nemo } from './nemo.js'
import { titleOf } from './shared.js'
import { checkHooks, shell, testHook } from './shell.js'
import { webhooks } from './webhooks.js'

/** @typedef {import('./shared.js').Listing} Listing */

/** @param {import('../../shell/registry.js').Visit} visit */
export function hooksPage(visit) {
  const list = live(() => HooksService.Watch({}), { name: 'The hooks' }), tab = visit.param('tab', 'hooks')
  const now = () => /** @type {Listing} */ (list.value)
  const own = shell(visit, list), out = webhooks(visit, list)
  // Accepting approves everything that waits, so all of it is on the question, with what runs and where it lies.
  const accept = act('Approve all of them', () => HooksService.Accept({}), (a) => (a.unsaved ? partly(a.said, { detail: 'Some approvals could not be written down, so they hold until the server restarts.' }) : did(a.said)), {
    confirm: () => ({ title: 'Approve everything that waits?', text: 'Each of these runs on the server\'s computer with its permissions, without asking.', yes: 'Approve all of them', danger: true, body: () => h('div.w-awaits', () => (list.value ? [
      ...now().hooks.filter((x) => x.pending).map((x) => h('div.line', h('code', x.command), h('p.help', `A hook, ${titleOf(now(), x.event)}${x.tool ? `, for ${x.matcherWords}` : ''}`))),
      ...now().folders.filter((f) => f.pending || f.changed).map((f) => h('div.line', h('code', f.command), h('p.help', `The hook folder ${f.path}, ${f.events.map((e) => titleOf(now(), e)).join(', ')}`))),
    ] : null)) }) })
  return frame(visit, {
    actions: [when(() => tab.value === 'hooks' && !!list.value?.hooks.length, () => lesser([{ title: 'Test an event', run: () => testHook({ now, event: now().hooks[0]?.event ?? now().events[0] ?? '' }) }, { title: 'Check them all', key: 'c', run: () => checkHooks({ now }) }])),
      when(() => !!list.value && (tab.value === 'hooks' || tab.value === 'webhooks'), () => button({ title: 'Add', key: 'n', run: () => (tab.value === 'webhooks' ? out : own).edit(undefined) }, { kind: 'go', label: () => (tab.value === 'webhooks' ? 'Add a webhook' : 'Add a hook') }))],
    main: [
      when(() => list.value?.acceptAll, () => h('div.w-pagesaid', note('warn', 'Hooks are approved automatically, so a new or changed one runs without asking you.'))),
      when(() => (list.value?.pending ?? 0) > 0, () => h('div.w-pagesaid.row.apart', h('span', () => `${number(now().pending)} ${now().pending === 1 ? 'waits' : 'wait'} for your approval and ${now().pending === 1 ? 'does' : 'do'} not run.`), button({ title: 'Look at them and approve', run: () => { accept.run() } }, { small: true, action: accept }))),
      choose(() => !!accept.outcome.value, (is) => (is ? h('div.w-pagesaid', outcome(accept)) : null)),
      h('div.w-parts', tabs({ label: 'Parts of this page', value: tab, options: () => [
        { value: 'hooks', title: 'Hooks', count: () => list.value?.hooks.length || null, view: own.view },
        { value: 'folders', title: 'Hook folders', count: () => list.value?.folders.length || null, view: () => folders(visit, list) },
        { value: 'webhooks', title: 'Webhooks', count: () => list.value?.webhooks.length || null, view: out.view },
        { value: 'nemorelay', title: 'NeMo Relay', view: () => nemo() },
        settingsTab(visit),
      ] }))],
  })
}

/** What the words after /hooks and /nemorelay open. @param {string} argument @param {string} target @returns {{ item?: string, more?: Record<string, string> }} */
export function openHooks(argument, target) {
  if (target === 'nemorelay') return { more: { tab: 'nemorelay' } }
  const [verb = '', name = ''] = argument.trim().split(/\s+/).filter((w) => !w.startsWith('@'))
  if (verb === 'folder' || verb === 'folders') return { more: { tab: 'folders', folder: name } }
  if (verb === 'webhook' || verb === 'webhooks' || verb === 'add-webhook') return { more: { tab: 'webhooks' } }
  if (verb === 'auto-accept' || verb === 'auto_accept') return { more: { tab: 'settings' } }
  return {}
}
