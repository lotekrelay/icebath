// The page Desktop: the screen the agent works on, which a person watches and takes over, and the driver that lets it use the apps on the server's computer.

import { choose, h, when } from '../../core/dom.js'
import { useCommands } from '../../core/keys.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { choice } from '../../core/store.js'
import { DesktopService } from '../../gen/botdesktop.js'
import { act, task } from '../../link/act.js'
import { here, stayed } from '../../link/here.js'
import { live } from '../../link/live.js'
import { did, failed, note as noted } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { choices, form, input, tabs } from '../../ui/fields.js'
import { ago } from '../../ui/format.js'
import { menu } from '../../ui/overlay.js'
import { button, cmdline, facts, kbd, note, outcome, show, st } from '../../ui/parts.js'
import { acts } from '../browser/shared.js'
import { settingsTab, terminalWay, verbatim } from '../parts.js'
import { frame } from '../side.js'
import { computer } from './computer.js'
import { LEAVE, viewer } from './viewer.js'

/** @typedef {import('../../gen/botdesktop.js').Screen} Screen */

/** Whether this window has control of the desktop, for the number beside the page while another page shows: the agent waits all that time. */
export const holding = signal(false)

/** @param {import('../../shell/registry.js').Visit} visit */
export function desktopPage(visit) {
  return frame(visit, {
    about: 'The screen the agent works on, and the apps it may use',
    main: tabs({ label: 'About the desktop', value: visit.param('tab', 'screen'), options: () => [
      { value: 'screen', title: 'The agent\'s desktop', view: () => screenTab(visit) },
      { value: 'computer', title: 'Apps on the server\'s computer', view: computer },
      settingsTab(visit),
    ] }),
  })
}

/** @param {import('../../shell/registry.js').Visit} visit */
function screenTab(visit) {
  // The page keeps following while it does not show, so what this window holds is known all the time.
  const state = live(() => DesktopService.Watch({}), { name: 'The desktop', resting: true })
  effect(() => { holding.value = !!state.value?.actions.includes('release') })
  onCleanup(() => { holding.value = false })
  return show(state, (now) => screen(now, state, visit), { what: 'The desktop' })
}

/** @param {() => Screen} now @param {import('../../link/load.js').Source<Screen>} state @param {import('../../shell/registry.js').Visit} visit */
function screen(now, state, visit) {
  const may = (/** @type {string} */ verb) => now().actions.includes(verb)
  const mine = computed(() => may('release'))
  const human = () => now().lease?.holder === 'human'
  const why = signal(''), words = signal(''), quality = choice('desktop-picture', 'sharp')
  const shot = signal(/** @type {{ url: string, data: Uint8Array, path: string, at: Date } | null} */ (null))
  const forget = () => { const s = shot.peek(); if (s) URL.revokeObjectURL(s.url); shot.value = null }
  // A picture of one profile's desktop does not stay for the next profile.
  effect(() => { here.profile.value; untrack(forget) })
  onCleanup(forget)

  const start = act('Start the desktop', () => DesktopService.Start({}), (a) => (a.running || a.pid ? did() : failed(a.blocker || a.state)))
  const stop = act('Stop the desktop', () => DesktopService.Stop({ force: human() }), (a) => (a.stopped ? did() : noted(a.status?.state ?? 'It was not running.')), {
    confirm: () => ({ title: 'Stop the desktop?', text: `${human() ? 'A person has control of it now, and loses it. ' : ''}Every program that runs on it closes, with what was not saved there.`, yes: 'Stop it', danger: true }),
  })
  const take = act('Take control', () => DesktopService.Take({ reason: why.peek().trim() }), (a) => { why.value = ''; return a.holder === 'human' ? did() : failed('The agent still has control.') }, {
    confirm: () => (human() && !mine.peek() ? { title: 'Take control from the other person?', text: 'Someone else has control of the desktop. Their view ends when you take it.', yes: 'Take control' } : null),
  })
  const release = act('Give control back', (/** @type {boolean} */ force) => DesktopService.Release({ force }), (a) => (a.holder === 'human' ? failed('A person still has control.') : did()), {
    confirm: (force) => (force && !mine.peek() ? { title: 'Give control back to the agent?', text: 'Another person has control. They lose it, and the agent goes on.', yes: 'Give it back' } : null),
  })
  const capture = act('Take a picture', () => DesktopService.Thumbnail({}), (a) => {
    if (a.suppressed) return noted(a.suppressed === 'human_has_control' ? 'Nothing was captured, because a person has control.' : `Nothing was captured: ${a.suppressed}.`)
    if (!a.data.length) return noted('Nothing was captured, because the desktop does not run.')
    if (!stayed()) return did()
    forget()
    shot.value = { url: URL.createObjectURL(new Blob([/** @type {any} */ (a.data)], { type: 'image/jpeg' })), data: a.data, path: a.path, at: new Date() }
    // It stands under the desktop, so the page moves to it for the person who asked for it.
    setTimeout(() => document.querySelector('.page:not([hidden]) .o-shot')?.scrollIntoView({ block: 'nearest' }))
    return did()
  })
  const settle = act('Settle the change of the sandbox', (/** @type {boolean} */ approve) => DesktopService.Switch({ approve }), (a) => did(a.image ? `The sandbox uses ${a.image} from its next start.` : ''))

  const view = viewer({ wanted: () => visit.shown.value && now().running, control: () => mine.value, light: () => quality.value === 'light', name: () => 'The agent\'s desktop' })
  // Taking control puts the keyboard there, since the person asked for exactly that.
  const takeOver = async () => { const o = await take.run(); if (o.tone === 'good') setTimeout(() => { if (untrack(() => mine.value)) view.enter() }, 50) }

  /** What the server's verbs are called here. A verb this page does not know is left to /desktop. @type {Record<string, { title: string, key?: string, kind?: 'go' | 'no' | 'ghost', run: () => void, action: import('../../link/act.js').Action<any, any> }>} */
  const verbs = {
    start: { title: 'Start it', key: 's', kind: 'go', run: () => { start.run() }, action: start },
    take: { title: 'Take control', key: 't', kind: 'go', run: takeOver, action: take },
    release: { title: 'Give control back', kind: 'go', run: () => { release.run(false) }, action: release },
    shot: { title: 'Take a picture', key: 'p', run: () => { capture.run() }, action: capture },
    stop: { title: 'Stop it', kind: 'no', run: () => { stop.run() }, action: stop },
  }
  useCommands(() => now().actions.flatMap((verb) => { const v = verbs[verb]; return v?.key ? [{ title: v.title, key: v.key, run: v.run, when: () => !v.action.pending.value }] : [] }), { shown: () => visit.shown.value })

  const mark = () => (now().running ? (mine.value ? 'on' : human() ? 'warn' : 'ok') : now().pid ? 'run' : now().blocker || !now().supported || !now().installed ? 'warn' : 'off')
  const word = () => (now().running ? (mine.value ? 'you have control' : human() ? 'a person has control' : 'running') : now().pid ? 'starting' : !now().supported ? 'not supported' : !now().installed ? 'not installed' : now().blocker ? 'cannot start' : 'stopped')
  return h('div.o-desk',
    h('div.dh', h('div.row.apart', h('div.row', h('h2', 'The agent\'s desktop'), st(mark, word)),
      h('div.row', acts(() => now().actions.filter((verb) => verbs[verb] && !(verb === 'release' && now().running)).map((verb) => verbs[verb])),
        when(() => human() && !mine.value, () => button({ title: 'Give it back to the agent', run: () => { release.run(true) } }, { kind: 'ghost', action: release })))),
      h('p.help', () => now().state)),
    [start, stop, take, release, capture, settle].map(outcome),
    when(() => !!now().blocker && !now().running, () => note('warn', () => now().blocker)),
    when(() => may('install'), () => install(now, state)),
    when(() => !!now().imageSwitch, () => h('section.ask.brackets', { role: 'group', 'aria-label': 'The image of the sandbox' }, h('header', h('i.cut'), h('h2', 'The sandbox has no desktop')),
      h('p.why', 'It runs the image ', h('code', () => now().imageSwitch?.currentImage ?? ''), '. It can move to ', h('code', () => now().imageSwitch?.targetImage ?? ''), ', which has one.', () => (now().imageSwitch?.containers ? ` Sandboxes on the old image: ${now().imageSwitch?.containers}.` : '')),
      h('div.acts', when(() => may('switch'), () => button({ title: 'Move to it', run: () => { settle.run(true) } }, { kind: 'go', action: settle })), when(() => may('keep'), () => button({ title: 'Keep the old one', run: () => { settle.run(false) } }, { action: settle }))))),
    when(() => now().running, () => h('div.o-viewing',
      when(() => mine.value, () => h('div.o-controls', { role: 'group', 'aria-label': 'Control of the desktop' }, h('i.cut'),
        h('span.grow', () => (view.typing.value ? ['The keyboard goes to the desktop. ', kbd(LEAVE), ' takes it back.'] : 'You have control. Click the picture or press the button to type there.')),
        h('button.btn.sm', { type: 'button', 'data-leave': '', onclick: () => view.enter() }, 'Type on the desktop'),
        button({ title: 'Give control back', run: () => { release.run(false) } }, { small: true, kind: 'go', action: release })),
      () => when(() => may('take'), () => h('form.row.o-whytake', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); takeOver() } }, input({ label: 'Why you take control', value: why, placeholder: 'The agent is told. It can be left empty.' })))),
      h('div.o-stagebox', view.element, choose(() => view.standing.value.state, (now_) => (now_ === 'open' ? null : h('div.o-over', { role: now_ === 'ended' ? 'alert' : 'status' },
        now_ === 'ended' ? [h('h3', st('fail', view.standing.peek().reason === 'control_taken' ? 'Another person took control' : 'The view ended')), h('p.help', view.standing.peek().why), button({ title: 'Watch again', run: view.reopen })] : st('run', now_ === 'opening' ? 'Opening the picture' : 'Resting'))))),
      h('div.row.o-under', h('label.row', h('span.muted', 'Picture'), choices({ value: quality, label: 'Picture', options: () => [{ value: 'sharp', title: 'Every pixel as it is' }, { value: 'light', title: 'Lighter, for a slow connection' }] })),
        when(() => mine.value, () => [
          h('form.row.grow', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); view.type(words.peek()); words.value = '' } }, h('input.in.grow', { type: 'text', value: words, 'aria-label': 'A text to type there', placeholder: 'A text to type there', autocomplete: 'off', spellcheck: false, oninput: (/** @type {any} */ e) => { words.value = e.target.value } }), button({ title: 'Type it', run: () => {} }, { type: 'submit', small: true, disabled: () => !words.value })),
          h('button.btn.sm', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => /** @type {[string, string, string[]?][]} */ ([['Enter', 'Enter'], ['Esc', 'Escape'], ['Tab', 'Tab'], ['Backspace', 'Backspace'], ['Up', 'ArrowUp'], ['Down', 'ArrowDown'], ['Left', 'ArrowLeft'], ['Right', 'ArrowRight'], ['The system key', 'Meta'], ['Ctrl C', 'c', ['Control']], ['Ctrl V', 'v', ['Control']], ['Alt Tab', 'Tab', ['Alt']]]).map(([title, key, held]) => ({ title, run: () => view.press(key, held) }))) }, 'Send a key'),
        ])))),
    () => { const s = shot.value; return s ? h('figure.o-shot', h('img', { src: s.url, alt: 'The desktop when the picture was taken' }), h('figcaption.row', h('span.muted', `Taken ${ago(s.at)}`), h('code.clip', s.path), h('span.grow'), button({ title: 'Save it', run: () => saveFile(s.path.split('/').pop() || 'desktop.jpg', [/** @type {any} */ (s.data)], 'image/jpeg') }, { small: true }), button({ title: 'Put it away', run: forget }, { small: true, kind: 'ghost' }))) : null },
    facts([
      ['Runs', () => now().runs || 'Not said'], ['Size', () => now().geometry || 'Not said'], ['In control', () => (mine.value ? 'You' : human() ? 'Another person' : 'The agent')],
      ['Display', () => now().display || 'None'], ['Its browser', h('code', () => now().browser || 'None')], ['Free memory', () => (now().memoryAvailableMb >= 0 ? `${now().memoryAvailableMb} MB` : 'Not known')],
    ]))
}

/** Installing what the desktop needs, with every line the package manager says and the password it asks for. @param {() => Screen} now @param {import('../../link/load.js').Source<Screen>} state */
function install(now, state) {
  /** @typedef {{ command: string, lines: string[], ask: string }} Seen */
  const password = signal('')
  const run = task('Install the desktop', () => DesktopService.Install({}), {
    // Going to another page does not stop it: the server goes on by itself.
    background: true,
    progress: (/** @type {Seen | undefined} */ seen, m) => { const s = seen ?? { command: '', lines: [], ask: '' }; return m.command ? { ...s, command: m.command } : m.line !== null && m.line !== undefined && m.line !== '' ? { ...s, lines: [...s.lines, m.line], ask: '' } : m.password ? { ...s, ask: m.password } : m.done ? { ...s, ask: '' } : s },
    outcome: (m) => (m.done ? (m.done.code ? failed(m.done.reason, { detail: m.done.log ? `Everything it said is in ${m.done.log}.` : '' }) : did('Everything the desktop needs is installed.')) : null),
    confirm: () => ({ title: 'Install on the server\'s computer?', text: `This runs there: ${now().installCommand}`, yes: 'Install' }),
  })
  /** What the last run said stays, since it says why it failed. */
  const seen = signal(/** @type {Seen | null} */ (null))
  effect(() => { if (run.progress.value) seen.value = run.progress.value })
  onCleanup(() => { password.value = '' })
  const answer = act('Send the password', () => DesktopService.Password({ id: seen.peek()?.ask ?? '', password: password.peek() }), () => { seen.update((s) => s && { ...s, ask: '' }); return did() })
  const send = async () => { await answer.run(); password.value = '' }
  return h('section.o-part.pad', now().installCommand ? cmdline(() => now().installCommand) : null,
    h('div.row', button({ title: 'Install it', key: 'i', run: async () => { await run.run(); state.reload() } }, { kind: 'go', action: run })), outcome(run), terminalWay(() => [run.outcome.value?.error]),
    when(() => !!run.pending.value && !!seen.value?.ask, () => h('section.ask.brackets', { role: 'group', 'aria-label': 'The password' }, h('header', h('i.cut'), h('h2', 'The install needs the password of the server\'s computer')),
      h('div.question', form({ action: answer, submit: 'Go on', ready: () => password.value !== '', run: send, cancel: () => { password.value = ''; send() } }, input({ label: 'Password for sudo', value: password, type: 'password', complete: 'new-password', help: 'It is used once and never stored. Cancel ends the install.' }))))),
    when(() => !!seen.value?.lines.length, () => h('div.o-log-box', { tabindex: 0, 'aria-label': 'What the package manager says', role: 'log' }, verbatim(() => seen.value?.lines.join('\n') ?? ''))))
}
