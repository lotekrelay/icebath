// The message field with everything around it. The draft is chat.text and chat.more. Its subjects have files of their own: the text field
// (edit.js), completion (complete.js), attachments (attach.js), folded pastes (keep.js), the card of a link (preview.js), what was sent
// before (past.js), and what shows while another window holds the conversation (held.js).

import { choose, each, h, when } from '../../core/dom.js'
import { shownKey, useCommands } from '../../core/keys.js'
import { depth } from '../../core/router.js'
import { draft } from '../../core/store.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { Role } from '../../gen/sessions.js'
import { ask, want } from '../../link/desk.js'
import { did, worked } from '../../link/outcome.js'
import { drawer } from '../../shell/layout.js'
import { messageDraft } from '../../shell/nav.js'
import { icon } from '../../ui/icons.js'
import { overlays } from '../../ui/overlay.js'
import { button, iconButton, kbd, note, st } from '../../ui/parts.js'
import { isCommand } from '../chat.js'
import { unfold } from '../pasted.js'
import { attachments } from './attach.js'
import { completion } from './complete.js'
import { editor } from './edit.js'
import { heldField } from './held.js'
import { pastes } from './keep.js'
import { forget, remember, sent } from './past.js'
import { linkCard } from './preview.js'
import { whereOf } from './where.js'
import { apart, carry, commandOf, lineEnds, long, looksLikePath, whole } from './text.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../chat.js').More} More */
/** @typedef {import('../../core/dom.js').Child} Child */
/** How the person sends. other is the other way than Enter while a reply runs. @typedef {'enter' | 'other' | 'side' | 'background'} Wish */

/** More pages than a transcript has. */
const FARTHEST = 1 << 20

/**
 * @param {Chat} chat @param {{ over: Child, tools: Child }} o over stands above it. tools stand on its line of buttons.
 * @returns {Child}
 */
export function messageField(chat, { over, tools }) {
  const edit = editor({ text: chat.text, folds: () => chat.more.value.folds, ghost: () => menu.ghost.value, ontype: typed })
  /** Where the walk through what was sent stands: how many messages back, and the text as it was recalled. An edited one ends the walk. */
  const walk = signal({ id: '', profile: '', back: 0, text: '' })
  const recalled = () => walk.value.back > 0 && walk.value.id === chat.id && walk.value.profile === chat.profile && walk.value.text === chat.text.value
  const menu = completion(chat, edit, { quiet: recalled, run: () => send('enter') })
  const attach = attachments(chat, edit)
  const { view: foldsView, keep } = pastes(chat, edit)
  const card = linkCard(chat, edit)

  const busy = () => chat.busy()
  /** A draft that is a message of its own, rather than a new text for one that was written before. @param {More} m */
  const plain = (m) => !m.edits && !m.queued
  /** A line for a shell. Only the terminal runs those. */
  const bang = () => plain(chat.more.value) && chat.text.value.trimStart().startsWith('!')
  const something = () => !!chat.text.value.trim() || (plain(chat.more.value) && attach.staged.value.length > 0)

  // ---- the draft that waits aside ----

  // A draft that something else took the place of, such as a queued message that is edited, comes back once the field is empty again.
  /** @typedef {{ text: string, more: More | null }} Aside */
  const NOTHING = /** @type {Aside} */ ({ text: '', more: null })
  /** @param {string} id */
  const aside = (id) => draft(`message aside ${id}`, NOTHING)
  let last = { id: chat.id, text: chat.text.value, more: chat.more.value }
  effect(() => {
    const now = { id: chat.id, text: chat.text.value, more: chat.more.value }
    const sending = chat.out.value.some((s) => s.id === now.id && !s.quiet)
    untrack(() => {
      const was = last
      last = now
      if (was.id !== now.id) {
        // The conversation goes on under another ID, and its draft went along.
        if (aside(was.id).peek().text && was.text === now.text && !messageDraft(was.id).peek()) { aside(now.id).value = aside(was.id).peek(); aside(was.id).value = NOTHING }
      } else if (plain(was.more) && was.text.trim() && !plain(now.more)) { aside(now.id).value = { text: was.text, more: was.more }; return }
      const waits = aside(now.id).peek()
      if (waits.text && plain(now.more) && !now.text && !sending) { aside(now.id).value = NOTHING; chat.text.value = waits.text; if (waits.more) chat.more.value = waits.more; edit.toEnd() }
    })
  })

  /** @param {string} text */
  function typed(text) {
    const m = untrack(() => chat.more.value)
    // A request ID stands for one text, and the server takes no second one under it.
    if (m.key || (!text && m.why)) chat.more.value = { ...m, key: '', why: text ? m.why : '' }
  }

  // ---- what was sent before ----

  /** Goes by messages back, or forward when negative. Forward past the newest brings the draft back. @param {number} by */
  function recall(by) {
    const past = untrack(() => sent(chat.profile)), back = untrack(recalled) ? walk.peek().back : 0, to = back + by
    if (to < 0 || to > past.length || to === back) return false
    showSent(to ? past[past.length - to] : null, to)
    return true
  }
  /** @param {import('./past.js').Sent | null} s @param {number} back */
  function showSent(s, back) {
    const now = { text: chat.text.value, more: chat.more.value }
    if (!untrack(recalled) && plain(now.more) && now.text.trim()) aside(chat.id).value = now
    const keeps = { ...now.more, key: '', why: '' }
    if (!s) { walk.value = { id: '', profile: '', back: 0, text: '' }; chat.text.value = ''; chat.more.value = { ...keeps, folds: [] }; edit.toEnd(); return }
    walk.value = { id: chat.id, profile: chat.profile, back, text: s.text }
    chat.more.value = { ...keeps, folds: s.folds }
    chat.text.value = s.text
    edit.toEnd()
  }

  /** What is open in place of the completions: the ways to attach, a path to type, or what was sent before. */
  const tray = signal(/** @type {'' | 'attach' | 'path' | 'past'} */ (''))
  const closeTray = () => { tray.value = ''; edit.focus() }

  // ---- sending ----

  /** A message that goes once what it waits for is there: whether this window may write, an attachment, or a paste that becomes a file. */
  const waits = signal(/** @type {{ from: import('./where.js').Where, wish: Wish, failed: number } | null} */ (null))
  /** Whether a message waits in the conversation that shows. */
  const waiting = () => { chat.id; chat.profile; return !!waits.value && waits.value.from.shows() }
  const early = () => attach.busy() || keep.pending.value || chat.begins.pending.value || chat.mine() === undefined
  effect(() => {
    const w = waits.value
    // It goes only in the conversation and the profile it was written in, under the session that one has by now.
    chat.id; chat.profile
    if (!w || early() || !w.from.shows()) return
    untrack(() => {
      waits.value = null
      // A message whose attachment failed stays, so it does not go out without it.
      if (attach.failed() <= w.failed && worked(keep.outcome.peek() ?? did())) send(w.wish)
    })
  })

  /** @param {Wish} wish @param {{ words?: boolean }} [o] words sends a text that begins with ! as a message. */
  function send(wish, { words = false } = {}) {
    const text = chat.text.value, m = chat.more.value, own = plain(m)
    if (!text.trim() && !(own && (attach.staged.value.length || attach.busy()))) return edit.focus()
    if (chat.mine() === false) return
    if (early()) { waits.value = { from: whereOf(chat), wish, failed: attach.failed() }; return }
    const full = unfold(text, m.folds), files = attach.staged.value
    if (own && bang() && !words && (wish === 'enter' || wish === 'other')) return
    /** @type {import('../chat.js').Way | undefined} */
    let way
    /** @type {{ text?: string, shown?: string, staged?: string[] }} */
    let also = {}
    if (own && (wish === 'side' || wish === 'background')) { if (!text.trim()) return; way = wish }
    else if (own && isCommand(text)) {
      const { command, argument } = commandOf(menu.commands(), text.trim())
      // A command that lacks what it needs stays, with room for it.
      if (command?.argumentRequired && !argument.trim()) { edit.focus(); if (!text.endsWith(' ')) edit.replace(text.length, text.length, ' '); return }
    } else if (own) {
      if (files.length) also = { text: carry(full, files), shown: carry(text, files), staged: files.map((s) => s.id) }
      // Only a message carries attachments, so one that has some goes the way Enter sends it.
      else if (wish === 'other' && busy()) { if (chat.handling() === 'interrupt') also = { text: `/queue add ${full}`, shown: text }; else way = 'redirect' }
    }
    if (text.trim()) remember(chat.profile, { text, folds: m.folds })
    walk.value = { id: '', profile: '', back: 0, text: '' }
    attach.clear()
    keep.clear()
    if (tray.peek()) tray.value = ''
    chat.sendDraft(way, also)
    edit.focus()
    chat.log.end()
  }

  // ---- keys ----

  /** Whether Esc would stop the reply now, which is the last thing it does. */
  const escStops = () => busy() && plain(chat.more.value) && !chat.panel.value && depth.value === 0 && !overlays.value.length && !drawer.value && !tray.value && !waiting() && !menu.menu.value.offers.length && chat.active()

  /** @param {KeyboardEvent} e @returns {boolean} Whether the key was taken. */
  function onkey(e) {
    if (menu.onkey(e)) return true
    const mod = e.ctrlKey || e.metaKey, bare = !mod && !e.altKey && !e.shiftKey
    switch (e.key) {
      case 'Enter':
        if (!bare) return false
        if (!e.repeat) send('enter')
        return true
      case 'ArrowUp': return bare && (!edit.text || recalled()) && edit.lines().first && recall(1)
      case 'ArrowDown': return bare && recalled() && edit.lines().last && recall(-1)
      case 'PageUp': case 'PageDown':
        if (!bare || edit.scrolls()) return false
        chat.log.scroll(e.key === 'PageUp' ? -1 : 1)
        return true
      case 'Home': case 'End':
        if (!mod || e.altKey || e.shiftKey || edit.scrolls()) return false
        if (e.key === 'Home') chat.log.scroll(-FARTHEST)
        else chat.log.end()
        return true
      case 'Escape':
        if (!bare) return false
        if (tray.value) { closeTray(); return true }
        if (waiting()) { waits.value = null; return true }
        return false
      case 'Backspace':
        if (!bare || e.repeat || edit.text || !attach.count()) return false
        attach.last()
        return true
    }
    return false
  }

  // ---- what is pasted and dropped ----

  /** Puts a text in at the caret. A long one folds to a label. @param {string} raw */
  function put(raw) { const text = lineEnds(raw); edit.focus(); edit.insert(long(text) ? chat.fold(text) : text) }
  /** A path that was pasted before the conversation has begun. It is offered, since looking at it begins one. */
  const path = signal('')

  /** @param {ClipboardEvent} e */
  function onpaste(e) {
    const data = e.clipboardData
    if (!data) return
    const text = data.getData('text/plain'), trimmed = text.trim(), files = [...data.files]
    // Some programs put a picture of the text beside it, and some the name of a file beside the file.
    if (files.length && (!trimmed || trimmed.split(/\r?\n/).every((l) => files.some((f) => l.endsWith(f.name))))) { e.preventDefault(); attach.takeFiles(data); return }
    const [, type, code] = /^data:(image\/[\w.+-]+);base64,([A-Za-z0-9+/=\s]+)$/.exec(trimmed) ?? []
    if (type) {
      e.preventDefault()
      const raw = atob(code.replace(/\s/g, '')), bytes = Uint8Array.from(raw, (c) => c.charCodeAt(0))
      attach.addFiles([new File([bytes], `pasted.${type.slice(6).replace(/\W.*$/, '')}`, { type })])
      return
    }
    const first = !edit.text.trim()
    if (long(lineEnds(text))) { e.preventDefault(); put(text) }
    else if (first && looksLikePath(trimmed)) { if (chat.id) queueMicrotask(() => setTimeout(() => attach.addText(trimmed))); else path.value = trimmed }
  }

  /** What is being dragged over the conversation. */
  const over_ = signal(/** @type {'' | 'files' | 'text'} */ (''))
  /** @type {HTMLElement} */
  let composer
  const pane = () => composer?.closest('.pane') ?? composer
  const dragged = (/** @type {DragEvent} */ e) => (e.dataTransfer?.types.includes('Files') ? 'files' : e.dataTransfer?.types.includes('text/plain') ? 'text' : '')
  /** @param {DragEvent} e */
  function ondrag(e) {
    if (!untrack(chat.shown) || !(e.target instanceof Node)) return
    const what = dragged(e), here = pane()?.contains(e.target), may = untrack(() => chat.mine()) !== false
    // A file that is dropped beside the target would open in place of the page.
    if (what === 'files') { e.preventDefault(); if (e.dataTransfer && e.type !== 'drop') e.dataTransfer.dropEffect = here && may ? 'copy' : 'none' }
    if (e.type === 'drop') {
      over_.value = ''
      if (!here || !may || !e.dataTransfer) return
      if (what === 'files') { attach.takeFiles(e.dataTransfer); edit.focus(); return }
      const text = e.dataTransfer.getData('text/plain')
      if (what !== 'text' || !composer.contains(e.target)) return
      // The browser puts other text in where it is dropped.
      if (long(lineEnds(text)) || looksLikePath(text) || e.target !== edit.el) { e.preventDefault(); put(text) }
      if (looksLikePath(text) && !long(lineEnds(text))) attach.addText(text.trim())
      return
    }
    over_.value = here && may && (what === 'files' || (what === 'text' && composer.contains(e.target))) ? /** @type {'files' | 'text'} */ (what) : ''
  }
  /** @param {DragEvent} e */
  const onleave = (e) => { if (!e.relatedTarget) over_.value = '' }
  for (const type of ['dragenter', 'dragover', 'drop']) document.addEventListener(type, /** @type {any} */ (ondrag))
  document.addEventListener('dragleave', onleave)
  onCleanup(() => { for (const type of ['dragenter', 'dragover', 'drop']) document.removeEventListener(type, /** @type {any} */ (ondrag)); document.removeEventListener('dragleave', onleave) })
  effect(() => { if (!chat.text.value.includes(path.value)) path.value = '' })

  // ---- the words around the field ----

  /** What Enter does right now, empty while it does nothing. */
  function enters() {
    const m = menu.menu.value
    if (waiting()) return ''
    if (m.offers.length && m.at >= 0) return m.refs ? 'puts it in' : m.command && !words.value.spaced && !m.command.argumentRequired ? `runs /${m.command.name}` : 'puts it in'
    if (bang() || !something()) return ''
    // A message with an image never steers. It waits for the reply to end.
    if (busy() && plain(chat.more.value) && !isCommand(chat.text.value) && chat.handling() === 'steer' && attach.staged.value.some((s) => s.kind === 'image')) return 'queues it'
    return chat.enterDoes()
  }
  /** Whether Enter takes an offer of the list. Otherwise it does what the main button does, which then carries the key and the sentence. */
  const offered = () => { const { offers, at } = menu.menu.value; return offers.length > 0 && at >= 0 && !waiting() }
  const words = computed(() => commandOf(menu.commands(), chat.text.value.startsWith('/') ? chat.text.value : ''))
  /** What the other way does, empty while there is none. */
  const other = () => (!busy() || !plain(chat.more.value) || isCommand(chat.text.value) || bang() || attach.staged.value.length ? '' : chat.handling() === 'interrupt' ? 'queues it' : 'corrects the reply now')

  /** One line about the draft as it is, empty when there is nothing to know. */
  function tells() {
    const m = chat.more.value, now = menu.menu.value, state = chat.now.state.value
    if (waiting()) return attach.busy() ? 'It goes out once the attachment is there. Esc keeps it here.' : keep.pending.value ? 'It goes out once the paste is in its file. Esc keeps it here.' : 'It goes out once the server says that this window may write here. Esc keeps it here.'
    if (now.trouble && words.value.command === null && (chat.text.value.startsWith('/') || now.refs)) return `No completions. ${now.trouble}`
    if (menu.kind()) return menu.kind()
    if (m.queued) return 'This changes a queued message. Esc leaves it as it was.'
    if (m.edits) return `Sending this message again takes back ${after(m.edits)}. Esc leaves everything as it is.`
    const command = now.command
    if (command) {
      // The list shows the command it is about by itself.
      const how = now.at >= 0 && !words.value.spaced ? [] : [`/${command.name} ${command.usage}`.trim(), command.help]
      if (busy() && command.busy === 'idle') how.push('It runs only once the reply is done.')
      if (busy() && command.busy === 'stop') how.push('It stops the reply first.')
      if (how.length) return how.filter(Boolean).join('   ')
    }
    if (recalled()) return `Message ${walk.value.back} of ${sent(chat.profile).length} you sent from this browser, the newest first.`
    if (state?.model && !state.images && attach.staged.value.some((s) => s.kind === 'image')) return 'The model here takes no images. Another one can be picked for this conversation.'
    if (busy() && attach.staged.value.length && chat.handling() !== 'interrupt') return 'It goes after this reply, since it carries an attachment.'
    return ''
  }
  /** How much goes with an earlier message when it is sent again. @param {number} message */
  function after(message) {
    const all = chat.now.entries.value, at = all.findIndex((e) => e.message?.id === message)
    const n = at < 0 ? 0 : all.slice(at + 1).filter((e) => e.message?.role === Role.USER).length
    return at < 0 ? 'everything after it' : n ? `its reply and the ${n === 1 ? 'message' : `${n} messages`} after it` : 'its reply'
  }
  const unready = () => (chat.knobs.value && !chat.knobs.value.ready ? chat.knobs.value.unready : '')
  const connect = () => { const from = whereOf(chat); want('model', untrack(unready)).then(() => { if (from.shows()) edit.focus() }) }
  const placeholder = () => (!busy() ? (matchMedia('(max-width: 700px)').matches ? 'Message, / for commands, @ for files' : 'Message, / for commands, @ for files and more') : { steer: 'Steer the reply', interrupt: 'Write, and the reply stops for it' }[chat.handling()] ?? 'Write what comes next')

  const notes = () => [
    when(() => !!chat.more.value.why, () => h('div.why', { role: 'alert' }, st('fail', 'Not sent', { bare: true }), h('span.grow', () => chat.more.value.why), () => (unready() ? button({ title: 'Connect a model', run: connect }, { small: true }) : null))),
    // The start of a new conversation says it by itself until something is typed.
    when(() => !chat.more.value.why && !!unready() && (!!chat.id || something()), () => h('div.why.warn', { role: 'status' }, st('warn', 'No model', { bare: true }), h('span.grow', unready), button({ title: 'Connect a model', run: connect }, { small: true }))),
    when(() => !!chat.taken.value.trim(), () => note('', h('div.row', h('span.grow', 'This went back with what you undid: ', h('q.taken', { title: chat.taken }, chat.taken)),
      button({ title: 'Put it in the field', run: () => { const t = chat.taken.value, has = chat.text.value; if (has.trim()) { edit.focus(); edit.replace(0, 0, `${t}\n\n`) } else chat.write(t); chat.taken.value = '' } }, { small: true }), iconButton('close', 'Leave it', () => { chat.taken.value = ''; edit.focus() })))),
    when(bang, () => note('warn', h('div.row', h('span.grow', 'A line that begins with ! runs in a shell, and only the terminal runs those.'), button({ title: 'Send it as a message', run: () => send('enter', { words: true }) }, { small: true }),
      chat.id ? button({ title: 'Lines that ran', run: () => chat.show('lines', '') }, { small: true, kind: 'ghost' }) : null))),
    when(() => !!path.value, () => note('', h('div.row', h('span.grow', 'This looks like a path. If it is on the server\'s computer, the message can carry what is there.'),
      button({ title: 'Attach it', run: () => { attach.addText(path.value); path.value = ''; edit.focus() } }, { small: true }), iconButton('close', 'Leave it as text', () => { path.value = ''; edit.focus() })))),
    card,
  ]

  // ---- what opens above the field ----

  /** @type {HTMLInputElement} */
  let picker
  /** @param {KeyboardEvent} e */
  const shuts = (e) => { if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); closeTray() } }
  const attachTray = () => h('div.slash.tray1', { role: 'menu', 'aria-label': 'Attach', 'data-rows': '', onkeydown: shuts }, [
    { title: 'Files of this computer', about: 'Or drop them anywhere on the conversation', run: () => { closeTray(); picker.click() } },
    { title: 'The image on the clipboard', about: 'Pasting it into the field does the same', key: 'Alt+I', run: () => { closeTray(); attach.clipboard() } },
    { title: 'A file on the server\'s computer', about: 'By its path', run: () => { tray.value = 'path' } },
    { title: 'The image on the clipboard of the server\'s computer', about: 'For a server on this computer', run: () => { closeTray(); attach.theirs() } },
  ].map((c, i) => h('button.o', { type: 'button', role: 'menuitem', 'data-row': '', tabindex: i ? -1 : 0, onclick: c.run }, h('span', c.title), h('span.help', c.about), c.key ? kbd(c.key) : h('span'))))
  function pastTray() {
    const q = signal('')
    const found = computed(() => { const w = q.value.trim().toLowerCase(); return sent(chat.profile).map((s, i, all) => ({ s, back: all.length - i })).filter(({ s }) => !w || whole(s).toLowerCase().includes(w)).reverse().slice(0, 50) })
    /** @type {HTMLElement} */
    let list
    const first = () => /** @type {HTMLElement | null} */ (list.querySelector('[data-row]'))?.focus()
    return h('div.slash.tray1', { role: 'group', 'aria-label': 'Messages you sent', onkeydown: shuts },
      h('div.row.find', h('input.in', { 'aria-label': 'Find a message you sent', placeholder: 'Find a message you sent', value: q, spellcheck: false, oninput: (/** @type {any} */ e) => { q.value = e.target.value },
        onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'ArrowDown') { e.preventDefault(); first() } if (e.key === 'Enter' && found.value.length) { e.preventDefault(); closeTray(); showSent(found.value[0].s, found.value[0].back) } } }),
        button({ title: 'Clear them', danger: true, run: async () => { const { profile } = whereOf(chat); if (await ask({ title: 'Clear the messages you sent?', text: 'This browser forgets them, so the arrow keys and this search find nothing. The conversations keep everything.', yes: 'Clear them', danger: true })) { forget(profile); closeTray() } } }, { small: true, kind: 'ghost', disabled: () => !sent(chat.profile).length })),
      h('div.sentlist', { ref: (/** @type {any} */ x) => { list = x }, 'data-rows': '', role: 'listbox', 'aria-label': 'Messages you sent' }, each(found, (f) => f.back, (f) => h('button.o', { type: 'button', role: 'option', 'data-row': '', tabindex: -1, onclick: () => { closeTray(); showSent(f.peek().s, f.peek().back) } }, h('span', f.peek().s.text))),
        () => (found.value.length ? null : h('p.help.pad', sent(chat.profile).length ? 'No message you sent has these words.' : 'What you send from this browser is kept here, on this computer alone.'))))
  }
  /** @param {'attach' | 'path' | 'past'} what */
  function open(what) {
    tray.value = tray.peek() === what ? '' : what
    if (tray.peek()) queueMicrotask(focusTray)
    else edit.focus()
  }
  const focusTray = () => { const el = /** @type {HTMLElement | null} */ (composer?.querySelector('.tray1 input,.tray input,.tray1 [data-row]')); el?.focus() }
  effect(() => { if (tray.value === 'path') queueMicrotask(focusTray) })
  // Going to another conversation closes what was open for this one.
  effect(() => { chat.id; chat.profile; untrack(() => { tray.value = '' }) })

  useCommands(() => (chat.mine() === false ? [] : [
    { title: 'Send it the other way', about: 'steer redirect queue correct', key: 'Alt+Enter', group: 'Message', when: () => busy(), run: () => send('other') },
    { title: 'Ask it beside the conversation', about: 'side question btw', key: 'Alt+X', group: 'Message', run: () => send('side') },
    { title: 'Have it done in the background', about: 'task', key: 'Alt+Z', group: 'Message', run: () => send('background') },
    { title: 'Attach the image on the clipboard', about: 'paste picture screenshot', key: 'Alt+I', group: 'Message', run: () => { edit.focus(); attach.clipboard() } },
    { title: 'Attach', about: 'files image pdf upload path', group: 'Message', run: () => open('attach') },
    { title: 'Messages you sent', about: 'history recall earlier prompts', group: 'Message', run: () => open('past') },
    ...(attach.count() > 1 ? [{ title: 'Take every attachment off', group: 'Message', run: () => { attach.allOff() } }] : []),
  ]), { shown: chat.active })

  chat.field = {
    focus: () => { if (chat.mine() === false) /** @type {HTMLElement | null} */ (composer?.querySelector('[data-focus]'))?.focus(); else edit.focus() },
    insert: (text, o) => {
      const { from, to } = edit.at()
      edit.insert(o?.apart ? apart(text, edit.text.slice(0, from), edit.text.slice(to)) : text)
    },
  }

  const sendLabel = () => { const now = busy() && plain(chat.more.value) && !isCommand(chat.text.value); return chat.more.value.queued ? 'Save' : now ? { steer: 'Steer', interrupt: 'Stop and send' }[chat.handling()] ?? 'Queue' : 'Send' }
  const field = () => [
    notes(),
    choose(() => tray.value, (t) => (t === 'attach' ? attachTray() : t === 'path' ? attach.pathForm(closeTray) : t === 'past' ? pastTray() : menu.view())),
    h('div.box', attach.view(), foldsView(),
      h('div.t', h('span', icon('prompt')), edit.view({
        'aria-label': 'Message', 'data-focus': true, placeholder, enterkeyhint: 'send', 'aria-autocomplete': 'list', 'aria-controls': menu.id,
        'aria-activedescendant': () => { const { at, offers } = menu.menu.value; return offers.length && at >= 0 ? `${menu.id}-${at}` : null },
        onpaste, onkeydown: (/** @type {KeyboardEvent} */ e) => {
          // Enter that ends a composition belongs to the input method. Some browsers send it after the composition with this code.
          if (e.isComposing || e.keyCode === 229 || e.defaultPrevented) return
          if (onkey(e)) { e.preventDefault(); e.stopPropagation() }
        },
      })),
      when(() => !!tells(), () => h('p.tells', { title: tells }, tells, () => (recalled() ? h('button.link', { type: 'button', onclick: () => open('past') }, 'Find one') : null))),
      // While a reply runs the line has two buttons more, and typing @ does what the one for references does.
      h('div.b', h('div.tools', button({ title: 'Attach', run: () => open('attach') }, { small: true, kind: 'ghost' }), when(() => !busy(), () => button({ title: '@ Reference', run: refer }, { small: true, kind: 'ghost', class: 'refer' })), tools),
        h('div.ends', when(offered, () => h('span.enters', () => (edit.focused.value ? `Enter ${enters()}` : ''))),
          when(() => !!other(), () => h('button.btn.sm', { type: 'button', disabled: () => !something(), title: shownKey('Alt+Enter'), onclick: () => send('other') }, () => (chat.handling() === 'interrupt' ? 'Queue it' : 'Correct it now'), () => (edit.focused.value ? kbd('Alt+Enter') : null))),
          when(busy, () => button({ title: 'Stop', run: () => { chat.stop(); edit.focus() } }, { small: true, action: chat.stops, label: ['Stop', () => kbd(escStops() ? 'Escape' : 'Ctrl+.')] })),
          h('button.btn.sm.go', { type: 'button', disabled: () => !something() || bang(), title: () => (enters() && !offered() ? `Enter ${enters()}` : null), onclick: () => send('enter') }, sendLabel, () => (edit.focused.value && enters() && !offered() ? kbd('Enter') : null))))),
    h('input', { type: 'file', multiple: true, hidden: true, 'aria-label': 'Files to attach', ref: (/** @type {any} */ x) => { picker = x }, onchange: (/** @type {any} */ e) => { attach.addFiles([...e.target.files]); e.target.value = ''; edit.focus() } }),
  ]
  /** Begins a reference at the caret, which opens the list of them. */
  function refer() {
    edit.focus()
    const before = edit.text.slice(0, edit.el?.selectionStart ?? 0)
    edit.insert(before && !/[\s([{]$/.test(before) ? ' @' : '@')
  }

  return [
    h('div.dropping', { hidden: () => over_.value !== 'files', 'aria-hidden': 'true' }, h('div.brackets.ice', h('b', 'Drop to attach'), h('span.help', 'The next message carries it.'))),
    h('div.composer', { ref: (/** @type {any} */ x) => { composer = x }, class: { over: () => over_.value !== '' } }, over, choose(() => (chat.mine() === false ? `held ${chat.id}` : ''), (is) => (is ? heldField(chat, untrack(() => chat.id)) : field()))),
  ]
}
