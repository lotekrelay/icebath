// Google Meet: the bot that joins calls, the calls it was in, what was said in them, and speaking in one.

import { h, when } from '../../core/dom.js'
import { computed, signal, untrack } from '../../core/signal.js'
import { MeetService } from '../../gen/plugins_googlemeet.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { openChat } from '../../shell/nav.js'
import { choices, errorOf, form, input, segments, select } from '../../ui/fields.js'
import { ago, moment, span } from '../../ui/format.js'
import { browse } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, kv, label, note, outcome, show, st } from '../../ui/parts.js'
import { atField } from '../browser/shared.js'
import { onto } from '../onto.js'
import { verbatim } from '../parts.js'
import { account } from '../signin.js'

/** @typedef {import('../../gen/plugins_googlemeet.js').Call} Call */
/** @typedef {import('../../gen/plugins_googlemeet.js').Standing} Standing */

/** The row that stands for the bot itself. */
const BOT = 'bot'
const states = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ waiting: ['run', 'waiting'], joining: ['run', 'joining'], lobby: ['need', 'in the lobby'], in_call: ['ok', 'in the call'], left: ['done', 'over'] })
/** @param {Call} c @returns {[import('../../ui/parts.js').Mark, string]} */
const standing = (c) => (c.state === 'left' && c.error ? ['fail', 'failed'] : states[c.state] ?? ['', c.state])
const going = (/** @type {Call | null | undefined} */ c) => !!c && c.state !== 'left'
/** The part of an address that names the call. @param {Call} c */
const nameOf = (c) => c.url.split('/').pop()?.split('?')[0] || c.id

/** @param {import('../../shell/registry.js').Visit} visit */
export function meet(visit) {
  const node = visit.param('peer')
  // No stream tells how a call goes, so it is read every few seconds while the page shows.
  const all = load(async (call) => {
    const at = { node: node.value }
    const [status, kept] = await Promise.all([call(MeetService.Status(at)), call(MeetService.Calls(at))])
    return { status, calls: /** @type {Call[]} */ (kept.calls) }
  }, { name: 'Google Meet', every: 3000 })
  const join = () => joining(node.value, all.peek()?.status.standing ?? null, (id) => { all.reload(); if (!id) return; visit.go(id, { tab: 'meet', peer: untrack(() => node.value) }); onto(() => all.peek()?.status.call?.id === id || !!all.peek()?.calls.some((/** @type {Call} */ c) => c.id === id)) })
  return show(all, (now) => {
    /** The running call as it is this moment, then the kept ones. @returns {Call[]} */
    const calls = () => { const live = now().status.call, kept = now().calls; return live && !kept.some((/** @type {Call} */ c) => c.id === live.id) ? [live, ...kept] : kept.map((/** @type {Call} */ c) => (live?.id === c.id ? live : c)) }
    const bot = () => now().status.standing
    return [
      h('div.set-h', st(() => (going(now().status.call) ? standing(/** @type {Call} */ (now().status.call))[0] : 'off'), () => now().status.said || (going(now().status.call) ? 'In a call' : 'In no call')), h('span.grow'),
        when(() => (bot()?.peers.length ?? 0) > 0 || !!node.value, () => choices({ value: node, label: 'Where the bot runs', options: () => [{ value: '', title: 'The server\'s computer' }, { value: 'auto', title: 'The other icebath that takes calls' }, ...(bot()?.peers ?? (node.value && node.value !== 'auto' ? [node.value] : [])).map((/** @type {string} */ p) => ({ value: p, title: p }))] })),
        button({ title: 'Join a call', key: 'j', run: join }, { small: true, kind: 'go' })),
      browse({
        label: 'Calls', items: () => [BOT, ...calls().map((c) => c.id)], key: (id) => id, chosen: visit.item, focus: true, need: (id) => calls().find((c) => c.id === id)?.state === 'lobby',
        row: (id) => () => {
          const c = calls().find((x) => x.id === id())
          if (!c) return [h('b', 'The bot'), st(bot()?.launches ? 'ok' : 'warn', bot()?.launches ? 'can join' : 'cannot join'), h('span.muted.clip', bot()?.signedIn ? 'Signed in to Google' : 'Joins as a guest')]
          const [mark, word] = standing(c)
          return [h('b.clip', nameOf(c)), st(mark, word), h('span.muted.clip', ago(c.joined ?? c.asked)), h('span.muted', c.lines ? `${c.lines} lines` : '')]
        },
        detail: (id) => (id() === BOT ? botDetail(() => /** @type {Standing} */ (bot() ?? {}), () => calls().length === 0, join) : callDetail(() => /** @type {Call} */ (calls().find((c) => c.id === id())), node.value, () => all.reload())),
      }),
    ]
  }, { what: 'Google Meet' })
}

/** @param {() => Standing} bot @param {() => boolean} none @param {() => void} join */
function botDetail(bot, none, join) {
  return [
    h('div.dh', h('h2', 'The bot'), h('p.help', 'It joins a call with a browser of its own, writes down the captions, and can speak.')),
    h('div.scroll.pad.o-parts',
      when(() => !bot().launches, () => note('warn', 'This icebath cannot start a browser, so the bot cannot join from here.')),
      when(() => !!bot().unserved, () => note('warn', () => bot().unserved)), when(() => !!bot().deviceMissing, () => note('warn', h('strong', 'It cannot speak in a call'), h('p.help', () => bot().deviceMissing))),
      facts([['Joins as', () => (bot().identity === 'signed_in' ? 'Its Google account' : bot().identity === 'guest' ? 'A guest' : bot().identity || 'Not said')], ['Chat apps may use it', () => (bot().fromChats ? 'Yes' : 'No')], ['Drives a call here', () => (bot().driving ? 'Yes' : 'No')]]),
      h('section.o-part', label('Its Google account'), account({ kind: 'tool', name: 'google_meet' })),
      when(() => (bot().followed?.length ?? 0) > 0, () => h('section.o-part', label('Calls on other computers that owe a summary'), () => bot().followed.map((f) => h('div.line', h('b', f.peer), ' ', h('span.muted', f.url), f.problem ? h('p', st('fail', f.problem)) : null)))),
      when(none, () => empty('No call yet', 'Give the bot the address of a call, and what is said there is written down here.', button({ title: 'Join a call', run: join })))),
  ]
}

/** @param {() => Call} call @param {string} node @param {() => void} again */
function callDetail(call, node, again) {
  let last = /** @type {Call} */ (untrack(call))
  const c = () => (last = call() ?? last)
  const { id } = untrack(c)
  const lines = computed(() => c().lines), over = computed(() => !going(c())), most = signal(200)
  // It is read again whenever the call has another line, and once it is over.
  const transcript = load(() => { lines.value; over.value; return MeetService.Transcript({ node, id, last: most.value }) }, { name: 'The transcript' })
  const leave = act('Leave the call', () => MeetService.Leave({ node }), (a) => { again(); return a.call?.error ? failed(a.call.error) : did(a.said) })
  const words = signal('')
  const say = act('Say it', () => MeetService.Say({ node, text: words.peek().trim() }), (a) => { words.value = ''; again(); return did(a.said) })
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => nameOf(c())), () => { const [mark, word] = standing(c()); return st(mark, word) }), when(() => going(c()), () => button({ title: 'Leave', key: 'l', run: () => { leave.run() } }, { kind: 'no', action: leave }))), h('p.help', () => c().url)),
    outcome(leave),
    when(() => !!c().error, () => note('need', () => c().error)), 
    when(() => c().state === 'lobby', () => note('need', h('strong', 'Someone has to let the bot in'), h('p.help', () => `It waits in the lobby of the call as ${c().name}.`))),
    facts([['Joined', () => moment(c().joined) || 'Not yet'], ['Ended', () => moment(c().ended) || (going(c()) ? 'Not yet' : 'Not known')], ['As', () => c().name], ['Does', () => (c().mode === 'speak' ? 'Listens and speaks' : 'Listens')], ['Why it ended', () => c().reason.replace(/_/g, ' ') || (going(c()) ? 'It goes on' : 'Not said')], ['Ends after', () => (c().durationSeconds ? span(c().durationSeconds * 1000) : 'No limit')]]),
    h('div.scroll.pad.o-parts',
      when(() => c().state === 'in_call' && c().mode === 'speak', () => h('section.o-part', label('Speak in the call'), h('p.help', () => (c().speakReady ? c().mic === 'off' ? 'Its microphone is off.' : `It has spoken ${c().spoken} times.` : 'It cannot speak yet.')),
        form({ action: say, submit: 'Say it', run: () => say.run(), ready: () => words.value.trim() !== '' }, input({ label: 'What it says', value: words })))),
      when(() => c().summary || !!c().summarySaid, () => h('section.o-part', label('The summary'), h('p.prose', () => (c().summarySaid || (c().summaryOwed ? 'It is being written.' : going(c()) ? 'It is written once the call is over.' : 'None was written.'))),
        when(() => !!c().session, () => h('div.row', button({ title: 'Open the conversation it goes to', run: () => { openChat({ session: c().session }) } }))), kv(() => [['Goes to', c().deliver], ['Kept in', c().summarySaid && c().transcriptPath ? h('code', c().transcriptPath.replace(/[^/\\]+$/, 'summary.md')) : '']]))),
      h('section.o-part', label('What was said'), show(transcript, (now) => [
        when(() => now().total > now().lines.length, () => h('div.row', h('span.muted', () => `The last ${now().lines.length} of ${now().total} lines`), button({ title: 'Show all of it', run: () => { most.value = 0 } }, { small: true }))),
        () => (now().lines.length ? h('div.o-transcript', { tabindex: 0, role: 'log', 'aria-label': 'What was said' }, verbatim(() => now().lines.join('\n'))) : h('p.help', going(c()) ? 'Nothing was said yet. It appears here as it is said.' : 'Nothing was written down.')),
      ], { what: 'The transcript' })),
      kv(() => [['Captions', c().captioning ? `On${c().lastCaption ? `, the last ${ago(c().lastCaption)}` : ''}` : going(c()) ? 'Not on yet' : ''], ['Announced itself', c().announced ? 'Yes, in the chat of the call' : ''], ['Sound goes', [c().route, c().device].filter(Boolean).join(', ')], ['Last spoke', ago(c().lastSpoke)], ['Was interrupted', ago(c().bargedIn)], ['Moved to another icebath', c().resumed ? `${c().resumed} times` : ''], ['Asked for by', c().kept ? 'Another icebath, which sends the summary on' : ''], ['File', c().transcriptPath ? h('code', c().transcriptPath) : '']])),
  ]
}

/** @param {string} node @param {Standing | null} bot @param {(id: string) => void} joined */
function joining(node, bot, joined) {
  const url = signal(''), mode = signal(''), name = signal(''), duration = signal(''), deliver = signal(''), summary = signal(''), headed = signal('')
  const choice = (/** @type {string} */ v) => (v === '' ? undefined : v === 'yes')
  let id = ''
  const join = act('Join the call', () => MeetService.Join({ node, url: url.peek().trim(), mode: mode.peek(), name: name.peek().trim(), duration: duration.peek().trim(), deliver: deliver.peek().trim(), summary: choice(summary.peek()), headed: choice(headed.peek()) }), (a) => { id = stayed() ? a.call?.id ?? '' : ''; return a.call?.error ? failed(a.call.error) : did(a.said) })
  const yesNo = [{ value: '', title: 'As in the settings' }, { value: 'yes', title: 'Yes' }, { value: 'no', title: 'No' }]
  dialog('Join a Google Meet call', (close) => h('div.confirm', form({
    action: join, submit: 'Join', cancel: close, ready: () => url.value.trim() !== '',
    run: async () => {
      const o = atField(await join.run(), [{ key: 'url', title: 'address', value: url.peek().trim() }, { key: 'url', title: 'URL' }, { key: 'duration', title: 'duration', value: duration.peek().trim() }, { key: 'deliver', title: 'destination', value: deliver.peek().trim() }])
      if (o.tone === 'bad') { join.outcome.value = o; return }
      close()
      joined(id)
    },
  }, input({ label: 'Address of the call', value: url, focus: true, inputmode: 'url', placeholder: 'https://meet.google.com/...', error: errorOf(join, 'url') }),
  h('div.f', h('span.flabel', 'What it does'), segments({ label: 'What it does', value: mode, options: [{ value: '', title: 'As in the settings' }, { value: 'transcribe', title: 'Listen' }, { value: 'speak', title: 'Listen and speak' }] })),
  when(() => mode.value === 'speak' && !!bot?.deviceMissing, () => note('warn', bot?.deviceMissing ?? '')),
  input({ label: 'Its name in the call', value: name, help: 'Left empty, the one in the settings.' }), input({ label: 'Leave after', value: duration, placeholder: '30m', help: 'Such as 30m, or none for no limit. Left empty, as in the settings.', error: errorOf(join, 'duration') }),
  select({ label: 'Write a summary after it', value: summary, options: () => yesNo }), input({ label: 'Send the summary to', value: deliver, help: 'Left empty, where the settings say.', error: errorOf(join, 'deliver') }),
  select({ label: 'Show its browser on the server\'s computer', value: headed, options: () => yesNo }))))
}

