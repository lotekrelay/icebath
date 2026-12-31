// The variables settings and providers read their keys from, what of them is set, and any other key of the settings by its name.

import { h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { actIn } from '../link/here.js'
import { load } from '../link/load.js'
import { did, partly } from '../link/outcome.js'
import { schema, sure } from '../settingsform/schema.js'
import { writeValue } from '../settingsform/yaml.js'
import { table } from '../ui/list.js'
import { input, search } from '../ui/fields.js'
import { button, code, empty, inline, kv, outcome, show, st } from '../ui/parts.js'
import { dialog } from '../ui/overlay.js'

/** @typedef {import('../gen/config.js').Variable} Variable */

/** @param {import('../shell/registry.js').Visit} visit */
export function variables(visit) {
  const { check, source } = schema()
  const summary = load(() => ConfigService.Show({}), { name: 'What this profile has' })
  const query = visit.param('q')
  const again = () => { check.reload(); summary.reload(); source.reload() }
  const set = act('Save the variable', (/** @type {string} */ name, /** @type {string} */ value) => ConfigService.Set({ key: name, value: writeValue(value) }), (a, name) => { again(); return did(a.note || `${name} is saved.`) })
  const remove = act('Remove the variable', (/** @type {string} */ name) => ConfigService.Unset({ key: name }), (a) => { again(); return a.found ? did(a.note || `Removed from ${a.destination}.`) : partly('It was not set in this profile.', { detail: a.note }) },
    { worded: (name) => ({ title: `Remove ${name}?`, yes: 'Remove' }) })
  const drop = async (/** @type {string} */ name) => {
    const by = await sure(name, 'null', { title: `Remove ${name}?`, text: 'Its value is gone then and cannot be shown again. What reads it stops working until it is set.', yes: 'Remove', danger: true })
    return !!by && (await actIn(by, () => remove.run(name))).tone === 'good'
  }

  const edit = (/** @type {Variable} */ v) => {
    const value = signal('')
    dialog(v.name, (close) => h('form.confirm', { onsubmit: async (/** @type {Event} */ e) => { e.preventDefault(); if (value.peek() && (await set.run(v.name, value.peek())).tone !== 'bad') close() } },
      v.about ? h('p.prose', inline(v.about)) : null, v.signupUrl ? h('p', h('a', { href: v.signupUrl, target: '_blank', rel: 'noreferrer' }, 'Get a key')) : null,
      input({ label: v.prompt || 'Value', value, type: v.secret ? 'password' : 'text', complete: 'new-password', focus: true, placeholder: v.set ? 'Set. Type to replace it' : '' }), outcome(set),
      h('div.row.acts', button({ title: v.set ? 'Replace' : 'Save', run: () => {} }, { type: 'submit', kind: 'go', action: set, disabled: () => !value.value }),
        v.set ? button({ title: 'Remove', run: async () => { if (await drop(v.name)) close() } }, { kind: 'no', action: remove }) : null)))
  }

  return [
    h('div.set-h', search({ value: query, label: 'Search the variables' }), h('span.grow'), button({ title: 'Look up any key', key: 'l', run: () => lookUp(again) }, { small: true })),
    h('div.scroll', show(check, (now) => {
      const all = computed(() => {
        const q = query.value.toLowerCase()
        return [...now().required.map((v) => ({ ...v, group: v.set ? 'Settings read these' : 'Missing: a setting names these' })), ...now().optional.map((v) => ({ ...v, group: v.set ? 'Set' : 'Read when they are set' }))]
          .filter((v) => !q || `${v.name} ${v.about} ${v.settings.join(' ')}`.toLowerCase().includes(q))
          .sort((a, b) => rank(a.group) - rank(b.group) || Number(a.advanced) - Number(b.advanced))
      })
      return table({
        label: 'Variables', items: () => all.value, key: (v) => `${v.group} ${v.name}`, group: (v) => v.group, open: edit,
        columns: [
          { title: 'Variable', class: 'name', width: '320px', cell: (v) => () => v().name },
          { title: 'State', width: '120px', cell: (v) => st(() => (v().set ? 'ok' : v().group.startsWith('Missing') ? 'need' : 'off'), () => (v().set ? 'set' : 'not set')) },
          { title: 'What it is for', class: 'desc', wide: true, cell: (v) => () => v().about || v().settings.join(', ') },
          { title: '', right: true, width: '110px', cell: (v) => button({ title: 'Set it', run: () => edit(v()) }, { small: true, kind: 'ghost', inRow: true, label: () => (v().set ? 'Replace' : 'Set') }) },
        ],
        empty: () => empty('No variable has that in its name'),
      })
    }, { what: 'The variables' }),
    when(() => !query.value, () => h('div.pad.summary', show(summary, (now) => [['Keys', now().keys], ['Chat apps', now().platforms], ['Skills', now().skills]].map(([title, rows]) => (rows.length
      ? h('section', h('div.label', title), kv(/** @type {any} */ (rows).map((/** @type {import('../gen/config.js').Shown} */ r) => [r.owner ? `${r.label} (${r.owner})` : r.label, r.set ? r.value || 'Set' : h('span.muted', 'Not set')]))) : null)), { what: 'What this profile has' })))),
  ]
}

const rank = (/** @type {string} */ g) => ['Missing: a setting names these', 'Settings read these', 'Set', 'Read when they are set'].indexOf(g)

/** Any key of the settings or variable, with where its value comes from. @param {() => void} again */
function lookUp(again) {
  const key = signal(''), asked = signal(''), text = signal('')
  dialog('Look up any key', () => {
    const found = load(() => (asked.value ? ConfigService.Value({ key: asked.value }) : null), { name: 'The value' })
    const put = act('Save the value', (/** @type {string} */ k, /** @type {string} */ value) => ConfigService.Put({ key: k, value }), (a) => {
      found.reload(); again(); text.value = ''
      return a.warning ? partly(`Saved to ${a.destination}: ${a.shown}`, { detail: a.warning }) : did(a.note || `Saved to ${a.destination}: ${a.shown}`)
    })
    const unset = act('Remove the value', (/** @type {string} */ k) => ConfigService.Unset({ key: k }), (a) => { found.reload(); again(); return a.found ? did(a.note || `Removed from ${a.destination}.`) : partly('Nothing was saved under that key.', { detail: a.note }) })
    return h('div.confirm',
      h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); asked.value = key.peek().trim(); found.reload() } }, input({ label: 'Key or variable', value: key, focus: true, placeholder: 'section.name or NAME' }), button({ title: 'Look it up', run: () => {} }, { type: 'submit' })),
      show(found, (now) => [
        () => (now().found ? code(now().yaml.trimEnd(), { label: 'The value' }) : h('p.help', 'Nothing has a value under that key.')), () => (now().note ? h('p.help', now().note) : null),
        h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); put.run(asked.peek(), text.peek()) } }, input({ label: 'New value', value: text, help: 'As you would type it: 90s, 2GiB, yes, or a list of words.' }),
          button({ title: 'Save', run: () => {} }, { type: 'submit', action: put, disabled: () => !text.value }),
          when(() => now().found, () => button({ title: 'Remove', run: async () => { const key = asked.peek(), by = await sure(key, 'null', { title: `Remove ${key}?`, text: 'The saved value goes, and the default applies.', yes: 'Remove', danger: true }); if (by) actIn(by, () => { unset.run(key) }) } }, { kind: 'no', action: unset }))),
        outcome(put), outcome(unset)], { idle: () => null, what: 'The value' }))
  }, { wide: true })
}
