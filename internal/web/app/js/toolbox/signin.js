// Signing in, for every page of the Toolbox. The sheet, the account of a subject and the part of a sign-in that other work began are the ones of
// the Models place, and this file is the only one of the Toolbox that knows where they are.

import * as sheet from '../models/signin.js'

/** @typedef {{ kind: 'mcp' | 'extension' | 'tool' | 'program' | 'provider', name: string, account?: string }} Subject */

/**
 * Opens the sign-in sheet for a subject of the server. Only what the person set off may call it.
 * @param {Subject} subject
 * @param {{ profile?: string, title?: string, draft?: string }} [options] profile is whose sign-in it is: the window's own when it is left out.
 * @returns {Promise<boolean>} Whether the sign-in worked.
 */
export const signIn = async (subject, options = {}) => !!(await sheet.signIn({ subject, ...options }))

/**
 * The account of a subject as a part of a page: how it stands, signing in, renewing and signing out.
 * @param {Subject} subject
 * @param {{ profile?: string, title?: string, done?: () => void }} [options] done is called after every change.
 */
export const account = (subject, options = {}) => sheet.signInAccount({ subject, ...options })

/**
 * The client's part of a sign-in that other work began, such as adding an MCP server. Its view goes on the page, and hear takes every step.
 * @param {{ title?: string, profile?: string }} [options]
 */
export const following = (options) => sheet.followSignIn(options)

/** How a sign-in stands, as a mark and its word for st(). @param {Parameters<typeof sheet.signInMark>[0]} s */
export const standing = (s) => sheet.signInMark(s)
