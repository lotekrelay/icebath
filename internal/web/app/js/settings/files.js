// The settings as the files they are kept in. What is typed stays until it is saved or dropped, a difference shows before anything is written,
// and a file the server cannot read keeps the editor open at the line that is wrong.

import { choose, each, h, when } from '../core/dom.js'
import { nameOf, useCommands } from '../core/keys.js'
import { draft } from '../core/store.js'
import { computed, inject, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { SHOWN, load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { schema } from '../settingsform/schema.js'
import { counts, diff, diffLines } from '../ui/diff.js'
import { segments } from '../ui/fields.js'
import { button, empty, kv, note, outcome, show, st } from '../ui/parts.js'

/** @param {import('../shell/registry.js').Visit} visit */
export function files(visit) {
  const where = load(() => ConfigService.Files({}), { name: 'The settings files' })
  const which = visit.param('file', 'own')
  return show(where, (now) => {
    const all = () => [
      { value: 'own', title: 'This profile', path: now().own, exists: now().ownExists, about: 'The settings of this profile.' },
      { value: 'shared', title: 'Every profile', path: now().shared, exists: now().sharedExists, about: 'The settings every profile shares.' },
      { value: 'env', title: 'Keys', path: now().env, exists: now().envExists, about: 'Keys and passwords. The value of each one is masked, and a mask that stays keeps what is saved.' },
    ].filter((f) => f.path)
    const file = computed(() => all().find((f) => f.value === which.value) ?? all()[0], (a, b) => a?.path === b?.path && a?.exists === b?.exists)
    return h('div.files', h('div.set-h', segments({ label: 'Which file', value: which, options: () => all().map(({ value, title }) => ({ value, title })) }),
      h('code.path.clip', { title: () => file.value?.path }, () => file.value?.path ?? ''), h('span.grow'),
      () => (now().remote ? st('on', now().remote) : null), () => (now().managedSystem ? st('off', `Managed by ${now().managedSystem}`) : null)),
    choose(() => file.value && `${file.value.path} ${file.value.exists}`, () => { const f = untrack(() => file.value); return f ? one(f, where, now) : empty('This profile keeps its settings somewhere else', untrack(now).remote) }))
  }, { what: 'The settings files' })
}

/** @param {{ value: string, title: string, path: string, about: string }} file @param {import('../link/load.js').Source<import('../gen/config.js').FilesResponse>} where @param {() => import('../gen/config.js').FilesResponse} info */
function one(file, where, info) {
  const text = load(() => ConfigService.Read({ path: file.path }), { name: file.title })
  const seed = act('Create the file', () => ConfigService.Seed({ path: file.path }), (a) => { text.reload(); where.reload(); return did(a.seeded ? 'The file is there, with every default in it as a comment.' : 'The file was there already.') })
  return show(text, (now) => choose(() => now().exists, (exists) => (exists ? editor(file, text, () => now().text, info)
    : empty('This file does not exist yet', file.value === 'env' ? 'It is made when a key is saved. You can also start with an empty one.' : 'Every setting is at its default. A new file has all of them as comments, with what they do.', button({ title: 'Create it', run: () => { seed.run() } }, { kind: 'go', action: seed }), outcome(seed)))), { what: `The file ${file.path}` })
}

/** @param {{ value: string, title: string, path: string, about: string }} file @param {import('../link/load.js').Source<any>} source @param {() => string} saved @param {() => import('../gen/config.js').FilesResponse} info */
function editor(file, source, saved, info) {
  const { source: settings } = schema()
  // Keys typed into the file are kept in memory alone. The browser's storage is no place for them.
  const typed = file.value === 'env' ? signal(/** @type {string | null} */ (null)) : draft(`file ${file.path}`, /** @type {string | null} */ (null))
  const text = () => typed.value ?? saved()
  const dirty = () => typed.value !== null && typed.value !== saved()
  /** The last text the server could read, to go back to after a save it could not. */
  let good = untrack(saved)
  const problem = signal('')
  const line = () => Number(/\bline (\d+)/.exec(problem.value)?.[1] ?? 0)

  const write = act(`Save ${file.title}`, (/** @type {string} */ next) => ConfigService.Write({ path: file.path, text: next }), (a, next) => {
    if (a.problem) { problem.value = a.problem; return failed(a.problem) }
    good = next
    problem.value = ''
    typed.value = null
    source.reload()
    settings.reload()
    tell({ tone: 'good', said: file.value === 'env' ? (a.changedNames.length ? `Saved. Changed: ${a.changedNames.join(', ')}.` : 'Saved. No key changed.') : 'The file is saved.' })
    return did()
  })
  const save = () => { if (untrack(dirty)) write.run(untrack(text)) }
  const shown = inject(SHOWN)
  useCommands(() => [{ title: 'Save the file', key: 'Ctrl+Enter', when: dirty, run: save }], { shown: () => shown?.value ?? true })
  const lines = computed(() => diffLines(saved(), text()))
  const changed = () => { const c = counts(lines.value); return Math.max(c.added, c.removed) }
  const marks = computed(() => new Set(lines.value.filter((l) => l.kind === '+').map((l) => l.b)))
  const body = () => text().split('\n')

  /** @type {HTMLTextAreaElement} */
  let area
  return h('div.fileedit', { class: { sided: () => dirty() || !!problem.value } },
    h('div.scroll.well', h('div.yaml.code', { 'aria-hidden': 'true' }, each(() => body().map((t, i) => ({ t, i })), ({ i }) => i, (l) => h('div', { class: { 'ed-l': () => marks.value.has(l.value.i + 1), 'bad-l': () => line() === l.value.i + 1 } },
      h('i', () => l.value.i + 1), h('u'), h('span', () => colored(l.value.t, file.value === 'env'))))),
    h('textarea', { ref: (/** @type {any} */ x) => { area = x }, class: 'yaml-in', 'aria-label': `The text of ${file.path}`, 'aria-invalid': () => (problem.value ? 'true' : null), spellcheck: false, autocapitalize: 'off', autocomplete: 'off', wrap: 'off', 'data-focus': true, value: text,
      rows: () => body().length + 1, oninput: (/** @type {any} */ e) => { typed.value = e.target.value; problem.value = ''; write.clear() },
      onkeydown: (/** @type {KeyboardEvent} */ e) => {
        // Tab would leave the field, so two spaces are typed with Ctrl+]. Tab itself stays what it is everywhere.
        if (nameOf(e) === 'Ctrl+]') { e.preventDefault(); area.setRangeText('  ', area.selectionStart, area.selectionEnd, 'end'); typed.value = area.value }
      } })),
    when(() => dirty() || !!problem.value, () => h('aside.drawer', { 'aria-label': 'Changes that are not saved' },
      h('div.ph', h('h2', () => (dirty() ? `${changed()} ${changed() === 1 ? 'line' : 'lines'} changed, not saved` : 'The saved file cannot be read')), h('span.grow'), () => (problem.value ? st('fail', 'not valid') : null)),
      h('div.scroll.pad', () => (problem.value ? note('need', h('strong', 'The server could not read this text.'), h('br'), problem.value, h('br'), 'The text is in the file now, and the server goes on with the settings it read last. Repair it here, or put back the last text it could read.') : null),
        () => diff(problem.value ? good : saved(), text(), { plain: true, around: 1, label: 'What changes' }), h('p.help', file.about)),
      h('div.row.foot', button({ title: 'Save the file', key: 'Ctrl+Enter', run: save }, { kind: 'go', action: write, register: false, disabled: () => !dirty() }),
        () => (problem.value ? button({ title: 'Put back the last text', run: () => { typed.value = good; write.run(good) } }, { action: write }) : button({ title: 'Discard', run: () => { typed.value = null; problem.value = '' } })), () => (write.outcome.value?.error ? outcome(write) : null)))),
    when(() => !dirty() && !problem.value && (!!info().managedKeys.length || !!info().managedEnv.length || !!info().backups), () => h('div.filefacts', kv(() => [
      ['On', info().host], ['Copies before each change', info().backups], ['Set by an administrator', [...info().managedKeys, ...info().managedEnv].join(', ')], ['From', info().managedDir]]))))
}

/** A line with its parts in their colors. @param {string} text @param {boolean} env */
function colored(text, env) {
  const comment = /^(\s*#.*)$/.exec(text)
  if (comment) return h('em', text)
  const [, lead, key, mark, rest] = (env ? /^(\s*(?:export\s+)?)([\w.-]+)(=)(.*)$/ : /^(\s*(?:- )*)([^\s:#'"[{][^:#]*|"[^"]*"|'[^']*')(:)(?=\s|$)(.*)$/).exec(text) ?? []
  if (!key) return tail(text)
  return [lead, h('s', key), mark, tail(rest)]
}

/** @param {string} text */
function tail(text) {
  const at = text.search(/\s#/)
  if (at < 0) return text ? h('q', text) : ' '
  return [h('q', text.slice(0, at)), h('em', text.slice(at))]
}
