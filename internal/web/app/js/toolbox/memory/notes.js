// The notes the agent carries into every conversation: each file with what fills it, and every entry to add, correct and take away.

import { choose, h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { signal } from '../../core/signal.js'
import { MemoryService } from '../../gen/memory.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did } from '../../link/outcome.js'
import { area, form } from '../../ui/fields.js'
import { bytes, moment, number } from '../../ui/format.js'
import { browse, table } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, meter, note, outcome, show, st } from '../../ui/parts.js'
import { inRow } from '../onto.js'
import { tied } from '../tied.js'

/** @typedef {import('../../gen/memory.js').Target} Target */
/** @typedef {import('../../link/load.js').Source<import('../../gen/memory.js').StateResponse>} Source */

/** How long a text is the way the server counts it, in characters. @param {string} text */
const lengthOf = (text) => [...text].length
/** @param {Target} t */
const full = (t) => (t.limit > 0 ? t.used / t.limit : 0)
/** @param {Target} t @returns {[import('../../ui/parts.js').Mark, string]} */
const standing = (t) => (!t.enabled ? ['off', 'off'] : full(t) >= 1 ? ['fail', 'full'] : full(t) > 0.85 ? ['warn', 'almost full'] : ['ok', 'on'])
/** When an entry was written, empty when nobody recorded it. @param {Date | null | undefined} at */
const writtenAt = (at) => (at && at.getTime() > 0 ? moment(at) : '')

/** @param {import('../../shell/registry.js').Visit} visit @param {Source} state */
export function notes(visit, state) {
  const remove = act('Forget it', (/** @type {Target} */ t, /** @type {string} */ entry) => MemoryService.Remove({ target: t.name, entry }), (a) => { state.reload(); return did(a.message) }, {
    confirm: (/** @type {Target} */ t, /** @type {string} */ entry) => ({ title: 'Forget this?', text: entry, yes: 'Forget it', danger: true }) })
  const went = tied([[remove, (t) => t.name]])
  return show(state, (now) => h('div.w-fill',
    when(() => !now().tool, () => h('div.pad', note('warn', 'The agent has no memory tool in this profile, so it writes nothing down by itself. ', h('a', { href: address('tools') }, 'Go to its tools')))),
    browse({
      label: 'Notes', items: () => now().targets, key: (t) => t.name, chosen: visit.item, focus: true,
      commands: (t) => [{ title: 'Add an entry', key: 'n', run: () => write({ target: t, state }) }],
      row: (t) => [h('b.clip', () => t().title), st(() => standing(t())[0], () => standing(t())[1]), h('span.muted.clip', () => `${number(t().entries.length)} ${t().entries.length === 1 ? 'entry' : 'entries'}`)],
      detail: (t) => [
        h('div.dh', h('div.row.apart', h('div.row', h('h2', () => t().title), st(() => standing(t())[0], () => standing(t())[1])),
          h('div.row', button({ title: 'Erase', run: () => erase({ state, target: t() }) }, { kind: 'no' }), button({ title: 'Add an entry', key: 'n', run: () => write({ target: t(), state }) }, { kind: 'go', register: false }))), h('p.help', () => t().about)),
        went.shown(t().name),
        () => facts([['Filled', h('span.row', `${number(t().used)} of ${number(t().limit)} characters`, h('span.w-weight', meter(() => [full(t())], () => `${number(t().used)} of ${number(t().limit)} characters`, { small: true, warn: () => full(t()) > 0.85 })))], ['Kept in', t().path]]),
        when(() => !t().enabled, () => h('div.pad', note('', 'This file is turned off, so the agent neither reads nor writes it. ', h('a', { href: address('memory', '', { tab: 'settings' }) }, 'Go to its settings')))),
        when(() => t().enabled && full(t()) > 0.85, () => h('div.pad', note('warn', 'There is little room left. Correct or forget what is no longer true, or the agent cannot write down what it learns.'))),
        h('div.scroll', table({
          label: `Entries of ${t().title}`, items: () => t().entries.map((text, i) => ({ text, i, at: t().written[i] })), key: (e) => `${e.i} ${e.text}`,
          open: (e) => write({ target: t(), entry: e.text, state }),
          commands: (e) => [{ title: 'Correct this entry', key: 'e', run: () => write({ target: t(), entry: e.text, state }) }, { title: 'Forget this entry', key: 'Delete', danger: true, run: () => { remove.run(t(), e.text) } }],
          columns: [
            { title: 'What it says', class: 'desc', cell: (e) => h('div.w-entrytext', () => e().text) },
            { title: 'Characters', right: true, wide: true, cell: (e) => () => number(lengthOf(e().text)) },
            { title: 'Written', wide: true, cell: (e) => () => writtenAt(e().at) },
            { title: '', right: true, cell: (e) => h('span.row.w-ends', inRow(button({ title: 'Correct', run: () => write({ target: t(), entry: e().text, state }) }, { small: true, kind: 'ghost' })), inRow(button({ title: 'Forget', run: () => { remove.run(t(), e().text) } }, { small: true, kind: 'no' }))) },
          ],
          empty: () => empty('Nothing is written down', 'The agent adds what it learns, and you can add what it should always know.', button({ title: 'Add an entry', run: () => write({ target: t(), state }) })),
        }))],
    })), { what: 'The memory' })
}

/** Writes a new entry or corrects one. @param {{ target: Target, entry?: string, state: Source }} o */
function write({ target, entry, state }) {
  const text = signal(entry ?? ''), fresh = entry === undefined
  const room = () => target.limit - target.used + lengthOf(entry ?? '') - lengthOf(text.value.trim())
  const said = (/** @type {{ message: string }} */ a) => did(a.message)
  const save = fresh ? act('Add the entry', () => MemoryService.Add({ target: target.name, text: text.peek().trim() }), said) : act('Correct the entry', () => MemoryService.Edit({ target: target.name, entry, text: text.peek().trim() }), said)
  dialog(fresh ? `Add to ${target.title}` : `Correct an entry of ${target.title}`, (close) => h('div.confirm', form({
    action: save, submit: fresh ? 'Add it' : 'Save it', cancel: close, ready: () => !!text.value.trim() && text.value.trim() !== entry,
    run: async () => { if ((await save.run()).tone !== 'bad') { state.reload(); close() } },
  }, area({ label: 'What the agent should know', value: text, rows: 6, focus: true, help: () => (!target.limit ? '' : room() < 0 ? `This is ${number(-room())} characters more than there is room for.` : `Room for ${number(room())} more characters.`) }))))
}

/** What erasing would take is read first and shown, then the person decides. @param {{ state: Source, target: Target }} o */
function erase({ state, target }) {
  const own = target.name === 'user' ? 'user' : 'notes', which = signal(own)
  const erased = signal(/** @type {import('../../gen/memory.js').ResetResponse | null} */ (null))
  const look = act('See what would be erased', () => MemoryService.Reset({ target: which.peek(), preview: true, requestId: '' }), (a) => { if (stayed()) erased.value = a; return did() })
  const go = act('Erase the notes', () => MemoryService.Reset({ target: which.peek(), preview: false }), (a) => did(a.message))
  dialog('Erase notes', (close) => {
    look.run()
    const pick = (/** @type {string} */ to) => { which.value = to; erased.value = null; look.run() }
    return h('div.confirm',
      h('div.row', button({ title: `Only ${target.title}`, run: () => pick(own) }, { small: true, action: look }), button({ title: 'Every note', run: () => pick('all') }, { small: true, action: look })),
      choose(() => erased.value, (now) => (now ? [h('p.prose', now.message), now.erased.map((f) => h('div.line', h('b', f.title), h('span.muted', ` ${number(f.entries)} ${f.entries === 1 ? 'entry' : 'entries'}, ${bytes(f.bytes)}`), h('p.help', f.path)))] : null)), outcome(look),
      form({ action: go, submit: 'Erase them', danger: true, cancel: close, ready: () => !!erased.value?.erased.length && !look.pending.value, run: async () => { if ((await go.run()).tone !== 'bad') { state.reload(); close() } } }))
  }, { focus: 'self', mark: 'red' })
}
