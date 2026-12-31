// Webhooks: addresses other services post to, each of which has the agent work, passes a message on, or fires a schedule.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { address } from '../core/router.js'
import { WebhooksService } from '../gen/plugins_webhooks.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did, failed, partly } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { saving } from '../settingsform/schema.js'
import { layout, pageHead } from '../shell/layout.js'
import { openPage, settingLink } from '../shell/nav.js'
import { area, form, input, select, tabs } from '../ui/fields.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, code, copyButton, empty, facts, iconButton, kv, note, outcome, show, st, tag } from '../ui/parts.js'
import { markOf, openMade, runTime, time, views, wordOf } from './parts.js'
import { hookDialog, hookOf } from './webhookform.js'

/** @typedef {import('../gen/plugins_webhooks.js').Hook} Hook */
/** @typedef {import('../gen/plugins_webhooks.js').ListResponse} Listed */
/** @typedef {import('../core/keys.js').Command} Command */

/** Whether events reach the webhooks at all. @param {Listed} l */
const hears = (l) => !!l.listener && l.listener.listening && l.listener.served
/** How a webhook stands: it takes events only while the listener does. @param {Hook} k @param {Listed} l @returns {[import('../ui/parts.js').Mark, string]} */
const standing = (k, l) => (k.problem ? ['fail', 'cannot be used'] : k.disabled ? ['off', 'off'] : hears(l) ? ['ok', 'listening'] : ['warn', 'not reachable'])

/** @param {import('../shell/registry.js').Visit} visit */
export function webhooksPage(visit) {
  const source = live(() => WebhooksService.Watch({}), { name: 'The webhooks' })
  const add = () => { const now = source.peek(); if (now) hookDialog({ listed: now, done: (hook, secret) => { openMade(visit, hook.name); if (secret) secretDialog(hook, secret, false) } }) }
  const asked = visit.param('new')
  effect(() => { if (asked.value && source.value) untrack(() => { asked.value = ''; queueMicrotask(add) }) })
  const renew = renewing()
  return layout({
    head: pageHead({ title: 'Webhooks', about: 'Work that other services start', actions: [
      when(() => (source.value?.owners.length ?? 0) > 0, () => h('button.btn', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => [{ title: 'Renew every subscription', run: () => { renew.run('') } }, ...(source.peek()?.owners ?? []).map((o) => ({ title: `Renew ${o.title}`, run: () => { renew.run(o.key) } }))]) }, 'Subscriptions')),
      button({ title: 'New webhook', key: 'n', run: add }, { kind: 'go' })] }),
    main: [show(source, (now) => () => listening(now()), { loading: () => null, what: 'The webhooks' }), views('Webhooks', visit, () => [
      { value: 'webhooks', title: 'Webhooks', count: () => source.value?.hooks.length || null, view: () => list(source, visit, add, renew) },
      { value: 'calls', title: 'Calls', view: () => calls('') },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ])],
  })
}

/** Why no event arrives, and what turns that around. @param {Listed} l */
function listening(l) {
  if (hears(l) || !l.listener) return null
  const on = saving()
  const at = l.listener
  if (at.problem) return note('need', h('div.row.apart', h('div', h('strong', 'Nothing can reach the webhooks.'), h('div', at.problem)), h('a.btn.sm', { href: settingLink('webhook_listener.address') }, 'Change the address')))
  if (!at.enabled) return note('warn', h('div.row.apart', h('div', h('strong', 'The listener is off, so no event arrives.'), h('div', `Turned on, it listens on ${at.address}.`)), button({ title: 'Turn it on', run: () => { on.run([{ key: 'webhook_listener.enabled', value: 'true' }], { title: 'the listener', undo: [{ key: 'webhook_listener.enabled', value: 'false' }] }) } }, { small: true, action: on })))
  return note('warn', at.listening ? 'The listener is on, and no icebath takes the events of this profile right now.' : `The listener is on and starts on ${at.address} in a moment.`)
}

const renewing = () => act('Renew the subscriptions', (/** @type {string} */ owner) => WebhooksService.Renew({ owner }), (a) => {
  const detail = [a.renewed.length ? `Renewed: ${a.renewed.join(', ')}` : '', a.created.length ? `Made anew: ${a.created.join(', ')}` : '', a.removed.length ? `Removed: ${a.removed.join(', ')}` : '', a.lost.length ? `Were gone: ${a.lost.join(', ')}` : '', ...a.problems]
  return a.problems.length ? partly(a.said, { detail }) : did(a.said, { detail })
})

/** @param {import('../link/load.js').Source<Listed>} source @param {import('../shell/registry.js').Visit} visit @param {() => void} add @param {ReturnType<typeof renewing>} renew */
function list(source, visit, add, renew) {
  const turn = act('Turn the webhook on or off', (/** @type {Hook} */ k) => WebhooksService.Save({ original: k.name, revision: k.revision, hook: { ...hookOf(k), disabled: !k.disabled } }), (a) => did(a.hook?.disabled ? 'It takes no events now.' : 'It takes events again.'))
  const rotate = act('Make a new secret', (/** @type {Hook} */ k) => WebhooksService.Rotate({ name: k.name }), (a) => { if (a.hook && a.secret) secretDialog(a.hook, a.secret, true); return a.secret ? did(`${a.hook?.name} has a new secret.`) : failed('The server gave no secret.') },
    { confirm: (k) => ({ title: `Make a new secret for ${k.name}?`, text: 'Whoever sends to it needs the new one. The old one is taken for a while longer, as long as the settings say.', yes: 'Make it' }) })
  const remove = act('Remove the webhook', (/** @type {Hook} */ k) => WebhooksService.Remove({ name: k.name }), (_, k) => did(`${k.name} is gone.`), { confirm: (k) => ({ title: `Remove ${k.name}?`, text: 'Its address stops working at once, events that wait are dropped, its runs are stopped, and the record of its calls is cleared.', yes: 'Remove', danger: true }) })
  /** Whether the service signs with a secret the person carries over. @param {Hook} k */
  const posted = (k) => !k.unsigned && (source.peek()?.kinds.find((x) => x.name === k.kind)?.posted ?? false)
  /** @param {Hook} k @returns {Command[]} */
  const commands = (k) => [
    { title: 'Send a test', key: 't', run: () => testing(k) },
    { title: 'Change', key: 'e', when: () => !k.managed && !k.declared, run: () => { const now = source.peek(); if (now) hookDialog({ hook: k, listed: now, done: (hook, secret) => { openMade(visit, hook.name); if (secret) secretDialog(hook, secret, false) } }) } },
    { title: k.disabled ? 'Turn on' : 'Turn off', key: 'p', when: () => !k.managed && !k.declared, run: () => { turn.run(k) } },
    { title: 'New secret', key: 's', when: () => !k.managed && !k.declared && posted(k), run: () => { rotate.run(k) } },
  ]
  /** @param {Hook} k @returns {Command[]} */
  const more = (k) => [
    { title: 'Renew its subscriptions', when: () => !!k.renewalOwner, run: () => { renew.run(k.renewalOwner) } },
    { title: 'Remove', key: 'Delete', danger: true, when: () => !k.managed && !k.declared, run: () => { remove.run(k) } },
  ]
  return show(source, (now) => browse({
    label: 'Webhooks', items: () => now().hooks, key: (k) => k.name, chosen: visit.item, focus: true, need: (k) => !!k.problem, commands: (k) => [...commands(k), ...more(k)],
    row: (k) => [h('b.clip', () => k().name), st(() => standing(k(), now())[0], () => standing(k(), now())[1]), h('span.muted.clip', () => k().description || k().deliverShown), h('span.muted', () => k().events.slice(0, 2).join(', ') || 'any event')],
    detail: (k) => {
      const part = visit.param('part', 'calls')
      return [
        h('div.dh', h('div.row.apart', h('h2', () => k().name, ' ', st(() => standing(k(), now())[0], () => standing(k(), now())[1])), h('div.row', commandButtons(() => commands(k())), when(() => more(k()).some((c) => c.when?.() !== false), () => iconButton('more', 'More for this webhook', (e) => menu(/** @type {Element} */ (e.currentTarget), () => more(untrack(k))))))), h('p.help', () => k().description)),
        outcome(turn), outcome(rotate), outcome(remove), outcome(renew),
        () => (k().problem ? h('div.why', note('need', k().problem)) : null),
        () => (k().declared || k().managed ? h('div.why', note('', k().managed || 'It is written in the settings and is changed there.', ' ', k().setting && settingLink(k().setting.split('.').slice(0, 2).join('.')) ? h('a', { href: settingLink(k().setting.split('.').slice(0, 2).join('.')) }, 'Open the setting') : null)) : null),
        h('div.address', h('span.muted', 'Address'), h('code', () => k().url), copyButton(() => k().url)),
        facts([['Starts', () => starts(k())], ['Takes', () => k().events.join(', ') || 'Every event'], ['The answer goes to', () => k().deliverShown || 'Nowhere'], ['Signed', () => (k().unsigned ? 'No, and only from the server\'s own computer' : now().schemes.find((s) => s.name === k().scheme)?.title ?? k().scheme)]]),
        when(() => !!k().previousUntil, () => h('p.help.pad', 'The secret before this one is taken until ', time(() => k().previousUntil), '.')),
        h('div.innertabs', tabs({ label: 'About the webhook', value: part, options: () => [
          { value: 'calls', title: 'Calls', view: () => calls(untrack(k).name) },
          { value: 'setup', title: 'Setting it up', view: () => setup(k, now) },
          { value: 'about', title: 'What it does', view: () => about(k) },
        ] })),
      ]
    },
    empty: () => empty('No webhook yet', 'A webhook is an address you give to a service such as GitHub. Each time something happens there, the agent gets to work on it.', button({ title: 'New webhook', run: add }, { kind: 'go' })),
  }), { what: 'The webhooks' })
}

/** @param {Hook} k */
const starts = (k) => (k.cronJob ? h('a', { href: address('schedules', k.cronJob) }, k.cronTitle || k.cronJob) : k.deliverOnly ? 'No agent. The message is passed on' : 'The agent')

/** What a sender has to do. @param {() => Hook} k @param {() => Listed} now */
const setup = (k, now) => h('div.pad.stackish',
  when(() => k().sender.length > 0, () => h('section', h('div.label', 'What the sender does'), h('ol.steps-list', () => k().sender.map((l) => h('li', l))))),
  h('p.help', () => (k().unsigned ? 'It has no secret. It takes events from the server\'s own computer alone.' : k().sender.length ? 'The secret was shown once, when it was made. Make a new one if it is lost.' : 'icebath sets this up with the service by itself.')),
  () => { const s = now().schemes.find((x) => x.name === k().scheme); return s ? kv([['Signature', s.title], ['How', s.about], ['A call can be repeated', s.replayable ? 'Yes: this kind of signature holds no time' : '']]) : null },
  () => (k().details.length ? h('section', h('div.label', 'What the service has'), k().details.map((d) => h('p.help', d))) : null))

/** @param {() => Hook} k */
const about = (k) => h('div.pad.stackish', () => (k().prompt ? code(k().prompt, { label: 'What it tells the agent', class: 'answer' }) : h('p.help', 'The agent gets the whole event as it came.')), kv(() => [
  ['Skills', k().skills.join(', ')], ['Toolsets', k().restricted ? k().toolsets.join(', ') || 'None' : ''], ['May change without asking', k().writable.join(', ')], ['Script', k().script], ['Only when', k().filters], ['One run for all with', k().coalesceKey], ['Waits', k().coalesceKey ? `${k().coalesceWindow || 'the usual'} seconds after the last one, ${k().coalesceMaxWait || 'the usual'} at most` : ''],
  ['Resources', k().resources.join(', ')], ['Changes', k().changes.join(', ')], ['With what changed', k().resourceData ? 'Yes' : ''], ['Chats can answer', k().mirror ? 'Yes' : ''], ['Made', k().created ? runTime(/** @type {Date} */ (k().created)) : ''], ['Made by', k().agent ? 'The agent' : ''],
]))

/** The calls a webhook got, as they come in. @param {string} name Empty for those of every webhook. */
function calls(name) {
  const source = live(() => WebhooksService.WatchDeliveries({ name }), { name: 'The calls' })
  return h('div.scroll', show(source, (now) => table({
    label: 'Calls', items: () => now().deliveries, key: (d) => `${d.id} ${d.at?.getTime()} ${d.hook}`,
    columns: [
      { title: 'When', width: '180px', cell: (d) => () => (d().at ? runTime(/** @type {Date} */ (d().at)) : '') }, .../** @type {import('../ui/list.js').Column<import('../gen/plugins_webhooks.js').Delivery>[]} */ (name ? [] : [{ title: 'Webhook', class: 'name', cell: (/** @type {any} */ d) => () => d().hook }]),
      { title: 'What came of it', width: '150px', cell: (d) => st(() => markOf(d().status), () => wordOf(d().status)) }, { title: 'Event', class: name ? 'name' : '', cell: (d) => () => d().event }, { title: 'Answered', right: true, wide: true, cell: (d) => () => (d().code ? String(d().code) : '') },
      { title: 'About it', class: 'desc', wide: true, cell: (d) => () => [d().reason, d().previous ? tag('with the old secret') : null] }, { title: 'Run', right: true, wide: true, cell: (d) => () => (d().run ? h('a', { href: address('runs', d().run), tabindex: -1 }, 'Show') : '') },
    ],
    open: (d) => { if (d.run) openPage('runs', d.run) },
    empty: () => empty('No call yet', name ? 'Send it a test to see one, or have the service send something.' : 'Every call a webhook gets is here, with what the server answered.'),
  }), { what: 'The calls' }))
}

/** Sends an event of icebath's own, signed like the real ones. @param {Hook} k */
function testing(k) {
  const event = signal(k.events[0] ?? ''), payload = signal('')
  const test = act('Send the test', () => WebhooksService.Test({ name: k.name, event: event.peek().trim(), payload: payload.peek().trim() }), (a) => {
    const said = `It answered ${a.status}.`, detail = [a.note, a.answer]
    return a.status >= 200 && a.status < 300 ? did(said, { detail }) : failed(said, { detail })
  })
  const bad = () => { const t = payload.value.trim(); if (!t) return ''; try { JSON.parse(t); return '' } catch (e) { return `This is not JSON: ${e instanceof Error ? e.message : e}.` } }
  dialog(`Send ${k.name} a test`, (close) => h('div.confirm', form({ action: test, submit: 'Send it', cancel: close, ready: () => !bad(), run: () => { test.run() } },
    h('p.help', 'It does what a real event does: a run starts, and its answer goes where answers go.'),
    k.events.length ? select({ label: 'Event', value: event, focus: true, options: () => k.events.map((e) => ({ value: e, title: e })) }) : input({ label: 'Event', value: event, placeholder: 'test', focus: true }),
    area({ label: 'What it carries', value: payload, rows: 6, placeholder: '{"action": "opened"}', help: 'As JSON. Empty sends a small test event.', error: bad }))))
}

/**
 * Shows a secret the one time the server gives it, also when the window moved to another profile meanwhile: there is no second time. Nothing keeps it: it is gone from the page once the dialog closes.
 * @param {Hook} hook @param {string} secret @param {boolean} rotated
 */
function secretDialog(hook, secret, rotated) {
  dialog(rotated ? `The new secret of ${hook.name}` : `${hook.name} is there`, (close) => h('div.confirm',
    note('warn', h('strong', 'This is the only time the secret shows. '), 'Copy it to the service that sends the events. If it is lost, make a new one.'),
    h('div.f', h('div.flabel', 'Secret'), h('div.secretbox', h('code', { tabindex: 0, 'aria-label': 'Secret' }, secret), copyButton(() => secret))),
    h('div.f', h('div.flabel', 'Address'), h('div.secretbox', h('code', hook.url), copyButton(() => hook.url))),
    hook.sender.length ? h('details', { open: !rotated }, h('summary', 'What the sender does'), h('ol.steps-list', hook.sender.map((l) => h('li', l)))) : null,
    h('div.row.acts', button({ title: 'I have copied it', run: close }, { kind: 'go' }))), { focus: 'self', mark: 'red' })
}
