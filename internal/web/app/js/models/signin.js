// Signing in to anything the server signs in to: a model provider, an MCP server, an extension, the account of a tool or of a program. Every place
// uses this one sheet. The ways, the questions, the links and the reasons are the server's, and nothing is known here about any of them by name.
//
//   import { followSignIn, signIn, signInAccount, signInMark, signInPanel } from '../models/signin.js'
//
//   const signed = await signIn({ subject: { kind: 'mcp', name: 'acme' } })
//     Opens the sheet over the page. It gives { signIn, identity, added, again, tools, toolsError } once the sign-in worked, with a notice that says
//     so, and null when the person left. Only what the person set off may call it, such as a button.
//
//   signInAccount({ subject: { kind: 'tool', name: 'spotify' }, done: () => list.reload() })
//     The whole account of a subject as a part of a page: its state, its facts, and signing in, renewing and signing out.
//
//   signInPanel({ subject, done, back })
//     The sheet's content alone, for a sign-in that is one step of a form. It stops the sign-in when it leaves the page.
//
//   const mark = signInMark(signIn)          // { mark, word } for st(), from a SignIn of SignInService.List
//
//   const follow = followSignIn({ title: 'Sign in to acme', profile })
//     The client's part of a sign-in that other work began, such as McpService.Add. Put follow.view on the page and call follow.hear(step) with every
//     step the work sends, from the progress function of its task. Leave remote, relay and here of the request unset: the server knows where
//     this browser is, and a browser cannot catch the return of another one. follow.cancel() ends the sign-in. Call follow.end() once the work is over:
//     the work's own answer says how the sign-in went, and the last step does not always come.
//
// What these draw carries data-place, so css/models.css reaches it on the page of another place too.
//
// An action whose server answers that a sign-in is missing opens the sheet by itself and runs again once it is settled (act and task of
// link/act.js). To say which one, return { ...failed(said), need: 'signin', subject: { kind, name, account, profile } } from its
// outcome.
//
// Every one of them takes profile: the profile the sign-in is for, such as the one of the conversation whose request asks for it. Left out it is the
// window's own. The sheet names a profile that is not the window's.
//
// Options of signIn, signInPanel and signInAccount: subject { kind, name, account }. profile. kinds: only ways of these kinds, such as keys alone (MethodKind
// of gen/signin.js). settings: settings of the sign-in by name. draft: the subject's settings that are not saved yet, as a JSON object. title:
// what stands over the sheet. instead: commands offered above the ways. back: leaves a panel.

import { choose, each, h, when } from '../core/dom.js'
import { arrive } from '../core/focus.js'
import { clock } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ProviderService } from '../gen/provider.js'
import { Failure, MethodKind, SignInService, State } from '../gen/signin.js'
import { SignIn as Standing } from '../gen/webapp.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { webapp } from '../shell/arrival.js'
import { file, input, select } from '../ui/fields.js'
import { moment, span } from '../ui/format.js'
import { dialog } from './sheet.js'
import { button, copyButton, empty, kv, note, outcome, show, st } from '../ui/parts.js'
import { flow, opens } from './flow.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../core/keys.js').Command} Command */
/** @typedef {import('./flow.js').Subject} Subject */
/** @typedef {import('./flow.js').Signed} Signed */
/** @typedef {import('../gen/signin.js').SignIn} SignIn */
/** @typedef {import('../gen/signin.js').Method} Method */
/**
 * @typedef {object} Options
 * @property {Subject} subject
 * @property {string} [profile] Whose sign-in it is. Empty is the window's profile.
 * @property {string[]} [kinds]
 * @property {Record<string, string>} [settings]
 * @property {string} [draft]
 * @property {string} [title]
 * @property {Command[]} [instead]
 * @property {() => void} [back]
 */

/**
 * Opens the sheet and waits until the sign-in worked or the person left.
 * @param {Options} o
 * @returns {Promise<Signed | null>}
 */
export function signIn(o) {
  return new Promise((resolve) => {
    /** @type {Signed | null} */
    let signed = null, called = ''
    const name = signal(o.title ?? 'Sign in')
    dialog(/** @type {any} */ (() => name.value), (close) => h('div.confirm', signInPanel({
      ...o, back: o.back ?? close, named: (title) => { called = title; if (!o.title) name.value = `Sign in to ${title}` },
      done: (s) => { signed = s; welcome(s, o.profile, called); close() },
    })), { onclose: () => resolve(signed) })
  })
}

/** Whether a profile is another one than the window's. @param {string | undefined} profile */
const foreign = (profile) => !!profile && profile !== here.profile.value

/** Says whose sign-in or model it is when it is not the window's own. @param {string | undefined} profile */
export const whose = (profile) => when(() => foreign(profile), () => note('warn', 'This is for the profile ', h('strong', profile), () => `. This window is in ${here.profile.value}, which stays as it is.`))

/** Says that a sign-in worked. @param {Signed} s @param {string} [profile] @param {string} [called] What it is to, when that says more than the name of the account. */
export function welcome(s, profile, called = '') {
  const where = untrack(() => foreign(profile)) ? ` in the profile ${profile}` : ''
  const title = called || s.signIn.title || s.signIn.subject?.name || ''
  tell({ tone: s.toolsError ? 'warn' : 'good', said: s.identity ? `You are signed in to ${title} as ${s.identity}${where}.` : `You are connected to ${title}${where}.`, detail: s.toolsError })
}

const marks = {
  [State.UNSPECIFIED]: ['off', 'Not checked'], [State.SIGNED_OUT]: ['off', 'Not signed in'], [State.SIGNED_IN]: ['ok', 'Signed in'],
  [State.REVOKED]: ['fail', 'Sign in again'], [State.CHANGED]: ['warn', 'Changed, sign in again'], [State.UNNEEDED]: ['ok', 'Needs no sign-in'],
}
/** How a sign-in stands, as a mark and its word. @param {SignIn | null | undefined} s @returns {{ mark: any, word: string }} */
export function signInMark(s) {
  const [mark, word] = marks[/** @type {keyof typeof marks} */ (s?.state ?? State.UNSPECIFIED)] ?? marks[State.UNSPECIFIED]
  return { mark, word }
}

/** What is known about a sign-in, for kv. @param {SignIn} s @returns {[string, Child][]} */
export const signInFacts = (s) => [
  ['Signed in as', s.identity], ...s.details.map((d) => /** @type {[string, Child]} */ ([d.name, d.value])),
  ['Runs out', s.expires ? `${moment(s.expires)}${s.renews ? '. The server renews it by itself.' : ''}` : ''],
  ['May', s.scopes.join(', ')], ['Lacks', s.missingScopes.join(', ')], ['Sign-in page', s.pageHost], ['Code goes to', s.tokenHost], ['Used at', s.hosts.join(', ')],
]

/**
 * The account of a subject: how it stands, signing in, renewing and signing out.
 * @param {Omit<Options, 'back'> & { done?: () => void, look?: boolean }} o look also asks a program that alone knows its account, which starts it.
 */
export function signInAccount({ done = () => {}, look = false, ...o }) {
  const profile = o.profile || here.profile.peek()
  const { kind, name, account = '' } = o.subject
  const subject = { kind, name, account }
  const list = load(() => SignInService.List({ profile, subject, look }), { name: o.title ?? 'The account' })
  const changed = () => { list.reload(); done() }
  const renew = act('Renew the sign-in', () => SignInService.Renew({ profile, subject }), (a) => { changed(); return did(a.said) })
  const out = act('Sign out', () => SignInService.SignOut({ profile, subject }), (a) => { changed(); return did(a.said) }, {
    confirm: () => ({ title: `Sign out of ${list.peek()?.signIns[0]?.title ?? name}${foreign(o.profile) ? ` in the profile ${profile}` : ''}?`, text: 'The server removes the saved sign-in. You can sign in again at any time.', yes: 'Sign out', danger: true }) })
  return h('div.account', { data: { place: 'models' } }, whose(o.profile), show(list, (now) => {
    const s = () => now().signIns[0]
    return when(s, () => [
      h('div.row', st(() => signInMark(s()).mark, () => signInMark(s()).word), () => (s().flow ? st('run', 'A sign-in runs') : null)),
      () => (s().detail ? h('p.help', s().detail) : null), () => (s().unready ? note('warn', s().unready) : null),
      kv(() => signInFacts(s())),
      h('div.row.acts',
        when(() => s().methods.length, () => button({ title: 'Sign in', run: async () => { if (await signIn(o)) changed() } }, { label: () => (s().state === State.SIGNED_IN || s().state === State.REVOKED || s().state === State.CHANGED ? 'Sign in again' : 'Sign in'), disabled: () => !!s().unready && !s().methods.some((m) => m.outside) })),
        when(() => s().renews && s().state === State.SIGNED_IN, () => button({ title: 'Renew it now', run: () => { renew.run() } }, { action: renew })),
        when(() => s().signsOut, () => button({ title: 'Sign out', run: () => { out.run() } }, { kind: 'no', action: out }))),
      outcome(renew), outcome(out)])
  }, { what: o.title ?? 'The account' }))
}

/**
 * A list of things to pick from, one below the other. The arrows move and Enter takes one.
 * @template T
 * @param {{ label: string, items: () => T[], key: (item: T) => string, title: (item: T) => Child, about?: (item: T) => Child, end?: (item: T) => Child, pick: (item: T) => void, group?: (item: T) => string, off?: (item: T) => boolean, none?: () => Child }} o
 */
export function pickList({ label, items, key, title, about, end, pick, group, off, none }) {
  /** @returns {{ k: string, head?: string, item?: T }[]} */
  const lines = () => {
    let last = ''
    return items().flatMap((item) => {
      const g = group?.(item) ?? '', line = { k: `i ${key(item)}`, item }
      if (!g || g === last) return [line]
      last = g
      return [{ k: `g ${g} ${key(item)}`, head: g }, line]
    })
  }
  return h('div.ways', { 'data-rows': '', role: 'group', 'aria-label': label, 'data-focus': true }, each(lines, (l) => l.k, (l) => (l.peek().head
    ? h('div.label.plain', l.peek().head)
    : h('button.way', { type: 'button', 'data-row': '', tabindex: -1, 'aria-disabled': () => (off?.(/** @type {T} */ (l.value.item)) ? 'true' : null), onclick: () => { const i = /** @type {T} */ (l.peek().item); if (!off?.(i)) pick(i) } },
      h('b', () => title(/** @type {T} */ (l.value.item))), h('span.end', () => end?.(/** @type {T} */ (l.value.item)) ?? null), h('span.help', () => about?.(/** @type {T} */ (l.value.item)) ?? null))), none))
}

/** Enter in the search over a list to pick from takes the first hit. @param {KeyboardEvent} e */
export function takeFirst(e) {
  const at = /** @type {HTMLInputElement} */ (e.target)
  if (e.key !== 'Enter' || !at.matches('.search input') || !at.value.trim()) return
  e.preventDefault()
  const box = /** @type {Element} */ (e.currentTarget), first = /** @type {HTMLElement | null} */ (box.querySelector('.way'))
  first?.click()
}

/** A way with what the person has to know before they start it. @typedef {{ m: Method, browser: boolean }} Way */

/**
 * The whole sign-in where it is put: choosing a way, then the way itself.
 * @param {Options & { done: (signed: Signed) => void, named?: (title: string) => void, told?: boolean }} o told says that whose sign-in it is stands above it already.
 */
export function signInPanel(o) {
  const subject = { kind: o.subject.kind, name: o.subject.name, account: o.subject.account ?? '' }
  const profile = o.profile || here.profile.peek()
  const list = load(() => SignInService.List({ profile, subject }), { name: 'The ways to sign in' })
  const f = flow(o.done)
  /** @type {import('../core/signal.js').Signal<Way | null>} */
  const way = signal(/** @type {Way | null} */ (null))
  const outside = signal(/** @type {Method | null} */ (null))
  /** Set while the person says something before the sign-in starts, such as the name of a second account. */
  const asking = signal(false)
  const stop = act('Stop the other sign-in', (/** @type {string} */ id) => SignInService.Cancel({ profile, id }), () => { list.reload(); return did() })
  /** @type {HTMLElement} */
  let box
  const come = () => arrive(() => box)
  const ways = computed(() => (list.value?.signIns[0]?.methods ?? []).filter((m) => !o.kinds?.length || o.kinds.includes(m.kind))
    .flatMap((m) => [{ m, browser: false }, ...(m.browser && !m.outside ? [{ m, browser: true }] : [])]))
  const begin = (/** @type {Way} */ w, /** @type {string} */ title = '', /** @type {string} */ into = '') => {
    asking.value = false
    f.start({ subject, profile, method: w.m.name, title, into, draft: o.draft, settings: { ...o.settings, ...(w.browser ? { browser: 'true' } : {}) } })
    come()
  }
  const pick = (/** @type {Way} */ w) => {
    if (w.m.outside) { outside.value = w.m; return }
    outside.value = null
    way.value = w
    if (w.m.needsName || w.m.through) { asking.value = true; come() } else begin(w)
  }
  const single = () => ways.value.length + (o.instead?.length ?? 0) < 2
  const leave = async () => {
    await f.cancel()
    const lone = untrack(single)
    f.reset()
    way.value = null
    asking.value = false
    if (lone && o.back) o.back()
    else come()
  }
  effect(() => { const title = list.value?.signIns[0]?.title; if (title) untrack(() => o.named?.(title)) })
  // A key is all there is to ask for, so its field comes at once. A way that opens a page waits for the person to say so.
  let first = true
  effect(() => {
    const s = list.value?.signIns[0], all = ways.value
    if (!s || !first) return
    first = false
    const only = all[0]
    if (all.length === 1 && single() && !s.unready && !s.flow && !only.m.outside && !only.m.needsName && !only.m.through && [MethodKind.API_KEY, MethodKind.KEY_ENV].includes(/** @type {any} */ (only.m.kind))) untrack(() => { way.value = only; f.start({ subject, profile, method: only.m.name, draft: o.draft, settings: o.settings }) })
  })

  // The person opened it, so the focus goes to the first choice once the server gave the ways.
  come()
  return h('div.signin', { data: { place: 'models' }, ref: (/** @type {any} */ x) => { box = x } }, o.told ? null : whose(o.profile), show(list, (now) => {
    const s = () => now().signIns[0]
    return choose(() => (!s() ? 'none' : !way.value ? 'ways' : asking.value ? 'before' : 'run'), (at) => {
      if (at === 'none') return empty('There is nothing to sign in to here', 'The server does not know it.')
      if (at === 'before') return before(/** @type {Way} */ (way.peek()), profile, begin, leave)
      if (at === 'run') return running(f, { title: () => (way.value ? titleOf(way.value) : ''), again: f.again, leave, other: () => !single() })
      return [
        () => (s().unready ? note('warn', s().unready) : null),
        () => ((s().state === State.REVOKED || s().state === State.CHANGED) ? note('warn', `${signInMark(s()).word}. `, s().detail) : s().identity ? h('p.help', `Signed in as ${s().identity}.`) : null),
        when(() => s().flow, () => note('', h('div.row.apart', h('span', 'Another sign-in to this runs. Starting one here ends it.'), button({ title: 'Stop it', run: () => { stop.run(s().flow) } }, { small: true, action: stop })))),
        outcome(stop),
        pickList({
          label: 'Ways to sign in', key: (w) => (w.instead ? `instead ${w.instead.title}` : `${w.m?.name} ${w.browser}`),
          items: () => /** @type {any[]} */ ([...(o.instead ?? []).map((instead) => ({ instead })), ...ways.value]),
          title: (w) => (w.instead ? w.instead.title : titleOf(w)), about: (w) => (w.instead ? w.instead.about : aboutOf(w)),
          end: (w) => (w.m?.outside ? 'outside icebath' : null), off: (w) => !w.instead && !w.m.outside && !!s().unready,
          pick: (w) => { if (w.instead) w.instead.run(); else pick(w) },
          none: () => h('p.help.none', 'The server offers no way to sign in to this.'),
        }),
        () => (outside.value ? h('div.elsewhere', { role: 'status' }, h('b', outside.value.title), h('p.prose', outside.value.elsewhere)) : null),
        o.back ? h('div.row.acts', button({ title: 'Back', run: o.back }, { kind: 'ghost' })) : null,
      ]
    })
  }, { what: 'The ways to sign in' }))
}

/** @param {Way} w */
const titleOf = (w) => (w.browser ? `${w.m.title}, in a browser` : w.m.title)

/** @param {Way} w */
function aboutOf({ m, browser }) {
  const parts = [browser ? m.browser : m.about]
  if (m.readsComputer) parts.push('It uses what is on the server\'s computer')
  if (m.exclusive) parts.push('A new sign-in ends the earlier ones of the same person')
  if (m.through) parts.push('It is saved with another provider that this one shares it with')
  for (const [name, why] of Object.entries(m.shared)) parts.push(`${name}: ${why}`)
  return parts.map((p) => p.replace(/\.$/, '')).filter(Boolean).join('. ')
}

/** What is asked before a way starts: what a second account is called, and which provider keeps it. @param {Way} w @param {string} profile @param {(w: Way, title: string, into: string) => void} begin @param {() => void} back */
function before(w, profile, begin, back) {
  const title = signal(''), into = signal('')
  const keepers = load(() => (w.m.through ? ProviderService.List({ profile }) : null), { name: 'The providers' })
  const fits = () => (keepers.value?.providers ?? []).filter((p) => p.spec === w.m.through?.name || p.name === w.m.through?.name)
  return h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); begin(w, title.peek().trim(), into.peek()) } }, h('h3', titleOf(w)),
    w.m.needsName ? input({ label: 'Name of the new account', value: title, focus: true, help: 'An account is connected this way already. Without a name the server gives it one.' }) : null,
    when(() => fits().length > 0, () => select({ label: 'Save it with', value: into, focus: !w.m.needsName, options: () => [{ value: '', title: fits()[0].displayName }, ...fits().slice(1).map((p) => ({ value: p.name, title: p.displayName }))] })),
    h('div.row.acts', button({ title: 'Go on', run: () => {} }, { kind: 'go', type: 'submit', focus: !w.m.needsName }), button({ title: 'Back', run: back }, { kind: 'ghost' })))
}

/** What a failure is called where its reason alone does not say it. @type {Record<string, string>} */
const endings = {
  [Failure.EXPIRED]: 'It took too long', [Failure.UNREACHABLE]: 'The sign-in service did not answer', [Failure.REPLACED]: 'Another sign-in took over', [Failure.UNSAVED]: 'It worked, and the server could not save it',
  [Failure.EMPTY]: 'It ended without an account', [Failure.CANCELLED]: 'It was cancelled',
}

/** Whether this browser came from somewhere else than the server's computer, as far as the server knows: it signed in with the password. */
function away() {
  const state = webapp()
  return () => state.value?.browsers.find((b) => b.current)?.signIn === Standing.PASSWORD
}

/**
 * A sign-in that runs, or how it failed.
 * @param {ReturnType<typeof flow>} f @param {{ title: () => string, again?: () => void, leave?: () => void, other?: () => boolean }} o
 */
function running(f, { title, again, leave, other = () => false }) {
  const { view } = f
  const far = away()
  const link = computed(() => view.value.link)
  /** The browser comes back to the server's computer. It cannot from another one, and the person brings the address then. */
  const returns = () => !!view.value.redirect && !view.value.code && !view.value.pasted && f.going()
  const failed = () => { const o = f.run.outcome.value; return !f.going() && o?.tone === 'bad' && !o.error?.stopped && !f.refused() ? o : null }
  const waits = () => (!view.value.id ? 'Starting the sign-in' : f.cancelling.pending.value ? 'Cancelling' : view.value.ask && view.value.answered ? 'Checking your answer' : view.value.pasted ? 'Finishing the sign-in' : view.value.ask ? ''
    : view.value.code ? 'Waiting until you entered the code' : link.value ? 'Waiting until you are done in the browser' : 'Working on it')
  /** @type {HTMLElement} */
  let box
  // Something new to do takes the focus only when nothing has it, such as after the button that led here went away.
  effect(() => {
    view.value.ask; link.value; failed()
    // What had the focus leaves the page with the step it was part of, a moment after this runs.
    setTimeout(() => { const at = document.activeElement; if (!box?.isConnected) return; if (!at || at === document.body || (box?.contains(at) && !at.matches('input,textarea,button,a'))) arrive(() => box) })
  })
  return h('div.flow', { ref: (/** @type {any} */ x) => { box = x } },
    h('h3', title),
    () => (view.value.lines.length ? h('div.lines', view.value.lines.map((l) => h('p', l))) : null),
    when(() => link.value && !failed(), () => h('div.goto',
      () => (view.value.opened === 'blocked' ? note('warn', 'This browser did not open the page by itself. Open it here.') : view.value.opened === 'opened' ? h('p.help', 'The page is open in a new tab of this browser.') : h('p.help', 'Open this page and finish there.')),
      h('div.row.linkline', () => (opens(link.value) ? h('a.btn', { href: link.value, target: '_blank', rel: 'noopener noreferrer', 'data-focus': true, class: () => (view.value.opened === 'opened' ? '' : 'go') }, () => (view.value.opened === 'opened' ? 'Open it again' : 'Open the page')) : null), h('code.clip', { title: link.value }, link.value), copyButton(() => link.value)))),
    when(() => view.value.code && !failed(), () => h('div.code-row', h('span.help', 'Enter this code there'), h('output.usercode', () => view.value.code), copyButton(() => view.value.code))),
    choose(() => (view.value.ask && !failed() ? `${view.value.ask.ask}\n${view.value.ask.secret}` : ''), (k) => (k ? question(f, leave) : null)),
    when(returns, () => paste(f, far)),
    when(() => f.going() && waits() !== '', () => waiting(waits, () => view.value.began)),
    when(failed, () => {
      const o = /** @type {import('../link/outcome.js').Outcome} */ (failed())
      const head = endings[f.failure.value]
      return h('div.ended', note(f.failure.value === Failure.CANCELLED ? 'warn' : 'need', h('strong', head ? `${head}. ` : ''), o.said, o.next ? h('p.pre', o.next) : null),
        h('div.row.acts', again ? button({ title: 'Try again', run: again }, { kind: 'go', focus: true }) : null, leave ? button({ title: other() ? 'Another way' : 'Back', run: leave }, { kind: 'ghost' }) : null))
    }),
    when(() => f.going() && !(view.value.ask && !view.value.ask.confirm), () => (leave ? h('div.row.acts', button({ title: 'Cancel', run: leave }, { kind: 'ghost', action: f.cancelling })) : null)))
}

/** That the sign-in waits, and for how long once that is worth saying. @param {() => string} what @param {() => number} since */
function waiting(what, since) {
  const now = clock()
  return h('div.row', { role: 'status' }, st('run', what), h('span.muted.num', { 'aria-hidden': 'true' }, () => (now.value - since() > 10_000 ? span(Math.round((now.value - since()) / 1000) * 1000) : '')))
}

/** @param {ReturnType<typeof flow>} f @param {() => boolean} far */
function paste(f, far) {
  const text = signal('')
  const field = () => h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); f.paste(text.peek().trim()) } },
    input({ label: 'The address the browser ended on', value: text, focus: far(), error: () => (f.pasting.outcome.value?.tone === 'bad' ? f.pasting.outcome.value.said : ''), help: 'Copy the whole address, also when its page did not load.' }),
    h('div.row.acts', button({ title: 'Send it', run: () => {} }, { type: 'submit', action: f.pasting, disabled: () => !text.value.trim() })))
  return choose(far, (now) => (now
    ? [h('p.help', 'After you signed in, the browser goes to an address on the server\'s computer, which does not load from here. Paste that address.'), field()]
    : h('details', h('summary', 'The page after the sign-in did not load?'), h('p.help', 'You come back by yourself when this browser runs on the server\'s computer. When it does not, the last page stays empty, and its address finishes the sign-in.'), field())))
}

const MOST = 1 << 20

/** What a file says, as the server takes it: text as it is, anything else in base64. @param {File} f */
async function contents(f) {
  if (f.size > MOST) throw new Error('That file is larger than a sign-in takes, which is 1 MB.')
  const data = new Uint8Array(await f.arrayBuffer())
  try { return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(data) } catch { return btoa(Array.from(data, (b) => String.fromCharCode(b)).join('')) }
}

/** The question that waits. It keeps what was typed while the server looks at it, and after the server refused it. @param {ReturnType<typeof flow>} f @param {(() => void) | undefined} leave */
function question(f, leave) {
  const step = () => /** @type {import('../gen/signin.js').Step} */ (f.view.value.ask)
  let last = untrack(step)
  const q = () => (last = step() ?? last)
  const { ask, secret, confirm, choices, other } = untrack(q)
  const text = signal(''), chosen = signal(/** @type {File | null} */ (null)), wrong = signal(''), picked = signal('')
  const busy = () => f.view.value.answered && f.going()
  /** What is wrong with the answer, until the person changes it. */
  const over = signal(/** @type {any} */ (null))
  const refusal = () => { const r = f.refused(); return r && r !== over.value ? r : null }
  const why = () => wrong.value || refusal()?.said || ''
  const edited = () => { wrong.value = ''; over.value = untrack(f.refused) }
  effect(() => { text.value; chosen.value; untrack(edited) })
  /** @type {HTMLElement} */
  let el
  // What was refused is marked, so typing replaces it and an arrow key goes on editing it.
  effect(() => { if (refusal()) queueMicrotask(() => { const at = document.activeElement; if (at instanceof HTMLInputElement && at.type !== 'file' && el?.contains(at)) at.select() }) })
  const next = () => { const r = refusal(); return r?.next ? h('p.help.pre', r.next) : null }
  const send = async () => {
    if (untrack(busy)) return
    try { f.answer(chosen.peek() ? await contents(/** @type {File} */ (chosen.peek())) : text.peek()) } catch (error) { wrong.value = error instanceof Error ? error.message : String(error) }
  }
  const problem = () => h('div', { 'aria-live': 'polite' }, () => (why() ? h('p.e', { role: 'alert' }, why()) : null))
  if (confirm) {
    return h('div.form', { ref: (/** @type {any} */ x) => { el = x } }, h('p.prose', ask), problem(), next, h('div.row.acts', button({ title: 'I have done it', run: () => { f.answer('') } }, { kind: 'go', focus: true, disabled: busy })))
  }
  // A longer question stands over its field, because a label is one line.
  const long = ask.length > 72
  const typed = (/** @type {string} */ label, /** @type {boolean} */ focus) => input({ label, value: text, type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off', focus, error: why })
  // A question may take an empty answer, such as for its default, which its words say. A key and a file cannot be empty.
  const needs = secret || untrack(q).file
  const buttons = () => h('div.row.acts', button({ title: 'Go on', run: () => {} }, { kind: 'go', type: 'submit', disabled: () => !busy() && needs && !chosen.value && !text.value }), leave ? button({ title: 'Cancel', run: leave }, { kind: 'ghost', action: f.cancelling }) : null)
  if (choices.length) {
    return h('div.form', { ref: (/** @type {any} */ x) => { el = x } }, h('p.prose', ask), problem(), next,
      pickList({ label: 'Answers', items: () => q().choices, key: (c) => c.value, title: (c) => c.title || c.value, about: (c) => c.about, end: (c) => (busy() && picked.value === c.value ? st('run', 'Checking') : null), off: busy, pick: (c) => { picked.value = c.value; f.answer(c.value) } }),
      other ? h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } }, input({ label: 'Or type another answer', value: text, type: secret ? 'password' : 'text' }), buttons()) : leave ? h('div.row.acts', button({ title: 'Cancel', run: leave }, { kind: 'ghost', action: f.cancelling })) : null)
  }
  return h('form.form', { ref: (/** @type {any} */ x) => { el = x }, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } },
    long || untrack(q).file ? h('p.prose', ask) : null,
    untrack(q).file
      ? [file({ label: 'A file of this computer', value: chosen, help: 'It is sent to the server and never shown.' }), input({ label: 'Or the path of a file on the server\'s computer', value: text, error: why })]
      : typed(long ? 'Your answer' : ask, true),
    next, buttons())
}

/**
 * The client's part of a sign-in that other work began.
 * @param {{ title?: string, profile?: string }} [o]
 * @returns {{ view: Child, hear: (step: import('../gen/signin.js').Step) => void, cancel: () => Promise<void>, end: () => void, active: () => boolean }} active says whether a sign-in shows.
 */
export function followSignIn({ title = 'Sign in', profile } = {}) {
  const f = flow(undefined, profile)
  const seen = () => f.going() || f.run.outcome.value !== null
  return { view: h('div.signin', { data: { place: 'models' } }, when(seen, () => [whose(profile), running(f, { title: () => title, leave: () => { f.cancel() } })])), hear: f.follow, cancel: f.cancel, end: f.unfollow, active: f.going }
}

