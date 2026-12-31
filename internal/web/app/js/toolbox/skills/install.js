// Installing a skill: what is asked for, the download with its scan, and the person's word before anything reaches the profile.

import { choose, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { Outcome, SkillsService, Tone } from '../../gen/plugins_skills.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { did, failed, note as said } from '../../link/outcome.js'
import { field, input } from '../../ui/fields.js'
import { dialog } from '../../ui/overlay.js'
import { button, facts, note, outcome } from '../../ui/parts.js'
import { goOn, lined, lines, troubles } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Pending} Pending */
/** @typedef {import('./shared.js').Line} Line */

/** Drops an install the person decided against. It lasts longer than the dialog it was asked in. */
const dropping = () => act('Drop the install', (/** @type {string} */ id, /** @type {string} */ profile) => SkillsService.Discard({ id, scope: { profile } }), () => did())

/**
 * A staged install that waits for the person: what the scan found stands above it, and nothing is installed until they say so.
 * @param {{ pending: Pending, installed: () => void, dropped: () => void, focus?: boolean }} o
 */
export function staged({ pending: p, installed, dropped, focus }) {
  const category = signal(p.category)
  const commit = lined(`Install ${p.name}`, () => SkillsService.Commit({ id: p.id, category: category.peek().trim() }), (m, all) => {
    if (m.outcome !== Outcome.INSTALLED) return failed(troubles(all) || 'It was not installed.')
    installed()
    return did(`${p.name} is installed.`)
  })
  const drop = act('Drop the install', () => SkillsService.Discard({ id: p.id }), () => { dropped(); return did(`${p.name} was not installed.`) })
  return h('section.gate.brackets', { 'aria-label': `${p.name} waits for your word` }, h('h3', `Install ${p.name}?`),
    facts([['From', p.source], ['Goes into', p.skillsDir], ['Who made it', p.official ? 'icebath, as an optional skill' : 'its publisher, not icebath']]),
    p.askCategory ? field({ label: 'Category', help: 'The folder it goes into, so it is listed with others like it. Leave it empty for none.' }, (tied) => [
      h('input.in', { ...tied, value: category, list: `cat-${p.id}`, spellcheck: false, autocomplete: 'off', oninput: (/** @type {any} */ e) => { category.value = e.target.value } }),
      h('datalist', { id: `cat-${p.id}` }, p.categories.map((c) => h('option', { value: c }))) ]) : null,
    lines(commit, 'What the install did'), outcome(commit), outcome(drop),
    h('div.row.acts', button({ title: 'Install it', run: () => { commit.run() } }, { kind: 'go', action: commit, focus, disabled: () => drop.pending.value }), button({ title: 'Do not install', run: () => { drop.run() } }, { action: drop, disabled: () => commit.pending.value })))
}

/**
 * Opens the dialog that installs a skill. Without an identifier it asks for one.
 * @param {{ identifier?: string, source?: string, name?: string, installed?: () => void, closed?: (name: string) => void }} o closed is called with the skill once the dialog of an install that worked is gone. source pins the registry the identifier belongs to.
 */
export function installSkill({ identifier = '', source = '', name = '', installed = () => {}, closed = () => {} }) {
  /** The profile the install is for. */
  const at = here.at
  let there = ''
  const drop = dropping()
  const what = signal(identifier), called = signal('')
  /** @type {import('../../core/signal.js').Signal<'ask' | 'run' | 'gate' | 'name' | 'done'>} */
  const step = signal(/** @type {any} */ (identifier ? 'run' : 'ask'))
  const pending = signal(/** @type {Pending | null} */ (null))
  /** How the server lets a refused install go on: over the one that is there, or against what the scan advises. */
  const again = signal(/** @type {'' | 'reinstall' | 'force'} */ (''))
  /** The staged install that is dropped when the dialog closes without an answer. */
  let held = ''
  dialog(identifier ? `Install ${name || identifier}` : 'Install a skill', (close) => {
    const stage = lined('Install the skill', (/** @type {{ reinstall?: boolean, force?: boolean }} */ how) => SkillsService.Stage({ identifier: what.peek().trim(), source, name: called.peek().trim(), ...how }), (m) => {
      pending.value = m.pending
      switch (m.outcome) {
        case Outcome.INSTALLED: step.value = 'done'; installed(); return did('It is installed.')
        case Outcome.STAGED: held = m.pending?.id ?? ''; step.value = 'gate'; return said('')
        case Outcome.NEEDS_NAME: step.value = 'name'; return said('')
        case Outcome.UNSPECIFIED: again.value = m.forceable ? 'reinstall' : ''; return said('It is installed already, so nothing changed.')
      }
      again.value = m.forceable ? 'force' : ''
      return failed('It was not installed. The lines above say why.')
    }, { confirm: (how) => (how.force ? { title: 'Install it although the scan advises against it?', text: concerns(before), yes: 'Install it anyway', danger: true } : null) })
    /** What the scan said last, kept while the next try asks. @type {readonly Line[]} */
    let before = []
    const go = async (/** @type {{ reinstall?: boolean, force?: boolean }} */ how = {}) => {
      before = stage.progress.peek() ?? before
      again.value = ''
      if (step.peek() !== 'run') step.value = 'run'
      const out = await stage.run(how)
      if (out.error?.stopped && how.force) { again.value = 'force'; stage.progress.value = [...before] }
    }
    if (identifier) queueMicrotask(() => go())
    const asks = (/** @type {import('../../core/dom.js').Child} */ body, /** @type {string} */ submit, /** @type {() => boolean} */ ready) => h('form.form', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (ready()) go() } },
      body, h('div.row.acts', button({ title: submit, run: () => {} }, { kind: 'go', type: 'submit', disabled: () => !ready() }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
    /** @type {HTMLElement} */
    let box
    goOn(() => box, () => [step.value, stage.pending.value])
    return h('div.confirm', { ref: (/** @type {any} */ x) => { box = x } },
      when(() => step.value === 'ask', () => asks(input({ label: 'What to install', value: what, focus: true, placeholder: 'owner/repo/skill, a skill\'s name, or https://...', help: 'A name or an identifier from the hub, a repository on GitHub, or the address of a SKILL.md. It is downloaded aside and scanned first, and you see the result before it is installed.' }),
        'Download and scan', () => !!what.value.trim())),
      lines(stage, 'The download and the scan'),
      when(() => step.value !== 'gate' && step.value !== 'name', () => outcome(stage)),
      choose(() => step.value, (now) => {
        const p = pending.peek()
        if (now === 'gate' && p) return staged({ pending: p, focus: true, installed: () => { held = ''; there = p.name; step.value = 'done'; installed() }, dropped: () => { held = ''; close() } })
        if (now === 'name') return asks([note('', `The file at ${p?.url ?? 'that address'} gives no name for the skill, so it needs one from you.`), input({ label: 'Name', value: called, focus: true, help: 'Lowercase letters, digits, dashes and underscores, starting with a letter.' })], 'Go on', () => !!called.value.trim())
        if (now === 'done') return h('div.row.acts', button({ title: 'Close', run: close }, { kind: 'go', focus: true }))
        if (now !== 'run') return null
        return h('div.row.acts',
          when(() => stage.pending.value, () => button({ title: 'Stop', run: () => stage.stop() }, { focus: true }), () => [
            () => (again.value === 'reinstall' ? button({ title: 'Install it again over that one', run: () => { go({ reinstall: true }) } }, { kind: 'go', focus: true }) : again.value === 'force' ? button({ title: 'Install it anyway', run: () => { go({ force: true }) } }, { kind: 'no' }) : null),
            () => (stage.outcome.value?.tone === 'bad' && !again.value ? button({ title: 'Try again', run: () => { go() } }) : null),
            identifier ? null : button({ title: 'Change what to install', run: () => { stage.progress.value = undefined; stage.clear(); step.value = 'ask' } }), button({ title: 'Close', run: close }, { kind: 'ghost', focus: true })]))
      }))
  }, { wide: true, onclose: () => { if (held) drop.run(held, at.name); if (there && here.at === at) closed(there) } })
}

/** What the scan held against a skill, in its own words. @param {readonly Line[]} lines */
function concerns(lines) {
  const bad = lines.filter((l) => l.tone === Tone.BAD || l.tone === Tone.WARN).map((l) => l.text.trim())
  return [...bad, 'It is installed at once then, without asking again.'].filter(Boolean).join('\n')
}

