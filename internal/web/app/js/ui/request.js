// A request that waits for the person, with everything they need to answer it. The shell shows it in a dialog, and the conversation shows it in
// place. It never takes the focus by itself, and Enter answers it only on a button the person went to.
//
// Nothing is answered that was not meant. One card at a time has the keys and shows them. No card takes a key or a pointer for a moment after
// a card came or went, a pointer presses only what stood still under it, and a digit in the middle of typing is text wherever it lands. A key on
// a button or in a field of the card itself always counts, since the person went there.

import { each, h } from '../core/dom.js'
import { typesIn } from '../core/focus.js'
import { LAYER, layer, useCommands } from '../core/keys.js'
import { clock } from '../core/settled.js'
import { computed, effect, inject, onCleanup, root, signal, untrack } from '../core/signal.js'
import { AgentService, ApprovalScope, RemedyKind } from '../gen/plugins_agent.js'
import { BrowserService } from '../gen/plugins_browser.js'
import { McpService } from '../gen/plugins_mcp.js'
import { SkillsService } from '../gen/plugins_skills.js'
import { ProviderService } from '../gen/provider.js'
import { SudoService } from '../gen/terminal.js'
import { act } from '../link/act.js'
import { want } from '../link/desk.js'
import { here } from '../link/here.js'
import { SURFACE } from '../link/host.js'
import { did, partly } from '../link/outcome.js'
import { waiting } from '../link/queue.js'
import { counts, diff, diffLines } from './diff.js'
import { area, input } from './fields.js'
import { span } from './format.js'
import { button, cmdline, facts, inline, kbd, outcome, st } from './parts.js'
import { reveal } from './reveal.js'
import { judged } from './seen.js'

/** @typedef {import('../link/queue.js').Request} Request */
/** @typedef {import('../link/act.js').Action<any, any>} Action */
/** @typedef {import('./seen.js').Judged} Judged */
/** @typedef {{ open: (href: string) => void, page: (target: string, argument: string) => void, shown?: () => boolean, reads?: string, layer?: number }} Ways What a card
 *   does outside itself. shown says whether its keys work now, reads names the key that reads on in what it asks about, and layer is that of the dialog it is in. */
/**
 * An answer. allows says that it lets something happen, so it waits until all of what this is was on screen.
 * @typedef {{ title: string, run: () => void, kind?: 'go' | 'no', allows?: boolean, no?: boolean }} Choice no marks the one that 0 gives too.
 */

/** How long no card takes an answer after one came or went, and how long a button has to stand still before a pointer presses it. The second half of a
 * double press never answers the next request, and nothing that moved is pressed in place of what was there. */
const PAUSE = 500
/** How long after a letter a digit still belongs to the text, also when the field it was typed in is gone. */
const TYPING = 1000
/** How often the place of the buttons is noted while a card is in sight. */
const NOTED = 100
/** How long after the person moved the page it still moves because of that. */
const ROLLS = 250

const LATE = 'It stopped waiting before your answer came, so the answer changed nothing.'

/** What a request is, in a few words. @param {Request} r */
export function titleOf(r) {
  switch (r.kind) {
    case 'approval': return r.item.title || (r.item.edits.length && !r.item.command ? 'Make these changes?' : 'Run this command?')
    case 'questions': return r.item.from ? `${r.item.from} asks` : 'The agent asks'
    case 'account': return `${r.item.providerTitle || r.item.provider} ran out`
    case 'code': return `A code for ${r.item.site}`
    case 'sudo': return r.item.again ? 'That password was wrong' : 'Your computer password'
    case 'secret': return `${r.item.skill} needs ${r.item.variable}`
    case 'connection': return r.item.display ? 'The agent offers to connect a server' : 'Connect for the agent'
  }
}

/** What a request is about, on one line. @param {Request} r */
export function aboutOf(r) {
  switch (r.kind) {
    case 'approval': return r.item.command.split('\n')[0] || r.item.edits.map((e) => e.path).join(', ')
    case 'questions': return r.item.questions[0]?.text ?? ''
    case 'account': return r.item.words
    case 'code': return r.item.hint
    case 'sudo': return r.item.command
    case 'secret': return r.item.prompt
    case 'connection': return r.item.targets.map((t) => t.name).join(', ')
  }
}

/** What a request asks, all of it. A request that asks something else under the same name is another one: draw its card anew when this changes, and what
 * was seen of the one before does not count for it. Several questions and several connections are one card that goes on, in which each of them is drawn
 * anew when it changes, so what is typed for one stays while another is answered. @param {Request} r */
export function meaningOf(r) {
  switch (r.kind) {
    case 'questions': return r.key
    case 'connection': return `${r.key} ${JSON.stringify([r.item.action, r.item.display])}`
  }
  return `${r.key} ${JSON.stringify(r.item)}`
}

/** Something that is on for PAUSE after it began last. */
function pause() {
  const on = signal(false)
  /** @type {any} */
  let timer = 0
  return {
    get on() { return on.value },
    begin() { clearTimeout(timer); on.value = true; timer = setTimeout(() => { on.value = false }, PAUSE) },
  }
}

/** A card came or went, so what is under a finger or a key may be another one. */
const came = pause()
/** Another card has the keys. */
const turned = pause()

/** When a letter was typed last, in a field or right after one. A field that goes while the person types leaves the rest of the text to the page. */
let typed = -Infinity
document.addEventListener('keydown', (e) => {
  if (['Shift', 'CapsLock', 'AltGraph', 'Backspace'].includes(e.key)) return
  const text = e.isComposing || e.key === 'Dead' || e.key === 'Process' || (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey)
  if (!text) typed = -Infinity
  else if (typesIn(e.target) || performance.now() - typed < TYPING) typed = performance.now()
}, true)
document.addEventListener('pointerdown', () => { typed = -Infinity }, true)

/** When the person scrolled last. A page that rolls on by itself after that goes on doing so, one frame after the other. */
let rolled = -Infinity
for (const type of ['wheel', 'touchmove']) document.addEventListener(type, () => { rolled = performance.now() }, { capture: true, passive: true })
document.addEventListener('keydown', (e) => { if (/^( |Arrow|Page|Home|End)/.test(e.key) && !typesIn(e.target)) rolled = performance.now() }, true)
document.addEventListener('scroll', () => { if (performance.now() - rolled < ROLLS) rolled = performance.now() }, { capture: true, passive: true })

/**
 * A card on the page. sight is how much of it is in sight, from 0 to 1, and null until that is known. within says that the focus is in it.
 * @typedef {{ el: HTMLElement, layer: number, shown: () => boolean, sight: import('../core/signal.js').Signal<number | null>, within: import('../core/signal.js').Signal<boolean> }} Card
 */
const cards = signal(/** @type {Card[]} */ ([]))

/** The one card that has the keys: the one with the focus in it, else the first that is in sight for the most part, else the first in sight. While none
 * is in sight it is the first of all, and its keys bring it there. */
const front = root(() => computed(() => {
  const all = cards.value.filter((c) => c.layer === layer.value && c.shown())
    .sort((a, b) => (a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1))
  return all.find((c) => c.within.value) ?? all.find((c) => (c.sight.value ?? 0) >= 0.5) ?? all.find((c) => c.sight.value) ?? all[0] ?? null
}))
root(() => effect(() => { front.value; untrack(() => turned.begin()) }))

/** @typedef {ReturnType<typeof gate>} Gate */

/** Says when a card takes an answer. A card that is no request, such as one with the ways out of a failure, stands behind the same gate.
 * @param {Pick<Ways, 'shown' | 'layer'>} ways */
export function gate({ shown = () => true, layer: dialog }) {
  const own = dialog ?? inject(LAYER) ?? 0
  const sight = signal(/** @type {number | null} */ (null)), within = signal(false), fresh = signal(true), missed = signal(false)
  /** @type {Card | null} */
  let card = null
  let gone = false
  const keys = () => front.value !== null && front.value === card
  onCleanup(() => { gone = true; cards.update((all) => all.filter((c) => c !== card)); came.begin() })
  came.begin()
  // From then on a button only dims for a moment. One that is turned off would lose the focus.
  effect(() => { if (!came.on && !turned.on && sight.value !== null) fresh.value = false })
  return {
    /** The key a button shows for a digit. In a dialog the digit alone answers. On a page the person may be in a text field, where it would be text, so the
     * button shows the one that works from everywhere. @param {number} n */
    key: (n) => (own ? String(n) : `Alt+${n}`),
    /** Whether the card has the keys, and so shows them. */
    keys,
    /** Makes the keys of the card work while it has them. @param {() => import('../core/keys.js').Command[]} all */
    commands: (all) => useCommands(all, { shown: keys, layer: own }),
    /** Whether the card came just now. */
    fresh: () => fresh.value,
    /** Whether something was pressed that had moved under the pointer. */
    missed: () => missed.value,
    /** Whether an answer counts. One given by a key from anywhere counts for a card that is in sight and had the keys for a while. What the palette runs,
     * and a button that is pressed, was picked by the person. @param {Event} [e] */
    takes(e) {
      if (gone) return false
      if (!(e instanceof KeyboardEvent)) return true
      if (!sight.peek()) { card?.el.scrollIntoView({ block: 'nearest' }); turned.begin(); return false }
      return untrack(() => !came.on && !turned.on) && performance.now() - typed >= TYPING
    },
    /** The answers of the card mean something else from now on, such as when one of them went, so none counts for a moment. */
    moved: () => came.begin(),
    /** Puts the card among those on the page. @param {HTMLElement} el */
    stands(el) {
      const me = card = { el, layer: own, shown, sight, within }
      cards.update((all) => [...all, me])
      const seen = new IntersectionObserver((all) => {
        const { intersectionRatio, intersectionRect, rootBounds, isIntersecting } = all[all.length - 1]
        sight.value = isIntersecting ? Math.max(0.01, intersectionRatio, intersectionRect.height / (rootBounds?.height || Infinity)) : 0
      }, { threshold: Array.from({ length: 11 }, (_, i) => i / 10) })
      seen.observe(el)
      onCleanup(() => seen.disconnect())
      el.addEventListener('focusin', () => { within.value = true })
      el.addEventListener('focusout', (e) => { within.value = e.relatedTarget instanceof Node && el.contains(e.relatedTarget) })
      // A key that is held down presses nothing again: it may have been pressed for what was here before.
      el.addEventListener('keydown', (e) => {
        if (!e.repeat || !(e.target instanceof HTMLElement) || e.target.dataset.free !== undefined) return
        if (e.key === 'Enter' ? !(e.target instanceof HTMLTextAreaElement) : e.key === ' ' && e.target instanceof HTMLButtonElement) e.preventDefault()
      })
      const still = standing(el, () => !!sight.value)
      el.addEventListener('click', (e) => {
        const pressed = e.target instanceof Element ? e.target.closest('button') : null
        // A click without a count is a key on the button, or Enter in a field of the form.
        if (!pressed || pressed.dataset.free !== undefined || !e.detail) return
        missed.value = untrack(() => came.on) || !still(pressed)
        if (missed.peek()) { e.preventDefault(); e.stopImmediatePropagation() }
      }, true)
    },
  }
}

/**
 * Notes where the buttons of a card are, and returns whether one stood still long enough to be what the person pressed. What the person scrolled
 * themselves moved because they wanted it to.
 * @param {HTMLElement} el @param {() => boolean} sight
 * @returns {(button: Element) => boolean}
 */
function standing(el, sight) {
  /** @type {WeakMap<Element, { x: number, y: number, page: number, since: number }>} */
  const places = new WeakMap()
  function note() {
    const now = performance.now()
    let page = scrollY
    for (let up = el.parentElement; up; up = up.parentElement) if (up !== document.scrollingElement) page += up.scrollTop
    for (const b of el.querySelectorAll('button')) {
      const { left: x, top: y } = b.getBoundingClientRect(), was = places.get(b)
      const byHand = was && now - rolled < 2 * ROLLS && Math.abs(y + page - was.y - was.page) <= 2
      const same = was && Math.abs(x - was.x) <= 2 && (Math.abs(y - was.y) <= 2 || byHand)
      places.set(b, { x, y, page, since: same ? was.since : now })
    }
  }
  effect(() => {
    if (!sight()) return
    const timer = setInterval(() => { if (!document.hidden) note() }, NOTED)
    onCleanup(() => clearInterval(timer))
  })
  return (b) => { note(); return performance.now() - (places.get(b)?.since ?? Infinity) >= PAUSE }
}

/** A button that answers nothing, so a pointer may press it at any time. @param {HTMLElement} b */
function free(b) { b.dataset.free = ''; return b }

/** What a button of a card says, with its key while the card has the keys. The room for the key stays, so nothing moves when another card gets them.
 * @param {string} title @param {string | undefined} key @param {() => boolean} works */
export const named = (title, key, works) => [title, key ? h('span.has-key', { class: () => (works() ? '' : 'off') }, kbd(key)) : null]

/**
 * The card of one request. It is made for what the request asks now: see meaningOf. What takes text in it, or the button that opens that, carries
 * data-into.
 * @param {Request} r @param {Ways} ways
 */
export function requestCard(r, ways) {
  const g = gate(ways), meaning = meaningOf(r)
  let known = r
  /** The request as it is now. One that ended stays as it was until its card is gone. */
  const now = computed(() => (known = waiting.value.find((w) => w.key === r.key && meaningOf(w) === meaning) ?? known))
  const el = h('section.ask.brackets', { role: 'group', 'aria-label': titleOf(r), class: () => (came.on ? 'pausing' : '') },
    h('header', h('i.cut'), h('h2', reveal(titleOf(r))), r.title ? h('span.muted.clip', r.title) : null, h('span.grow'), r.deadline ? left(r, () => now.value.deadline) : null),
    body(r, now, ways, g),
    h('p.help.missed', { role: 'status' }, () => (g.missed() ? 'That moved just before you pressed it, so nothing was answered. Press it again.' : '')))
  g.stands(el)
  return el
}

/** @param {Request} r @param {() => number} deadline */
function left(r, deadline) {
  const now = clock()
  const ends = r.kind === 'approval' ? 'Denied' : 'Ends'
  return h('span.muted.num', () => `${ends} `, h('span.wide', 'by itself '), () => `in ${span(Math.max(0, deadline() - now.value))}`)
}

/** @param {Request} r @param {{ readonly value: Request }} now @param {Ways} ways @param {Gate} still Whether answers count. */
function body(r, now, ways, still) {
  switch (r.kind) {
    case 'approval': return approval(r, r.item, ways, still)
    case 'questions': return questions(r, () => (now.value.kind === 'questions' ? now.value.item : r.item), ways, still)
    case 'account': return account(r, r.item, ways, still)
    case 'code': return value(r, ways, still, { label: 'Code', what: [`The code goes to ${r.item.site}.`, r.item.hint], yes: 'Send', plain: true },
      act('Send the code', (code) => BrowserService.Code({ id: r.item.id, profile: r.profile, code }), (a) => (a.accepted ? did() : partly(LATE))))
    case 'sudo': return value(r, ways, still, { label: 'Password', about: [r.item.again ? 'The last password was wrong. Nothing ran.' : ''], command: r.item.command, yes: 'Run it', no: 'Do not run it' },
      act('Send the password', (password) => SudoService.Answer({ id: r.item.id, profile: r.profile, password }), (a) => (a.gone ? partly(LATE) : did())))
    case 'secret': return value(r, ways, still, { label: r.item.variable, what: [`The skill ${r.item.skill} gets it as ${r.item.variable}.`, r.item.prompt, r.item.requiredFor, r.item.help], yes: 'Save it', no: 'Skip' },
      act('Save the value', (text) => SkillsService.AnswerSecret({ scope: { profile: r.profile }, id: r.item.id, value: text }), (a) => (a.gone ? partly(LATE) : did())))
    case 'connection': return connection(r.profile, r.item, () => (now.value.kind === 'connection' ? now.value.item : r.item), ways, still)
  }
}

/**
 * The answers and their keys: Alt and a digit from anywhere on the page, the digit alone while the person types nothing, in the order they stand
 * in. 0 is always no.
 * @param {Choice[]} choices @param {Ways} ways @param {Gate} still @param {{ yes: Action, no: Action }} actions @param {Judged} view What has to be seen before anything is allowed.
 */
function answers(choices, ways, still, actions, view) {
  const busy = () => actions.yes.pending.value || actions.no.pending.value
  /** Set when the person tried to allow what they had not seen. */
  const early = signal(false)
  const waits = (/** @type {Choice} */ c) => !!c.allows && !view.done.value
  const press = (/** @type {Choice} */ c) => (/** @type {Event | undefined} */ e = undefined) => {
    if (untrack(busy)) return
    const counts = still.takes(e)
    if (untrack(() => waits(c))) early.value = true
    else if (counts) c.run()
  }
  const no = choices.find((c) => c.no)
  const group = 'The open request'
  still.commands(() => [
    ...choices.slice(0, 9).flatMap((c, i) => [{ title: c.title, key: `Alt+${i + 1}`, group, run: press(c) }, { title: c.title, key: String(i + 1), group, hidden: true, run: press(c) }]),
    ...(no ? [{ title: no.title, key: 'Alt+0', group, hidden: true, run: press(no) }, { title: no.title, key: '0', group, hidden: true, run: press(no) }] : []),
  ])
  const drawn = (/** @type {Choice} */ c, /** @type {number} */ i) => {
    const b = button({ title: c.title, run: press(c) }, { label: named(c.title, c.no ? still.key(0) : i < 9 ? still.key(i + 1) : undefined, still.keys), kind: c.kind ?? '', action: c.kind === 'no' ? actions.no : actions.yes, disabled: () => still.fresh() || waits(c) })
    if (c.kind === 'no' && !c.no) free(b).dataset.into = ''
    return b
  }
  const all = choices.map((c, i) => ({ c, el: drawn(c, i) }))
  return [readOn(view, ways, still, { early: () => early.value }), h('div.acts', all.filter(({ c }) => c.kind !== 'no').map(({ el }) => el), h('span.grow'), h('span.nos', all.filter(({ c }) => c.kind === 'no').map(({ el }) => el)))]
}

/** The parts of a card that are judged one by one. The key that reads on works in the first that was not read to its end. @param {() => string[]} order Their names. */
function parts(order) {
  const views = signal(/** @type {Map<string, Judged>} */ (new Map()))
  const unread = computed(() => order().map((name) => views.value.get(name)).find((v) => v?.hidden()) ?? null)
  return {
    /** Counts a part in for as long as what is being made lasts. @param {string} name @param {Judged} view */
    add(name, view) {
      views.update((all) => new Map(all).set(name, view))
      onCleanup(() => views.update((all) => (all.get(name) === view ? new Map([...all].filter(([n]) => n !== name)) : all)))
    },
    /** Whether the key reads on in this one. @param {Judged} view */
    first: (view) => unread.value === view,
  }
}

/** Says how much of what is judged was not on screen, and reads on. @param {Judged} view @param {Ways} ways @param {Gate} still
 * @param {{ early?: () => boolean, first?: () => boolean, may?: string }} [options] may is what the person can do then, early says that the person tried to allow it, and first that the key reads on here and not in
 *   another part of the card. */
function readOn(view, { reads }, still, { early = () => false, first = () => true, may = 'allowed' } = {}) {
  if (reads) still.commands(() => (view.hidden() && first() ? [{ title: 'Read on in the request', key: reads, group: 'The open request', hidden: true, repeats: true, run: view.more }] : []))
  const left = () => { const n = view.hidden(); return n === 1 ? `1 more line. It can be ${may} once you saw it.` : `${n} more lines. It can be ${may} once you saw them.` }
  return h('div.unread', { hidden: () => !view.hidden() || still.fresh() },
    h('span', { role: 'status' }, st(() => (early() ? 'fail' : 'warn'), () => `${early() ? 'Nothing was allowed. ' : ''}${left()}${view.covered() ? ' Something on the page lies over it.' : ''}`)),
    free(button({ title: 'Read on', run: view.more }, { small: true, label: named('Read on', reads, () => still.keys() && first()) })))
}

/** Says that a text holds what cannot be seen. @param {(string | null | undefined)[]} all */
const deceives = (all) => (all.some((s) => s && reveal(s) !== s) ? h('div.why', st('fail', 'It holds hidden characters, which show here as escapes such as \\u202e.')) : null)

/** What happens to a file: its whole path, and how many lines come and go. @param {import('../gen/plugins_agent.js').Edit} e */
function fileLine(e) {
  const n = counts(diffLines(e.before ?? '', e.after ?? '')), plain = tidy(e.path)
  return h('div.edit-file', h('b', { class: e.after === null ? 'gone-file' : '' }, e.before === null ? 'Creates' : e.after === null ? 'Deletes' : 'Changes'),
    h('span.path', reveal(e.path), plain !== e.path ? ` (that is ${reveal(plain)})` : ''), h('span.num', h('span.up', `+${n.added}`), ' ', h('span.down', `−${n.removed}`)))
}

/** Says what a comparison line by line leaves out: the line break at the very end. @param {import('../gen/plugins_agent.js').Edit} e */
function lastBreak({ before, after }) {
  if (!before || !after || before.endsWith('\n') === after.endsWith('\n')) return null
  return h('p.help', after.endsWith('\n') ? 'The last line gets a line break at its end.' : 'The last line loses the line break at its end.')
}

/** A path without its detours, so a/../../etc says where it leads. @param {string} path */
function tidy(path) {
  const whole = path.startsWith('/')
  /** @type {string[]} */
  const out = []
  for (const part of path.split('/')) {
    if (part === '' || part === '.') continue
    if (part !== '..') out.push(part)
    else if (out.length && out[out.length - 1] !== '..') out.pop()
    else if (!whole) out.push(part)
  }
  return `${whole ? '/' : ''}${out.join('/')}` || '.'
}

/** @param {Request} r @param {import('../gen/plugins_agent.js').Approval} item @param {Ways} ways @param {Gate} still */
function approval(r, item, ways, still) {
  const at = { sessionId: r.session, profile: r.profile, id: item.id }
  const why = signal(''), saying = signal(false)
  const settle = (/** @type {{ count: number }} */ a) => (a.count ? did() : partly(LATE))
  const allow = act('Allow it', (/** @type {any} */ scope) => AgentService.Approve({ ...at, scope }), settle)
  const deny = act('Deny it', (/** @type {string} */ reason) => AgentService.Deny({ ...at, reason }), settle)
  const scopes = /** @type {Record<string, string>} */ ({ once: ApprovalScope.ONCE, session: ApprovalScope.SESSION, always: ApprovalScope.ALWAYS })
  /** @type {Choice[]} */
  const choices = item.choices.filter((c) => scopes[c.value]).map((c, i) => ({ title: c.label, kind: i === 0 && !item.smartDenied ? 'go' : undefined, allows: true, run: () => { allow.run(scopes[c.value]) } }))
  const lasting = item.choices.some((c) => c.value === 'session' || c.value === 'always')
  choices.push({ title: item.choices.find((c) => c.value === 'deny')?.label ?? 'Deny', kind: 'no', no: true, run: () => { deny.run('') } },
    { title: 'Deny and say why', kind: 'no', run: () => { saying.value = true; queueMicrotask(() => field.querySelector('textarea')?.focus()) } })
  const field = h('form.why-not', { hidden: () => !saying.value, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); deny.run(why.peek()) } },
    area({ label: 'Tell the agent why not', value: why, rows: 2 }), h('div.row', button({ title: 'Deny', run: () => {} }, { type: 'submit', kind: 'no', action: deny }), free(button({ title: 'Not yet', run: () => { saying.value = false } }, { kind: 'ghost' }))))
  const view = judged('What it does',
    deceives([item.command, item.reason, item.title, ...item.keys, ...item.edits.flatMap((e) => [e.path, e.before, e.after])]),
    item.smartDenied ? h('div.why', st('fail', 'The reviewer flagged this as dangerous.')) : null,
    // The heading over the card may be cut, and it is part of what is asked.
    item.title ? h('p.why', h('b', reveal(item.title))) : null,
    item.command ? cmdline(reveal(item.command)) : null,
    item.reason ? h('p.why', inline(reveal(item.reason))) : null,
    // What happens to which file comes before how, since the first lines are what fits.
    item.edits.length > 1 ? h('div.edit-files', h('div.muted', `${item.edits.length} files`), item.edits.map(fileLine)) : null,
    item.edits.map((e) => h('section.edit', fileLine(e), !e.before && !e.after ? h('p.help', 'The file is empty.') : diff(reveal(e.before ?? ''), reveal(e.after ?? ''), { label: `Changes to ${e.path}` }), lastBreak(e))),
    lasting && item.keys.length ? h('div.where', h('span', 'A lasting answer covers ', item.keys.map((k, i) => [i ? ', ' : '', h('b', reveal(k))]))) : null)
  return [view.el, answers(choices, ways, still, { yes: allow, no: deny }, view), field, h('div.said-so', outcome(allow), outcome(deny))]
}

/** @param {Request} r @param {() => import('../gen/plugins_agent.js').Questions} item @param {Ways} ways @param {Gate} still */
function questions(r, item, ways, still) {
  const at = { sessionId: r.session, profile: r.profile, id: untrack(item).id }
  const answered = signal(/** @type {Set<string>} */ (new Set()))
  const dismiss = act('Answer none', () => AgentService.Dismiss(at), () => did())
  /** Goes on with the next question after the one the person was in. @param {HTMLElement} from */
  const goOn = (from) => queueMicrotask(() => {
    const forms = [...from.closest('.ask')?.querySelectorAll('form.question') ?? []]
    const next = [...forms.slice(forms.indexOf(from) + 1), ...forms].find((f) => f.querySelector('.acts'))
    const into = /** @type {HTMLElement | null | undefined} */ (next?.querySelector('.opts [tabindex="0"], [data-into] input'))
    into?.focus()
  })
  const asked = parts(() => item().questions.map((q) => q.id))
  let made = false
  const all = each(() => item().questions, (q) => JSON.stringify(q), (q) => {
    // One that takes the place of another is something new under the pointer.
    if (made) came.begin()
    const { id, text, choices, multiSelect, secret, closed } = q.peek()
    const reply = act('Send the answer', (/** @type {string[]} */ values) => AgentService.Answer({ ...at, questionId: id, answer: { values } }),
      (a) => { if (a.expired) return partly(LATE); answered.update((s) => new Set(s).add(id)); return did() })
    const picked = signal(/** @type {string[]} */ ([])), own = signal('')
    const done = computed(() => answered.value.has(id) || id in item().answers)
    const values = () => [...picked.value, ...(own.value.trim() ? [own.value] : [])]
    // The server asks for a password and for a consent this way too, so all of the question was on screen first.
    const view = judged('What is asked', deceives([text]), h('p.prose', inline(reveal(text))))
    const ready = () => values().length > 0 && view.done.value
    const send = () => { if (still.takes() && untrack(ready)) reply.run(values()) }
    /** @type {HTMLElement} */
    let form
    return h('form.question', { ref: (/** @type {any} */ x) => { form = x }, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } },
      view.el,
      () => {
        if (done.value) { if (form?.contains(document.activeElement)) goOn(form); return st('done', 'answered') }
        asked.add(id, view)
        return [
          readOn(view, ways, still, { first: () => asked.first(view), may: 'answered' }),
          choices.length ? h('div.opts', { role: multiSelect ? 'group' : 'radiogroup', 'aria-label': text, 'data-rows': '' }, choices.map((c, i) => h('button', {
            type: 'button', role: multiSelect ? 'checkbox' : 'radio', 'data-row': '', 'data-free': '', tabindex: i ? -1 : 0, 'aria-checked': () => String(picked.value.includes(c)),
            onclick: () => { picked.update((p) => (multiSelect ? (p.includes(c) ? p.filter((x) => x !== c) : [...p, c]) : [c])) },
          }, h('span', reveal(c)), h('span.help', i === 0 && !/recommended/i.test(c) ? 'Recommended' : '')))) : null,
          closed && choices.length ? null : h('div', { 'data-into': '' }, input({ label: choices.length ? 'Or in your own words' : 'Your answer', value: own, type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off' })),
          h('div.row.acts', button({ title: 'Answer', run: () => {} }, { type: 'submit', kind: 'go', action: reply, disabled: () => !ready() })),
        ]
      }, outcome(reply))
  })
  made = true
  return [all, h('div.acts', h('span.grow'), none(still, dismiss, 'Answer none', () => { dismiss.run() }), outcome(dismiss))]
}

/** The answer that says no, on 0. @param {Gate} still @param {Action} action @param {string} title @param {() => void} run */
function none(still, action, title, run) {
  const press = (/** @type {Event | undefined} */ e = undefined) => { if (still.takes(e)) run() }
  still.commands(() => [{ title, key: 'Alt+0', group: 'The open request', run: press }, { title, key: '0', group: 'The open request', hidden: true, run: press }])
  return button({ title, run: press }, { label: named(title, still.key(0), still.keys), kind: 'no', action })
}

/** A value that is sent once and neither kept nor shown. what says what it is for, and command what runs with it.
 * @param {Request} r @param {Ways} ways @param {Gate} still @param {{ label: string, what?: string[], about?: string[], yes: string, no?: string, plain?: boolean, command?: string }} o @param {Action} action */
function value(r, ways, still, { label, what = [], about = [], yes, no, plain, command = '' }, action) {
  const text = signal('')
  // A password lets the command run, and a code or a key opens an account, so all of what gets it was on screen first.
  const view = judged(command ? 'The command' : 'What it is for', deceives([command, ...what]), command ? cmdline(reveal(command)) : null, what.filter(Boolean).map((line) => h('p.why', inline(reveal(line)))))
  const ready = () => !!text.value && view.done.value
  const send = () => { if (untrack(ready) && still.takes()) { action.run(text.peek()); text.value = '' } }
  return h('form.question', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } },
    view.el, readOn(view, ways, still), about.filter(Boolean).map((line) => h('p.help', inline(reveal(line)))),
    h('div', { 'data-into': '' }, input({ label, value: text, type: plain ? 'text' : 'password', complete: plain ? 'one-time-code' : 'new-password' })),
    h('div.row.acts', button({ title: yes, run: () => {} }, { type: 'submit', kind: 'go', action, disabled: () => !ready() }), no ? none(still, action, no, () => { action.run('') }) : null), outcome(action))
}

/** @param {Request} r @param {import('../gen/plugins_agent.js').AccountExhausted} item @param {Ways} ways @param {Gate} still */
function account(r, item, ways, still) {
  const at = { sessionId: r.session, profile: r.profile }
  const wait = act('Wait for the account', (/** @type {string} */ provider, /** @type {boolean} */ now) => AgentService.WaitAccount({ ...at, provider, now }), (a) => did(a.state === 'armed' ? 'The message goes again once the account has its limit back.' : ''))
  const set = act('Change the account', (/** @type {any} */ to) => AgentService.SetAccount({ ...at, retry: true, ...to }), (a) => (a.warning ? partly(a.said, { detail: a.warning }) : did(a.said)))
  const always = act('Always change accounts', (/** @type {string} */ provider) => ProviderService.SetOnExhausted({ profile: r.profile, provider, policy: 'rotate' }), () => did())
  const run = (/** @type {import('../gen/plugins_agent.js').Remedy} */ m) => {
    switch (m.kind) {
      case RemedyKind.WAIT_RESET: case RemedyKind.RETRY_AT: return void wait.run(m.provider, false)
      case RemedyKind.RETRY_NOW: return void wait.run(m.provider, true)
      case RemedyKind.SWITCH_ACCOUNT: return void set.run({ provider: m.provider, account: m.account })
      case RemedyKind.ROTATE_SESSION: return void set.run({ provider: m.provider, onExhausted: 'rotate' })
      case RemedyKind.ROTATE_ALWAYS: return void always.run(m.provider).then((o) => { if (o.tone !== 'bad') wait.run(m.provider, true) })
    }
    // The sheet signs in for the profile it is given, and the message goes again once the account works.
    if ((m.kind === RemedyKind.SIGN_IN || m.kind === RemedyKind.ADD_ACCOUNT) && r.profile === here.profile.peek()) {
      return void want('signin', item.words, { provider: m.provider, account: m.account, profile: r.profile }).then((settled) => { if (settled) wait.run(m.provider, true) })
    }
    if (m.line) line.run(m.line)
    else ways.page('providers', m.provider)
  }
  // The line runs in the conversation that ran into it, whatever is typed there, and what it opens is opened here.
  const line = act('Run the command', (/** @type {string} */ text) => AgentService.Command({ ...at, line: text, surface: SURFACE, notify: true }), (a) => {
    if (a.uiAction) ways.page(a.uiAction.target, a.uiAction.argument)
    return a.outcome === 'ran' ? did(a.uiAction ? '' : a.output) : partly(a.output)
  })
  const press = (/** @type {import('../gen/plugins_agent.js').Remedy} */ m) => (/** @type {Event | undefined} */ e = undefined) => { if (still.takes(e)) run(m) }
  const keyOf = (/** @type {number} */ i) => (i < 9 ? String(i + 1) : undefined)
  const group = 'The open request'
  still.commands(() => item.remedies.flatMap((m, i) => [{ title: m.label, key: i < 9 ? `Alt+${i + 1}` : undefined, group, run: press(m) }, { title: m.label, key: keyOf(i), group, hidden: true, run: press(m) }]))
  return h('div.question', h('p.prose', item.words), h('div.remedies', item.remedies.map((m, i) => h('div.remedy', button({ title: m.label, run: press(m) }, { label: named(m.label, i < 9 ? still.key(i + 1) : undefined, still.keys), action: m.kind === RemedyKind.ROTATE_ALWAYS ? always : m.account ? set : wait }), h('span.help', m.about)))), outcome(wait), outcome(set), outcome(always))
}

/** What was typed for a connection request, kept in memory alone while the request changes around it, and dropped once it is sent.
 * @type {Map<string, import('../core/signal.js').Signal<string>>} */
const kept = new Map()

/** @param {string} profile @param {import('../gen/plugins_mcp.js').Operation} item What stays the same while the request goes on. @param {() => import('../gen/plugins_mcp.js').Operation} now @param {Ways} ways @param {Gate} still */
function connection(profile, item, now, ways, still) {
  const at = { id: item.id, session: item.session, profile }
  const respond = act('Answer the request', (/** @type {any} */ answer) => McpService.Respond({ ...at, ...answer }), (a) => {
    if (a.settled) for (const key of kept.keys()) if (key.startsWith(`${item.id} `)) kept.delete(key)
    return did()
  })
  const again = act('Try it again', (/** @type {string} */ name) => McpService.Retry({ ...at, names: [name] }), (a) => did(a.operation ? '' : 'It runs again.'))
  /** @param {string} target @param {string} name */
  const given = (target, name) => {
    const key = `${item.id} ${target} ${name}`
    const now = kept.get(key) ?? signal('')
    kept.set(key, now)
    return now
  }
  const open = parts(() => now().targets.map((t) => t.name))
  let made = false
  const rows = each(() => now().targets, (t) => JSON.stringify(t), (row) => {
    // One that takes the place of another is something new under the pointer.
    if (made) came.begin()
    const t = row.peek()
    const env = () => Object.fromEntries(t.required.map((v) => [v.name, given(t.name, v.name).peek() || v.default]))
    const lacks = computed(() => t.required.some((v) => v.required && !given(t.name, v.name).value && !v.default))
    const mark = /** @type {Record<string, any>} */ ({ connected: 'ok', failed: 'fail', skipped: 'off', initiated: 'run', pending: 'need', not_connected: 'off' })
    // Connecting runs a program or reaches an address, so what that is was on screen first.
    const view = judged(`What ${t.name} is`,
      deceives([t.name, t.detail, t.instructions, t.connectUrl, t.launch?.target, t.launch?.cwd, ...(t.launch?.env ?? [])]),
      h('p.help', `${t.kind === 'skill' ? 'A skill' : t.kind === 'plugin' ? 'A plugin' : 'An MCP server'} named `, h('code', reveal(t.name))),
      t.launch ? facts([[t.launch.kind === 'remote' ? 'Address' : 'Runs', h('code', reveal(t.launch.target))], ...(t.launch.env.length ? [/** @type {[string, any]} */ (['Gets', reveal(t.launch.env.join(', '))])] : []), ...(t.launch.cwd ? [/** @type {[string, any]} */ (['In', reveal(t.launch.cwd)])] : [])]) : null,
      t.connectUrl ? facts([['Opens', h('code', reveal(t.connectUrl))]]) : null,
      [t.detail, t.phase, t.instructions, t.discoveryError].filter(Boolean).map((line) => h('p.help', inline(reveal(line)))))
    if (!t.resolved) open.add(t.name, view)
    const waits = () => still.fresh() || !view.done.value
    /** @param {() => void} run */
    const press = (run) => () => { if (still.takes()) run() }
    return h('section.connect', h('header', h('b', reveal(t.name)), st(mark[t.state] ?? '', t.state.replace(/_/g, ' '))),
      view.el, t.resolved ? null : readOn(view, ways, still, { first: () => open.first(view) }),
      t.resolved ? null : [t.required.map((v) => h('div', { 'data-into': '' }, input({ label: v.prompt || v.name, value: given(t.name, v.name), type: v.secret ? 'password' : 'text', complete: 'new-password', placeholder: v.secret ? '' : v.default }))),
        h('div.row.acts',
          t.connectUrl ? button({ title: 'Open the sign-in page', run: press(() => ways.open(t.connectUrl)) }, { kind: 'go', disabled: waits }) : t.state === 'failed' ? button({ title: 'Try again', run: press(() => { again.run(t.name) }) }, { action: again, disabled: waits })
            : button({ title: 'Connect', run: press(() => { respond.run({ answers: [{ name: t.name, status: 'approved', env: env() }] }) }) }, { kind: 'go', action: respond, disabled: () => lacks.value || waits() }),
          button({ title: 'Skip', run: press(() => { respond.run({ answers: [{ name: t.name, status: 'skipped' }] }) }) }, { kind: 'no', action: respond }))])
  })
  made = true
  const said = signal('')
  return h('div.question', rows,
    item.display ? [h('p.prose', 'The agent offers to connect these. Choose one, or say what you want instead.'), h('div.row.acts', item.display.suggested.map((name) => button({ title: name, run: () => { if (still.takes()) respond.run({ said: `Connect ${name}` }) } }, { action: respond }))),
      h('form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (still.takes()) respond.run({ said: said.peek() }) } }, input({ label: 'In your own words', value: said }))] : null,
    h('div.acts', outcome(respond), outcome(again), h('span.grow'), none(still, respond, 'Go on without the rest', () => { respond.run({ settle: true }) })))
}
