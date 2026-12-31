// Sending a message to a chat of an app, such as to test it, and reacting to one there.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { draft } from '../core/store.js'
import { MessagingService } from '../gen/plugins_messaging.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, partly } from '../link/outcome.js'
import { area, form, input, select } from '../ui/fields.js'
import { note, show } from '../ui/parts.js'
import { switchLine } from './forms.js'
import { State } from './chatapps.js'

/** @typedef {import('./chatapps.js').App} App */

const OTHER = 'other'

/** @param {() => App} a */
export function sending(a) {
  const { name, title } = untrack(a)
  // The server knows the chats of an app only while it is connected.
  const targets = load(() => (a().state === State.CONNECTED ? MessagingService.Targets({ platform: name }) : null), { name: `Where ${title} can send` })
  const to = signal(''), typed = signal(''), text = draft(`send ${name}`, ''), subject = signal(''), mentions = signal('')
  const target = () => (to.peek() === OTHER ? `${name}:${typed.peek().trim()}` : to.peek())
  /** The message sent last, which a reaction goes to unless another is named. */
  const last = signal('')
  const send = act('Send the message', () => MessagingService.Send({ target: target(), message: text.peek(), subject: subject.peek().trim(), mentions: mentions.peek().split(/[\n,]/).map((x) => x.trim()).filter(Boolean) }), (r) => {
    if (stayed()) { text.value = ''; last.value = r.messageId }
    const said = `It is sent to ${r.home ? `the home chat of ${title}` : r.target}.${r.mirrored ? ' The conversations of that chat know about it.' : ''}`
    return r.dropped.length ? partly(said, { detail: r.dropped }) : did(said)
  })
  const emoji = signal('👍'), message = signal(''), remove = signal(false)
  const react = act('React', () => MessagingService.React({ target: target(), messageId: message.peek().trim() || last.peek(), emoji: emoji.peek().trim(), remove: remove.peek() }), (_) => did(remove.peek() ? 'The reaction is gone.' : 'The reaction is there.'))
  const known = () => targets.value?.targets.filter((t) => t.platform === name) ?? []
  effect(() => { const all = known(); if (targets.value && !untrack(() => to.value)) to.value = all.find((t) => t.home)?.target ?? all[0]?.target ?? OTHER })
  const where = () => [select({ label: 'To', value: to, options: () => [...known().map((t) => ({ value: t.target, title: [t.name || t.target, t.topic].filter(Boolean).join(', '), badge: t.home ? 'home chat' : t.kind })), { value: OTHER, title: 'Another chat' }] }),
    when(() => to.value === OTHER, () => input({ label: 'Chat', value: typed, help: 'The ID of the chat, or # and the name of a channel. Put :thread after it for a thread.' }))]
  return h('div.pad.stack', () => (a().state === State.CONNECTED ? null : note('warn', `${title} is not connected, so a message does not go out now.`)),
    show(targets, () => [
      form({ action: send, submit: 'Send it', ready: () => !!text.value.trim() && (to.value !== OTHER || !!typed.value.trim()), run: () => send.run() }, where(),
        area({ label: 'Message', value: text, rows: 4, help: ['Markdown works. A line such as ', h('code', 'MEDIA:/folder/picture.png'), ' sends a file of the server\'s computer along.'] }),
        h('details', h('summary', 'More choices'), h('div.stack', input({ label: 'First line', value: subject, help: 'Stands above the message, such as the title of an alert.' }), input({ label: 'Mention', value: mentions, help: 'Names, handles or IDs in the app, with commas between them.' })))),
      h('details', h('summary', 'React to a message there'), form({ action: react, submit: 'React', ready: () => !!emoji.value.trim() && (to.value !== OTHER || !!typed.value.trim()), run: () => react.run() },
        input({ label: 'Emoji', value: emoji, help: 'The emoji, or its name where the app uses names, such as thumbsup.' }), input({ label: 'Message ID', value: message, help: () => (last.value ? 'Empty takes the message you sent last.' : 'Empty takes the latest message of a person in that chat.') }), switchLine('Take it away', 'Removes the reaction instead of adding it.', () => remove.value, (on) => { remove.value = on }))),
    ], { what: `Where ${title} can send`, idle: () => h('p.help', 'What you typed is kept until it is.') }))
}
