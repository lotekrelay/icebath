// One room: what was said in it and what runs now, writing to it, its members, its files, what it is for, and the icebaths that share it.

import { choose, each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { address } from '../core/router.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { draft } from '../core/store.js'
import { RoomsService } from '../gen/plugins_rooms.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { stayed } from '../link/here.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as nothing, partly } from '../link/outcome.js'
import { area, form, input, segments, select, tabs } from '../ui/fields.js'
import { ago, bytes, moment, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, cmdline, copyButton, empty, facts, iconButton, kv, label, note, outcome, show, st, tag } from '../ui/parts.js'
import { brief } from './forms.js'
import { reveal } from '../ui/reveal.js'
import { judged } from '../ui/seen.js'
import { fileButton, naming, roomLog } from './roomlog.js'
import { standing } from './rooms.js'
import { field } from './writing.js'

/** @typedef {import('../gen/plugins_rooms.js').Room} Room */
/** @typedef {import('../gen/plugins_rooms.js').Event} Event */
/** @typedef {import('../gen/plugins_rooms.js').StateResponse} State */
/** @typedef {import('../gen/plugins_rooms.js').CapabilitiesResponse} Limits */
/** @typedef {import('../gen/plugins_rooms.js').Upload} Upload */
/** @typedef {import('../gen/plugins_rooms.js').FollowResponse} Step */
/** @typedef {{ state: State | null, events: Event[], cursor: number, uploads: Upload[], gone: string }} Held */

const PAGE = 60

/** The room followed from a snapshot on, as contract section 4.6 says. @param {string} id */
const following = (id) => live(() => RoomsService.Follow({ room: id, tail: PAGE, disbanded: true }), {
  name: 'The room', start: () => /** @type {Held} */ ({ state: null, events: [], cursor: 0, uploads: [], gone: '' }), mark: (m) => m.snapshotEnd || m.gone,
  take(held, /** @type {Step} */ m) {
    const fresh = m.events.filter((e) => e.seq > held.cursor)
    return {
      state: m.state ?? held.state, uploads: m.uploads?.uploads ?? held.uploads, events: fresh.length ? [...held.events, ...fresh] : held.events,
      cursor: Math.max(held.cursor, m.cursor, ...fresh.map((e) => e.seq)), gone: m.gone ? m.goneWords || 'The room is gone.' : held.gone,
    }
  },
  resume: (held) => (held?.cursor ? { after: held.cursor, tail: 0 } : null), restart: ['invalid_argument'], complete: (held) => !!held.gone,
})

/** @param {() => Room} listed @param {() => Limits | undefined} limits @param {import('../shell/registry.js').Visit} visit */
export function roomView(listed, limits, visit) {
  const { id } = untrack(listed)
  const source = following(id)
  const room = () => source.value?.state?.room ?? listed()
  const settings = () => source.value?.state?.settings ?? null
  const over = () => !!room().disbanded || !!source.value?.gone
  const stop = act('Stop the replies', () => RoomsService.Stop({ room: id }), (a) => (a.stopped ? did(`${a.stopped} ${a.stopped === 1 ? 'reply is' : 'replies are'} stopped.`) : nothing('Nobody was replying.')))
  const disband = act('Disband the room', () => RoomsService.Disband({ room: id }), (a) => did(a.existed ? 'It was disbanded already.' : `The room is disbanded.${a.stopped ? ` ${a.stopped} replies were stopped.` : ''}`), {
    confirm: () => ({ title: `Disband ${room().name}?`, text: 'Its work stops, the conversations of its members end, and nobody can write in it again. What was said stays readable for a while.', yes: 'Disband', danger: true }) })
  return [
    h('div.dh.slim', h('div.row.apart', h('div.row', h('h2', () => room().name), st(() => standing(room())[0], () => standing(room())[1]), () => (room().replica ? tag(`hosted by ${room().home || 'another icebath'}`) : null)),
      h('div.row', when(() => !!room().status?.working, () => button({ title: 'Stop the replies', key: 's', run: () => { stop.run() } }, { kind: 'no', action: stop })),
        when(() => !over(), () => iconButton('more', 'More for this room', (/** @type {any} */ e) => menu(e.currentTarget, () => [{ title: 'Rename', run: () => renaming(untrack(room)) }, { title: 'Disband', danger: true, run: () => { disband.run() } }]))))),
    h('div.present', () => present(source.value?.state ?? null, room()))),
    outcome(stop), outcome(disband),
    () => (source.value?.gone ? note('warn', source.value.gone) : null),
    () => (room().status?.error ? note('warn', room().status?.error) : null),
    tabs({ label: 'About the room', value: visit.param('tab', 'talk'), options: () => [
      { value: 'talk', title: 'Conversation', view: () => talk(id, source, room, limits, over) },
      { value: 'members', title: 'Members', count: () => room().members.length, view: () => members(id, room, limits, over) },
      { value: 'files', title: 'Files', view: () => shelf(id, () => source.value?.cursor ?? 0, () => naming(room().members)) },
      { value: 'purpose', title: 'Purpose', view: () => purpose(id, settings, room, limits, over) },
      { value: 'sharing', title: 'Sharing', view: () => (untrack(room).replica ? copied(id, room) : shared(id, room, limits)) },
    ] }),
  ]
}

/** Who is there and what each does now. @param {State | null} state @param {Room} room */
function present(state, room) {
  const tasks = state?.room?.status?.tasks ?? []
  return room.members.map((m) => {
    const mine = tasks.filter((t) => t.member === m.id), now = mine.find((t) => t.status === 'running') ?? mine[0]
    const [mark, word] = m.link === 'unavailable' ? ['fail', 'not reached'] : m.link === 'reauthorize' ? ['need', 'needs a new seat'] : now ? /** @type {[any, string]} */ (({ running: ['run', now.tool ? `uses ${now.tool}` : 'replies'], queued: ['off', 'comes next'], stopping: ['warn', 'stops'], deferred: ['need', 'replies later'], indeterminate: ['need', 'not known if it replied'] })[now.status] ?? ['on', now.status]) : ['ok', '']
    return h('span.who', { title: [m.name || m.profile, m.peer ? `on ${m.peer}` : '', m.linkError].filter(Boolean).join(', ') }, st(/** @type {any} */ (mark), [h('b', `@${m.handle}`), word ? ` ${word}` : h('span.sr', ' is there')]))
  })
}

/** @param {string} id @param {import('../link/load.js').Source<Held>} source @param {() => Room} room @param {() => Limits | undefined} limits @param {() => boolean} over */
function talk(id, source, room, limits, over) {
  const named = () => naming(room().members)
  const earlier = signal(/** @type {Event[]} */ ([]))
  const events = computed(() => { const now = source.value?.events ?? [], first = now[0]?.seq ?? Infinity; return [...earlier.value.filter((e) => e.seq < first), ...now] })
  const first = () => events.value[0]?.seq ?? 1
  const page = act('Read earlier events', (/** @type {number} */ after, /** @type {number} */ to) => RoomsService.Log({ room: id, after, limit: Math.min(to - after - 1, limits()?.pageLimit || PAGE), disbanded: true }), (a, _, to) => { if (!stayed()) return did(); earlier.update((all) => [...all, ...a.events.filter((e) => e.seq < to && !all.some((x) => x.seq === e.seq))].sort((x, y) => x.seq - y.seq)); return did() })
  const back = async () => {
    const to = untrack(first)
    let after = Math.max(0, to - 1 - PAGE)
    while (after < to - 1) { const o = await page.run(after, to); if (o.tone === 'bad') return; const last = Math.max(after, ...earlier.peek().filter((e) => e.seq < to).map((e) => e.seq)); if (last <= after) return; after = last }
  }
  /** @type {HTMLElement} */
  let el
  let at = true
  // It follows the end while the person is there, and stays where they read otherwise.
  effect(() => { events.value; source.value?.state; queueMicrotask(() => { if (at && el?.isConnected) el.scrollTop = el.scrollHeight }) })
  return h('div.talkcol', h('div.scroll.pad.r-log', { ref: (/** @type {any} */ x) => { el = x }, tabindex: 0, role: 'log', 'aria-label': 'What was said', onscroll: () => { at = el.scrollTop + el.clientHeight > el.scrollHeight - 40 } },
    show(source, () => [
      when(() => first() > 1, () => h('div.row', button({ title: 'Earlier', run: () => { at = false; back() } }, { small: true, action: page }))), outcome(page),
      roomLog({ room: id, events: () => events.value, named }),
      when(() => !events.value.some((e) => e.message), () => h('p.help', 'Nobody said anything yet. Write below, and everybody who is asked answers. Put @ and a handle in it to ask one of them.')),
      waiting(id, source, named),
    ], { what: 'The room' })), when(() => !over(), () => writing(id, source, room, limits, () => { at = true }), () => h('p.help.pad', 'This room is over. You can still read it.')))
}

const answers = /** @type {Record<string, [string, 'go' | 'no' | '']>} */ ({ once: ['Allow once', 'go'], session: ['Allow for this conversation', ''], always: ['Always allow', ''], deny: ['Deny', 'no'] })

/** What waits for the person: approvals, replies that hang, and a discussion at its limit. @param {string} id @param {import('../link/load.js').Source<Held>} source @param {() => import('./roomlog.js').Named} named */
function waiting(id, source, named) {
  const status = () => source.value?.state?.room?.status ?? null
  const time = clock()
  const answer = act('Answer the request', (/** @type {import('../gen/plugins_rooms.js').Approval} */ a, /** @type {string} */ choice) => RoomsService.Approve({ room: id, member: a.member, task: a.task, generation: a.generation, request: a.request, choice }), () => did())
  const retry = act('Try it again', (/** @type {import('../gen/plugins_rooms.js').Pending} */ p) => RoomsService.Retry({ room: id, task: p.task, generation: p.generation, cancels: p.cancels }), () => did('It runs again.'))
  const drop = act('Go on without it', (/** @type {import('../gen/plugins_rooms.js').Pending} */ p) => RoomsService.Discard({ room: id, task: p.task, generation: p.generation, cancels: p.cancels }), () => did('The discussion goes on without it.'))
  const on = act('Let it go on', (/** @type {string} */ discussion) => RoomsService.Continue({ room: id, discussion }), () => did())
  return [
    each(() => (status()?.approvals ?? []), (a) => `${a.task} ${a.request}`, (a) => { const view = judged('What it wants to run', cmdline(reveal(a.peek().command))); return h('section.ask.brackets', { 'aria-label': `${named()(a.peek().member)} asks` },
      h('header', h('i.cut'), h('h2', () => `${named()(a.value.member)} asks: ${a.value.title || 'may it run this?'}`), h('span.grow'), h('span.muted', () => (a.value.deadline ? `${span(Math.max(0, a.value.deadline.getTime() - time.value))} left` : ''))),
      view.el, h('p.why', () => a.value.reason),
      when(() => !view.done.value && !!view.hidden(), () => h('div.unread', st('warn', () => `${view.hidden()} more lines to read before you can allow it`), button({ title: 'Read on', run: () => view.more() }, { small: true }))),
      () => (a.value.choice ? h('p.why', st('run', `You chose: ${answers[a.value.choice]?.[0] ?? a.value.choice}`)) : h('div.acts', a.value.choices.map((c) => button({ title: answers[c]?.[0] ?? c, run: () => { answer.run(a.peek(), c) } }, { kind: answers[c]?.[1] ?? '', action: answer, disabled: () => c !== 'deny' && !view.done.value }))))) }),
    outcome(answer),
    each(() => (status()?.pending ?? []), (p) => p.task, (p) => note('need', h('div.row.apart', h('div', h('strong', () => (p.value.member ? `${named()(p.value.member)} has not replied. ` : 'The room could not get ready. ')), () => p.value.reasonWords || p.value.reason, ' ', h('span.muted', { title: () => moment(p.value.since) }, () => ago(p.value.since, time.value))),
      h('div.row', when(() => p.value.retry, () => button({ title: 'Try again', run: () => { retry.run(p.peek()) } }, { small: true, action: retry })), when(() => p.value.discard, () => button({ title: 'Go on without it', run: () => { drop.run(p.peek()) } }, { small: true, kind: 'ghost', action: drop })))))),
    outcome(retry), outcome(drop),
    when(() => !!status()?.pause?.paused, () => note('', h('div.row.apart', h('span', () => `The discussion paused at its limit. You let it go on ${status()?.pause?.grants ?? 0} of ${status()?.pause?.most ?? 0} times.`), button({ title: 'Let it go on', run: () => { on.run(status()?.pause?.discussion ?? '') } }, { small: true, action: on, disabled: () => (status()?.pause?.grants ?? 0) >= (status()?.pause?.most ?? 0) })))),
    outcome(on),
  ]
}

/** The message field with the handles of the members and the files that go along. @param {string} id @param {import('../link/load.js').Source<Held>} source @param {() => Room} room @param {() => Limits | undefined} limits @param {() => void} sent Called as a message goes, so the log is at its end for it. */
function writing(id, source, room, limits, sent) {
  const text = draft(`room ${id}`, '')
  const send = act('Send the message', (/** @type {string} */ said) => RoomsService.Send({ room: id, text: said, files: uploads().map((u) => u.file).filter((f) => !!f) }), (a) => (a.event && !a.event.seq ? nothing('It goes to the host of the room as soon as it is reached.') : did()))
  const upload = act('Add the file', (/** @type {File} */ f, /** @type {Uint8Array} */ data) => RoomsService.Upload({ room: id, name: f.name, mime: f.type, data }), () => did())
  const withdraw = act('Take the file out', (/** @type {string} */ u) => RoomsService.Withdraw({ room: id, upload: u }), () => did())
  const uploads = () => source.peek()?.uploads ?? []
  const add = async (/** @type {FileList | null} */ list) => {
    for (const f of list ?? []) {
      const most = limits()?.fileBytes ?? 0
      if (!f.size) { tell({ tone: 'bad', said: `${f.name} is empty, so it was not added.` }); continue }
      if (most && f.size > most) { tell({ tone: 'bad', said: `${f.name} is ${bytes(f.size)}. A file in a room is at most ${bytes(most)}.` }); continue }
      await upload.run(f, new Uint8Array(await f.arrayBuffer()))
    }
  }
  /** @type {HTMLTextAreaElement} */
  let el
  /** @type {HTMLInputElement} */
  let picker
  const caret = signal(0), at = signal(0), shut = signal('')
  /** The word with @ the caret is in. */
  const word = computed(() => /(?:^|\s)@([\w.:-]*)$/.exec(text.value.slice(0, caret.value))?.[1] ?? null)
  const offers = computed(() => (word.value === null || shut.value === text.value ? [] : [...room().members.map((m) => ({ handle: m.handle, about: m.name || m.profile || m.peer })), ...(limits()?.reservedHandles ?? []).map((r) => ({ handle: r, about: 'every member' }))].filter((o) => o.handle.toLowerCase().startsWith((word.value ?? '').toLowerCase()))))
  effect(() => { offers.value; at.value = 0 })
  const take = (/** @type {string} */ handle) => {
    const end = caret.peek(), from = end - (word.peek()?.length ?? 0)
    text.value = `${text.peek().slice(0, from)}${handle} ${text.peek().slice(end)}`
    queueMicrotask(() => { el.focus(); el.setSelectionRange(from + handle.length + 1, from + handle.length + 1); caret.value = el.selectionStart })
  }
  const look = () => { caret.value = el?.selectionStart ?? 0 }
  return field({
    text, label: `Message ${untrack(room).name}`, action: send, send: (said) => { sent(); return send.run(said) }, ready: () => (source.value?.uploads.length ?? 0) > 0, ref: (x) => { el = x; x.addEventListener('keyup', look); x.addEventListener('click', look) }, oninput: look,
    onkey: (/** @type {KeyboardEvent} */ e) => {
      if (!offers.peek().length) return
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); at.value = (at.peek() + (e.key === 'ArrowDown' ? 1 : -1) + offers.peek().length) % offers.peek().length }
      else if (e.key === 'Tab' || (e.key === 'Enter' && word.peek())) { e.preventDefault(); take(offers.peek()[at.peek()].handle) }
      else if (e.key === 'Escape') { e.preventDefault(); shut.value = text.peek() }
    },
    above: [when(() => offers.value.length > 0, () => h('div.handles', { role: 'listbox', 'aria-label': 'Members' }, () => offers.value.map((o, i) => h('div.m', { role: 'option', class: { at: () => at.value === i }, 'aria-selected': () => String(at.value === i), onmousedown: (/** @type {MouseEvent} */ e) => { e.preventDefault(); take(o.handle) } }, h('b', `@${o.handle}`), h('span.help', o.about))))),
      each(() => source.value?.uploads ?? [], (u) => u.upload, (u) => h('div.row.staged', h('b.clip', () => u.value.file?.name), h('span.muted', () => bytes(u.value.file?.size ?? 0)), h('span.muted', () => (u.value.expires ? `kept until ${moment(u.value.expires)}` : '')), h('span.grow'), iconButton('close', `Take out ${u.peek().file?.name}`, () => { withdraw.run(u.peek().upload) }))), outcome(upload), outcome(withdraw)],
    tools: [h('input', { type: 'file', multiple: true, hidden: true, 'aria-label': 'Files to add', ref: (/** @type {any} */ x) => { picker = x }, onchange: () => { add(picker.files); picker.value = '' } }), button({ title: 'Add a file', run: () => picker.click() }, { small: true, kind: 'ghost', action: upload })],
  })
}

/** @param {Room} room */
function renaming(room) {
  const name = signal(room.name)
  const save = act('Rename the room', () => RoomsService.Rename({ room: room.id, name: name.peek().trim() }), (a) => (a.event && !a.event.seq ? nothing('The host of the room gets the new name as soon as it is reached.') : did(`It is called ${a.room?.name ?? name.peek()} now.`)))
  dialog(`Rename ${room.name}`, (close) => h('div.confirm', form({ action: save, submit: 'Rename', cancel: close, ready: () => !!name.value.trim() && name.value.trim() !== room.name, run: async () => { const o = await save.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } }, input({ label: 'Name', value: name, focus: true }))))
}

/** @param {string} id @param {() => Room} room @param {() => Limits | undefined} limits @param {() => boolean} over */
function members(id, room, limits, over) {
  return h('div.pad.stack', each(() => room().members, (m) => m.id, (m) => h('div.row.apart.line', h('div', h('b', () => `@${m.value.handle}`), h('div.help', () => [m.value.name, m.value.peer ? `${m.value.peerProfile || 'the usual profile'} on ${m.value.peer}` : `profile ${m.value.profile}`].filter(Boolean).join(', ')), () => (m.value.linkError ? h('p.e', m.value.linkError) : null)), () => (m.value.peer ? st(m.value.link === 'ready' ? 'ok' : m.value.link === 'reauthorize' ? 'need' : 'fail', m.value.link === 'ready' ? 'reached' : m.value.link === 'reauthorize' ? 'needs a new seat' : 'not reached') : st('ok', 'here')))),
    when(() => !over() && !!limits(), () => h('div.row', button({ title: 'Change the members', key: 'e', run: () => seating(id, untrack(room), /** @type {Limits} */ (limits())) }))))
}

/** @param {string} id @param {Room} room @param {Limits} limits */
function seating(id, room, limits) {
  const seats = signal(room.members.map((m) => ({ ...m })))
  const spare = () => limits.profiles.filter((p) => !seats.value.some((s) => !s.peer && s.profile === p))
  const save = act('Change the members', () => RoomsService.EditMembers({ room: id, revision: room.revision, members: seats.peek() }), () => did('The members are changed.'))
  const put = (/** @type {number} */ i, /** @type {'handle' | 'name'} */ k) => ({ get value() { return seats.value[i]?.[k] ?? '' }, set value(/** @type {string} */ v) { seats.update((all) => all.map((x, n) => (n === i ? { ...x, [k]: v } : x))) } })
  dialog('Members', (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => seats.value.length >= limits.leastMembers && seats.value.length <= limits.mostMembers, run: async () => { const o = await save.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } },
    h('p.help', 'They answer in this order. A room can change its members while nobody replies in it. Somebody on another icebath can only join when the room is made.'),
    each(() => seats.value, (s, i) => s.id || `new ${i} ${s.profile}`, (s, i) => h('div.seat', h('b', () => s.value.profile || `${s.value.peerProfile || 'its profile'} on ${s.value.peer}`), input({ label: 'Handle', value: put(untrack(() => i.value), 'handle') }), input({ label: 'Name', value: put(untrack(() => i.value), 'name') }), button({ title: 'Take out', run: () => { seats.update((all) => all.filter((x) => x !== s.peek())) } }, { small: true, kind: 'no' }))),
    h('div.row', () => spare().map((p) => button({ title: `Add ${p}`, run: () => { seats.update((all) => [...all, /** @type {any} */ ({ id: '', profile: p, handle: '', name: '', peer: '', peerProfile: '', installation: '', link: '', linkError: '' })]) } }, { small: true }))))))
}

/** Every file of the room, newest first. @param {string} id @param {() => number} cursor @param {() => import('./roomlog.js').Named} named */
function shelf(id, cursor, named) {
  const list = load(() => { cursor(); return RoomsService.Files({ room: id, disbanded: true }) }, { name: 'The files of the room' })
  const older = signal(/** @type {import('../gen/plugins_rooms.js').Attachment[]} */ ([])), from = signal(/** @type {number | null} */ (null))
  const more = act('Read older files', () => RoomsService.Files({ room: id, before: from.peek() ?? list.peek()?.cursor ?? 0, disbanded: true }), (a) => { if (!stayed()) return did(); older.update((o) => [...o, ...a.files]); from.value = a.more ? a.cursor : 0; return did() })
  return h('div', show(list, (now) => [table({
    label: 'Files', items: () => [...now().files, ...older.value], key: (f) => `${f.event} ${f.file?.id}`,
    columns: [{ title: 'File', class: 'name', cell: (f) => { const file = untrack(f).file; return file ? fileButton(id, file) : null } }, { title: 'From', wide: true, cell: (f) => () => (f().actor?.kind === 'member' ? named()(f().actor?.id ?? '') : f().actor?.name || 'You') }, { title: 'When', right: true, cell: (f) => h('span', { title: () => moment(f().at) }, () => ago(f().at)) }],
    empty: () => h('p.help', 'Nobody put a file into this room yet.'),
  }), when(() => (from.value === null ? now().more : from.value > 0), () => h('div.pad', button({ title: 'Older files', run: () => { more.run() } }, { small: true, action: more }))), outcome(more)], { what: 'The files' }))
}

const routes = /** @type {Record<string, string>} */ ({ everyone: 'Everybody', lead: 'The lead decides', auto: 'Whoever fits' })

/** What the room is for and who answers. @param {string} id @param {() => import('../gen/plugins_rooms.js').ContextSet | null} settings @param {() => Room} room @param {() => Limits | undefined} limits @param {() => boolean} over */
function purpose(id, settings, room, limits, over) {
  return h('div.pad', choose(() => (over() ? 'over' : settings() ? 'on' : ''), (now) => {
    if (now !== 'on') return h('p.help', now ? 'This room is over, so nothing of it changes any more.' : 'The room has not said yet what it is for.')
    const was = /** @type {import('../gen/plugins_rooms.js').ContextSet} */ (untrack(settings))
    const what = signal(was.purpose), notes = signal(was.notes), routing = signal(was.routing), lead = signal(was.lead)
    let base = was
    // What another window changes shows here, unless it is being changed here too.
    effect(() => { const s = settings(); if (!s) return; untrack(() => { for (const [f, k] of /** @type {const} */ ([[what, 'purpose'], [notes, 'notes'], [routing, 'routing'], [lead, 'lead']])) if (f.peek() === base[k]) f.value = s[k]; base = s }) })
    const save = act('Change the room', () => RoomsService.Configure({ room: id, purpose: what.peek(), notes: notes.peek(), routing: routing.peek(), lead: routing.peek() === 'lead' ? lead.peek() : undefined }), (a) => (a.event && !a.event.seq ? nothing('The host of the room gets the change as soon as it is reached.') : did('It counts from your next message on.')))
    return h('div.stack', form({ action: save, submit: 'Save', ready: () => { const s = settings(); return !!s && (what.value !== s.purpose || notes.value !== s.notes || routing.value !== s.routing || (routing.value === 'lead' && lead.value !== s.lead)) }, run: () => save.run() },
      area({ label: 'What the room is for', value: what, rows: 2, help: 'Every member reads it.' }), area({ label: 'Notes for everybody', value: notes, rows: 5 }),
      h('div.f', h('div.flabel', 'Who answers a message that asks nobody by name'), segments({ label: 'Who answers', value: routing, options: () => (limits()?.routing ?? [routing.value]).map((r) => ({ value: r, title: routes[r] ?? r })) })),
      when(() => routing.value === 'lead', () => select({ label: 'Lead', value: lead, options: () => [{ value: '', title: 'Choose one', off: true }, ...room().members.map((m) => ({ value: m.id, title: `@${m.handle}` }))] }))))
  }))
}

/** The icebaths that keep a copy of a room hosted here. @param {string} id @param {() => Room} room @param {() => Limits | undefined} limits */
function shared(id, room, limits) {
  const list = load(() => RoomsService.Peers({ room: id }), { name: 'Who has the room', every: 5000 })
  const share = act('Share the room', (/** @type {string} */ peer) => RoomsService.Share({ room: id, peer }), (a) => { list.reload(); return a.share?.error ? partly(`${a.share.peer} gets the room, and did not take it yet.`, { detail: a.share.error }) : did(`${a.share?.peer} gets a copy of the room.`) }, {
    confirm: (peer) => ({ title: `Share it with ${peer}?`, text: `Everything said in this room goes to ${peer}, and people there can write in it.`, yes: 'Share it' }) })
  const unshare = act('Stop sharing', (/** @type {string} */ peer) => RoomsService.Unshare({ room: id, peer }), (_, peer) => { list.reload(); return did(`${peer} loses its copy as soon as it is reached.`) }, {
    confirm: (peer) => ({ title: `Stop sharing with ${peer}?`, text: `The copy on ${peer} goes. What was read there stays read.`, yes: 'Stop sharing', danger: true }) })
  return h('div.pad.stack', outcome(share), outcome(unshare), show(list, (now) => [
    () => (now().reachedAt ? null : h('p.help', 'This icebath has no public address, so another one cannot seat its agents here.')),
    each(() => now().peers, (p) => p.name, (p) => { const s = () => now().shares.find((x) => x.peer === p.value.name); return h('div.row.apart.line', h('div', h('b', () => p.value.name), h('div.help', () => s()?.error || (s()?.synced ? `Copied ${ago(s()?.synced)}` : p.value.note || p.value.url))),
      h('div.row', st(() => (!p.value.keyed ? 'need' : !s() ? 'off' : s()?.removing ? 'warn' : s()?.error ? 'fail' : 'ok'), () => (!p.value.keyed ? 'needs a key' : !s() ? 'not shared' : s()?.removing ? 'being removed' : s()?.error ? 'not copied' : 'has a copy')), () => (s() && !s()?.removing ? button({ title: `Stop sharing with ${p.peek().name}`, run: () => { unshare.run(p.peek().name) } }, { small: true, kind: 'no', label: brief('Stop', `sharing with ${p.peek().name}`) }) : !s() && !untrack(room).disbanded ? button({ title: `Share with ${p.peek().name}`, run: () => { share.run(p.peek().name) } }, { small: true, label: brief('Share', `with ${p.peek().name}`), disabled: () => !p.value.keyed }) : null))) },
    () => empty('No other icebath is paired', 'Pair with one to share this room with the people there.', h('a.btn', { href: address('peers') }, 'Other icebaths'))),
  ], { what: 'Who has the room' }), hosting(id, room, limits))
}

/** A copy of a room another icebath hosts. @param {string} id @param {() => Room} room */
function copied(id, room) {
  const state = load(() => RoomsService.ReplicaState({ room: id }), { name: 'The copy', every: 5000 })
  const why = signal('')
  const promote = act('Host the room here', () => RoomsService.Promote({ room: id, reason: why.peek().trim() }), (a) => (a.failed.length ? partly('This icebath hosts the room, and some changes did not come along.', { detail: a.failed }) : did(`This icebath hosts the room.${a.applied ? ` ${a.applied} changes that waited are in it.` : ''}`)), {
    confirm: () => ({ title: 'Host the room here?', text: `This icebath runs the replies from then on. ${untrack(room).home || 'The other host'} has to give the room up when it is back. Do it when that host is gone for good.`, yes: 'Host it here', danger: true }) })
  return h('div.pad.stack', show(state, (now) => [
    facts([['Host', () => now().home || now().authority], ['Address', h('code', () => now().url)], ['Copied', () => (now().synced ? ago(now().synced) : 'Not yet')], ['Has', () => `${now().kept} of ${now().known} events`], ['Reached through', () => now().through]]),
    h('div.part', label('Changes on their way to the host'), each(() => now().queued, (q) => q.id, (q) => h('div.row.apart.line', h('div', h('b', () => q.value.opWords || q.value.op), h('div.help', () => q.value.error || `since ${moment(q.value.queued)}`)), st(() => (q.value.error ? 'fail' : 'run'), () => (q.value.error ? 'refused by the host' : 'waits'))), () => h('p.help', 'None waits.'))),
  ], { what: 'The copy' }), h('div.part', label('When the host is gone'), form({ action: promote, submit: 'Host it here', danger: true, run: () => promote.run() }, input({ label: 'Why', value: why, help: 'Everybody in the room reads it.' }))), hosting(id, room, () => undefined))
}

/** Who hosted the room and what each reported, and giving it up. @param {string} id @param {() => Room} room @param {() => Limits | undefined} limits */
function hosting(id, room, limits) {
  const history = load(() => { room().epoch; return RoomsService.Work({ room: id }) }, { name: 'The hosts of the room' })
  const authority = signal(''), epoch = signal('')
  const demote = act('Give the room up', () => RoomsService.Demote({ room: id, authority: authority.peek().trim(), epoch: Number(epoch.peek()) }), (a) => (a.existed ? nothing('It was given up already.') : did('Another icebath hosts the room now, and nothing more is written here.')), {
    confirm: () => ({ title: 'Give the room up?', text: 'This icebath stops running its replies and writes nothing more into it. The icebath you name goes on with it.', yes: 'Give it up', danger: true }) })
  const mine = (/** @type {string} */ a) => a === limits()?.authority
  return h('details.hosting', h('summary', 'Who hosts it'), h('div.stack', show(history, (now) => [
    h('div', () => now().spans.map((s) => h('div.row.apart.line', h('div', h('b', mine(s.authority) ? 'This icebath' : s.authority), h('div.help', `Turn ${s.epoch}, from event ${s.from}`)), copyButton(() => s.authority)))),
    () => now().records.map((r) => h('div.part', label(`Reported by ${mine(r.authority) ? 'this icebath' : r.authority}`), kv([['When', moment(r.captured)], ['Turn', String(r.epoch)], ['Read up to', `event ${r.through}`], ['Open replies', r.tasks.map((t) => `${t.answers || t.member}: ${t.status}`).join(', ')], ['Runs elsewhere', r.runs.map((x) => `${x.member} on ${x.installation}`).join(', ')], ['Last stop', r.stopSeq ? `event ${r.stopSeq}` : ''], ['Left out', [...r.partialWords, ...r.limits].join(' ')]]))),
  ], { what: 'The hosts of the room' }),
  when(() => room().here && !room().disbanded, () => h('div.part', label('Another icebath took it over'), h('p.help', 'When this icebath was away, another one may have taken the room. Give it up here with what that one shows under Who hosts it: its ID and its turn.'),
    form({ action: demote, submit: 'Give it up', danger: true, ready: () => !!authority.value.trim() && Number(epoch.value) > 0, run: () => demote.run() }, input({ label: 'ID of the new host', value: authority }), input({ label: 'Its turn', value: epoch, inputmode: 'numeric' }))))))
}
