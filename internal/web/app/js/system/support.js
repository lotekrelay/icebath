// Share a report: what a person sends to support. Everything it holds is on the page before anything leaves, with the server's own notice about
// where it goes and for how long.

import { choose, each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { DebugService } from '../gen/debug.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { saveFile } from '../ui/download.js'
import { input, segments } from '../ui/fields.js'
import { bytes, moment, number } from '../ui/format.js'
import { button, code, copyButton, empty, note, outcome, show } from '../ui/parts.js'
import { block, check, ofProfile, reveal, sheet } from './common.js'

export function supportPart() {
  const kind = signal('summary'), lines = signal(''), alone = signal(false)
  const report = ofProfile(/** @type {import('../gen/debug.js').CollectResponse | null} */ (null))
  const links = ofProfile(/** @type {import('../gen/debug.js').Link[]} */ ([]))
  const pending = load(() => DebugService.Pending({}), { name: 'The reports that are online' })
  const usable = () => lines.value === '' || (/^\d+$/.test(lines.value) && Number(lines.value) >= 1 && Number(lines.value) <= 5000)
  const collect = act('Make the report', () => DebugService.Collect({ full: kind.peek() === 'full', alone: alone.peek(), lines: Number(lines.peek() || 0) }), (a) => { report.value = a; links.value = []; return did() })
  const share = act('Share the report', () => DebugService.Share({ token: report.peek()?.token ?? '' }), (a) => {
    links.value = a.links
    pending.reload()
    if (!a.links.length) return failed('Nothing was sent.', { detail: a.failures })
    return a.failures.length ? partly(`${number(a.links.length)} of the parts are online.`, { detail: a.failures }) : did('The report is online. Give the links to the person who asked for it.')
  }, { confirm: () => ({ title: 'Send this report?', text: report.peek()?.notice, yes: 'Send it', danger: true }) })
  const remove = act('Delete the report', (/** @type {string[]} */ addresses) => DebugService.Delete({ addresses }), (a) => {
    pending.reload()
    const bad = a.deleted.filter((d) => !d.done), gone = a.deleted.filter((d) => d.done).map((d) => d.address)
    links.value = links.peek().filter((l) => !gone.includes(l.address))
    return bad.length ? (gone.length ? partly : failed)(bad.map((d) => d.said).join('\n')) : did(a.deleted.map((d) => d.said).join('\n'))
  }, { confirm: (all) => ({ title: all.length === 1 ? 'Delete this paste?' : `Delete ${all.length} pastes?`, text: 'Whoever has the link can no longer read it.', yes: 'Delete', danger: true }) })
  const size = () => report.value?.parts.reduce((n, p) => n + new Blob([p.text]).size, 0) ?? 0
  const save = () => { const r = report.peek(); if (r) saveFile('icebath-report.txt', r.parts.map((p) => `==== ${p.title}\n\n${p.text}\n\n`), 'text/plain') }
  // What was collected is not what is chosen above it any more, so it goes with the choice.
  const anew = () => { report.value = null; collect.clear() }

  /** @param {{ readonly value: import('../gen/debug.js').Link, peek(): import('../gen/debug.js').Link }} l */
  const link = (l) => h('div.sys-line', h('span.k', () => l.value.title || 'Report'), h('div.v', h('a', { href: () => l.value.address, target: '_blank', rel: 'noopener noreferrer' }, () => l.value.address),
    h('p.help', () => [`On ${l.value.service}`, l.value.until ? `until ${moment(l.value.until)}` : 'for as long as the service keeps it', l.value.deletes ? 'and icebath deletes it then' : ''].filter(Boolean).join(', '), '.')),
  h('div.row', copyButton(() => l.value.address), button({ title: 'Delete', run: () => { remove.run([l.peek().address]) } }, { small: true, kind: 'no' })))

  return sheet(
    block('Make a report', null, h('div.pad.stack',
      h('div', segments({ label: 'What the report holds', value: kind, options: [{ value: 'summary', title: 'The public summary' }, { value: 'full', title: 'The full report' }], onpick: anew }),
        h('p.help', () => (kind.value === 'full' ? 'Settings, checks and the end of each log, with keys and passwords masked. Logs can hold names, paths and parts of what you wrote.' : 'Versions, names icebath ships, setting names and counts of errors. It holds no log line, no message and no value of a setting.'))),
      when(() => kind.value === 'full', () => [input({ label: 'Lines from the end of each log', value: lines, inputmode: 'numeric', placeholder: 'As the settings say', error: () => (usable() ? '' : 'Between 1 and 5000, or empty.') }), check('Leave the whole logs out', 'Only the main report then, with the ends of the logs in it.', alone)]),
      h('div.row', button({ title: 'Make it', key: 'm', run: () => { collect.run() } }, { kind: 'go', action: collect, disabled: () => !usable() }), h('span.help', 'Nothing leaves the server yet.')), outcome(collect))),
    choose(() => report.value, (r) => (r ? block(['What it holds, all of it ', h('span.muted', `${r.parts.length} ${r.parts.length === 1 ? 'part' : 'parts'}, ${bytes(size())}`)], [button({ title: 'Save as a file', run: save }, { small: true }), button({ title: 'Send it', key: 's', run: () => { share.run() } }, { small: true, action: share, disabled: () => links.value.length > 0 })],
      note(r.full ? 'warn' : '', h('span.pre', r.notice)), outcome(share), when(() => links.value.length > 0, () => h('div.sys-lines', each(links, (l) => l.address, link))),
      h('div.pad', r.parts.map((p, i) => h('details.sys-text', { open: i === 0 }, h('summary', p.title || 'Report', h('span.muted', ` ${bytes(new Blob([p.text]).size)}`)), code(reveal(p.text), { label: p.title || 'Report', class: 'sys-tall' }))))) : null)),
    block('Still online', when(() => (pending.value?.links.length ?? 0) > 1, () => button({ title: 'Delete them all', run: () => { remove.run(pending.peek()?.links.map((l) => l.address) ?? []) } }, { small: true, kind: 'no', action: remove })),
      outcome(remove), show(pending, (now) => when(() => now().links.length > 0, () => h('div.sys-lines', each(() => now().links, (l) => l.address, link)), () => empty('No report of yours is online', 'What you send shows here until it is deleted.')), { what: 'The reports that are online' })))
}
