// Where a setting is at home. Every setting of the server is shown by exactly one page, and every link, list and search asks here which.
//
// The rule is the server's own way through its sections, from the setting outward: the setting itself, the groups its key names, its section,
// then the section that one joins (Section.into), or else the one it sits under (Section.parent), step by step. The first of these that a page
// claims in its areas makes that page the home. What nothing claims is at home on the page that claims '*'.
//
// So a page takes a single setting out of a section another page has by claiming its key, and a section that joins another is at home where the
// other is, unless a page claims it by its own name.

import { computed, root } from '../core/signal.js'
import { claimOf } from '../shell/registry.js'
import { schema } from './schema.js'

/** @typedef {import('./schema.js').Setting} Setting */
/** @typedef {import('../shell/registry.js').Page} Page */

/** The way from a setting or a section outward, nearest first. @param {string} key @returns {string[]} */
export function wayOut(key) {
  const { byKey, sections } = schema()
  // A setting the picker of another one sets is shown and saved with that one.
  key = byKey.value.get(key)?.coveredBy || key
  /** @type {string[]} */
  const way = []
  for (let at = key; at && !way.includes(at);) {
    way.push(at)
    const section = sections.value.get(at)
    at = section ? section.into || section.parent : at.includes('.') ? at.slice(0, at.lastIndexOf('.')) : ''
  }
  return way
}

/** The page a setting or a section is at home on. @param {string} key @returns {Page | null} */
export const homeOf = (key) => homes().value.get(key) ?? find(key)

/** @param {string} key */
function find(key) {
  for (const at of wayOut(key)) { const page = claimOf(at); if (page) return page }
  return claimOf('*')
}

/** The home of every setting a person sees, worked out once for each schema. */
const homes = () => (known ??= root(() => computed(() => new Map(schema().listed.value.map((s) => [s.key, find(s.key)])))))
/** @type {import('../core/signal.js').Reaction<Map<string, Page | null>> | null} */
let known = null

/** The settings under some sections or keys, wherever they are at home, in the server's order. @param {string[]} names */
export const under = (names) => schema().listed.value.filter((s) => wayOut(s.key).some((at) => names.includes(at)))

/** The settings at home on a page, in the server's order. names narrows them to those under some sections or keys. @param {Page} page @param {string[]} [names] */
export const settingsOf = (page, names) => (names ? under(names) : schema().listed.value).filter((s) => homeOf(s.key) === page)

/** The setting a link leads to: the setting itself, or the first one of a section, on the section's own page when it has one there. @param {string} key */
export function settingAt(key) {
  const { byKey } = schema()
  const s = byKey.value.get(key)
  if (s) return s.coveredBy || key
  const all = under([key]), page = homeOf(key)
  return (all.find((x) => homeOf(x.key) === page) ?? all[0])?.key ?? ''
}
