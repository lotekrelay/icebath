// The pictures and videos the agent made, in every conversation of the profile, newest first.

import { each, h, when } from '../../core/dom.js'
import { computed, effect, signal } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { load } from '../../link/load.js'
import { ongoing } from '../../link/sessions.js'
import { openChat } from '../../shell/nav.js'
import { moment, when as day } from '../../ui/format.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, kv, show, st } from '../../ui/parts.js'
import { keep, media, small, whole } from './media.js'

/** @typedef {import('./media.js').Where & { key: string, title: string, video: boolean, time: Date | null, prompt: string, tool: string }} Made */

/** The tools that make media, which GenerateService says these services are for. */
const TOOLS = { image: 'image_generate', video: 'video_generate' }

export function gallery() {
  const most = signal(24)
  // It is read again when a conversation starts or ends its work, which is when there may be something new.
  const running = computed(() => (ongoing.value?.sessions ?? []).map((s) => s.sessionId).sort().join(' '))
  const found = load(async (call) => {
    running.value
    const limit = most.value
    const answer = await call(SessionService.Search({ query: `${TOOLS.image} OR ${TOOLS.video}`, roles: ['tool'], sort: 'newest', limit }))
    const hits = answer.hits.filter((x) => x.toolName === TOOLS.image || x.toolName === TOOLS.video)
    // A hit names the message alone. What the call saved is in the message.
    const all = await Promise.all(hits.map(async (hit) => ({ hit, message: (await call(SessionService.Expand({ id: hit.sessionId, message: hit.id, lineage: true }))).message })))
    return { more: answer.hits.length >= limit, made: all.flatMap(({ hit, message }) => made(hit, message)) }
  }, { name: 'What the agent made' })
  return show(found, (now) => h('div.pad', h('ul.o-gallery', { 'aria-label': 'Made by the agent' }, each(() => now().made, (m) => m.key, (m) => h('li', tile(m.peek())), () => h('li.none', empty('The agent has made nothing yet', 'What it draws or films in a conversation shows here.')))),
    when(() => now().more, () => button({ title: 'Show older ones', run: () => { most.update((n) => n + 24) } }))), { what: 'What the agent made' })
}

/** The files of one result. @param {import('../../gen/sessions.js').Hit} hit @param {import('../../gen/sessions.js').Message | null} message @returns {Made[]} */
function made(hit, message) {
  const data = /** @type {any} */ (message?.result?.data)
  const paths = new Set((message?.result?.saved ?? []).map((s) => s.path))
  return [...paths].map((path) => ({ key: `${hit.id} ${path}`, session: hit.sessionId, message: hit.id, path, video: hit.toolName === TOOLS.video, title: hit.title, time: hit.time, tool: hit.toolTitle || hit.toolName, prompt: typeof data?.prompt === 'string' ? data.prompt : '' }))
}

/** @param {Made} m */
function tile(m) {
  const name = m.path.split('/').pop() ?? ''
  const { read, file } = m.video ? { read: null, file: signal(null) } : small(m, 480)
  if (read) { effect(() => { read.outcome.value }); read.run() }
  return h('button.o-made', { type: 'button', onclick: () => open(m), 'aria-label': `${m.tool}: ${m.prompt || name}` },
    h('span.o-frame', () => (m.video ? st('on', 'Video') : file.value ? media(file.value, m.prompt || name) : read?.outcome.value?.tone === 'bad' ? st('fail', read.outcome.value.said) : st('run', 'Loading'))),
    h('span.clip', m.prompt || name), h('span.muted.clip', `${day(m.time)}${m.title ? ` · ${m.title}` : ''}`))
}

/** The whole file, over the page. @param {Made} m */
function open(m) {
  const name = m.path.split('/').pop() ?? 'media'
  dialog(m.prompt || name, (close) => {
    const { read, file, reading } = whole(m)
    read.run()
    return h('div.confirm', h('div.o-whole', () => (file.value ? media(file.value, m.prompt || name) : null)), reading(),
      kv([['Made', moment(m.time)], ['With', m.tool], ['In', m.title], ['File', h('code', m.path)]]),
      h('div.row.acts', button({ title: 'Save it', run: () => { const f = file.peek(); if (f) keep(f, name) } }, { kind: 'go', disabled: () => !file.value }), button({ title: 'Open the conversation', run: () => { close(); openChat({ session: m.session }) } })))
  }, { wide: true })
}

