// The left column of the Toolbox place, and the frame every page of it stands in.

import { address } from '../core/router.js'
import { layout, pageHead, sideNav } from '../shell/layout.js'
import { pageOf } from '../shell/registry.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../shell/registry.js').Visit} Visit */

/** What the pages are for, in the order of the column. @type {{ title: string, pages: string[] }[]} */
const groups = [
  { title: 'Give the agent', pages: ['tools', 'mcp', 'skills', 'extensions', 'memory'] },
  { title: 'Where it works', pages: ['browser', 'desktop', 'lsp'] },
  { title: 'Reach out', pages: ['web', 'images', 'meetings', 'spotify'] },
  { title: 'Watch it work', pages: ['hooks'] },
]

/** @param {Visit} visit */
const side = (visit) => sideNav(groups.map((g) => ({
  title: g.title,
  items: () => g.pages.map((id) => {
    const page = /** @type {import('../shell/registry.js').Page} */ (pageOf(id)?.page), c = page.count?.()
    return { id, title: page.title, href: address(id), current: id === visit.page.id, count: c?.n, need: c?.need }
  }),
})), 'Toolbox')

/**
 * A page of the Toolbox: its column on the left, its head with its actions, and what it shows.
 * @param {Visit} visit
 * @param {{ about?: Child, actions?: Child, main: Child, info?: Child, infoLabel?: string }} o
 */
export const frame = (visit, { about, actions, main, info, infoLabel }) => layout({
  sideLabel: 'Toolbox', side: side(visit), head: pageHead({ title: visit.page.title, about, actions, info: info ? infoLabel ?? 'About this' : undefined }), main, info, infoLabel,
})
