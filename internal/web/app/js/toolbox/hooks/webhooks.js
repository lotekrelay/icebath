// The webhooks: addresses the agent's events are sent to.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { HooksService } from '../../gen/plugins_hooks.js'
import { act } from '../../link/act.js'
import { did, failed } from '../../link/outcome.js'
import { form, input, select } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, note, show, st } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { tied } from '../tied.js'
import { events, matcher, titleOf } from './shared.js'

/** @typedef {import('../../gen/plugins_hooks.js').Webhook} Webhook */
/** @typedef {import('./shared.js').Listing} Listing */

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function webhooks(visit, list) {
  const chosen = visit.param('webhook'), now = () => /** @type {Listing} */ (list.value)
  const remove = act('Remove the webhook', (/** @type {Webhook} */ w) => HooksService.RemoveWebhook({ key: w.key }), (a) => did(a.said), { confirm: (/** @type {Webhook} */ w) => ({ title: `Remove ${w.label}?`, text: `No event is sent to ${w.url} any more.`, yes: 'Remove', danger: true }) })
  const went = tied([[remove, (w) => w.key]])
  const edit = (/** @type {Webhook | undefined} */ w) => editWebhook({ now, hook: w, done: (key) => { chosen.value = key; onto(() => !!list.peek()?.webhooks.some((x) => x.key === key)) } })
  const commands = (/** @type {Webhook} */ w) => [{ title: 'Test', key: 't', run: () => test(w, now) }, { title: 'Change', key: 'e', run: () => edit(w) }, { title: 'Remove', key: 'Delete', danger: true, run: () => { remove.run(w) } }]
  const mark = (/** @type {Webhook} */ w) => /** @type {import('../../ui/parts.js').Mark} */ (w.paused ? 'warn' : w.signed ? 'ok' : 'on')
  return { edit, view: () => show(list, () => h('div.w-fill', browse({
    label: 'Webhooks', items: () => now().webhooks, key: (w) => w.key, chosen, focus: true, commands,
    row: (w) => [h('b.clip', () => w().label), st(() => mark(w()), () => w().state), h('span.muted.clip', () => w().events.map((e) => titleOf(now(), e)).join(', '))],
    detail: (w) => [
      h('div.dh', h('div.row.apart', h('div.row', h('h2', () => w().label), st(() => mark(w()), () => w().state)), commandButtons(() => commands(w())))), went.shown(w().key),
      when(() => w().paused, () => h('div.pad', note('warn', 'Nothing is sent: ', () => w().pausedBy, '.'))),
      when(() => w().unfired.length > 0, () => h('div.pad', note('warn', 'Nothing in this icebath sends these events: ', () => w().unfired.join(', '), '.'))),
      () => facts([['Address', w().url], ['Events', w().events.map((e) => titleOf(now(), e)).join(', ')], ...(w().tool ? [/** @type {[string, any]} */ (['For', w().matcherWords])] : []), ['May take', `${number(w().timeout)} seconds`], ['Signed', w().signed ? (w().secretEnv ? `with ${w().secretEnv}` : 'yes') : 'no'], ['Key', w().key]]),
    ],
    empty: () => empty('No webhook yet', 'A webhook sends events of the agent\'s work to an address, such as one of a chat or of your own service.', button({ title: 'Add a webhook', run: () => edit(undefined) }, { kind: 'go' })),
  })), { what: 'The webhooks' }) }
}

/** @param {{ now: () => Listing, hook?: Webhook, done: (key: string) => void }} o */
function editWebhook({ now, hook, done }) {
  const url = signal(hook?.url ?? ''), name = signal(hook?.name ?? ''), picked = signal(hook?.events ?? []), tools = signal(hook?.matcher ?? ''), wait = signal(hook ? String(hook.timeout) : ''), secret = signal(''), variable = signal(hook?.secretEnv ?? '')
  const seconds = () => Number(wait.peek()) || 0
  const byTool = () => picked.value.some((e) => now().described.find((p) => p.name === e)?.tool)
  const say = (/** @type {import('../../gen/plugins_hooks.js').ChangeResponse} */ a) => { key = a.key; return did(a.said) }
  let key = hook?.key ?? ''
  const rest = () => ({ url: url.peek().trim(), events: picked.peek(), name: name.peek().trim(), matcher: tools.peek().trim(), timeout: seconds(), secret: secret.peek(), secretEnv: variable.peek().trim() })
  const save = hook ? act('Change the webhook', () => {
    const r = rest()
    const fields = [r.url !== hook.url && 'url', r.events.join() !== hook.events.join() && 'events', r.name !== hook.name && 'name', r.matcher !== hook.matcher && 'matcher', r.timeout !== hook.timeout && 'timeout', r.secret && 'secret', r.secretEnv !== hook.secretEnv && 'secret_env'].filter((x) => typeof x === 'string')
    return HooksService.EditWebhook({ ...r, key: hook.key, fields })
  }, say) : act('Add the webhook', () => HooksService.AddWebhook(rest()), say)
  dialog(hook ? 'Change the webhook' : 'Add a webhook', (close) => h('div.confirm', form({
    action: save, submit: hook ? 'Save it' : 'Add it', cancel: close, ready: () => !!url.value.trim() && picked.value.length > 0,
    run: async () => { if ((await save.run()).tone !== 'bad') { secret.value = ''; close(); if (key) done(key) } },
  },
  input({ label: 'Address', value: url, type: 'url', placeholder: 'https://', focus: true, help: ['An address with a secret in it can name it, as in ', h('code', 'https://example.com/${TOKEN}'), '.'] }),
  input({ label: 'Name', value: name, placeholder: 'the address' }),
  events({ points: () => now().described, picked }),
  when(byTool, () => matcher({ value: tools, event: () => '' })),
  h('details', h('summary', 'Signing and time'), h('div.form', input({ label: 'Secret to sign with', value: secret, type: 'password', complete: 'new-password', help: hook?.signed ? 'One is set. Leave it empty to keep it.' : 'The receiver checks with it that an event is from here.' }), input({ label: 'Or the variable that holds it', value: variable }), input({ label: 'Seconds it may take', value: wait, inputmode: 'numeric', placeholder: 'the usual time' }))))), { wide: true })
}

/** @param {Webhook} w @param {() => Listing} now */
function test(w, now) {
  const event = signal(w.events[0] ?? '')
  const send = act('Send a sample', () => HooksService.TestWebhook({ key: w.key, event: event.peek() }), (a) => (a.ok ? did(a.said) : failed(a.said, { next: a.status ? `The address answered with the status ${a.status}.` : '' })))
  dialog(`Test ${w.label}`, (close) => h('div.confirm', h('p.help', w.url), form({ action: send, submit: 'Send a sample', cancel: close, run: () => send.run() }, select({ label: 'Event', value: event, options: () => w.events.map((e) => ({ value: e, title: titleOf(now(), e) })) }))))
}
