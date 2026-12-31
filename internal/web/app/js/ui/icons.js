// The icons and the wordmark, drawn as strokes in the color of the text around them.

import { h } from '../core/dom.js'

/** @type {Record<string, [w: number, h: number, stroke: number, d: string]>} */
const shapes = {
  search: [13, 13, 1.5, 'M9.5 5.5a4 4 0 1 1-8 0 4 4 0 0 1 8 0M8.6 8.6 12 12'],
  term: [16, 13, 1.3, 'M1.7.7h12.6a1 1 0 0 1 1 1v9.6a1 1 0 0 1-1 1H1.7a1 1 0 0 1-1-1V1.7a1 1 0 0 1 1-1M3.5 4l2.4 2.4-2.4 2.4M7.8 9h4'],
  web: [16, 13, 1.3, 'M1.7.7h12.6a1 1 0 0 1 1 1v9.6a1 1 0 0 1-1 1H1.7a1 1 0 0 1-1-1V1.7a1 1 0 0 1 1-1M.7 4h14.6M3 2.4h.1M5 2.4h.1'],
  chat: [16, 13, 1.3, 'M.7.7h14.6v9H7l-3.4 2.6V9.7H.7z'],
  close: [11, 11, 1.4, 'm1.5 1.5 8 8m0-8-8 8'],
  more: [14, 4, 3, 'M.2 2h3M5.7 2h3M11.2 2h3'],
  right: [8, 10, 1.5, 'm2 1.5 3.6 3.5L2 8.5'],
  down: [10, 8, 1.5, 'm1.5 2 3.5 3.6L8.5 2'],
  prompt: [9, 12, 2, 'm1.5 1.5 5 4.5-5 4.5'],
  mic: [12, 15, 1.4, 'M6 1a2 2 0 0 1 2 2v4a2 2 0 0 1-4 0V3a2 2 0 0 1 2-2M1.5 6.5V7a4.5 4.5 0 0 0 9 0v-.5M6 11.5V14'],
  wave: [15, 13, 1.5, 'M1.5 5v3M4.5 3v7M7.5 1v11M10.5 3.5v6M13.5 5v3'],
  menu: [16, 12, 1.5, 'M0 1.5h16M0 6h11M0 10.5h16'],
}

/** @param {keyof typeof shapes} name */
export function icon(name) {
  const [w, height, stroke, d] = shapes[name]
  return h('svg', { width: w, height, viewBox: `0 0 ${w} ${height}`, fill: 'none', stroke: 'currentColor', 'stroke-width': stroke, 'aria-hidden': 'true' }, h('path', { d }))
}

/** The wordmark, redrawn as strokes from the brand banner. */
export function word() {
  return h('svg', { viewBox: '172 222 1830 294', role: 'img', 'aria-label': 'icebath' },
    h('g', { fill: 'none', stroke: 'var(--word)', 'stroke-width': 29, 'stroke-linejoin': 'round' },
      h('path', { d: 'M191 258v31M191 315v168M531 327H393q-43 0-43 43v58q0 42 43 42h138M829 470H690q-43 0-43-42v-58q0-43 43-43h95q43 0 43 43v27H647M1018 258v212h137q43 0 43-42v-58q0-43-43-43h-137M1327 327h123q43 0 43 43v100h-150q-33 0-33-36t33-37h150M1637 258v170q0 42 43 42h40M1591 327h129M1827 258v225M1827 327h113q43 0 43 43v113' })),
    h('path', { d: 'M908 224h24v122l-24 40zM908 414l24-40v140h-24z', fill: 'var(--red)' }))
}
