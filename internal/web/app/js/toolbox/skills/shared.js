// What the parts of the page Skills share: the list of the profile's skills, the lines a hub operation writes, a difference as the server sends
// it, and how a skill stands.

import { each, h, when } from '../../core/dom.js'
import { arrive } from '../../core/focus.js'
import { effect, root } from '../../core/signal.js'
import { SkillsService, Tone } from '../../gen/plugins_skills.js'
import { task } from '../../link/act.js'
import { here } from '../../link/here.js'
import { load } from '../../link/load.js'
import { verbatim, written } from '../parts.js'

/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('../../gen/plugins_skills.js').Skill} Skill */
/** @typedef {{ text: string, tone: string }} Line */

/** The kind of client this is, by the name the server lists it under among the surfaces. */
export const HERE = 'webapp'

/** The skills of the profile for the whole window, for the page and for the number beside it. @type {import('../../link/load.js').Source<import('../../gen/plugins_skills.js').ListResponse> | null} */
let one = null
export const known = () => (one ??= root(() => load(() => SkillsService.List({ surface: HERE }), { topics: ['skills'], name: 'The skills' })))

/** The number beside the page: the changes that wait for the person, else how many skills there are. */
export const counted = () => { const now = known().value; return now ? (now.waiting ? { n: now.waiting, need: true } : { n: now.skills.length }) : null }

/** How a skill stands, as a mark. The word is Skill.shown. @param {Skill} s @returns {import('../../ui/parts.js').Mark} */
export const markOf = (s) => (s.essential ? 'on' : s.enabled && !s.disabledOn.includes(HERE) ? 'ok' : 'off')

const sources = /** @type {Record<string, string>} */ ({
  builtin: 'comes with icebath', hub: 'installed from the hub', local: 'made in this profile', project: 'from a project folder', create_dir: 'made in this profile', external: 'from another folder', plugin: 'from an extension',
})
/** Where a skill comes from, in words. @param {string} source */
export const sourceOf = (source) => sources[source] ?? source

/** The looks of a line. The curator's tones have the same names as the hub's. */
const tones = /** @type {Record<string, string>} */ ({
  [Tone.DETAIL]: 'detail', [Tone.GOOD]: 'good', [Tone.WARN]: 'warn', [Tone.BAD]: 'bad', [Tone.HEADING]: 'heading', [Tone.NOTE]: 'noted',
})

/** The lines a running operation wrote. It stays at the end unless the person scrolled up. @param {() => readonly Line[]} lines @param {string} label */
export function log(lines, label) {
  return h('div.hublog', { role: 'log', tabindex: 0, 'aria-label': label, ref: (/** @type {HTMLElement} */ el) => {
    effect(() => {
      lines()
      const end = el.scrollHeight - el.scrollTop - el.clientHeight < 30
      queueMicrotask(() => { if (end) el.scrollTop = el.scrollHeight })
    })
  } }, each(() => lines().map((l, i) => ({ ...l, i })), (l) => l.i, (l) => h('div', { class: () => tones[l.value.tone] ?? '' }, () => l.value.text || ' ')))
}

/**
 * A task whose stream writes lines and ends with how it went. The lines are its progress.
 * @template {any[]} A
 * @template {{ line: Line | null, done: boolean }} M
 * @param {string} name @param {(...args: A) => import('../../link/schema.js').Stream<any, M>} describe
 * @param {(last: M, lines: readonly Line[], ...args: A) => import('../../link/outcome.js').Outcome} outcome
 * @param {{ confirm?: (...args: A) => import('../../link/desk.js').Question | null, background?: boolean }} [options]
 * @returns {import('../../link/act.js').Action<A, Line[]>}
 */
export function lined(name, describe, outcome, options = {}) {
  /** @type {Line[]} */
  let lines = []
  return task(name, (/** @type {A} */ ...args) => { lines = []; return describe(...args) }, {
    ...options, progress: (/** @type {Line[] | undefined} */ _, m) => { if (m.line) lines = [...lines, m.line]; return lines }, outcome: (m, ...args) => (m.done ? outcome(m, lines, ...args) : null),
  })
}

/** The lines of a task while it runs and after it, once there are any. @param {import('../../link/act.js').Action<any, Line[]>} action @param {string} label */
export const lines = (action, label) => when(() => action.pending.value || !!action.progress.value?.length, () => log(() => action.progress.value ?? [], label))

/** What went wrong in the lines, for a sentence that says so. @param {readonly Line[] | undefined} lines */
export const troubles = (lines) => (lines ?? []).filter((l) => l.tone === Tone.BAD).map((l) => l.text.trim()).filter(Boolean).join('\n')

/**
 * A difference the server sends as text in the unified form, drawn like every other difference.
 * @param {string} text @param {{ label?: string }} [options]
 */
export function patch(text, { label = 'Changes' } = {}) {
  const lines = text.replace(/\n$/, '').split('\n')
  /** @type {Node[]} */
  const out = []
  let a = 0, b = 0, left = 0, right = 0
  const row = (/** @type {string} */ kind, /** @type {string} */ body) => {
    const was = kind === '+' ? '' : a++, is = kind === '-' ? '' : b++
    out.push(h('div', { class: kind === '+' ? 'a' : kind === '-' ? 'd' : '' }, h('i', was || ''), h('i', is || ''), h('b', kind === '-' ? '−' : kind), h('span', body || ' ')))
  }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i], at = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$/.exec(line)
    if (at && left <= 0 && right <= 0) {
      a = Number(at[1]); b = Number(at[3]); left = Number(at[2] ?? 1); right = Number(at[4] ?? 1)
      out.push(h('div.hunk', at[5].trim() || (b > 1 ? `From line ${b}` : 'From the start')))
      continue
    }
    if (left > 0 || right > 0) {
      const kind = line[0] === '+' || line[0] === '-' ? line[0] : ' '
      if (line.startsWith('\\')) continue
      if (kind !== '+') left--
      if (kind !== '-') right--
      row(kind, line.slice(1))
      continue
    }
    if (line.startsWith('--- ') && lines[i + 1]?.startsWith('+++ ')) {
      const from = line.slice(4).split('\t')[0], to = lines[++i].slice(4).split('\t')[0], name = (to === '/dev/null' ? from : to).replace(/^[ab]\//, '')
      out.push(h('div.hunk.path', from === '/dev/null' ? `New file ${name}` : to === '/dev/null' ? `Removed file ${name}` : name))
      continue
    }
    if (line.trim()) out.push(h('div.hunk', line))
  }
  return h('div.diff.patch', { tabindex: 0, 'aria-label': label }, out.length ? out : h('div.hunk', 'Nothing changes'))
}

/** A count with its noun. @param {number} n @param {string} one_ @param {string} [many] */
export const some = (n, one_, many = `${one_}s`) => `${n} ${n === 1 ? one_ : many}`

/**
 * Goes to what a dialog asks next, once its step changed because of what the person did. The control they pressed is gone then, and the keyboard would be nowhere.
 * @param {() => HTMLElement | null | undefined} box @param {() => any} step What the dialog is at.
 */
export function goOn(box, step) {
  let first = true
  effect(() => {
    step()
    if (first) { first = false; return }
    queueMicrotask(() => { const el = box(), now = document.activeElement; if (el?.isConnected && (!now || now === document.body || el.contains(now))) arrive(() => (el.isConnected ? el : null)) })
  })
}

/** Runs an action once the one before it is done, for a switch or a key a person uses quickly. @template {any[]} A @param {import('../../link/act.js').Action<A, any>} action @param {A} args */
export async function inTurn(action, ...args) {
  while (action.running) await action.running
  return action.run(...args)
}

/** The text of a skill: what it says of itself at its head, folded away and as it is, and under that what it tells the agent. @param {string} text */
export function skillText(text) {
  const [whole = '', head = ''] = /^\uFEFF?---[ \t]*\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(text) ?? []
  const body = text.slice(whole.length).trim()
  return [head.trim() ? h('details.skillhead', h('summary', 'What it says of itself'), verbatim(head)) : null, body ? written(body) : null]
}

/** Closes what belongs to one profile, such as an open widget, once the window moves to another. A new name for the same profile closes nothing. @param {() => void} close */
export function stays(close) {
  const at = here.at
  effect(() => { here.profile.value; if (here.at !== at) queueMicrotask(close) })
}
