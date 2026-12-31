// What several pages of the Toolbox share.

import { h, when } from '../core/dom.js'
import { SignIn } from '../gen/webapp.js'
import { settingsForm } from '../settingsform/form.js'
import { webapp } from '../shell/arrival.js'
import { markdown } from '../ui/markdown.js'
import { note } from '../ui/parts.js'

/** @typedef {import('../core/dom.js').Child} Child */

/**
 * Text that a tool, an MCP server, a web page, a skill, an extension or a model wrote, drawn as Markdown. It is untrusted: HTML in it is text, nothing
 * in it is loaded, and a link shows where it leads. Every page shows such text with this, or with verbatim where it is not Markdown.
 * @param {string | (() => string)} text
 * @returns {Child}
 */
export const written = (text) => h('div.written', markdown(text))

/**
 * Untrusted text whose lines have to stay as they came, such as what was said in a meeting or what a program printed. It is only ever text.
 * @param {string | (() => string)} text
 * @returns {Child}
 */
export const verbatim = (text) => h('div.prose.pre.written', text)

/**
 * The way on when the server refused something because this browser signed in with the password: the server treats it as another computer, wherever
 * it is. It stands under the refusal, which is shown in the server's own words.
 * @param {() => (import('../link/refusal.js').Refusal | null | undefined)[]} errors The errors of the reads and the actions it stands for.
 */
export function terminalWay(errors) {
  return when(() => errors().some((e) => e?.code === 'permission_denied'), () => {
    const state = webapp()
    return when(() => state.value?.browsers.find((b) => b.current)?.signIn === SignIn.PASSWORD, () => note('',
      h('strong', 'Open this page from the terminal'), h('p.help', 'This browser signed in with the password, so the server treats it as another computer. Run ', h('code', 'icebath'),
        ' on the server\'s computer and choose ', h('b', 'Open in browser'), ' there. The browser it opens may do this.')))
  })
}

/**
 * The settings a page is the home of, as one of its tabs. Which those are is what the page claims in place.js.
 * @param {import('../shell/registry.js').Visit} visit
 */
export const settingsTab = (visit) => ({ value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) })
