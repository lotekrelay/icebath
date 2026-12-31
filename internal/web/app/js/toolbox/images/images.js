// The page Images and video: the services that draw and film, their models, drawing one here, and what the agent made.

import { each, h, when } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { draft } from '../../core/store.js'
import { ConfigService } from '../../gen/config.js'
import { GenerateService, Kind, State } from '../../gen/plugins_generate.js'
import { act } from '../../link/act.js'
import { here, stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { openOutside } from '../../shell/nav.js'
import { area, choices, form, segments, tabs, toggle } from '../../ui/fields.js'
import { browse, table } from '../../ui/list.js'
import { button, empty, facts, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { acts, settingsPart } from '../browser/shared.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { signIn } from '../signin.js'
import { gallery } from './gallery.js'
import { fromData, keep, media } from './media.js'

/** @typedef {import('../../gen/plugins_generate.js').Service} Service */
/** @typedef {import('../../gen/plugins_generate.js').Model} Model */

const marks = /** @type {Record<string, import('../../ui/parts.js').Mark>} */ ({ [State.IN_USE]: 'on', [State.READY]: 'ok', [State.FREE]: 'ok', [State.NEEDS_KEY]: 'off', [State.NOT_CONNECTED]: 'off', [State.NEEDS_SETUP]: 'off' })
const waits = (/** @type {Service} */ s) => [State.NEEDS_KEY, State.NOT_CONNECTED, State.NEEDS_SETUP].includes(/** @type {any} */ (s.state))

/** @param {import('../../shell/registry.js').Visit} visit */
export function imagesPage(visit) {
  return frame(visit, {
    about: 'What draws and films for the agent, and what it made',
    main: tabs({ label: 'About images and video', value: visit.param('tab', 'images'), options: () => [
      { value: 'images', title: 'Images', view: () => services(visit, Kind.IMAGE) }, { value: 'videos', title: 'Video', view: () => services(visit, Kind.VIDEO) },
      { value: 'draw', title: 'Draw one', view: () => draw(visit) }, { value: 'made', title: 'Made by the agent', view: gallery }, settingsTab(visit)] }),
  })
}

/** @param {import('../../shell/registry.js').Visit} visit @param {Kind} kind */
function services(visit, kind) {
  const video = kind === Kind.VIDEO
  const all = load(() => GenerateService.List({ kind }), { name: video ? 'The video services' : 'The image services' })
  const choose = act('Choose the service', (/** @type {string} */ service) => GenerateService.Choose({ kind, service }), (a) => { all.reload(); return did(a.note) })
  const turn = act('Turn video on or off', (/** @type {boolean} */ on) => GenerateService.Videos({ on }), (a) => { all.reload(); return did(a.note) })
  /** @param {Service} s @returns {import('../../core/keys.js').Command[]} */
  const commands = (s) => [{ title: 'Use it', key: 'u', when: () => !s.chosen, run: () => { choose.run(s.name) } }, { title: 'Let icebath choose', when: () => s.chosen, run: () => { choose.run('') } }]
  return show(all, (now) => [
    h('div.set-h', st(() => (!now().on ? 'off' : now().serving && !now().hindrance ? 'ok' : 'warn'), () => (!now().on ? 'Off: the agent makes no videos' : now().serving ? `${now().serving} is in use${now().chosen ? '' : ', chosen by icebath'}` : 'No service is ready')), h('span.grow'),
      video ? toggle({ label: 'The agent may make videos', on: () => now().on, run: (on) => { turn.run(on) }, disabled: () => turn.pending.value }) : null),
    when(() => !!now().hindrance, () => h('div.pad.o-tight', note('warn', () => now().hindrance))), outcome(turn), outcome(choose),
    browse({
      label: video ? 'Video services' : 'Image services', items: () => now().services, key: (s) => s.name, chosen: visit.item, focus: true, commands, need: (s) => s.chosen && waits(s),
      row: (s) => [h('b.clip', () => s().title || s().name), st(() => (s().chosen && waits(s()) ? 'need' : marks[s().state] ?? ''), () => s().words), h('span.muted.clip.o-wide', () => s().description)],
      detail: (s) => detail(s, kind, commands, choose, all),
      empty: () => empty(video ? 'No service makes videos' : 'No service makes images', 'An extension can bring one.'),
    }),
  ], { what: video ? 'The video services' : 'The image services' })
}

/** @param {() => Service} s @param {Kind} kind @param {(s: Service) => import('../../core/keys.js').Command[]} commands @param {import('../../link/act.js').Action<any, any>} choose @param {import('../../link/load.js').Source<any>} all */
function detail(s, kind, commands, choose, all) {
  const { name, section, key, modelSetting, provider, providerKind } = s()
  const models = load(() => GenerateService.Models({ kind, service: name }), { name: 'The models' })
  const setting = load(() => (modelSetting ? ConfigService.Get({ key: modelSetting }) : null), { name: 'The model in use' })
  const model = act('Choose the model', (/** @type {string} */ id) => GenerateService.Model({ kind, service: name, model: id }), (a) => { setting.reload(); models.reload(); return did(a.note) })
  const now_ = () => { const v = setting.value?.setting?.value ?? ''; try { return String(JSON.parse(v) ?? '') } catch { return v === 'null' ? '' : v } }
  const own = signal('')
  const connect = async () => {
    // An account that is there but signed out is connected again, and a service without one gets an account of the kind it takes.
    if (await signIn(/** @type {any} */ (provider ? { kind: 'provider', name: provider } : { kind: 'provider_kind', name: providerKind }))) all.reload()
  }
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().title || name), st(() => (s().chosen && waits(s()) ? 'need' : marks[s().state] ?? ''), () => s().words)), acts(() => commands(s()).map((c) => ({ ...c, action: choose, kind: !waits(s()) && c.key ? 'go' : undefined })))), h('p.help', () => s().description)),
    h('div.scroll.pad.o-parts',
      when(() => s().notes.length > 0, () => h('div', () => s().notes.map((n) => h('p.help', n)))),
      when(() => s().state === State.NEEDS_KEY, () => note('warn', h('strong', () => s().words), h('p.help', 'The key goes into the settings below.'), s().link ? h('button.link', { type: 'button', onclick: () => openOutside(s().link) }, s().link) : null)),
      when(() => s().state === State.NOT_CONNECTED, () => note('warn', h('div.row.apart', h('div', h('strong', () => s().words), h('p.help', () => `It works with an account of ${s().providerTitle || providerKind}.`)), button({ title: 'Connect it', run: connect }, { small: true, kind: 'go' })))),
      when(() => s().state === State.NEEDS_SETUP, () => note('warn', h('strong', () => s().words), h('p.help', 'What is missing is in the settings below.'))),
      provider ? facts([['Account', () => s().providerTitle || provider]]) : null,
      h('section.o-part', label('Its models'), show(models, (now) => (untrack(now).models.length ? table({
        label: 'Models', items: () => now().models, key: (m) => m.id, open: (m) => { model.run(m.id) }, columns: said(untrack(now).models, [
          { title: 'Model', class: 'name', cell: (m) => () => [m().title || m().id, m().id === now().default ? [' ', tag('default')] : null] },
          { title: 'Good at', class: 'desc', cell: (m) => () => m().strengths }, { title: 'Speed', wide: true, cell: (m) => () => m().speed }, { title: 'Costs', cell: (m) => () => m().price },
          { title: 'Length', wide: true, cell: (m) => () => (m().maxDuration ? `${m().minDuration ? `${m().minDuration} to ` : 'up to '}${m().maxDuration}s` : '') },
          { title: '', right: true, cell: (m) => when(() => (now_() || now().default) === m().id, () => st('on', 'in use'), () => button({ title: 'Use it', run: () => { model.run(m().id) } }, { small: true, action: model })) }]) })
        : h('div.stack', h('p.help', () => `It lists no models.${now().default ? ` It works with ${now().default} unless you name another one.` : ' It takes the ID of one as you give it.'}`), h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); model.run(own.peek().trim()) } }, h('input.in', { type: 'text', value: own, 'aria-label': 'The ID of a model', placeholder: 'The ID of a model', spellcheck: false, oninput: (/** @type {any} */ e) => { own.value = e.target.value } }), button({ title: 'Use it', run: () => {} }, { type: 'submit', action: model, disabled: () => !own.value.trim() })))), { what: 'The models' }),
      when(() => !!now_(), () => h('div.row', h('span.help', 'You chose ', h('code', now_), '.'), button({ title: 'Back to its default', run: () => { model.run('') } }, { small: true, kind: 'ghost', action: model }))), outcome(model)),
      section || key ? settingsPart({ sections: section ? [section] : [], keys: key ? [key] : [] }) : null),
  ]
}

/** The columns some model has something in. @param {Model[]} models @param {import('../../ui/list.js').Column<Model>[]} columns */
function said(models, columns) {
  const has = /** @type {Record<string, (m: Model) => any>} */ ({ 'Good at': (m) => m.strengths, Speed: (m) => m.speed, Costs: (m) => m.price, Length: (m) => m.maxDuration })
  return columns.filter((c) => !has[c.title] || models.some(has[c.title]))
}

/** Draws one picture outside of a conversation. @param {import('../../shell/registry.js').Visit} visit */
function draw(visit) {
  const ready = load(async (call) => {
    const [probe, list] = await Promise.all([call(GenerateService.Generate({ probe: true, requestId: '' })), call(GenerateService.List({ kind: Kind.IMAGE }))])
    // Without a service that is ready there is none to ask for models.
    return { probe, list, models: /** @type {Model[]} */ (probe.available ? (await call(GenerateService.Models({ kind: Kind.IMAGE }))).models : []) }
  }, { name: 'The image service' })
  const prompt = draft('draw', ''), shape = signal('square'), model = signal('')
  /** @typedef {{ key: number, prompt: string, by: string, file: import('./media.js').File_ | null, where: string }} Drawn */
  const all = signal(/** @type {Drawn[]} */ ([]))
  effect(() => { here.profile.value; all.value = [] })
  const make = act('Draw it', () => GenerateService.Generate({ prompt: prompt.peek(), aspect: shape.peek(), model: model.peek() }), (a) => {
    if (!a.success) return failed(a.error, { next: a.available ? '' : 'Choose a service and settle what it needs under Images.' })
    const file = fromData(a.imageData)
    if (!stayed()) return did()
    all.update((now) => [{ key: Date.now(), prompt: prompt.peek(), by: [a.provider, a.model].filter(Boolean).join(', '), file, where: a.image.startsWith('data:') ? '' : a.image }, ...now])
    return file ? did() : partly('The picture was made, and it is too large to come here.', { detail: a.image })
  })
  return h('div.pad.o-parts',
    show(ready, (now) => [
      when(() => !now().probe.available, () => note('warn', h('strong', 'No picture can be made now'), h('p.help', () => now().list.hindrance || 'The image service is not set up.'), h('a', { href: visit.link('', { tab: 'images' }) }, 'The image services'))),
      form({ action: make, submit: 'Draw it', run: () => make.run(), ready: () => prompt.value.trim() !== '' && now().probe.available }, area({ label: 'What to draw', value: prompt, rows: 3, focus: true }),
        h('div.row.o-shape', segments({ label: 'Shape', value: shape, options: [{ value: 'square', title: 'Square' }, { value: 'landscape', title: 'Wide' }, { value: 'portrait', title: 'Tall' }] }),
          when(() => now().models.length > 0, () => h('label.row', h('span.muted', 'Model'), choices({ value: model, label: 'Model', options: () => [{ value: '', title: 'The one in the settings' }, ...now().models.map((/** @type {Model} */ m) => ({ value: m.id, title: m.title || m.id, badge: m.price }))] }))))),
    ], { what: 'The image service' }),
    when(() => make.pending.value, () => h('p.help', st('run', 'Drawing. This can take a minute.'))),
    h('div.o-drawn', each(() => all.value, (d) => d.key, (one) => { const d = one.peek(); return h('figure', d.file ? media(d.file, d.prompt) : h('p.help', d.where), h('figcaption', h('span', d.prompt), h('span.muted', d.by), d.file ? button({ title: 'Save it', run: () => { if (d.file) keep(d.file, `picture.${d.file.type.split('/')[1] ?? 'png'}`) } }, { small: true }) : null)) })))
}
