// Temporary files: what the agent made on the way, what the next clean-up deletes, and what waits for the person's word.

import { h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { DiskCleanupService } from '../gen/plugins_diskcleanup.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did, failed, note as nothing, partly } from '../link/outcome.js'
import { openChat } from '../shell/nav.js'
import { form, input, search } from '../ui/fields.js'
import { bytes, moment, number } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { block, inRow, once, oneLine, sheet, since } from './common.js'
import { settingLink } from '../shell/nav.js'

/** @typedef {import('../gen/plugins_diskcleanup.js').Item} Item */
/** @typedef {import('../gen/plugins_diskcleanup.js').Run} Run */

export const cleanup = once(() => live(() => DiskCleanupService.Watch({}), { resting: true, name: 'The temporary files' }))
/** Files that wait for the person's word. */
export const storageCount = () => { const n = cleanup().value?.askCount ?? 0; return n ? { n, need: true } : null }

/** @type {Record<string, import('./common.js').Mark>} */
const marks = { auto: 'warn', ask: 'need', keep: 'ok', drop: 'off', gone: 'off' }

/** @param {Run | null} run @param {string} said */
const ran = (run, said) => {
  const words = said || run?.said || 'It is done.', detail = [...(run?.errors ?? []).map(oneLine), ...(run?.kept ?? []).map(oneLine)]
  return run?.errors.length ? (run.deleted ? partly : failed)(words, { detail }) : did(words, { detail })
}

export function filesPart() {
  const now = cleanup()
  const query = signal('')
  const items = computed(() => { const q = query.value.trim().toLowerCase(); return (now.value?.items ?? []).filter((i) => !q || `${i.shown} ${i.category} ${i.by} ${i.heading}`.toLowerCase().includes(q)) })
  const due = () => (now.peek()?.items ?? []).filter((i) => i.due === 'auto')
  const run = act('Clean up', () => DiskCleanupService.Run({}), (a) => ran(a.run, a.said), { confirm: () => ({ title: now.peek()?.question || 'Clean up now?', text: 'These are deleted, and nothing else:', yes: 'Delete them', danger: true,
    body: () => h('ul.sys-plain.sys-long', due().map((i) => h('li', h('code', oneLine(i.shown)), h('span.muted', i.about)))) }) })
  const remove = act('Delete the file', (/** @type {Item} */ i) => DiskCleanupService.Delete({ path: i.path }), (a) => ran(a.run, a.said), { confirm: (i) => ({ title: i.question || `Delete ${i.shown}?`, text: i.dir ? 'It is a folder, and everything in it goes with it.' : 'It cannot be brought back.', yes: 'Delete', danger: true }) })
  const forget = act('Leave the file alone', (/** @type {Item} */ i) => DiskCleanupService.Forget({ path: i.path }), (a) => (a.removed ? did(a.said) : nothing(a.said)))
  const add = () => dialog('Watch a file or a folder', (close) => {
    const path = signal(''), kind = signal('')
    const track = act('Watch it', () => DiskCleanupService.Track({ path: path.peek().trim(), category: kind.peek().trim() }), (a) => (a.tracked || a.already ? did(a.said) : failed(a.said || a.why, { field: 'path' })))
    return h('div.confirm', h('p.help', 'icebath deletes it when it is due, by the rules of its kind. It only takes paths in the folders the settings name.'), form({ action: track, submit: 'Watch it', cancel: close, ready: () => !!path.value.trim(), run: async () => { if ((await track.run()).tone !== 'bad') close() } },
      input({ label: 'Path on the server\'s computer', value: path, focus: true, placeholder: '~/scratch/out.json', error: () => (track.outcome.value?.field === 'path' ? track.outcome.value.said : '') }),
      input({ label: 'Kind', value: kind, help: () => { const known = [...new Set((now.value?.categories ?? []).map((c) => c.category))]; return `Leave it empty and icebath works it out.${known.length ? ` In use: ${known.join(', ')}.` : ''}` } })))
  })
  const commands = (/** @type {Item} */ i) => [
    { title: 'Delete it', key: 'Delete', danger: true, when: () => i.deletable, run: () => { remove.run(i) } },
    { title: 'Leave it alone', key: 'f', run: () => { forget.run(i) } },
    { title: 'Open the conversation', key: 'o', when: () => !!i.session, run: () => { openChat({ session: i.session }) } },
  ]
  return sheet(show(now, (s) => [
    block('Temporary files of the agent', [button({ title: 'Watch a file', key: 'n', run: add }, { small: true }), button({ title: 'Clean up now', key: 'u', run: () => { run.run() } }, { small: true, kind: 'no', action: run, disabled: () => !s().autoCount, label: () => (s().autoCount ? `Delete ${number(s().autoCount)}, ${bytes(s().autoSize)}` : 'Nothing is due') })],
      h('p.prose.pad', () => s().said),
      when(() => !s().enabled && !!settingLink('disk_cleanup.enabled'), () => note('', 'New files are not noted while this is off. ', h('a', { href: settingLink('disk_cleanup.enabled') }, 'Turn it on in the settings'))),
      outcome(run), outcome(remove), outcome(forget),
      facts([['Noted', () => bytes(s().size)], ['Due now', () => (s().autoCount ? `${number(s().autoCount)}, ${bytes(s().autoSize)}` : 'nothing')], ['Waits for you', () => (s().askCount ? `${number(s().askCount)}, ${bytes(s().askSize)}` : 'nothing')], ['The next clean-up', () => (s().running ? st('run', 'runs now') : s().dueNow ? 'within a minute' : s().next ? moment(s().next) : 'when you ask')], ['Freed so far', () => `${bytes(s().freed)} in ${number(s().deleted)} ${s().deleted === 1 ? 'file' : 'files'}`]]),
      when(() => !!s().last, () => h('p.help.pad', 'The last one was ', since(() => s().last?.at), '. ', () => s().last?.said))),
    h('div.set-h.flat', search({ value: query, label: 'Filter the files' })),
    table({ label: 'Temporary files', items: () => items.value, key: (i) => i.path, group: (i) => i.heading, commands, columns: [
      { title: 'File', class: 'name', cell: (i) => [h('span.sys-path', { title: untrackPath(i) }, () => oneLine(i().shown)), when(() => !!i().note || !!i().why, () => h('p.help', () => i().note || i().why))] },
      { title: 'Kind', cell: (i) => st(() => marks[i().due] ?? 'off', () => i().category) }, { title: 'Size and age', wide: true, cell: (i) => () => i().about }, { title: 'Made by', wide: true, cell: (i) => () => i().by },
      { title: '', right: true, cell: (i) => h('div.row.sys-end', when(() => !!i().session, () => inRow(button({ title: 'Conversation', key: 'o', run: () => { openChat({ session: i().session }) } }, { small: true, kind: 'ghost', register: false }))), inRow(button({ title: 'Leave it alone', key: 'f', run: () => { forget.run(i()) } }, { small: true, kind: 'ghost', register: false })), when(() => i().deletable, () => inRow(button({ title: 'Delete', key: 'Delete', run: () => { remove.run(i()) } }, { small: true, kind: 'no', register: false })))) }],
    empty: () => (query.value ? empty('No file has these words', null, button({ title: 'Show all of them', run: () => { query.value = '' } })) : empty('No temporary file is noted', 'Files the agent makes on the way show here with when they go. You can add one yourself.', button({ title: 'Watch a file', run: add }))) }),
  ], { what: 'The temporary files' }))
}
/** @param {() => Item} i */
const untrackPath = (i) => () => i().path
