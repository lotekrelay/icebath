// What somebody wrote, drawn as Markdown: a member of a room, a bot, an agent on another icebath. All of it is untrusted, so it goes through
// the one renderer that makes elements and never reads HTML.

import { h } from '../core/dom.js'
import { markdown } from '../ui/markdown.js'
import { openOutside } from '../shell/nav.js'

/** Text in Markdown. @param {string | (() => string)} text */
export const prose = (text) => markdown(text)

/** A sentence of the server with its web addresses as links, such as what a chat app asks the person to open. @param {string} text */
export const linked = (text) => text.split(/(https?:\/\/[^\s<>"']+[^\s<>"'.,;:!?)])/).map((part, i) => (i % 2
  ? h('a', { href: part, target: '_blank', rel: 'noreferrer', onclick: (/** @type {Event} */ e) => { e.preventDefault(); openOutside(part) } }, part) : part))
