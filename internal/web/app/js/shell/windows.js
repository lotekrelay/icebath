// The server this window is on: who else is attached, the profile, and whether the web client stays on.

import { choose, each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { ProfileService } from '../gen/profile.js'
import { ServerService } from '../gen/server.js'
import { SignIn, State, WebappService } from '../gen/webapp.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { ongoing } from '../link/sessions.js'
import { moveTo, profiles, readProfiles, signOut } from '../link/server.js'
import { toggle } from '../ui/fields.js'
import { ago, number } from '../ui/format.js'
import { icon } from '../ui/icons.js'
import { overlay } from '../ui/overlay.js'
import { button, copyButton, label, outcome, show, st } from '../ui/parts.js'
import { address, at } from '../core/router.js'
import { keepOn, launched, terminals, webapp } from './arrival.js'
import { openPage } from './nav.js'
import { pageOf, special } from './registry.js'

/** The name of the server's computer. */
export const hostName = () => load(() => ConfigService.Files({}), { name: 'The name of the server' })

/** The button at the top. @param {import('../link/load.js').Source<import('../gen/config.js').FilesResponse>} files */
export function serverChip(files) {
  const from = () => launched.value
  const { attached } = terminals(from()?.session ?? '')
  return h('button.chip', { type: 'button', 'aria-haspopup': 'dialog', title: 'This server and its windows', onclick: (/** @type {any} */ e) => windows(e.currentTarget, files) },
    () => (from() ? h('span', { class: { gone: () => attached() === false } }, icon('term')) : null), icon('web'),
    h('span.chip-t', () => files.value?.host || location.hostname, ' ', h('span.muted', () => `@${here.profile.value}`)),
    () => (here.phase.value === 'lost' ? st('warn', 'lost', { bare: true }) : null))
}

/** @param {Element} button_ @param {import('../link/load.js').Source<import('../gen/config.js').FilesResponse>} files */
function windows(button_, files) {
  overlay((close) => {
    const state = webapp()
    const keep = keepOn()
    const out = act('Sign the browser out', (/** @type {string} */ id) => WebappService.SignOut({ id }), (a) => did(a.signedOut ? '' : 'It was signed out already.'))
    const move = act('Change the profile', (/** @type {string} */ name) => ProfileService.Switch({ name }), (a) => { moveTo(a.profile?.name ?? ''); return did() })
    const link = signal('')
    const invite = act('Make a link for another browser', () => WebappService.Launch({}), (a) => { link.value = a.url; return did() })
    const session = () => (special.console && at.value.page === special.console.id ? at.value.item : launched.value?.session ?? '')
    const viewers = load(() => (session() ? ServerService.Viewers({ sessionId: session() }) : null), { every: 5000, name: 'Who shows this conversation' })
    readProfiles().catch(() => {})
    const elsewhere = () => (viewers.value?.viewers ?? []).filter((v) => v.kind !== 'webapp')
    const others = () => profiles.value?.profiles.find((p) => p.name === here.profile.value)?.windows ?? 0
    const talks = () => (ongoing.value?.sessions ?? []).filter((s) => !s.subagentId).slice(0, 6)
    /** Who may end a conversation. The others write beside it or follow it. @param {import('../gen/plugins_agent.js').LiveSession} s */
    const by = (s) => (!s.holder ? (s.surface && s.watchers === 0 ? s.surface : 'nobody') : s.holder === here.window ? 'this browser' : s.shared ? 'the terminal' : 'another window')
    /** @param {'web' | 'term' | 'chat'} mark @param {any} name @param {any} state_ @param {any[]} lines @param {any} [action] */
    const row = (mark, name, state_, lines, action) => h('div.win', h('span.muted', icon(mark)), h('div.grow', h('div.row.apart', h('b', name), state_), lines.map((l) => (l ? h('div.help.clip', l) : null))), action)
    return h('div.pop.windows', { role: 'dialog', 'aria-label': 'This server' },
      h('div.win-h', h('div.clip', h('b', () => files.value?.host || location.hostname), ' ', h('span.muted', location.host)), () => (here.phase.value === 'on' ? st('ok', 'connected') : st('warn', 'looking for it'))),
      h('div.win-l', label('Attached to this server')),
      show(state, (now) => each(() => now().browsers, (b) => b.id, (b) => row('web', () => (b.value.current ? 'This browser' : agent(b.value.userAgent)),
        () => (b.value.current ? st('on', 'you') : b.value.connected ? st('ok', 'attached') : st('off', 'not open')),
        [() => (b.value.current ? agent(b.value.userAgent) : `from ${b.value.from}`), () => (agent(b.value.userAgent) === 'Browser' && now().browsers.filter((x) => agent(x.userAgent) === 'Browser').length > 1 ? b.value.userAgent || 'It does not say what it is' : ''), () => `${b.value.signIn === SignIn.LINK ? 'Opened from the terminal' : 'Signed in with the password'}, ${ago(b.value.signedIn)}`],
        when(() => !b.value.current, () => button({ title: 'Sign out', run: () => { out.run(b.peek().id) } }, { small: true, kind: 'ghost', action: out })))), { what: 'The signed-in browsers' }),
      each(elsewhere, (v, i) => `${v.name} ${v.kind} ${i}`, (v) => row(v.peek().kind === 'tui' ? 'term' : 'chat', () => (v.value.kind === 'tui' ? 'Terminal' : v.value.name || v.value.kind), st('on', 'attached'),
        ['Shows this conversation', () => (v.value.idleSeconds === null ? '' : v.value.idleSeconds < 60 ? 'Somebody is typing there' : `Last used ${ago(new Date(Date.now() - v.value.idleSeconds * 1000))}`)])),
      () => (others() ? h('p.help.win-more', others() === 1 ? 'One other window uses this profile.' : `${number(others())} other windows use this profile.`) : null),
      outcome(out),
      when(() => talks().length > 0, () => [h('div.win-l', label('Who holds each conversation')), each(talks, (s) => s.sessionId, (s) => h('a.win.talk-of', { href: () => (special.console ? address(special.console.id, s.value.sessionId, { profile: s.value.profile }) : null), onclick: () => close() },
        h('span.muted', icon('chat')), h('span.clip.grow', () => s.value.title || s.value.preview || 'Untitled'), st(() => (by(s.value) === 'nobody' ? 'off' : by(s.value) === 'this browser' ? 'on' : 'ok'), () => by(s.value))))]),
      h('div.win-l', label('Profile')),
      h('div.win-p', { 'data-rows': '', role: 'listbox', 'aria-label': 'Profile' }, each(() => profiles.value?.profiles ?? [], (p) => p.name, (p) => h('button.ni', {
        type: 'button', role: 'option', 'data-row': '', tabindex: -1, 'aria-current': () => (p.value.name === here.profile.value ? 'true' : null), 'aria-selected': () => String(p.value.name === here.profile.value),
        disabled: () => !!p.value.unusable, title: () => p.value.unusable || p.value.elsewhere || p.value.description, onclick: () => { move.run(p.peek().name) },
      }, st(() => (p.value.name === here.profile.value ? 'on' : 'off'), () => p.value.displayName || p.value.name), h('span.muted.clip', () => p.value.unusable || p.value.model)))),
      outcome(move),
      when(() => !!pageOf('profiles'), () => h('div.win-f.slim', button({ title: 'Manage profiles', run: () => { close(); openPage('profiles') } }, { small: true, kind: 'ghost' }))),
      choose(() => state.value?.state, (now) => (now === undefined ? null : h('div.win-f', h('div.grow', h('b', 'Keep the web client on'),
        h('div.help', () => (state.value?.state === State.ON ? (state.value.remoteProblem ? 'On: browsers on this computer can open it.' : 'On: browsers on other computers sign in with the password.') : 'Off: it closes when nobody is attached.'))),
      toggle({ label: 'Keep the web client on', bare: true, on: () => state.value?.state === State.ON, run: (on) => { keep.run(on) }, disabled: () => keep.pending.value })))),
      outcome(keep),
      when(() => link.value !== '', () => h('div.win-f.link-out', h('div.grow', h('b', 'Open this in the other browser'), h('div.help', 'It signs in one browser on the server\'s computer, within a minute.'), h('code.clip', link)), copyButton(() => link.value))),
      outcome(invite),
      h('div.win-f', button({ title: 'Sign out this browser', run: () => { close(); signOut() } }, { small: true }), button({ title: 'Open in another browser', run: () => { invite.run() } }, { small: true, kind: 'ghost', action: invite }), button({ title: 'Connect another server', run: () => { other.value = !other.peek() } }, { small: true, kind: 'ghost' })),
      when(() => other.value, () => elsewhereForm()))
  }, { kind: 'pop', at: button_, focus: 'self', onclose: () => { other.value = false } })
}
const other = signal(false)

/** Another server has a web client of its own, at its own address. */
function elsewhereForm() {
  const to = signal('')
  return h('form.win-f', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); goTo(to.peek()) } },
    h('input.in', { type: 'text', value: to, 'aria-label': 'Address of the other server', placeholder: 'https://server.example:7433', oninput: (/** @type {any} */ e) => { to.value = e.target.value } }), button({ title: 'Open', run: () => {} }, { type: 'submit', small: true }))
}

/** Opens the web client of another server in this tab. It returns false when the text is no address. @param {string} text */
export function goTo(text) {
  try {
    const url = new URL(/^https?:\/\//i.test(text.trim()) ? text.trim() : `http://${text.trim()}`)
    location.href = url.origin + '/webapp/'
    return true
  } catch { return false }
}

/** @param {string} text @param {[string, string][]} names */
const called = (text, names) => names.find(([mark]) => text.includes(mark))?.[1] ?? ''

/**
 * A browser by its name and system, from what it calls itself, the way the terminal names it: "Firefox on Linux", without a system nobody knows,
 * and "Browser" for a program nobody knows. A list with more than one of those shows what they call themselves too.
 * @param {string} text
 */
export function agent(text) {
  // Later browsers name the ones they descend from too, so the order matters.
  const name = called(text, [['Edg', 'Edge'], ['OPR/', 'Opera'], ['Firefox/', 'Firefox'], ['Chrome/', 'Chrome'], ['Safari/', 'Safari']])
  const system = called(text, [['Android', 'Android'], ['iPhone', 'iPhone'], ['iPad', 'iPad'], ['Windows', 'Windows'], ['Mac OS X', 'macOS'], ['Linux', 'Linux']])
  return !name ? 'Browser' : system ? `${name} on ${system}` : name
}
