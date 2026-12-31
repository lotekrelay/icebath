// What a place brings: its pages, what each answers for, its commands and what the shell shows when an action needs something first. The
// shell knows no page itself. places.js hands every place to register once, before the window opens.

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../core/keys.js').Command} Command */
/** @template T @typedef {{ value: T }} Bound */

/**
 * @typedef {object} Visit What a page knows about how it is shown.
 * @property {Page} page
 * @property {Bound<string>} item What the page is opened on: the part of the address after the page. Writing it changes the address without a
 *   step in the history, such as for the row a list stands on.
 * @property {(name: string, initial?: string) => Bound<string>} param A named part of the address, such as param('tab', 'tools'). It works like item.
 * @property {(item: string, more?: Record<string, string>) => void} go Opens something on this page with a step in the history, so Esc comes back.
 * @property {(item?: string, more?: Record<string, string>) => string} link The address of something on this page, for an href.
 * @property {{ readonly value: boolean }} shown Whether the page shows. A page stays as it is while another one shows, and its reads and streams rest.
 */

/**
 * @typedef {object} Page
 * @property {string} id Names the page in addresses, across every place, and in the terminal client. Lowercase letters, digits and "-".
 * @property {string} title
 * @property {(visit: Visit) => Child} view Draws the page: layout({ ... }) of shell/layout.js. It is called once.
 * @property {string[]} [aliases] Other words the palette finds it by.
 * @property {string[]} [targets] The server's names for what the page shows: the targets of its open-view actions, which are the slash commands
 *   that own the data, such as 'doctor'. The ID is one of them.
 * @property {string[]} [areas] The settings the page is the home of: keys of sections, with everything under them and every section that joins them, and keys
 *   of single settings. The claim nearest to a setting wins (settingsform/home.js), and '*' takes what no page claims. The page has to show all of them:
 *   settingsForm({ visit }) does.
 * @property {string[]} [services] The full names of the server's services the page has the controls for, such as
 *   'icebath.provider.v1.ProviderService'. A setting that a feature manages itself links to the page of its service.
 * @property {(argument: string, target: string) => { item?: string, more?: Record<string, string> }} [open] Turns the argument of a server's action
 *   into a place on the page. Without it the argument is the item.
 * @property {(key: string) => { item?: string, more?: Record<string, string> }} [setting] Where the page shows a setting or section of its areas.
 *   Without it that is ?tab=settings&setting=<key>, which the settings form reads.
 * @property {() => Count | null | undefined} [count] The number beside the page in its place's list. It has to be cheap: it runs while other pages show.
 * @property {boolean} [console] The one page that takes messages and command lines, the conversation. Its item is the session, and it reads
 *   what the person typed from messageDraft(session) of shell/nav.js.
 * @property {boolean} [everywhere] Its items are the same in every profile, such as the profiles themselves. The item in the address stays when the window moves to
 *   another profile. Any other page starts again without one.
 * @property {boolean} [widgets] The one page that shows an extension's widgets. Its item is "<extension>/<widget>", with ?open=<argument>.
 */

/** @typedef {{ n: number, need?: boolean }} Count need says something waits for the person. */

/**
 * @typedef {object} Place
 * @property {string} id One of the nine: chat, tasks, automations, messaging, toolbox, models, safety, system, settings.
 * @property {string} title
 * @property {string} letter The key that opens it after g.
 * @property {Page[]} pages The first one opens with the place.
 * @property {() => Count | null | undefined} [count] The number beside the place at the top. It has to be cheap.
 * @property {() => Command[]} [commands] What works from every page, such as a new conversation.
 * @property {() => Command[]} [urgent] What has to be at hand over everything, a dialog and a question too, such as the emergency stop: nobody
 *   closes a question first to stop an agent. Its key belongs to no page.
 * @property {Partial<Record<'signin' | 'model', (wanted: import('../link/desk.js').Wanted) => Child>>} [sheets] What the shell shows in a dialog when an action
 *   needs a sign-in or a model first. It calls wanted.done(true) once that is settled, which runs the action again.
 * @property {Record<string, (use: import('../settingsform/editors.js').Use) => Child>} [editors] Editors for settings a feature manages itself, by the
 *   name of their domain (Setting.domain.domain), such as managedTable of settingsform/managed.js. A setting without one links to the page of its service.
 */

/** The places in the order of the top line. */
const ORDER = ['chat', 'tasks', 'automations', 'messaging', 'toolbox', 'models', 'safety', 'system', 'settings']

/** @type {Place[]} */
export const places = []
/** @type {Map<string, { page: Page, place: Place }>} */
const pages = new Map()
/** @type {Map<string, Page>} */
const targets = new Map()
/** @type {Map<string, Page>} */
const areas = new Map()
/** @type {Map<string, Page>} */
const services = new Map()
/** @type {Map<string, NonNullable<Place['sheets']>['signin']>} */
const sheets = new Map()
/** @type {Map<string, (use: any) => Child>} */
const editors = new Map()
/** @type {{ console: Page | null, widgets: Page | null }} */
export const special = { console: null, widgets: null }

/** The one form a server target is kept in. @param {string} target */
const plain = (target) => target.replace(/^\//, '').toLowerCase().replace(/_/g, '-')

/** Adds places. It throws when two pages claim the same ID, target or settings section. @param {Place[]} added */
export function register(added) {
  for (const place of added) {
    if (!ORDER.includes(place.id)) throw new Error(`${place.id} is not one of the nine places.`)
    if (places.some((p) => p.id === place.id || p.letter === place.letter)) throw new Error(`The place ${place.id} or its letter is taken.`)
    if (!place.pages.length) throw new Error(`The place ${place.id} has no page.`)
    places.push(place)
    for (const page of place.pages) {
      if (!/^[a-z0-9-]+$/.test(page.id) || ['launch', 'session', 'socket', 'css', 'js', 'img', 'fonts'].includes(page.id)) throw new Error(`${page.id} cannot name a page.`)
      if (pages.has(page.id)) throw new Error(`Two pages have the ID ${page.id}.`)
      pages.set(page.id, { page, place })
      for (const target of new Set([page.id, ...(page.targets ?? [])].map(plain))) claim(targets, target, page, 'target')
      for (const area of page.areas ?? []) claim(areas, area, page, 'settings section')
      for (const name of page.services ?? []) if (!services.has(name)) services.set(name, page)
      for (const role of /** @type {const} */ (['console', 'widgets'])) {
        if (!page[role]) continue
        if (special[role]) throw new Error(`Two pages are the ${role} page.`)
        special[role] = page
      }
    }
    for (const [domain, editor] of Object.entries(place.editors ?? {})) {
      if (editors.has(domain)) throw new Error(`Two places bring an editor for ${domain}.`)
      editors.set(domain, editor)
    }
    for (const [need, sheet] of Object.entries(place.sheets ?? {})) {
      if (sheets.has(need)) throw new Error(`Two places bring a sheet for ${need}.`)
      sheets.set(need, sheet)
    }
  }
  places.sort((a, b) => ORDER.indexOf(a.id) - ORDER.indexOf(b.id))
}

/** @param {Map<string, Page>} map @param {string} name @param {Page} page @param {string} what */
function claim(map, name, page, what) {
  const other = map.get(name)
  if (other && other !== page) throw new Error(`The ${what} ${name} belongs to the page ${other.id}, so ${page.id} cannot claim it.`)
  map.set(name, page)
}

/** @param {string} id */
export const pageOf = (id) => pages.get(id)
export const allPages = () => [...pages.values()]
/** The page that answers for a server target. @param {string} target */
export const targetOf = (target) => targets.get(plain(target)) ?? null
/** The page with the controls of a service. @param {string} name */
export const serviceOf = (name) => services.get(name) ?? null
/** The editor a place brought for the settings of a domain. @param {string} domain */
export const editorOf = (domain) => editors.get(domain) ?? null
/** @param {string} need */
export const sheetOf = (need) => sheets.get(need) ?? null

/** The page that claims a settings section or a setting by this very name, or '*'. settingsform/home.js decides with it where a setting is at home. @param {string} name */
export const claimOf = (name) => areas.get(name) ?? null
