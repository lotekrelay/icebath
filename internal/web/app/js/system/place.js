// The System place: whether the server and this installation are well, what runs, what takes space, how clients reach it, and how it is kept.

import { BACKUPS, backupsPage, openBackups } from './backups.js'
import { CONNECTION, connectionPage, openConnection } from './connection.js'
import { HEALTH, healthCount, healthPage } from './health.js'
import { LOGS, logsPage } from './logs.js'
import { PROGRAMS, programsPage } from './programs.js'
import { servicesCount, servicesPage } from './services.js'
import { STORAGE, openStorage, storagePage } from './storage.js'
import { storageCount } from './files.js'
import { UPDATES, updatesCount, updatesPage } from './updates.js'

/** @type {import('../shell/registry.js').Place} */
export const system = {
  id: 'system', title: 'System', letter: 's',
  // What needs the person on any page of the place shows beside its name.
  count: () => { const n = (healthCount()?.n ?? 0) + (servicesCount()?.n ?? 0) + (storageCount()?.n ?? 0); return n ? { n, need: true } : null },
  pages: [
    { id: 'health', title: 'Health', aliases: ['doctor', 'status', 'diagnostics', 'checks', 'problems', 'support report', 'memory', 'cpu'], targets: ['doctor', 'system', 'debug'], areas: HEALTH,
      services: ['icebath.doctor.v1.DoctorService', 'icebath.status.v1.StatusService', 'icebath.debug.v1.DebugService', 'icebath.diagnostics.v1.DiagnosticsService'],
      open: (argument, target) => ({ more: { tab: target === 'debug' || /^(share|delete)/.test(argument) ? 'support' : target === 'system' ? 'report' : '' } }), count: healthCount, view: healthPage },
    { id: 'logs', title: 'Logs', aliases: ['errors', 'records', 'telemetry', 'metrics', 'opentelemetry', 'prometheus', 'export'], targets: ['monitoring', 'langfuse'], areas: LOGS, services: ['icebath.logs.v1.LogsService', 'icebath.monitoring.v1.MonitoringService'],
      open: (argument, target) => (target === 'logs' ? { item: argument.split(' ')[0].startsWith('-') ? '' : argument.split(' ')[0] } : { more: { tab: 'telemetry' } }), view: logsPage },
    { id: 'services', title: 'Services', aliases: ['processes', 'background', 'jobs', 'downloads', 'running', 'stop'], services: ['icebath.terminal.v1.ProcessService'], count: servicesCount, view: servicesPage },
    { id: 'storage', title: 'Storage', aliases: ['space', 'sessions', 'prune', 'clean up', 'temporary files', 'export', 'database', 'prompt size'], targets: ['autoprune', 'disk-cleanup'], areas: STORAGE, services: ['icebath.plugins.diskcleanup.v1.DiskCleanupService', 'icebath.prompt.v1.PromptService'], open: openStorage, count: storageCount, view: storagePage },
    { id: 'connection', title: 'Connection', aliases: ['remote', 'share link', 'web client', 'browser', 'daemon', 'background service', 'path', 'device'], targets: ['server', 'service', 'path', 'webapp'], areas: CONNECTION,
      services: ['icebath.server.v1.ServerService', 'icebath.remote.v1.RemoteService', 'icebath.install.v1.DaemonService', 'icebath.shellpath.v1.ShellPathService', 'icebath.webapp.v1.WebappService'], open: openConnection, view: connectionPage },
    { id: 'programs', title: 'Programs', aliases: ['packages', 'install', 'dependencies', 'python packages'], areas: PROGRAMS, services: ['icebath.packages.v1.PackageService'],
      open: (argument) => { const [verb, name] = argument.split(' '); return verb === 'updates' || (verb === 'update' && !name) ? { more: { tab: 'updates' } } : verb === 'verify' ? { more: { tab: 'verify' } } : verb === 'history' ? { more: { tab: 'history' } } : { item: name ?? '' } }, view: programsPage },
    { id: 'updates', title: 'Updates', aliases: ['upgrade', 'version', 'channel', 'release notes', 'restart', 'uninstall', 'remove icebath'], targets: ['update', 'uninstall'], areas: UPDATES, services: ['icebath.update.v1.UpdateService', 'icebath.uninstall.v1.UninstallService'],
      open: (argument, target) => { const [verb, id] = argument.split(' '); return { more: /** @type {Record<string, string>} */ (target === 'uninstall' ? { remove: 'plan' } : verb === 'show' ? { tab: 'history', update: id ?? '' } : verb === 'history' ? { tab: 'history' } : verb === 'fleet' || verb === 'restart' ? { tab: 'servers' } : {}) } }, count: updatesCount, view: updatesPage },
    { id: 'backups', title: 'Backups', aliases: ['archive', 'restore', 'snapshots', 'databases', 'import', 'claude code', 'codex'], targets: ['backup', 'snapshot', 'migrate'], areas: BACKUPS, services: ['icebath.backup.v1.BackupService', 'icebath.migrate.v1.MigrateService'], open: openBackups, view: backupsPage },
  ],
}
