// The pets, for a tab of the page Extensions: the installed ones as they live, the catalog, and hatching one of your own.

import { append, each, h, when } from '../../../core/dom.js'
import { settled } from '../../../core/settled.js'
import { onCleanup, signal, untrack } from '../../../core/signal.js'
import { PetService } from '../../../gen/plugins_pet.js'
import { act } from '../../../link/act.js'
import { load } from '../../../link/load.js'
import { did, failed, partly } from '../../../link/outcome.js'
import { settingLink } from '../../../shell/nav.js'
import { saveFile } from '../../../ui/download.js'
import { errorOf, file as fileField, form, input, search } from '../../../ui/fields.js'
import { browse, growing } from '../../../ui/list.js'
import { dialog } from '../../../ui/overlay.js'
import { button, empty, facts, note, outcome, show, st, tag } from '../../../ui/parts.js'
import { onto } from '../../onto.js'
import { media } from '../../images/media.js'
import { hatchDetail, hatching, hatchMark } from './hatch.js'
import { sprite } from './sprite.js'

/** @typedef {import('../../../gen/plugins_pet.js').Pet} Pet */
/** @typedef {import('../../../gen/plugins_pet.js').Hatching} Hatching */
/** @typedef {{ key: string, pet: Pet | null, hatch: Hatching | null, broken: { name: string, why: string } | null }} Line */

/** The part of the address that opens the catalog, as /pets index names it. */
const CATALOG = 'index'

/** @param {import('../../../shell/registry.js').Visit} visit The visit of the page Extensions. The pet or the hatch that shows is its part "pet". */
export function petsPart(visit) {
  const chosen = visit.param('pet')
  const pets = load(() => PetService.List({}), { name: 'The pets', topics: ['pet'] })
  const hatches = load(() => PetService.Hatches({}), { name: 'The hatches', topics: ['hatches'] })
  const again = () => { pets.reload(); hatches.reload() }
  const go = (/** @type {string} */ key) => { again(); chosen.value = key; if (key) onto(() => lines().some((l) => l.key === key)) }
  const refetch = act('Download the missing files', () => PetService.Refetch({}), (a) => {
    again()
    const got = a.fetched.length ? `Downloaded again: ${a.fetched.join(', ')}.` : ''
    return a.failed.length ? partly(got || 'None could be downloaded.', { detail: a.failed.map((f) => `${f.name}: ${f.why}`) }) : did(got || 'No file was missing.')
  })
  const install = () => { dialog('Install a pet', (close) => installing((name) => { close(); go(name) })) }
  const hatch = () => { dialog('Hatch a pet', (close) => hatching((id) => { close(); go(id) }), { wide: true }) }
  /** What still hatches first, then the pets, then what is broken. @returns {Line[]} */
  const lines = () => [
    ...(hatches.value?.hatches ?? []).filter((x) => !['kept', 'discarded', 'cancelled'].includes(x.state)).map((x) => ({ key: x.id, pet: null, hatch: x, broken: null })),
    ...(pets.value?.pets ?? []).map((p) => ({ key: p.name, pet: p, hatch: null, broken: null })), ...(pets.value?.broken ?? []).map((b) => ({ key: b.name, pet: null, hatch: null, broken: b }))]
  return h('div.o-petsbox',
    h('div.set-h', h('a', { href: settingLink('widgets.pet') }, 'How the pet is shown'), h('span.grow'),
      when(() => chosen.value !== CATALOG, () => button({ title: 'The catalog', key: 'c', run: () => { chosen.value = CATALOG } }, { small: true }), () => button({ title: 'Back to your pets', run: () => { chosen.value = '' } }, { small: true })),
      button({ title: 'Install one', key: 'i', run: install }, { small: true }), button({ title: 'Hatch one', key: 'h', run: hatch }, { small: true, kind: 'go' })),
    outcome(refetch),
    when(() => !!hatches.error, () => note('warn', () => hatches.error?.message ?? '')),
    when(() => chosen.value === CATALOG, () => catalog(go), () => show(pets, (now) => [
      when(() => now().broken.length > 0, () => h('div.pad.o-tight', note('warn', h('div.row.apart', h('span', 'Some pets cannot be shown. A pet that was downloaded can be downloaded again.'), button({ title: 'Download them again', run: () => { refetch.run() } }, { small: true, action: refetch }))))),
      browse({
        label: 'Pets', items: lines, key: (l) => l.key, chosen, focus: true, need: (l) => !!l.hatch && hatchMark(l.hatch)[0] === 'need',
        row: (l) => () => {
          const { pet, hatch: x, broken } = l()
          if (x) { const [mark, word] = hatchMark(x); return [h('b.clip', x.title || x.concept), st(mark, word), h('span.muted.clip', 'Hatching')] }
          if (broken) return [h('b.clip', broken.name), st('fail', 'cannot be shown'), h('span.muted.clip', broken.why)]
          return [h('b.clip', pet?.title || pet?.name), h('span.muted', pet?.hatched ? 'hatched here' : pet?.downloaded ? 'downloaded' : 'your own'), h('span.muted.clip', pet?.description)]
        },
        detail: (l) => {
          const line = l()
          if (line.hatch) return hatchDetail(line.key, { again, kept: go })
          if (line.broken) return [h('div.dh', h('h2', line.key), h('p.help', () => l().broken?.why ?? '')), h('div.pad', note('warn', 'Its folder is in ', h('code', () => now().folder), '.'))]
          return petDetail(() => /** @type {Pet} */ (l().pet ?? line.pet), visit, go)
        },
        empty: () => empty('No pet lives here yet', 'Take one from the catalog, or describe one and have it drawn.', button({ title: 'Open the catalog', run: () => { chosen.value = CATALOG } }), button({ title: 'Hatch a pet', run: hatch })),
      })], { what: 'The pets' })))
}

/** @param {() => Pet} pet @param {import('../../../shell/registry.js').Visit} visit @param {(name: string) => void} go */
function petDetail(pet, visit, go) {
  const { name } = pet()
  const called = () => untrack(pet).title || name
  // The sheet comes again only when it changed: the server is told which one is here.
  let held = { revision: '', data: /** @type {Uint8Array} */ (new Uint8Array(0)), pet: /** @type {Pet | null} */ (null) }
  const sheet = load(async (call) => {
    const { revision } = pet()
    const a = await call(PetService.Sheet({ name, known: held.data.length ? held.revision : '' }))
    held = { revision: a.pet?.revision ?? revision, data: a.data.length ? a.data : held.data, pet: a.pet }
    return held
  }, { name: 'The pet' })
  const state = signal('idle')
  // A rename gives its folder another name too, so the page goes where the pet is then.
  let after = name
  const rename = act('Rename the pet', (/** @type {string} */ title) => PetService.Rename({ name, title }), (a) => { after = a.pet?.name ?? name; return a.pet ? did(`Its name is ${a.pet.title} now.`) : failed('') })
  const remove = act('Remove the pet', () => PetService.Remove({ name }), (a) => { go(''); return did(a.removed ? `${called()} is gone.` : 'It was gone already.') }, {
    confirm: () => ({ title: `Remove ${called()}?`, text: untrack(pet).downloaded ? 'It can be downloaded again.' : 'It cannot be brought back. Export it first if you want to keep it.', yes: 'Remove', danger: true }),
  })
  const send = act('Export the pet', () => PetService.Export({ name }), (a) => { saveFile(a.file, [/** @type {any} */ (a.data)], 'application/zip'); return did(`${a.file} is on its way to your downloads.`) })
  const naming = () => {
    dialog(`Rename ${called()}`, (close) => {
      const title = signal(called())
      const run = async () => { const o = await rename.run(title.peek().trim()); if (o.tone === 'bad') rename.outcome.value = { ...o, field: 'title' }; else { close(); go(after) } }
      return h('div.confirm', form({ action: rename, submit: 'Rename', cancel: close, ready: () => title.value.trim() !== '', run }, input({ label: 'Its name', value: title, focus: true, error: errorOf(rename, 'title') })))
    })
  }
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => pet().title || name), () => (pet().hatched ? tag('hatched here', { ice: true }) : null)), h('div.row', button({ title: 'Rename', key: 'e', run: naming }), button({ title: 'Export', run: () => { send.run() } }, { action: send }), button({ title: 'Remove', key: 'Delete', run: () => { remove.run() } }, { kind: 'no', action: remove }))), h('p.help', () => pet().description)),
    outcome(send), outcome(remove),
    h('div.scroll', h('div.pad.o-petstage', show(sheet, (now) => [() => { const s = now(); return s.pet ? untrack(() => sprite({ pet: /** @type {Pet} */ (s.pet), sheet: s.data, state: () => state.value, shown: () => visit.shown.value, label: called() })) : null },
      h('div.seg.o-states', { role: 'radiogroup', 'aria-label': 'What it does', 'data-rows': 'x' }, () => Object.keys(now().pet?.states ?? {}).map((s) => h('button', { type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(state.value === s), onclick: () => { state.value = s } }, s)))], { what: 'The pet' })),
    facts([['Folder', h('code', name)], ['From', () => pet().from || (pet().hatched ? 'Drawn here' : 'Your own file')], ['In the catalog', () => pet().entry || 'No'], ['Moves', () => String(pet().rows.length)], ['Looks around', () => (pet().looks ? 'Yes' : 'No')], ['Size of a frame', () => `${pet().frameWidth} x ${pet().frameHeight}`]])),
  ]
}

/** @param {(name: string) => void} go */
function catalog(go) {
  const query = signal(''), fresh = signal(0)
  const asked = settled(() => query.value.trim(), 200)
  const index = load(() => PetService.Index({ query: asked.value, fresh: fresh.value > 0 }), { name: 'The catalog of pets' })
  let name = ''
  const add = act('Install the pet', (/** @type {string} */ entry, /** @type {boolean} */ force) => PetService.Install({ entry, force }), (a) => { name = a.pet?.name ?? ''; index.reload(); return a.pet ? did(`${a.pet.title || a.pet.name} lives here now.`) : failed('') })
  const { some, end } = growing(() => index.value?.entries ?? [], 60)
  return h('div.scroll.pad', h('div.set-h.flat', search({ value: query, label: 'Search the catalog', focus: true }), h('span.grow'), h('span.muted.clip', () => index.value?.index ?? ''), button({ title: 'Read it again', run: () => { fresh.update((n) => n + 1) } }, { small: true })), outcome(add),
    show(index, () => [h('ul.o-gallery.pets', { 'aria-label': 'The catalog' }, each(() => some.value, (e) => e.name, (e) => {
      const { name: entry, title } = e.peek()
      const card = h('li')
      append(card, [thumb(card, entry, title || entry), h('b.clip', title || entry), h('span.muted.clip', () => [e.value.kind, e.value.by && `by ${e.value.by}`].filter(Boolean).join(', ')), () => (e.value.curated ? tag('curated') : null),
        when(() => e.value.installed, () => h('div.row', st('ok', 'lives here'), button({ title: 'Install again', run: () => { add.run(entry, true) } }, { small: true, kind: 'ghost', action: add })),
          () => button({ title: 'Install', run: async () => { if ((await add.run(entry, false)).tone === 'good') go(name) } }, { small: true, action: add, label: `Install ${title || entry}` }))])
      return card
    }, () => h('li.none', empty(untrack(() => asked.value) ? 'No pet of the catalog is called that' : 'The catalog lists no pet')))), end], { what: 'The catalog of pets' }))
}

/**
 * A small picture of a pet, read once its card comes into sight. The server has one for a pet that is installed. For any other it wants the address
 * of its sheet, which the catalog it lists does not tell, so such a card goes without.
 * @param {Element} card @param {string} name @param {string} alt
 */
function thumb(card, name, alt) {
  const near = signal(false)
  const read = load(() => (near.value ? PetService.Thumb({ name }) : null), { name: `The picture of ${alt}` })
  const seen = new IntersectionObserver((all) => { if (all.some((x) => x.isIntersecting)) { near.value = true; seen.disconnect() } }, { rootMargin: '200px' })
  seen.observe(card)
  onCleanup(() => seen.disconnect())
  return () => (read.value?.ok ? h('div.o-frame.small', media({ type: 'image/png', data: read.value.png }, alt)) : (read.error, null))
}

/** Installing from an address or a file. @param {(name: string) => void} done */
function installing(done) {
  const address = signal(''), picked = signal(/** @type {File | null} */ (null))
  let data = /** @type {Uint8Array} */ (new Uint8Array(0)), name = ''
  const add = act('Install the pet', () => PetService.Install(picked.peek() ? { data, file: picked.peek()?.name ?? '' } : { address: address.peek().trim() }), (a) => { name = a.pet?.name ?? ''; return a.pet ? did(`${a.pet.title || a.pet.name} lives here now.`) : failed('') })
  return h('div.confirm', form({
    action: add, submit: 'Install it', ready: () => !!picked.value || address.value.trim() !== '',
    run: async () => {
      const file = picked.peek()
      data = file ? new Uint8Array(await file.arrayBuffer()) : new Uint8Array(0)
      const o = await add.run()
      if (o.tone === 'bad') add.outcome.value = { ...o, field: file ? 'file' : 'address' }
      else done(name)
    },
  }, input({ label: 'Address', value: address, focus: true, inputmode: 'url', help: 'Of a zip, a pet.json or a sprite sheet.', error: errorOf(add, 'address') }), fileField({ label: 'Or a file of this computer', value: picked, accept: '.zip,.json,.png,.webp', help: 'At most 32 MB.', error: errorOf(add, 'file') })))
}
