// The autofill vault: the accounts, cards and addresses the agent fills into web pages, the password managers it may read, and its key.

import { h, when } from '../../core/dom.js'
import { onCleanup, signal, untrack } from '../../core/signal.js'
import { VaultService } from '../../gen/vault.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { errorOf, form, input, search, toggle } from '../../ui/fields.js'
import { browse } from '../../ui/list.js'
import { button, empty, facts, note, outcome, show, st } from '../../ui/parts.js'
import { onto } from '../onto.js'
import { adding, itemDetail, removing } from './item.js'
import { acts } from './shared.js'

/** @typedef {import('../../gen/vault.js').Item} Item */
/** @typedef {import('../../gen/vault.js').Source} Source */
/** @typedef {import('../../gen/vault.js').ListResponse} ListResponse */
/** @typedef {{ key: string, item: Item | null, source: Source | null }} Line One row: an item, a password manager, or the key of the vault. */

/** The item of the address that stands for the key of the vault, as /vault key names it. */
const KEY = 'key'

/** @param {import('../../shell/registry.js').Visit} visit */
export function autofill(visit) {
  const all = load(() => VaultService.List({}), { name: 'The autofill vault' })
  const query = signal('')
  const again = () => all.reload()
  const remove = removing(again)
  const lockAll = act('Lock every password manager', () => VaultService.Lock({}), (a) => { again(); return did(a.note) })
  /** @param {string} [kind] */
  const add = (kind) => {
    const now = all.peek()
    if (now) adding({ kinds: now.kinds, common: now.itemFields, kind, added: (handle) => { again(); if (!handle) return; visit.item.value = handle; onto(() => !!all.peek()?.items.some((i) => i.handle === handle)) } })
  }
  /** @param {ListResponse} now @returns {Line[]} */
  const lines = (now) => {
    const q = query.value.trim().toLowerCase()
    const has = (/** @type {string[]} */ ...texts) => !q || texts.some((t) => t.toLowerCase().includes(q))
    return [...now.items.filter((i) => has(i.label, i.identifier, i.origin, i.source)).map((item) => ({ key: item.handle, item, source: null })),
      ...now.sources.filter((s) => has(s.displayName, s.name)).map((source) => ({ key: source.name, item: null, source })), ...(now.key && has('Vault key') ? [{ key: KEY, item: null, source: null }] : [])]
  }
  return show(all, (now) => {
    const kindOf = (/** @type {string} */ kind) => now().kinds.find((k) => k.kind === kind)?.title ?? kind
    /** A link may name a password manager the way people do. */
    const chosen = {
      get value() { const v = visit.item.value, t = v.toLowerCase(); return now().sources.find((s) => s.name === t || s.displayName.toLowerCase() === t)?.name ?? v },
      set value(v) { visit.item.value = v },
    }
    return [
      h('div.set-h', search({ value: query, label: 'Search the vault' }), h('span.grow'),
        when(() => now().sources.some((s) => s.state === 'on' && !s.locked && !s.ready), () => button({ title: 'Lock every manager', run: () => { lockAll.run() } }, { small: true, kind: 'ghost', action: lockAll })),
        button({ title: 'Add an item', key: 'a', run: () => add() }, { small: true, kind: 'go' })),
      outcome(lockAll),
      when(() => !now().items.length && !query.value, () => h('div.o-first', h('div', h('h3', 'Nothing is saved for autofill'), h('p.help', 'The agent signs in, pays and fills in forms with what is here. It never sees a password or a card number.')),
        h('div.row', untrack(now).kinds.map((k) => button({ title: `Add ${/^[aeiou]/.test(k.noun) ? 'an' : 'a'} ${k.noun}`, run: () => add(k.kind) }, { small: true }))))),
      browse({
        label: 'The autofill vault', items: () => lines(now()), key: (l) => l.key, chosen, focus: true,
        commands: (l) => (l.item?.local ? [{ title: 'Remove', key: 'Delete', danger: true, run: () => { if (l.item) remove.run(l.item.handle, l.item.label) } }] : []),
        row: (l) => () => {
          const { item, source } = l()
          if (item) return [h('b.clip', item.label), h('span.muted', kindOf(item.kind)), h('span.muted.clip.o-wide', [item.identifier || item.origin, item.local ? '' : item.source].filter(Boolean).join(', '))]
          if (source) { const { mark, word } = standing(source); return [h('b.clip', source.displayName), st(mark, word), h('span.muted.clip.o-wide', 'Password manager')] }
          return [h('b', 'Vault key'), h('span.muted', storage(now().key?.storage ?? '')), h('span.muted.clip.o-wide', 'What opens the vault')]
        },
        detail: (l) => {
          const line = l()
          if (line.item) return itemDetail(() => /** @type {Item} */ (l().item ?? line.item), { common: () => now().itemFields, again, remove, kindOf })
          if (line.source) return managerDetail(() => /** @type {Source} */ (l().source ?? line.source), again)
          return keyDetail(now, all)
        },
        empty: () => empty(`Nothing in the vault has “${query.peek()}” in it`, null, button({ title: 'Clear the search', run: () => { query.value = '' } })),
      }),
    ]
  }, { what: 'The autofill vault' })
}

/** @param {Source} s @returns {{ mark: import('../../ui/parts.js').Mark, word: string }} */
function standing(s) {
  switch (s.state) {
    case 'on': return s.locked ? { mark: 'warn', word: 'locked' } : { mark: 'ok', word: s.ready ? 'in use' : 'unlocked' }
    case 'off': return { mark: 'off', word: 'off' }
    case 'needs_setting': return { mark: 'warn', word: 'needs a setting' }
    case 'missing': return { mark: 'off', word: 'not installed' }
  }
  return { mark: '', word: s.state }
}

/** @param {string} where */
const storage = (where) => (where === 'keychain' ? 'in the keychain' : where === 'file' ? 'in a file' : 'not made yet')

/** @param {() => Source} source @param {() => void} again */
function managerDetail(source, again) {
  const { name } = source()
  const master = signal('')
  onCleanup(() => { master.value = '' })
  const turn = act('Change the password manager', (/** @type {boolean} */ on) => VaultService.SetSource({ name, on }), (a) => { again(); return did(a.note) })
  const unlock = act('Unlock it', () => VaultService.Unlock({ name, masterPassword: master.peek() }), (a) => { master.value = ''; again(); return did(a.note) })
  const lock = act('Lock it', () => VaultService.Lock({ name }), (a) => { again(); return did(a.note) })
  const inUse = () => source().state === 'on' || source().state === 'needs_setting'
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => source().displayName), () => { const { mark, word } = standing(source()); return st(mark, word) }), h('div.row',
      when(() => source().state === 'on' && !source().locked && !source().ready, () => button({ title: 'Lock', key: 'l', run: () => { lock.run() } }, { action: lock })),
      when(() => source().state !== 'missing', () => toggle({ label: `Use ${source().displayName}`, on: inUse, run: (on) => { turn.run(on) }, disabled: () => turn.pending.value })))),
    h('p.help', 'The agent signs in with the accounts kept there, and never sees a password.')),
    outcome(turn), outcome(lock),
    when(() => !!source().missing, () => note('', h('strong', 'It is not installed'), h('p.help', () => source().missing))),
    when(() => !!source().needs, () => note('warn', h('strong', 'A setting keeps it from use'), h('p.help', () => source().needs), h('a', { href: settingLink('vault') }, 'Open the settings of the vault'))),
    h('div.scroll.pad', when(() => source().state === 'on' && source().locked, () => h('section.ask.brackets', { role: 'group', 'aria-label': 'Unlock it' }, h('header', h('i.cut'), h('h2', () => `${source().displayName} is locked`)),
      h('div.question', form({ action: unlock, submit: 'Unlock', ready: () => master.value !== '', run: async () => { const o = await unlock.run(); if (o.tone === 'bad') unlock.outcome.value = { ...o, field: 'master' } } },
        input({ label: 'Master password', value: master, type: 'password', complete: 'new-password', error: errorOf(unlock, 'master'), help: 'It is kept in memory on the server until icebath stops or the unlock times out, and nowhere else.' }))))),
    when(() => !source().locked, () => outcome(unlock))),
  ]
}



/** @param {() => ListResponse} now @param {import('../../link/load.js').Source<ListResponse>} all */
function keyDetail(now, all) {
  const key = () => now().key
  const move = act('Move the vault key', (/** @type {string} */ to) => VaultService.MoveKey({ to }), (a) => { all.reload(); return did(a.note) }, {
    confirm: (to) => (key()?.storage === 'none' ? null : { title: to === 'keychain' ? 'Move the key to the keychain?' : 'Move the key to a file?', yes: 'Move it',
      text: to === 'keychain' ? 'Backups of this profile then hold the vault without its key. The old copy is deleted once the new one opens the vault.' : 'Whoever reads the profile folder can then open the vault. The old copy is deleted once the new one opens the vault.' }),
  })
  return [
    h('div.dh', h('div.row.apart', h('h2', 'Vault key'), acts(() => (key()?.moves ?? []).map((to) => ({ title: to === 'keychain' ? 'Keep it in the keychain' : to === 'file' ? 'Keep it in a file' : `Move it to ${to}`, run: () => { move.run(to) }, action: move })))),
      h('p.help', 'What is saved here is encrypted with it.')),
    outcome(move),
    when(() => !!key()?.keychainLeft, () => note('warn', 'A copy of the key is left in the keychain under ', h('code', () => key()?.keychainLeft ?? ''), '. Move the key to a file again once the keychain can be reached to remove it.')),
    facts(/** @type {[string, any][]} */ ([['The key is', () => storage(key()?.storage ?? '')], ['A new key is made', () => (key()?.configured === 'keychain' ? 'in the keychain' : 'in a file')], ['Keychain of the server\'s computer', () => key()?.keychain || 'Not known']])),
    h('div.scroll', facts(/** @type {[string, any][]} */ ([['File', h('code', () => key()?.path || 'None')], ...(untrack(key)?.account ? [['Keychain entry', h('code', () => `${key()?.service} / ${key()?.account}`)]] : [])]))),
  ]
}
