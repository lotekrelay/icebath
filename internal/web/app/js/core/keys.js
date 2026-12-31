// Keys: the ones that work everywhere, and the commands of what is on screen. A command has one key, one name and one action, and shows up
// on its button, in the ? dialog and in the palette from that one place.

import { computed, inject, onCleanup, signal, untrack } from './signal.js'
import { typesIn } from './focus.js'

/**
 * @typedef {object} Command
 * @property {string} title What it does, such as "Add a server".
 * @property {string} [key] The key that runs it: 'n', 'Ctrl+Enter', 'Alt+C', 'Delete', '?'. A single letter works while the person types
 *   nothing. Keys a browser or a text field uses are refused.
 * @property {(e?: Event) => void} run
 * @property {() => boolean} [when] Whether it can run now. It is left out while it cannot.
 * @property {string} [group] The heading it is listed under in the ? dialog. The page's name when it is left out.
 * @property {string} [about] More words for the palette.
 * @property {boolean} [danger] It destroys something.
 * @property {boolean} [hidden] It is in the ? dialog but not in the palette, such as moving in a list.
 * @property {boolean} [repeats] It runs again and again while its key is held down, such as reading on. Any other command runs once for each press, so a key that
 *   is still down when another page or another request takes the place of the first one does nothing to it.
 */
/** @typedef {{ id: number, layer: number, shown: () => boolean, commands: () => Command[] }} Entry */

const platform = navigator.platform
/** A Mac has its commands on Command, and Option types characters there, such as @ and [ on many keyboards. */
const mac = /^Mac/.test(platform)
/** On Linux Alt with a digit goes to another tab of the browser. Somebody who changes tabs that way must not answer a request with it, so Control goes
 * with it for a command there. */
const linux = /^Linux/.test(platform)

/** Keys that belong to the browser, to text fields or to assistive software. */
const refused = new Set([...'ACVXYRTWNPSFLDEGHJOU+-0123456789'.split('').map((k) => `Ctrl+${k}`), 'Ctrl+Tab', 'Alt+D', 'Alt+E', 'Alt+F', 'Alt+Home', 'Alt+ArrowLeft', 'Alt+ArrowRight', 'Alt+F4',
  'F1', 'F3', 'F5', 'F6', 'F7', 'F10', 'F11', 'F12', 'Tab', 'Shift+Tab'])

/** @type {import('./signal.js').Signal<Entry[]>} */
const entries = signal(/** @type {Entry[]} */ ([]))
let last = 0

/** Which layer takes keys: 0 is the page, and what lies over it has one of its own, the higher the later it was opened. */
export const layer = signal(0)

/** The key an overlay provides its layer under, for the commands of everything it shows. */
export const LAYER = Symbol('layer')

/** The key a page is provided under that says whether it shows. A page that does not show keeps its parts, and none of its keys work. */
export const SHOWN = Symbol('shown')

/** Whether the page a component belongs to shows. Outside a page it always does. @returns {() => boolean} */
function pageShows() {
  const page = inject(SHOWN)
  return () => page?.value ?? true
}

/**
 * Registers commands for as long as the component lives.
 * @param {() => Command[]} commands A function, so commands follow what they read.
 * @param {{ shown?: () => boolean, layer?: number }} [options] shown says whether they work now, besides that their page shows.
 */
export function useCommands(commands, { shown = () => true, layer: at = inject(LAYER) ?? 0 } = {}) {
  const list = computed(commands), page = pageShows()
  const entry = { id: ++last, layer: at, shown: () => page() && shown(), commands: () => list.value }
  untrack(commands).forEach((c) => check(c.key))
  entries.update((all) => [...all, entry])
  onCleanup(() => entries.update((all) => all.filter((e) => e !== entry)))
}

/** @param {string | undefined} key */
function check(key) {
  if (key && (refused.has(key) || /^Ctrl\+(Alt\+)?Shift\+|^Meta\+/.test(key))) throw new Error(`The key ${key} belongs to the browser or to text fields.`)
}

/** The commands that work now: those of the page before those of the window, the newest first. */
export const commands = () => entries.value.filter((e) => (e.layer === layer.value || e.layer < 0) && e.shown())
  .sort((a, b) => b.layer - a.layer || b.id - a.id).flatMap((e) => e.commands().filter((c) => c.when?.() !== false))

/** Whether a key with Alt types a character into the field that has the focus, which then belongs to the text and to nothing else: any key with
 * AltGr, and Option on a Mac. @param {KeyboardEvent} e */
const typesText = (e) => (e.key.length === 1 || e.key === 'Dead') && (e.getModifierState('AltGraph') || (mac && e.altKey && !e.ctrlKey))

/** The letter or digit a key is on a keyboard with Latin letters. @param {KeyboardEvent} e */
const placeOf = (e) => /^(?:Key([A-Z])|Digit(\d))$/.exec(e.code)?.slice(1).find(Boolean) ?? (e.code === 'Period' ? '.' : '')

/**
 * The name of the key of an event, such as Ctrl+Enter. A command key is the one that is printed with its letter, wherever a keyboard has it. A
 * keyboard that gives something else, such as a Cyrillic one, one whose digits need Shift, or Option on a Mac, is read by the place of the key.
 * On a Mac Command is Ctrl, and Control goes with Option for Alt. Control alone edits text there. On Linux Control+Alt+1 is Alt+1. The name is empty
 * for a key the browser needs.
 * @param {KeyboardEvent} e
 */
export function nameOf(e) {
  let key = e.key
  // AltGr picks another character of the key. It is no Alt, whatever the system says is held with it.
  if (e.getModifierState('AltGraph') && key.length === 1) return key
  const alt = e.altKey, tab = linux && alt && /^(Digit|Numpad)\d$/.test(e.code)
  if (tab && !e.ctrlKey) return ''
  const ctrl = mac ? e.metaKey : e.ctrlKey && !tab, meta = mac ? e.ctrlKey && !alt : e.metaKey
  const place = placeOf(e)
  if (place && !/^[a-z0-9]$/i.test(key) && (alt || (ctrl && key > '~') || (/[A-Z]/.test(place) && key > '~') || (/\d/.test(place) && !e.shiftKey))) key = e.shiftKey ? place : place.toLowerCase()
  if (key === ' ') key = 'Space'
  const letter = key.length === 1
  if (letter && (ctrl || alt)) key = key.toUpperCase()
  return (meta ? 'Meta+' : '') + (ctrl ? 'Ctrl+' : '') + (alt ? 'Alt+' : '') + (e.shiftKey && (!letter || ctrl || alt) ? 'Shift+' : '') + key
}

/** How a key is written on a button, with the names this computer's keyboard has. @param {string} key */
export const shownKey = (key) => (mac ? key.replace('Ctrl+', 'Cmd+').replace('Alt+', 'Ctrl+Option+') : linux && /^Alt\+\d$/.test(key) ? `Ctrl+${key}` : key).replace(/\+/g, ' ').replace('Escape', 'Esc').replace('Delete', 'Del').replace('ArrowUp', '↑').replace('ArrowDown', '↓').replace('ArrowLeft', '←').replace('ArrowRight', '→')

/** @type {((e: KeyboardEvent, name: string) => boolean)[]} */
const before = []
/** Adds something that sees a key before the commands do, such as the first half of a two-key jump. It returns true to take the key. It
 * ends with the component. @param {(e: KeyboardEvent, name: string) => boolean} f */
export function beforeKeys(f) {
  before.push(f)
  onCleanup(() => { before.splice(before.indexOf(f), 1) })
}

document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.isComposing) return
  const name = nameOf(e)
  const typing = typesIn(e.target)
  if (typing && typesText(e)) return
  const plain = name.length === 1 || name === 'Space' || name === 'Delete' || name === 'Backspace' || name === 'Enter' || /^(Shift\+)?(Arrow|Home|End|Page)/.test(name)
  untrack(() => {
    if (!e.repeat) for (const f of before) if (f(e, name)) { e.preventDefault(); return }
    // In a field Ctrl+Z takes back what was typed there.
    if (typing && (plain || name === 'Ctrl+Z')) return
    const found = commands().find((c) => c.key === name)
    if (!found) return
    if (e.repeat && !found.repeats) return e.preventDefault()
    // Enter and Space press the control that has the focus.
    if ((name === 'Enter' || name === 'Space') && e.target instanceof Element && e.target.closest('button,a,summary')) return
    e.preventDefault()
    found.run(e)
  })
})
