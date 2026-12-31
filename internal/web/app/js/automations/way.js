// What a browser that signed in with the password may not do, and the way to do it.

import { h, when } from '../core/dom.js'
import { SignIn } from '../gen/webapp.js'
import { webapp } from '../shell/arrival.js'
import { note } from '../ui/parts.js'

/**
 * The server treats a browser that signed in with the password as one on another computer, wherever it is. Once it refused one of the actions for
 * that, this says what does work: the same page opened from the terminal.
 * @param {import('../link/act.js').Action<any, any>[]} actions @param {string} [other] Another way there is.
 */
export function terminalWay(actions, other = '') {
  return when(() => actions.some((a) => a.outcome.value?.error?.code === 'permission_denied'), () => {
    const state = webapp()
    return when(() => state.value?.browsers.find((b) => b.current)?.signIn === SignIn.PASSWORD, () => note('warn', 'This browser signed in with the password, so the server treats it as another computer. Open this page from the terminal on the server\'s computer, with ', h('code', '/webapp'), ', and it may.', other ? ` ${other}` : ''))
  })
}
