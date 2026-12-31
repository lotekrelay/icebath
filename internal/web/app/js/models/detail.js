// One provider: how it stands, its accounts with everything the server says can be done to each, its models, and its settings.

import { choose, each, h, when } from '../core/dom.js'
import { address } from '../core/router.js'
import { effect, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { AccountAction, ProviderService } from '../gen/provider.js'
import { MethodKind } from '../gen/signin.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { writeValue } from '../settingsform/yaml.js'
import { pageHead } from '../shell/layout.js'
import { choices, form, input, tabs, toggle } from '../ui/fields.js'
import { moment } from '../ui/format.js'
import { menu } from '../ui/overlay.js'
import { dialog } from './sheet.js'
import { button, empty, iconButton, kv, note, outcome, show, st } from '../ui/parts.js'
import { modelTable } from './catalog.js'
import { troubleOf } from './side.js'
import { signIn } from './signin.js'
import { limits } from './spend.js'

/** @typedef {import('../gen/provider.js').Provider} Provider */
/** @typedef {import('../gen/provider.js').Account} Account */
/** @typedef {import('../core/keys.js').Command} Command */

/** How an account stands. The words are the server's. @param {Provider} p @param {Account} a @returns {{ mark: any, word: string }} */
export function accountMark(p, a) {
  const mark = p.disabled ? 'off' : a.status === 'ready' ? (a.active ? 'on' : 'ok') : a.status === 'limited' ? 'warn' : 'fail'
  return { mark, word: a.state }
}

const keys = [MethodKind.API_KEY, MethodKind.KEY_ENV]

/** Everything that changes a provider or its accounts. @param {() => void} again @param {(name: string) => void} moved Runs with the name a provider has after it was renamed, empty once it is gone. */
function actions(again, moved) {
  const said = (/** @type {{ said: string }} */ a) => { again(); return did(a.said) }
  const done = () => { again(); return did() }
  const cleared = (/** @type {string[]} */ all) => (all.length ? `Cleared: ${all.join(', ')}.` : '')
  return {
    enable: act('Turn the provider on or off', (/** @type {string} */ provider, /** @type {boolean} */ on) => ProviderService.SetEnabled({ provider, on }), said),
    offer: act('Show its models in lists', (/** @type {string} */ provider, /** @type {boolean} */ on) => ProviderService.SetOffered({ provider, on }), said),
    outside: act('Use what was found', (/** @type {string} */ provider, /** @type {string} */ source, /** @type {boolean} */ on) => ProviderService.SetOutside({ provider, source, on }), said),
    exhausted: act('At a limit', (/** @type {string} */ provider, /** @type {string} */ policy) => ProviderService.SetOnExhausted({ provider, policy }), done),
    use: act('Choose the account', (/** @type {string} */ provider, /** @type {string} */ account) => ProviderService.UseAccount({ provider, account }), done),
    signOut: act('Sign out', (/** @type {Provider} */ p) => ProviderService.SignOut({ provider: p.name, all: true }), (a) => { again(); return did(a.said, { detail: cleared(a.reset) }) }, {
      confirm: (p) => ({ title: `Sign out of ${p.displayName}?`, text: 'The server removes its accounts with their keys, and clears the settings that name it as the default. The provider stays in the list.', yes: 'Sign out', danger: true }) }),
    remove: act('Remove the provider', (/** @type {Provider} */ p) => ProviderService.Remove({ provider: p.name }), (a) => { again(); moved(''); return did(a.said, { detail: cleared(a.named) }) }, {
      confirm: (p) => ({ title: `Remove ${p.displayName}?`, text: 'Its accounts go with it, and every setting, conversation, schedule and task that names it loses it.', yes: 'Remove', danger: true }) }),
    rename: act('Rename the provider', (/** @type {string} */ provider, /** @type {string} */ title) => ProviderService.Rename({ provider, title }), (a) => { again(); if (a.provider) moved(a.provider.name); return did() }),
    check: act('Check the sign-in', (/** @type {string} */ provider) => ProviderService.Status({ provider, check: true }), (a) => {
      const detail = a.details.map((d) => `${d.name}: ${d.value}`)
      return a.loggedIn ? did('The provider accepts it.', { detail }) : failed(a.error, { detail })
    }),
    renew: act('Renew the sign-in', (/** @type {string} */ provider, /** @type {string} */ account) => ProviderService.Renew({ provider, account }), (a) => { again(); return a.account?.trouble ? partly(a.account.trouble) : did(a.account?.standing) }),
    clear: act('Clear the limit', (/** @type {string} */ provider, /** @type {string} */ account) => ProviderService.Reset({ provider, account }), (a) => { again(); return did(a.cleared ? 'It is tried again from now on.' : 'There was no limit to clear.') }),
    turns: act('Take turns', (/** @type {string} */ provider, /** @type {string} */ account, /** @type {boolean} */ on) => ProviderService.SetTurns({ provider, account, on }), said),
    move: act('Move the account', (/** @type {string} */ provider, /** @type {string} */ account, /** @type {number} */ priority) => ProviderService.MoveAccount({ provider, account, priority }), done),
    keep: act('Store the key', (/** @type {string} */ provider, /** @type {string} */ account) => ProviderService.KeepKey({ provider, account }), (a) => { again(); return did(a.account?.standing || 'The key is stored in icebath.') }),
    name: act('Rename the account', (/** @type {string} */ provider, /** @type {string} */ account, /** @type {string} */ name) => ProviderService.RenameAccount({ provider, account, name }), done),
    drop: act('Remove the account', (/** @type {string} */ provider, /** @type {Account} */ a) => ProviderService.RemoveAccount({ provider, account: a.name }), (a) => { again(); return did(a.said, { detail: cleared(a.named) }) }, {
      confirm: (_, a) => ({ title: `Remove the account ${a.title}?`, text: 'Its key or sign-in is deleted, and the settings and conversations that name it lose it.', yes: 'Remove', danger: true }) }),
  }
}

/** Runs an action once it is free, for a list whose choices the person goes through quickly. @template {any[]} A @param {import('../link/act.js').Action<A, any>} action @param {A} args */
async function inTurn(action, ...args) {
  while (action.running) await action.running
  return action.run(...args)
}

/** A dialog with one line to fill in. @param {string} title @param {import('../link/act.js').Action<any, any>} action @param {{ label: string, now: string, help?: string, submit: string, run: (text: string) => Promise<import('../link/outcome.js').Outcome> }} o */
function askLine(title, action, { label, now, help, submit, run }) {
  const text = signal(now)
  action.clear()
  dialog(title, (close) => h('div.confirm', form({ action, submit, cancel: close, run: async () => { if ((await run(text.peek().trim())).tone !== 'bad') close() } }, input({ label, value: text, help, focus: true }))))
}

/** Changes the address of a provider's server. A key goes to the address it was given for alone, so another server needs its own. @param {Provider} p @param {() => void} again */
export function changeAddress(p, again) {
  const to = signal(p.baseUrl), key = signal(''), why = signal('')
  const save = act('Change the address', (/** @type {string} */ address, /** @type {string | null} */ k) => ProviderService.SetAddress({ provider: p.name, address, ...(k === null ? {} : { key: k }) }), (a) => {
    if (!a.needsKey) { again(); return did(a.said) }
    why.value = `The key for ${a.from} is not sent to ${a.to}. Give the key for the new address, or leave it empty when it needs none.`
    return partly('')
  })
  dialog(`Address of ${p.displayName}`, (close) => h('div.confirm', form({
    action: save, submit: 'Change it', cancel: close, run: async () => { const o = await save.run(to.peek().trim(), why.peek() ? key.peek() : null); if (o.tone === 'good') close() } },
  input({ label: 'Server address', value: to, type: 'url', focus: true, help: 'Empty goes back to the address the provider comes with.' }),
  when(() => why.value, () => [note('warn', why.value), input({ label: 'Key for the new address', value: key, type: 'password', complete: 'new-password' })]))))
}

/** Adds an account whose key a command prints, such as one of a password manager. The server runs it whenever it needs a key. @param {Provider} p @param {() => void} again */
function keyCommand(p, again) {
  const line = signal(''), title = signal('')
  const save = act('Add the account', () => ProviderService.Connect({ provider: p.name, title: title.peek().trim(), fields: { key_cmd: writeValue(line.peek().trim()) } }), (a) => { again(); return a.account?.trouble ? partly(a.account.trouble) : did(a.account?.standing) })
  dialog(`A key for ${p.displayName} from a command`, (close) => h('div.confirm', form({ action: save, submit: 'Add it', cancel: close, ready: () => !!line.value.trim(), run: async () => { if ((await save.run()).tone !== 'bad') close() } },
    input({ label: 'Command', value: line, focus: true, placeholder: 'pass show work/api-key', help: 'It runs on the server\'s computer each time a key is needed, and prints the key and nothing else. The key itself is not stored.' }),
    input({ label: 'Name of the account', value: title, help: 'Without a name the server gives it one.' }))))
}

/** @param {{ name: string, list: import('../link/load.js').Source<import('../gen/provider.js').ListResponse>, visit: import('../shell/registry.js').Visit }} o */
export function detail({ name, list, visit }) {
  const tab = visit.param('tab', 'accounts')
  const do_ = actions(() => list.reload(), (now) => { if (now !== name) visit.go(now) })
  const find = () => list.value?.providers.find((p) => p.name === name)
  /** @type {Provider | undefined} */
  let last
  const p = () => (last = find() ?? last)
  const sign = async (/** @type {Account | null} */ a, /** @type {boolean} */ key) => {
    const now = /** @type {Provider} */ (untrack(p))
    if (await signIn({ subject: { kind: 'provider', name, account: a?.name ?? '' }, title: a ? `${key ? 'Replace the key of' : 'Sign in again to'} ${now.displayName}` : `Add an account to ${now.displayName}`, kinds: key ? keys : undefined })) list.reload()
  }
  const more = () => {
    const now = /** @type {Provider} */ (untrack(p))
    return /** @type {Command[]} */ ([
      { title: 'Rename', run: () => askLine(`Rename ${now.displayName}`, do_.rename, { label: 'Name', now: now.displayName, help: 'Empty goes back to the name it comes with. Every setting that names it follows.', submit: 'Rename', run: (t) => do_.rename.run(name, t) }) },
      { title: 'Take the key from a command', when: () => now.keyed, run: () => keyCommand(now, () => list.reload()) },
      { title: 'Change the address', when: () => now.own || !!now.baseUrl, run: () => changeAddress(now, () => list.reload()) },
      { title: 'Clear every limit', when: () => now.accounts.some((a) => a.status === 'limited'), run: () => { do_.clear.run(name, '') } },
      { title: now.disabled ? 'Turn it on' : 'Turn it off', run: () => { do_.enable.run(name, now.disabled) } },
      { title: 'Sign out of every account', danger: true, when: () => now.accounts.length > 0, run: () => { do_.signOut.run(now) } },
      { title: 'Remove the provider', danger: true, run: () => { do_.remove.run(now) } }])
  }
  return show(list, () => choose(() => !!p(), (there) => (!there
    ? [pageHead({ title: name }), empty('This provider is not here', 'It was renamed or removed, or it is in another profile.', h('a.btn', { href: address('providers') }, 'All providers'))]
    : [
      pageHead({
        title: () => /** @type {Provider} */ (p()).displayName, up: () => [{ title: 'Providers', href: address('providers') }],
        actions: [button({ title: 'Check it', key: 'k', run: () => { do_.check.run(name) } }, { action: do_.check, class: 'spare' }), button({ title: 'Add an account', key: 'a', run: () => { sign(null, false) } }, { kind: 'go' }),
          iconButton('more', 'More for this provider', (e) => menu(/** @type {Element} */ (e.currentTarget), more), { 'aria-haspopup': 'menu' })],
      }),
      head(/** @type {() => Provider} */ (p), list, do_),
      parts({ label: 'Parts of the provider', value: tab, options: () => [
        { value: 'accounts', title: 'Accounts', count: () => p()?.accounts.length || null, view: () => accounts(/** @type {() => Provider} */ (p), do_, sign) },
        { value: 'models', title: 'Models', view: () => models(/** @type {() => Provider} */ (p), list, do_) },
        { value: 'settings', title: 'Settings', view: () => settingsForm({ sections: [/** @type {Provider} */ (untrack(p)).section], visit }) }] }),
    ])), { what: 'The provider' })
}

/** Tabs the focus lands on when the page is opened. @param {Parameters<typeof tabs>[0]} o */
function parts(o) {
  const all = tabs(o), line = /** @type {HTMLElement} */ (all[0])
  effect(() => {
    o.value.value
    // The arrows move from the tab that shows, whichever one the page was on before.
    queueMicrotask(() => {
      const held = line.contains(document.activeElement)
      for (const b of line.querySelectorAll('button')) {
        const on = b.getAttribute('aria-selected') === 'true'
        b.tabIndex = on ? 0 : -1
        b.toggleAttribute('data-focus', on)
        if (on && held) b.focus()
      }
    })
  })
  return all
}

/** @param {() => Provider} p @param {import('../link/load.js').Source<import('../gen/provider.js').ListResponse>} list @param {ReturnType<typeof actions>} do_ */
function head(p, list, do_) {
  const mark = () => (p().disabled ? 'off' : p().ready ? (troubleOf(p()) ? 'warn' : 'ok') : 'fail')
  return h('div.prov-head', h('div.row', st(mark, () => p().state), () => (list.value?.primaryProvider === p().name ? st('on', `answers first, with ${list.value.primaryModel}`) : null)),
    h('p.help', () => p().standing || p().description),
    () => { const why = troubleOf(p()) || (p().ready ? '' : p().why); return why && why !== p().standing ? note(p().disabled ? '' : 'warn', why) : null },
    () => (p().instead && !p().ready ? h('p.help', p().instead) : null),
    kv(() => [['Address', p().baseUrl], ['Its key comes from', p().credentialSource], ['Get a key', p().signupUrl && !p().ready ? h('a', { href: p().signupUrl, target: '_blank', rel: 'noopener noreferrer' }, p().signupUrl) : '']]),
    when(() => p().accountUsage, () => h('div.acct.alone', limits(() => p().accountUsage))),
    outcome(do_.check), outcome(do_.clear), outcome(do_.renew), outcome(do_.exhausted), outcome(do_.use), outcome(do_.move), outcome(do_.enable), outcome(do_.outside), outcome(do_.offer), outcome(do_.turns), outcome(do_.keep))
}

/** @param {() => Provider} p @param {ReturnType<typeof actions>} do_ @param {(a: Account | null, key: boolean) => void} sign */
function accounts(p, do_, sign) {
  /** The command for an action the server says applies to an account. @param {string} action @param {Account} a @returns {Command | null} */
  const command = (action, a) => {
    const name = p().name
    switch (action) {
      case AccountAction.SIGN_IN: return { title: 'Sign in again', run: () => sign(a, false) }
      case AccountAction.EDIT_KEY: return { title: 'Replace the key', run: () => sign(a, true) }
      case AccountAction.RENEW: return { title: 'Renew the sign-in', run: () => { do_.renew.run(name, a.name) } }
      case AccountAction.CLEAR_LIMIT: return { title: 'Clear the limit', run: () => { do_.clear.run(name, a.name) } }
      case AccountAction.ROTATION: return { title: a.rotate ? 'Leave it out of the turns' : 'Take turns with the others', run: () => { do_.turns.run(name, a.name, !a.rotate) } }
      case AccountAction.MOVE_UP: return { title: 'Try it earlier', run: () => { do_.move.run(name, a.name, a.place - 1) } }
      case AccountAction.MOVE_DOWN: return { title: 'Try it later', run: () => { do_.move.run(name, a.name, a.place + 1) } }
      case AccountAction.STORE_KEY: return { title: 'Store the key in icebath', run: () => { do_.keep.run(name, a.name) } }
      case AccountAction.RENAME: return { title: 'Rename', run: () => askLine(`Rename ${a.title}`, do_.name, { label: 'Name of the account', now: a.title, submit: 'Rename', run: (t) => do_.name.run(name, a.name, t) }) }
      case AccountAction.REMOVE: return { title: 'Remove', danger: true, run: () => { do_.drop.run(name, a) } }
    }
    return null
  }
  const commands = (/** @type {Account} */ a) => a.actions.flatMap((x) => command(x, a) ?? [])
  // The ways of choosing among the accounts, and what happens at a limit, in the server's words.
  const ways = load(() => (p().accounts.length > 1 ? ConfigService.Options({ key: `${p().section}.account` }) : null), { name: 'The ways to choose an account' })
  const atLimit = load(() => (p().accounts.length > 1 ? ConfigService.Options({ key: `${p().section}.on_exhausted` }) : null), { name: 'What happens at a limit' })
  const chosen = { get value() { return p().pinned ? p().account : ways.value?.options.find((o) => o.current)?.value ?? '' }, set value(v) { inTurn(do_.use, p().name, v).then(() => ways.reload()) } }
  const policy = { get value() { return p().onExhausted }, set value(v) { inTurn(do_.exhausted, p().name, v) } }
  const asked = (/** @type {import('../gen/config.js').Option} */ o) => ({ value: o.value, title: o.title || o.value, off: o.unavailable })
  return h('div.scroll',
    when(() => ways.value && atLimit.value, () => h('div.pick-account', h('div.f', h('label', { htmlFor: 'which-account' }, 'Which account is used'), choices({ value: chosen, tied: { id: 'which-account' }, options: () => (ways.value?.options ?? []).map(asked) }), h('p.help', () => ways.value?.options.find((o) => o.value === chosen.value)?.description ?? '')),
      when(() => p().pinned, () => h('div.f', h('label', { htmlFor: 'at-limit' }, 'When that one is at its limit'), choices({ value: policy, tied: { id: 'at-limit' }, options: () => (atLimit.value?.options ?? []).map(asked) }))))),
    h('div.accounts', { 'data-rows': '', role: 'list', 'aria-label': 'Accounts' }, each(() => p().accounts, (a) => `${a.fromProfile} ${a.name}`, (a) => {
      const facts = () => /** @type {[string, any][]} */ ([
        ['Signed in as', a.value.identity], ['From', a.value.program || a.value.credentialSource], ['Key command', a.value.keyCmd], ['Fingerprint', a.value.fingerprint], ...Object.entries(a.value.fields),
        ['At its limit until', a.value.resets ? moment(a.value.resets) : ''], ['The provider said', a.value.reason && a.value.reason !== a.value.trouble ? a.value.reason : ''],
        ['Runs out', a.value.expires ? `${moment(a.value.expires)}${a.value.renewable ? '. The server renews it by itself.' : ''}` : ''], ['Borrowed from the profile', a.value.fromProfile]])
      return h('div.account-row', { role: 'listitem', 'data-row': '', tabindex: -1, 'aria-label': () => `${a.value.title}, ${a.value.state}` },
        h('div.row.apart', h('span.row', h('span.order', { 'aria-hidden': 'true' }, () => a.value.place + 1), h('b', () => a.value.title), st(() => accountMark(p(), a.value).mark, () => accountMark(p(), a.value).word), () => (a.value.rotate ? h('span.tag', 'takes turns') : null))),
        () => (a.value.trouble ? note('warn', a.value.trouble) : a.value.missing ? h('p.help', a.value.missing) : null), kv(facts),
        h('div.row.acts', each(() => commands(a.value), (c) => c.title, (c) => button({ title: c.peek().title, run: (e) => c.peek().run(e) }, { small: true, kind: c.peek().danger ? 'no' : '' }))))
    }, () => (p().outsideUsed ? null : empty(p().keyed || p().signsIn ? 'No account yet' : 'It needs no account', () => (p().keyed || p().signsIn ? 'Sign in or add a key, and the agent can use it.' : p().standing), p().keyed || p().signsIn ? button({ title: 'Sign in or add a key', run: () => sign(null, false) }, { kind: 'go' }) : null)))),
    () => (p().outsideUsed && p().outsideSource ? h('div.account-row', h('div.row', h('b', p().outsideSource), st('on', 'found on the server\'s computer')), h('p.help', 'It is used as it is there. Nothing of it is stored in icebath.'), h('div.row.acts', button({ title: 'Stop using it', run: () => { do_.outside.run(p().name, p().outsideSource, false) } }, { small: true, action: do_.outside }))) : null),
    () => p().ignored.map((source) => h('div.account-row', h('div.row', h('b', source), st('off', 'not used')), h('div.row.acts', button({ title: 'Use it again', run: () => { do_.outside.run(p().name, source, true) } }, { small: true, action: do_.outside })))))
}

/** @param {() => Provider} p @param {import('../link/load.js').Source<import('../gen/provider.js').ListResponse>} list @param {ReturnType<typeof actions>} do_ */
function models(p, list, do_) {
  return h('div.scroll', h('div.pad.row.offered', toggle({ label: 'Offer its models in lists of models', on: () => !p().hidden, run: (on) => { do_.offer.run(p().name, on) }, disabled: () => do_.offer.pending.value, bare: true }), h('span', 'Offer its models in lists of models'),
    h('span.help', () => (p().hidden ? 'They can still be named in settings.' : p().models.length ? `${p().models.length} of them are offered.` : 'All of them are offered.'))),
  modelTable({ from: () => [p()], list, own: p }))
}

