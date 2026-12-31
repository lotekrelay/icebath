// What a new conversation shows, and the line about a reply that a stop of the server cut short.

import { each, h, when } from '../../core/dom.js'
import { clock } from '../../core/settled.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { Continued, SessionService } from '../../gen/sessions.js'
import { SignIn } from '../../gen/webapp.js'
import { act } from '../../link/act.js'
import { want } from '../../link/desk.js'
import { here } from '../../link/here.js'
import { SURFACE } from '../../link/host.js'
import { load } from '../../link/load.js'
import { did, failed, note as noted } from '../../link/outcome.js'
import { webapp } from '../../shell/arrival.js'
import { field, input, select } from '../../ui/fields.js'
import { when as whenOf } from '../../ui/format.js'
import { button, label, note, outcome } from '../../ui/parts.js'
import { lastShown } from '../chat.js'
import { deeds, onGone, shownIn, standing } from './deeds.js'
import { roll } from './roll.js'
import { line, linkOf } from './rows.js'
import { changed, fresh, keep } from './store.js'
import { doing, oneLine } from './words.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('./roll.js').Row} Row */

/** How many recent conversations it offers. */
const RECENT = 5
/** How the server found the conversation to go on with. @type {Record<string, string>} */
const FOUND = { [Continued.LAST]: 'You had it open last', [Continued.FOLDER]: 'The newest one in this folder', [Continued.LATEST]: 'The newest one' }

/** What shows in place of the transcript before the first message: where the conversation starts, and earlier ones to go on with. @param {Chat} chat @returns {Child} */
export function startScreen(chat) {
  return untrack(() => {
    const now = clock(30_000)
    const all = roll({ query: () => '', now: () => now.value, page: 30 })
    const last = lastShown.peek()
    const carry = fresh(load(() => SessionService.Continue({ folder: chat.start.value.directory.startsWith('/') ? chat.start.value.directory : '', last: last.profile === here.profile.value ? last.id : '' }), { name: 'The conversation to go on with' }))
    effect(() => { carry.state })
    const next = computed(() => {
      const s = carry.value?.session
      if (!s) return null
      // A conversation the list has says more about itself.
      return all.rows.value.find((r) => r.s.id === s.id) ?? /** @type {Row} */ ({ key: s.id, group: '', s, hit: null, hits: 0, foreign: false, what: doing(s, undefined, undefined, undefined, false) })
    })
    // What waits stands right above the message field, with what it asks.
    const recent = () => all.rows.value.filter((r) => r.what.mark !== 'need' && r.s.id !== next.value?.s.id).slice(0, RECENT)
    const link = (/** @type {{ readonly value: Row }} */ r) => h('a.sess', { href: () => linkOf(r.value.s), 'data-row': '', tabindex: -1, onclick: (/** @type {MouseEvent} */ e) => {
      if (e.ctrlKey || e.metaKey) return
      e.preventDefault()
      const { s } = untrack(() => r.value)
      if (e.shiftKey) chat.beside({ id: s.id, profile: s.profile })
      else chat.open({ id: s.id, profile: s.profile })
    } }, line(() => r.value, () => now.value))
    const group = (/** @type {string} */ title, /** @type {() => Row[]} */ list, /** @type {Child} */ extra = null) => when(() => list().length > 0, () => h('section', label([title, extra]), h('div.crows', { 'data-rows': '', role: 'group', 'aria-label': title }, each(list, (r) => r.key, link))))
    return h('div.begin',
      h('header', h('h2', 'What should be done?'), h('p.help', 'Write it below. ', h('code', '/'), ' lists the commands, and ', h('code', '@'), ' names a file.')),
      when(() => chat.knobs.value && !chat.knobs.value.ready, () => note('warn', h('div.row.apart', h('span', () => chat.knobs.value?.unready ?? ''), button({ title: 'Connect a model', run: () => { want('model', chat.knobs.peek()?.unready ?? '').then((ok) => { if (ok) chat.knobs.reload() }) } }, { small: true })))),
      () => { const e = all.list.error ?? carry.error; return e ? note('warn', h('strong', 'The earlier conversations could not be read.'), ' ', e.message, ' ', h('button.link', { type: 'button', onclick: () => { all.list.reload(); carry.reload() } }, 'Try again')) : null },
      group('Go on with', () => (next.value && next.value.what.mark !== 'need' ? [next.value] : []), () => h('span.muted.found', FOUND[carry.value?.from ?? ''] ?? '')),
      group('Recent', recent),
      where(chat, all))
  })
}

/** Where the new conversation starts. Each part is kept until the first message. @param {Chat} chat @param {ReturnType<typeof roll>} all */
function where(chat, all) {
  const part = (/** @type {'directory' | 'title' | 'worktree' | 'name'} */ k) => ({ get value() { return chat.start.value[k] }, set value(v) { chat.start.value = { ...chat.start.peek(), [k]: v }; make.clear() } })
  const state = webapp()
  /** The server makes a worktree only for a client on its own computer, which a browser with the password never is to it. */
  const barred = () => state.value?.browsers.find((b) => b.current)?.signIn === SignIn.PASSWORD
  const make = act('Start the conversation', (/** @type {import('../chat.js').Start} */ s, /** @type {string} */ profile, /** @type {() => boolean} */ _) => SessionService.Create({ directory: s.directory.trim(), title: s.title.trim(), profile, source: SURFACE, worktreeName: s.worktree === 'no' ? '' : s.name.trim(), ...(s.worktree ? { worktree: s.worktree === 'yes' } : {}) }), (a, s, _, still) => {
    if (!a.session) return failed('The server did not say which conversation it started.')
    // What the person wrote there since belongs to the next one.
    if (chat.start.peek() === s) chat.start.value = { directory: '', title: '', worktree: '', name: '' }
    changed()
    if (!still()) return noted(`The conversation${a.session.title ? ` “${a.session.title}”` : ''} is started and in the list of the profile ${a.session.profile}. This window shows something else by now.`)
    chat.open({ id: a.session.id, profile: a.session.profile })
    return did()
  })
  const folders = () => [...new Set(all.rows.value.map((r) => r.s.workspace || r.s.directory).filter(Boolean))].slice(0, 20)
  const wrong = () => { const o = make.outcome.value; return o?.error?.code === 'invalid_argument' ? o.said : '' }
  const set = () => { const s = chat.start.value; return !!(s.directory || s.title || s.worktree || s.name) }
  return h('details.startsat', { open: set() }, h('summary', 'Where it starts', () => (set() ? h('span.help', ` ${[chat.start.value.title, chat.start.value.directory, chat.start.value.worktree === 'yes' ? 'in a worktree of its own' : ''].filter(Boolean).join(', ')}`) : null)),
    h('div.startsat-in',
      field({ label: 'Folder', error: wrong, help: 'A whole path on the computer that runs icebath, not on this one. Empty is the working folder of the profile.' }, (tied) => h('input.in', { ...tied, type: 'text', value: part('directory'), list: 'chat-folders', autocomplete: 'off', spellcheck: false, placeholder: '/home/you/project', oninput: (/** @type {any} */ e) => { part('directory').value = e.target.value } })),
      h('datalist', { id: 'chat-folders' }, each(folders, (f) => f, (f) => h('option', { value: f.peek() }))),
      input({ label: 'Title', value: part('title'), help: 'Empty lets icebath name it after your first message.' }),
      select({ label: 'Worktree', value: part('worktree'), help: () => (barred() ? 'This browser signed in with the password, and the server makes a worktree only for a client on its own computer. Open the web client from a terminal there to ask for one.' : 'A worktree is a folder and a branch of its own, so this conversation changes nothing under another one.'),
        options: () => [{ value: '', title: 'As the settings say' }, { value: 'yes', title: 'In a worktree of its own', off: barred() }, { value: 'no', title: 'In the folder itself' }] }),
      when(() => chat.start.value.worktree === 'yes' && !barred(), () => input({ label: 'Name of the worktree', value: part('name'), help: () => `Its branch is icebath/${chat.start.value.name.trim() || 'and a name the server makes up'}.` })),
      when(() => !wrong(), () => outcome(make)),
      h('div.row.acts', button({ title: 'Start it without a message', run: () => { const s = chat.start.peek(); if (s.directory.trim()) make.run(s, chat.profile, standing(() => shownIn(chat))); else chat.begin(() => {}) } }, { small: true, action: make }),
        when(set, () => button({ title: 'Clear', run: () => { make.clear(); chat.start.value = { directory: '', title: '', worktree: '', name: '' } } }, { small: true, kind: 'ghost' })))))
}

/** How many panes on screen show the line about an interrupted reply. */
let lines = 0
/** Tells the notices to keep clear of the line while it is on screen. */
function clearing() {
  lines++
  document.body.classList.add('lost-shown')
  onCleanup(() => { if (!--lines) document.body.classList.remove('lost-shown') })
}

/** The line over the field that offers to go on with a reply a stop of the server interrupted. @param {Chat} chat @returns {Child} */
export function lostLine(chat) {
  return untrack(() => {
    const { stored, lost } = keep(chat)
    onGone((ids) => { if (chat.id && ids.includes(chat.id)) chat.open({ id: '', profile: '' }) })
    reading(chat, stored)
    const drop = act('Discard the interrupted reply', (/** @type {{ id: string, profile: string }} */ s) => SessionService.Discard({ session: s.id, profile: s.profile }), (_, s) => { lost.reload(); changed([s.id]); return did() })
    const all = () => (chat.id && !chat.now.busy.value ? lost.value?.admissions ?? [] : [])
    const said = () => {
      const list = all(), one = list[list.length - 1]
      if (!one) return ''
      const at = one.started ?? one.created, today = at?.toDateString() === new Date().toDateString()
      const began = at ? ` after it began ${today ? 'at' : 'on'} ${whenOf(at)}` : ''
      return list.length > 1 ? `${list.length} replies were interrupted. The last one was to “${oneLine(one.text)}”${began}.` : `The reply to “${oneLine(one.text)}” was interrupted${began}.`
    }
    const broken = () => !!lost.error && !lost.error.lost && lost.error.code !== 'not_found'
    const shows = computed(() => chat.shown() && (all().length > 0 || broken()))
    effect(() => { if (shows.value) clearing() })
    const asked = signal(false)
    effect(() => { if (chat.now.busy.value || !chat.id) asked.value = false })
    return [
      when(() => all().length > 0, () => h('div.lostline', note('warn', h('div.row.apart', h('span.lost-said', { title: said }, said), h('div.row',
        button({ title: 'Continue', run: () => { asked.value = true; chat.say('/continue') } }, { small: true, disabled: () => asked.value }),
        button({ title: 'Discard', run: () => { drop.run({ id: chat.id, profile: chat.profile }) } }, { small: true, kind: 'ghost', action: drop }))), h('p.help', 'The conversation takes no message until you choose. Discard leaves the reply as it is.')), outcome(drop))),
      () => (broken() ? h('div.lostline', note('warn', 'Whether a reply was interrupted could not be read. ', lost.error?.message ?? '', ' ', h('button.link', { type: 'button', onclick: () => lost.reload() }, 'Try again'))) : null),
    ]
  })
}

/** Marks what the person sees as read, once for each new activity. @param {Chat} chat @param {import('./store.js').Facts['stored']} stored */
function reading(chat, stored) {
  const { mark } = deeds({ open: chat.open, shows: () => shownIn(chat) })
  let marked = ''
  effect(() => {
    const s = stored.value?.session
    if (!s?.unread || s.id !== chat.id || !chat.shown() || chat.mine() !== true || chat.now.busy.value || !chat.now.entries.value.length) return
    // One the person marked as unread stays so until something new is said in it.
    const key = `${s.id} ${s.updated?.getTime()} ${chat.now.entries.value.length}`
    if (marked === key) return
    marked = key
    untrack(() => { mark.run(s, { read: true }) })
  })
  effect(() => { const s = stored.value?.session; if (s && !s.unread) marked = `${s.id} ${s.updated?.getTime()} ${untrack(() => chat.now.entries.value.length)}` })
}
