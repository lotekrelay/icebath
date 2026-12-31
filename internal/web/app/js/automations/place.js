// The Automations place: everything the agent does without a person at the keyboard, and the record of what it did.

import { batchesPage } from './batches.js'
import { going } from './feed.js'
import { loopsPage } from './loops.js'
import { named } from './parts.js'
import { runsPage } from './runs.js'
import { schedulesPage } from './schedules.js'
import { webhooksPage } from './webhooks.js'

/** @type {import('../shell/registry.js').Place} */
export const automations = {
  id: 'automations', title: 'Automations', letter: 'a',
  count: going,
  pages: [
    {
      id: 'runs', title: 'Runs', aliases: ['history', 'deliveries', 'outbox', 'results', 'unattended', 'background work'], areas: ['runner'], services: ['icebath.runner.v1.RunnerService'],
      open: (argument) => ({ item: named(argument) }), count: going, view: runsPage,
    },
    {
      id: 'schedules', title: 'Schedules', aliases: ['cron', 'jobs', 'scheduled jobs', 'timer', 'reminders', 'inbox', 'templates'], targets: ['cron'], areas: ['cron', 'auxiliary.monitor'], services: ['icebath.plugins.cron.v1.CronService'],
      open: (argument) => (/^(inbox|suggestions?|blueprints?)\b/.test(argument) ? { more: { tab: argument.startsWith('inbox') ? 'inbox' : 'ideas' } } : { item: named(argument) }), view: schedulesPage,
    },
    { id: 'loops', title: 'Loops', aliases: ['loop', 'heartbeat', 'repeat'], targets: ['loop', 'heartbeat'], areas: ['loops'], services: ['icebath.plugins.loops.v1.LoopsService'], open: () => ({}), view: loopsPage },
    { id: 'webhooks', title: 'Webhooks', aliases: ['hooks from outside', 'github', 'events', 'listener'], areas: ['webhooks', 'webhook_listener'], services: ['icebath.plugins.webhooks.v1.WebhooksService'], open: (argument) => ({ item: named(argument) }), view: webhooksPage },
    {
      id: 'batches', title: 'Batches', aliases: ['batch', 'dataset', 'training data', 'trajectories', 'evaluation', 'fine-tuning'], targets: ['batch', 'trajectory'], areas: ['batch', 'trajectories', 'auxiliary.trajectory_summary'], services: ['icebath.plugins.batch.v1.BatchService', 'icebath.trajectories.v1.TrajectoriesService'],
      open: (argument, target) => (target === 'trajectory' ? { more: { tab: 'data' } } : { item: named(argument) }), view: batchesPage,
    },
  ],
}
