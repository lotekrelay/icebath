// What the link needs of the person: notices to show, questions to ask before something happens, and what an action wants first. The shell
// draws them. Nothing here takes the focus by itself.

import { signal } from '../core/signal.js'
import { actIn, press } from './here.js'

/** @typedef {'good' | 'note' | 'warn' | 'bad'} Tone */
/** @typedef {{ id: number, tone: Tone, title: string, said: string, detail: string, next: string, undo?: () => void, retry?: () => void }} Notice */
/**
 * A question before something happens, in the server's words where it describes the consequence.
 * @typedef {{ title: string, text?: string, yes: string, danger?: boolean, body?: () => any }} Question
 */
/** @typedef {{ need: 'signin' | 'model', said: string, subject?: any, done: (settled: boolean) => void }} Wanted */

let count = 0

/** @type {import('../core/signal.js').Signal<Notice[]>} */
export const notices = signal(/** @type {Notice[]} */ ([]))
/** @type {import('../core/signal.js').Signal<(Question & { id: number, since: number, answer: (yes: boolean) => void })[]>} */
export const asked = signal(/** @type {any[]} */ ([]))
/** @type {import('../core/signal.js').Signal<Wanted | null>} */
export const wanted = signal(/** @type {any} */ (null))

/**
 * Shows a notice. Bad ones and warnings stay until the person closes them. Undo and trying again work in the profile the notice is about, also
 * after the window moved to another one.
 * @param {{ tone?: Tone, title?: string, said: string, detail?: string, next?: string, undo?: () => void, retry?: () => void }} notice
 */
export function tell({ tone = 'note', title = '', said, detail = '', next = '', undo, retry }) {
  const id = ++count, { at } = press()
  /** @param {(() => void) | undefined} run */
  const there = (run) => run && (() => actIn({ at, since: press().since }, run))
  // The same notice twice says nothing new, so it takes the place of the first.
  notices.update((all) => [...all.filter((n) => n.said !== said || n.title !== title), { id, tone, title, said, detail, next, undo: there(undo), retry: there(retry) }].slice(-4))
  return id
}

/** @param {number} id */
export function dismiss(id) { notices.update((all) => all.filter((n) => n.id !== id)) }

/**
 * Asks the person and waits for the answer. The question takes the keyboard only when it comes of the last thing the person did.
 * @param {Question} question @param {number} [since] The press it comes of. @returns {Promise<boolean>}
 */
export function ask(question, since = press().since) {
  return new Promise((resolve) => {
    const id = ++count
    asked.update((all) => [...all, { ...question, id, since, answer: (yes) => { asked.update((now) => now.filter((q) => q.id !== id)); resolve(yes) } }])
  })
}

/** Asks for what an action needs first, and returns whether it was settled. @param {'signin' | 'model'} need @param {string} said @param {any} [subject] @returns {Promise<boolean>} */
export function want(need, said, subject) {
  return new Promise((resolve) => {
    wanted.peek()?.done(false)
    wanted.value = { need, said, subject, done: (settled) => { wanted.value = null; resolve(settled) } }
  })
}

/**
 * Closes every open question, because the window moved to another profile. A yes would be about something the person no longer sees. Nothing
 * is done, and each question says so.
 * @param {string} from @param {string} to
 */
export function closeQuestions(from, to) {
  wanted.peek()?.done(false)
  for (const { title, answer } of asked.peek()) {
    answer(false)
    tell({ tone: 'warn', title, said: `Nothing was done. This window moved from the profile ${from} to ${to} before you answered.` })
  }
}
