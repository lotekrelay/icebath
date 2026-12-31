// Other icebaths: the ones this profile reaches, what each answers, the work sent to them, and how another one reaches this profile. Two
// icebaths are paired once each has the other's address and key. One line of text carries both, made here and pasted there.

import { choose, each, h, when } from '../core/dom.js'
import { computed, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { PeersService } from '../gen/peers.js'
import { McpService } from '../gen/plugins_mcp.js'
import { RoomsService } from '../gen/plugins_rooms.js'
import { act } from '../link/act.js'
import { live, listed } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { tell } from '../link/desk.js'
import { layout, pageHead } from '../shell/layout.js'
import { settingLink } from '../shell/nav.js'
import { settingsForm } from '../settingsform/form.js'
import { schema } from '../settingsform/schema.js'
import { entryKey, writeValue } from '../settingsform/yaml.js'
import { area, form, input, segments, tabs } from '../ui/fields.js'
import { ago, moment } from '../ui/format.js'
import { browse } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, copyButton, empty, facts, kv, label, note, outcome, show, st, tag } from '../ui/parts.js'
import { checking, refusedField, toRefused } from './forms.js'
import { reveal } from '../ui/reveal.js'
import { prose } from './prose.js'

/** @typedef {import('../gen/peers.js').Peer} Peer */
/** @typedef {import('../gen/peers.js').StartedRun} StartedRun */
/** @typedef {{ address: string, profile: string, key: string }} Invitation */

/** The section of the settings this page shows. */
export const SECTIONS = ['peers']
const MARK = 'icebath-pair:'

/** What one icebath tells another to be reached, as one line of text. @param {Invitation} i */
export const written = ({ address, profile, key }) => MARK + btoa(JSON.stringify([address, profile, key])).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
/** Reads such a line, null when the text is something else. @param {string} text @returns {Invitation | null} */
export function invitation(text) {
  const t = text.trim()
  if (!t.startsWith(MARK)) return null
  try {
    const [address, profile, key] = JSON.parse(atob(t.slice(MARK.length).replace(/-/g, '+').replace(/_/g, '/')))
    return [address, profile, key].every((x) => typeof x === 'string') ? { address, profile, key } : null
  } catch { return null }
}

/** @param {import('../shell/registry.js').Visit} visit */
export function peersPage(visit) {
  const list = load(() => PeersService.List({}), { name: 'The other icebaths', every: 15_000 })
  const view = visit.param('view', 'paired')
  const add = () => editing(null, list, (name) => visit.go(name))
  const remove = act('Unpair', (/** @type {string} */ name) => PeersService.Remove({ name }), (_, name) => { list.reload(); return did(`${name} is unpaired here, and its key is gone.`) }, {
    confirm: (name) => ({ title: `Unpair ${name}?`, text: `This profile forgets the address and the key of ${name}. ${name} keeps the key it has of this profile until you replace that key here, under Invite.`, yes: 'Unpair', danger: true }) })
  /** @param {Peer} p @returns {import('../core/keys.js').Command[]} */
  const commands = (p) => [{ title: 'Edit', key: 'e', run: () => editing(p, list, (name) => visit.go(name)) }, { title: 'Unpair', key: 'Delete', danger: true, run: () => { remove.run(p.name) } }]
  return layout({
    head: pageHead({ title: 'Other icebaths', about: 'Agents on other computers that work with this one', actions: [
      button({ title: 'Invite', key: 'i', run: inviting }), button({ title: 'Pair', key: 'n', run: add }, { kind: 'go' })] }),
    main: [h('div.set-h', segments({ label: 'What to show', value: view, options: [{ value: 'paired', title: 'Paired' }, { value: 'settings', title: 'Settings' }] })), choose(() => view.value, (part) => (part === 'settings' ? settingsForm({ visit }) : show(list, (now) => [outcome(remove), browse({
      label: 'Other icebaths', items: () => now().peers, key: (p) => p.name, chosen: visit.item, focus: true, commands, need: (p) => !p.keyed,
      row: (p) => [h('b', () => p().name), st(() => (p().keyed ? 'ok' : 'need'), () => (p().keyed ? 'has a key' : 'needs a key')), h('span.muted.clip', () => p().url), h('span.muted', () => p().profile)],
      detail: (p) => peerDetail(p, () => commands(p()), visit),
      empty: () => empty('No other icebath yet', 'Pair with one to seat its agent in your rooms, message its bots and send it work.', button({ title: 'Pair', run: add }, { kind: 'go' }), button({ title: 'Invite', run: inviting })),
    })], { what: 'The other icebaths' })))],
  })
}

/** @param {() => Peer} p @param {() => import('../core/keys.js').Command[]} commands @param {import('../shell/registry.js').Visit} visit */
function peerDetail(p, commands, visit) {
  const { name } = untrack(p)
  const check = load(() => (p().keyed ? PeersService.Check({ target: name }) : null), { name: `The check of ${name}` })
  const runs = live(() => PeersService.Watch({ target: name }), { name: 'The work sent there',
    ...listed({ mark: (m) => m.listed === true, item: (m) => m.run, id: (/** @type {StartedRun} */ r) => r.run, gone: (m) => m.forgotten?.run }) })
  const state = () => (!p().keyed ? ['need', 'needs a key'] : check.state === 'loading' || check.busy ? ['run', 'asking it'] : check.state === 'broken' ? ['fail', 'not checked']
    : check.value?.problem ? ['fail', check.value.reached ? 'answers, and refuses this key' : 'does not answer'] : ['ok', 'answers'])
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', name), st(() => /** @type {any} */ (state()[0]), () => state()[1])),
      h('div.row', button({ title: 'Check again', key: 'c', run: () => check.reload() }), ...commands().map((c, i) => button({ title: c.title, key: c.key, run: () => untrack(commands)[i].run() }, { register: false, kind: c.danger ? 'no' : '' })))),
    h('p.help', () => p().note || (p().profile ? `The profile ${p().profile} there.` : 'The profile it starts with.'))),
    () => (p().keyed ? null : note('need', `${name} has no key yet, so nothing can be sent to it. Edit it and paste the key of the profile there.`)),
    () => (check.value?.problem ? note('warn', check.value.problem) : null),
    tabs({ label: `About ${name}`, value: visit.param('tab', 'about'), options: () => [
      { value: 'about', title: 'About', view: () => h('div.pad.stack',
        facts([['Address', h('code', () => p().url)], ['Profile there', () => check.value?.profile || p().profile || 'Its own choice'], ['Version', () => check.value?.version || 'Not known'], ['Takes', () => (check.value?.reached ? `${check.value.took} ms` : 'Not known')]]),
        when(() => p().needs.length > 0, () => h('div.part', label('What uses it here'), h('ul.plain', () => p().needs.map((n) => h('li', n))))),
        p().keyed ? show(check, (now) => [
          when(() => now().serves.length > 0, () => h('div.part', label('What it can do for this one'), h('ul.plain', () => now().serves.map((s) => h('li', st('ok', s)))))),
          when(() => now().lacks.length > 0, () => h('div.part', label('What it lacks'), h('ul.plain', () => now().lacks.map((s) => h('li', st('off', s))))))], { what: 'The check' }) : null) },
      { value: 'work', title: 'Work', count: () => runs.value?.size || null, view: () => work(name, runs) },
    ] }),
  ]
}

/** What was sent to the peer to do, and sending more. @param {string} target @param {import('../link/load.js').Source<Map<string, StartedRun>>} runs */
function work(target, runs) {
  const text = signal(''), session = signal(''), profile = signal('')
  const start = act('Send the work', () => PeersService.Run({ target: profile.peek().trim() ? `${target}/${profile.peek().trim()}` : target, text: text.peek(), session: session.peek().trim() }), (a) => { text.value = ''; return a.replayed ? nothing('This was sent already. It runs once.') : did(`It is ${plain(a.status)} there.`) })
  const stop = act('Stop the work', (/** @type {StartedRun} */ r) => PeersService.Stop({ target: r.target, run: r.run }), (a) => (a.standing?.error ? nothing(a.standing.error) : did(`It is ${plain(a.standing?.status ?? '')}.`)))
  const read = act('Ask how it stands', (/** @type {StartedRun} */ r) => PeersService.Status({ target: r.target, run: r.run }), (a) => did(`It is ${plain(a.standing?.status ?? '')}.`))
  const forget = act('Forget the work', (/** @type {StartedRun} */ r) => PeersService.Forget({ target: r.target, run: r.run }), (a) => (a.forgot ? did() : nothing('It was forgotten already.')), {
    confirm: (r) => (r.finished ? null : { title: 'Forget it while it runs?', text: 'It goes on there. This icebath stops following it, and its answer does not come here.', yes: 'Forget it', danger: true }) })
  const all = computed(() => [...(runs.value?.values() ?? [])].sort((a, b) => (b.started?.getTime() ?? 0) - (a.started?.getTime() ?? 0)))
  return h('div.pad.stack',
    form({ action: start, submit: 'Send it', ready: () => !!text.value.trim(), run: () => start.run() },
      area({ label: `What ${target} should do`, value: text, rows: 3 }),
      h('details', h('summary', 'More choices'), h('div.stack', input({ label: 'Profile there', value: profile, help: 'Leave it empty for the one it is paired with.' }), input({ label: 'Go on in a conversation there', value: session, help: 'The ID of the conversation. Leave it empty to start a new one.' })))),
    outcome(stop), outcome(read), outcome(forget),
    show(runs, () => h('div.part', label('Sent there'), each(() => all.value, (r) => r.run, (r) => h('article.msg',
      h('header.row.apart', h('div.row', st(() => markOf(r.value.standing?.status ?? ''), () => plain(r.value.standing?.status ?? '')), () => (r.value.standing?.waiting ? tag(`${r.value.standing.waiting} waiting there`) : null), h('time.muted', { title: () => moment(r.value.started) }, () => ago(r.value.started)), h('span.muted', () => (r.value.target === target ? '' : r.value.target))),
        h('div.row', when(() => !r.value.finished, () => [button({ title: 'Ask again', run: () => { read.run(r.peek()) } }, { small: true, kind: 'ghost' }), button({ title: 'Stop', run: () => { stop.run(r.peek()) } }, { small: true, kind: 'no' })]),
          button({ title: 'Forget', run: () => { forget.run(r.peek()) } }, { small: true, kind: 'ghost' }))),
      h('p.asked', () => reveal(r.value.text)), () => (r.value.standing?.output ? prose(r.value.standing.output) : null),
      () => [r.value.standing?.error, r.value.problem].filter(Boolean).map((line) => h('p.outcome.bad', st('fail', 'Failed', { bare: true }), h('span', line)))), () => h('p.help', 'Nothing was sent there yet.'))), { what: 'The work sent there' }))
}

/** @param {string} status */
const plain = (status) => status.replace(/_/g, ' ') || 'sent'
/** The mark of a state of work the server documents. @param {string} status @returns {import('../ui/parts.js').Mark} */
const markOf = (status) => /** @type {any} */ ({ queued: 'off', running: 'run', waiting_for_approval: 'need', stopping: 'warn', completed: 'done', failed: 'fail', cancelled: 'off' })[status] ?? 'on'

/** Pairs with another one, or changes one. @param {Peer | null} p @param {{ reload: () => void }} list @param {(name: string) => void} done */
function editing(p, list, done) {
  const line = signal(''), name = signal(p?.name ?? ''), url = signal(p?.url ?? ''), profile = signal(p?.profile ?? ''), about = signal(p?.note ?? ''), key = signal('')
  const save = act(p ? 'Change the pairing' : 'Pair with it', () => PeersService.Save({ peer: { name: name.peek().trim(), url: url.peek().trim(), profile: profile.peek().trim(), note: about.peek().trim() }, key: key.peek().trim() }), (a) => { list.reload(); return did(a.added ? `${a.peer?.name} is paired here.` : `${a.peer?.name} is saved.`) })
  const check = checking()
  const { listed: settings } = schema()
  /** The server's own rules for a pairing are those of the table it keeps them in. */
  const table = () => untrack(() => settings.value.find((s) => s.place === SECTIONS[0] && s.entry?.fields.length))
  const values = () => {
    const t = table()
    if (!t) return []
    const id = name.peek().trim()
    const typed = /** @type {Record<string, string>} */ ({ url: url.peek().trim(), profile: profile.peek().trim(), note: about.peek().trim() })
    const fields = (t.entry?.fields ?? []).map((f) => ({ key: f.key.slice(f.key.lastIndexOf('.') + 1), need: f.need })).filter((f) => f.key in typed)
    const needed = fields.filter((f) => f.need).map((f) => f.key)
    // An entry is only whole with what it needs, so each other field is looked at beside that.
    const entry = (/** @type {string[]} */ keys) => ({ key: entryKey(t.key, id), value: writeValue(Object.fromEntries(keys.map((k) => [k, typed[k]]))) })
    return [...(p ? [] : [{ field: 'name', call: { key: t.key, name: id } }]), ...(needed.length ? [{ field: needed[0], after: true, call: entry(needed) }] : []), ...fields.filter((f) => !f.need && typed[f.key]).map((f) => ({ field: f.key, after: true, call: entry([...needed, f.key]) }))]
  }
  const pasted = signal('')
  const take = () => {
    const i = invitation(line.peek())
    pasted.value = !line.peek().trim() ? '' : i ? 'good' : 'bad'
    if (i) { url.value = i.address; profile.value = i.profile; key.value = i.key }
  }
  /** @type {HTMLElement} */
  let el
  dialog(p ? `Edit ${p.name}` : 'Pair with another icebath', (close) => h('div.confirm', { ref: (/** @type {any} */ x) => { el = x } }, form({ action: save, submit: p ? 'Save' : 'Pair', cancel: close, ready: () => !!name.value.trim() && !!url.value.trim() && !check.pending.value, run: async () => {
    if (!(await check.run(values()))) return toRefused(() => el)
    const o = await save.run()
    if (o.tone === 'bad') { const f = refusedField(o); if (f) check.put(f, o.said); return toRefused(() => el) }
    close()
    tell({ tone: o.tone, said: o.said })
    done(name.peek().trim().toLowerCase())
  } },
  h('p.help', 'On the other icebath open Messaging, Other icebaths, and choose Invite. Copy the line it shows and paste it here.'),
  input({ label: 'Pairing line', value: { get value() { return line.value }, set value(v) { line.value = v; take() } }, focus: !p, type: 'password', placeholder: `${MARK}...`, error: () => (pasted.value === 'bad' ? 'That is not a pairing line. Paste all of it, or fill in the fields below.' : ''), help: () => (pasted.value === 'good' ? 'It is read. The fields below come from it.' : 'It holds the address, the profile and its key.') }),
  input({ label: 'Name here', value: name, focus: !!p, disabled: () => !!p, error: check.said('name'), help: 'What you call it in this profile, in lowercase letters, digits, "-" and "_".' }),
  input({ label: 'Address', value: url, error: check.said('url'), placeholder: 'https://', inputmode: 'url' }),
  input({ label: 'Profile there', value: profile, error: check.said('profile'), help: 'Leave it empty for the one it starts with.' }),
  input({ label: 'Its key', value: key, type: 'password', complete: 'new-password', placeholder: p?.keyed ? 'Set. Type to replace it' : '', help: 'The API key of the profile there. It is kept in this profile\'s keys file and never shown again.' }),
  input({ label: 'Note', value: about, error: check.said('note') }))))
}

/** How another icebath reaches this profile. */
function inviting() {
  dialog('Let another icebath in', () => {
    const end = load(() => McpService.Endpoint({}), { name: 'How this icebath is reached' })
    const seats = load(() => RoomsService.Capabilities({}), { name: 'What another icebath can do here' })
    const reached = load(() => PeersService.List({}), { name: 'The public address' })
    const shown = signal(false)
    const renew = act('Replace the key', (/** @type {string} */ name) => ConfigService.Unset({ key: name }), () => { end.reload(); return did('The old key works no more. This is the new one.') }, {
      confirm: () => ({ title: 'Replace the key of this profile?', text: 'Every icebath and every program that uses the key now is cut off until it gets the new one.', yes: 'Replace it', danger: true }) })
    return h('div.confirm', show(end, (now) => {
      const path = () => new URL(now().url || now().localUrl || location.origin)
      const profile = () => decodeURIComponent(/\/p\/([^/]+)\//.exec(path().pathname)?.[1] ?? '')
      const address = () => reached.value?.reachedAt || path().href.replace(/\/p\/[^/]+\/.*$/, '')
      const pairing = () => written({ address: address(), profile: profile(), key: now().key })
      return [
        h('p.help', 'Paste this line on the other icebath, under Messaging, Other icebaths, Pair. For work in both directions, pair this one with the other the same way.'),
        choose(() => now().withheld, (why) => (why ? note('warn', why) : h('div.codebox.line-code', h('pre.code', { tabindex: 0, 'aria-label': 'Pairing line' }, () => (shown.value ? pairing() : `${MARK}${'•'.repeat(24)}`)), copyButton(pairing)))),
        h('div.row', when(() => !now().withheld, () => button({ title: 'Show it', run: () => { shown.value = !shown.peek() } }, { small: true, label: () => (shown.value ? 'Hide it' : 'Show it') })), button({ title: 'Replace the key', run: () => { renew.run(now().keyVariable) } }, { small: true, kind: 'no', action: renew })),
        outcome(renew),
        note('warn', 'Whoever has this line can use the agent of this profile as you do. It works until you replace the key: it does not run out by itself.'),
        kv(() => [['Address', h('code', address())], ['Profile', profile()], ['Key kept in', h('code', now().keyVariable)]]),
        () => (reached.value && !reached.value.reachedAt ? h('p.help', 'This icebath has no public address, so another computer may not reach the one above. ', settingLink('server.public_url') ? h('a', { href: settingLink('server.public_url') }, 'Set the public address') : null) : null),
        show(seats, (s) => (s().link ? h('div.part', label('Rooms of the other icebath'), () => (s().link?.enabled ? st('ok', 'They can seat this profile as a member') : h('div.stack', st('off', 'They cannot seat this profile yet'), h('p.help', [s().link?.reasonWords, s().link?.advice].filter(Boolean).join(' '))))) : null), { what: 'What rooms can do' }),
      ]
    }, { what: 'How this icebath is reached' }))
  })
}
