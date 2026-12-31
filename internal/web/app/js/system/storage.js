// Storage: what takes the space, kind by kind, and what can go. Every clean-up says what it removes before it removes it.

import { h, when } from '../core/dom.js'
import { address } from '../core/router.js'
import { BackupService } from '../gen/backup.js'
import { DiagnosticsService } from '../gen/diagnostics.js'
import { LogsService } from '../gen/logs.js'
import { PackageService } from '../gen/packages.js'
import { SessionService } from '../gen/sessions.js'
import { StatusService } from '../gen/status.js'
import { load } from '../link/load.js'
import { settingsForm } from '../settingsform/form.js'
import { bytes, number } from '../ui/format.js'
import { meter, note, st } from '../ui/parts.js'
import { adoptPart } from './adopt.js'
import { bars, block, frame, sheet, views } from './common.js'
import { exportsPart } from './exports.js'
import { cleanup, filesPart } from './files.js'
import { prunePart } from './prune.js'
import { promptPart } from './prompt.js'
import { upkeepPart } from './upkeep.js'

/** The clean-up of the temporary files, and of what the rest of the sessions settings has, which is about conversations, the ones about the store itself. */
export const STORAGE = ['disk_cleanup', 'sessions.sqlite', ...['auto_prune', 'retention_days', 'auto_prune_ask_after', 'min_interval_hours', 'vacuum_after_prune', 'min_vacuum_interval_days', 'store', 'max_export_messages'].map((k) => `sessions.${k}`)]
const MB = 1024 * 1024
/** @type {Record<string, import('./common.js').Mark>} */
const pressures = { ok: 'ok', elevated: 'warn', critical: 'fail' }

/** @param {import('../shell/registry.js').Visit} visit */
export const storagePage = (visit) => frame({
  title: 'Storage',
  main: views('Storage', visit, () => [
    { value: 'space', title: 'What takes space', view: () => spacePart(visit) },
    { value: 'files', title: 'Temporary files', count: () => cleanup().value?.askCount || null, view: filesPart },
    { value: 'prune', title: 'Delete conversations', view: prunePart },
    { value: 'exports', title: 'Exports', view: exportsPart },
    { value: 'import', title: 'Import', view: adoptPart },
    { value: 'upkeep', title: 'Upkeep', view: () => upkeepPart(visit) },
    { value: 'prompt', title: 'Prompt', view: promptPart },
    { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
  ]),
})

/** Where a slash command of the server leads. @param {string} argument @param {string} target */
export function openStorage(argument, target) {
  if (target === 'autoprune') return { more: { tab: 'prune' } }
  if (target.replace('_', '-') === 'disk-cleanup') return { more: { tab: 'files' } }
  return { more: { tab: /** @type {Record<string, string>} */ ({ delete: 'prune', export: 'exports', restore: 'exports', import: 'import', refresh: 'prompt', prompts: 'prompt', optimize: 'upkeep', repair: 'upkeep' })[argument.split(' ')[0]] ?? '' } }
}

/** @param {import('../shell/registry.js').Visit} visit */
function spacePart(visit) {
  const talks = load(() => SessionService.Stats({}), { name: 'The store of conversations', topics: ['sessions'] })
  const health = load(() => StatusService.Health({}), { every: 15_000, name: 'The disk' })
  const archives = load(() => BackupService.Archives({}), { name: 'The backups' }), snapshots = load(() => BackupService.Snapshots({}), { name: 'The snapshots' })
  const logs = load(() => LogsService.Files({}), { name: 'The logs' }), kept = load(() => PackageService.List({}), { name: 'The programs' }), dumps = load(() => DiagnosticsService.Dumps({}), { name: 'The memory dumps' })
  const files = cleanup()
  const sum = (/** @type {number[]} */ all) => all.reduce((a, b) => a + b, 0)
  /** @type {{ key: string, title: string, href: () => string, of: import('../link/load.js').Source<any>, size: () => number, about: () => string }[]} */
  const kinds = [
    { key: 'talks', title: 'Conversations', href: () => visit.link('', { tab: 'prune' }), of: talks, size: () => talks.value?.bytes ?? 0, about: () => `${number(talks.value?.sessions ?? 0)} of this profile, and those of every other` },
    { key: 'files', title: 'Temporary files', href: () => visit.link('', { tab: 'files' }), of: files, size: () => files.value?.size ?? 0, about: () => (files.value?.autoCount ? `${bytes(files.value.autoSize)} can go now` : files.value?.askCount ? `${number(files.value.askCount)} wait for you` : 'nothing is due') },
    { key: 'archives', title: 'Backups', href: () => address('backups'), of: archives, size: () => sum((archives.value?.archives ?? []).map((a) => a.size)), about: () => `${number(archives.value?.archives.length ?? 0)} archives` },
    { key: 'snapshots', title: 'Snapshots', href: () => address('backups', '', { tab: 'snapshots' }), of: snapshots, size: () => sum((snapshots.value?.snapshots ?? []).map((s) => s.bytes)), about: () => `${number(snapshots.value?.snapshots.length ?? 0)} kept, unchanged files counted in each` },
    { key: 'logs', title: 'Logs', href: () => address('logs'), of: logs, size: () => sum((logs.value?.files ?? []).map((f) => f.size)), about: () => 'without the older files they were cut into' },
    { key: 'kept', title: 'Files of features', href: () => address('programs'), of: kept, size: () => sum((kept.value?.programs ?? []).map((p) => p.size)), about: () => 'what features download for themselves, without programs' },
    { key: 'dumps', title: 'Memory dumps', href: () => address('health', '', { tab: 'process' }), of: dumps, size: () => sum((dumps.value?.dumps ?? []).map((d) => d.size)), about: () => `${number(dumps.value?.dumps.length ?? 0)} files for a developer` },
  ]
  const rows = () => kinds.filter((k) => k.of.value !== undefined).map((k) => ({ key: k.title, name: k.title, href: k.href(), size: k.size(), shown: bytes(k.size()), about: k.about() })).sort((a, b) => b.size - a.size)
  const missing = () => kinds.filter((k) => k.of.value === undefined && (k.of.state === 'broken' || k.of.state === 'ended'))
  const disk = () => health.value?.disk
  return sheet(
    block('The disk with the settings folder', null, h('div.sys-disk',
      when(() => !!disk()?.totalMb, () => [h('div.sys-big', h('div', h('b.num', () => bytes((disk()?.freeMb ?? 0) * MB)), h('span.help', () => `free of ${bytes((disk()?.totalMb ?? 0) * MB)}`)), st(() => pressures[disk()?.pressure ?? ''] ?? 'off', () => ({ ok: 'enough room', elevated: 'getting full', critical: 'nearly full' })[disk()?.pressure ?? ''] ?? 'not known')),
        meter(() => [(disk()?.usedPercent ?? 0) / 100], () => `${number(disk()?.usedPercent ?? 0, { maximumFractionDigits: 0 })}% of the disk is used`, { warn: () => ['elevated', 'critical'].includes(disk()?.pressure ?? '') })],
      () => h('p.help', () => (health.error ? health.error.message : health.value ? 'This system does not tell how full the disk is.' : 'Reading'))))),
    block(['What icebath keeps ', h('span.muted', () => bytes(sum(rows().map((r) => r.size))))], null, bars(rows), when(() => kinds.some((k) => k.of.state === 'loading'), () => h('p.pad', st('run', 'Measuring'))),
      () => missing().map((k) => note('', h('b', `${k.title}: `), k.of.error?.message ?? 'It could not be read.'))))
}
