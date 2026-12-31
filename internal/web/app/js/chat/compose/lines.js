// The shell lines that ran in the conversation, each with its output and how it ended. They are run from the terminal.

import { choose, each, h } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { LineService } from '../../gen/plugins_lines.js'
import { load } from '../../link/load.js'
import { moment, when as time } from '../../ui/format.js'
import { code, empty, show, st } from '../../ui/parts.js'

/** @typedef {import('../../gen/plugins_lines.js').Line} Line */

/** How often the lines are read again while they show, since no stream tells of a new one. */
const EVERY = 3000

/** @type {import('../part.js').Panel} */
export const linesPanel = { title: 'Shell lines', about: 'commands output exit code !', view }

/** How a line went. @param {Line} l @returns {[import('../../ui/parts.js').Mark, string]} */
function ended(l) {
  if (l.stopped) return ['off', 'stopped']
  if (l.error) return ['fail', l.error]
  if (l.code === 124) return ['fail', 'ran too long, exit code 124']
  return l.code ? ['fail', `exit code ${l.code}`] : ['done', 'exit code 0']
}

/** Output without what only a terminal understands: colors, cursor moves and titles. A line that was written over shows as it was last. @param {string} text */
const readable = (text) => text.replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[@-_]/g, '').split('\n').map((l) => l.replace(/\r+$/, '').split('\r').at(-1)).join('\n').replace(/[^\S\n]+$/gm, '').trimEnd()

/** @param {import('../chat.js').Chat} chat */
function view(chat) {
  const lines = load(() => (chat.id ? LineService.List({ sessionId: chat.id, profile: chat.profile }) : null), { every: EVERY, name: 'The shell lines' })
  const how = () => h('p.help', 'Lines that begin with ! are run from the terminal, in the folder of the conversation. The agent does not see them.')
  const none = () => empty('No shell lines', how())
  return h('div.lines', show(lines, (now) => {
    /** The newest first, each named by its place in the record. */
    const all = computed(() => now().lines.map((l, n) => ({ l, n })).reverse())
    const open = signal(-1)
    const at = () => (all.value.some((x) => x.n === open.value) ? open.value : all.value[0]?.n ?? -1)
    return choose(() => all.value.length > 0, (some) => (!some ? none() : [
      h('div.pad', how()),
      h('div.lrows', { 'data-rows': '', role: 'listbox', 'aria-label': 'Shell lines', 'data-focus': true }, each(all, (x) => x.n, (x) => h('button.lrow', {
        type: 'button', 'data-row': '', role: 'option', tabindex: -1, 'aria-selected': () => String(at() === x.value.n), onfocus: () => { open.value = x.peek().n }, onclick: () => { open.value = x.peek().n },
      }, () => st(...ended(x.value.l), { bare: true }), h('span.clip', { title: x.peek().l.command }, x.peek().l.command), h('time', time(x.peek().l.time))))),
      choose(at, (n) => {
        const l = all.peek().find((x) => x.n === n)?.l
        if (!l) return null
        const text = readable(l.output)
        return h('div.line1', h('div.cmdline', l.command), h('p.help', st(...ended(l)), ` ${moment(l.time)}, in `, h('span.mono', l.folder)),
          l.cut ? h('p.help', 'Only the end of the output is kept.') : null,
          text ? code(text, { label: `Output of ${l.command}` }) : h('p.help', 'It wrote nothing.'))
      }),
    ]))
  }, { what: 'The shell lines', idle: none }))
}
