import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'

/**
 * A text that is still written, drawn at most once a frame. When drawing it takes long, the next time waits longer, so the page stays quick
 * however long the text gets.
 * @param {() => string} text
 */
export function paced(text) {
  const out = signal('')
  let frame = 0, timer = 0
  const stop = () => { cancelAnimationFrame(frame); clearTimeout(timer); frame = timer = 0 }
  const draw = () => {
    frame = 0
    const began = performance.now()
    out.value = untrack(text)
    const took = performance.now() - began
    if (took > 6) timer = window.setTimeout(() => { timer = 0; if (untrack(text) !== out.peek()) frame = requestAnimationFrame(draw) }, took * 3)
  }
  effect(() => {
    if (!text()) { stop(); out.value = '' } else if (!frame && !timer) frame = requestAnimationFrame(draw)
  })
  onCleanup(stop)
  // Between the end of one text and the first frame of the next there is none.
  return computed(() => (text() ? out.value : ''))
}
