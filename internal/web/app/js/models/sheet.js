// A dialog of the Models place. What it shows is often read from the server first, so the focus goes to what it names once that is there.

import { arrive } from '../core/focus.js'
import { dialog as open, overlays } from '../ui/overlay.js'

/** Like dialog of ui/overlay.js, for what the person opened. Other places open some of them too, so it names its stylesheet itself. @type {typeof open} */
export function dialog(title, view, options) {
  const close = open(title, view, { ...options, place: 'models' })
  const box = overlays.peek().at(-1)?.el
  arrive(() => (box?.isConnected ? box : null))
  return close
}
