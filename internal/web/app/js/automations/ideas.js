// Schedules somebody thought of already: the ones the server and the agent suggest, and the templates a person fills in.

import { each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { did, note as said, partly } from '../link/outcome.js'
import { choices, form, input, select } from '../ui/fields.js'
import { button, code, empty, note, outcome, show, tag } from '../ui/parts.js'
import { destinations, place } from './fields.js'
import { readingDialog } from './parts.js'

/** @typedef {import('../gen/plugins_cron.js').Blueprint} Blueprint */
/** @typedef {import('../gen/plugins_cron.js').SaveResponse} SaveResponse */

/** What a schedule that was just made says. @param {SaveResponse} a */
const made = (a) => ({ ...(a.notices.length ? partly(`${a.job?.title} is there.`, { detail: a.notices }) : did(`${a.job?.title} is there.`, { detail: a.job?.meaning })), subject: a.job?.id ?? '' })

/**
 * @param {import('../link/load.js').Source<import('../gen/plugins_cron.js').ListResponse>} source @param {import('../link/act.js').Action<any, any>} catalog @param {(id: string) => void} open
 */
export function ideas(source, catalog, open) {
  // The followed list has them too. It is read by itself here for the reason a damaged file gives.
  const list = load(() => { source.value?.suggestions; return CronService.Suggestions({}) }, { name: 'The ideas' })
  const accept = act('Take the idea', (/** @type {string} */ id) => CronService.Accept({ id }), made)
  const dismiss = act('Turn the idea down', (/** @type {string} */ id) => CronService.Dismiss({ id }), () => said('It is not offered again.'))
  const take = async (/** @type {string} */ id) => { const o = await accept.run(id); if (o.tone !== 'bad') { tell({ tone: o.tone, said: o.said, detail: o.detail }); open(o.subject) } }
  return h('div.scroll.pad', h('div.stack.wideish', outcome(accept), outcome(dismiss), () => (source.value?.suggestionsProblem ? note('warn', source.value.suggestionsProblem) : null), show(list, (now) => [
    each(() => now().suggestions, (s) => s.id, (s) => h('section.idea', h('div.row.apart', h('div.row', h('b', () => s.value.title), () => (s.value.source === 'agent' ? tag('from the agent', { ice: true }) : null)), h('div.row', button({ title: 'Schedule it', run: () => { take(s.peek().id) } }, { small: true, action: accept }), button({ title: 'No', run: () => { dismiss.run(s.peek().id) } }, { small: true, kind: 'ghost', action: dismiss, label: 'Not for me' }))),
      h('p.help', () => s.value.description), h('p', () => s.value.meaning), h('details', h('summary', 'What it tells the agent'), () => code(s.value.prompt, { label: 'What it tells the agent', class: 'answer' }))),
    () => empty('No idea waits', 'icebath knows some useful schedules, and the agent can propose one. None runs before you say so.', button({ title: 'Look for ideas', run: () => { catalog.run() } }, { action: catalog, kind: 'go' }), button({ title: 'Start from a template', run: () => templates(open) })))], { what: 'The ideas' })))
}

/** Picks a template and fills it in. @param {(id: string) => void} open */
export function templates(open) {
  readingDialog('Start from a template', (close) => {
    const list = load(() => CronService.Blueprints({}), { name: 'The templates' })
    const chosen = signal('')
    return h('div.confirm', show(list, (now) => {
      const one = () => now().blueprints.find((b) => b.key === chosen.value)
      return [select({ label: 'Template', value: chosen, focus: true, options: () => [{ value: '', title: 'Choose one', off: true }, ...now().blueprints.map((b) => ({ value: b.key, title: b.title, group: b.categoryTitle }))] }),
        () => { const b = one(); return b ? untrack(() => filling(b, close, open)) : h('p.help', 'A template is a schedule with a few blanks. You can change all of it afterwards.') }]
    }, { what: 'The templates' }))
  })
}

/** @param {Blueprint} b @param {() => void} close @param {(id: string) => void} open */
function filling(b, close, open) {
  const values = Object.fromEntries(b.slots.map((s) => [s.name, signal(s.default)]))
  const name = signal(''), deliver = signal(b.deliver || 'origin')
  const fill = act('Create the schedule', () => CronService.Fill({ key: b.key, name: name.peek().trim(), deliver: deliver.peek(), values: Object.fromEntries(Object.entries(values).map(([k, v]) => [k, v.peek()])) }), made)
  const results = destinations({ label: 'Where the result goes', value: deliver, error: () => (fill.outcome.value?.field === 'deliver' ? fill.outcome.value.said : '') })
  return form({ action: fill, submit: 'Create it', cancel: close, ready: () => b.slots.every((s) => s.optional || !!values[s.name].value.trim()), run: async () => {
    const o = await fill.run()
    if (o.tone === 'bad') return place(fill, { deliver: results.check })
    close()
    tell({ tone: o.tone, said: o.said, detail: o.detail })
    open(o.subject)
  } }, h('p.help', b.description, b.plugin ? ` From ${b.plugin}.` : '', b.skills.length ? ` It uses ${b.skills.join(', ')}.` : ''),
  b.slots.map((s) => slot(s, values[s.name])), input({ label: 'Name', value: name, placeholder: b.title }), results.view)
}

/** @param {import('../gen/plugins_cron.js').Slot} s @param {import('../core/signal.js').Signal<string>} value */
function slot(s, value) {
  const label = s.optional ? `${s.label} (you can leave it empty)` : s.label
  if (s.options.length && s.strict) return select({ label, value, help: s.help, options: () => [...(s.optional ? [{ value: '', title: 'None' }] : []), ...s.options.map((o) => ({ value: o, title: o[0].toUpperCase() + o.slice(1) }))] })
  return h('div', input({ label, value, help: s.help }), when(() => s.options.length > 0, () => h('div.f', choices({ label: `Suggestions for ${s.label}`, value, options: () => [...(s.options.includes(value.value) ? [] : [{ value: value.value, title: 'Your own' }]), ...s.options.map((o) => ({ value: o, title: o }))] }))))
}
