import { h } from '../../core/dom.js'
import { inject } from '../../core/signal.js'
import { VISIT } from '../../shell/layout.js'
import { settingsForm } from '../../settingsform/form.js'
import { SECTIONS } from '../place.js'
import { ofProfile } from './settings.js'

/** The settings behind every conversation of the profile. What holds for one conversation is changed in the panel This conversation. @type {import('../part.js').Panel} */
export const defaultsPanel = {
  title: 'Chat settings', wide: true, about: 'how new conversations start, defaults',
  view(chat) {
    const visit = inject(VISIT)
    return h('div', { 'data-focus': true }, ofProfile(chat, 'These settings', () => settingsForm({ sections: SECTIONS, visit })))
  },
}
