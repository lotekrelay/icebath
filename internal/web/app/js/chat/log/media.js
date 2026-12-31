// Images, videos and recordings: those a message carries, and those a tool made or looked at. An image is read as soon as it is near what the
// person looks at, a video or a recording once they ask for it.

import { choose, h, when } from '../../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { did, failed } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { bytes } from '../../ui/format.js'
import { overlay } from '../../ui/overlay.js'
import { button, iconButton, outcome, st } from '../../ui/parts.js'
import { folderFile, savedFile, typeOf } from './files.js'
import { spotOf } from './spot.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./content.js').Medium} Medium */

/**
 * One medium. index is its place in Message.media when the message carries it, for one whose bytes the stream left out.
 * @param {Chat} chat @param {Medium} x @param {{ message: number, index?: number }} of
 */
export function medium(chat, x, { message, index = -1 }) {
  // A picture stays with the conversation it was shown in.
  const at = spotOf(chat), saved = savedFile(at), folder = folderFile(at)
  const expand = act('Read the image', () => SessionService.Expand({ ...at, message, lineage: true }), (a) => {
    const found = a.message?.media[index]
    if (!found?.data.length) return failed('The server no longer has this image.')
    own.value = { data: [found.data], type: found.mimeType }
    return did()
  })
  /** @type {import('../../core/signal.js').Signal<{ data: Uint8Array[], type: string } | null>} */
  const own = signal(x.data ? { data: [x.data], type: x.type } : null)
  const reads = x.path ? (x.saved ? saved : folder) : expand
  /** What a result shows of an image can be a small copy, with the file beside it. */
  const small = !!x.data && !!x.path
  const get = () => (!x.path ? expand.run() : x.saved ? saved.run(message, x.path) : folder.run(x.path)).then((o) => {
    const got = x.path ? (x.saved ? saved : folder).progress.peek() : undefined
    if (o.tone === 'good' && got) own.value = { data: got.parts, type: got.type }
  })
  const can = !!x.path ? !x.saved || message > 0 : message > 0 && index >= 0
  const type = computed(() => typeOf(own.value?.type || x.type, x.path || x.name))
  const kind = () => (type.value.startsWith('video/') ? 'video' : type.value.startsWith('audio/') ? 'audio' : 'image')
  const url = computed(() => (own.value ? URL.createObjectURL(new Blob(/** @type {any} */ (own.value.data), { type: type.value })) : ''))
  let made = ''
  effect(() => { const now = url.value; if (made && made !== now) URL.revokeObjectURL(made); made = now })
  onCleanup(() => { if (made) URL.revokeObjectURL(made) })
  const bad = signal(false)
  const far = () => { const got = /** @type {import('./files.js').Got | undefined} */ (reads.progress.value); return got?.size ? `Reading, ${Math.round((100 * got.got) / got.size)}% of ${bytes(got.size)}` : 'Reading' }
  const save = () => { const o = own.peek(); if (o) saveFile(x.path.split(/[/\\]/).at(-1) || x.name, /** @type {any} */ (o.data), type.peek()) }
  const el = h('figure.medium',
    choose(() => (bad.value ? 'bad' : url.value ? kind() + url.value : ''), (now) => {
      const src = url.peek()
      if (now === 'bad') return h('p.help', `This browser cannot show ${x.name}. Saving it still works.`)
      if (!now) return null
      if (now.startsWith('video')) return h('video', { src, controls: true, preload: 'metadata', 'aria-label': x.name, onerror: () => { bad.value = true } })
      if (now.startsWith('audio')) return h('audio', { src, controls: true, preload: 'metadata', 'aria-label': x.name, onerror: () => { bad.value = true } })
      return h('button.shot', { type: 'button', 'aria-label': `Show ${x.name} large`, onclick: () => large() }, h('img', { src, alt: x.name, onerror: () => { bad.value = true } }))
    }),
    h('figcaption', h('span.clip', { title: x.path || x.name }, x.name), when(() => reads.pending.value, () => st('run', far)),
      when(() => !own.value && can && !reads.pending.value, () => button({ title: kind() === 'image' ? 'Show it' : 'Load and play it', run: () => { get() } }, { small: true, kind: 'ghost' })),
      when(() => !!own.value, () => button({ title: 'Save', run: save }, { small: true, kind: 'ghost' })),
      when(() => !own.value && !can, () => h('span.muted', 'It can be shown once the reply is stored.'))),
    outcome(reads))
  if (!own.peek() && can && untrack(kind) === 'image') {
    const near = new IntersectionObserver((all) => { if (all.some((e) => e.isIntersecting)) { near.disconnect(); get() } }, /** @type {any} */ ({ rootMargin: '300px', scrollMargin: '300px' }))
    near.observe(el)
    onCleanup(() => near.disconnect())
  }
  /** Shows it as large as the window allows. The whole file takes the place of a small copy. */
  function large() {
    if (small && own.peek()?.data[0] === x.data && can) get()
    overlay((close) => h('div.lightbox', { role: 'dialog', 'aria-modal': 'true', 'aria-label': x.name },
      h('header', h('b.clip', x.name), h('span.grow'), button({ title: 'Save', run: save }, { small: true, kind: 'ghost' }), iconButton('close', 'Close', close)),
      h('img', { src: () => url.value, alt: x.name }), outcome(reads)), { focus: 'self' })
  }
  return el
}
