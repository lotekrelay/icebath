// The profiles of the settings folder: separate sets of settings, keys and conversations.

import { each, h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { ProfileService } from '../gen/profile.js'
import { act, parts, task } from '../link/act.js'
import { tell } from '../link/desk.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { asks, did, failed, partly } from '../link/outcome.js'
import { moveTo, profiles as known, renamedTo } from '../link/server.js'
import { draft } from '../core/store.js'
import { passwordWay, resumed } from '../shell/arrival.js'
import { layout, pageHead } from '../shell/layout.js'
import { saveFile, sha256 } from '../ui/download.js'
import { area, choices, errorOf, file, form, input, segments, toggle } from '../ui/fields.js'
import { bytes, moment } from '../ui/format.js'
import { browse } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, facts, iconButton, inline, kv, note, outcome, show, st, tag } from '../ui/parts.js'
import { side } from './side.js'

/** @typedef {import('../gen/profile.js').Profile} Profile */

/** The steps of an action one per line, with the ones that did not work. @param {string[]} done @param {string[]} failures */
const steps = (done, failures) => [...done, ...failures.map((f) => `Not done: ${f}`)]

/** @param {import('../shell/registry.js').Visit} visit */
export function profilesPage(visit) {
  const list = load(() => ProfileService.List({}), { name: 'The profiles' })
  const aliases = load(() => ProfileService.Aliases({}), { name: 'The launchers' })
  effect(() => { if (list.value) known.value = list.value })
  const again = () => { list.reload(); aliases.reload() }
  const settle = act('Finish the cleanup', (/** @type {string} */ name) => ProfileService.Settle({ name }), (a) => { again(); return a.nothing ? did('Nothing was left to clean up.') : a.failed.length ? partly('Some of it still did not work.', { detail: steps(a.done, a.failed) }) : did('The cleanup is done.', { detail: a.done }) })
  const drop = act('Remove the launcher', (/** @type {string} */ name, /** @type {string} */ alias) => ProfileService.Alias({ name, alias, remove: true }), (a) => { again(); return a.removed ? did(a.note) : failed(a.note) })
  const describeAll = act('Describe the profiles', () => ProfileService.Describe({ auto: true, all: true }), (a) => {
    again()
    const bad = a.profiles.filter((p) => !p.ok)
    return bad.length ? partly(`${a.profiles.length - bad.length} of ${a.profiles.length} profiles have a description now.`, { detail: bad.map((p) => `${p.name}: ${p.reason}`) }) : did(a.profiles.length ? 'Every profile has a description.' : 'Every profile had one already.')
  })
  const create = () => creating(list.value?.profiles ?? [], again, (name) => visit.go(name))
  // The dialog that asked for the password opens again once this browser signed in with it.
  if (resumed('new profile')) queueMicrotask(create)
  return layout({
    sideLabel: 'Settings', side: side(() => '', visit.page.id),
    head: pageHead({
      title: 'Profiles', about: 'Each has its own settings, keys, skills and conversations',
      actions: [h('button.btn', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => [
        { title: 'Import an archive', run: () => importing(again, (name) => visit.go(name)) }, { title: 'Install a distribution', run: () => installing(again, (name) => visit.go(name)) },
        { title: 'Write a description for each', run: () => { describeAll.run() } }]) }, 'More'),
      button({ title: 'New profile', key: 'n', run: create }, { kind: 'go' })],
    }),
    main: show(list, (now) => [
      () => now().unfinished.map((u) => note('warn', h('div.row.apart', h('div', h('strong', `The profile ${u.name} is deleted, but not all of it is cleaned up.`), u.unsettled.map((line) => h('div', line))), button({ title: 'Try again', run: () => { settle.run(u.name) } }, { small: true, action: settle })))),
      () => (aliases.value?.aliases ?? []).filter((a) => a.orphan).map((a) => note('warn', h('div.row.apart', h('span', 'The launcher ', h('code', a.alias), ` starts the profile ${a.profile}, which is gone.`), button({ title: 'Remove it', run: () => { drop.run(a.profile, a.alias) } }, { small: true, action: drop })))),
      browse({
        label: 'Profiles', items: () => now().profiles, key: (p) => p.name, chosen: visit.item, focus: true, need: (p) => p.unsettled.length > 0,
        row: (p) => [h('b', () => p().displayName || p().name), st(() => (p().unusable ? 'fail' : p().elsewhere ? 'off' : p().name === here.profile.value ? 'on' : p().served ? 'ok' : 'off'), () => (p().unusable ? 'cannot be used' : p().elsewhere ? 'runs elsewhere' : p().name === here.profile.value ? 'this window' : p().served ? 'running' : 'not running')),
          h('span.muted.clip', () => p().model || 'No model yet'), h('span.muted', () => (p().sticky ? 'starts first' : ''))],
        detail: (p) => detail(p, again, aliases, visit),
      }),
    ], { what: 'The profiles' }),
  })
}

/** @param {() => Profile} p @param {() => void} again @param {import('../link/load.js').Source<import('../gen/profile.js').AliasesResponse>} aliases @param {import('../shell/registry.js').Visit} visit */
function detail(p, again, aliases, visit) {
  const name = untrack(p).name
  const one = load(() => ProfileService.Show({ name }), { name: `The profile ${name}` })
  const profile = () => one.value?.profile ?? p()
  const reread = () => { one.reload(); again() }
  const isDefault = untrack(p).default
  const move = act('Change to the profile', () => ProfileService.Switch({ name }), (a) => { moveTo(a.profile?.name ?? name); return did(`This window works in ${a.profile?.displayName || name}.`) })
  const opening = act('Set the start profile', () => ProfileService.SetOpening({ name }), (a) => { reread(); return did(`The server starts on ${a.profile?.displayName || name}.`) })
  const bundled = act('Change the skills', (/** @type {boolean} */ on) => ProfileService.Bundled({ name, on }), (a) => { reread(); return did(a.note) })
  const sync = act('Change the sync', (/** @type {boolean} */ on) => ProfileService.SyncImports({ name, on }), (a) => { reread(); return did(a.note) })
  const settle = act('Finish the cleanup', () => ProfileService.Settle({ name }), (a) => { reread(); return a.failed.length ? partly('Some of it still did not work.', { detail: steps(a.done, a.failed) }) : did(a.nothing ? 'Nothing was left to clean up.' : 'The cleanup is done.', { detail: a.done }) })
  const exporting = exportTask(name), remove = deleting(name, again)
  const tab = visit.param('tab', 'about')
  return [
    h('div.dh', h('div.row.apart', h('h2', () => profile().displayName || name), h('div.row',
      when(() => name !== here.profile.value, () => button({ title: 'Use it here', key: 'u', run: () => { move.run() } }, { action: move, disabled: () => !!profile().unusable })),
      when(() => !profile().sticky, () => button({ title: 'Start with it', run: () => { opening.run() } }, { kind: 'ghost', action: opening })),
      button({ title: 'Export', run: () => { exporting.run() } }, { kind: 'ghost', action: exporting }),
      iconButton('more', 'More for this profile', (e) => menu(/** @type {Element} */ (e.currentTarget), () => [
        { title: isDefault ? 'Change its display name' : 'Rename', run: () => renaming(untrack(profile), reread, (to) => visit.go(to)) },
        { title: 'Delete', danger: true, when: () => !isDefault, run: () => { remove.run() } }])))),
    h('p.help', () => profile().description || 'No description yet.')),
    outcome(move), outcome(opening), outcome(exporting), outcome(remove), passwordWay({ actions: [remove] }),
    () => (exporting.pending.value ? h('p.help.pad', `${bytes(exporting.progress.value?.size ?? 0)} read`) : null),
    () => [profile().unusable, profile().elsewhere].filter(Boolean).map((line) => note('warn', line)),
    when(() => profile().unsettled.length > 0, () => note('warn', h('div.row.apart', h('div', () => profile().unsettled.map((l) => h('div', l))), button({ title: 'Try again', run: () => { settle.run() } }, { small: true, action: settle })))),
    outcome(settle),
    facts([
      ['Model', () => profile().model || 'None yet'], ['Provider', () => profile().provider || 'None yet'], ['Skills', () => String(profile().skills)],
      ['Other windows', () => String(profile().windows)], ['Folder', h('code', () => profile().path)],
    ]),
    h('div.set-h.flat', segments({ label: 'About the profile', value: tab, options: () => [{ value: 'about', title: 'About' }, { value: 'persona', title: 'Persona' }, { value: 'launchers', title: 'Launchers', count: () => (aliases.value?.aliases ?? []).filter((a) => a.profile === name).length || null },
      ...(profile().distribution ? [{ value: 'distribution', title: 'Distribution' }] : [])] })),
    h('div.scroll.pad', () => {
      const now = tab.value
      return untrack(() => (now === 'persona' ? persona(name) : now === 'launchers' ? launchers(name, aliases, again) : now === 'distribution' ? distribution(name, reread) : h('div.stack',
        describing(name, profile, reread),
        h('div.switches', toggleLine('All bundled skills', 'Off keeps the essential ones alone.', () => profile().bundled, (on) => { bundled.run(on) }, bundled),
          toggleLine('Keep imported agents in step', 'Settings imported from other agents are read again when they change.', () => profile().syncImports, (on) => { sync.run(on) }, sync)), outcome(bundled), outcome(sync),
        kv(() => [['Keys file', profile().hasEnv ? 'Yes' : 'No'], ['Persona file', profile().hasSoul ? 'Yes' : 'No'], ['Was called', profile().previousNames.join(', ')], ['Bot', profile().botTitle], ['Shares with the default profile', profile().shared.join(', ')]]))))
    }),
  ]
}

/** @param {string} title @param {string} about @param {() => boolean} on @param {(on: boolean) => void} run @param {import('../link/act.js').Action<any, any>} action */
const toggleLine = (title, about, on, run, action) => h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, on, run, disabled: () => action.pending.value }))

/** @param {string} name @param {() => Profile} profile @param {() => void} again */
function describing(name, profile, again) {
  const text = signal(untrack(profile).description)
  let base = text.peek()
  effect(() => { const now = profile().description; untrack(() => { if (text.peek() === base) text.value = now; base = now }) })
  const say = act('Describe the profile', (/** @type {import('../link/schema.js').Init<import('../gen/profile.js').DescribeRequest>} */ how) => ProfileService.Describe({ name, ...how }), (a) => {
    const one = a.profiles[0]
    if (!one?.ok) return failed(one?.reason ?? '')
    text.value = base = one.description
    again()
    return did(one.description ? 'The description is saved.' : 'The description is gone.')
  })
  return h('form.stack', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); say.run({ text: text.peek() }) } },
    area({ label: 'What it is good at', value: text, rows: 3, help: 'The agent reads this when it decides which profile takes a piece of work.' }), outcome(say),
    h('div.row', button({ title: 'Save', run: () => {} }, { type: 'submit', action: say, disabled: () => !text.value.trim() || text.value === profile().description }),
      button({ title: 'Write it for me', run: () => { say.run({ auto: true, overwrite: true }) } }, { kind: 'ghost', action: say }),
      when(() => !!profile().description, () => button({ title: 'Remove', run: () => { say.run({ clear: true }) } }, { kind: 'ghost', action: say })), () => (profile().descriptionAuto ? tag('written by icebath') : null)))
}

/** @param {string} name */
function persona(name) {
  const source = load(() => ProfileService.Persona({ name }), { name: 'The persona' })
  return show(source, (now) => {
    const text = signal(untrack(now).text)
    const save = act('Save the persona', (/** @type {string} */ next) => ProfileService.Persona({ name, text: next }), (a) => { if (!a.written) return failed('The server did not write the file.'); source.reload(); return did('The persona is saved. New conversations use it.') })
    return h('form.stack', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); save.run(text.peek()) } },
      area({ label: 'Who the agent is in this profile', value: text, rows: 16, help: ['Kept in ', h('code', () => now().path)] }), outcome(save),
      h('div.row', button({ title: 'Save', run: () => {} }, { type: 'submit', kind: 'go', action: save, disabled: () => text.value === now().text }), button({ title: 'Discard', run: () => { text.value = now().text } }, { kind: 'ghost', disabled: () => text.value === now().text })))
  }, { what: 'The persona' })
}

/** @param {string} name @param {import('../link/load.js').Source<import('../gen/profile.js').AliasesResponse>} aliases @param {() => void} again */
function launchers(name, aliases, again) {
  const alias = signal('')
  const change = act('Change the launcher', (/** @type {string} */ to, /** @type {boolean} */ remove) => ProfileService.Alias({ name, alias: to, remove }), (a, _, remove) => {
    again()
    alias.value = ''
    if (remove) return a.removed ? did(a.note) : failed(a.note)
    return a.onPath ? did(a.note) : partly(a.note, { next: `${a.folder} is not on the PATH of the server's computer yet.` })
  })
  return h('div.stack', h('p.help', 'A launcher is a small script on the server\'s computer that starts icebath on this profile.'),
    show(aliases, (now) => each(() => now().aliases.filter((a) => a.profile === name), (a) => a.path, (a) => h('div.row.apart.line', h('div', h('b', a.peek().alias), h('div.help', h('code', a.peek().path))), button({ title: 'Remove', run: () => { change.run(a.peek().alias, true) } }, { small: true, kind: 'no', action: change })), () => h('p.help', 'This profile has none.')), { what: 'The launchers' }),
    h('form.row.bottom', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); change.run(alias.peek().trim(), false) } }, input({ label: 'New launcher', value: alias, placeholder: name }), button({ title: 'Create it', run: () => {} }, { type: 'submit', action: change })), outcome(change))
}

/** @param {string} name @param {() => void} again */
function distribution(name, again) {
  const info = load(() => ProfileService.Info({ name }), { name: 'The distribution' })
  const update = act('Update the profile', (/** @type {boolean} */ forceConfig) => ProfileService.Update({ name, forceConfig }), (a) => { info.reload(); again(); return did(`${a.plan?.manifest?.name ?? name} is at ${a.plan?.manifest?.version || 'its newest version'}.`, { detail: a.plan?.provenance }) })
  const settings = signal(false)
  return show(info, (now) => {
    const m = untrack(now).manifest
    if (!m) return h('p.help', 'This profile was not installed from a distribution.')
    return h('div.stack', manifest(m), h('label.row', toggle({ label: 'Replace the settings too', on: () => settings.value, run: (on) => { settings.value = on } }), h('span.help', 'Replace the settings of this profile with the ones it brings')),
      h('div.row', button({ title: 'Update it', run: () => { update.run(settings.peek()) } }, { action: update })), outcome(update))
  }, { what: 'The distribution' })
}

/** @param {import('../gen/profile.js').Manifest} m */
const manifest = (m) => [m.description ? h('p.prose', inline(m.description)) : null, kv([['Name', m.name], ['Version', m.version], ['By', m.author], ['License', m.license], ['Needs icebath', m.requires], ['From', m.source], ['Installed', m.installedAt ? moment(new Date(m.installedAt)) : ''], ['Replaces on update', m.owned.join(', ')]]),
  m.env.length ? h('div', h('div.label', 'Variables it reads'), m.env.map((v) => h('div.row.line', st(v.set ? 'ok' : v.required ? 'need' : 'off', v.set ? 'set' : v.required ? 'missing' : 'optional'), h('b', v.name), h('span.help', v.description)))) : null]

/** A profile as an archive on the person's computer, checked against the server's sum. @param {string} profile */
function exportTask(profile) {
  /** @type {{ name: string, size: number, chunks: Uint8Array[] }} */
  let got = { name: '', size: 0, chunks: [] }
  return task('Export the profile', () => { got = { name: '', size: 0, chunks: [] }; return ProfileService.Export({ name: profile }) }, {
    progress: (/** @type {{ size: number } | undefined} */ _, m) => { if (m.fileName) got.name = m.fileName; if (m.chunk.length) { got.chunks.push(m.chunk); got.size += m.chunk.length } return { size: got.size } },
    outcome: (m) => {
      if (!m.sha256) return null
      if (m.size !== got.size + m.chunk.length) return failed('Part of the archive is missing, so it was not saved. Try again.')
      const all = new Uint8Array(got.size)
      got.chunks.reduce((at, c) => { all.set(c, at); return at + c.length }, 0)
      sha256(all).then((sum) => { if (sum && sum !== m.sha256) tell({ tone: 'bad', title: 'Export the profile', said: 'The archive was damaged on the way, so it was not saved. Try again.' }); else saveFile(got.name, [all], 'application/gzip') })
      return did(`${got.name} holds the profile without its keys and sign-ins.`)
    },
  })
}

/** @param {Profile[]} all @param {() => void} again @param {(name: string) => void} done */
function creating(all, again, done) {
  // It is a draft, so it is there again after a sign-in that one of its fields needed.
  const name = draft('new profile name', ''), from = draft('new profile from', ''), how = draft('new profile how', 'fresh'), description = draft('new profile description', ''), soul = draft('new profile persona', '')
  const forget = () => { name.value = ''; from.value = ''; how.value = 'fresh'; description.value = ''; soul.value = '' }
  const flags = { channels: signal(false), noSkills: signal(false), noCredentials: signal(false), isolated: signal(false), syncImports: signal(false) }
  const create = act('Create the profile', () => ProfileService.Create({
    name: name.peek().trim(), from: how.peek() === 'fresh' ? '' : from.peek(), clone: how.peek() !== 'fresh', all: how.peek() === 'all', description: description.peek(), soul: soul.peek(),
    channels: flags.channels.peek(), noSkills: flags.noSkills.peek(), noCredentials: flags.noCredentials.peek(), isolated: flags.isolated.peek(), syncImports: flags.syncImports.peek(),
  }), (a) => {
    again()
    const detail = [...a.notes, a.keys ? 'Its keys were copied from this profile.' : '', a.launch ? `It uses the accounts of ${a.launch}.` : '', ...a.warnings]
    return a.warnings.length ? partly(`${a.profile?.name} is there, but not all of it worked.`, { detail }) : did(`${a.profile?.name} is there.`, { detail })
  })
  const line = (/** @type {keyof typeof flags} */ k, /** @type {string} */ title, /** @type {string} */ about) => h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, bare: true, on: () => flags[k].value, run: (on) => { flags[k].value = on } }))
  dialog('New profile', (close) => h('div.confirm', passwordWay({ actions: [create], back: 'new profile' }), form({ action: create, submit: 'Create it', cancel: close, ready: () => !!name.value.trim(), run: async () => { const o = await create.run(); if (o.tone !== 'bad') { const made = name.peek().trim(); close(); forget(); tell({ tone: o.tone, said: o.said, detail: o.detail }); done(made) } } },
    input({ label: 'Name', value: name, focus: true, help: 'Lowercase letters, digits, "-" and "_".', error: errorOf(create, 'name') }),
    h('div.f', h('div.flabel', 'Start with'), segments({ label: 'Start with', value: how, options: [{ value: 'fresh', title: 'Defaults' }, { value: 'clone', title: 'The settings of another' }, { value: 'all', title: 'Everything but conversations' }] })),
    when(() => how.value !== 'fresh', () => h('div.f', h('div.flabel', 'Copy from'), choices({ value: from, label: 'Copy from', options: () => [{ value: '', title: 'This profile' }, ...all.map((p) => ({ value: p.name, title: p.displayName || p.name }))] }))),
    input({ label: 'What it is good at', value: description }),
    h('details', h('summary', 'More choices'), h('div.switches', line('noCredentials', 'Leave out keys and accounts', 'It starts with no provider and no model.'), line('isolated', 'Copy the sign-ins', 'It gets its own copy in place of sharing the default profile\'s.'),
      line('channels', 'Copy the chat apps', 'The settings of the chat apps come along. A bot can be in one profile only.'), line('noSkills', 'Leave out the skills', 'None of the skills icebath brings is installed.'), line('syncImports', 'Keep imported agents in step', 'What it imports from other agents is read again when it changes.')),
    area({ label: 'Persona', value: soul, rows: 4, help: 'Who the agent is in this profile.' })))))
}

/** @param {Profile} p @param {() => void} again @param {(name: string) => void} done */
function renaming(p, again, done) {
  const to = signal(p.default ? p.displayName : p.name)
  const rename = act('Rename the profile', (/** @type {boolean} */ others) => ProfileService.Rename({ old: p.name, new: to.peek().trim(), others }), (a) => {
    if (a.windows && !a.path) return asks({ title: `Rename ${p.name} everywhere?`, text: `${a.windows} other ${a.windows === 1 ? 'window works' : 'windows work'} in this profile. They go on under the new name.`, yes: 'Rename' }, { others: true })
    // The server tells every window of the profile its new name but the one that asked.
    if (!p.default && here.profile.peek() === p.name) renamedTo(a.name)
    again()
    return a.failed.length ? partly(`It is called ${a.name} now, but not all of it worked.`, { detail: steps(a.done, a.failed) }) : did(`It is called ${a.name} now.`, { detail: a.done })
  })
  dialog(p.default ? 'Display name' : `Rename ${p.name}`, (close) => h('div.confirm', passwordWay({ actions: [rename] }), form({ action: rename, submit: 'Rename', cancel: close, ready: () => !!to.value.trim() && to.value.trim() !== (p.default ? p.displayName : p.name), run: async () => {
    const o = await rename.run(false)
    if (o.tone === 'bad' || o.question || o.error) return
    close()
    tell({ tone: o.tone, said: o.said, detail: o.detail })
    if (!p.default) done(to.peek().trim())
  } }, input({ label: p.default ? 'What the default profile is shown as' : 'New name', value: to, focus: true }))))
}

/** @param {string} name @param {() => void} again */
function deleting(name, again) {
  return act('Delete the profile', () => ProfileService.Delete({ name }), (a) => {
    if (a.windows && !a.path) return asks({ title: 'Other windows work in it', text: `${a.windows} other ${a.windows === 1 ? 'window works' : 'windows work'} in ${name}. They move to the default profile.`, yes: 'Delete it anyway', danger: true }, { others: true })
    again()
    if (a.failure) return failed(a.failure, { detail: steps(a.done, a.failed) })
    return a.failed.length ? partly(`${name} is deleted, but not all of it is cleaned up.`, { detail: steps(a.done, a.failed) }) : did(`${name} is deleted.`, { detail: a.done })
  }, { confirm: () => ({ title: `Delete ${name}?`, text: 'Its settings, keys, skills and conversations go with it. They cannot be brought back. Export it first if you may want them again.', yes: 'Delete', danger: true }) })
}

/** Sends an archive in parts and gives its ID. */
const uploader = () => task('Send the archive', (/** @type {File} */ _) => ProfileService.Upload({}), {
  send: (f) => parts(f, (chunk) => ({ chunk })), progress: (_, m) => m, outcome: (m) => (m.upload ? did() : null),
})

/** @param {() => void} again @param {(name: string) => void} done */
function importing(again, done) {
  const archive = signal(/** @type {File | null} */ (null)), name = signal('')
  const upload = uploader()
  const bring = act('Import the profile', (/** @type {string} */ id) => ProfileService.Import({ upload: id, name: name.peek().trim() }), (a) => { again(); return did(`${a.name} is there.`, { detail: a.path }) })
  dialog('Import a profile', (close) => h('div.confirm', passwordWay({ actions: [upload, bring] }), form({ action: bring, submit: 'Import it', cancel: close, ready: () => !!archive.value && !upload.pending.value, run: async () => {
    const f = archive.peek()
    if (!f || (await upload.run(f)).tone === 'bad') return
    const o = await bring.run(upload.progress.peek()?.upload ?? '')
    if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said, detail: o.detail }); done(name.peek().trim() || (o.said.split(' ')[0])) }
  } }, file({ label: 'Archive', value: archive, accept: '.gz,.tgz,application/gzip', help: 'A .tar.gz an export made.' }), input({ label: 'Name', value: name, help: 'Leave it empty to use the name in the archive.' }), () => (upload.pending.value ? h('p.help', st('run', 'Sending the archive')) : null), outcome(upload))))
}

/** @param {() => void} again @param {(name: string) => void} done */
function installing(again, done) {
  const from = signal(''), archive = signal(/** @type {File | null} */ (null)), name = signal(''), how = signal('address')
  const plan = signal(/** @type {import('../gen/profile.js').Plan | null} */ (null))
  let id = ''
  const upload = uploader()
  const source = () => (how.peek() === 'address' ? { source: from.peek().trim() } : { upload: id })
  const look = act('Look at the distribution', () => ProfileService.Plan({ ...source(), name: name.peek().trim() }), (a) => { plan.value = a.plan; return a.plan ? did() : failed('') })
  const install = act('Install the distribution', (/** @type {boolean} */ force) => ProfileService.Install({ ...source(), name: name.peek().trim(), force }), (a) => { again(); return did(`${a.plan?.manifest?.name ?? 'The profile'} is installed.`, { detail: a.plan?.target }) })
  dialog('Install a distribution', (close) => h('div.confirm', passwordWay({ actions: [upload, look, install] }), when(() => !plan.value, () => form({ action: look, submit: 'Look at it', cancel: close, ready: () => (how.value === 'address' ? !!from.value.trim() : !!archive.value && !upload.pending.value), run: async () => {
    if (how.peek() === 'file') { const f = archive.peek(); if (!f || (await upload.run(f)).tone === 'bad') return; id = upload.progress.peek()?.upload ?? '' }
    look.run()
  } }, h('p.help', 'A distribution is a profile somebody made to share: settings, skills, a persona and jobs. Its author can run things on the server\'s computer through it, so install what you trust.'),
  segments({ label: 'Where it is', value: how, options: [{ value: 'address', title: 'An address or folder' }, { value: 'file', title: 'A file here' }] }),
  () => (how.value === 'address' ? input({ label: 'Address', value: from, focus: true, placeholder: 'https://github.com/owner/repository', help: 'A git address, owner/repository on GitHub, or a folder on the server\'s computer.' }) : file({ label: 'Archive', value: archive, accept: '.gz,.tgz' })),
  input({ label: 'Name', value: name, help: 'Leave it empty to use its own name.' }), outcome(upload)), () => {
    const p = /** @type {import('../gen/profile.js').Plan} */ (untrack(() => plan.value))
    return h('div.stack', p.manifest ? manifest(p.manifest) : null, kv([['Comes from', p.provenance], ['Goes to', p.target]]),
      p.existing ? note('warn', p.distribution ? 'This profile was installed from a distribution before. What the distribution owns is replaced.' : 'A profile with this name exists. The distribution is put over it.', p.preservesConfig ? ' Its settings stay.' : ' Its settings are replaced.') : null,
      p.hasCron ? note('warn', 'It brings scheduled jobs, which run by themselves.') : null, outcome(install),
      h('div.row.acts', button({ title: p.existing ? 'Install over it' : 'Install it', run: async () => { const o = await install.run(p.existing); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said, detail: o.detail }); done(name.peek().trim() || p.manifest?.name || '') } } }, { kind: p.existing ? 'no' : 'go', action: install }), button({ title: 'Back', run: () => { plan.value = null } }, { kind: 'ghost' })))
  })))
}
