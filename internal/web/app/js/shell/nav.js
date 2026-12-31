// Going somewhere. The palette, links, slash commands and the server's own actions all end here.

import { address, at, go } from '../core/router.js'
import { draft } from '../core/store.js'
import { UiActionKind } from '../gen/slash.js'
import { tell } from '../link/desk.js'
import { homeOf, settingAt } from '../settingsform/home.js'
import { pageOf, special, targetOf } from './registry.js'

/** Opens a page. @param {string} id @param {string} [item] @param {Record<string, string>} [more] @returns {boolean} False when there is no such page. */
export function openPage(id, item, more) {
  if (!pageOf(id)) return false
  go(address(id, item, more))
  return true
}

/**
 * Opens what the server calls target, on the part argument names. Nothing falls back to some other page: it returns false when no page answers
 * for the target, and the caller shows the text the server gave.
 * @param {string} target @param {string} [argument]
 */
export function openTarget(target, argument = '') {
  const page = targetOf(target)
  if (!page) return false
  const to = page.open ? page.open(argument, target) : { item: argument }
  return openPage(page.id, to.item, to.more)
}

/** The address of a setting or a settings section, on the page it is at home on. @param {string} key */
export function settingLink(key) {
  // Before the settings are read a section has no settings yet. The page it leads to then sends the person on once they are.
  const page = homeOf(settingAt(key) || key)
  if (!page) return null
  const to = page.setting ? page.setting(key) : { more: { tab: 'settings', setting: key } }
  return address(page.id, to.item, to.more)
}

/** Opens a setting or a settings section. @param {string} key @param {{ replace?: boolean }} [options] */
export function openSetting(key, options) {
  const href = settingLink(key)
  if (href) go(href, options)
  return !!href
}

/** What the person typed to a conversation and did not send. An empty session is a new conversation. @param {string} session */
export const messageDraft = (session) => draft(`message ${session}`, '')

/**
 * Opens a conversation, a new one without a session.
 * @param {{ session?: string, profile?: string, text?: string }} [to] text is put into the message field, not sent.
 */
export function openChat({ session = '', profile = '', text } = {}) {
  const page = special.console
  if (!page) return false
  if (text !== undefined) messageDraft(session).value = text
  go(address(page.id, session, { profile }))
  return true
}

/** Opens a link of the outside in a tab of its own. @param {string} href */
export function openOutside(href) {
  if (!/^https?:\/\//i.test(href)) return tell({ tone: 'warn', said: 'That link is not a web address, so it was not opened.', detail: href })
  window.open(href, '_blank', 'noopener,noreferrer')
  // A browser that blocks new tabs says nothing about it, so the address stays at hand.
  tell({ said: 'The page opened in a new tab. If you do not see it, open this address yourself.', detail: href })
}

/**
 * Does what a slash command asks of the client. It returns false when no page shows it, and the caller shows the command's text.
 * @param {import('../gen/slash.js').UiAction | null | undefined} action
 */
export function perform(action) {
  switch (action?.kind) {
    case UiActionKind.OPEN_VIEW: return openTarget(action.target, action.argument)
    case UiActionKind.OPEN_AREA: case UiActionKind.OPEN_SETTING: return openSetting(action.target)
    case UiActionKind.OPEN_WIDGET: return !!special.widgets && openPage(special.widgets.id, `${action.extension}/${action.target}`, { open: action.argument })
    case UiActionKind.CLIENT_ACTION:
      if (action.target !== 'open') return false
      openOutside(action.argument)
      return true
  }
  return false
}

/** Opens the page that has what a command line such as "/programs install ffmpeg" is about. It returns false when none has. @param {string} line */
export function openLine(line) {
  const [command, ...rest] = line.trim().replace(/^\//, '').split(/\s+/)
  return openTarget(command, rest.join(' '))
}

/** Opens a page of the client by its address, for a plain click on one of its links. @param {MouseEvent} e */
export function follow(e) {
  if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return
  const a = /** @type {HTMLAnchorElement | null} */ (e.target instanceof Element ? e.target.closest('a[href]') : null)
  if (!a || a.target || a.hasAttribute('download') || a.origin !== location.origin || !a.pathname.startsWith(address(''))) return
  e.preventDefault()
  go(a.href)
}

export { at }
