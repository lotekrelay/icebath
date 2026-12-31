// Pages that would notice when something reaches them while they do not show.
import { h } from '../core/dom.js'
import { useCommands } from '../core/keys.js'
import { onCleanup, signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { BackupService } from '../gen/backup.js'
import { act, task } from '../link/act.js'
import { tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { asks, did } from '../link/outcome.js'
import { layout, pageHead } from '../shell/layout.js'
import { openPage } from '../shell/nav.js'
import { input } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { button, outcome, show } from '../ui/parts.js'

/** Its key x goes to the second page, whose key x counts. */
const first = () => layout({ head: pageHead({ title: 'First' }), main: [h('p.help.pad', 'First is here.'), button({ title: 'Go on', key: 'x', run: () => { openPage('second') } })] })

function second() {
  const n = signal(0), late = signal(false), behind = signal(false)
  useCommands(() => [{ title: 'Read on', key: 'j', repeats: true, run: () => { n.value++ } }])
  const poll = load(() => ConfigService.Get({ key: 'agent.max_turns' }), { every: 150 })
  const timer = setTimeout(() => { late.value = true }, 1500)
  onCleanup(() => clearTimeout(timer))
  return layout({ head: pageHead({ title: 'Second' }), main: [h('p.help.pad', () => `Second counted ${n.value}.`), show(poll, () => h('p', 'polled')),
    button({ title: 'Count', key: 'x', run: () => { n.value++ } }), button({ title: 'Ask', key: 'o', run: () => { dialog('A dialog of the second page', () => h('div.confirm', button({ title: 'Count from the dialog', key: 'y', run: () => { n.value++ } }), button({ title: 'Draw something behind', key: 'w', run: () => { behind.value = true } }), button({ title: 'Ask once more', key: 'z', run: () => { dialog('Another dialog', () => h('div.confirm', button({ title: 'Count from the upper one', key: 'v', run: () => { n.value++ } }))) } }))) } }),
    () => (behind.value ? button({ title: 'Behind', key: 'b', run: () => { n.value += 100 } }) : null),
    () => (late.value ? h('input.in', { 'data-focus': true, 'aria-label': 'A late field' }) : null)] })
}

/** A form whose action has a question, one the server comes back with later, and one that nobody set off. */
function asking() {
  const text = signal(''), get = () => ConfigService.Get({ key: 'agent.max_turns' })
  const first = act('Send it', get, () => did('It was sent.'), { confirm: () => ({ title: 'Send it?', yes: 'Send', danger: true }) })
  let asked = false
  const late = act('Check it', get, () => (asked ? did('It was checked.') : (asked = true, asks({ title: 'Check it as well?', yes: 'Check', danger: true }, {}))))
  const alone = act('Clean up', get, () => did('It was cleaned.'), { confirm: () => ({ title: 'Clean up now?', yes: 'Clean', danger: true }) })
  const keep = act('Keep it', () => ConfigService.Set({ key: 'agent.goals.max_turns', value: '30' }), () => did('It was kept.'))
  const copy = task('Make a copy', () => BackupService.Create({}), { outcome: (m) => (m.done ? did('It was copied.') : null) })
  const form = (label, action) => h('form', { onsubmit: (e) => { e.preventDefault(); action.run() } }, input({ label, value: text }))
  return layout({ head: pageHead({ title: 'Asking' }), main: h('div.pad', form('Asks at once', first), form('Asks later', late), button({ title: 'Clean up in a moment', run: () => { setTimeout(() => { alone.run() }, 300) } }),
    button({ title: 'Keep it', run: () => { keep.run() } }), h('div', { id: 'keep' }, outcome(keep)), button({ title: 'Make a copy', run: () => { copy.run() } }), h('div', { id: 'copy' }, outcome(copy))) })
}

export const keyPages = [{ id: 'asking', title: 'Asking', view: asking }, { id: 'first', title: 'First', view: first }, { id: 'second', title: 'Second', view: second }]
/** Works from every page. */
export const everywhere = () => [{ title: 'Say so', key: 'Alt+J', run: () => { tell({ said: 'Heard from everywhere.' }) } }]
