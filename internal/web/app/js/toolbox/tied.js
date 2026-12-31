// The outcomes of actions that many items share, each shown on the item it was for. Without this the failure of one server would stand on the page
// of the next one the person looks at.

import { when } from '../core/dom.js'
import { effect, signal } from '../core/signal.js'
import { outcome } from '../ui/parts.js'

/** @typedef {import('../link/act.js').Action<any, any>} Action */

/**
 * Made once beside the actions. What it returns draws the outcomes for one item. An outcome whose item does not show is told as a notice.
 * @param {[Action, (...args: any[]) => string][]} all Each action with the function that says which item a run of it is for.
 */
export function tied(all) {
  const last = all.map(() => signal(''))
  all.forEach(([action, of], i) => effect(() => { const args = action.args.value; if (args) last[i].value = of(...args) }))
  const is = (/** @type {Action} */ action, /** @type {string} */ key) => last[all.findIndex(([a]) => a === action)].value === key
  return { is, shown: (/** @type {string} */ key) => all.map(([action]) => when(() => is(action, key), () => outcome(action))) }
}
