// The sign-in of a server the agent wants to connect. The browser comes back to an address on the server's computer. When this browser cannot
// reach that one it ends on a page that does not load, and the person hands over its address here.

import { each, h } from '../../core/dom.js'
import { signal, untrack } from '../../core/signal.js'
import { SignInService } from '../../gen/signin.js'
import { act } from '../../link/act.js'
import { did } from '../../link/outcome.js'
import { form, input } from '../../ui/fields.js'
import { button, outcome } from '../../ui/parts.js'
import { reveal } from '../../ui/reveal.js'

/** What was pasted for a sign-in, kept while the request changes around it. @type {Map<string, import('../../core/signal.js').Signal<string>>} */
const pasted = new Map()

/** The address the browser comes back to, which a request gives only as a part of the link. It serves to name the address to the person and nothing
 * else. @param {string} link */
export function returnsTo(link) {
  try { return new URL(new URL(link).searchParams.get('redirect_uri') ?? '').origin } catch { return '' }
}

/** @typedef {import('../../link/queue.js').Request & { kind: 'connection' }} Asked */

/** The sign-ins of a request that wait for the browser. The request goes on while its rows change, so it is read live. @param {() => Asked} asked */
export const connectionSignIns = (asked) => each(() => asked().item.targets.filter((t) => t.signin && t.connectUrl && !t.resolved), (t) => `${t.signin} ${t.connectUrl}`, (row) => {
  const t = row.peek(), text = pasted.get(t.signin) ?? signal('')
  pasted.set(t.signin, text)
  const at = { id: t.signin, profile: untrack(asked).profile }
  // accepted is for a client that catches the return itself. An address that does not fit is refused.
  const answer = act('Hand over the address', () => SignInService.Answer({ ...at, pasted: text.peek().trim() }), (a) => { void a.accepted; pasted.delete(t.signin); return did() })
  const stop = act('Stop the sign-in', () => SignInService.Cancel(at), () => did())
  const back = returnsTo(t.connectUrl)
  return h('div.signin-back', { 'aria-label': `Signing in to ${t.name}`, role: 'group' },
    form({ action: answer, submit: 'Hand it over', ready: () => !!text.value.trim(), run: () => answer.run() },
      h('p.help', `After you signed in to ${reveal(t.name)}, the browser goes back to icebath${back ? ' at ' : ''}`, back ? h('code', back) : null, '. If that page does not load, copy its whole address from the address bar and paste it here.'),
      input({ label: `Address the browser ended on for ${reveal(t.name)}`, value: text })),
    h('div.row', button({ title: `Stop signing in to ${reveal(t.name)}`, run: () => { stop.run() } }, { small: true, kind: 'ghost', action: stop })), outcome(stop))
})
