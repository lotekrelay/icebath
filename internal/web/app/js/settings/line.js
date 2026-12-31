import { h } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { openLine } from '../shell/nav.js'
import { button } from '../ui/parts.js'

/** A button for what the server names as a command line: it opens the page that has it, and says the line where none has. @param {string} title @param {string} line @param {() => void} [opened] */
export function lineButton(title, line, opened) {
  const why = signal(false)
  return h('div.row', button({ title, run: () => { if (openLine(line)) opened?.(); else why.value = true } }), () => (why.value ? h('span.help', 'Send ', h('code', `/${line.replace(/^\//, '')}`), ' in a conversation to do this.') : null))
}
