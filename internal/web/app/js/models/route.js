// The route a message takes: the model that answers first, and the ones tried after it when it fails.

import { each, h, when } from '../core/dom.js'
import { shownKey, useCommands } from '../core/keys.js'
import { computed, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { ProviderService } from '../gen/provider.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { stayed } from '../link/here.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as nothing } from '../link/outcome.js'
import { writeValue } from '../settingsform/yaml.js'
import { menu } from '../ui/overlay.js'
import { dialog } from './sheet.js'
import { button, note, outcome, show } from '../ui/parts.js'
import { chooseModel } from './connect.js'
import { FALLBACKS, guards, modelList, nameOf, partsOf } from './pick.js'

/** @typedef {import('../gen/provider.js').ListResponse} ListResponse */
/** @typedef {{ at: number, name: string, key: string }} Hop at is its place among the fallbacks, -1 for the model that answers first. */

/** The value of a setting that lists text, from the stream of the settings. @param {string} json @returns {string[]} */
function names(json) { try { const v = JSON.parse(json); return Array.isArray(v) ? v.map(String) : [] } catch { return [] } }

/** The fallbacks as the server has them, and saving them. */
export function fallbacks() {
  const source = live(() => ConfigService.Watch({ keys: [FALLBACKS] }), {
    start: () => /** @type {string[] | undefined} */ (undefined), take: (held, m) => { const change = m.changes.find((c) => c.key === FALLBACKS); return change ? names(change.json) : held ?? [] }, name: 'The fallbacks' })
  const save = act('Save the fallbacks', (/** @type {string[]} */ list) => ConfigService.Set({ key: FALLBACKS, value: writeValue(list) }), (a, list) => { if (stayed()) source.got(list); return did(a.note) })
  /** @type {Promise<any>} */
  let last = Promise.resolve()
  return {
    source, save,
    /** Makes one change after the other, each from what the one before left, so none is lost. @param {(now: string[]) => string[]} change @param {boolean} [quiet] */
    set(change, quiet) {
      return (last = last.then(async () => {
        const before = source.peek() ?? [], next = change(before)
        if (next.length === before.length && next.every((n, i) => n === before[i])) return did()
        const o = await save.run(next)
        if (o.tone === 'bad' || o.error?.stopped) return o
        if (!quiet) tell({ tone: 'good', said: o.said || 'Saved the route.', undo: () => { this.set(() => before, true) } })
        return o
      }))
    },
  }
}

/** @param {{ list: import('../link/load.js').Source<ListResponse> }} o */
export function route({ list }) {
  const f = fallbacks()
  const retired = load(() => ProviderService.Retired({}), { topics: ['readiness'], name: 'The retired models' })
  const move = act('Replace the model', (/** @type {{ key: string, model: string, to: string }} */ m) => ProviderService.MoveRetired(m), (a) => { retired.reload(); list.reload(); return a.said ? did(a.said) : nothing('Nothing changed.') })
  const title = (/** @type {string} */ name) => list.value?.providers.find((p) => p.name === name)?.displayName ?? name
  /** @type {HTMLElement} */
  let el
  const first = () => { const l = list.value; return l?.primaryModel ? nameOf(l.primaryProvider, l.primaryModel) : '' }
  const hops = computed(() => {
    /** @type {Map<string, number>} */
    const seen = new Map()
    // A fallback keeps its key as it moves, so it keeps the focus.
    const key = (/** @type {string} */ name) => { const n = (seen.get(name) ?? 0) + 1; seen.set(name, n); return `${name} ${n}` }
    return /** @type {Hop[]} */ ([{ at: -1, name: first(), key: 'first' }, ...(f.source.value ?? []).map((name, at) => ({ at, name, key: key(name) }))])
  })
  const goneOf = (/** @type {string} */ name) => retired.value?.models.find((r) => nameOf(r.provider, r.model) === name)
  const chain = () => f.source.peek() ?? []
  const shift = (/** @type {number} */ at, /** @type {number} */ to) => {
    if (at < 0 || to < 0 || to >= chain().length || at === to) return
    f.set((now) => { const next = [...now]; next.splice(to, 0, ...next.splice(at, 1)); return next })
  }
  const remove = (/** @type {number} */ at) => {
    f.set((now) => now.filter((_, i) => i !== at)).then(() => { if (document.activeElement === document.body) /** @type {HTMLElement | null} */ (el.querySelector('.hop'))?.focus() })
  }
  const chooseFirst = () => chooseModel(() => list.reload())
  const add = () => { dialog('Add a model to the route', (close) => h('div.confirm', h('p.help', 'It answers when every model before it fails or is at its limit.'), adder(list, () => [first(), ...chain()], (name) => { close(); f.set((now) => [...now, name]) })), { wide: true }) }
  /** @param {Hop} hop @returns {import('../core/keys.js').Command[]} */
  const commands = (hop) => (hop.at < 0 ? [{ title: 'Choose another model', run: chooseFirst }] : [
    { title: 'Try it earlier', run: () => shift(hop.at, hop.at - 1), when: () => hop.at > 0 }, { title: 'Try it later', run: () => shift(hop.at, hop.at + 1), when: () => hop.at < chain().length - 1 },
    { title: 'Take it off the route', danger: true, run: () => remove(hop.at) }])
  const place = (/** @type {Hop} */ hop) => (hop.at < 0 ? 'Answers first' : hop.at === 0 ? 'If it fails' : hop.at === chain().length - 1 ? 'Last' : 'Then')
  const dragged = signal(-1)
  useCommands(() => [{ title: 'Go to the route', key: 'r', run: () => { /** @type {HTMLElement | null} */ (el?.querySelector('.hop[tabindex="0"]') ?? el?.querySelector('.hop'))?.focus() } }])
  return h('div.routing', { ref: (/** @type {any} */ x) => { el = x } }, show(f.source, () => [
    h('div.route', { 'data-rows': 'x', 'data-focus': true, role: 'group', 'aria-label': 'The models in the order they are tried' }, each(hops, (x) => x.key, (x) => h('button.hop', {
      type: 'button', 'data-row': '', tabindex: -1, class: () => (x.value.at < 0 ? 'main-hop' : ''), draggable: () => (x.value.at >= 0 ? 'true' : 'false'),
      'aria-keyshortcuts': () => (x.value.at >= 0 ? 'Shift+ArrowLeft Shift+ArrowRight Delete' : null), title: () => (x.value.at >= 0 ? `${shownKey('Shift+ArrowLeft')} and ${shownKey('Shift+ArrowRight')} move it, ${shownKey('Delete')} takes it off` : ''),
      onclick: (/** @type {Event} */ e) => { if (x.peek().at < 0) chooseFirst(); else menu(/** @type {Element} */ (e.currentTarget), () => commands(x.peek())) },
      onkeydown: (/** @type {KeyboardEvent} */ e) => {
        const { at } = x.peek()
        if (at < 0) return
        if (e.shiftKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) { e.preventDefault(); e.stopPropagation(); shift(at, at + (e.key === 'ArrowLeft' ? -1 : 1)) }
        if (e.key === 'Delete') { e.preventDefault(); e.stopPropagation(); remove(at) }
      },
      ondragstart: () => { dragged.value = x.peek().at }, ondragover: (/** @type {DragEvent} */ e) => { if (dragged.peek() >= 0 && x.peek().at >= 0) e.preventDefault() },
      ondrop: (/** @type {DragEvent} */ e) => { e.preventDefault(); const from = dragged.peek(); dragged.value = -1; shift(from, x.peek().at) }, ondragend: () => { dragged.value = -1 },
    }, h('div.n', h('span', () => place(x.value)), () => (goneOf(x.value.name) ? h('span.flag', goneOf(x.value.name)?.gone ? 'gone' : 'retired soon') : null)),
    h('div.m.clip', () => (x.value.name ? partsOf(x.value.name)[1] : 'No model yet')), h('div.p.clip', () => (x.value.name ? title(partsOf(x.value.name)[0]) : 'Choose the one that answers')))),
    h('button.hop.add', { type: 'button', 'data-row': '', tabindex: -1, onclick: add, disabled: () => !first() }, h('div.n', ' '), h('div.m', '+ Add another'))),
    () => (retired.value?.models.length ? h('div.retired', retired.value.models.map((r) => note('warn', h('div.row.apart', h('span', r.text, ' ', h('span.muted', r.where)), h('span.row', r.suggestions.slice(0, 3).map((to) => button({ title: `Use ${to}`, run: () => { move.run({ key: r.key, model: r.model, to }) } }, { small: true, action: move }))))))) : null),
    when(() => f.save.outcome.value?.tone === 'bad' || move.outcome.value, () => h('div.pad', outcome(f.save), outcome(move)))], { what: 'The route', loading: () => h('div.route', h('div.skel')) }))
}

/** Chooses a model for the route. The server's guards ask about it as about the first one. @param {import('../link/load.js').Source<ListResponse>} list @param {() => string[]} has @param {(name: string) => void} pick */
function adder(list, has, pick) {
  const guard = guards()
  return [modelList({ from: () => (list.value?.providers ?? []).filter((p) => p.ready && !p.hidden), skip: () => untrack(has), busy: () => guard.look.pending.value || guard.allow.pending.value,
    pick: async (m) => { if ((await guard.ok(m.provider, m.id, FALLBACKS)) !== null) pick(nameOf(m.provider, m.id)) } }), outcome(guard.look), outcome(guard.allow)]
}
