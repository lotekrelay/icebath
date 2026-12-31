import { effect, onCleanup, signal } from './signal.js'

/** Follows a value once it stopped changing for a moment, for a search that asks the server as the person types. @template T @param {() => T} f @param {number} [ms] */
export function settled(f, ms = 150) {
  const out = signal(/** @type {T} */ (undefined))
  let first = true
  effect(() => {
    const v = f()
    if (first) { first = false; out.value = v; return }
    const timer = setTimeout(() => { out.value = v }, ms)
    onCleanup(() => clearTimeout(timer))
  })
  return out
}

/** The present time, moving on every so often while something shows it. @param {number} [every] */
export function clock(every = 1000) {
  const now = signal(Date.now())
  const timer = setInterval(() => { now.value = Date.now() }, every)
  onCleanup(() => clearInterval(timer))
  return now
}
