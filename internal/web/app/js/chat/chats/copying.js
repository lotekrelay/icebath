// A copy of a conversation in another profile, where other settings, keys and skills hold.

import { h } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { tell } from '../../link/desk.js'
import { did, failed } from '../../link/outcome.js'
import { profiles } from '../../link/server.js'
import { form, select } from '../../ui/fields.js'
import { dialog } from '../../ui/overlay.js'
import { standing, step, whole } from './deeds.js'
import { changed } from './store.js'
import { named } from './words.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */

/** The profiles a conversation can be copied to. @param {Session} s */
export const others = (s) => (profiles.value?.profiles ?? []).filter((p) => p.name !== s.profile && !p.unusable && !p.elsewhere)

/** Asks for the profile, copies the conversation there and opens the copy. @param {Session} s @param {{ open: (to: { id: string, profile: string }) => void, shows: () => string }} o */
export function copying(s, { open, shows }) {
  dialog(`Copy “${named(s)}” to another profile`, (close) => {
    const to = signal(others(s)[0]?.name ?? '')
    const copy = whole('Copy the conversation', async (by, /** @type {string} */ profile) => {
      const still = standing(shows, by)
      // The parts a summary replaced come along in one transcript, so nothing of the conversation stays behind.
      const { transcripts } = await step(by, SessionService.Export({ filter: { ids: [s.id], profile: s.profile, includeArchived: true, includePinned: true, includeChildren: true, includeHidden: true }, merged: true }))
      if (!transcripts.length) return failed('The server gave nothing of the conversation.')
      const { ids: [id] } = await step(by, SessionService.Import({ transcripts: transcripts.map((t) => ({ ...t, row: '', segments: [],
        // Without its ID it is a conversation of its own, and it belongs to nothing in the other profile.
        session: { ...t.session, id: '', conversationId: '', parentId: '', relation: '', profile } })) }))
      if (!id) return failed('The other profile did not take it.')
      changed()
      close()
      if (!still()) { tell({ tone: 'good', said: `The copy of “${named(s)}” is in the profile ${profile}.` }); return did() }
      open({ id, profile })
      tell({ tone: 'good', said: `This is the copy in the profile ${profile}. The original stays as it is.` })
      return did()
    })
    return h('div.confirm', form({ action: copy, submit: 'Copy it', cancel: close, ready: () => !!to.value, run: () => copy.run(to.peek()) },
      select({ label: 'Profile', value: to, options: () => others(s).map((p) => ({ value: p.name, title: p.displayName || p.name })), focus: true, help: 'The copy goes on there with the model, the keys and the skills of that profile.' })))
  })
}
