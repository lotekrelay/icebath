// What the parts of the MCP page share: the servers of the profile, how one stands, and reading what a person types or pastes to name one.

import { root, signal } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { here } from '../../link/here.js'
import { load } from '../../link/load.js'

/** @typedef {import('../../gen/plugins_mcp.js').Server} Server */
/** @typedef {import('../../gen/plugins_mcp.js').ListResponse} Listing */
/** @typedef {import('../../link/load.js').Source<Listing>} Servers */

/** What the page read last, for the number in the column. @type {import('../../core/signal.js').Signal<{ profile: string, all: Server[] } | null>} */
const seen = signal(/** @type {any} */ (null))
/** @type {Servers | undefined} */
let first

/** The servers for the page, read again while it shows, since no stream tells how a connection goes. @returns {Servers} */
export const servers = () => load(() => McpService.List({}), { every: 3000, name: 'The MCP servers' })

/** Notes what the page read. @param {Listing | undefined} now */
export function noted(now) { if (now) seen.value = { profile: here.profile.peek(), all: now.servers } }

/** How many servers there are, and whether one waits for the person. */
export function count() {
  const mine = seen.value?.profile === here.profile.value ? seen.value.all : (first ??= root(servers_)).value?.servers
  return mine ? { n: mine.length, need: mine.some(needs) } : null
}
const servers_ = () => load(() => McpService.List({}), { name: 'The MCP servers' })

/** Whether a server waits for the person: for a value or for a sign-in. @param {Server} s */
export const needs = (s) => s.enabled && s.state !== 'connected' && (s.missing.length > 0 || s.needsAuth || (s.oauth && !s.signedIn))

/** How a server stands, as a mark. Its word is the server's own. @param {Server} s @returns {import('../../ui/parts.js').Mark} */
export function markOf(s) {
  if (!s.enabled || s.state === 'disabled') return 'off'
  if (s.state === 'connected') return 'ok'
  if (needs(s)) return 'need'
  if (s.state === 'failed') return 'fail'
  return s.state === 'connecting' ? 'run' : 'off'
}

/** How a server is reached, on one line. @param {{ url: string, command: string, args: string[] }} s */
export const reach = (s) => s.url || [s.command, ...s.args].map(quoted).join(' ')

/** @param {string} word */
const quoted = (word) => (word === '' || /[\s"'\\]/.test(word) ? `'${word.replace(/'/g, `'\\''`)}'` : word)

/**
 * The words of a command line, split the way a shell splits them. Nothing in it is expanded.
 * @param {string} line
 * @returns {string[]}
 */
export function wordsOf(line) {
  /** @type {string[]} */
  const out = []
  let word = '', open = false, quote = ''
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (quote) {
      if (c === quote) quote = ''
      else if (c === '\\' && quote === '"' && /["\\$`]/.test(line[i + 1] ?? '')) word += line[++i]
      else word += c
    } else if (c === '"' || c === "'") { quote = c; open = true }
    else if (c === '\\' && i + 1 < line.length) { word += line[++i]; open = true }
    else if (/\s/.test(c)) { if (open || word) out.push(word); word = ''; open = false }
    else word += c
  }
  if (open || word) out.push(word)
  return out
}

/**
 * The servers in a pasted configuration: the settings of one server, a map of servers by name, or a whole file with one of the names other
 * programs keep that map under.
 * @param {string} text
 * @returns {{ servers: { name: string, settings: Record<string, any> }[], error: string }}
 */
export function pasted(text) {
  /** @type {any} */
  let all
  try { all = JSON.parse(text) } catch (error) { return { servers: [], error: `This is not whole JSON yet: ${/** @type {Error} */ (error).message}` } }
  const table = (/** @type {any} */ v) => !!v && typeof v === 'object' && !Array.isArray(v)
  const one = (/** @type {any} */ v) => table(v) && (typeof v.command === 'string' || typeof v.url === 'string')
  for (const key of ['mcpServers', 'mcp_servers', 'servers']) if (table(all?.[key])) { all = all[key]; break }
  if (one(all)) return { servers: [{ name: '', settings: all }], error: '' }
  const found = table(all) ? Object.entries(all).filter(([, v]) => one(v)).map(([name, settings]) => ({ name, settings })) : []
  return { servers: found, error: found.length ? '' : 'No server is in it. A server has a command or a url.' }
}

/** A name for a server, made from what it runs or where it is. The person can change it. @param {{ url?: string, words?: string[] }} from @param {string[]} taken */
export function nameFor({ url = '', words = [] }, taken) {
  let base = ''
  if (url) {
    try { const parts = new URL(url).hostname.split('.').filter((p) => !['www', 'mcp', 'api', 'com', 'app', 'io', 'dev', 'org', 'net'].includes(p)); base = parts.at(-1) ?? '' } catch { /* It is not a whole address yet. */ }
    if (/^\d*$/.test(base)) base = 'server'
  } else {
    const what = words.slice(1).find((w) => !w.startsWith('-')) ?? words[0] ?? ''
    base = (what.split('/').at(-1) ?? '').replace(/@.*$/, '').replace(/\.\w+$/, '').replace(/^(mcp-)?server-|-mcp(-server)?$|^mcp-/g, '')
  }
  base = base.toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'server'
  let name = base
  for (let n = 2; taken.includes(name); n++) name = `${base}-${n}`
  return name
}
