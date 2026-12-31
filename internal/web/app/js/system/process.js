// The server process: how it does right now, and what a developer needs to see where its memory and its processor time go.

import { each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { DiagnosticsService, Trigger } from '../gen/diagnostics.js'
import { StatusService } from '../gen/status.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { form, input } from '../ui/fields.js'
import { bytes, moment, number, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, code, empty, facts, meter, note, outcome, show, st } from '../ui/parts.js'
import { block, sheet, since, terminalWay } from './common.js'

/** @typedef {import('./common.js').Mark} Mark */

const MB = 1024 * 1024
/** @type {Record<string, Mark>} */
const pressures = { ok: 'ok', elevated: 'warn', critical: 'fail', unknown: 'off' }
/** @type {Record<string, Mark>} */
const states = { connected: 'ok', connecting: 'run', retrying: 'warn', fatal: 'fail', paused: 'off', disabled: 'off', unknown: 'off', running: 'ok', starting: 'run', draining: 'warn', ok: 'ok' }
/** @param {string} code */
const plain = (code) => code.replace(/_/g, ' ')
/** @type {Record<string, string>} */
const triggers = { [Trigger.MANUAL]: 'Asked for', [Trigger.HIGH]: 'Memory was high', [Trigger.LAST]: 'Just before the server stopped itself', [Trigger.UNSPECIFIED]: 'Not said' }

export function processPart() {
  const health = load(() => StatusService.Health({}), { every: 5000, name: 'The health of the server process' })
  const dumps = load(() => DiagnosticsService.Dumps({}), { name: 'The memory dumps' })
  const dump = act('Write a memory dump', () => DiagnosticsService.HeapDump({}), (a) => { dumps.reload(); return did(a.dump ? `A dump of ${bytes(a.dump.size)} is in ${dumps.peek()?.folder ?? 'the dump folder'}.` : 'The dump is written.') })
  const seconds = signal('30')
  /** @type {import('../core/signal.js').Signal<import('../gen/diagnostics.js').CpuProfileResponse | null>} */
  const profile = signal(/** @type {any} */ (null))
  const record = act('Record the processor use', () => DiagnosticsService.CpuProfile({ duration: Math.round(Number(seconds.peek()) * 1000) }), (a) => { profile.value = a; return did(`${a.continuous ? 'The profile that runs all the time was summarized' : `Recorded for ${span(a.recorded ?? 0)}`}. The profile is in ${a.path}.`) })
  const usable = () => Number(seconds.value) > 0 && Number(seconds.value) <= 600
  return sheet(
    show(health, (now) => {
      const memory = () => now().memory, disk = () => now().disk
      return [
        block('Right now', null, facts([
          ['State', st(() => states[now().state] ?? 'on', () => now().state)], ['Version', () => now().version || 'development build'],
          ['Started', since(() => here.hello.value?.health?.since, 'It listens on no address')],
          ['The run before ended', () => (now().exitReason ? plain(now().exitReason) : 'cleanly')],
        ]),
        when(() => !!memory()?.lastBootUnclean, () => note('warn', () => ended(memory()))),
        h('div.sys-gauges',
          gauge('Memory of the computer', () => memory()?.pressure ?? 'unknown', () => { const m = memory(); return m?.systemTotalMb && m.systemAvailableMb !== null ? [1 - m.systemAvailableMb / m.systemTotalMb] : null },
            () => { const m = memory(); return m?.systemTotalMb ? `${bytes((m.systemAvailableMb ?? 0) * MB)} free of ${bytes(m.systemTotalMb * MB)}` : 'This system does not tell' }, () => { const m = memory(); return [m?.residentMb ? `The server uses ${bytes(m.residentMb * MB)}` : '', m?.swapUsedMb ? `${bytes(m.swapUsedMb * MB)} in swap` : ''].filter(Boolean).join(', ') }),
          gauge('Disk with the settings folder', () => disk()?.pressure ?? 'unknown', () => { const p = disk()?.usedPercent; return p === null || p === undefined ? null : [p / 100] },
            () => { const d = disk(); return d?.totalMb ? `${bytes((d.freeMb ?? 0) * MB)} free of ${bytes(d.totalMb * MB)}` : 'This system does not tell' }, () => ''),
          stall('Waiting for memory', () => memory()?.memoryStall ?? null), stall('Waiting for the disk', () => memory()?.ioStall ?? null))),
        when(() => now().platforms.length > 0, () => block('Chat apps', null, h('div.sys-lines', each(() => now().platforms, (p) => p.key, platform)))),
        when(() => !!now().report?.enabled, () => block('Reports to the host of this server', null, facts([
          ['Sent by', () => (now().report?.sender ? 'this process' : 'another process')], ['The last one', () => plain(now().report?.outcome || 'none yet')], ['At', since(() => now().report?.lastAt, 'not yet')], ['The next one', since(() => now().report?.nextAt, 'none is due')], ['Every', () => span(now().report?.interval ?? 0)]]),
        when(() => !!now().report?.note, () => h('p.help.pad', () => now().report?.note)))),
      ]
    }, { what: 'The health of the server process' }),
    block('Memory dumps', button({ title: 'Write a dump', key: 'm', run: () => { dump.run() } }, { small: true, action: dump, disabled: () => dumps.error?.code === 'permission_denied' }),
      h('p.help.pad', 'A dump says what holds the memory of the server. It is a file for a developer, and it can hold parts of your conversations.'),
      outcome(dump), terminalWay([dumps, dump, record]),
      show(dumps, (now) => when(() => now().dumps.length > 0, () => [h('p.help.pad', 'They are in ', h('code', () => now().folder), '.'), table({
        label: 'Memory dumps', items: () => now().dumps, key: (d) => `${d.facts} ${d.profile}`, columns: [
          { title: 'Written', cell: (d) => () => moment(d().at) }, { title: 'Why', cell: (d) => () => triggers[d().trigger] }, { title: 'Size', right: true, cell: (d) => () => bytes(d().size) },
          { title: 'Process', right: true, wide: true, cell: (d) => () => String(d().pid) }, { title: 'File', class: 'desc', cell: (d) => () => d().profile || d().facts }] })], () => empty('No memory dump yet', 'The server writes one by itself when its memory runs high.')), { what: 'The memory dumps' })),
    block('Processor time', null, h('p.help.pad', 'Records which functions of the server keep the processor busy. The server works on meanwhile.'),
      h('div.pad.narrow', form({ action: record, submit: 'Record', run: () => record.run(), ready: usable }, input({ label: 'Seconds to record', value: seconds, inputmode: 'numeric', error: () => (usable() ? '' : 'Between 1 and 600 seconds.') }))),
      when(() => !!profile.value, () => [
        facts([['Recorded', () => span(profile.value?.recorded ?? 0)], ['Processor time', () => span(profile.value?.sampled ?? 0)], ['File', h('code', () => profile.value?.path ?? '')]]),
        when(() => !!profile.value?.functions.length, () => table({ label: 'The busiest functions', items: () => profile.value?.functions ?? [], key: (f) => `${f.name} ${f.place}`, columns: [
          { title: 'Function', class: 'name', cell: (f) => () => f().name }, { title: 'Itself', right: true, cell: (f) => () => span(f().flat ?? 0) }, { title: 'With what it called', right: true, cell: (f) => () => span(f().cumulative ?? 0) }, { title: 'Where', class: 'desc', wide: true, cell: (f) => () => f().place }] }), () => h('p.help.pad', 'The server used too little processor time to say which function took it.')),
        h('details.pad', h('summary', 'The summary as text'), () => code(profile.value?.text ?? '', { label: 'The summary as text' }))])))
}

/** One chat app and how its connection stands. @param {{ readonly value: import('../gen/status.js').PlatformHealth }} p */
const platform = (p) => h('div.sys-line', h('span.k', () => p.value.key), h('div.v', st(() => (p.value.needsAttention ? 'need' : states[p.value.state] ?? 'off'), () => p.value.state),
  when(() => !!p.value.errorMessage || !!p.value.errorCode, () => h('p.help', () => p.value.errorMessage || plain(p.value.errorCode))),
  when(() => !!p.value.retryingSince, () => h('p.help', 'Trying again since ', since(() => p.value.retryingSince)))))

/** How the server before this one ended. @param {import('../gen/status.js').MemoryHealth | null} m */
const ended = (m) => (m?.lastBootOomKill ? 'The system stopped the server before this one because memory ran out.' : m?.lastBootSuspectedOom ? 'The server before this one probably ran out of memory.'
  : m?.lastBootWatchdogExit ? 'The server before this one stopped itself because it no longer answered.' : 'The server before this one did not end cleanly.') + (m?.lastBootMemoryStarved ? ' Memory was short at the time.' : '')

/** @param {string} title @param {() => string} pressure @param {() => number[] | null} parts @param {() => string} shown @param {() => string} about */
const gauge = (title, pressure, parts, shown, about) => h('div', h('div.row.apart', h('b', title), st(() => pressures[pressure()] ?? 'off', () => ({ ok: 'enough', unknown: 'not known' })[pressure()] ?? pressure())),
  when(() => parts() !== null, () => meter(() => parts() ?? [0], () => `${title}: ${shown()}`, { warn: () => ['elevated', 'critical'].includes(pressure()) })), h('p.num', shown), h('p.help', about))

/** @param {string} title @param {() => import('../gen/status.js').PressureStall | null} of */
const stall = (title, of) => when(() => !!of(), () => h('div', h('div.row.apart', h('b', title), h('span.muted.num', () => `${number(of()?.someAvg10 ?? 0, { maximumFractionDigits: 1 })}%`)), meter(() => [(of()?.someAvg10 ?? 0) / 100], () => `${title}: ${of()?.someAvg10 ?? 0}% of the last 10 seconds`),
  h('p.help', () => `Part of the last 10 seconds in which something waited. Over a minute it was ${number(of()?.someAvg60 ?? 0, { maximumFractionDigits: 1 })}%.`)))
