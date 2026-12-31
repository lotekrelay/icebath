// The Safety place: what the agent may do without asking, and the emergency stop on every page of it.

import { waiting } from '../link/queue.js'
import { openPage } from '../shell/nav.js'
import { button } from '../ui/parts.js'
import { h } from '../core/dom.js'
import { APPROVALS, approvalsPage } from './approvals.js'
import { EGRESS, egressPage } from './egress.js'
import { SANDBOX, sandboxPage } from './sandbox.js'
import { SECRETS, secretsPage } from './secrets.js'
import { SECURITY, securityPage } from './security.js'
import { stopCommand } from './stop.js'

/** An editor of a setting that has its own part of a page. @param {string} about @param {string} title @param {string} page @param {(key: string) => { item?: string, more?: Record<string, string> }} to */
const leads = (about, title, page, to) => (/** @type {import('../settingsform/editors.js').Use} */ use) => h('div.row', h('span.help', about), button({ title, run: () => { const { item, more } = to(use.setting().key); openPage(page, item, more) } }, { small: true }))

/** @type {import('../shell/registry.js').Place} */
export const safety = {
  id: 'safety', title: 'Safety', letter: 'y',
  count: () => { const n = waiting.value.length; return n ? { n, need: true } : null },
  commands: () => [stopCommand],
  editors: {
    approvals: leads('What runs without asking has its own list.', 'Open the rules', 'approvals', () => ({ more: { tab: 'rules' } })),
    secrets: leads('This is set up with the store it belongs to.', 'Open the stores', 'secrets', (key) => ({ item: key.split('.').length > 2 ? key.split('.')[1] : '' })),
    security: leads('Dismissed findings are in the list of the check.', 'Open the findings', 'security', () => ({})),
  },
  pages: [
    {
      id: 'approvals', title: 'Approvals', aliases: ['permissions', 'allowlist', 'blocklist', 'yolo', 'emergency stop', 'pause', 'resume'], targets: ['approvals', 'pause'],
      areas: APPROVALS, services: ['icebath.approvals.v1.ApprovalsService', 'icebath.pause.v1.PauseService'],
      open: (argument) => ({ more: { tab: /** @type {Record<string, string>} */ ({ list: 'rules', kinds: 'rules', suggest: 'rules', test: 'rules', mode: 'modes' })[argument.split(' ')[0]] ?? '' } }),
      count: () => { const n = waiting.value.length; return n ? { n, need: true } : null },
      view: approvalsPage,
    },
    {
      id: 'sandbox', title: 'Where commands run', aliases: ['terminal', 'docker', 'ssh', 'container', 'isolation', 'backend'], areas: [...SANDBOX, 'tools.terminal'], services: ['icebath.terminal.v1.BackendService'],
      open: (argument) => ({ item: argument.split(' ').pop() }), view: sandboxPage,
    },
    {
      id: 'security', title: 'Security check', aliases: ['audit', 'vulnerabilities', 'findings', 'malware', 'code warnings', 'dangerous code'], targets: ['security-guidance'], areas: SECURITY,
      services: ['icebath.security.v1.SecurityService', 'icebath.plugins.securityguidance.v1.SecurityGuidanceService'],
      open: (_, target) => ({ more: { tab: target.replace('_', '-') === 'security-guidance' ? 'warnings' : '' } }), view: securityPage,
    },
    { id: 'egress', title: 'Key proxy', aliases: ['iron-proxy', 'hide keys', 'firewall'], areas: EGRESS, services: ['icebath.plugins.egress.v1.EgressService'], open: () => ({}), view: egressPage },
    {
      id: 'secrets', title: 'API key sources', aliases: ['secret stores', 'bitwarden', '1password', 'tokens', 'environment'], areas: SECRETS, services: ['icebath.secrets.v1.SecretService'],
      // The argument is that of the slash command: a store, or a verb and then the store.
      open: (argument) => { const words = argument.split(' '); return { item: ['on', 'off', 'status', 'sync', 'set', 'rename', 'order'].includes(words[0]) ? words[1] ?? '' : words[0] } }, view: secretsPage,
    },
  ],
}
