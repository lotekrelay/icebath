// The languages: what the server writes in, for the profile and for this browser, and how much of each is translated.

import { h } from '../core/dom.js'
import { effect, untrack } from '../core/signal.js'
import { LanguageService } from '../gen/languages.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { ownLanguage, relearn, spoken } from '../link/server.js'
import { settingsForm } from '../settingsform/form.js'
import { schema } from '../settingsform/schema.js'
import { layout, pageHead } from '../shell/layout.js'
import { choices } from '../ui/fields.js'
import { table } from '../ui/list.js'
import { button, meter, outcome, show, tag } from '../ui/parts.js'
import { side } from './side.js'

/** The setting the client contract names for the profile's language. */
const USE = 'language.use'

/** @param {import('../shell/registry.js').Visit} visit */
export function languagesPage(visit) {
  const list = load(() => LanguageService.List({}), { name: 'The languages' })
  const { byKey } = schema()
  const missing = act('Write the missing texts', (/** @type {string} */ language) => LanguageService.Export({ language }), (a) => did(a.texts ? `${a.texts} texts are ready for a translator.` : 'Every text is translated.', { detail: a.path }))
  // The window speaks the profile's language until the person picks one for this browser.
  let was = ''
  effect(() => { const now = byKey.value.get(USE)?.value ?? ''; untrack(() => { if (was && now !== was) relearn(); was = now }) })
  const by = { own: 'You chose it for this browser.', profile: 'The profile speaks it.', computer: 'Your browser asks for it.', english: 'Nothing else was found.' }
  return layout({
    sideLabel: 'Settings', side: side(() => '', visit.page.id), head: pageHead({ title: 'Languages', about: 'What the server writes in' }),
    main: h('div.scroll', show(list, (now) => [
      h('div.pad.stack',
        h('div.f.narrow', h('label', { htmlFor: 'own-language' }, 'This browser'), choices({ value: ownLanguage, label: 'This browser', tied: { id: 'own-language' }, focus: true, options: () => [{ value: '', title: 'Follow the profile' }, ...now().languages.map((l) => ({ value: l.id, title: l.endonym || l.english }))] }),
          h('p.help', () => (spoken.value ? `The server writes to you in ${spoken.value.language?.english ?? spoken.value.id}. ${by[/** @type {keyof typeof by} */ (spoken.value.by)] ?? ''}` : ''))),
        outcome(missing)),
      settingsForm({ visit }),
      table({
        label: 'Languages', items: () => now().languages, key: (l) => l.id,
        commands: (l) => (l.said < l.texts ? [{ title: 'Write the missing texts', key: 'w', group: 'On a language', run: () => { missing.run(l.id) } }] : []),
        columns: [
          { title: 'Language', class: 'name', width: '220px', cell: (l) => [() => l().endonym || l().english, () => (l().id === spoken.value?.id ? [' ', tag('speaking', { ice: true })] : null)] },
          { title: 'In English', width: '180px', wide: true, cell: (l) => () => l().english },
          { title: 'Translated', width: '260px', cell: (l) => h('div.row', meter(() => [l().texts ? l().said / l().texts : 0], () => `${l().said} of ${l().texts} texts`, { small: true }), h('span.num', () => (l().texts ? `${Math.floor((l().said / l().texts) * 100)}%` : ''))) },
          { title: 'From', class: 'desc', wide: true, cell: (l) => () => l().sources.join(', ') },
          { title: '', right: true, cell: (l) => () => (l().said < l().texts ? button({ title: 'Write the missing texts', key: 'w', run: () => { missing.run(l().id) } }, { small: true, kind: 'ghost', action: missing, register: false, inRow: true }) : null) },
        ],
      })], { what: 'The languages' })),
  })
}
