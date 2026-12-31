// Charts: bars stacked by series, or lines, over a row of points. Every chart has a legend with the totals, a tooltip the pointer and the
// arrows both reach, and the same numbers as a table.

import { h } from '../core/dom.js'
import { effect, onCleanup, read, signal, untrack } from '../core/signal.js'

/** @typedef {{ name: string, values: number[], note?: string }} Series Up to four, in an order that never changes, so a color always means the same thing. Put the rest in one named Other. */

/**
 * @param {{ label: string, points: string[] | (() => string[]), series: Series[] | (() => Series[]), format: (n: number) => string, kind?: 'bars' | 'lines', height?: number }} o
 *   points names each place on the axis. format writes a value.
 */
export function chart({ label, points, series, format, kind = 'bars', height = 158 }) {
  const width = signal(0), asTable = signal(false)
  /** @type {import('../core/signal.js').Signal<number>} */
  const at = signal(-1)
  const color = (/** @type {number} */ i, /** @type {Series} */ s) => (s.name === 'Other' || i > 3 ? 'var(--s0)' : `var(--s${i + 1})`)
  const box = h('div.plot')
  const seen = new ResizeObserver((all) => { width.value = Math.floor(all[0].contentRect.width) })
  seen.observe(box)
  onCleanup(() => seen.disconnect())

  effect(() => {
    const W = width.value, names = read(points), all = read(series)
    if (!W || asTable.value) return
    const n = names.length, top = 6, foot = 20, ph = height - top - foot
    const sums = names.map((_, d) => (kind === 'bars' ? all.reduce((a, s) => a + (s.values[d] ?? 0), 0) : Math.max(0, ...all.map((s) => s.values[d] ?? 0))))
    const step = nice(Math.max(...sums, 0) / 3), most = Math.max(step, Math.ceil(Math.max(...sums, 0) / step) * step)
    const ticks = Array.from({ length: Math.round(most / step) + 1 }, (_, i) => i * step)
    const left = Math.max(...ticks.map((t) => format(t).length)) * 6.7 + 12
    const wide = (W - left) / Math.max(1, n), y = (/** @type {number} */ v) => (v / most) * ph
    const parts = ticks.map((t) => [
      h('line', { class: 'g', x1: left, x2: W, y1: top + ph - y(t) + 0.5, y2: top + ph - y(t) + 0.5 }),
      h('text', { x: left - 8, y: top + ph - y(t) + 4, 'text-anchor': 'end' }, format(t)),
    ])
    const every = Math.max(1, Math.ceil((n * 64) / (W - left)))
    const days = names.map((name, d) => {
      const x = left + d * wide
      /** @type {any[]} */
      const marks = []
      if (kind === 'bars') {
        const w = Math.max(1, Math.min(14, wide - 5)), x0 = x + (wide - w) / 2
        const last = all.findLastIndex((s) => y(s.values[d] ?? 0) > 2.5)
        let base = top + ph
        all.forEach((s, i) => {
          const tall = y(s.values[d] ?? 0)
          if (tall < 0.8) return
          // Two pixels of the surface keep the parts of a bar apart, and only the end that says the value is round.
          const gap = i < last ? 2 : 0, g = Math.max(1, tall - gap), r = i === last ? Math.min(3, g, w / 2) : 0, yy = base - tall + gap
          marks.push(h('path', { fill: color(i, s), d: `M${x0} ${yy + g}V${yy + r}q0-${r} ${r}-${r}H${x0 + w - r}q${r} 0 ${r} ${r}V${yy + g}z` }))
          base -= tall
        })
      } else {
        all.forEach((s, i) => { if (s.values[d] !== undefined) marks.push(h('circle', { class: 'dot', cx: x + wide / 2, cy: top + ph - y(s.values[d]), r: 4, fill: color(i, s) })) })
      }
      const said = d % every === 0 && (n - 1 - d >= every || d === n - 1)
      return [h('g', {
        class: 'd', tabindex: d === n - 1 ? 0 : -1, 'data-row': '', role: 'img', 'aria-label': `${name}: ${all.map((s) => `${s.name} ${format(s.values[d] ?? 0)}`).join(', ')}`,
        onfocus: () => { at.value = d }, onblur: () => { at.value = -1 }, onpointerenter: () => { at.value = d },
      }, h('rect', { class: 'hit', x, y: top, width: wide, height: ph, fill: 'transparent' }), marks),
      said ? h('text', { x: x + wide / 2, y: height - 4, 'text-anchor': 'middle' }, name) : null]
    })
    const lines = kind === 'lines' ? all.map((s, i) => h('path', { fill: 'none', stroke: color(i, s), 'stroke-width': 2, 'stroke-linejoin': 'round', d: s.values.map((v, d) => `${d ? 'L' : 'M'}${left + d * wide + wide / 2} ${top + ph - y(v)}`).join('') })) : []
    box.replaceChildren(h('svg', { class: `chart ${kind}`, width: W, height, role: 'group', 'aria-label': label, 'data-rows': 'x', onpointerleave: () => { at.value = -1 } }, parts, lines, days))
    at.value = -1
  })

  const tip = () => {
    const d = at.value
    if (d < 0 || asTable.value) return null
    const all = untrack(() => read(series)), names = untrack(() => read(points)), W = width.peek()
    const x = ((d + 0.5) / names.length) * W
    return h('div.tip', { style: x > W / 2 ? { right: `${W - x + 14}px`, top: '8px' } : { left: `${x + 14}px`, top: '8px' } },
      h('div.muted', names[d], kind === 'bars' && all.length > 1 ? h('b', format(all.reduce((a, s) => a + (s.values[d] ?? 0), 0))) : null),
      all.map((s, i) => h('div', h('i', { style: { background: color(i, s) } }), h('span.t2', s.name), h('b', format(s.values[d] ?? 0)))))
  }

  return h('figure.chartbox',
    h('div.plotbox', { hidden: () => asTable.value }, box, tip),
    () => (asTable.value ? h('div.charttable', { tabindex: 0 }, h('table.tb', h('thead', h('tr', h('th', ''), read(series).map((s) => h('th.r', s.name)))),
      h('tbody', read(points).map((name, d) => h('tr', h('td', name), read(series).map((s) => h('td.r.num', format(s.values[d] ?? 0)))))))) : null),
    h('figcaption.leg', () => {
      const all = read(series)
      return all.length > 1 || all[0]?.note ? all.map((s, i) => h('span', h('i', { style: { background: color(i, s) } }), s.name, s.note ? h('span.muted', ` ${s.note}`) : null)) : null
    }, h('span.grow'), h('button.btn.sm.ghost', { type: 'button', onclick: () => asTable.update((v) => !v) }, () => (asTable.value ? 'As a chart' : 'As a table'))))
}

/** A round step no smaller than n. @param {number} n */
function nice(n) {
  if (!(n > 0)) return 1
  const size = 10 ** Math.floor(Math.log10(n))
  return ([1, 2, 2.5, 5, 10].find((k) => k * size >= n) ?? 10) * size
}
