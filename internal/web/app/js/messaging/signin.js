// The one way this place signs in to anything: the sheet every place uses, which web-models brings.

import { want } from '../link/desk.js'

/**
 * Opens the sign-in for a subject of the server and gives whether it is settled.
 * @param {{ kind: string, name: string, account?: string }} subject @param {string} said Why it is needed, in the server's words. @param {string} [profile]
 */
export const signInTo = (subject, said, profile = '') => want('signin', said, { ...subject, profile })
