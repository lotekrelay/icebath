// The form of a webhook. The server replaces every field with what is sent, so the form carries all of them, also those it does not show.

import { h, when } from '../core/dom.js'
import { draft } from '../core/store.js'
import { signal, untrack } from '../core/signal.js'
import { WebhooksService } from '../gen/plugins_webhooks.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { did } from '../link/outcome.js'
import { area, errorOf, form, input, segments, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { destinations, place, skills, toolsets } from './fields.js'
import { linesOf, switchLine } from './parts.js'

/** @typedef {import('../gen/plugins_webhooks.js').Hook} Hook */

/** What of a webhook is saved, without what the server works out itself. @param {Hook} k */
export const hookOf = ({ name, description, events, prompt, skills: loads, deliver, deliverOnly, cronJob, script, filters, coalesceKey, coalesceWindow, coalesceMaxWait, toolsets: sets, restricted, disabled, unsigned, kind, resources, changes, resourceData, scheme, writable, mirror }) => ({
  name, description, events, prompt, skills: loads, deliver, deliverOnly, cronJob, script, filters, coalesceKey, coalesceWindow, coalesceMaxWait, toolsets: sets, restricted, disabled, unsigned, kind, resources, changes, resourceData, scheme: unsigned ? '' : scheme, writable, mirror,
})

/**
 * @param {{ hook?: Hook | null, listed: import('../gen/plugins_webhooks.js').ListResponse, done: (hook: Hook, secret: string) => void }} o
 */
export function hookDialog({ hook = null, listed, done }) {
  /** What a new one starts as. */
  const base = {
    name: hook?.name ?? '', description: hook?.description ?? '', kind: hook?.kind ?? listed.kinds[0]?.name ?? '', events: (hook?.events ?? []).join(', '), does: hook?.cronJob ? 'schedule' : hook?.deliverOnly ? 'pass' : 'agent', prompt: hook?.prompt ?? '',
    deliver: hook?.deliver ?? '', cronJob: hook?.cronJob ?? '', skills: hook?.skills ?? [], restricted: hook?.restricted ?? false, toolsets: hook?.toolsets ?? [], writable: (hook?.writable ?? []).join('\n'), mirror: hook?.mirror ?? false,
    script: hook?.script ?? '', filters: hook?.filters ?? '', coalesceKey: hook?.coalesceKey ?? '', coalesceWindow: String(hook?.coalesceWindow || ''), coalesceMaxWait: String(hook?.coalesceMaxWait || ''),
    unsigned: hook?.unsigned ?? false, scheme: hook?.scheme ?? '', resources: (hook?.resources ?? []).join('\n'), changes: hook?.changes ?? [], resourceData: hook?.resourceData ?? false, disabled: hook?.disabled ?? false,
  }
  /** @type {{ [K in keyof typeof base]: import('../core/signal.js').Signal<(typeof base)[K]> }} */
  const f = /** @type {any} */ (Object.fromEntries(Object.entries(base).map(([k, v]) => [k, hook ? signal(v) : draft(`new webhook ${k}`, v)])))
  // A secret of the person's own is kept nowhere, not even as a draft.
  const own = signal('')
  const kind = () => listed.kinds.find((k) => k.name === f.kind.value)
  const words = (/** @type {string} */ text) => text.split(/[,\n]/).map((w) => w.trim()).filter(Boolean)
  const whole = (/** @type {import('../core/signal.js').Signal<string>} */ s) => () => (/^\d*$/.test(s.value.trim()) ? '' : 'Give a whole number of seconds.')
  const json = () => { const t = f.filters.value.trim(); if (!t) return false; try { return typeof JSON.parse(t) !== 'object' } catch { return true } }
  let secret = ''
  /** @type {Hook | null} */
  let saved = null
  const save = act(hook ? 'Save the webhook' : 'Create the webhook', () => {
    const does = f.does.peek(), agent = does === 'agent'
    return WebhooksService.Save({ original: hook?.name ?? '', revision: hook?.revision ?? '', secret: hook ? '' : own.peek().trim(), hook: {
      name: f.name.peek().trim(), description: f.description.peek().trim(), kind: f.kind.peek(), events: words(f.events.peek()), prompt: does === 'schedule' ? '' : f.prompt.peek(), deliverOnly: does === 'pass', cronJob: does === 'schedule' ? f.cronJob.peek() : '', deliver: does === 'schedule' ? '' : f.deliver.peek(),
      skills: agent ? f.skills.peek() : [], restricted: agent && f.restricted.peek(), toolsets: agent && f.restricted.peek() ? f.toolsets.peek() : [], writable: agent ? linesOf(f.writable.peek()) : [], mirror: f.mirror.peek(), script: f.script.peek().trim(), filters: f.filters.peek().trim(),
      coalesceKey: agent ? f.coalesceKey.peek().trim() : '', coalesceWindow: Number(f.coalesceWindow.peek()) || 0, coalesceMaxWait: Number(f.coalesceMaxWait.peek()) || 0, unsigned: f.unsigned.peek(), scheme: f.unsigned.peek() || !kind()?.posted ? '' : f.scheme.peek(),
      resources: linesOf(f.resources.peek()), changes: f.changes.peek(), resourceData: f.resourceData.peek(), disabled: f.disabled.peek(),
    } })
  }, (a) => { secret = a.secret; saved = a.hook; return did(hook ? 'The webhook is saved.' : '') })
  const results = destinations({ label: 'Where the answer goes', value: f.deliver, unset: 'A notice in icebath', without: ['origin'], events: true, error: errorOf(save, 'deliver'), help: 'A place such as a pull request can name fields of the event, as in github:{repository.full_name}#{number}.' })
  const refusedAs = async () => {
    const said = save.outcome.peek()?.said ?? '', name = f.name.peek().trim()
    await place(save, {
      name: async () => (!/^[a-z0-9][a-z0-9_-]*$/.test(name) || (name !== hook?.name && listed.hooks.some((k) => k.name === name)) ? said : ''),
      filters: async () => (untrack(json) ? said : ''), deliver: results.check,
    })
  }
  const more = (/** @type {string} */ title, /** @type {(keyof typeof base)[]} */ keys, /** @type {import('../core/dom.js').Child[]} */ ...fields) => h('details', { open: untrack(() => !!hook && keys.some((k) => { const v = f[k].value; return Array.isArray(v) ? v.length > 0 : !!v })) }, h('summary', title), h('div.inner', fields))

  dialog(hook ? `Change ${hook.name}` : 'New webhook', (close) => h('div.confirm', form({
    action: save, submit: hook ? 'Save' : 'Create it', cancel: close,
    ready: () => !!f.name.value.trim() && (f.does.value !== 'schedule' || !!f.cronJob.value) && !whole(f.coalesceWindow)() && !whole(f.coalesceMaxWait)(),
    run: async () => {
      const o = await save.run()
      if (o.tone === 'bad') return refusedAs()
      close()
      if (o.said) tell({ tone: o.tone, said: o.said })
      if (!hook) for (const [k, v] of Object.entries(base)) /** @type {any} */ (f)[k].value = v
      if (saved) done(saved, secret)
      secret = ''
    },
  },
  input({ label: 'Name', value: f.name, focus: true, placeholder: 'github-issues', help: 'It is the end of the address: lowercase letters, digits, "-" and "_".', error: errorOf(save, 'name') }),
  listed.kinds.length > 1 ? h('div.f', select({ label: 'What sends to it', value: f.kind, options: () => listed.kinds.map((k) => ({ value: k.name, title: k.title })) }), h('p.help', () => kind()?.about)) : null,
  h('div.f', h('div.flabel', 'What an event does'), segments({ label: 'What an event does', value: f.does, options: [{ value: 'agent', title: 'The agent works on it' }, { value: 'pass', title: 'A message is passed on' }, ...(listed.jobs.length ? [{ value: 'schedule', title: 'A schedule runs' }] : [])] })),
  when(() => f.does.value === 'schedule', () => select({ label: 'Schedule', value: f.cronJob, options: () => [{ value: '', title: 'Choose one', off: true }, ...listed.jobs.map((j) => ({ value: j.id, title: `${j.name}, ${j.schedule}` }))] })),
  when(() => f.does.value !== 'schedule', () => [area({ label: f.does.peek() === 'pass' ? 'The message' : 'What the agent does with it', value: f.prompt, rows: 5, placeholder: 'Look at the issue {issue.title} and suggest a fix.', help: ['Fields of the event stand in braces, such as ', h('code', '{issue.title}'), '. ', h('code', '{event_type}'), ' is the kind of event and ', h('code', '{__raw__}'), ' all of it. Empty sends the whole event.'] }), results.view]),
  input({ label: 'Events it takes', value: f.events, placeholder: 'Every event', help: 'As the service names them, with a comma between them, such as issues, push.' }),
  when(() => (kind()?.changes.length ?? 0) > 0 || !kind()?.posted, () => [area({ label: 'Resources', value: f.resources, rows: 2, placeholder: 'me/messages', help: 'What the service watches, one on each line.' }),
    h('div.f', h('div.flabel', 'Changes'), h('div.switches', () => (kind()?.changes ?? []).map((c) => switchLine(c[0].toUpperCase() + c.slice(1), '', () => f.changes.value.includes(c), (on) => { f.changes.value = on ? [...f.changes.value, c] : f.changes.value.filter((x) => x !== c) })))), switchLine('Send what changed along', 'The event carries the changed thing itself.', () => f.resourceData.value, (on) => { f.resourceData.value = on })]),
  input({ label: 'What it is for', value: f.description }),
  when(() => f.does.value === 'agent', () => more('What the agent works with', ['skills', 'restricted', 'writable'],
    skills({ value: f.skills }), switchLine('Only some toolsets', 'With none chosen a run has no tools at all.', () => f.restricted.value, (on) => { f.restricted.value = on }), when(() => f.restricted.value, () => toolsets({ value: f.toolsets })),
    area({ label: 'Folders it may change without asking', value: f.writable, rows: 2, help: 'One on each line, besides the folder it works in.' }))),
  more('Which events count', ['filters', 'script', 'coalesceKey'],
    area({ label: 'Only when', value: f.filters, rows: 3, placeholder: '{"field": "action", "equals": "opened"}', error: errorOf(save, 'filters'), help: 'Rules as JSON. A rule names a field with exists, equals, not_equals, contains, in or regex. A list of rules needs all of them.' }),
    input({ label: 'Script', value: f.script, placeholder: 'only-mine.py', help: 'A file in the profile\'s scripts folder that looks at each event first. It can drop it or change it.' }),
    when(() => f.does.value === 'agent', () => [input({ label: 'One run for all events with the same', value: f.coalesceKey, placeholder: 'pull_request.number', help: 'Events that come close together start one run.' }),
      when(() => !!f.coalesceKey.value.trim(), () => h('div.two', input({ label: 'Seconds without a new one', value: f.coalesceWindow, inputmode: 'numeric', placeholder: 'As usual', error: whole(f.coalesceWindow) }), input({ label: 'Seconds at most', value: f.coalesceMaxWait, inputmode: 'numeric', placeholder: 'As usual', error: whole(f.coalesceMaxWait) })))])),
  when(() => kind()?.posted, () => more('How it is signed', ['unsigned'],
    switchLine('Take events without a signature', 'Only from the server\'s own computer.', () => f.unsigned.value, (on) => { f.unsigned.value = on }),
    when(() => !f.unsigned.value, () => [h('div.f', select({ label: 'Signature', value: f.scheme, options: () => [...(hook ? [] : [{ value: '', title: 'The usual one' }]), ...listed.schemes.map((s) => ({ value: s.name, title: s.title }))] }), h('p.help', () => listed.schemes.find((s) => s.name === f.scheme.value)?.about)),
      hook ? null : input({ label: 'A secret of your own', type: 'password', complete: 'new-password', value: own, placeholder: 'icebath makes one', help: 'Leave it empty unless the service gives you one.' })]))),
  when(() => f.does.value !== 'schedule', () => switchLine('The chat it goes to can answer it', 'The answer is added to the conversation of that chat, so a reply goes on from it.', () => f.mirror.value, (on) => { f.mirror.value = on })),
  switchLine('It takes events', 'Off keeps it and answers every call with a refusal.', () => !f.disabled.value, (on) => { f.disabled.value = !on }))), { wide: true })
}
