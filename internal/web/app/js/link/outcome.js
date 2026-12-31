// How an action went, in the server's words. An outcome is always made from the server's answer: act and task take a function that reads
// it, and check that the function did not pass over a field that says the action failed.

import { here } from './here.js'
import { Detail, refused } from './refusal.js'

/**
 * @typedef {object} Outcome
 * @property {import('./desk.js').Tone} tone good, note, warn when it worked in part, bad when it failed.
 * @property {string} said What happened, in a sentence. Empty when the page shows it by itself.
 * @property {string} detail More about it, one line per part.
 * @property {string} next What the person does about it.
 * @property {string} field The field of a form it is about.
 * @property {import('./desk.js').Question | null} question What the server wants to hear before it goes on.
 * @property {any} changes What the request says once the person said yes.
 * @property {'' | 'signin' | 'model'} need What the action needs first.
 * @property {any} subject What the need is about.
 * @property {import('./refusal.js').Refusal | null} error
 */
/** @typedef {{ detail?: string | string[], next?: string, field?: string }} More */

/** @param {import('./desk.js').Tone} tone @param {string} said @param {More} [more] @returns {Outcome} */
function make(tone, said, { detail = '', next = '', field = '' } = {}) {
  return { tone, said, detail: Array.isArray(detail) ? detail.filter(Boolean).join('\n') : detail, next, field, question: null, changes: null, need: '', subject: null, error: null }
}

/** It worked. said is what the server said about it, empty when the page shows the change by itself. @param {string} [said] @param {More} [more] */
export const did = (said = '', more) => make('good', said, more)
/** Nothing went wrong and nothing changed. @param {string} said @param {More} [more] */
export const note = (said, more) => make('note', said, more)
/** It worked in part. @param {string} said @param {More} [more] */
export const partly = (said, more) => make('warn', said, more)
/** It failed. @param {string} said @param {More} [more] */
export const failed = (said, more) => make('bad', said || 'The server did not say why.', more)
/**
 * The server wants the person's word first. When they give it, the call goes again with changes in its request.
 * @param {import('./desk.js').Question} question @param {any} changes
 * @returns {Outcome}
 */
export const asks = (question, changes) => ({ ...make('note', ''), question, changes })

/** Whether the action worked, in full or in part. @param {Outcome} o */
export const worked = (o) => o.tone !== 'bad' && !o.question

/** The fields a response says a failure in, with whether a value says so. @type {Record<string, (v: any) => boolean>} */
const verdicts = {
  ok: (v) => v === false, accepted: (v) => v === false, worked: (v) => v === false,
  error: filled, errors: filled, problem: filled, problems: filled, failure: filled, failures: filled, failed: (v) => v === true || filled(v),
  refused: (v) => v === true || filled(v), gone: (v) => v === true, expired: (v) => v === true, untrusted: (v) => v === true,
  exitCode: (v) => typeof v === 'number' && v !== 0, warning: filled, warnings: filled, question: filled,
}

/** @param {any} v */
function filled(v) { return typeof v === 'string' ? v !== '' : Array.isArray(v) ? v.length > 0 : !!v && typeof v === 'object' }

/**
 * Reads an answer with the function of an action, and steps in when the answer says something went wrong and the function did not look.
 * @template T
 * @param {T} answer
 * @param {(answer: T) => Outcome | null | undefined} judge
 * @returns {Outcome | null}
 */
export function judged(answer, judge) {
  const seen = new Set()
  const watched = new Proxy(/** @type {any} */ (answer), {
    get(target, name) { seen.add(name); return target[name] },
    ownKeys(target) { for (const k of Object.keys(target)) seen.add(k); return Reflect.ownKeys(target) },
  })
  const out = judge(watched)
  if (!out) return null
  if (out.tone === 'bad' || out.question) return out
  for (const [name, wrong] of Object.entries(verdicts)) {
    const v = /** @type {any} */ (answer)[name]
    if (v === undefined || seen.has(name) || !wrong(v)) continue
    const words = typeof v === 'string' ? v : Array.isArray(v) ? v.map((x) => (typeof x === 'string' ? x : JSON.stringify(x))).join('\n') : ''
    return name.startsWith('warning') ? { ...out, tone: 'warn', detail: [out.detail, words].filter(Boolean).join('\n') } : failed(words || out.said || 'The server answered that it did not work.')
  }
  return out
}

/** The outcome of a call that failed, with each typed refusal turned into what the person can do about it. @param {unknown} error @returns {Outcome} */
export function broken(error) {
  const r = refused(error)
  if (r.stopped) return { ...note('Stopped.'), error: r }
  const out = { ...failed(r.message), error: r }
  if (r.marked(Detail.CONSENT)) {
    out.question = { title: 'Go on with this?', text: r.message, yes: 'Go on', danger: true }
    out.changes = { consented: true }
  } else if (r.marked(Detail.SIGN_IN) || r.code === 'unauthenticated') out.need = 'signin'
  else if (r.marked(Detail.NEEDS_MODEL) || r.marked(Detail.NOT_CONFIGURED)) out.need = 'model'
  return out
}

/**
 * How something with several steps ends when the window moved to another profile between two of them. The rest is not done: it was worked out
 * from what the person saw in the profile before.
 * @param {import('./here.js').At} at @param {string} title
 */
export const leftBehind = (at, title) => failed(`${title} was not saved. This window moved from the profile ${at.name} to ${here.profile.peek()} first.`)

/** Everything an outcome says, one part per line. @param {Outcome} o */
export const words = (o) => [o.said, o.detail, o.next].filter(Boolean).join('\n')
